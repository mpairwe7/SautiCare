package consoleapi

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"uuid"

	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/platform/oidc"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
)

// signInRig is a console and an identity provider whose ID tokens are valid for
// five minutes, as Keycloak's are by default.
type signInRig struct {
	t     *testing.T
	h     http.Handler
	store *fakeStore
	oidc  *oidc.Verifier
	nonce string
}

func newSignInRig(t *testing.T) *signInRig {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	r := &signInRig{t: t, store: newFakeStore()}
	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/jwks":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{
				"kty": "EC", "crv": "P-256", "kid": "k1", "use": "sig", "alg": "ES256",
				"x": b64(priv.X.FillBytes(make([]byte, 32))), "y": b64(priv.Y.FillBytes(make([]byte, 32))),
			}}})
		case "/token":
			now := time.Now()
			claims, _ := json.Marshal(map[string]any{
				"iss": idp.URL, "sub": "ada", "aud": "sauti-console", "nonce": r.nonce, "sauti_role": "coordinator",
				"iat": now.Unix(), "auth_time": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
			})
			in := b64([]byte(`{"alg":"ES256","kid":"k1"}`)) + "." + b64(claims)
			digest := sha256.Sum256([]byte(in))
			sr, ss, err := ecdsa.Sign(rand.Reader, priv, digest[:])
			if err != nil {
				t.Error(err)
			}
			sig := append(sr.FillBytes(make([]byte, 32)), ss.FillBytes(make([]byte, 32))...)
			_ = json.NewEncoder(w).Encode(map[string]string{"id_token": in + "." + b64(sig)})
		default:
			_ = json.NewEncoder(w).Encode(oidc.Discovery{Issuer: idp.URL, AuthorizationEndpoint: idp.URL + "/auth", TokenEndpoint: idp.URL + "/token", JWKSURI: idp.URL + "/jwks"})
		}
	}))
	t.Cleanup(idp.Close)
	v, err := oidc.NewVerifier(oidc.Config{Issuer: idp.URL, ClientID: "sauti-console", RedirectURI: "http://127.0.0.1/auth/callback", AllowInsecureHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(ServerConfig{Store: r.store, OIDC: v})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	r.h, r.oidc = h, v
	return r
}

func (r *signInRig) get(target, from string, cookies ...*http.Cookie) *http.Response {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.RemoteAddr = from
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w.Result()
}

func (r *signInRig) signedIn(c *http.Cookie) bool {
	return r.get("/auth/session", "203.0.113.9:5000", c).StatusCode == http.StatusOK
}

// begin starts a sign-in, and returns the way back and the transaction cookie.
func (r *signInRig) begin(from string, cookies ...*http.Cookie) (callback string, tx *http.Cookie) {
	r.t.Helper()
	resp := r.get("/auth/login", from, cookies...)
	loc, err := resp.Location()
	if err != nil {
		r.t.Fatalf("/auth/login answers %d: %v", resp.StatusCode, err)
	}
	r.nonce = loc.Query().Get("nonce")
	return "/auth/callback?" + url.Values{"state": {loc.Query().Get("state")}, "code": {"c"}}.Encode(), named(resp, "__Secure-sauti_oidc_tx")
}

func named(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name && c.Value != "" {
			return c
		}
	}
	return nil
}

// ADR-0060: 12 h and 30 min. How long the identity provider's token is valid says
// nothing about how long a person may work.
func TestTheSessionOutlivesTheIDToken(t *testing.T) {
	r := newSignInRig(t)
	before := time.Now()
	callback, tx := r.begin("203.0.113.9:5000")
	c := named(r.get(callback, "203.0.113.9:5000", tx), "__Secure-sauti_session")
	if c == nil {
		t.Fatal("no session")
	}
	s := r.store.sessions[string(oidc.SessionHash(c.Value))]
	if d := s.ExpiresAt.Sub(before).Round(time.Minute); d != 12*time.Hour {
		t.Errorf("the session ends after %s", d)
	}
	if d := s.IdleExpiresAt.Sub(before).Round(time.Minute); d != 30*time.Minute {
		t.Errorf("an idle session ends after %s", d)
	}
}

// The browser does not send the SameSite=Strict session cookie to the callback,
// because the identity provider is another site. The old session ends all the same.
func TestASignInEndsTheSessionBeforeIt(t *testing.T) {
	r := newSignInRig(t)
	const from = "203.0.113.9:5000"
	var old *http.Cookie
	for _, step := range []string{"/auth/login", "/auth/login?step_up=1"} {
		callback, tx := r.begin(from)
		if old = named(r.get(callback, from, tx), "__Secure-sauti_session"); old == nil || !r.signedIn(old) {
			t.Fatal("no first session")
		}
		resp := r.get(step, from, old)
		loc, err := resp.Location()
		if err != nil {
			t.Fatal(err)
		}
		r.nonce = loc.Query().Get("nonce")
		if !r.signedIn(old) {
			t.Fatalf("%s ended the session before the new one was there", step)
		}
		next := named(r.get("/auth/callback?code=c&state="+loc.Query().Get("state"), from, named(resp, "__Secure-sauti_oidc_tx")), "__Secure-sauti_session")
		if next == nil || !r.signedIn(next) {
			t.Fatalf("%s: no second session", step)
		}
		if r.signedIn(old) {
			t.Errorf("%s: the session before it still holds", step)
		}
	}
}

