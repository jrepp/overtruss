package limits

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValueUsesMostSpecificPathThenProjectDefault(t *testing.T) {
	var config Config
	config.FileLines = 20
	config.Paths = []PathConfig{
		{Path: "internal/", PathConfigValues: PathConfigValues{FileLines: 24}},
		{Path: "internal/generated/", PathConfigValues: PathConfigValues{FileLines: 40}},
		{Path: "internal/generated/large.go", PathConfigValues: PathConfigValues{FileLines: 32}},
	}
	require.Equal(t, 20, config.Value(FileLines, "cmd/app/main.go", 18))
	require.Equal(t, 24, config.Value(FileLines, "internal/app.go", 18))
	require.Equal(t, 40, config.Value(FileLines, "internal/generated/other.go", 18))
	require.Equal(t, 32, config.Value(FileLines, "internal/generated/large.go", 18))
}

func TestDirectoryValueUsesMostSpecificPath(t *testing.T) {
	config := Config{Paths: []PathConfig{
		{Path: "./", PathConfigValues: PathConfigValues{PackageFiles: 20}},
		{Path: "a/", PathConfigValues: PathConfigValues{PackageFiles: 22}},
		{Path: "internal/", PathConfigValues: PathConfigValues{PackageFiles: 24}},
		{Path: "internal/demo/", PathConfigValues: PathConfigValues{PackageFiles: 40}},
		{Path: "internal/demo/child", PathConfigValues: PathConfigValues{PackageFiles: 32}},
		{Path: "internal/demo/child/", PathConfigValues: PathConfigValues{PackageFiles: 36}},
	}}
	require.NoError(t, config.Validate())
	require.Equal(t, 20, config.DirectoryValue(PackageFiles, ".", 18))
	require.Equal(t, 22, config.DirectoryValue(PackageFiles, "a", 18))
	require.Equal(t, 20, config.DirectoryValue(PackageFiles, "cmd/app", 18))
	require.Equal(t, 24, config.DirectoryValue(PackageFiles, "internal/demo2", 18))
	require.Equal(t, 40, config.DirectoryValue(PackageFiles, "internal/demo", 18))
	require.Equal(t, 32, config.DirectoryValue(PackageFiles, "internal/demo/child", 18))
	require.Equal(t, 36, config.DirectoryValue(PackageFiles, "internal/demo/child/grandchild", 18))
	require.Equal(t, 20, config.Value(PackageFiles, "root.go", 18))
	require.Equal(t, 24, config.Value(PackageFiles, "internal/demo", 18))
}

func TestValidateRejectsAmbiguousOrUncleanPaths(t *testing.T) {
	const internal = "internal/"
	for _, paths := range [][]PathConfig{
		{{Path: internal, PathConfigValues: PathConfigValues{FileLines: 1200}}, {Path: internal, PathConfigValues: PathConfigValues{FileLines: 1300}}},
		{{Path: "../internal/", PathConfigValues: PathConfigValues{FileLines: 1200}}},
		{{Path: internal, PathConfigValues: PathConfigValues{FileLines: -1}}},
		{{Path: internal}},
	} {
		require.Error(t, (Config{Paths: paths}).Validate())
	}
}

func TestCanonicalizeSortsPathOverrides(t *testing.T) {
	config := Config{Paths: []PathConfig{
		{Path: "z/", PathConfigValues: PathConfigValues{FileLines: 1200}},
		{Path: "a/", PathConfigValues: PathConfigValues{FileLines: 1100}},
	}}
	config.Canonicalize()
	require.Equal(t, []string{"a/", "z/"}, []string{config.Paths[0].Path, config.Paths[1].Path})
}
