package main

import (
	"errors"
	"fmt"
	"io"
	"math/rand"
	"path"
	"sort"
	"strings"
)

type sampledCommit struct {
	sha, subject      string
	production, tests []string
}

type localitySample struct {
	head       string
	seed       int64
	population int
	commits    []sampledCommit
}

// sampleHistory samples commits, not logical changes. Git's NUL-delimited
// output preserves path names including whitespace and newlines. Git places
// an empty field and newline between formatted commit metadata and paths; an
// empty field also marks the next commit or the final terminator.
func sampleHistory(git gitFunc, head string, count int, seed int64) (localitySample, error) {
	result := localitySample{head: head, seed: seed}
	out, err := git("log", "--no-merges", "--topo-order", "--format=%x00%H%x00%s%x00", "--name-only", "-z", "--no-renames", head, "--")
	if err != nil {
		return result, err
	}
	parts := strings.Split(out, "\x00")
	var eligible []sampledCommit
	for i := 0; i < len(parts); {
		if parts[i] != "" || i+2 >= len(parts) || parts[i+1] == "" {
			return result, errors.New("unexpected git log output")
		}
		c := sampledCommit{sha: parts[i+1], subject: parts[i+2]}
		i += 3
		if i >= len(parts) || parts[i] != "" {
			return result, errors.New("unexpected git log path separator")
		}
		i++
		if i < len(parts) {
			parts[i] = strings.TrimPrefix(parts[i], "\n")
		}
		for i < len(parts) && parts[i] != "" {
			p := parts[i]
			if sourcePath(p) {
				if testPath(p) {
					c.tests = append(c.tests, p)
				} else {
					c.production = append(c.production, p)
				}
			}
			i++
		}
		if len(c.production)+len(c.tests) > 0 {
			eligible = append(eligible, c)
		}
		if i == len(parts)-1 {
			break
		}
	}
	result.population = len(eligible)
	if count > len(eligible) {
		return result, fmt.Errorf("requested %d samples but only %d commits are eligible", count, len(eligible))
	}
	rng := rand.New(rand.NewSource(seed))
	for _, idx := range rng.Perm(len(eligible))[:count] {
		result.commits = append(result.commits, eligible[idx])
	}
	return result, nil
}

func sourcePath(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".go", ".c", ".h", ".cc", ".cpp", ".hpp", ".rs", ".py", ".js", ".jsx", ".ts", ".tsx", ".java", ".kt", ".swift", ".rb", ".sh", ".sql":
		return true
	}
	return false
}

func testPath(p string) bool {
	p = strings.ToLower(p)
	for _, component := range strings.Split(p, "/") {
		switch component {
		case "test", "tests", "testdata", "fixtures", "__tests__":
			return true
		}
	}
	base := path.Base(p)
	return strings.Contains(base, "_test.") || strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") || strings.HasPrefix(base, "test_")
}

func units(paths []string) []string {
	set := make(map[string]bool)
	for _, p := range paths {
		set[path.Dir(p)] = true
	}
	result := make([]string, 0, len(set))
	for p := range set {
		result = append(result, p)
	}
	sort.Strings(result)
	return result
}

func writeLocalitySample(w io.Writer, s localitySample, details bool) {
	say(w, "\nCHANGE LOCALITY SAMPLE\n  HEAD: %s\n  seed: %d; sampled: %d of %d eligible commits\n", s.head, s.seed, len(s.commits), s.population)
	say(w, "  population: non-merge commits in locally available history reachable from HEAD that change at least one recognized source path (including tests); renames count as deletion and addition.\n")
	say(w, "  source extensions: .go .c .h .cc .cpp .hpp .rs .py .js .jsx .ts .tsx .java .kt .swift .rb .sh .sql\n")
	say(w, "  units are path directories; test-like paths use test/testdata/fixture directory or test filename conventions.\n")
	say(w, "  commits approximate changes; directory grouping does not trace semantic ownership. This descriptive sample cannot establish a blocking threshold.\n")
	hist := make(map[int]int)
	for _, c := range s.commits {
		hist[len(units(c.production))]++
	}
	keys := make([]int, 0, len(hist))
	for k := range hist {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	say(w, "  histogram: distinct production directories -> commits\n")
	for _, k := range keys {
		say(w, "    %d -> %d\n", k, hist[k])
	}
	if !details {
		return
	}
	for _, c := range s.commits {
		say(w, "\n  %s %s\n", c.sha, reportField(c.subject))
		for _, group := range []struct {
			name  string
			paths []string
		}{{"production", c.production}, {"test-like", c.tests}} {
			say(w, "    %s: %d paths, %d directories\n", group.name, len(group.paths), len(units(group.paths)))
			for _, unit := range units(group.paths) {
				say(w, "      %s/\n", reportField(unit))
				for _, p := range group.paths {
					if path.Dir(p) == unit {
						say(w, "        %q\n", p)
					}
				}
			}
		}
	}
}
