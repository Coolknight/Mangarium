// Package auth implements simple cookie-session authentication gated by
// the ADMIN_USERNAME/ADMIN_PASSWORD environment variables. If either is
// unset, auth is disabled entirely and every check passes - a bare
// self-hosted instance on a trusted LAN keeps working with zero config,
// exactly as before this existed. Setting both is meant for instances
// exposed further (e.g. through a reverse proxy to the internet).
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"net/http"
	"strings"
	"time"
)

// CookieName is the session cookie Mangarium sets after a successful login.
const CookieName = "mangarium_session"

// sessionTTL is deliberately long (a home-server admin isn't expected to
// re-authenticate often) but still bounded, so a leaked/old cookie doesn't
// grant access forever.
const sessionTTL = 30 * 24 * time.Hour

// Auth checks credentials and issues/validates session cookies.
type Auth struct {
	username string
	password string
	secret   []byte
}

// New builds an Auth. secret should be a random key that's stable across
// restarts (see cmd/mangarium's session-secret handling) so existing
// sessions survive a redeploy; it doesn't need to be secret if auth is
// disabled, since nothing ever gets signed with it.
func New(username, password string, secret []byte) *Auth {
	return &Auth{username: username, password: password, secret: secret}
}

// Enabled reports whether both credentials are configured. When false,
// IsAuthenticated always returns true - there's nothing to check against.
func (a *Auth) Enabled() bool {
	return a.username != "" && a.password != ""
}

// CheckCredentials compares against the configured username/password using
// constant-time comparison, so response timing can't leak how many
// characters of a guess were correct.
func (a *Auth) CheckCredentials(username, password string) bool {
	userOK := subtle.ConstantTimeCompare([]byte(username), []byte(a.username)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(password), []byte(a.password)) == 1
	return userOK && passOK
}

// newSessionToken returns a signed "<expiry>.<signature>" token, both
// base64url-encoded. There's no server-side session store: the token is
// entirely self-contained and verified by re-computing the HMAC, so
// logging in doesn't need a database row and restarting the server doesn't
// invalidate every session (the secret is persisted - see cmd/mangarium).
func (a *Auth) newSessionToken() string {
	expiry := time.Now().Add(sessionTTL).Unix()
	payload := make([]byte, 8)
	binary.BigEndian.PutUint64(payload, uint64(expiry))
	sig := a.sign(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (a *Auth) sign(payload []byte) []byte {
	mac := hmac.New(sha256.New, a.secret)
	mac.Write(payload)
	return mac.Sum(nil)
}

// validToken reports whether a session token is well-formed, correctly
// signed with our secret, and not past its expiry.
func (a *Auth) validToken(token string) bool {
	payloadPart, sigPart, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(payloadPart)
	if err != nil || len(payload) != 8 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil {
		return false
	}
	if !hmac.Equal(sig, a.sign(payload)) {
		return false
	}
	expiry := int64(binary.BigEndian.Uint64(payload))
	return time.Now().Unix() < expiry
}

// IsAuthenticated reports whether the request carries a valid session
// cookie. Always true when auth is disabled.
func (a *Auth) IsAuthenticated(r *http.Request) bool {
	if !a.Enabled() {
		return true
	}
	c, err := r.Cookie(CookieName)
	if err != nil {
		return false
	}
	return a.validToken(c.Value)
}

// SetSessionCookie issues a fresh session cookie after a successful login.
// Secure is set based on X-Forwarded-Proto (set by most reverse proxies,
// including the Traefik setup this is meant to run behind) or a direct TLS
// connection, since the Go process itself is normally plain HTTP behind a
// proxy that terminates TLS - relying on r.TLS alone would mark the cookie
// non-Secure even when the browser only ever sees HTTPS.
func (a *Auth) SetSessionCookie(w http.ResponseWriter, r *http.Request) {
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    a.newSessionToken(),
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
}

// ClearSessionCookie logs the current session out.
func (a *Auth) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
}
