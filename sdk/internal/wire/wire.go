// Package wire converts between the SDK's public values and the core's.
package wire

import (
	"errors"
	"strconv"

	"uniclog.io/sonoryx/internal/domain"
)

// Chat kinds as the public API names them.
const (
	KindChannel = "channel"
	KindDirect  = "direct"
)

// ChatTarget checks a public chat target (kind, id).
func ChatTarget(kind string, id int64) (domain.ChatTarget, error) {
	target := domain.ChatTarget{ID: id}
	switch kind {
	case KindChannel:
		target.Kind = domain.ChatChannel
	case KindDirect:
		target.Kind = domain.ChatDirect
	default:
		return target, errors.New("unknown chat kind")
	}
	return target, target.Validate()
}

// ChatKind names a core chat kind; "" for an unknown one.
func ChatKind(kind domain.ChatKind) string {
	switch kind {
	case domain.ChatChannel:
		return KindChannel
	case domain.ChatDirect:
		return KindDirect
	}
	return ""
}

// FormatID writes a 64-bit ID as the core's string APIs take it.
func FormatID(id uint64) string { return strconv.FormatUint(id, 10) }

// FormatSignedID writes a signed 64-bit ID.
func FormatSignedID(id int64) string { return strconv.FormatInt(id, 10) }
