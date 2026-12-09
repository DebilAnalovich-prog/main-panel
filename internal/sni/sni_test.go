package sni

import (
	"bufio"
	"bytes"
	"testing"
)

func clientHello(host string) []byte {
	var body []byte
	body = append(body, 0x03, 0x03)          // legacy_version
	body = append(body, make([]byte, 32)...) // random
	body = append(body, 0)                   // session id length
	body = append(body, 0, 2, 0x13, 0x01)    // cipher suites
	body = append(body, 1, 0)                // compression methods

	var exts []byte
	if host != "" {
		name := []byte(host)
		list := make([]byte, 0, 3+len(name))
		list = append(list, 0) // host_name
		list = append(list, byte(len(name)>>8), byte(len(name)))
		list = append(list, name...)
		sniData := make([]byte, 0, 2+len(list))
		sniData = append(sniData, byte(len(list)>>8), byte(len(list)))
		sniData = append(sniData, list...)

		ext := make([]byte, 0, 4+len(sniData))
		ext = append(ext, 0x00, 0x00) // server_name
		ext = append(ext, byte(len(sniData)>>8), byte(len(sniData)))
		ext = append(ext, sniData...)
		exts = append(exts, ext...)
	}
	body = append(body, byte(len(exts)>>8), byte(len(exts)))
	body = append(body, exts...)

	hs := make([]byte, 0, 4+len(body))
	hs = append(hs, 0x01)
	hs = append(hs, byte(len(body)>>16), byte(len(body)>>8), byte(len(body)))
	hs = append(hs, body...)

	rec := make([]byte, 0, 5+len(hs))
	rec = append(rec, 0x16, 0x03, 0x01)
	rec = append(rec, byte(len(hs)>>8), byte(len(hs)))
	rec = append(rec, hs...)
	return rec
}

func TestParseHost(t *testing.T) {
	host, err := Parse(clientHello("api.telegram.org"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if host != "api.telegram.org" {
		t.Fatalf("host = %q", host)
	}
}

func TestParseNoSNI(t *testing.T) {
	host, err := Parse(clientHello(""))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if host != "" {
		t.Fatalf("host = %q, want empty", host)
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	if _, err := Parse([]byte("GET / HTTP/1.1\r\n")); err == nil {
		t.Fatal("expected error")
	}
}

func TestReadHello(t *testing.T) {
	rec := clientHello("hook.example.com")
	r := bufio.NewReader(bytes.NewReader(rec))
	host, got, err := ReadHello(r)
	if err != nil {
		t.Fatalf("ReadHello: %v", err)
	}
	if host != "hook.example.com" {
		t.Fatalf("host = %q", host)
	}
	if !bytes.Equal(got, rec) {
		t.Fatal("record mismatch")
	}
	if n := r.Buffered(); n != len(rec) {
		t.Fatalf("buffered = %d, want %d", n, len(rec))
	}
}

func TestParseTruncated(t *testing.T) {
	rec := clientHello("example.com")
	for _, cut := range []int{3, 10, 20, 30} {
		if _, err := Parse(rec[:cut]); err == nil {
			t.Fatalf("cut %d: expected error", cut)
		}
	}
}

func TestRecordLengthGuard(t *testing.T) {
	hdr := []byte{0x16, 0x03, 0x01, 0xff, 0xff}
	r := bufio.NewReader(bytes.NewReader(hdr))
	if _, err := ReadRecord(r); err == nil {
		t.Fatal("expected oversized record error")
	}
}
