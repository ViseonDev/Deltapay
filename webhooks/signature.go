// Package webhooks holds the signature scheme shared by inbound verification
// and outbound delivery.
//
// A signed request carries a header such as
//
//	Deltapay-Signature: t=1760000000,v1=5257a869e7ecebeda32affa62cdca3fa51cad7e77a0e56ff536d0ce8e108d8bd
//
// where v1 is hex(HMAC-SHA256(secret, t + "." + body)). Several v1 values may
// be present while a secret is being rotated. The timestamp bounds replays.
// This is the same layout Stripe uses, so one verifier serves both.
package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/ViseonDev/Deltapay/errs"
)

// Header is the signature header deltapay sends.
const Header = "Deltapay-Signature"

// DefaultTolerance is the accepted clock difference between signer and verifier.
const DefaultTolerance = 5 * time.Minute

// Error codes returned by this package.
var (
	ErrMalformedSignature = errs.New("webhooks.malformed_signature", "malformed signature header")
	ErrInvalidSignature   = errs.New("webhooks.invalid_signature", "signature does not match")
	ErrTimestamp          = errs.New("webhooks.timestamp_out_of_tolerance", "signature timestamp outside tolerance")
)

// Signature is a parsed signature header.
type Signature struct {
	Timestamp int64
	V1        [][]byte // candidate HMACs
}

// Compute returns HMAC-SHA256(secret, ts + "." + body).
func Compute(secret []byte, ts int64, body []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(strconv.FormatInt(ts, 10)))
	m.Write([]byte{'.'})
	m.Write(body)
	return m.Sum(nil)
}

// Sign returns a header value "t=<ts>,v1=<hex>" for body signed at t.
func Sign(secret []byte, t time.Time, body []byte) string {
	ts := t.Unix()
	return "t=" + strconv.FormatInt(ts, 10) + ",v1=" + hex.EncodeToString(Compute(secret, ts, body))
}

// Parse reads "t=<unix>,v1=<hex>[,v1=<hex>...]". Unknown keys (v0, ...) are ignored.
func Parse(header string) (Signature, error) {
	var sig Signature
	if len(header) > 4096 {
		return sig, ErrMalformedSignature.With("signature header too long")
	}
	seenT := false
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			return Signature{}, ErrMalformedSignature.With("expected key=value pairs")
		}
		switch k {
		case "t":
			ts, err := strconv.ParseInt(v, 10, 64)
			if err != nil || ts <= 0 || seenT {
				return Signature{}, ErrMalformedSignature.With("bad or repeated timestamp")
			}
			sig.Timestamp, seenT = ts, true
		case "v1":
			b, err := hex.DecodeString(v)
			if err != nil || len(b) != sha256.Size {
				return Signature{}, ErrMalformedSignature.With("v1 must be a hex SHA-256 HMAC")
			}
			sig.V1 = append(sig.V1, b)
		}
	}
	if !seenT || len(sig.V1) == 0 {
		return Signature{}, ErrMalformedSignature.With("timestamp and v1 signature are required")
	}
	return sig, nil
}

// Verify checks header against body for any of secrets, with the timestamp
// within tolerance of now. Comparisons are constant time.
func Verify(secrets [][]byte, header string, body []byte, now time.Time, tolerance time.Duration) error {
	sig, err := Parse(header)
	if err != nil {
		return err
	}
	if tolerance <= 0 {
		tolerance = DefaultTolerance
	}
	age := now.Sub(time.Unix(sig.Timestamp, 0))
	if age > tolerance || age < -tolerance {
		return ErrTimestamp.With("signature timestamp is " + age.Round(time.Second).String() + " from now")
	}
	for _, secret := range secrets {
		want := Compute(secret, sig.Timestamp, body)
		for _, got := range sig.V1 {
			if hmac.Equal(want, got) {
				return nil
			}
		}
	}
	return ErrInvalidSignature
}
