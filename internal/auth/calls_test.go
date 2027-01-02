package auth

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"testing"
)

func TestCallCredentialsArePrivateAndBoundToHandshake(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	user := [32]byte(public)
	call := Call{ID: [16]byte{1, 2, 3}, Peer: [32]byte{4, 5, 6}, Previous: 12, Guest: true}
	init, _, err := NewCallInit()
	if err != nil {
		t.Fatal(err)
	}
	key, digest := [32]byte{8}, [32]byte{9}
	payload, err := SealCall(key, digest, user, call, func(proof [32]byte) []byte {
		return SignFinish(private, proof)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, packet := range [][]byte{init.Encode(), payload} {
		if bytes.Contains(packet, user[:]) || bytes.Contains(packet, call.Peer[:]) || bytes.Contains(packet, call.ID[:]) {
			t.Fatal("call metadata exposed")
		}
	}
	got, request, err := OpenCall(key, digest, payload)
	if err != nil || got != user || request != call {
		t.Fatalf("call credential: %v", err)
	}
	if _, _, err := OpenCall(key, [32]byte{10}, payload); err == nil {
		t.Fatal("credential accepted in another exchange")
	}
}
