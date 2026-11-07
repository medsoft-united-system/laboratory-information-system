// Package secrets protects credentials using an external 256-bit application key.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
	"os"
)

type Cipher struct{ aead cipher.AEAD }

func Load(path string) (*Cipher, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot read LIS master key file")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("master key must be a regular file accessible only to its owner")
	}
	key, err := io.ReadAll(io.LimitReader(file, 33))
	if err != nil {
		return nil, errors.New("cannot read LIS master key file")
	}
	return New(key)
}

func New(key []byte) (*Cipher, error) {
	if len(key) != 32 {
		return nil, errors.New("LIS master key must contain exactly 32 raw bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Cipher{aead: aead}, nil
}

func (c *Cipher) Seal(value, scope string) ([]byte, error) {
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, errors.New("cannot generate credential nonce")
	}
	return c.aead.Seal(nonce, nonce, []byte(value), []byte(scope)), nil
}
func (c *Cipher) Open(value []byte, scope string) (string, error) {
	n := c.aead.NonceSize()
	if len(value) < n {
		return "", errors.New("cannot decrypt stored credentials")
	}
	plaintext, err := c.aead.Open(nil, value[:n], value[n:], []byte(scope))
	if err != nil {
		return "", errors.New("cannot decrypt stored credentials")
	}
	return string(plaintext), nil
}
