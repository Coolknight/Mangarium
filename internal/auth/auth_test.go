package auth

import (
	"encoding/base64"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func testSecret() []byte {
	return []byte("test-secret-32-bytes-long-abcdef")
}

func TestDisabledWhenCredentialsMissing(t *testing.T) {
	cases := []struct{ user, pass string }{
		{"", ""},
		{"admin", ""},
		{"", "secret"},
	}
	for _, c := range cases {
		a := New(c.user, c.pass, testSecret())
		if a.Enabled() {
			t.Errorf("Enabled() with user=%q pass=%q = true, want false", c.user, c.pass)
		}
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if !a.IsAuthenticated(req) {
			t.Error("IsAuthenticated should always be true when auth is disabled")
		}
	}
}

func TestCheckCredentials(t *testing.T) {
	a := New("admin", "hunter2", testSecret())
	if !a.CheckCredentials("admin", "hunter2") {
		t.Error("correct credentials rejected")
	}
	if a.CheckCredentials("admin", "wrong") {
		t.Error("wrong password accepted")
	}
	if a.CheckCredentials("nope", "hunter2") {
		t.Error("wrong username accepted")
	}
	if a.CheckCredentials("", "") {
		t.Error("empty credentials accepted")
	}
}

func TestSessionCookieRoundTrip(t *testing.T) {
	a := New("admin", "hunter2", testSecret())

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/login", nil)
	a.SetSessionCookie(rec, req)

	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != CookieName {
		t.Fatalf("expected one %s cookie, got %+v", CookieName, cookies)
	}

	authedReq := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	authedReq.AddCookie(cookies[0])
	if !a.IsAuthenticated(authedReq) {
		t.Error("request with the freshly issued cookie should be authenticated")
	}
}

func TestIsAuthenticatedRejectsMissingOrInvalidCookie(t *testing.T) {
	a := New("admin", "hunter2", testSecret())

	noCookie := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	if a.IsAuthenticated(noCookie) {
		t.Error("request with no cookie should not be authenticated")
	}

	tampered := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	tampered.AddCookie(&http.Cookie{Name: CookieName, Value: "garbage.value"})
	if a.IsAuthenticated(tampered) {
		t.Error("request with a garbage cookie should not be authenticated")
	}

	// A validly-shaped token signed with a DIFFERENT secret must be
	// rejected - otherwise anyone could forge their own session.
	other := New("admin", "hunter2", []byte("a-completely-different-secret!!"))
	rec := httptest.NewRecorder()
	other.SetSessionCookie(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	forged := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	forged.AddCookie(rec.Result().Cookies()[0])
	if a.IsAuthenticated(forged) {
		t.Error("a token signed with a different secret must not be accepted")
	}
}

func TestValidTokenRejectsExpired(t *testing.T) {
	a := New("admin", "hunter2", testSecret())

	expiry := time.Now().Add(-time.Hour).Unix()
	payload := make([]byte, 8)
	binary.BigEndian.PutUint64(payload, uint64(expiry))
	sig := a.sign(payload)
	token := base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(sig)

	if a.validToken(token) {
		t.Error("an expired token should not validate")
	}
}
