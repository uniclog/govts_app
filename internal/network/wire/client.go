package wire

import "uniclog.io/sonoryx/internal/network"

// ClientPath is where users connect to their servers.
const ClientPath = "/network/v1/client"

// Codes of errors that a client acts on.
const (
	CodeNoAccount     = "no_account"
	CodeBanned        = "banned"
	CodeNotAttached   = "not_attached"
	CodeTicketExpired = "ticket_expired"
	CodeFull          = "full"
	CodeRate          = "rate"
	CodeOldRecord     = "old_record"
	CodeReplaced      = "replaced"
	CodeNotFound      = "not_found"
	CodeRefused       = "refused"
	CodeUnavailable   = "unavailable"
	CodeNoFiles       = "no_files"
)

// Error is the body of an error message.
type Error struct {
	Code string `json:"code"`
	Text string `json:"text"`
	// RetryAfter is how many seconds to wait, for CodeRate.
	RetryAfter int `json:"retry_after,omitempty"`
	// Record is the newer record, for CodeOldRecord.
	Record *network.Signed `json:"record,omitempty"`
}

func (e *Error) Error() string { return "the server refused: " + e.Code + ": " + e.Text }

// The bodies of the client protocol.
type (
	ClientHello struct {
		Versions []int `json:"versions"`
	}
	ClientWelcome struct {
		MultiDevice bool           `json:"multi_device,omitempty"`
		Version     int            `json:"version"`
		Record      network.Signed `json:"record"`
		Sig         []byte         `json:"sig"`
	}
	ClientAuth struct {
		Key network.ID `json:"key"`
		Sig []byte     `json:"sig"`
		// Device is local to this installation. It is not part of the backup.
		Device *network.NoteID `json:"device,omitempty"`
		// Legacy nodes use Version to detect a displaced device.
		Version int64 `json:"version,omitempty"`
	}
	// ClientReady tells what the server keeps for the user.
	ClientReady struct {
		Attached bool `json:"attached"`
		Shared   bool `json:"shared,omitempty"`
		// MailboxUntil is zero when there is no mailbox.
		MailboxUntil int64           `json:"mailbox_until,omitempty"`
		Record       *network.Signed `json:"record,omitempty"`
	}
	Attach struct {
		Account network.ID `json:"account"`
		Sig     []byte     `json:"sig"`
	}
	Attached struct {
		Ticket network.Signed `json:"ticket"`
	}
	ServersList struct {
		Servers []network.Signed `json:"servers"`
	}
	// Files lets the user into the file storage of the server for a few
	// minutes, over HTTPS on another port.
	Files struct {
		Port        uint16 `json:"port"`
		Fingerprint string `json:"fingerprint"`
		Session     uint64 `json:"session,string"`
		Credential  string `json:"credential"`
		// Account is the number of the user's account, to whom the files for
		// friends are addressed.
		Account int64 `json:"account,string"`
	}
	Resolve struct {
		Key   network.ID `json:"key"`
		Fresh bool       `json:"fresh,omitempty"`
	}
	Resolved struct {
		User network.Signed `json:"user"`
	}
	Send struct {
		To         network.ID `json:"to"`
		Ciphertext []byte     `json:"ct"`
		Expires    int64      `json:"expires"`
		// Receipt counts the message to the limit of receipts.
		Receipt bool `json:"receipt,omitempty"`
	}
	// Status answers Send and comes again when the state changes.
	Status struct {
		Msg   network.MsgID `json:"msg"`
		State SendState     `json:"state"`
	}
	MailboxOpen struct {
		Ticket network.Signed `json:"ticket"`
	}
	MailboxOpened struct {
		Quota   int   `json:"quota"`
		Expires int64 `json:"expires"`
	}
	Publish struct {
		User network.Signed `json:"user"`
	}
	Mail struct {
		Msg        network.MsgID `json:"msg"`
		Ciphertext []byte        `json:"ct"`
	}
	Ack struct {
		Msg network.MsgID `json:"msg"`
	}
)

// SendState is what the first relay knows about a message.
type SendState string

const (
	StateQueued SendState = "queued"
	StateStored SendState = "stored"
	StateFailed SendState = "failed"
)
