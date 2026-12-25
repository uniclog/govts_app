package node

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

const labelHello = "sono-net-hello-v1"

// The side is signed too: otherwise a server's signature could be sent back
// to it as if it were the other side's.
const (
	sideClient = "client"
	sideServer = "server"
)

const (
	codeVersion     = "version"
	codeRefused     = "refused"
	codeUnsupported = "unsupported"
	codeUnreachable = "unreachable"
	codeRate        = wire.CodeRate
)

type clientHello struct {
	ID       network.ID `json:"id"`
	Versions []int      `json:"versions"`
	// IP is the address the client reached the server at.
	IP netip.Addr `json:"ip"`
	// Visit means that the client only hands messages over.
	Visit bool `json:"visit,omitempty"`
}

type serverHello struct {
	ID      network.ID `json:"id"`
	Version int        `json:"version"`
	// IP is the address the server sees the client at.
	IP  netip.Addr `json:"ip"`
	Sig []byte     `json:"sig"`
}

type authBody struct {
	Sig []byte `json:"sig"`
}

type readyBody struct {
	// Neighbour is false when the server has enough neighbours already.
	Neighbour bool `json:"neighbour"`
}

type errorBody = wire.Error

func helloBytes(side string, client, server network.ID, binding []byte) []byte {
	return bytes.Join([][]byte{[]byte(labelHello), []byte(side), client[:], server[:], binding}, []byte{0})
}

// greeting is what the other side says in the handshake.
type greeting struct {
	ip        netip.Addr // the address it sees us at
	neighbour bool
	visit     bool
}

// greet runs the handshake on the side that opened the connection. It proves
// our identity only to the server we meant to reach.
func (n *Node) greet(ctx context.Context, conn *wire.Conn, expected network.ID, visit bool) (greeting, error) {
	id := wire.NewRequestID()
	ip, err := n.verifyServer(ctx, conn, expected, id, visit)
	if err != nil {
		return greeting{}, err
	}
	sig := ed25519.Sign(n.key, helloBytes(sideClient, n.id, expected, conn.Binding()))
	if err := conn.Send(ctx, "auth", id, authBody{Sig: sig}); err != nil {
		return greeting{}, err
	}
	ready, err := expect[readyBody](ctx, conn, "ready", id)
	return greeting{ip: ip, neighbour: ready.Neighbour, visit: visit}, err
}

// probe checks that the server with this key answers at the address.
func (n *Node) probe(ctx context.Context, addr string, expected network.ID) error {
	conn, err := wire.Dial(ctx, addr, wire.ServerPath)
	if err != nil {
		return err
	}
	_, err = n.verifyServer(ctx, conn, expected, wire.NewRequestID(), false)
	conn.Close("the address was checked")
	return err
}

// verifyServer runs the first half of the handshake: the server proves its key.
func (n *Node) verifyServer(ctx context.Context, conn *wire.Conn, expected network.ID, id wire.RequestID, visit bool) (netip.Addr, error) {
	if err := conn.Send(ctx, "hello", id, clientHello{ID: n.id, Versions: n.versions, IP: conn.Remote().Addr(), Visit: visit}); err != nil {
		return netip.Addr{}, err
	}
	hello, err := expect[serverHello](ctx, conn, "hello", id)
	if err != nil {
		return netip.Addr{}, err
	}
	if hello.ID != expected {
		return netip.Addr{}, fmt.Errorf("another server answered: %s", hello.ID)
	}
	if !ed25519.Verify(expected[:], helloBytes(sideServer, n.id, expected, conn.Binding()), hello.Sig) {
		return netip.Addr{}, errors.New("the server did not prove its key: someone may be in the middle")
	}
	if !slices.Contains(n.versions, hello.Version) {
		return netip.Addr{}, fmt.Errorf("the server chose version %d", hello.Version)
	}
	return hello.IP, nil
}

// welcome runs the handshake on the side that accepted the connection.
func (n *Node) welcome(ctx context.Context, conn *wire.Conn, ip netip.Addr) (id network.ID, hi greeting, err error) {
	frame, err := conn.Receive(ctx)
	if err != nil {
		return network.ID{}, greeting{}, err
	}
	var hello clientHello
	if frame.Type != "hello" || json.Unmarshal(frame.Body, &hello) != nil || hello.ID.IsZero() {
		return network.ID{}, greeting{}, refuse(ctx, conn, frame, codeRefused, "expected hello")
	}
	if n.isBlocked(BlockedServer, hello.ID) {
		return network.ID{}, greeting{}, refuse(ctx, conn, frame, codeRefused, "the owner of this server has blocked yours")
	}
	if n.isBanned(hello.ID) {
		return network.ID{}, greeting{}, refuse(ctx, conn, frame, codeRefused, "you sent bad records")
	}
	if hello.ID == n.id {
		return network.ID{}, greeting{}, refuse(ctx, conn, frame, codeRefused, "this is the same server")
	}
	version := n.commonVersion(hello.Versions)
	if version == 0 {
		return network.ID{}, greeting{}, refuse(ctx, conn, frame, codeVersion, "no common protocol version")
	}
	sig := ed25519.Sign(n.key, helloBytes(sideServer, hello.ID, n.id, conn.Binding()))
	if err := conn.Send(ctx, "hello", frame.Request(), serverHello{ID: n.id, Version: version, IP: ip, Sig: sig}); err != nil {
		return network.ID{}, greeting{}, err
	}
	auth, err := expect[authBody](ctx, conn, "auth", frame.Request())
	if err != nil {
		return network.ID{}, greeting{}, err
	}
	if !ed25519.Verify(hello.ID[:], helloBytes(sideClient, hello.ID, n.id, conn.Binding()), auth.Sig) {
		return network.ID{}, greeting{}, refuse(ctx, conn, frame, codeRefused, "wrong signature")
	}
	hi = greeting{ip: hello.IP, neighbour: !hello.Visit && n.hasRoom(hello.ID), visit: hello.Visit}
	return hello.ID, hi, conn.Send(ctx, "ready", frame.Request(), readyBody{Neighbour: hi.neighbour})
}

func expect[T any](ctx context.Context, conn *wire.Conn, kind string, id wire.RequestID) (T, error) {
	var body T
	frame, err := conn.Receive(ctx)
	if err != nil {
		return body, err
	}
	if frame.Type == "error" {
		var problem errorBody
		_ = json.Unmarshal(frame.Body, &problem)
		return body, fmt.Errorf("the other server refused: %.32q %.200q", problem.Code, problem.Text)
	}
	if frame.Type != kind || frame.Request() != id {
		return body, fmt.Errorf("expected %s, got %.32q", kind, frame.Type)
	}
	if err := json.Unmarshal(frame.Body, &body); err != nil {
		return body, fmt.Errorf("wrong %s: %w", kind, err)
	}
	return body, nil
}

func refuse(ctx context.Context, conn *wire.Conn, frame wire.Frame, code, text string) error {
	_ = conn.Send(ctx, "error", frame.Request(), errorBody{Code: code, Text: text})
	return errors.New(text)
}
