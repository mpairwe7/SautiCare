package openbao

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sautihealth.com/sauti/internal/crypto"
)

func TestProductionConfigRefusesMissingAndLab(t *testing.T) {
	t.Setenv("SAUTI_OPENBAO_ADDR", "")
	t.Setenv("SAUTI_OPENBAO_TOKEN", "")
	t.Setenv("SAUTI_OPENBAO_ROLE_ID", "")
	t.Setenv("SAUTI_OPENBAO_SECRET_ID", "")
	if _, err := ProductionConfigFromEnv(); !errors.Is(err, ErrUnconfigured) {
		t.Fatalf("missing addr: %v", err)
	}
	t.Setenv("SAUTI_OPENBAO_ADDR", "http://openbao.sauti.ug:8200")
	t.Setenv("SAUTI_OPENBAO_TOKEN", "s.lab-not-a-real-token")
	if _, err := ProductionConfigFromEnv(); !errors.Is(err, ErrUnconfigured) || !strings.Contains(err.Error(), "https") {
		t.Fatalf("http addr: %v", err)
	}
	t.Setenv("SAUTI_OPENBAO_ADDR", "https://127.0.0.1:8200")
	if _, err := ProductionConfigFromEnv(); !errors.Is(err, ErrUnconfigured) || !strings.Contains(err.Error(), "lab host") {
		t.Fatalf("loopback addr: %v", err)
	}
	t.Setenv("SAUTI_OPENBAO_ADDR", "https://openbao.sauti.ug:8200")
	t.Setenv("SAUTI_OPENBAO_TOKEN", "")
	if _, err := ProductionConfigFromEnv(); !errors.Is(err, ErrUnconfigured) {
		t.Fatalf("missing credentials: %v", err)
	}
}

func TestOpenFailsClosedWhenUnreachable(t *testing.T) {
	_, err := Open(context.Background(), Config{
		Addr:          "https://127.0.0.1:1",
		Token:         "s.lab-not-a-real-token",
		AllowLoopback: true,
		HTTPClient:    &http.Client{},
	})
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("unreachable OpenBao = %v, want ErrUnreachable", err)
	}
}

func TestOpenFailsClosedWhenSealed(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/sys/health" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	_, err := Open(context.Background(), Config{
		Addr:          srv.URL,
		Token:         "s.lab-not-a-real-token",
		AllowLoopback: true,
		HTTPClient:    srv.Client(),
	})
	if !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "health status 503") {
		t.Fatalf("sealed OpenBao = %v", err)
	}
}

func TestOpenUnwrapsTransitKeys(t *testing.T) {
	cur := bytes32(0x11)
	prev := bytes32(0x22)
	srv := newBaoFixture(t, cur, prev, false)
	defer srv.Close()

	store, err := Open(context.Background(), Config{
		Addr:          srv.URL,
		Token:         "s.lab-not-a-real-token",
		AllowLoopback: true,
		HTTPClient:    srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.Current(context.Background(), crypto.ClassIdentifiers)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "op.identifiers.2" || string(got.Key) != string(cur) {
		t.Fatalf("current key = %+v", got)
	}
	prevGot, ok, err := store.Previous(context.Background(), crypto.ClassIdentifiers)
	if err != nil || !ok || prevGot.ID != "op.identifiers.1" || string(prevGot.Key) != string(prev) {
		t.Fatalf("previous key = %+v ok=%v err=%v", prevGot, ok, err)
	}
	byID, err := store.ByID(context.Background(), "op.identifiers.1")
	if err != nil || string(byID.Key) != string(prev) {
		t.Fatalf("ByID previous = %+v err=%v", byID, err)
	}
}

func TestOpenAppRoleThenUnwrap(t *testing.T) {
	cur := bytes32(0x33)
	srv := newBaoFixture(t, cur, nil, true)
	defer srv.Close()
	store, err := Open(context.Background(), Config{
		Addr:          srv.URL,
		RoleID:        "role",
		SecretID:      "secret",
		AllowLoopback: true,
		HTTPClient:    srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.ByID(context.Background(), "op.identifiers.2")
	if err != nil || string(got.Key) != string(cur) {
		t.Fatalf("approle unwrap = %+v err=%v", got, err)
	}
}

func TestProductionOpenRefusesLoopbackEvenIfReachable(t *testing.T) {
	_, err := Open(context.Background(), Config{
		Addr:       "https://localhost:8200",
		Token:      "s.lab-not-a-real-token",
		Production: true,
	})
	if !errors.Is(err, ErrUnconfigured) || !strings.Contains(err.Error(), "lab host") {
		t.Fatalf("production loopback = %v", err)
	}
}

func bytes32(b byte) []byte {
	out := make([]byte, 32)
	for i := range out {
		out[i] = b
	}
	return out
}

func newBaoFixture(t *testing.T, current, previous []byte, requireAppRole bool) *httptest.Server {
	t.Helper()
	wrap := func(raw []byte) string {
		return "vault:v1:" + base64.StdEncoding.EncodeToString(raw)
	}
	unwrap := func(ct string) []byte {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ct, "vault:v1:"))
		if err != nil {
			t.Fatalf("fixture ciphertext: %v", err)
		}
		return raw
	}
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/sys/health":
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"initialized":true,"sealed":false}`)
		case r.URL.Path == "/v1/auth/approle/login" && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]any{"auth": map[string]string{"client_token": "s.fixture-token"}})
		case r.URL.Path == "/v1/secret/data/sauti/operational/identifiers":
			if requireAppRole && r.Header.Get("X-Vault-Token") != "s.fixture-token" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if !requireAppRole && r.Header.Get("X-Vault-Token") == "" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			data := map[string]string{
				"current_id":      "op.identifiers.2",
				"current_wrapped": wrap(current),
			}
			if previous != nil {
				data["previous_id"] = "op.identifiers.1"
				data["previous_wrapped"] = wrap(previous)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": data}})
		case r.URL.Path == "/v1/transit/decrypt/sauti-identifiers" && r.Method == http.MethodPost:
			var in struct {
				Ciphertext string `json:"ciphertext"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]string{"plaintext": base64.StdEncoding.EncodeToString(unwrap(in.Ciphertext))},
			})
		default:
			http.NotFound(w, r)
		}
	}))
}
