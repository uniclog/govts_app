package network

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrInvalid means the record is malformed or breaks a limit.
	ErrInvalid = errors.New("invalid record")
	// ErrSignature means the record was not signed by the key it names, or was
	// signed as a record of another type.
	ErrSignature = errors.New("wrong signature")
	ErrExpired   = errors.New("the record has expired")
	// ErrFuture means the record was issued later than now. One of the two
	// clocks is wrong.
	ErrFuture = errors.New("the record is from the future")
)

// Signed is a record as it travels. The signature covers the exact bytes of
// Body, so the order of JSON fields and spaces cannot break it.
type Signed struct {
	Body []byte `json:"body"`
	Sig  []byte `json:"sig"`
}

// signedBytes puts the label before the body: a signature made for one type
// of record is then useless for another.
func signedBytes(label string, body []byte) []byte {
	return append([]byte(label+"\x00"), body...)
}

func sign(label string, key ed25519.PrivateKey, record any) (Signed, error) {
	if len(key) != ed25519.PrivateKeySize {
		return Signed{}, errors.New("invalid signing key")
	}
	body, err := encodeJSON(record)
	if err != nil {
		return Signed{}, err
	}
	if len(body) > bodyLimit(label) {
		return Signed{}, invalid("the body is too long")
	}
	return Signed{Body: body, Sig: ed25519.Sign(key, signedBytes(label, body))}, nil
}

// open decodes a record and checks that the key signer finds in it signed it.
// The record names its own signer, so it is decoded first; nothing but that
// key is used before the signature is known to be right.
func open[T any](label string, signed Signed, signer func(*T) ID) (T, error) {
	var record, none T
	if len(signed.Body) == 0 || len(signed.Body) > bodyLimit(label) || len(signed.Sig) != ed25519.SignatureSize {
		return none, invalid("wrong size")
	}
	if err := json.Unmarshal(signed.Body, &record); err != nil {
		return none, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	id := signer(&record)
	if id.IsZero() {
		return none, invalid("no signer")
	}
	if !ed25519.Verify(id[:], signedBytes(label, signed.Body), signed.Sig) {
		return none, ErrSignature
	}
	return record, nil
}

// encodeJSON leaves <, > and & as they are: escaped, each takes six bytes.
func encodeJSON(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n")), nil
}

func invalid(reason string) error { return fmt.Errorf("%w: %s", ErrInvalid, reason) }

// checkPeriod checks when a record was issued and until when it is valid.
func checkPeriod(issued, expires int64, ttl time.Duration, now time.Time) error {
	if issued <= 0 || expires <= issued || expires-issued > ttl.Milliseconds() {
		return invalid("wrong period")
	}
	if issued > now.Add(ClockSkew).UnixMilli() {
		return ErrFuture
	}
	if expires <= now.UnixMilli() {
		return ErrExpired
	}
	return nil
}

// checkIDs accepts from one to limit different, non-empty IDs.
func checkIDs(ids []ID, limit int) error {
	if len(ids) == 0 || len(ids) > limit {
		return invalid("wrong number of servers")
	}
	for i, id := range ids {
		if id.IsZero() {
			return invalid("empty server ID")
		}
		for _, other := range ids[:i] {
			if id == other {
				return invalid("repeated server ID")
			}
		}
	}
	return nil
}
