package sdk

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const corePath = "uniclog.io/sonoryx/internal/clientcore"

// alwaysAllowed may import the client core: the core itself, the SDK, and
// cmd/, the repository's own utilities (load generator and others), which
// are never published and may drive the core directly.
var alwaysAllowed = []string{"internal/clientcore", "sdk", "cmd"}

// coreImporters are the other folders allowed to import the client core.
// Each must still use it: the list only shrinks.
var coreImporters = []string{
	"apps/server/internal/voice", // integration tests, through clientcore/testsupport
}

// TestOnlyTheSDKImportsTheCore keeps applications on the public SDK: a new
// direct import of the client core fails here.
func TestOnlyTheSDKImportsTheCore(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repository root not found: %v", err)
	}
	allowed := append(append([]string(nil), alwaysAllowed...), coreImporters...)
	used := map[string]bool{}
	files := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "node_modules", "vendor", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		parsed, err := parser.ParseFile(files, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(root, path)
		relative = filepath.ToSlash(relative)
		for _, spec := range parsed.Imports {
			imported, _ := strconv.Unquote(spec.Path.Value)
			if imported != corePath && !strings.HasPrefix(imported, corePath+"/") {
				continue
			}
			owner := ""
			for _, prefix := range allowed {
				if relative == prefix || strings.HasPrefix(relative, prefix+"/") {
					owner = prefix
					break
				}
			}
			if owner == "" {
				t.Errorf("%s imports %s: use package sdk instead", relative, imported)
				continue
			}
			used[owner] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, prefix := range coreImporters {
		if !used[prefix] {
			t.Errorf("%s no longer imports the core: remove it from coreImporters", prefix)
		}
	}
}
