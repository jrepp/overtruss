// Package limits defines project-overridable thresholds for structural checks.
package limits

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// Name identifies a configurable threshold.
type Name string

const (
	PackageFiles        Name = "package_files"
	TableTestCases      Name = "table_test_cases"
	CohesionPartLines   Name = "cohesion_part_lines"
	CohesionParts       Name = "cohesion_parts"
	TypeMethods         Name = "type_methods"
	TypeFields          Name = "type_fields"
	TypeBehaviorMethods Name = "type_behavior_methods"
	FileLines           Name = "file_lines"
)

// Config contains check defaults and path-specific overrides. Zero values
// mean use the check's built-in default.
type Config struct {
	PackageFiles        int          `yaml:"package_files,omitempty"`
	TableTestCases      int          `yaml:"table_test_cases,omitempty"`
	CohesionPartLines   int          `yaml:"cohesion_part_lines,omitempty"`
	CohesionParts       int          `yaml:"cohesion_parts,omitempty"`
	TypeMethods         int          `yaml:"type_methods,omitempty"`
	TypeFields          int          `yaml:"type_fields,omitempty"`
	TypeBehaviorMethods int          `yaml:"type_behavior_methods,omitempty"`
	FileLines           int          `yaml:"file_lines,omitempty"`
	Paths               []PathConfig `yaml:"paths,omitempty"`
}

// PathConfig changes only the limits named in this entry. Path is a
// repository-relative file path, or a directory prefix ending in slash.
type PathConfig struct {
	Path             string `yaml:"path"`
	PathConfigValues `yaml:",inline"`
}

// PathConfigValues contains the thresholds a path override may set.
type PathConfigValues struct {
	PackageFiles        int `yaml:"package_files,omitempty"`
	TableTestCases      int `yaml:"table_test_cases,omitempty"`
	CohesionPartLines   int `yaml:"cohesion_part_lines,omitempty"`
	CohesionParts       int `yaml:"cohesion_parts,omitempty"`
	TypeMethods         int `yaml:"type_methods,omitempty"`
	TypeFields          int `yaml:"type_fields,omitempty"`
	TypeBehaviorMethods int `yaml:"type_behavior_methods,omitempty"`
	FileLines           int `yaml:"file_lines,omitempty"`
}

// Value returns the most specific configured value for a repository-relative
// file, falling back to the project value or the check's built-in default.
func (c Config) Value(name Name, rel string, fallback int) int {
	return c.valueAt(name, rel, fallback, false)
}

// DirectoryValue resolves the limit for a repository-relative directory,
// including a directory override that names that directory itself.
func (c Config) DirectoryValue(name Name, dir string, fallback int) int {
	return c.valueAt(name, dir, fallback, true)
}

func (c Config) valueAt(name Name, rel string, fallback int, directory bool) int {
	value := c.defaults().value(name)
	if value == 0 {
		value = fallback
	}
	best := -1
	var selected int
	for _, override := range c.Paths {
		specificity := matchSpecificity(override.Path, rel, directory)
		if specificity <= best {
			continue
		}
		if v := override.value(name); v > 0 {
			best, selected = specificity, v
		}
	}
	if best >= 0 {
		return selected
	}
	return value
}

// Canonicalize sorts path overrides for stable generated YAML.
func (c *Config) Canonicalize() {
	sort.Slice(c.Paths, func(i, j int) bool { return c.Paths[i].Path < c.Paths[j].Path })
}

// Validate checks values, paths, and path-specific duplicate entries.
func (c Config) Validate() error {
	for _, entry := range c.Values() {
		name, value := entry.Name, entry.Value
		if value < 0 {
			return fmt.Errorf("limit %s must be non-negative", name)
		}
	}
	var previous string
	paths := append([]PathConfig(nil), c.Paths...)
	sort.Slice(paths, func(i, j int) bool { return paths[i].Path < paths[j].Path })
	for _, override := range paths {
		p := override.Path
		cleanPath := path.Clean(strings.TrimSuffix(p, "/"))
		if p == "" || strings.HasPrefix(p, "/") || cleanPath != strings.TrimSuffix(p, "/") || cleanPath == ".." || strings.HasPrefix(cleanPath, "../") {
			return fmt.Errorf("path limit %q must be a clean repository-relative path", p)
		}
		if p == previous {
			return fmt.Errorf("duplicate path limit %q", p)
		}
		previous = p
		for _, entry := range override.Values() {
			name, value := entry.Name, entry.Value
			if value < 0 {
				return fmt.Errorf("path limit %s at %q must be positive", name, p)
			}
		}
		if override.PathConfigValues == (PathConfigValues{}) {
			return fmt.Errorf("path limit %q sets no thresholds", p)
		}
	}
	return nil
}

// Setting pairs a threshold name with its configured value.
type Setting struct {
	Name  Name
	Value int
}

// matchSpecificity ranks deeper matches ahead of ancestors and exact paths
// ahead of directory patterns naming the same path.
func matchSpecificity(pattern, rel string, directory bool) int {
	if pattern == "./" {
		return 0
	}
	if dir, ok := strings.CutSuffix(pattern, "/"); ok {
		if strings.HasPrefix(rel, pattern) || (directory && rel == dir) {
			return len(dir)
		}
	} else if rel == pattern {
		return len(rel) + 1
	}
	return -1
}

func (c Config) defaults() PathConfigValues {
	return PathConfigValues{
		PackageFiles:        c.PackageFiles,
		TableTestCases:      c.TableTestCases,
		CohesionPartLines:   c.CohesionPartLines,
		CohesionParts:       c.CohesionParts,
		TypeMethods:         c.TypeMethods,
		TypeFields:          c.TypeFields,
		TypeBehaviorMethods: c.TypeBehaviorMethods,
		FileLines:           c.FileLines,
	}
}

// Values returns global thresholds in name order, including unset values.
func (c Config) Values() []Setting { return c.defaults().Values() }

// Values returns path thresholds in name order, including unset values.
func (c PathConfigValues) Values() []Setting {
	return []Setting{
		{CohesionPartLines, c.CohesionPartLines},
		{CohesionParts, c.CohesionParts},
		{FileLines, c.FileLines},
		{PackageFiles, c.PackageFiles},
		{TableTestCases, c.TableTestCases},
		{TypeBehaviorMethods, c.TypeBehaviorMethods},
		{TypeFields, c.TypeFields},
		{TypeMethods, c.TypeMethods},
	}
}

func (c PathConfigValues) value(name Name) int {
	switch name {
	case PackageFiles:
		return c.PackageFiles
	case TableTestCases:
		return c.TableTestCases
	case CohesionPartLines:
		return c.CohesionPartLines
	case CohesionParts:
		return c.CohesionParts
	case TypeMethods:
		return c.TypeMethods
	case TypeFields:
		return c.TypeFields
	case TypeBehaviorMethods:
		return c.TypeBehaviorMethods
	case FileLines:
		return c.FileLines
	default:
		return 0
	}
}
