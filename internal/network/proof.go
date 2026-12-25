package network

import (
	"bytes"
	"crypto/ed25519"
)

// A client and a server prove their keys to each other by signing the secret
// of their TLS connection. Each proof names its purpose and both sides, so it
// is useless in any other place.
const (
	labelClientHello = "sono-client-hello-v1"
	labelAccount     = "sono-account-v1"
)

func proofBytes(label, side string, parts ...[]byte) []byte {
	return signedBytes(label, bytes.Join(append([][]byte{[]byte(side)}, parts...), []byte{0}))
}

// ServerProof is what a server shows to a client it does not know yet.
func ServerProof(key ed25519.PrivateKey, binding []byte) []byte {
	id := PublicID(key)
	return ed25519.Sign(key, proofBytes(labelClientHello, "server", id[:], binding))
}

func CheckServerProof(server ID, binding, sig []byte) bool {
	return ed25519.Verify(server[:], proofBytes(labelClientHello, "server", server[:], binding), sig)
}

// ClientProof is what a user shows to a server that has proved its key.
func (k *ChatKeys) ClientProof(server ID, binding []byte) []byte {
	id := k.ID()
	return ed25519.Sign(k.sign, proofBytes(labelClientHello, "client", server[:], id[:], binding))
}

func CheckClientProof(server, user ID, binding, sig []byte) bool {
	return ed25519.Verify(user[:], proofBytes(labelClientHello, "client", server[:], user[:], binding), sig)
}

// AccountProof shows that the owner of an account on the server is this user.
func AccountProof(account ed25519.PrivateKey, server, user ID, binding []byte) []byte {
	return ed25519.Sign(account, proofBytes(labelAccount, "account", server[:], user[:], binding))
}

func CheckAccountProof(account, server, user ID, binding, sig []byte) bool {
	return ed25519.Verify(account[:], proofBytes(labelAccount, "account", server[:], user[:], binding), sig)
}
