// Package modules defines independently versioned WASI modules and their JSON
// command ABI. A module reads one Invocation from stdin, writes one Result to
// stdout and exits. Actions: probe, validate, deliver, test, response. Only
// deliver/test may request HTTP; the host checks declared network permissions
// and calls response with the bounded reply. No filesystem, env or sockets.
package modules

import (
	"time"

	"uniclog.io/sonoryx/sdk/subscribe"
)

const APIVersion = 2
const MaxPackageBytes = 8 << 20
const MaxWASMBytes = 16 << 20

// AdminTimeout allows for release metadata, ZIP download, compilation and validation.
const AdminTimeout = 2 * time.Minute

// Field describes a setting in the administration form. Defaults and saved
// values are strings for every kind, including checkbox and number.
type Field struct {
	Key      string        `json:"key"`
	Label    string        `json:"label"`
	Kind     string        `json:"kind"`
	Default  string        `json:"default,omitempty"`
	Required bool          `json:"required,omitempty"`
	Options  []FieldOption `json:"options,omitempty"` // select
	Min      *float64      `json:"min,omitempty"`     // number
	Max      *float64      `json:"max,omitempty"`     // number
	Step     *float64      `json:"step,omitempty"`    // number, relative to min or zero
}

type FieldOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}
type Manifest struct {
	APIVersion int               `json:"apiVersion"`
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Version    string            `json:"version"`
	Runtime    string            `json:"runtime"`
	Entrypoint string            `json:"entrypoint"`
	Events     []subscribe.Kind  `json:"events"`
	Network    []string          `json:"network"`
	Fields     []Field           `json:"fields"`
	Errors     map[string]string `json:"errors,omitempty"`
}
type Settings struct {
	Enabled bool `json:"enabled"`
	// Omitted/empty secrets retain their saved values. Secrets are never returned.
	Values          map[string]string `json:"values"`
	CooldownSeconds int               `json:"cooldownSeconds"`
}
type Request struct {
	Action   string    `json:"action"`
	ID       string    `json:"id,omitempty"`
	URL      string    `json:"url,omitempty"`
	Package  []byte    `json:"package,omitempty"`
	Settings *Settings `json:"settings,omitempty"`
}
type Module struct {
	Manifest        Manifest          `json:"manifest"`
	Enabled         bool              `json:"enabled"`
	Values          map[string]string `json:"values"`
	Secrets         map[string]bool   `json:"secrets"`
	CooldownSeconds int               `json:"cooldownSeconds"`
	Pending         int               `json:"pending"`
	LastError       string            `json:"lastError"`
	LastSentMS      int64             `json:"lastSentMs"`
}
type View struct {
	Modules []Module `json:"modules"`
	Error   string   `json:"error"`
}
type Invocation struct {
	APIVersion int               `json:"apiVersion"`
	Action     string            `json:"action"`
	Settings   map[string]string `json:"settings,omitempty"`
	Event      *subscribe.Event  `json:"event,omitempty"`
	Response   *HTTPResponse     `json:"response,omitempty"`
}
type HTTPRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
}
type HTTPResponse struct {
	Status       int    `json:"status"`
	Body         string `json:"body"`
	NetworkError bool   `json:"networkError"`
}
type Result struct {
	APIVersion int          `json:"apiVersion"`
	OK         bool         `json:"ok"`
	Error      string       `json:"error,omitempty"`
	Request    *HTTPRequest `json:"request,omitempty"`
}
