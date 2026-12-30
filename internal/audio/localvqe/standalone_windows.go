//go:build production && standalone && windows && amd64 && cgo

package localvqe

/*
#cgo CFLAGS: -I${SRCDIR}/runtime -DLOCALVQE_BUILD
#cgo LDFLAGS: ${SRCDIR}/runtime/liblocalvqe_static.a ${SRCDIR}/runtime/ggml.a ${SRCDIR}/runtime/ggml-cpu.a ${SRCDIR}/runtime/ggml-base.a
#cgo LDFLAGS: -l:libstdc++.a -l:libwinpthread.a -l:libgcc_eh.a -lm
#include <stdlib.h>
#include "localvqe_api.h"
*/
import "C"

import (
	_ "embed"
	"errors"
	"fmt"
	"unsafe"
)

//go:embed runtime/localvqe-pi-v1-49k-f32.gguf
var weights []byte

func Available() bool { return Supported() }

func Load(string, []byte) error {
	return errors.New("LocalVQE is built into the standalone client")
}

type model struct {
	handle C.localvqe_ctx_t
}

func loadModel() (*model, error) {
	return withModelFile(weights, openModel)
}

func openModel(name string) (*model, error) {
	path := C.CString(name)
	defer C.free(unsafe.Pointer(path))
	options := C.localvqe_options_new()
	if options == 0 {
		return nil, errors.New("create LocalVQE options")
	}
	defer C.localvqe_options_free(options)
	if C.localvqe_options_set_model_path(options, path) != 0 || C.localvqe_options_set_threads(options, 1) != 0 {
		return nil, errors.New("configure LocalVQE")
	}
	handle := C.localvqe_new_with_options(options)
	if handle == 0 {
		return nil, errors.New("load the GTCRN model")
	}
	if C.localvqe_sample_rate(handle) != 16000 || C.localvqe_hop_length(handle) != hop {
		C.localvqe_free(handle)
		return nil, errors.New("unexpected LocalVQE audio format")
	}
	return &model{handle: handle}, nil
}

func (m *model) process(mic, out *[hop]int16) error {
	code := C.localvqe_process_frame_s16(m.handle, (*C.int16_t)(&mic[0]), (*C.int16_t)(&silence[0]), hop, (*C.int16_t)(&out[0]))
	if code != 0 {
		return fmt.Errorf("LocalVQE frame %d: %s", code, C.GoString(C.localvqe_last_error(m.handle)))
	}
	return nil
}

func (m *model) reset() { C.localvqe_reset(m.handle) }
func (m *model) close() { C.localvqe_free(m.handle) }
