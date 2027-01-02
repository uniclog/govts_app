package network

import (
	"time"

	"uniclog.io/sonoryx/internal/domain"
)

// The numbers of the protocol live here, so that changing one after a test
// takes a single edit. All times on the wire are Unix milliseconds.
const (
	// ClockSkew is how far in the future a record may be issued.
	ClockSkew = 10 * time.Minute

	ServerTTL  = 24 * time.Hour
	UserTTL    = 30 * 24 * time.Hour
	TicketTTL  = 30 * 24 * time.Hour
	MessageTTL = 30 * 24 * time.Hour
	// RootTTL is longer than a tree lives without a new record, because the
	// clocks of two servers may differ.
	RootTTL = 15*time.Minute + ClockSkew

	// MaxRecordBody bounds a signed body before it is decoded. It is also the
	// only bound on a user's servers: about forty of them fit.
	MaxRecordBody = 4096

	MaxServerAddrs = 2
	MaxServerRoles = 8

	// maxMessageBody and MaxCiphertext fit the longest message with all its
	// files even when JSON escapes everything it may.
	maxMessageBody = 5632
	MaxCiphertext  = 8192

	// MaxFiles is as many as a message in the voice space has.
	MaxFiles    = domain.MaxChatAttachments
	maxFileAddr = 128
	maxFileName = 128
	maxFilePin  = 128
	MaxText       = 1000
	MaxSenderName = 64
	MaxReceiptIDs = 50
	// maxTypeName bounds role and message type names, known or not.
	maxTypeName = 32

	// paddingBlock hides the exact length of a message.
	paddingBlock = 256
)
