package trussmap

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jrepp/overtruss/truss"
)

// The viewer holds one empty script element per slot; Render fills them.
const (
	bundleSlot = `<script type="application/json" id="overtruss-map">`
	manualSlot = `<script type="application/json" id="overtruss-manual">`
	slotClose  = `</script>`
)

// languagePattern is the form a bundle's language takes, as the schema
// fixes it.
var languagePattern = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// Render fills the viewer's two slots: the bundle, and the manual as a JSON
// string. encoding/json escapes "<" as <, so no text in either can close
// the script element it sits in.
func Render(b Bundle, manual []byte) ([]byte, error) {
	data, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	examples, err := json.Marshal(string(manual))
	if err != nil {
		return nil, err
	}
	page := string(truss.MapPage())
	for _, slot := range []struct {
		open    string
		content []byte
	}{{bundleSlot, data}, {manualSlot, examples}} {
		if strings.Count(page, slot.open+slotClose) != 1 {
			return nil, fmt.Errorf("the map viewer must hold exactly one empty %s", slot.open)
		}
		page = strings.Replace(page, slot.open+slotClose, slot.open+string(slot.content)+slotClose, 1)
	}
	return []byte(page), nil
}

// WritePage replaces file with page, through a temporary file beside it.
func WritePage(file string, page []byte) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".map-*.html")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, writeErr := tmp.Write(page)
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), file)
}

// ReadBundle reads a bundle another CLI wrote, such as the one
// `overtruss-rust map` writes, and checks the fields the core relies on.
// The full contract is truss/schema/map-v1.schema.json.
func ReadBundle(file string) (Bundle, error) {
	raw, err := os.ReadFile(filepath.Clean(file))
	if err != nil {
		return Bundle{}, err
	}
	var b Bundle
	if err := json.Unmarshal(raw, &b); err != nil {
		return Bundle{}, fmt.Errorf("%s: %w", file, err)
	}
	switch {
	case b.Schema != Schema:
		return Bundle{}, fmt.Errorf("%s: schema %q, want %q", file, b.Schema, Schema)
	case !languagePattern.MatchString(string(b.Language)):
		return Bundle{}, fmt.Errorf("%s: language %q is not a truss code segment", file, b.Language)
	case b.Project == "" || b.Result == nil:
		return Bundle{}, fmt.Errorf("%s: a bundle needs a project and a result", file)
	}
	return b, nil
}
