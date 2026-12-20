package consoleapi

import (
	"context"
	"time"

	"connectrpc.com/connect/v2"

	v1 "sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1"
	"sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1/sautiv1connect"
	"sautihealth.com/sauti/internal/platform/oidc"
)

// WatchBoard streams consistent board snapshots immediately on connect,
// whenever the operational cursor changes, and on keep-alive ticks.
func (s *Service) WatchBoard(ctx context.Context, req *v1.WatchBoardRequest, stream sautiv1connect.ConsoleServiceWatchBoardServerStream) error {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return err
	}
	sessHash, hasHash := sessionHashFromContext(ctx)
	if !p.ExpiresAt.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, p.ExpiresAt)
		defer cancel()
	}
	if s.activeStreams.Add(1) > int64(s.cfg.MaxConcurrentStreams) {
		s.activeStreams.Add(-1)
		return connect.NewError(connect.CodeResourceExhausted, "too many active board streams")
	}
	defer s.activeStreams.Add(-1)

	snap, cursor, err := s.buildSnapshot(ctx, req.GetIncludeTerminal())
	if err != nil {
		return mapConnectErr(err)
	}
	if err := stream.Send(&v1.WatchBoardResponse{Snapshot: snap}); err != nil {
		return err
	}
	lastToken := cursor.Token()
	lastSend := time.Now()

	ticker := time.NewTicker(s.cfg.StreamPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if !p.ExpiresAt.IsZero() && !time.Now().UTC().Before(p.ExpiresAt) {
				return connect.NewError(connect.CodeUnauthenticated, "session expired")
			}
			return nil
		case now := <-ticker.C:
			if hasHash {
				sess, ok, err := s.cfg.Store.ConsoleLookupSession(ctx, sessHash)
				if err != nil {
					if ctx.Err() != nil {
						return nil
					}
					return mapConnectErr(err)
				}
				if !ok || !oidc.Role(sess.Role).Valid() || !sess.ExpiresAt.After(time.Now().UTC()) {
					return connect.NewError(connect.CodeUnauthenticated, "session expired or revoked")
				}
			}
			cur, err := s.cfg.Store.ConsoleBoardCursor(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return mapConnectErr(err)
			}
			tok := cur.Token()
			if tok == lastToken && now.Sub(lastSend) < s.cfg.StreamKeepAlive {
				continue
			}
			nextSnap, nextCur, err := s.buildSnapshot(ctx, req.GetIncludeTerminal())
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return mapConnectErr(err)
			}
			if err := stream.Send(&v1.WatchBoardResponse{Snapshot: nextSnap}); err != nil {
				return err
			}
			lastToken = nextCur.Token()
			lastSend = time.Now()
		}
	}
}
