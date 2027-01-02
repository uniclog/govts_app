// Package modules builds the independent reference WASI module for host tests.
package modules

import (
	"archive/zip"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

var once sync.Once
var code, manifest []byte
var buildErr error

func Files(t testing.TB) ([]byte, []byte) {
	t.Helper()
	once.Do(func() {
		_, source, _, _ := runtime.Caller(0)
		dir := filepath.Clean(filepath.Join(filepath.Dir(source), "../../../../modules/telegram-notifications"))
		var temp string
		temp, buildErr = os.MkdirTemp("", "sonoryx-wasm-test-")
		if buildErr != nil {
			return
		}
		out := filepath.Join(temp, "module.wasm")
		defer func() { _ = os.Remove(out); _ = os.Remove(temp) }()
		cmd := exec.Command("go", "build", "-buildvcs=false", "-trimpath", "-ldflags=-s -w", "-o", out, ".")
		cmd.Dir = dir
		for _, v := range os.Environ() {
			key, _, _ := strings.Cut(v, "=")
			if !strings.EqualFold(key, "GOOS") && !strings.EqualFold(key, "GOARCH") && !strings.EqualFold(key, "CGO_ENABLED") {
				cmd.Env = append(cmd.Env, v)
			}
		}
		cmd.Env = append(cmd.Env, "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
		var output []byte
		output, buildErr = cmd.CombinedOutput()
		if buildErr != nil {
			buildErr = &buildError{string(output)}
			return
		}
		code, buildErr = os.ReadFile(out)
		if buildErr != nil {
			return
		}
		manifest, buildErr = os.ReadFile(filepath.Join(dir, "manifest.json"))
		manifest = bytes.TrimPrefix(manifest, []byte{0xef, 0xbb, 0xbf})
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return append([]byte(nil), manifest...), append([]byte(nil), code...)
}

type buildError struct{ message string }

func (e *buildError) Error() string { return "build independent WASI module: " + e.message }
func Package(t testing.TB) []byte {
	t.Helper()
	manifest, code := Files(t)
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, data := range map[string][]byte{"manifest.json": manifest, "module.wasm": code} {
		entry, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = entry.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Compile builds an unrelated module implementation, allowing host tests to
// verify that updated behavior really comes from external executable code.
func Compile(t testing.TB, source string) []byte {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.local/module\n\ngo 1.27.1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "module.wasm")
	cmd := exec.Command("go", "build", "-buildvcs=false", "-trimpath", "-ldflags=-s -w", "-o", out, ".")
	cmd.Dir = dir
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		if !strings.EqualFold(key, "GOOS") && !strings.EqualFold(key, "GOARCH") && !strings.EqualFold(key, "CGO_ENABLED") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build independent fixture: %v\n%s", err, output)
	}
	code, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return code
}
