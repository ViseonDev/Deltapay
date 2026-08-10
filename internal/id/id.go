// Package id generates UUIDv7 identifiers (RFC 9562): time-ordered, so new
// rows land at the end of B-tree indexes.
package id

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"time"
)

// New returns a UUIDv7 string for time t, e.g. "0198c1a2-7f3e-7b21-9c4d-5e6f70819a2b".
func New(t time.Time) string {
	var u [16]byte
	binary.BigEndian.PutUint64(u[0:8], uint64(t.UnixMilli())<<16) //nolint:gosec // ms since 1970 fits in 48 bits until year 10889
	_, _ = rand.Read(u[6:])
	u[6] = (u[6] & 0x0f) | 0x70 // version 7
	u[8] = (u[8] & 0x3f) | 0x80 // RFC 9562 variant
	return format(u)
}

// Valid reports whether s is a canonical lowercase UUID string.
func Valid(s string) bool {
	_, err := parse(s)
	return err == nil
}

func format(u [16]byte) string {
	var b [36]byte
	hex.Encode(b[0:8], u[0:4])
	b[8] = '-'
	hex.Encode(b[9:13], u[4:6])
	b[13] = '-'
	hex.Encode(b[14:18], u[6:8])
	b[18] = '-'
	hex.Encode(b[19:23], u[8:10])
	b[23] = '-'
	hex.Encode(b[24:], u[10:])
	return string(b[:])
}

func parse(s string) ([16]byte, error) {
	var u [16]byte
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return u, errors.New("id: bad format")
	}
	compact := s[0:8] + s[9:13] + s[14:18] + s[19:23] + s[24:]
	for i := 0; i < len(compact); i++ {
		if c := compact[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return u, errors.New("id: not lowercase hex")
		}
	}
	_, err := hex.Decode(u[:], []byte(compact))
	return u, err
}
