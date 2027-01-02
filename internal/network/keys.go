// Package network holds the formats of the Sonoryx network: keys, signed
// records and encrypted messages. The network's server and its client share
// them, so this package knows nothing about either, nor about connections.
package network

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"uniclog.io/sonoryx/internal/auth"
)

const (
	labelChatSign = "sono-chat-sign-v1"
	labelChatEnc  = "sono-chat-enc-v1"
	labelContact  = "sono-contact-v1"

	labelRelay = "sono-relay-v1"

	contactPrefix = "sono:"
	relayPrefix   = "sono-relay:"
	keyVersion    = 1
	keyLength     = 56
)

// ID is the Ed25519 public key of a server or of a user's chat identity.
type ID [ed25519.PublicKeySize]byte

// EncKey is the X25519 public key that messages to a user are sealed with.
type EncKey [32]byte

func (id ID) IsZero() bool    { return id == ID{} }
func (id ID) String() string  { return base64.StdEncoding.EncodeToString(id[:]) }
func (k EncKey) IsZero() bool { return k == EncKey{} }

func (id ID) MarshalText() ([]byte, error)        { return encodeText(id[:]), nil }
func (id *ID) UnmarshalText(text []byte) error    { return decodeText(id[:], text) }
func (k EncKey) MarshalText() ([]byte, error)     { return encodeText(k[:]), nil }
func (k *EncKey) UnmarshalText(text []byte) error { return decodeText(k[:], text) }

func encodeText(value []byte) []byte {
	return base64.StdEncoding.AppendEncode(nil, value)
}

// decodeText fills target and accepts only its exact length.
func decodeText(target, text []byte) error {
	value, err := base64.StdEncoding.Strict().AppendDecode(nil, text)
	if err != nil {
		return err
	}
	if len(value) != len(target) {
		return fmt.Errorf("got %d bytes, want %d", len(value), len(target))
	}
	copy(target, value)
	return nil
}

// PublicID returns the ID that belongs to a private key.
func PublicID(key ed25519.PrivateKey) ID {
	var id ID
	copy(id[:], key.Public().(ed25519.PublicKey))
	return id
}

// ChatKeys are a user's keys on the network. They are derived from the
// client's seed but differ from its account key, so a contact does not reveal
// which accounts its owner has on servers.
type ChatKeys struct {
	sign ed25519.PrivateKey
	enc  *ecdh.PrivateKey
}

// DeriveChatKeys derives the chat keys from the client's 32-byte seed.
func DeriveChatKeys(seed []byte) (*ChatKeys, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("invalid client seed")
	}
	signSeed, err := hkdf.Key(sha256.New, seed, nil, labelChatSign, ed25519.SeedSize)
	if err != nil {
		return nil, err
	}
	encSeed, err := hkdf.Key(sha256.New, seed, nil, labelChatEnc, 32)
	if err != nil {
		return nil, err
	}
	enc, err := ecdh.X25519().NewPrivateKey(encSeed)
	if err != nil {
		return nil, err
	}
	return &ChatKeys{sign: ed25519.NewKeyFromSeed(signSeed), enc: enc}, nil
}

// ID returns the public key that contacts know the user by.
func (k *ChatKeys) ID() ID { return PublicID(k.sign) }

// SignCallFinish proves ownership of the Friends identity without exporting
// the private signing key to the voice client.
func (k *ChatKeys) SignCallFinish(digest [32]byte) []byte {
	return auth.SignFinish(k.sign, digest)
}

// EncKey returns the public key that others seal messages with.
func (k *ChatKeys) EncKey() EncKey {
	var key EncKey
	copy(key[:], k.enc.PublicKey().Bytes())
	return key
}

var keyEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// FormatContact returns the string that people exchange to become contacts.
func FormatContact(id ID) string { return contactPrefix + encodeKey(labelContact, id) }

// ParseContact reads a contact string. Its checksum catches typos and strings
// cut short while copying.
func ParseContact(value string) (ID, error) {
	encoded, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(value)), contactPrefix)
	if !ok {
		return ID{}, errors.New("a contact must start with " + contactPrefix)
	}
	id, err := decodeKey(labelContact, encoded)
	if err != nil {
		return ID{}, fmt.Errorf("contact: %w", err)
	}
	return id, nil
}

// Relay is a server that the owner of another one entered by hand.
type Relay struct {
	// Addr is host:port of its HTTPS port. The host may be a DNS name.
	Addr string
	ID   ID
}

// String returns the form ParseRelay reads: sono-relay:host:port#key.
func (r Relay) String() string { return relayPrefix + r.Addr + "#" + encodeKey(labelRelay, r.ID) }

// ParseRelay reads the address and key of a relay.
func ParseRelay(value string) (Relay, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(value), relayPrefix)
	if !ok {
		return Relay{}, errors.New("a relay must start with " + relayPrefix)
	}
	addr, encoded, ok := strings.Cut(rest, "#")
	if !ok {
		return Relay{}, errors.New("a relay needs a key after #")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || strings.ContainsAny(host, "/?@<> ") {
		return Relay{}, errors.New("a relay needs an address like host:port")
	}
	if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
		return Relay{}, errors.New("a relay has a wrong port")
	}
	id, err := decodeKey(labelRelay, strings.ToLower(encoded))
	if err != nil {
		return Relay{}, fmt.Errorf("relay key: %w", err)
	}
	return Relay{Addr: addr, ID: id}, nil
}

// ParseServerID reads the key of a server as people see it: alone, as in the
// status of a server, or in its sono-relay string.
func ParseServerID(value string) (ID, error) {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, relayPrefix) {
		relay, err := ParseRelay(value)
		return relay.ID, err
	}
	var id ID
	if err := id.UnmarshalText([]byte(value)); err != nil || id.IsZero() {
		return ID{}, errors.New("a server key has 44 characters, or give the whole sono-relay string")
	}
	return id, nil
}

// encodeKey writes a key for people to copy: a version, the key and a checksum.
// The label makes a contact and a relay key fail when used as one another.
func encodeKey(label string, id ID) string {
	raw := append([]byte{keyVersion}, id[:]...)
	raw = append(raw, keyChecksum(label, raw)...)
	return strings.ToLower(keyEncoding.EncodeToString(raw))
}

func decodeKey(label, encoded string) (ID, error) {
	// The decoder ignores an extra character at the end, so count them first.
	raw, err := keyEncoding.DecodeString(strings.ToUpper(encoded))
	if err != nil || len(encoded) != keyLength || len(raw) != 1+len(ID{})+2 {
		return ID{}, errors.New("it is incomplete or has a wrong character")
	}
	body, sum := raw[:1+len(ID{})], raw[1+len(ID{}):]
	if string(keyChecksum(label, body)) != string(sum) {
		return ID{}, errors.New("it has a typo or is a key of another kind")
	}
	if body[0] != keyVersion {
		return ID{}, fmt.Errorf("unsupported version %d", body[0])
	}
	id := ID(body[1:])
	if id.IsZero() {
		return ID{}, errors.New("it is empty")
	}
	return id, nil
}

func keyChecksum(label string, body []byte) []byte {
	sum := sha256.Sum256(append([]byte(label+"\x00"), body...))
	return sum[:2]
}
