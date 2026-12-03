package arch

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/jrepp/overtruss/go/scan"
)

// WriteGraph writes the current dependency graph as a reviewable snapshot. The
// graph already carries its own overtruss/go-import-graph/v1 schema, so the
// file is self-describing and can be diffed across commits.
func WriteGraph(w io.Writer, graph scan.DependencyGraph) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(graph); err != nil {
		return fmt.Errorf("write graph snapshot: %w", err)
	}
	return nil
}