// A session that cannot be ended would stay valid beside the new one, and the
// browser would no longer have its name.
func TestASignInThatCannotEndTheSessionBeforeItFails(t *testing.T) {
	r := newSignInRig(t)
	const from = "203.0.113.9:5000"
	callback, tx := r.begin(from)
	old := named(r.get(callback, from, tx), "__Secure-sauti_session")
	callback, tx = r.begin(from, old)
	r.store.delErr = errors.New("connection refused")
	resp := r.get(callback, from, tx)
	if resp.StatusCode != http.StatusInternalServerError || named(resp, "__Secure-sauti_session") != nil || len(r.store.sessions) != 1 {
		t.Errorf("answers %d with the cookie %v, and %d sessions are valid", resp.StatusCode, named(resp, "__Secure-sauti_session"), len(r.store.sessions))
	}
	r.store.delErr = nil
	callback, tx = r.begin(from, old)
	if next := named(r.get(callback, from, tx), "__Secure-sauti_session"); next == nil || !r.signedIn(next) || r.signedIn(old) {
		t.Error("the next sign-in does not replace the session")
	}
}

// The identity provider signs the person out while the sign-in is on its way back.
func TestASignInThatTheProviderHasEndedIsRefused(t *testing.T) {
	r := newSignInRig(t)
	const from = "203.0.113.9:5000"
	callback, tx := r.begin(from)
	before := time.Now()
	r.store.putErr = fmt.Errorf("%w: ended", incident.ErrForbidden)
	if resp := r.get(callback, from, tx); resp.StatusCode != http.StatusUnauthorized || named(resp, "__Secure-sauti_session") != nil {
		t.Errorf("answers %d with the cookie %v", resp.StatusCode, named(resp, "__Secure-sauti_session"))
	}
	if began := r.store.refusedPut.SignInBegan; began.IsZero() || began.After(before) || before.Sub(began) > time.Minute {
		t.Errorf("the sign-in is said to have begun at %s, and it was before %s", began, before)
	}
}

// The transaction cookie names a session to end, so nobody may change the name.
func TestATransactionCookieCannotNameAnotherSession(t *testing.T) {
	r := newSignInRig(t)
	now := time.Now()
	r.store.sessions[string(oidc.SessionHash("grace"))] = opstore.ConsoleSession{StaffID: uuid.NewV7(), Role: "coordinator", ExpiresAt: now.Add(time.Hour), IdleExpiresAt: now.Add(time.Hour)}
	grace := &http.Cookie{Name: "__Secure-sauti_session", Value: "grace"}
	callback, tx := r.begin("203.0.113.9:5000")
	tx.Value += "." + hex.EncodeToString(oidc.SessionHash("grace"))
	if resp := r.get(callback, "203.0.113.9:5000", tx); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a changed cookie answers %d", resp.StatusCode)
	}
	if !r.signedIn(grace) {
		t.Error("it ended the session of somebody else")
	}
}

