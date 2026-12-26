//go:build (!production && !aec3) || !windows || !amd64 || !cgo

package aec3

import "errors"

// Available reports whether this build contains the echo canceller.
const Available = false

type native struct{}

func newNative() (*native, error)           { return nil, errors.New("built without echo cancellation") }
func (*native) render(*[block]int16) error  { return nil }
func (*native) capture(*[block]int16) error { return nil }
func (*native) close()                      {}
