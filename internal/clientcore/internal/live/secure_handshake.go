package client

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hmac"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"time"

	"uniclog.io/sonoryx/internal/appversion"
	"uniclog.io/sonoryx/internal/auth"
	"uniclog.io/sonoryx/internal/identity"
	"uniclog.io/sonoryx/internal/logging"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/protocol"
	"uniclog.io/sonoryx/internal/transport/udp"
)

type SecureHandshakeResult struct {
	ServerIdentity string
	SessionID      uint64
	JoinLevel      uint16
	Permissions    uint8
}

type AuthenticationRejectedError struct{ Reason string }

func (e *AuthenticationRejectedError) Error() string {
	return "server rejected authentication: " + e.Reason
}

// Temporary reports a refusal that can clear without any user action. The
// server sends only text, so this list follows the messages of its limits.
func (e *AuthenticationRejectedError) Temporary() bool {
	switch e.Reason {
	case "too many authentication attempts; retry later",
		"too many pending authentication handshakes",
		"authentication challenge expired",
		"authentication failed: server error",
		"server is full",
		"too many sessions for this account":
		return true
	}
	return false
}

func PerformSecureHandshakeAttempts(ctx context.Context, conn *udp.ClientPacketConn, codec *protocol.SecureDatagramCodec, name string, private ed25519.PrivateKey, pinPath, endpoint string, timeout time.Duration, attempts int, minimumVersion string, passwords ...string) (SecureHandshakeResult, error) {
	if len(private) != ed25519.PrivateKeySize {
		return SecureHandshakeResult{}, errors.New("invalid authentication identity")
	}
	key := [32]byte(private.Public().(ed25519.PublicKey))
	sign := func(digest [32]byte) []byte { return auth.SignFinish(private, digest) }
	return secureHandshake(ctx, conn, codec, name, key, sign, pinPath, endpoint, timeout, attempts, minimumVersion, auth.Call{}, [32]byte{}, passwords...)
}

func PerformCallHandshake(ctx context.Context, conn *udp.ClientPacketConn, codec *protocol.SecureDatagramCodec, name string, keys *network.ChatKeys, pinPath, endpoint string, timeout time.Duration, attempts int, call auth.Call, server [32]byte) (SecureHandshakeResult, error) {
	if call.ID == ([16]byte{}) || server == ([32]byte{}) {
		return SecureHandshakeResult{}, errors.New("missing call or server identity")
	}
	return secureHandshake(ctx, conn, codec, name, keys.ID(), keys.SignCallFinish, pinPath, endpoint, timeout, attempts, appversion.MinimumServerVersion, call, server)
}