func TestClientNetwork(t *testing.T) {
	for remote, want := range map[string]string{
		"203.0.113.9:5000":                 "203.0.113.9",
		"[::ffff:203.0.113.9]:5000":        "203.0.113.9",
		"[2001:db8:1:1::1]:5000":           "2001:db8:1:1::/64",
		"[2001:db8:1:1:ffff:ffff::9]:5000": "2001:db8:1:1::/64",
		"[2001:db8:1:2::1]:5000":           "2001:db8:1:2::/64",
		"[fe80::1%eth0]:5000":              "fe80::/64",
		"@":                                "@",
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		if got := clientNetwork(r, nil); got != want {
			t.Errorf("%s counts as %q, want %q", remote, got, want)
		}
	}
	nets, err := ParseTrustedProxies([]string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-Forwarded-For", fmt.Sprintf("%s, 127.0.0.1", "2001:db8:1:1::7"))
	if got := clientNetwork(r, nets); got != "2001:db8:1:1::/64" {
		t.Errorf("behind the proxy: %q", got)
	}
}

// One subscriber holds a whole IPv6 /64, so 1,030 requests come from 1,030
// addresses of one network.
func TestOneNetworkCannotBlockEverySignIn(t *testing.T) {
	r := newSignInRig(t)
	for i := range 1030 {
		r.get("/auth/login", fmt.Sprintf("[2001:db8:1:1::%x]:4000", i+1))
	}
	if n := len(r.store.pending); n > maxPendingPerNet {
		t.Errorf("one network holds %d of the %d places", n, maxPendingAuths)
	}
	if resp := r.get("/auth/login", "[2001:db8:1:2::1]:4000"); resp.StatusCode != http.StatusFound {
		t.Errorf("a coordinator elsewhere gets %d", resp.StatusCode)
	}
}

// oneNetwork returns the sign-in page of one instance for one network, without the
// limit on how fast it may begin.
func oneNetwork(t *testing.T) (store *fakeStore, login func() int) {
	r := newSignInRig(t)
	b := &bff{
		cfg:          ServerConfig{SessionStore: r.store, OIDC: r.oidc, Logger: slog.New(slog.DiscardHandler)},
		txCookieName: "__Secure-sauti_oidc_tx", loginLimit: newRateLimiter(6000, 1000), signIns: openSignIns{byState: map[string]openSignIn{}},
	}
	return r.store, func() int {
		w := httptest.NewRecorder()
		b.handleLogin(w, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
		return w.Code
	}
}

// With two instances the way back can lead to the other one. What it finished must
// not hold a place on the first.
func TestASignInThatAnotherInstanceFinishedHoldsNoPlace(t *testing.T) {
	store, login := oneNetwork(t)
	for i := range maxPendingPerNet {
		if code := login(); code != http.StatusFound {
			t.Fatalf("sign-in %d answers %d", i+1, code)
		}
	}
	if code := login(); code != http.StatusTooManyRequests {
		t.Fatalf("one more answers %d", code)
	}
	for state := range store.pending {
		if _, ok, err := store.ConsoleConsumePendingAuth(t.Context(), []byte(state)); err != nil || !ok { // by the other instance
			t.Fatal(ok, err)
		}
		break
	}
	if next, another := login(), login(); next != http.StatusFound || another != http.StatusTooManyRequests {
		t.Errorf("a sign-in that another instance finished does not give exactly one place back: %d and %d", next, another)
	}
}

// A sign-in that is still being stored is not in the table yet. It is not finished
// for that reason, and it keeps its place.
func TestASignInThatIsBeingStoredKeepsItsPlace(t *testing.T) {
	store, login := oneNetwork(t)
	for range maxPendingPerNet - 1 {
		login()
	}
	storing, goOn, last := make(chan struct{}), make(chan struct{}), make(chan int)
	store.beforePut = func() {
		close(storing)
		<-goOn
	}
	go func() { last <- login() }()
	<-storing
	store.beforePut = nil
	if code := login(); code != http.StatusTooManyRequests {
		t.Errorf("one more answers %d", code)
	}
	close(goOn)
	if code := <-last; code != http.StatusFound || len(store.pending) != maxPendingPerNet {
		t.Errorf("the last one answers %d, and %d are stored", code, len(store.pending))
	}
}

// The browser leaves the SameSite=Strict session cookie out when another site leads
// to the sign-in. Nothing would then name the session to end, so none begins there.
func TestASignInDoesNotBeginFromAnotherSite(t *testing.T) {
	r := newSignInRig(t)
	const from = "203.0.113.9:5000"
	callback, tx := r.begin(from)
	old := named(r.get(callback, from, tx), "__Secure-sauti_session")
	for _, target := range []string{"/auth/login", "/auth/login?step_up=1"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.RemoteAddr = from
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" || len(w.Result().Cookies()) != 0 || len(r.store.pending) != 0 {
			t.Errorf("%s answers %d to %q, and %d sign-ins have begun", target, w.Code, w.Header().Get("Location"), len(r.store.pending))
		}
	}
	// The console's own page sends the cookie, and its sign-in replaces the session.
	callback, tx = r.begin(from, old)
	if next := named(r.get(callback, from, tx), "__Secure-sauti_session"); next == nil || !r.signedIn(next) || r.signedIn(old) {
		t.Error("the sign-in from the console's own page does not replace the session")
	}
}

func TestOpenSignInsHaveALimitForEachNetwork(t *testing.T) {
	o := openSignIns{byState: map[string]openSignIn{}}
	now := time.Now()
	until := now.Add(pendingAuthTTL)
	for i := range maxPendingPerNet {
		if !o.begin(fmt.Append(nil, i), "a", now, until) {
			t.Fatalf("sign-in %d refused", i+1)
		}
	}
	if o.begin([]byte("one more"), "a", now, until) || !o.begin([]byte("other"), "b", now, until) {
		t.Error("the limit is not for each network")
	}
	o.end([]byte("0")) // that person has signed in
	if !o.begin([]byte("one more"), "a", now, until) || o.begin([]byte("another"), "a", now, until) {
		t.Error("a finished sign-in does not give exactly one place back")
	}
	if !o.begin([]byte("later"), "a", until, until.Add(pendingAuthTTL)) || len(o.byState) != 1 {
		t.Errorf("%d sign-ins are kept after they have run out", len(o.byState))
	}
}

func TestADevSignInEndsTheSessionBeforeIt(t *testing.T) {
	srv := devServer(t, ServerConfig{Store: newFakeStore()})
	old := loginCookie(t, srv.URL, "coordinator")
	send := func(method, path, body string) int {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(old)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if status := send(http.MethodPost, "/auth/dev-login", `{"role":"dpo"}`); status != http.StatusOK {
		t.Fatalf("sign-in answers %d", status)
	}
	if status := send(http.MethodGet, "/auth/session", ""); status != http.StatusUnauthorized {
		t.Errorf("the session before it answers %d", status)
	}
}
