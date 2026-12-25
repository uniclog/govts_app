// Package wire carries the messages of the Sonoryx network: JSON in WebSocket
// over TLS 1.3. The certificates are self-signed and prove nothing, so each
// side then signs Binding, which only the two ends of one connection share.
package wire

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	// ServerPath is where servers connect to each other.
	ServerPath = "/network/v1"
	// MaxFrame bounds one message.
	MaxFrame = 64 * 1024

	exporterLabel = "EXPORTER-sonoryx-network-v1"
	closeTimeout  = time.Second
)

// RequestID ties an answer to its request.
type RequestID [16]byte

// NewRequestID returns a random ID.
func NewRequestID() RequestID {
	var id RequestID
	rand.Read(id[:]) // never fails: crypto/rand aborts the program instead
	return id
}

// Frame is one message of the protocol.
type Frame struct {
	Type string          `json:"t"`
	ID   []byte          `json:"id"`
	Body json.RawMessage `json:"b"`
}

// Request returns the ID of the frame.
func (f Frame) Request() RequestID { return RequestID(f.ID) }

// Conn is one connection. Send may be called from several goroutines, Receive
// from one at a time.
type Conn struct {
	ws      *websocket.Conn
	binding []byte
	remote  netip.AddrPort
}

// Accept upgrades an HTTP request. On error it has already answered.
func Accept(w http.ResponseWriter, r *http.Request) (*Conn, error) {
	// Only TLS 1.3 ties the exported secret to the whole handshake.
	if r.TLS == nil || r.TLS.Version != tls.VersionTLS13 {
		http.Error(w, "TLS 1.3 is required", http.StatusBadRequest)
		return nil, errors.New("the connection does not use TLS 1.3")
	}
	binding, err := r.TLS.ExportKeyingMaterial(exporterLabel, nil, 32)
	if err != nil {
		http.Error(w, "TLS binding is unavailable", http.StatusBadRequest)
		return nil, err
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return nil, err
	}
	return newConn(ws, binding, parseAddr(r.RemoteAddr)), nil
}

// Dial connects to host:port. The caller must check who answered.
func Dial(ctx context.Context, addr, path string) (*Conn, error) {
	var remote atomic.Value
	transport := &http.Transport{
		DialContext: func(ctx context.Context, kind, addr string) (net.Conn, error) {
			var dialer net.Dialer
			conn, err := dialer.DialContext(ctx, kind, addr)
			if err == nil {
				remote.Store(conn.RemoteAddr().String())
			}
			return conn, err
		},
		// WebSocket needs HTTP/1.1. The certificate is self-signed: the peer
		// proves its identity by signing Binding instead.
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}},
		MaxResponseHeaderBytes: 16 * 1024,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		// A redirect would let a server send us to an address of its choice.
		return http.ErrUseLastResponse
	}}
	ws, response, err := websocket.Dial(ctx, "wss://"+addr+path, &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		return nil, err
	}
	if response.TLS == nil {
		_ = ws.CloseNow()
		return nil, errors.New("no TLS state")
	}
	binding, err := response.TLS.ExportKeyingMaterial(exporterLabel, nil, 32)
	if err != nil {
		_ = ws.CloseNow()
		return nil, err
	}
	reached, _ := remote.Load().(string)
	return newConn(ws, binding, parseAddr(reached)), nil
}

func newConn(ws *websocket.Conn, binding []byte, remote netip.AddrPort) *Conn {
	ws.SetReadLimit(MaxFrame)
	return &Conn{ws: ws, binding: binding, remote: remote}
}

// Remote returns the address of the other side.
func (c *Conn) Remote() netip.AddrPort { return c.remote }

// SaidGoodbye reports whether the other side closed the connection properly.
func SaidGoodbye(err error) bool {
	return websocket.CloseStatus(err) == websocket.StatusNormalClosure
}

// Binding is a secret of this TLS connection. Someone in the middle has two
// connections and therefore two different values.
func (c *Conn) Binding() []byte { return c.binding }

// Send writes one message.
func (c *Conn) Send(ctx context.Context, kind string, id RequestID, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	data, err := json.Marshal(Frame{Type: kind, ID: id[:], Body: raw})
	if err != nil {
		return err
	}
	if len(data) > MaxFrame {
		return fmt.Errorf("a %s message of %d bytes is too long", kind, len(data))
	}
	return c.ws.Write(ctx, websocket.MessageText, data)
}

// Receive reads one message. The connection cannot be used after an error.
func (c *Conn) Receive(ctx context.Context) (Frame, error) {
	kind, data, err := c.ws.Read(ctx)
	if err != nil {
		return Frame{}, err
	}
	var frame Frame
	if kind != websocket.MessageText {
		return Frame{}, errors.New("a binary message")
	}
	if err := json.Unmarshal(data, &frame); err != nil {
		return Frame{}, err
	}
	if frame.Type == "" || len(frame.Type) > 32 || len(frame.ID) != len(RequestID{}) {
		return Frame{}, errors.New("a message without a type or ID")
	}
	return frame, nil
}

// Ping waits for the other side to answer. Receive must be running.
func (c *Conn) Ping(ctx context.Context) error { return c.ws.Ping(ctx) }

// Close says goodbye, but does not wait long for the answer.
func (c *Conn) Close(reason string) {
	timer := time.AfterFunc(closeTimeout, func() { _ = c.ws.CloseNow() })
	defer timer.Stop()
	_ = c.ws.Close(websocket.StatusNormalClosure, reason)
}

// Drop closes the connection at once.
func (c *Conn) Drop() { _ = c.ws.CloseNow() }

// RemoteIP returns the address a request came from.
func RemoteIP(r *http.Request) (netip.Addr, error) {
	ip := parseAddr(r.RemoteAddr).Addr()
	if !ip.IsValid() {
		return ip, errors.New("unknown remote address")
	}
	return ip, nil
}

func parseAddr(addr string) netip.AddrPort {
	parsed, err := netip.ParseAddrPort(addr)
	if err != nil {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(parsed.Addr().Unmap().WithZone(""), parsed.Port())
}

// SendRaw writes bytes as they are. Tests use it to act as a broken server.
func (c *Conn) SendRaw(ctx context.Context, data []byte) error {
	return c.ws.Write(ctx, websocket.MessageText, data)
}
