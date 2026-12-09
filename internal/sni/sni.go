// Package sni reads the server name from a TLS ClientHello without terminating
// the connection.
//
// The relay needs exactly one fact from the handshake: which host the client is
// asking for. Everything else stays opaque, so TLS passthrough keeps Telegram's
// certificate end to end.
package sni

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

// MaxRecordSize is the largest TLS record we are willing to buffer.
const MaxRecordSize = 16 * 1024

// ErrNotTLS is returned for a non-TLS first record.
var ErrNotTLS = errors.New("sni: not a TLS handshake")

// ReadRecord reads one TLS record and returns the raw bytes (header included).
// The bytes stay in the reader's buffer, so the caller can replay them to an
// upstream connection or hand the reader to crypto/tls.
func ReadRecord(r *bufio.Reader) ([]byte, error) {
	header, err := r.Peek(5)
	if err != nil {
		return nil, fmt.Errorf("sni: read record header: %w", err)
	}
	if header[0] != 0x16 {
		return nil, ErrNotTLS
	}
	n := int(binary.BigEndian.Uint16(header[3:5]))
	if n <= 0 || n > MaxRecordSize {
		return nil, fmt.Errorf("sni: invalid record length %d", n)
	}
	record, err := r.Peek(5 + n)
	if err != nil {
		return nil, fmt.Errorf("sni: read record body: %w", err)
	}
	return record, nil
}

// Parse extracts the SNI host name from a TLS record. It returns "" when the
// client sent no server name.
func Parse(record []byte) (string, error) {
	if len(record) < 5+4 {
		return "", errors.New("sni: record is too short")
	}
	if record[0] != 0x16 {
		return "", ErrNotTLS
	}
	body := record[5:]
	if len(body) < 4 || body[0] != 0x01 {
		return "", errors.New("sni: not a ClientHello")
	}
	hsLen := int(body[1])<<16 | int(body[2])<<8 | int(body[3])
	if hsLen < 34 || 4+hsLen > len(body) {
		return "", errors.New("sni: bad ClientHello length")
	}
	hello := body[4 : 4+hsLen]
	p := 0
	read := func(n int) ([]byte, error) {
		if n < 0 || p+n > len(hello) {
			return nil, errors.New("sni: truncated ClientHello")
		}
		v := hello[p : p+n]
		p += n
		return v, nil
	}
	if _, err := read(2 + 32); err != nil { // legacy_version + random
		return "", err
	}
	sidLen, err := read(1)
	if err != nil {
		return "", err
	}
	if _, err := read(int(sidLen[0])); err != nil {
		return "", err
	}
	csLen, err := read(2)
	if err != nil {
		return "", err
	}
	if _, err := read(int(binary.BigEndian.Uint16(csLen))); err != nil {
		return "", err
	}
	compLen, err := read(1)
	if err != nil {
		return "", err
	}
	if _, err := read(int(compLen[0])); err != nil {
		return "", err
	}
	if p == len(hello) { // no extensions
		return "", nil
	}
	extLenRaw, err := read(2)
	if err != nil {
		return "", err
	}
	extLen := int(binary.BigEndian.Uint16(extLenRaw))
	extensions, err := read(extLen)
	if err != nil {
		return "", err
	}
	return parseExtensions(extensions)
}

func parseExtensions(extensions []byte) (string, error) {
	for len(extensions) >= 4 {
		typ := binary.BigEndian.Uint16(extensions[0:2])
		n := int(binary.BigEndian.Uint16(extensions[2:4]))
		extensions = extensions[4:]
		if n > len(extensions) {
			return "", errors.New("sni: truncated extension")
		}
		data := extensions[:n]
		extensions = extensions[n:]
		if typ != 0x0000 {
			continue
		}
		// ServerNameList: uint16 list length, then entries.
		if len(data) < 2 {
			return "", errors.New("sni: empty server name list")
		}
		listLen := int(binary.BigEndian.Uint16(data[0:2]))
		rest := data[2:]
		if listLen > len(rest) {
			return "", errors.New("sni: bad server name list")
		}
		rest = rest[:listLen]
		for len(rest) >= 3 {
			nameType := rest[0]
			nameLen := int(binary.BigEndian.Uint16(rest[1:3]))
			rest = rest[3:]
			if nameLen > len(rest) {
				return "", errors.New("sni: bad server name")
			}
			if nameType == 0 {
				host := strings.TrimSuffix(string(rest[:nameLen]), ".")
				if !validHost(host) {
					return "", errors.New("sni: invalid host name")
				}
				return strings.ToLower(host), nil
			}
			rest = rest[nameLen:]
		}
		return "", nil
	}
	return "", nil
}

func validHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for _, r := range host {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-':
		default:
			return false
		}
	}
	return true
}

// ReadHello reads a TLS record from r and returns its SNI. The returned bytes
// are the exact record, suitable for writing to an upstream before splicing.
func ReadHello(r *bufio.Reader) (string, []byte, error) {
	record, err := ReadRecord(r)
	if err != nil {
		return "", nil, err
	}
	host, err := Parse(record)
	if err != nil {
		return "", record, err
	}
	return host, record, nil
}

// Drain reads and discards everything, used to keep a rejected connection from
// resetting before the client sees a clean close.
func Drain(c io.Reader) {
	_, _ = io.Copy(io.Discard, io.LimitReader(c, 4096))
}
