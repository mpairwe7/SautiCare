package consoleapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"connectrpc.com/connect/v2"

	v1 "sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1"
	"sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1/sautiv1connect"
	"sautihealth.com/sauti/internal/platform/oidc"
)

const streamWriteTimeout = 10 * time.Second

func streamContextExitErr(p oidc.Principal) error {
	if !p.ExpiresAt.IsZero() && !time.Now().UTC().Before(p.ExpiresAt) {
		return connect.NewError(connect.CodeUnauthenticated, "session expired")
	}
	return nil
}

func sendWithDeadline(ctx context.Context, send func(*v1.WatchBoardResponse) error, resp *v1.WatchBoardResponse) error {
	rc := responseControllerFromContext(ctx)
	deadlineSet := false
	if rc != nil {
		if err := rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout)); err == nil {
			deadlineSet = true
		} else if !errors.Is(err, http.ErrNotSupported) {
			return err
		}
	}
	if deadlineSet {
		defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()
	}
	return send(resp)
}

// WatchBoard streams consistent, role-filtered board snapshots via the shared
// single-flight BoardHub while enforcing passive session/idle checks and
// per-write deadlines without proxy buffering.
func (s *Service) WatchBoard(ctx context.Context, req *v1.WatchBoardRequest, stream sautiv1connect.ConsoleServiceWatchBoardServerStream) error {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return err
	}
	if info, ok := connect.CallInfoForServerContext(ctx); ok {
		info.ResponseHeader().Set("X-Accel-Buffering", "no")
		info.ResponseHeader().Set("Cache-Control", "no-store")
	}
	sessHash, hasHash := sessionHashFromContext(ctx)
	if !p.ExpiresAt.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, p.ExpiresAt)
		defer cancel()
	}
	curActive := s.activeStreams.Add(1)
	if curActive > int64(s.cfg.MaxConcurrentStreams) {
		s.activeStreams.Add(-1)
		return connect.NewError(connect.CodeResourceExhausted, "too many active board streams")
	}
	if s.metrics != nil {
		s.metrics.activeStreams.Set(float64(curActive))
	}
	defer func() {
		left := s.activeStreams.Add(-1)
		if s.metrics != nil {
			s.metrics.activeStreams.Set(float64(left))
		}
	}()

	frames, unsub := s.hub.subscribe(req.GetIncludeTerminal())
	defer unsub()

	checkTick := time.NewTicker(s.cfg.SessionCheckInterval)
	defer checkTick.Stop()

	var lastGen uint64
	for {
		select {
		case <-ctx.Done():
			return streamContextExitErr(p)
		case <-checkTick.C:
			if hasHash && s.cfg.SessionStore != nil {
				sess, ok, err := s.cfg.SessionStore.ConsoleLookupSession(ctx, sessHash, false, 0)
				if err != nil {
					if ctx.Err() != nil {
						return streamContextExitErr(p)
					}
					return mapConnectErr(err)
				}
				now := time.Now().UTC()
				if !ok || !oidc.Role(sess.Role).Valid() || !sess.ExpiresAt.After(now) || (!sess.IdleExpiresAt.IsZero() && !sess.IdleExpiresAt.After(now)) {
					return connect.NewError(connect.CodeUnauthenticated, "session expired or revoked")
				}
			}
		case frame := <-frames:
			if frame.err != nil {
				if ctx.Err() != nil {
					if expErr := streamContextExitErr(p); expErr != nil {
						return expErr
					}
					return nil
				}
				return mapConnectErr(frame.err)
			}
			if frame.snap == nil {
				continue
			}
			if frame.gen != 0 && frame.gen == lastGen {
				continue
			}
			filtered := snapshotForRole(frame.snap, p.Role)
			if err := sendWithDeadline(ctx, stream.Send, &v1.WatchBoardResponse{Snapshot: filtered}); err != nil {
				return err
			}
			lastGen = frame.gen
		}
	}
}
