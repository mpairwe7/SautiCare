package consoleapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	v1 "sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1"
	"sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1/sautiv1connect"
	"sautihealth.com/sauti/internal/platform/metrics"
	"sautihealth.com/sauti/internal/platform/obshttp"
	"sautihealth.com/sauti/internal/platform/oidc"
)

func devServer(t *testing.T, cfg ServerConfig) *httptest.Server {
	t.Helper()
	dev, err := oidc.NewDevAuthenticator("test")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DevAuth = dev
	h, err := NewHandler(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(obshttp.Wrap(h, obshttp.Options{}))
	t.Cleanup(srv.Close)
	t.Cleanup(h.Close)
	return srv
}

func clientOf(srv *httptest.Server, c *http.Cookie) sautiv1connect.ConsoleServiceClient {
	return sautiv1connect.NewConsoleServiceClient(connect.NewClient(connecthttp.NewTransport(
		&http.Client{Transport: cookieRT{cookie: c}}, srv.URL, connecthttp.WithProtoJSON())))
}

// One person's tabs do not take the live board from everybody else.
func TestOneSessionCannotTakeEveryStream(t *testing.T) {
	srv := devServer(t, ServerConfig{Store: newFakeStore()})
	ctx := t.Context()
	open := func(cl sautiv1connect.ConsoleServiceClient) (sautiv1connect.ConsoleServiceWatchBoardClientStream, error) {
		s, err := cl.WatchBoard(ctx, &v1.WatchBoardRequest{})
		if err == nil {
			_, err = s.Receive()
		}
		return s, err
	}
	observer := clientOf(srv, loginCookie(t, srv.URL, "readonly_observer"))
	var boards []sautiv1connect.ConsoleServiceWatchBoardClientStream
	var refusal error
	for range defaultMaxStreams {
		s, err := open(observer)
		if err != nil {
			refusal = err
			break
		}
		boards = append(boards, s)
	}
	if len(boards) != maxStreamsPerSession || connect.CodeOf(refusal) != connect.CodeResourceExhausted {
		t.Fatalf("one session holds %d boards, then %v", len(boards), refusal)
	}
	if _, err := open(clientOf(srv, loginCookie(t, srv.URL, "coordinator"))); err != nil {
		t.Errorf("a coordinator gets no live board: %v", err)
	}
	// A closed tab gives its place back.
	if err := boards[0].Close(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := open(observer); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("no board after a tab was closed: %v", err)
		}
	}
}

// The process keeps a live board for later sign-ins only while a slot remains.
func TestTheProcessRefusesWhenEveryBoardSlotIsTaken(t *testing.T) {
	srv := devServer(t, ServerConfig{Store: newFakeStore(), MaxConcurrentStreams: 2})
	ctx := t.Context()
	open := func(role string) (sautiv1connect.ConsoleServiceWatchBoardClientStream, error) {
		s, err := clientOf(srv, loginCookie(t, srv.URL, role)).WatchBoard(ctx, &v1.WatchBoardRequest{})
		if err == nil {
			_, err = s.Receive()
		}
		return s, err
	}
	first, err := open("coordinator")
	if err != nil {
		t.Fatal(err)
	}
	second, err := open("dpo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := open("pi"); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("third board = %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestBoardReadsCapabilityAwareForwarding(t *testing.T) {
	for _, on := range []bool{false, true} {
		srv := devServer(t, ServerConfig{Store: newFakeStore(), CapabilityAwareForwarding: on})
		snap, err := clientOf(srv, loginCookie(t, srv.URL, "coordinator")).GetBoardSnapshot(t.Context(), &v1.GetBoardSnapshotRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if snap.GetSnapshot().GetCapabilityAwareForwarding() != on {
			t.Fatalf("capability_aware_forwarding = %v, want %v", snap.GetSnapshot().GetCapabilityAwareForwarding(), on)
		}
	}
}

// Shutdown waits for open calls, and a board never ends by itself.
func TestClosingEndsTheBoardsWithoutAnError(t *testing.T) {
	dev, err := oidc.NewDevAuthenticator("test")
	if err != nil {
		t.Fatal(err)
	}
	reg := metrics.NewRegistry()
	h, err := NewHandler(ServerConfig{Store: newFakeStore(), DevAuth: dev, Metrics: reg})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	board, err := clientOf(srv, loginCookie(t, srv.URL, "coordinator")).WatchBoard(ctx, &v1.WatchBoardRequest{})
	if err == nil {
		_, err = board.Receive()
	}
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
	h.Close() // a server may stop for two reasons at once
	for err == nil {
		_, err = board.Receive()
	}
	if !errors.Is(err, io.EOF) {
		t.Errorf("the board ends with %v, which the console would show as a fault", err)
	}
	if n, _ := reg.Value("sauti_console_rpc_errors_total"); n != 0 {
		t.Errorf("%v failures counted for an orderly stop", n)
	}
}
