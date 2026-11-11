package httpui

import (
	"bytes"
	"testing"
	"time"

	"laboratory-information-system/lis/internal/infrastructure/secrets"
)

func TestNavigationIsAuthenticatedAndExpires(t *testing.T) {
	cipher, _ := secrets.New(bytes.Repeat([]byte{1}, 32))
	now := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	nav := navigation{cipher: cipher, now: func() time.Time { return now }}
	input := navigationState{Kind: "page", EndpointID: "55555555-5555-4555-8555-555555555555", Origin: "https://his.example", Version: 1, Status: "active", Count: 20, Next: "https://his.example/fhir/ServiceRequest?_cursor=opaque"}
	encoded, err := nav.encode(input)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := nav.decode(encoded, "page")
	if err != nil || decoded.Next != input.Next {
		t.Fatalf("decode: %v", err)
	}
	if _, err = nav.decode(encoded, "detail"); err == nil {
		t.Fatal("page token used as detail token")
	}
	changed := []byte(encoded)
	if changed[8] == 'A' {
		changed[8] = 'B'
	} else {
		changed[8] = 'A'
	}
	if _, err = nav.decode(string(changed), "page"); err == nil {
		t.Fatal("tampered token accepted")
	}
	nav.now = func() time.Time { return now.Add(16 * time.Minute) }
	if _, err = nav.decode(encoded, "page"); err == nil {
		t.Fatal("expired navigation accepted")
	}
}
