// Package seal signs short values that pass through an untrusted client. The
// values are signed, but they aren't encrypted.
package seal

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

const maxSealed = 4096

// ErrInvalid is returned for every invalid value.
var ErrInvalid = errors.New("invalid or changed value")

// Sealer signs values with a key that exists only in this process.
type Sealer struct{ key [32]byte }

// New creates a sealer with a new random key.
func New() *Sealer {
	var s Sealer
	rand.Read(s.key[:]) // Never returns an error.
	return &s
}

func (s *Sealer) mac(purpose, payload string) []byte {
	m := hmac.New(sha256.New, s.key[:])
	m.Write([]byte(purpose + "\x00" + payload))
	return m.Sum(nil)
}

// Seal encodes and signs v for one purpose.
func (s *Sealer) Seal(purpose string, v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	p := base64.RawURLEncoding.EncodeToString(b)
	return p + "." + base64.RawURLEncoding.EncodeToString(s.mac(purpose, p)), nil
}

// Open checks a value's signature and purpose before decoding it.
func (s *Sealer) Open(purpose, sealed string, v any) error {
	p, sig, ok := strings.Cut(sealed, ".")
	if !ok || len(sealed) > maxSealed {
		return ErrInvalid
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, s.mac(purpose, p)) {
		return ErrInvalid
	}
	b, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil || json.Unmarshal(b, v) != nil {
		return ErrInvalid
	}
	return nil
}
