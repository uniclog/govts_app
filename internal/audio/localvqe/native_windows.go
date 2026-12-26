//go:build localvqe && windows && amd64 && cgo

package localvqe

/*
#cgo CFLAGS: -I${SRCDIR}/runtime -DLOCALVQE_BUILD
#cgo LDFLAGS: ${SRCDIR}/runtime/liblocalvqe.a ${SRCDIR}/runtime/ggml.a ${SRCDIR}/runtime/ggml-cpu.a ${SRCDIR}/runtime/ggml-base.a
#cgo LDFLAGS: -l:libstdc++.a -l:libwinpthread.a -l:libgcc_eh.a -lm
#include <stdlib.h>
#include "localvqe_api.h"
*/
import "C"

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/cpu"
)

const Compiled = true

//go:embed runtime/localvqe-pi-v1-49k-f32.gguf
var fullModel []byte

//go:embed runtime/localvqe-pi-aec-v1-49k-f32.gguf
var echoModel []byte

func Available() bool {
	return cpu.X86.HasAVX2 && cpu.X86.HasFMA && cpu.X86.HasF16C && cpu.X86.HasBMI2
}

type model struct {
	handle C.localvqe_ctx_t
}

func loadModel(denoise bool) (*model, error) {
	weights := echoModel
	if denoise {
		weights = fullModel
	}
	// LocalVQE takes a GGUF pathname. It reads the weights during construction.
	file, err := os.CreateTemp("", "sonoryx-*.gguf")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(weights)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return nil, errors.Join(err, closeErr)
	}
	path := C.CString(file.Name())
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
		return nil, errors.New("load GTCRN-AEC model")
	}
	if C.localvqe_sample_rate(handle) != 16000 || C.localvqe_hop_length(handle) != hop {
		C.localvqe_free(handle)
		return nil, errors.New("unexpected LocalVQE audio format")
	}
	return &model{handle: handle}, nil
}

func (m *model) process(mic, ref, out *[hop]int16) error {
	code := C.localvqe_process_frame_s16(m.handle, (*C.int16_t)(&mic[0]), (*C.int16_t)(&ref[0]), hop, (*C.int16_t)(&out[0]))
	if code != 0 {
		return fmt.Errorf("LocalVQE frame %d: %s", code, C.GoString(C.localvqe_last_error(m.handle)))
	}
	return nil
}

func (m *model) reset() { C.localvqe_reset(m.handle) }
func (m *model) close() { C.localvqe_free(m.handle) }
