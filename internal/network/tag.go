package network

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// PersonTag lets those who already know the key of a person recognize them
// among the accounts of a server. Nobody else learns the key from it.
func PersonTag(salt []byte, key ID) string {
	mac := hmac.New(sha256.New, salt)
	mac.Write([]byte("sono-person-v1"))
	mac.Write(key[:])
	return hex.EncodeToString(mac.Sum(nil)[:16])
}
