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

// coreImporters are the folders allowed to import the client core besides
// the core itself and the SDK. The list only shrinks: once it is empty the
// core moves under sdk/internal, where the compiler keeps everyone else out.
var coreImporters = []string{
	"apps/server/internal/voice", // integration tests, through clientcore/testsupport
	"apps/webgateway",            // stage 4: the web gateway moves onto the SDK
	"cmd/voice-load",             // load generator; drives the core directly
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
	allowed := append([]string{"internal/clientcore", "sdk"}, coreImporters...)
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
