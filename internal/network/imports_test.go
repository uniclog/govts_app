package network

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const module = "uniclog.io/sonoryx/"

// TestNetworkStaysSeparate keeps the package apart from the rest of the
// project: the applications, the SDK and the client core use it, not the other
// way round. Its server and client share only the formats and
// the connection code in wire.
func TestNetworkStaysSeparate(t *testing.T) {
	const self = module + "internal/network"
	files := 0
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		files++
		parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		part, _, nested := strings.Cut(filepath.ToSlash(path), "/")
		for _, spec := range parsed.Imports {
			imported, _ := strconv.Unquote(spec.Path.Value)
			for _, forbidden := range []string{"apps/", "sdk", "internal/clientcore"} {
				if strings.HasPrefix(imported, module+forbidden) {
					t.Errorf("%s imports %s", path, imported)
				}
			}
			other, inside := strings.CutPrefix(imported, self+"/")
			if part == "tests" {
				continue // it checks the server and the client together
			}
			if inside && (!nested || part == "wire" || (other != part && other != "wire")) {
				t.Errorf("%s imports %s: the parts share only the root package and wire", path, imported)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("no files were checked")
	}
}
