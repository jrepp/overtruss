package typed

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidatedBoundaryDecode(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	root := t.TempDir()
	write := func(rel, src string) {
		require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte(src), 0o600))
	}
	write("go.mod", "module example.com/apicontract\n\ngo 1.24\n")
	write("handler.go", `package apicontract

import (
	"encoding/json"
	"io"
	"net/http"
)

type CreateReq struct {
	Name string
}

func (r CreateReq) Validate() error { return nil }

func validateReq(r CreateReq) error { return nil }

func badHandler(w http.ResponseWriter, r *http.Request) {
	var req CreateReq
	_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req)
}

func badUnmarshalHandler(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
	var req CreateReq
	_ = json.Unmarshal(raw, &req)
}

func goodMethodValidated(w http.ResponseWriter, r *http.Request) {
	var req CreateReq
	_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req)
	_ = req.Validate()
}

func goodFuncValidated(w http.ResponseWriter, r *http.Request) {
	var req CreateReq
	_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req)
	_ = validateReq(req)
}

func nonHandlerHelper(raw []byte) CreateReq {
	var req CreateReq
	_ = json.Unmarshal(raw, &req)
	return req
}
`)

	pkgs, err := Load(t.Context(), root, []string{"."})
	require.NoError(t, err)

	findings, err := Run(pkgs, []string{checkValidatedBoundaryDecode})
	require.NoError(t, err)
	require.Len(t, findings, 2)
	require.Equal(t, []int{19, 25}, []int{findings[0].Line, findings[1].Line})
}
