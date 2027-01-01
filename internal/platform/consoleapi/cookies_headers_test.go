package consoleapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sautihealth.com/sauti/internal/platform/oidc"
)

func TestLabSessionCookieMeetsASVSCookieSetup(t *testing.T) {
	assertSessionCookie(t, false, "__Secure-sauti_session")
}

func TestProductionSessionCookieUsesHostPrefix(t *testing.T) {
	assertSessionCookie(t, true, "__Host-sauti_session")
}

func assertSessionCookie(t *testing.T, secureCookies bool, wantName string) {
	t.Helper()
	da, err := oidc.NewDevAuthenticator("test")
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(ServerConfig{
		Store:         newFakeStore(),
		DevAuth:       da,
		SecureCookies: secureCookies,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	body, _ := json.Marshal(map[string]string{"role": "coordinator"})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/dev-login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dev-login status %d", resp.StatusCode)
	}
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == wantName {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatalf("missing cookie %s, got %v", wantName, resp.Cookies())
	}
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie flags: Secure=%v HttpOnly=%v SameSite=%v", cookie.Secure, cookie.HttpOnly, cookie.SameSite)
	}
	if cookie.Path != "/" || cookie.Domain != "" {
		t.Fatalf("cookie scope: Path=%q Domain=%q", cookie.Path, cookie.Domain)
	}
	if n := len(cookie.Name) + len(cookie.Value); n > 4096 {
		t.Fatalf("cookie name and value are %d bytes", n)
	}
}

func TestProductionBrowserHeadersMatchASVSAndOWASP(t *testing.T) {
	h, err := NewHandler(ServerConfig{Store: newFakeStore(), SecureCookies: true})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/auth/session")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	csp := resp.Header.Get("Content-Security-Policy")
	for _, want := range []string{"object-src 'none'", "base-uri 'none'", "frame-ancestors 'none'", "report-uri /api/v1/csp-report"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CSP missing %q: %q", want, csp)
		}
	}
	if got := resp.Header.Get("Strict-Transport-Security"); got != "max-age=63072000; includeSubDomains" {
		t.Fatalf("HSTS %q", got)
	}
	if got := resp.Header.Get("Permissions-Policy"); !strings.Contains(got, "camera=()") || !strings.Contains(got, "payment=()") {
		t.Fatalf("Permissions-Policy %q", got)
	}
	if got := resp.Header.Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
		t.Fatalf("COOP %q", got)
	}
	if got := resp.Header.Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("Referrer-Policy %q", got)
	}
}

func TestLabDoesNotSendHSTS(t *testing.T) {
	h, err := NewHandler(ServerConfig{Store: newFakeStore()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/auth/session")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if got := resp.Header.Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("lab must not send HSTS over plain HTTP, got %q", got)
	}
}

func TestLogoutClearsCookiesAndLeavesThemeStorage(t *testing.T) {
	da, err := oidc.NewDevAuthenticator("test")
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(ServerConfig{Store: newFakeStore(), DevAuth: da})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	cookie := loginCookie(t, srv.URL, "coordinator")

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/logout", nil)
	req.AddCookie(cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout status %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Clear-Site-Data"); got != `"cookies"` {
		t.Fatalf("Clear-Site-Data %q", got)
	}
}

func TestConsoleHTMLIsNotStoredByASharedCache(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><title>console</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(ServerConfig{Store: newFakeStore(), WebDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("index.html Cache-Control %q", got)
	}
}
