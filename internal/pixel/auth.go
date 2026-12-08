// Package pixel carries the byte-parity port of pixel-startup v1.8.x auth
// (src/pixel_startup/security/auth.py), shared by the Laravel Go app and the
// plain net/http control. Two cookie formats are accepted, fail-closed
// (unset secret never verifies):
//   - legacy node: "<issued_ms>.<hex64>" with HMAC-SHA256 over
//     "pixel-office-session:<issued_ms>", 12h rolling TTL (G20 cutover parity)
//   - python/v1: "v1.<expiry_ms>.<hex64>" with HMAC-SHA256 over
//     "v1.<expiry_ms>"
package pixel

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

const (
	CookieName      = "pixel_session"
	jsMessagePrefix = "pixel-office-session:" // byte-identical with v1 auth.py
	jsTTLms         = int64(12 * 3600 * 1000)
	SessionTTL      = 12 * time.Hour
)

// Now is the injected clock (v1 passes now_ms explicitly). Tests override it.
var Now = time.Now

func sign(secret, message string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// CreateSessionCookie issues a self-expiring v1 cookie
// (parity create_session_cookie).
func CreateSessionCookie(secret string, ttl time.Duration, now time.Time) string {
	expiry := now.Add(ttl).UnixMilli()
	message := "v1." + strconv.FormatInt(expiry, 10)
	return message + "." + sign(secret, message)
}

// VerifySessionCookie verifies BOTH accepted formats at parity
// (verify_session_cookie). The legacy path accepts future-issued stamps
// exactly as v1 does (difference <= TTL, no lower bound).
func VerifySessionCookie(secret, cookie string, now time.Time) bool {
	if strings.Count(cookie, ".") == 1 { // legacy node format
		issued, sig, ok := strings.Cut(cookie, ".")
		if !ok || !allDigits(issued) || len(sig) != 64 {
			return false
		}
		if !hmac.Equal([]byte(sign(secret, jsMessagePrefix+issued)), []byte(sig)) {
			return false
		}
		issuedMs, err := strconv.ParseInt(issued, 10, 64)
		if err != nil {
			return false
		}
		return now.UnixMilli()-issuedMs <= jsTTLms
	}
	parts := strings.Split(cookie, ".")
	if len(parts) != 3 || parts[0] != "v1" || !allDigits(parts[1]) {
		return false
	}
	if !hmac.Equal([]byte(sign(secret, "v1."+parts[1])), []byte(parts[2])) {
		return false
	}
	expiry, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return false
	}
	return expiry >= now.UnixMilli()
}
