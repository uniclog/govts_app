package node

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/auth"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/protocol"
)

func TestVoiceEndpointChecksServerKey(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	socket, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if err := socket.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		var buffer [protocol.MaxWireDatagramSize]byte
		for range 2 {
			n, addr, err := socket.ReadFromUDP(buffer[:])
			if err != nil {
				done <- err
				return
			}
			packet, err := protocol.DecodePacket(buffer[:n])
			if err != nil {
				done <- err
				return
			}
			init, err := auth.DecodeInit(packet.Payload)
			if err != nil {
				done <- err
				return
			}
			challenge, _, err := auth.NewChallenge(init, key, packet.RequestID, packet.Sequence)
			if err != nil {
				done <- err
				return
			}
			response, err := protocol.EncodePacket(protocol.VoicePacket{Type: protocol.PacketAuthChallenge, RequestID: packet.RequestID, Sequence: packet.Sequence, Payload: challenge.Encode()})
			if err != nil {
				done <- err
				return
			}
			if _, err := socket.WriteToUDP(response, addr); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	address := socket.LocalAddr().(*net.UDPAddr).AddrPort()
	if !verifyVoiceEndpoint(t.Context(), address, network.PublicID(key)) || verifyVoiceEndpoint(t.Context(), address, network.ID{1}) {
		t.Fatal("voice address was not checked against the expected key")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
