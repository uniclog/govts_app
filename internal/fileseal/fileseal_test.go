package fileseal

import (
	"bytes"
	"crypto/rand"
	"errors"
	"testing"
)

func TestSealedFileOpens(t *testing.T) {
	for _, size := range []int{0, 1, block - 1, block, block + 1, 3 * block} {
		plain, key := make([]byte, size), NewKey()
		rand.Read(plain)
		var sealed, opened bytes.Buffer
		if err := Seal(&sealed, bytes.NewReader(plain), key); err != nil {
			t.Fatal(err)
		}
		if err := Open(&opened, bytes.NewReader(sealed.Bytes()), key); err != nil || !bytes.Equal(opened.Bytes(), plain) {
			t.Fatalf("%d bytes: %v", size, err)
		}
		if got := PlainSize(int64(sealed.Len())); got != int64(size) {
			t.Errorf("size %d, want %d", got, size)
		}
		if size > 32 && bytes.Contains(sealed.Bytes(), plain[:32]) {
			t.Error("the text is not encrypted")
		}
	}
}

func TestDamagedFileDoesNotOpen(t *testing.T) {
	key := NewKey()
	var buffer bytes.Buffer
	if err := Seal(&buffer, bytes.NewReader(make([]byte, 3*block)), key); err != nil {
		t.Fatal(err)
	}
	sealed := buffer.Bytes()
	const whole = block + 16
	changed := bytes.Clone(sealed)
	changed[whole+5] ^= 1
	swapped := append(append(bytes.Clone(sealed[whole:2*whole]), sealed[:whole]...), sealed[2*whole:]...)
	for name, data := range map[string][]byte{"changed": changed, "cut": sealed[:2*whole], "empty": nil, "swapped": swapped, "longer": append(bytes.Clone(sealed), 0)} {
		if err := Open(&bytes.Buffer{}, bytes.NewReader(data), key); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := Open(&bytes.Buffer{}, bytes.NewReader(sealed), NewKey()); !errors.Is(err, ErrDamaged) {
		t.Errorf("another key: %v", err)
	}
}
