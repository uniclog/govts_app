package filetransfer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"time"
	"uniclog.io/sonoryx/apps/server/internal/persist"
	"uniclog.io/sonoryx/internal/thumbnail"
)

// Thumbnail mode executes before flags or listeners, in a killable child process.
func ThumbnailMode() bool {
	if len(os.Args) != 3 || os.Args[1] != "--file-thumbnail" {
		return false
	}
	debug.SetMemoryLimit(256 << 20)
	if err := makeThumbnail(os.Args[2], os.Stdout); err != nil {
		os.Exit(1)
	}
	return true
}
func makeThumbnail(path string, out io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return thumbnail.Make(out, f)
}

type boundedOutput struct{ bytes.Buffer }

func (b *boundedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 512<<10 {
		return 0, errors.New("preview too large")
	}
	return b.Buffer.Write(p)
}
func (s *Server) thumbnail(ctx context.Context, a persist.FileAttachment) ([]byte, error) {
	return runThumbnail(ctx, s.blobPath(a.SHA256))
}
func runThumbnail(ctx context.Context, path string) ([]byte, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--file-thumbnail", path)
	hideProcess(cmd)
	var out boundedOutput
	cmd.Stdout = &out
	if err = cmd.Run(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
