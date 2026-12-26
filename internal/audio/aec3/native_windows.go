//go:build (production || aec3) && windows && amd64 && cgo

package aec3

/*
#cgo CFLAGS: -I${SRCDIR}/runtime
#cgo LDFLAGS: ${SRCDIR}/runtime/libaec3.a
#cgo LDFLAGS: -l:libstdc++.a -l:libwinpthread.a -l:libgcc_eh.a -lwinmm -ldbghelp -lbcrypt -ladvapi32 -lm
#include "aec3.h"
*/
import "C"

import (
	"errors"
	"fmt"
)

// Available reports whether this build contains the echo canceller.
const Available = true

type native struct{ handle *C.govots_aec3 }

func newNative() (*native, error) {
	handle := C.govots_aec3_new()
	if handle == nil {
		return nil, errors.New("create echo canceller")
	}
	return &native{handle}, nil
}

func (n *native) render(samples *[block]int16) error {
	if code := C.govots_aec3_render(n.handle, (*C.int16_t)(&samples[0])); code != 0 {
		return fmt.Errorf("echo canceller playback: error %d", code)
	}
	return nil
}

func (n *native) capture(samples *[block]int16) error {
	if code := C.govots_aec3_capture(n.handle, (*C.int16_t)(&samples[0])); code != 0 {
		return fmt.Errorf("echo canceller capture: error %d", code)
	}
	return nil
}

func (n *native) close() { C.govots_aec3_free(n.handle) }
