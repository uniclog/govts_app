package node

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"net"
	"net/netip"
	"time"

	"uniclog.io/sonoryx/internal/appversion"
	"uniclog.io/sonoryx/internal/auth"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/protocol"
)

// Only the signed challenge is needed. The check never creates a session,
// sends credentials or depends on the public player count being enabled.
func verifyVoiceEndpoint(ctx context.Context, endpoint netip.AddrPort, expected network.ID) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp", endpoint.String())
	if err != nil {
		return false
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return false
	}
	init, _, err := auth.NewCallInit()
	if err != nil {
		return false
	}
	var random [4]byte
	if _, err := rand.Read(random[:]); err != nil {
		return false
	}
	id := binary.BigEndian.Uint32(random[:]) | 1
	version := uint32(appversion.MinimumHandshakeVersion)
	packet, err := protocol.EncodePacket(protocol.VoicePacket{Type: protocol.PacketAuthInit, RequestID: id, Sequence: version, Payload: init.Encode()})
	if err != nil {
		return false
	}
	if _, err := conn.Write(packet); err != nil {
		return false
	}
	var buffer [protocol.MaxWireDatagramSize]byte
	count, err := conn.Read(buffer[:])
	if err != nil {
		return false
	}
	response, err := protocol.DecodePacket(buffer[:count])
	if err != nil || response.Type != protocol.PacketAuthChallenge || response.RequestID != id || response.Sequence != version {
		return false
	}
	challenge, err := auth.DecodeChallenge(response.Payload)
	return err == nil && challenge.ServerKey == expected && auth.VerifyChallenge(init, challenge, id, version) == nil
}
