package network

import (
	"encoding/hex"
	"net"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"uniclog.io/sonoryx/internal/domain"
)

// File leads to a file that the sender keeps on their server. Whoever has
// this may download and read it; the server can only do the first.
type File struct {
	// Server is where the file is. One who uses the same server knows a way
	// to it that may be better than Addr.
	Server ID `json:"server"`
	// Addr is the file storage, which has its own HTTPS port, and Pin the
	// hash of its certificate.
	Addr string `json:"addr"`
	Pin  string `json:"pin"`
	// ID and SHA256 are those of the encrypted file.
	ID     int64  `json:"id"`
	SHA256 string `json:"sha256"`
	Key    []byte `json:"key"`
	// Name and Size are of the file itself.
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func (f File) check() error {
	host, port, err := net.SplitHostPort(f.Addr)
	if err != nil || host == "" || len(f.Addr) > maxFileAddr || strings.ContainsAny(host, "/?@<> ") {
		return invalid("wrong address of a file")
	}
	if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
		return invalid("wrong port of a file")
	}
	if f.Server.IsZero() {
		return invalid("a file without a server")
	}
	hash, err := hex.DecodeString(f.SHA256)
	if err != nil || len(hash) != 32 || strings.ToLower(f.SHA256) != f.SHA256 || f.Pin == "" || len(f.Pin) > maxFilePin || len(f.Key) != 32 || f.ID <= 0 || f.Size < 0 {
		return invalid("incomplete file")
	}
	if f.Name == "" || len(f.Name) > maxFileName || !utf8.ValidString(f.Name) || strings.ContainsFunc(f.Name, unicode.IsControl) {
		return invalid("wrong file name")
	}
	return nil
}

// Reaction puts an emoji on a message or takes it back.
type Reaction struct {
	// To is the message. Own tells that the one who reacts has written it:
	// numbers of two people may coincide.
	To    NoteID `json:"to"`
	Own   bool   `json:"own,omitempty"`
	Emoji string `json:"emoji"`
	On    bool   `json:"on"`
}

func (r Reaction) check() error {
	if _, known := domain.ChatReactionCode(r.Emoji); !known || r.To == (NoteID{}) {
		return invalid("wrong reaction")
	}
	return nil
}
