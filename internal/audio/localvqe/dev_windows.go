//go:build localvqe && !production && !standalone && windows && amd64 && cgo

package localvqe

import (
	_ "embed"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"strings"
)

//go:embed runtime/LocalVQE.sha256
var developmentDigest string

// The explicit development tag uses the DLL prepared alongside the dev client.
func init() {
	if !Supported() {
		return
	}
	executable, err := os.Executable()
	if err != nil {
		return
	}
	path := filepath.Join(filepath.Dir(executable), "localvqe", "LocalVQE.dll")
	digest, err := hex.DecodeString(strings.TrimSpace(developmentDigest))
	if err == nil {
		err = Load(path, digest)
	}
	if err != nil && !os.IsNotExist(err) {
		log.Printf("LocalVQE development module: %v", err)
	}
}
