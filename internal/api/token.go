package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// tokenSigner issues and verifies short-lived HMAC-SHA256 download tokens
// bound to a single task ID.
type tokenSigner struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

func (s *tokenSigner) mac(taskID string, expires int64) []byte {
	h := hmac.New(sha256.New, s.secret)
	h.Write([]byte(taskID))
	h.Write([]byte{0})
	h.Write([]byte(strconv.FormatInt(expires, 10)))
	return h.Sum(nil)
}

// Issue returns a token of the form "<unix-expiry>.<base64url-mac>", clamped
// to maxExpires when provided.
func (s *tokenSigner) Issue(taskID string, maxExpires *time.Time) (token string, expires time.Time) {
	expires = s.now().Add(s.ttl)
	if maxExpires != nil && maxExpires.Before(expires) {
		expires = *maxExpires
	}
	exp := expires.Unix()
	sig := base64.RawURLEncoding.EncodeToString(s.mac(taskID, exp))
	return strconv.FormatInt(exp, 10) + "." + sig, expires
}

// Verify reports whether token is a valid, unexpired token for taskID.
func (s *tokenSigner) Verify(taskID, token string) bool {
	expRaw, sigRaw, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	exp, err := strconv.ParseInt(expRaw, 10, 64)
	if err != nil || s.now().Unix() > exp {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigRaw)
	if err != nil {
		return false
	}
	return hmac.Equal(sig, s.mac(taskID, exp))
}
