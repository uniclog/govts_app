package clientupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"

	"uniclog.io/sonoryx/internal/appversion"
	"uniclog.io/sonoryx/internal/audio/localvqe"
	"uniclog.io/sonoryx/internal/updatemanifest"
)

const maxLocalVQESize = 32 << 20

var ErrLocalVQEMissing = errors.New("LocalVQE package missing from this release")

// LocalVQE uses the desktop release key and the exact installed version.
// A newer GitHub release may have a different native ABI.
type LocalVQE struct {
	provider  *provider
	directory string
	version   string
}

func NewLocalVQE(profile, publicKey string) *LocalVQE {
	if !localvqe.Supported() || localvqe.Available() {
		return nil
	}
	p, err := newProvider(publicKey)
	if err != nil {
		log.Printf("LocalVQE: %v", err)
		return nil
	}
	version := appversion.ClientVersion
	module := &LocalVQE{provider: p, directory: filepath.Join(profile, "modules", version), version: version}
	// Restore before the SDK applies the saved filter. A missing module is
	// downloaded in the background after startup.
	if err := module.restore(); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("LocalVQE cache: %v", err)
	}
	return module
}

func (m *LocalVQE) verify(data []byte) (updatemanifest.Manifest, error) {
	manifest, err := updatemanifest.VerifyAs(data, m.provider.key, updatemanifest.LocalVQE)
	if err != nil {
		return manifest, err
	}
	if manifest.Version != m.version || manifest.Size > maxLocalVQESize {
		return manifest, errors.New("incompatible LocalVQE package")
	}
	return manifest, nil
}

func (m *LocalVQE) restore() error {
	file, err := os.Open(filepath.Join(m.directory, updatemanifest.LocalVQESignature))
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxManifestSize+1))
	if err != nil {
		return err
	}
	if len(data) > maxManifestSize {
		return errors.New("oversized LocalVQE signature")
	}
	manifest, err := m.verify(data)
	if err != nil {
		return err
	}
	if err := localvqe.Load(filepath.Join(m.directory, updatemanifest.LocalVQE), manifest.Digest); err != nil {
		return err
	}
	m.removeOther()
	return nil
}

// removeOther deletes the modules of other client versions. A module still
// loaded by another client stays until a later start.
func (m *LocalVQE) removeOther() {
	modules := filepath.Dir(m.directory)
	entries, err := os.ReadDir(modules)
	if err != nil {
		log.Printf("LocalVQE cleanup: %v", err)
		return
	}
	for _, entry := range entries {
		if _, err := appversion.Parse(entry.Name()); err != nil || !entry.IsDir() || entry.Name() == m.version {
			continue
		}
		if err := os.RemoveAll(filepath.Join(modules, entry.Name())); err != nil {
			log.Printf("LocalVQE cleanup: %v", err)
		}
	}
}

func (m *LocalVQE) Download(ctx context.Context, progress func(int64, int64)) error {
	if err := m.download(ctx, progress); err != nil {
		if errors.Is(err, errAssetNotFound) {
			return ErrLocalVQEMissing
		}
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.restore()
}

func (m *LocalVQE) download(ctx context.Context, progress func(int64, int64)) error {
	base := "https://github.com/" + repository + "/releases/download/v" + m.version + "/"
	signature, err := m.provider.readManifest(ctx, base+updatemanifest.LocalVQESignature)
	if err != nil {
		return err
	}
	manifest, err := m.verify(signature)
	if err != nil {
		return err
	}
	body, err := m.provider.open(ctx, base+updatemanifest.LocalVQE, manifest.Size)
	if err != nil {
		return err
	}
	defer body.Close()
	if err := os.MkdirAll(m.directory, 0700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(m.directory, ".download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	path := filepath.Join(staging, updatemanifest.LocalVQE)
	dll, err := os.Create(path)
	if err != nil {
		return err
	}
	hash := sha256.New()
	err = copyArtifact(io.MultiWriter(dll, hash), body, manifest.Size, progress)
	if err = errors.Join(err, dll.Close()); err != nil {
		return err
	}
	if !bytes.Equal(hash.Sum(nil), manifest.Digest) {
		return errors.New("invalid LocalVQE digest")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A cached pair is usable only if the DLL matches its signed digest.
	if err := os.WriteFile(filepath.Join(staging, updatemanifest.LocalVQESignature), signature, 0600); err != nil {
		return err
	}
	for _, name := range []string{updatemanifest.LocalVQESignature, updatemanifest.LocalVQE} {
		if err := os.Rename(filepath.Join(staging, name), filepath.Join(m.directory, name)); err != nil {
			return err
		}
	}
	return nil
}
