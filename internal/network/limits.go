package network

import "time"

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

	// MaxRecordBody bounds a signed body before it is decoded.
	MaxRecordBody = 4096

	MaxServerAddrs   = 2
	MaxServerRoles   = 8
	MaxUserDiscovery = 3
	MaxUserMailbox   = 2

	// MaxCiphertext fits the longest message even when JSON escapes all of it.
	MaxCiphertext = 4096
	MaxText       = 1000
	MaxSenderName = 64
	MaxReceiptIDs = 50
	// maxTypeName bounds role and message type names, known or not.
	maxTypeName = 32

	// paddingBlock hides the exact length of a message.
	paddingBlock = 256
)
