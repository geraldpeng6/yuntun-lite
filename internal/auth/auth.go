// Package auth implements the single-admin pairing flow, session cookies and
// one-time proxy tickets.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/geraldpeng6/yuntun-lite/internal/store"
)

// CookieName is the session cookie. The yuntun_ prefix keeps it apart from
// cookies apps set on their own ports.
const CookieName = "yuntun_sid"

const (
	// metaKeyHash holds the sha256 of the current pairing code.
	metaKeyHash = "pairing_hash"
	// metaKeyCode holds the plaintext code so the hub can re-show it while unpaired.
	metaKeyCode = "pairing_code"
	// metaKeyCookieSecret signs per-app ticket cookies; minted on first use.
	metaKeyCookieSecret = "cookie_secret"
)

// ErrUnauthorized marks a missing or unknown session.
var ErrUnauthorized = errors.New("unauthorized")

var enc = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewCode returns a fresh 8 character pairing code, formatted XXXX-XXXX.
func NewCode() (string, error) {
	buf := make([]byte, 5)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	s := enc.EncodeToString(buf)[:8]
	return s[:4] + "-" + s[4:], nil
}

// Hash returns the hex sha256 of s.
func Hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// NewToken returns a 32 byte random hex token and its hash.
func NewToken() (string, string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	tok := hex.EncodeToString(buf)
	return tok, Hash(tok), nil
}

// RotateCode mints a new pairing code, stores its hash and returns the code.
func RotateCode(st *store.Store) (string, error) {
	code, err := NewCode()
	if err != nil {
		return "", err
	}
	if err := st.SetMeta(metaKeyHash, Hash(strings.ToUpper(code))); err != nil {
		return "", err
	}
	if err := st.SetMeta(metaKeyCode, code); err != nil {
		return "", err
	}
	return code, nil
}

// VerifyCode reports whether code matches the stored pairing code.
func VerifyCode(st *store.Store, code string) (bool, error) {
	want, err := st.Meta(metaKeyHash)
	if err != nil {
		return false, err
	}
	if want == "" {
		return false, nil
	}
	got := Hash(strings.ToUpper(strings.TrimSpace(code)))
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1, nil
}

// Code returns the plaintext pairing code, minting a fresh one when absent.
func Code(st *store.Store) (string, error) {
	code, err := st.Meta(metaKeyCode)
	if err != nil {
		return "", err
	}
	if code != "" {
		return code, nil
	}
	return RotateCode(st)
}

// AdoptCode makes an externally generated code (e.g. from install.sh) current.
func AdoptCode(st *store.Store, code string) error {
	code = strings.ToUpper(strings.TrimSpace(code))
	if err := st.SetMeta(metaKeyHash, Hash(code)); err != nil {
		return err
	}
	return st.SetMeta(metaKeyCode, code)
}

// SetCookie writes the session cookie.
func SetCookie(w http.ResponseWriter, id string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   30 * 24 * 3600,
	})
}

// ClearCookie expires the session cookie.
func ClearCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   -1,
	})
}

// Session returns the session id carried by the request, if any.
func Session(r *http.Request) string {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// Authenticate resolves the request's session, refreshing last_seen.
func Authenticate(st *store.Store, r *http.Request) (string, error) {
	sid := Session(r)
	if sid == "" {
		return "", ErrUnauthorized
	}
	ok, err := st.TouchSession(sid)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrUnauthorized
	}
	return sid, nil
}

// TicketTTL is how long a proxy ticket stays valid.
const TicketTTL = 2 * time.Minute

// IssueTicket mints a hashed one-time ticket for appID and returns the raw token.
func IssueTicket(st *store.Store, appID string) (string, error) {
	tok, hash, err := NewToken()
	if err != nil {
		return "", err
	}
	if err := st.CreateTicket(hash, appID, TicketTTL); err != nil {
		return "", err
	}
	return tok, nil
}

// ConsumeTicket burns a ticket and returns the app it belongs to.
func ConsumeTicket(st *store.Store, tok string) (string, error) {
	return st.ConsumeTicket(Hash(tok))
}

// TicketCookieValue returns the signed value of appID's ticket cookie. The
// value is an HMAC of the app id under the hub secret, so a cookie cannot be
// forged and needs no database lookup.
func TicketCookieValue(st *store.Store, appID string) (string, error) {
	secret, err := cookieSecret(st)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(appID))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// CheckTicketCookie reports whether value is appID's valid ticket cookie.
func CheckTicketCookie(st *store.Store, appID, value string) bool {
	if value == "" {
		return false
	}
	want, err := TicketCookieValue(st, appID)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(value), []byte(want)) == 1
}

// cookieSecret returns the hub-wide cookie signing secret, minting and storing
// one on first use. A concurrent mint keeps the first stored value.
func cookieSecret(st *store.Store) (string, error) {
	secret, err := st.Meta(metaKeyCookieSecret)
	if err != nil || secret != "" {
		return secret, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	if err := st.SetMetaIfEmpty(metaKeyCookieSecret, hex.EncodeToString(raw)); err != nil {
		return "", err
	}
	return st.Meta(metaKeyCookieSecret)
}
