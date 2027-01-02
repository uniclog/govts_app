package network

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const labelMessage = "sono-message-v1"

// sealOverhead is what HPKE adds: the encapsulated key and the AEAD tag.
const sealOverhead = 32 + 16

var (
	// ErrDecrypt means the ciphertext is damaged or meant for another key.
	ErrDecrypt = errors.New("the message cannot be decrypted")
	// ErrRecipient means the sender wrote this message to someone else, who
	// passed it on as if it were meant for us.
	ErrRecipient = errors.New("the message was written to another user")
)

// MessageType is the kind of a message. A type this version does not know is
// not an error: the client then asks to update the application.
type MessageType string

const (
	MessageText     MessageType = "text"
	MessageReceipt  MessageType = "receipt"
	MessageReaction MessageType = "reaction"
)

// NoteID is the sender's own number of a message. Only the two people see it.
type NoteID [16]byte

func (id NoteID) MarshalText() ([]byte, error)     { return encodeText(id[:]), nil }
func (id *NoteID) UnmarshalText(text []byte) error { return decodeText(id[:], text) }

// NewNoteID returns a random message number.
func NewNoteID() NoteID {
	var id NoteID
	rand.Read(id[:]) // never fails: crypto/rand aborts the program instead
	return id
}

// Message is what one user writes to another.
type Message struct {
	Type MessageType `json:"type"`
	ID   NoteID      `json:"id"`
	From ID          `json:"from"`
	To   ID          `json:"to"`
	Sent int64       `json:"sent"`
	// Text and Files belong to MessageText. One of them may be missing.
	Text  string `json:"text,omitempty"`
	Files []File `json:"files,omitempty"`
	// Reaction belongs to MessageReaction.
	Reaction *Reaction `json:"reaction,omitempty"`
	// Name is what the sender calls themselves. Nobody has checked it.
	Name string `json:"name,omitempty"`
	// IDs are the received messages, for MessageReceipt.
	IDs []NoteID `json:"ids,omitempty"`
}

// Known reports whether this version understands the message.
func (m Message) Known() bool {
	return m.Type == MessageText || m.Type == MessageReceipt || m.Type == MessageReaction || m.Type == MessageCall || m.Type == MessageCallState
}

func (m Message) check() error {
	if m.Type == "" || len(m.Type) > maxTypeName {
		return invalid("wrong message type")
	}
	if m.ID == (NoteID{}) || m.From.IsZero() || m.To.IsZero() || m.Sent <= 0 {
		return invalid("incomplete message")
	}
	if err := CheckName(m.Name); err != nil {
		return err
	}
	switch m.Type {
	case MessageCall, MessageCallState:
		if len(m.Files) != 0 || m.Reaction != nil || len(m.IDs) != 0 || len(m.Text) > 1024 {
			return invalid("invalid call message")
		}
		if m.Type == MessageCallState {
			_, err := ParseCallUpdate(m.Text)
			return err
		}
		call, err := ParseCall(m.Text)
		if err != nil || call.ID != m.ID || call.Expires > m.Sent+CallLifetime.Milliseconds() {
			return invalid("invalid call invitation")
		}
	case MessageText:
		if err := CheckContent(m.Text, m.Files); err != nil {
			return err
		}
		if len(m.IDs) > 0 || m.Reaction != nil {
			return invalid("a text with parts of another message")
		}
	case MessageReaction:
		if m.Reaction == nil || m.Text != "" || len(m.Files) > 0 || len(m.IDs) > 0 {
			return invalid("wrong parts of a reaction")
		}
		return m.Reaction.check()
	case MessageReceipt:
		if len(m.IDs) == 0 || len(m.IDs) > MaxReceiptIDs || slices.Contains(m.IDs, NoteID{}) {
			return invalid("wrong message numbers")
		}
		if m.Text != "" || len(m.Files) > 0 || m.Reaction != nil {
			return invalid("a receipt with a text")
		}
	}
	return nil
}

