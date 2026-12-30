//go:build (production || localvqe) && !standalone && windows && amd64 && cgo

package localvqe

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

type library struct {
	weights                                             []byte
	optionsNew, optionsFree, setPath, setThreads        *windows.Proc
	create, sampleRate, hopLength, process, reset, free *windows.Proc
}

// Keep the module mapped for the lifetime of all recorders and preview workers.
var installed atomic.Pointer[library]

func Available() bool { return installed.Load() != nil }

// Load receives an absolute path to the verified release artifact.
func Load(path string, digest []byte) error {
	if !Supported() || !filepath.IsAbs(path) {
		return errors.New("unsupported LocalVQE platform or path")
	}
	if Available() {
		return nil
	}
	// Deny writes and replacement between verifying the bytes and mapping the DLL.
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	fd, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, io.LimitReader(file, 32<<20+1)); err != nil {
		return err
	}
	if !bytes.Equal(hash.Sum(nil), digest) {
		return errors.New("invalid LocalVQE digest")
	}
	handle, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return err
	}
	dll := &windows.DLL{Name: path, Handle: handle}
	lib := &library{}
	for name, proc := range map[string]**windows.Proc{
		"options_new": &lib.optionsNew, "options_free": &lib.optionsFree,
		"options_set_model_path": &lib.setPath, "options_set_threads": &lib.setThreads,
		"new_with_options": &lib.create, "sample_rate": &lib.sampleRate, "hop_length": &lib.hopLength,
		"process_frame_s16": &lib.process, "reset": &lib.reset, "free": &lib.free,
	} {
		*proc, err = dll.FindProc("localvqe_" + name)
		if err != nil {
			dll.Release()
			return err
		}
	}
	resource, err := windows.FindResource(handle, windows.ResourceID(1), windows.RT_RCDATA)
	if err == nil {
		lib.weights, err = windows.LoadResourceData(handle, resource)
	}
	if err != nil || len(lib.weights) == 0 {
		dll.Release()
		return errors.New("missing LocalVQE model")
	}
	if !installed.CompareAndSwap(nil, lib) {
		dll.Release()
	}
	return nil
}

type model struct {
	lib    *library
	handle uintptr
}

func loadModel() (*model, error) {
	lib := installed.Load()
	if lib == nil {
		return nil, errors.New("LocalVQE is unavailable")
	}
	return withModelFile(lib.weights, func(name string) (*model, error) {
		return lib.openModel(name)
	})
}

func (lib *library) openModel(name string) (*model, error) {
	path, err := windows.BytePtrFromString(name)
	if err != nil {
		return nil, err
	}
	options, _, _ := lib.optionsNew.Call()
	if options == 0 {
		return nil, errors.New("create LocalVQE options")
	}
	defer lib.optionsFree.Call(options)
	pathResult, _, _ := lib.setPath.Call(options, uintptr(unsafe.Pointer(path)))
	threadsResult, _, _ := lib.setThreads.Call(options, 1)
	if pathResult != 0 || threadsResult != 0 {
		return nil, errors.New("configure LocalVQE")
	}
	handle, _, _ := lib.create.Call(options)
	if handle == 0 {
		return nil, errors.New("load the GTCRN model")
	}
	rate, _, _ := lib.sampleRate.Call(handle)
	length, _, _ := lib.hopLength.Call(handle)
	if rate != 16000 || length != hop {
		lib.free.Call(handle)
		return nil, errors.New("unexpected LocalVQE audio format")
	}
	return &model{lib: lib, handle: handle}, nil
}

func (m *model) process(mic, out *[hop]int16) error {
	code, _, _ := m.lib.process.Call(m.handle, uintptr(unsafe.Pointer(mic)),
		uintptr(unsafe.Pointer(&silence)), hop, uintptr(unsafe.Pointer(out)))
	if code != 0 {
		return fmt.Errorf("LocalVQE frame %d", int32(code))
	}
	return nil
}

func (m *model) reset() { m.lib.reset.Call(m.handle) }
func (m *model) close() { m.lib.free.Call(m.handle) }
