package main

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
	"uuid"

	"sautihealth.com/sauti/internal/platform/consoleapi"
	"sautihealth.com/sauti/internal/platform/metrics"
	"sautihealth.com/sauti/internal/platform/oidc"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
)

// oneSession knows one signed-in coordinator, and emptyBoard no incident.
type (
	oneSession struct{ consoleapi.SessionStore }
	emptyBoard struct{ consoleapi.Store }
)

func (oneSession) ConsoleLookupSession(context.Context, []byte, bool, time.Duration) (opstore.ConsoleSession, bool, error) {
	later := time.Now().Add(time.Hour)
	return opstore.ConsoleSession{StaffID: uuid.NewV7(), Role: string(oidc.RoleCoordinator), ExpiresAt: later, IdleExpiresAt: later}, true, nil
}

func (emptyBoard) ConsoleBoardCursor(context.Context) (opstore.ConsoleBoardCursor, error) {
	return opstore.ConsoleBoardCursor{}, nil
}

func (emptyBoard) ConsoleBoardSnapshot(context.Context, bool, int) (opstore.ConsoleBoardSnapshot, error) {
	return opstore.ConsoleBoardSnapshot{}, nil
}

// Each deployment would otherwise wait ten seconds for the open boards, and their
// browsers would stay with a server that is stopping.
func TestAnOpenBoardDoesNotHoldUpAStop(t *testing.T) {
	h, err := consoleapi.NewHandler(consoleapi.ServerConfig{Store: emptyBoard{}, SessionStore: oneSession{}})
	if err != nil {
		t.Fatal(err)
	}
	srv := newAPIServer("", h, metrics.NewRegistry())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	req, _ := http.NewRequest(http.MethodPost, "http://"+ln.Addr().String()+"/sauti.v1.ConsoleService/WatchBoard", strings.NewReader("\x00\x00\x00\x00\x02{}"))
	req.Header.Set("Content-Type", "application/connect+json")
	req.AddCookie(&http.Cookie{Name: "__Secure-sauti_session", Value: "synthetic"})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if n, err := resp.Body.Read(make([]byte, 5)); resp.StatusCode != http.StatusOK || n == 0 {
		t.Fatalf("no live board: %d, %v", resp.StatusCode, err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Errorf("the stop waited for the board: %v", err)
	}
}
