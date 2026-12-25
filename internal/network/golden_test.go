package network

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files after a deliberate change of format")

type golden struct {
	Contact    string            `json:"contact"`
	Enc        EncKey            `json:"enc"`
	Records    map[string]Signed `json:"records"`
	Ciphertext []byte            `json:"ciphertext"`
	Message    Message           `json:"message"`
}

// TestFormatHasNotChanged compares today's records with those saved in
// testdata. Servers of different versions read each other's records, so a
// change here must be deliberate.
func TestFormatHasNotChanged(t *testing.T) {
	path := filepath.Join("testdata", "golden.json")
	alice, bob := chatKeys(t, 1), chatKeys(t, 2)
	message := textTo("Привет, <Игорь>!")
	message.Name, message.From, message.To = "Иван", alice.ID(), bob.ID()

	var want golden
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &want); err != nil {
			t.Fatal(err)
		}
	} else if !*update {
		t.Fatal(err)
	}
	if *update {
		want.Ciphertext = must[[]byte](t)(Seal(alice, recipient(t, bob), message))
	}

	// Encryption is random, so the saved ciphertext is only opened. All the
	// rest is made again from the same keys and must match byte for byte.
	signed := must[Signed](t)
	got := golden{
		Contact: FormatContact(alice.ID()), Enc: alice.EncKey(), Ciphertext: want.Ciphertext, Message: message,
		Records: map[string]Signed{
			"server":  signed(SignServer(serverKey(1), goodServer(), testNow)),
			"user":    signed(SignUser(alice, goodUser(), testNow)),
			"ticket":  signed(SignTicket(serverKey(1), Ticket{User: alice.ID(), Issued: at(0), Expires: at(TicketTTL)}, testNow)),
			"put":     signed(SignPut(serverKey(1), Put{Mailbox: PublicID(serverKey(2)), To: bob.ID(), Expires: at(MessageTTL)}, want.Ciphertext, testNow)),
			"reply":   signed(SignReply(serverKey(2), Reply{Msg: MessageID(want.Ciphertext), Code: ReplyStored, Time: at(0)}, testNow)),
			"tree":    signed(SignRoot(serverKey(1), Root{Number: 7, Issued: at(0)}, testNow)),
			"message": signed(sign(labelMessage, alice.sign, message)),
		},
	}
	if *update {
		data := must[[]byte](t)(json.MarshalIndent(got, "", "  "))
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if got.Contact != want.Contact || got.Enc != want.Enc {
		t.Errorf("the keys of the same seed changed: %s, %v", got.Contact, got.Enc)
	}
	for name, record := range got.Records {
		if !reflect.DeepEqual(record, want.Records[name]) {
			t.Errorf("%s changed:\n got %s\nwant %s", name, record.Body, want.Records[name].Body)
		}
	}
	if opened, err := Open(bob, want.Ciphertext); err != nil || !reflect.DeepEqual(opened, want.Message) {
		t.Errorf("the saved message opened as %+v: %v", opened, err)
	}
}
