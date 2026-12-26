//go:build !windows || nohotkeys

package hotkeys

const Available = false

type noopBackend struct{}

func startBackend(func(action string)) (backend, error) { return noopBackend{}, nil }

func (noopBackend) apply([]Binding) map[string]error { return nil }

func (noopBackend) close() {}
