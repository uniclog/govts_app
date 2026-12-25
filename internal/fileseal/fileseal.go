// Package fileseal encrypts files for friends. The storage of a server sees
// only the size; whoever has the key also notices any change, a cut end
// included.
package fileseal

import (
	"bufio"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
)

const (
	// KeySize is the length of a key. Every file has its own.
	KeySize = chacha20poly1305.KeySize

	block = 64 << 10
)

// ErrDamaged means a wrong key or a changed file.
var ErrDamaged = errors.New("the file is damaged or the key is wrong")

// PlainSize returns the size of a file by that of the encrypted one.
func PlainSize(sealed int64) int64 {
	const whole = block + chacha20poly1305.Overhead
	return sealed - (sealed+whole-1)/whole*chacha20poly1305.Overhead
}

// NewKey returns a key for one file.
func NewKey() []byte {
	key := make([]byte, KeySize)
	rand.Read(key) // never fails
	return key
}

// nonce is the number of a block and a mark of the last one. A key is used
// for one file only, so the pairs never repeat.
func nonce(number uint64, last bool) []byte {
	n := make([]byte, chacha20poly1305.NonceSize)
	binary.BigEndian.PutUint64(n[3:], number)
	if last {
		n[len(n)-1] = 1
	}
	return n
}

// Seal encrypts source.
func Seal(destination io.Writer, source io.Reader, key []byte) error {
	return convert(destination, source, key, block, func(aead aead, n, b []byte) ([]byte, error) { return aead.Seal(nil, n, b, nil), nil })
}

// Open decrypts what Seal has made. After an error nothing written to
// destination may be used.
func Open(destination io.Writer, source io.Reader, key []byte) error {
	return convert(destination, source, key, block+chacha20poly1305.Overhead, func(aead aead, n, b []byte) ([]byte, error) {
		plain, err := aead.Open(nil, n, b, nil)
		if err != nil {
			return nil, ErrDamaged
		}
		return plain, nil
	})
}

type aead interface {
	Seal(dst, nonce, plaintext, data []byte) []byte
	Open(dst, nonce, ciphertext, data []byte) ([]byte, error)
}

func convert(destination io.Writer, source io.Reader, key []byte, size int, one func(aead, []byte, []byte) ([]byte, error)) error {
	cipher, err := chacha20poly1305.New(key)
	if err != nil {
		return err
	}
	reader, buffer := bufio.NewReaderSize(source, size), make([]byte, size)
	for number := uint64(0); ; number++ {
		n, err := io.ReadFull(reader, buffer)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		_, end := reader.Peek(1)
		if end != nil && end != io.EOF {
			return end
		}
		out, err := one(cipher, nonce(number, end == io.EOF), buffer[:n])
		if err != nil {
			return err
		}
		if _, err := destination.Write(out); err != nil {
			return err
		}
		if end == io.EOF {
			return nil
		}
	}
}
