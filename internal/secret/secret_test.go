package secret

import (
	"bytes"
	"crypto/rand"
	"strings"
	"testing"
)

func testKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return key
}

func TestSealOpen(t *testing.T) {
	box, err := New(testKey(t))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := box.Seal("123456789:AAHsecret-token-value")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("AAHsecret")) {
		t.Fatal("ciphertext contains plaintext")
	}
	got, err := box.Open(sealed)
	if err != nil {
		t.Fatal(err)
	}
	if got != "123456789:AAHsecret-token-value" {
		t.Fatalf("got %q", got)
	}
}

func TestOpenWithWrongKey(t *testing.T) {
	box, _ := New(testKey(t))
	sealed, _ := box.Seal("secret")
	other, _ := New(testKey(t))
	if _, err := other.Open(sealed); err == nil {
		t.Fatal("expected error with another key")
	}
}

func TestNewRejectsShortKey(t *testing.T) {
	if _, err := New(make([]byte, 16)); err == nil {
		t.Fatal("expected error")
	}
}

func TestMaskToken(t *testing.T) {
	cases := map[string]string{
		"123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw": "123456789:***Dsaw",
		"":    "",
		"abc": "***",
	}
	for in, want := range cases {
		if got := MaskToken(in); got != want {
			t.Fatalf("MaskToken(%q) = %q, want %q", in, got, want)
		}
	}
	if strings.Contains(MaskToken("123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw"), "AAHdq") {
		t.Fatal("mask leaks token body")
	}
}
