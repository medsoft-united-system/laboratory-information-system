package secrets

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestEncryption(t *testing.T) {
	c, err := New(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	first, err := c.Seal("api-key", "endpoint:api")
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Seal("api-key", "endpoint:api")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, second) || bytes.Contains(first, []byte("api-key")) {
		t.Fatal("ciphertext must be opaque and randomized")
	}
	got, err := c.Open(first, "endpoint:api")
	if err != nil || got != "api-key" {
		t.Fatalf("round trip: %q %v", got, err)
	}
	if _, err = c.Open(first, "other:api"); err == nil {
		t.Fatal("ciphertext can be moved between endpoints")
	}
	first[len(first)-1] ^= 1
	if _, err = c.Open(first, "endpoint:api"); err == nil {
		t.Fatal("tampered ciphertext accepted")
	}
	wrong, _ := New(bytes.Repeat([]byte{2}, 32))
	if _, err = wrong.Open(second, "endpoint:api"); err == nil {
		t.Fatal("wrong master key accepted")
	}
}

func TestMasterKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.key")
	if err := os.WriteFile(path, bytes.Repeat([]byte{1}, 32), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := first.Seal("refresh", "scope")
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := restarted.Open(data, "scope"); err != nil || got != "refresh" {
		t.Fatal("restart cannot decrypt")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("publicly readable key accepted")
	}
}
