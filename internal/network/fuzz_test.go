package network

import (
	"crypto/ed25519"
	"encoding/json"
	"testing"
)

func FuzzParseContact(f *testing.F) {
	f.Add(FormatContact(PublicID(serverKey(1))))
	f.Add("sono:")
	f.Fuzz(func(t *testing.T, value string) {
		id, err := ParseContact(value)
		if err != nil {
			return
		}
		if again, err := ParseContact(FormatContact(id)); err != nil || again != id {
			t.Fatalf("%q does not survive a round trip: %v", value, err)
		}
	})
}

// FuzzOpenRecord feeds any bytes as the body of every record. The signature is
// made for the key the body names when that key is ours, so the input gets
// past the signature to the checks behind it.
func FuzzOpenRecord(f *testing.F) {
	for _, record := range signedRecords(f) {
		f.Add([]byte(record.signed.Body))
	}
	key := serverKey(1)
	user := goodUser()
	user.Key, user.Enc = PublicID(key), EncKey{1}
	body, err := encodeJSON(user)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(body)
	f.Fuzz(func(t *testing.T, body []byte) {
		signed := func(label string) Signed {
			return Signed{Body: body, Sig: ed25519.Sign(key, signedBytes(label, body))}
		}
		if record, err := OpenServer(signed(labelServer), testNow); err == nil {
			reopens(t, labelServer, key, record, func(s Signed) error { _, err := OpenServer(s, testNow); return err })
		}
		if record, err := OpenUser(signed(labelUser), testNow); err == nil {
			reopens(t, labelUser, key, record, func(s Signed) error { _, err := OpenUser(s, testNow); return err })
		}
		if record, err := OpenTicket(signed(labelTicket), testNow); err == nil {
			reopens(t, labelTicket, key, record, func(s Signed) error { _, err := OpenTicket(s, testNow); return err })
		}
		if record, err := OpenRoot(signed(labelTree), testNow); err == nil {
			reopens(t, labelTree, key, record, func(s Signed) error { _, err := OpenRoot(s, testNow); return err })
		}
		if record, err := openRecord(labelPut, signed(labelPut), func(r *Put) ID { return r.Origin }, testNow); err == nil && record.Origin != PublicID(key) {
			t.Fatal("a request with another origin was accepted")
		}
		if record, err := openRecord(labelReply, signed(labelReply), func(r *Reply) ID { return r.Server }, testNow); err == nil && record.Server != PublicID(key) {
			t.Fatal("a reply of another server was accepted")
		}
	})
}

// reopens checks that an accepted record stays acceptable when it is encoded
// again.
func reopens(t *testing.T, label string, key ed25519.PrivateKey, record any, open func(Signed) error) {
	t.Helper()
	signed, err := sign(label, key, record)
	if err != nil {
		return // encoded again, the body may be too long
	}
	if err := open(signed); err != nil {
		t.Fatalf("%s does not reopen: %v", signed.Body, err)
	}
}

// FuzzOpenMessage encrypts any bytes to a user, as a dishonest sender can.
func FuzzOpenMessage(f *testing.F) {
	alice, bob := chatKeys(f, 1), chatKeys(f, 2)
	message := textTo("hi")
	message.From, message.To = alice.ID(), bob.ID()
	body, err := encodeJSON(message)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(body, true)
	f.Add([]byte(`{"body":"e30=","sig":""}`), false)
	f.Fuzz(func(t *testing.T, data []byte, signIt bool) {
		plaintext := data
		if signIt {
			plaintext, _ = json.Marshal(Signed{Body: data, Sig: ed25519.Sign(alice.sign, signedBytes(labelMessage, data))})
		}
		ciphertext, err := seal(bob.ID(), bob.EncKey(), plaintext)
		if err != nil {
			t.Fatal(err)
		}
		opened, err := Open(bob, ciphertext)
		if err != nil {
			return
		}
		if opened.From != alice.ID() || opened.To != bob.ID() || opened.check() != nil {
			t.Fatalf("accepted %+v", opened)
		}
	})
}
