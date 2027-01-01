package health

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func get(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Body.String()
}

func TestReadyFailsWhenACheckFails(t *testing.T) {
	h := Handler(nil, map[string]Check{
		"operational_db": func(context.Context) error { return errors.New("dial tcp 10.0.0.5: refused") },
	})
	code, body := get(t, h, "/readyz")
	if code != http.StatusServiceUnavailable || !strings.Contains(body, `"operational_db":"fail"`) {
		t.Fatalf("readyz = %d %s", code, body)
	}
	// Internal error detail (addresses) must not be exposed on the probe.
	if strings.Contains(body, "10.0.0.5") {
		t.Fatalf("probe leaked error detail: %s", body)
	}
}

func TestAdminServerBoundsConnections(t *testing.T) {
	s := AdminServer("127.0.0.1:0", Handler(nil, nil))
	if s.ReadHeaderTimeout <= 0 || s.ReadTimeout <= 0 || s.IdleTimeout <= 0 || s.WriteTimeout <= 2*time.Second {
		t.Fatalf("timeouts: header %v read %v write %v idle %v", s.ReadHeaderTimeout, s.ReadTimeout, s.WriteTimeout, s.IdleTimeout)
	}
}

func TestLiveAndReadyOK(t *testing.T) {
	ok := func(context.Context) error { return nil }
	h := Handler(map[string]Check{"loop": ok}, map[string]Check{"operational_db": ok})
	for _, p := range []string{"/livez", "/readyz"} {
		if code, body := get(t, h, p); code != http.StatusOK || !strings.Contains(body, `"status":"ok"`) {
			t.Fatalf("%s = %d %s", p, code, body)
		}
	}
}
