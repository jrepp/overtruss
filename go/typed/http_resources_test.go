package typed

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHTTPResourceChecks(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	root := t.TempDir()
	write := func(rel, src string) {
		require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte(src), 0o600))
	}
	write("go.mod", "module example.com/httpres\n\ngo 1.24\n")
	write("httpres.go", `package httpres

import (
	"encoding/json"
	"encoding/xml"
	"io"
	nethttp "net/http"
	"time"
)

type fakeResp struct{ Body io.Reader }
type Client struct{ Name string }

func bad(w nethttp.ResponseWriter, r *nethttp.Request, resp *nethttp.Response) {
	_, _ = io.ReadAll(resp.Body)
	_ = json.NewDecoder(r.Body).Decode(nil)
	_ = xml.NewDecoder(resp.Body).Decode(nil)
	_ = nethttp.DefaultClient
	_ = &nethttp.Client{}
	_ = nethttp.Client{Transport: nethttp.DefaultTransport}
}

func good(w nethttp.ResponseWriter, r *nethttp.Request, resp *nethttp.Response, fake fakeResp) {
	_, _ = io.ReadAll(io.LimitReader(resp.Body, 1024))
	_ = json.NewDecoder(nethttp.MaxBytesReader(w, r.Body, 1024)).Decode(nil)
	_, _ = io.ReadAll(fake.Body)
	_ = &nethttp.Client{Timeout: 5 * time.Second}
	_ = Client{Name: "custom"}
}
`)

	pkgs, err := Load(t.Context(), root, []string{"."})
	require.NoError(t, err)

	bodyFindings, err := Run(pkgs, []string{checkBoundedHTTPReads})
	require.NoError(t, err)
	require.Len(t, bodyFindings, 3)
	require.Equal(t, []int{15, 16, 17}, []int{bodyFindings[0].Line, bodyFindings[1].Line, bodyFindings[2].Line})

	timeoutFindings, err := Run(pkgs, []string{checkHTTPClientTimeouts})
	require.NoError(t, err)
	require.Len(t, timeoutFindings, 3)
	require.Equal(t, []int{18, 19, 20}, []int{timeoutFindings[0].Line, timeoutFindings[1].Line, timeoutFindings[2].Line})
}
