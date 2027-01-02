package modules

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	api "uniclog.io/sonoryx/sdk/modules"
)

func artifact(entry installed) string {
	return filepath.Join(entry.Manifest.ID, "versions", entry.Manifest.Version+"-"+entry.Digest)
}
func (m *Manager) code(entry installed) ([]byte, error) {
	if validateManifest(entry.Manifest) != nil || len(entry.Digest) != 64 || len(entry.CodeHash) != 64 {
		return nil, errors.New("module_package_upgrade_required")
	}
	if _, err := hex.DecodeString(entry.Digest); err != nil {
		return nil, errors.New("module_artifact_invalid")
	}
	root, err := os.OpenRoot(m.directory)
	if err != nil {
		return nil, errors.New("module_artifact_missing")
	}
	defer root.Close()
	file, err := root.Open(filepath.Join(artifact(entry), "module.wasm"))
	if err != nil {
		return nil, errors.New("module_artifact_missing")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > api.MaxWASMBytes {
		return nil, errors.New("module_artifact_invalid")
	}
	code, err := io.ReadAll(io.LimitReader(file, api.MaxWASMBytes+1))
	if err != nil || len(code) > api.MaxWASMBytes {
		return nil, errors.New("module_artifact_invalid")
	}
	digest := sha256.Sum256(code)
	if hex.EncodeToString(digest[:]) != entry.CodeHash {
		return nil, errors.New("module_artifact_changed")
	}
	return code, nil
}

// Store immutable version artifacts before the database points to them. The
// database remains the single active-version pointer, so failed updates retain
// the previous executable/settings. All filesystem operations stay rooted.
func (m *Manager) stage(ctx context.Context, b bundle) (installed, bool, error) {
	entry := installed{Manifest: b.Manifest, Digest: b.Digest, CodeHash: b.CodeHash}
	root, err := os.OpenRoot(m.directory)
	if err != nil {
		return entry, false, err
	}
	defer root.Close()
	if _, err := root.Stat(artifact(entry)); err == nil {
		_, err = m.code(entry)
		return entry, false, err
	}
	if err = root.MkdirAll(filepath.Dir(artifact(entry)), 0700); err != nil {
		return entry, false, err
	}
	var random [12]byte
	if _, err = rand.Read(random[:]); err != nil {
		return entry, false, err
	}
	staging := ".install-" + hex.EncodeToString(random[:])
	if err = root.Mkdir(staging, 0700); err != nil {
		return entry, false, err
	}
	defer func() {
		_ = root.Remove(filepath.Join(staging, "manifest.json"))
		_ = root.Remove(filepath.Join(staging, "module.wasm"))
		_ = root.Remove(staging)
	}()
	manifest, _ := json.Marshal(b.Manifest)
	for name, data := range map[string][]byte{"manifest.json": manifest, "module.wasm": b.Code} {
		file, err := root.OpenFile(filepath.Join(staging, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return entry, false, err
		}
		_, err = file.Write(data)
		if err == nil {
			err = file.Sync()
		}
		closeErr := file.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			return entry, false, err
		}
	}
	if err = ctx.Err(); err != nil {
		return entry, false, err
	}
	if err = root.Rename(staging, artifact(entry)); err != nil {
		return entry, false, err
	}
	return entry, true, nil
}

// Remove only the two known files of a verified artifact; never recursively
// remove a user-controlled directory (the module source may also live here).
func (m *Manager) removeArtifact(entry installed) {
	if validateManifest(entry.Manifest) != nil || len(entry.Digest) != 64 {
		return
	}
	if _, err := hex.DecodeString(entry.Digest); err != nil {
		return
	}
	root, err := os.OpenRoot(m.directory)
	if err != nil {
		return
	}
	defer root.Close()
	_ = root.Remove(filepath.Join(artifact(entry), "module.wasm"))
	_ = root.Remove(filepath.Join(artifact(entry), "manifest.json"))
	_ = root.Remove(artifact(entry))
}
