package auth

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

const callCredentialsSize = 32 + 16 + 32 + 8 + 1
const callKeyLabel = "govts-auth-call-v1"

var errCallCredentials = errors.New("invalid call credentials")

// A zero-session, MAC-verified guest acknowledgement with this flag means
// another device has already claimed the guest seat.
const CallTakenAck uint8 = 1

var ErrCallTaken = errors.New("call answered on another device")

// The first packet contains only a fresh random value in the account key
// slot. The signed challenge covers the mode and the ephemeral exchange.
func NewCallInit() (Init, *ecdh.PrivateKey, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return Init{}, nil, err
	}
	init, ephemeral, err := NewInitForKey("Call", random)
	init.CallMode = true
	return init, ephemeral, err
}

func callProof(digest [32]byte, credentials []byte) [32]byte {
	hash := sha256.New()
	hash.Write([]byte(callKeyLabel))
	hash.Write(digest[:])
	hash.Write(credentials)
	var proof [32]byte
	copy(proof[:], hash.Sum(nil))
	return proof
}

func SealCall(ackKey, digest, user [32]byte, call Call, sign func([32]byte) []byte) ([]byte, error) {
	credentials := make([]byte, callCredentialsSize)
	copy(credentials[:32], user[:])
	copy(credentials[32:48], call.ID[:])
	copy(credentials[48:80], call.Peer[:])
	binary.BigEndian.PutUint64(credentials[80:88], call.Previous)
	if call.Guest {
		credentials[88] = 1
	}
	plain := append(credentials, sign(callProof(digest, credentials))...)
	aead, err := extensionCipher(ackKey, digest, callKeyLabel)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, digest[:]), nil
}

func OpenCall(ackKey, digest [32]byte, payload []byte) ([32]byte, Call, error) {
	var user [32]byte
	var call Call
	aead, err := extensionCipher(ackKey, digest, callKeyLabel)
	if err != nil {
		return user, call, err
	}
	size := aead.NonceSize()
	if len(payload) != size+callCredentialsSize+ed25519.SignatureSize+aead.Overhead() {
		return user, call, errCallCredentials
	}
	plain, err := aead.Open(nil, payload[:size], payload[size:], digest[:])
	if err != nil {
		return user, call, errCallCredentials
	}
	copy(user[:], plain[:32])
	copy(call.ID[:], plain[32:48])
	copy(call.Peer[:], plain[48:80])
	call.Previous = binary.BigEndian.Uint64(plain[80:88])
	call.Guest = plain[88] == 1
	if plain[88] > 1 || call.ID == ([16]byte{}) || call.Peer == ([32]byte{}) || user == call.Peer ||
		VerifyFinish(user, callProof(digest, plain[:callCredentialsSize]), plain[callCredentialsSize:]) != nil {
		return [32]byte{}, Call{}, errCallCredentials
	}
	return user, call, nil
}
