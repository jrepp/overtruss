package typed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHTTPClientTimeoutConstantValuesAndScope(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/timeouts\n\ngo 1.24\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "client.go"), []byte(`package client
import (
  h "net/http"
  "time"
)
type Alias = h.Client
type AnotherAlias = Alias
type Lookalike struct { Timeout time.Duration }
const disabled = time.Duration(0)
const backwards = -500 * time.Millisecond
func bad() {
  _ = &h.Client{Timeout: 0}
  _ = &Alias{}
  _ = []*AnotherAlias{{Timeout: -time.Second}}
  _ = h.Client{nil, nil, nil, disabled}
  _ = AnotherAlias{Timeout: backwards}
}
func positive() {
  _ = &AnotherAlias{Timeout: time.Nanosecond}
  _ = h.Client{nil, nil, nil, time.Second}
}
func unknown(timeout time.Duration) {
  _ = &h.Client{Timeout: timeout}
}
func notHTTP() {
  _ = &Lookalike{}
  _ = &Lookalike{Timeout: 0}
}
`), 0o600))
	pkgs, err := Load(t.Context(), root, []string{"."})
	require.NoError(t, err)
	findings, err := Run(pkgs, []string{checkHTTPClientTimeouts})
	require.NoError(t, err)
	require.Len(t, findings, 5)
	var omitted, nonpositive int
	for _, finding := range findings {
		require.Equal(t, "client.go", finding.File)
		if strings.Contains(finding.Message, "omits Timeout") {
			omitted++
		}
		if strings.Contains(finding.Message, "non-positive constant") {
			nonpositive++
		}
	}
	require.Equal(t, 1, omitted)
	require.Equal(t, 4, nonpositive)
}
