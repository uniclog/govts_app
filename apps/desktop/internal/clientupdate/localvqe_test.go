package clientupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"uniclog.io/sonoryx/internal/updatemanifest"
)

type releaseAssets map[string][]byte

func (assets releaseAssets) RoundTrip(req *http.Request) (*http.Response, error) {
	data, ok := assets[req.URL.String()]
	status := http.StatusOK
	if !ok {
		status = http.StatusNotFound
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data))}, nil
}

func TestLocalVQEPackage(t *testing.T) {
	key, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	const version = "0.22.1"
	const base = "https://github.com/uniclog/govts_app/releases/download/v" + version + "/"
	data := bytes.Repeat([]byte{1, 2, 3}, 50000)
	sign := func(version string) []byte {
		result, err := updatemanifest.Sign(version, updatemanifest.LocalVQE, data, private)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	signature := sign(version)
	t.Run("missing release asset", func(t *testing.T) {
		m := &LocalVQE{provider: &provider{key: key, client: &http.Client{Transport: releaseAssets{}}}, directory: t.TempDir(), version: version}
		if err := m.Download(t.Context(), func(int64, int64) {}); !errors.Is(err, ErrLocalVQEMissing) {
			t.Fatalf("missing asset: %v", err)
		}
	})
	for _, test := range []struct {
		name              string
		manifest, payload []byte
		valid             bool
	}{
		{"valid", signature, data, true},
		{"wrong version", sign("0.22.0"), data, false},
		{"tampered signature", bytes.Replace(signature, []byte(`"signature":"`), []byte(`"signature":"A`), 1), data, false},
		{"wrong content", signature, bytes.Repeat([]byte{3, 2, 1}, 50000), false},
		{"truncated", signature, data[:len(data)-1], false},
	} {
		t.Run(test.name, func(t *testing.T) {
			assets := releaseAssets{base + updatemanifest.LocalVQESignature: test.manifest, base + updatemanifest.LocalVQE: test.payload}
			m := &LocalVQE{provider: &provider{key: key, client: &http.Client{Transport: assets}}, directory: t.TempDir(), version: version}
			var progress int64
			err := m.download(t.Context(), func(written, total int64) { progress = written })
			files, readErr := os.ReadDir(m.directory)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if !test.valid {
				if err == nil || len(files) != 0 {
					t.Fatalf("invalid package left files: %v, %v", err, files)
				}
				return
			}
			if err != nil || len(files) != 2 || progress != int64(len(data)) {
				t.Fatalf("download: %v, files: %v, progress: %d", err, files, progress)
			}
			path := filepath.Join(m.directory, updatemanifest.LocalVQESignature)
			if err := os.WriteFile(path, sign("0.22.0"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := m.restore(); err == nil {
				t.Fatal("accepted a cached signature for a different version")
			}
		})
	}
}

func TestLocalVQERemovesOtherVersions(t *testing.T) {
	modules := t.TempDir()
	for _, name := range []string{"0.22.0", "0.22.1", "0.23.0", "other"} {
		if err := os.Mkdir(filepath.Join(modules, name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(modules, name, updatemanifest.LocalVQE), []byte("dll"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := &LocalVQE{directory: filepath.Join(modules, "0.22.1"), version: "0.22.1"}
	m.removeOther()
	left, err := filepath.Glob(filepath.Join(modules, "*", updatemanifest.LocalVQE))
	want := []string{filepath.Join(modules, "0.22.1", updatemanifest.LocalVQE), filepath.Join(modules, "other", updatemanifest.LocalVQE)}
	if err != nil || !slices.Equal(left, want) {
		t.Fatalf("left %v, %v; want %v", left, err, want)
	}
}

func TestLocalVQECancel(t *testing.T) {
	key, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	const base = "https://github.com/uniclog/govts_app/releases/download/v0.22.1/"
	data := make([]byte, 150000)
	manifest, err := updatemanifest.Sign("0.22.1", updatemanifest.LocalVQE, data, private)
	if err != nil {
		t.Fatal(err)
	}
	assets := releaseAssets{base + updatemanifest.LocalVQESignature: manifest, base + updatemanifest.LocalVQE: data}
	m := &LocalVQE{provider: &provider{key: key, client: &http.Client{Transport: assets}}, directory: t.TempDir(), version: "0.22.1"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := m.download(ctx, func(written, total int64) { cancel() }); err != context.Canceled {
		t.Fatalf("download: %v", err)
	}
	if files, err := os.ReadDir(m.directory); err != nil || len(files) != 0 {
		t.Fatalf("partial cache: %v, %v", files, err)
	}
}