// CheckContent reports whether a message can be sent.
func CheckContent(text string, files []File) error {
	if len(files) > MaxFiles {
		return invalid("too many files")
	}
	for _, file := range files {
		if err := file.check(); err != nil {
			return err
		}
	}
	if text == "" && len(files) > 0 {
		return nil
	}
	return CheckText(text)
}

// CheckText reports whether a text can be sent.
func CheckText(text string) error {
	switch {
	case strings.TrimSpace(text) == "":
		return invalid("the text is empty")
	case len(text) > MaxText:
		return invalid("the text is too long")
	case !utf8.ValidString(text) || strings.ContainsFunc(text, forbiddenInText):
		return invalid("the text has a forbidden character")
	}
	return nil
}

// CheckName reports whether a sender may call themselves this. No name is
// also right.
func CheckName(name string) error {
	if len(name) > MaxSenderName || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return invalid("wrong name")
	}
	return nil
}

func forbiddenInText(r rune) bool {
	return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
}

// MessageID returns the number servers know a ciphertext by.
func MessageID(ciphertext []byte) MsgID { return sha256.Sum256(ciphertext) }

// CheckCiphertext checks the size of a ciphertext, which is all a server can
// check about it.
func CheckCiphertext(ciphertext []byte) error {
	padded := len(ciphertext) - sealOverhead
	if padded <= 0 || padded%paddingBlock != 0 || len(ciphertext) > MaxCiphertext {
		return invalid("wrong ciphertext size")
	}
	return nil
}

// Seal signs a message and encrypts it for the owner of the record, which the
// caller got from OpenUser. From and To are filled in.
func Seal(sender *ChatKeys, recipient User, message Message) ([]byte, error) {
	message.From, message.To = sender.ID(), recipient.Key
	if err := message.check(); err != nil {
		return nil, err
	}
	signed, err := sign(labelMessage, sender.sign, message)
	if err != nil {
		return nil, err
	}
	plaintext, err := encodeJSON(signed)
	if err != nil {
		return nil, err
	}
	ciphertext, err := seal(recipient.Key, recipient.Enc, plaintext)
	if err != nil {
		return nil, err
	}
	if err := CheckCiphertext(ciphertext); err != nil {
		return nil, err
	}
	return ciphertext, nil
}

// Open decrypts a message to the owner of keys and checks who wrote it.
func Open(keys *ChatKeys, ciphertext []byte) (Message, error) {
	if err := CheckCiphertext(ciphertext); err != nil {
		return Message{}, err
	}
	private, err := hpke.NewDHKEMPrivateKey(keys.enc)
	if err != nil {
		return Message{}, err
	}
	plaintext, err := hpke.Open(private, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), sealInfo(keys.ID()), ciphertext)
	if err != nil {
		return Message{}, ErrDecrypt
	}
	var signed Signed
	if err := json.Unmarshal(plaintext, &signed); err != nil {
		return Message{}, invalid("wrong message envelope")
	}
	message, err := open(labelMessage, signed, func(m *Message) ID { return m.From })
	if err != nil {
		return Message{}, err
	}
	if message.To != keys.ID() {
		return Message{}, ErrRecipient
	}
	if err := message.check(); err != nil {
		return Message{}, err
	}
	return message, nil
}

// seal pads the plaintext with spaces, which JSON ignores, and encrypts it.
func seal(to ID, enc EncKey, plaintext []byte) ([]byte, error) {
	key, err := ecdh.X25519().NewPublicKey(enc[:])
	if err != nil {
		return nil, err
	}
	public, err := hpke.NewDHKEMPublicKey(key)
	if err != nil {
		return nil, err
	}
	if rest := len(plaintext) % paddingBlock; rest != 0 {
		plaintext = append(plaintext, bytes.Repeat([]byte(" "), paddingBlock-rest)...)
	}
	return hpke.Seal(public, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), sealInfo(to), plaintext)
}

// sealInfo ties the ciphertext to its purpose and recipient.
func sealInfo(to ID) []byte { return signedBytes(labelMessage, to[:]) }