func secureHandshake(ctx context.Context, conn *udp.ClientPacketConn, codec *protocol.SecureDatagramCodec, name string, public [32]byte, sign func([32]byte) []byte, pinPath, endpoint string, timeout time.Duration, attempts int, minimumVersion string, call auth.Call, server [32]byte, passwords ...string) (SecureHandshakeResult, error) {
	if conn == nil || codec == nil || timeout <= 0 || attempts <= 0 {
		return SecureHandshakeResult{}, errors.New("invalid secure handshake arguments")
	}
	password := ""
	if len(passwords) > 0 {
		password = passwords[0]
	}
	if err := auth.ValidatePassword(password); err != nil {
		return SecureHandshakeResult{}, err
	}
	version, err := appversion.Parse(minimumVersion)
	if err != nil {
		return SecureHandshakeResult{}, err
	}
	requestID, err := newHandshakeRequestID()
	if err != nil {
		return SecureHandshakeResult{}, err
	}
	var init auth.Init
	var ephemeral *ecdh.PrivateKey
	if call.ID != ([16]byte{}) {
		init, ephemeral, err = auth.NewCallInit()
	} else {
		init, ephemeral, err = auth.NewInitForKey(name, public)
	}
	if err != nil {
		return SecureHandshakeResult{}, err
	}
	initPacket := protocol.VoicePacket{Type: protocol.PacketAuthInit, RequestID: requestID, Sequence: uint32(version), Payload: init.Encode()}
	challengePacket, err := exchangeAuth(ctx, conn, initPacket, protocol.PacketAuthChallenge, requestID, timeout, attempts, version)
	if err != nil {
		return SecureHandshakeResult{}, err
	}
	if challengePacket.Sequence != uint32(version) {
		return SecureHandshakeResult{}, errors.New("authentication challenge version mismatch")
	}
	challenge, err := auth.DecodeChallenge(challengePacket.Payload)
	if err != nil {
		return SecureHandshakeResult{}, err
	}
	if err := auth.VerifyChallenge(init, challenge, requestID, uint32(version)); err != nil {
		return SecureHandshakeResult{}, err
	}
	if call.ID != ([16]byte{}) && challenge.ServerKey != server {
		return SecureHandshakeResult{}, errors.New("call server identity mismatch")
	}
	if err := identity.CheckOrTrust(pinPath, endpoint, ed25519.PublicKey(challenge.ServerKey[:])); err != nil {
		return SecureHandshakeResult{}, err
	}
	digest := auth.Transcript(init, challenge, requestID, uint32(version))
	c2s, s2c, ackKey, err := auth.DeriveKeys(ephemeral, challenge.Ephemeral, digest)
	if err != nil {
		return SecureHandshakeResult{}, err
	}
	finish := protocol.VoicePacket{Type: protocol.PacketAuthFinish, RequestID: requestID, Sequence: uint32(version)}
	if init.CallMode {
		finish.Payload, err = auth.SealCall(ackKey, digest, public, call, sign)
		if err != nil {
			return SecureHandshakeResult{}, err
		}
	} else {
		finish.Payload = sign(digest)
	}
	if password != "" {
		encrypted, err := auth.SealPassword(ackKey, digest, password)
		if err != nil {
			return SecureHandshakeResult{}, err
		}
		finish.Payload = append(finish.Payload, encrypted...)
	}
	ack, err := exchangeAuth(ctx, conn, finish, protocol.PacketAuthAck, requestID, timeout, attempts, version)
	if err != nil {
		return SecureHandshakeResult{}, err
	}
	if ack.Sequence != uint32(version) || len(ack.Payload) != 35 {
		return SecureHandshakeResult{}, errors.New("invalid authentication acknowledgement")
	}
	level := binary.BigEndian.Uint16(ack.Payload[32:34])
	permissions := ack.Payload[34]
	want := auth.AckMAC(ackKey, digest, ack.SessionID, level, permissions)
	if !hmac.Equal(ack.Payload[:32], want[:]) {
		return SecureHandshakeResult{}, errors.New("authentication acknowledgement failed verification")
	}
	if ack.SessionID == 0 {
		if init.CallMode && call.Guest && call.Previous == 0 && level == 0 && permissions == auth.CallTakenAck {
			return SecureHandshakeResult{}, auth.ErrCallTaken
		}
		if init.CallMode && call.Previous != 0 && level == 0 && permissions == 0 {
			return SecureHandshakeResult{}, ErrCallEnded
		}
		return SecureHandshakeResult{}, errors.New("invalid authentication acknowledgement")
	}
	if err := codec.Install(ack.SessionID, c2s, s2c); err != nil {
		return SecureHandshakeResult{}, err
	}
	return SecureHandshakeResult{ServerIdentity: fmt.Sprintf("%x", challenge.ServerKey), SessionID: ack.SessionID, JoinLevel: level, Permissions: permissions}, nil
}

func exchangeAuth(ctx context.Context, conn *udp.ClientPacketConn, request protocol.VoicePacket, wantType uint8, requestID uint32, timeout time.Duration, attempts int, minimum appversion.Number) (protocol.VoicePacket, error) {
	defer conn.SetReadDeadline(time.Time{})
	rejected := logging.NewFailures("secure_handshake_decode")
	defer rejected.Close()
	for attempt := 0; attempt < attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return protocol.VoicePacket{}, err
		}
		deadline := time.Now().Add(timeout)
		if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
			deadline = ctxDeadline
		}
		if err := conn.SetReadDeadline(deadline); err != nil {
			return protocol.VoicePacket{}, err
		}
		if err := conn.SendPacket(request); err != nil {
			log.Printf("authentication send failed: phase=%d request_id=%d attempt=%d error=%v", request.Type, requestID, attempt+1, err)
			return protocol.VoicePacket{}, err
		}
		log.Printf("authentication phase sent: phase=%d request_id=%d attempt=%d attempts=%d timeout=%s", request.Type, requestID, attempt+1, attempts, timeout)
		for {
			response, err := conn.ReceivePacket()
			if err != nil {
				if errors.Is(err, protocol.ErrRejectedDatagram) {
					rejected.RecordKind(protocol.DatagramFailureReason(err), err, conn.RemoteAddr())
					continue
				}
				var netErr net.Error
				if errors.As(err, &netErr) && netErr.Timeout() {
					log.Printf("authentication phase timeout: phase=%d request_id=%d attempt=%d", request.Type, requestID, attempt+1)
					break
				}
				return protocol.VoicePacket{}, err
			}
			if response.RequestID != requestID {
				continue
			}
			if response.Type == protocol.PacketServerVersionTooOld {
				return protocol.VoicePacket{}, &ServerVersionTooOldError{Server: appversion.Number(response.Sequence), Required: minimum}
			}
			if response.Type == protocol.PacketError {
				return protocol.VoicePacket{}, &AuthenticationRejectedError{Reason: string(response.Payload)}
			}
			if response.Type == wantType {
				log.Printf("authentication phase completed: phase=%d request_id=%d attempt=%d", request.Type, requestID, attempt+1)
				return response, nil
			}
		}
	}
	return protocol.VoicePacket{}, fmt.Errorf("secure handshake phase %d timed out: %w", request.Type, context.DeadlineExceeded)
}
