package consoleapi

import (
	"context"
	"sync"
	"time"

	v1 "sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1"
	"sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1/sautiv1connect"
	"sautihealth.com/sauti/internal/platform/oidc"
)

type hubFrame struct {
	gen  uint64
	snap *v1.BoardSnapshot
	err  error
}

type hubBucket struct {
	mu          sync.Mutex
	nextID      uint64
	gen         uint64
	subs        map[uint64]chan hubFrame
	latest      *v1.BoardSnapshot
	lastToken   string
	lastSent    time.Time
	wake        chan struct{}
	cancel      context.CancelFunc
	running     bool
	includeTerm bool
}

type boardHub struct {
	svc     *Service
	buckets map[bool]*hubBucket
}

func newBoardHub(svc *Service) *boardHub {
	return &boardHub{
		svc: svc,
		buckets: map[bool]*hubBucket{
			false: {subs: map[uint64]chan hubFrame{}, wake: make(chan struct{}, 1), includeTerm: false},
			true:  {subs: map[uint64]chan hubFrame{}, wake: make(chan struct{}, 1), includeTerm: true},
		},
	}
}

func (h *boardHub) subscribe(includeTerminal bool) (<-chan hubFrame, func()) {
	b := h.buckets[includeTerminal]
	ch := make(chan hubFrame, 1)

	b.mu.Lock()
	b.nextID++
	id := b.nextID
	b.subs[id] = ch
	if b.latest != nil {
		ch <- hubFrame{gen: b.gen, snap: b.latest}
	}
	started := false
	if !b.running {
		ctx, cancel := context.WithCancel(context.Background())
		b.cancel = cancel
		b.running = true
		started = true
		go h.runBucket(ctx, b)
	}
	needWake := !started && b.latest == nil
	b.mu.Unlock()

	if needWake {
		select {
		case b.wake <- struct{}{}:
		default:
		}
	}

	unsub := func() {
		b.mu.Lock()
		delete(b.subs, id)
		if len(b.subs) == 0 && b.running {
			cancel := b.cancel
			b.cancel = nil
			b.running = false
			b.latest = nil
			b.lastToken = ""
			b.mu.Unlock()
			if cancel != nil {
				cancel()
			}
			return
		}
		b.mu.Unlock()
	}
	return ch, unsub
}

func (h *boardHub) notifyChanged() {
	for _, b := range h.buckets {
		select {
		case b.wake <- struct{}{}:
		default:
		}
	}
}

func (h *boardHub) close() {
	for _, b := range h.buckets {
		b.mu.Lock()
		cancel := b.cancel
		b.cancel = nil
		b.running = false
		b.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
}

func (h *boardHub) runBucket(ctx context.Context, b *hubBucket) {
	poll := h.svc.cfg.StreamPollInterval
	ka := h.svc.cfg.StreamKeepAlive
	ticker := time.NewTicker(poll)
	defer ticker.Stop()

	h.refreshBucket(ctx, b, true)
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.wake:
			h.refreshBucket(ctx, b, false)
		case <-ticker.C:
			force := false
			b.mu.Lock()
			if b.latest == nil || time.Since(b.lastSent) >= ka {
				force = true
			}
			b.mu.Unlock()
			h.refreshBucket(ctx, b, force)
		}
	}
}

func (h *boardHub) refreshBucket(ctx context.Context, b *hubBucket, force bool) {
	b.mu.Lock()
	lastTok := b.lastToken
	hasLatest := b.latest != nil
	b.mu.Unlock()

	if !force && hasLatest {
		cur, err := h.svc.cfg.Store.ConsoleBoardCursor(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			h.broadcast(b, hubFrame{err: err})
			return
		}
		if cur.Token() == lastTok {
			return
		}
	}

	snap, cur, err := h.svc.buildRawSnapshot(ctx, b.includeTerm)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		h.broadcast(b, hubFrame{err: err})
		return
	}
	if h.svc.metrics != nil {
		h.svc.metrics.hubSnapshots.Add(1)
	}
	tok := cur.Token()
	now := time.Now()
	b.mu.Lock()
	if ctx.Err() != nil {
		b.mu.Unlock()
		return
	}
	b.gen++
	gen := b.gen
	b.latest = snap
	b.lastToken = tok
	b.lastSent = now
	h.broadcastLocked(b, hubFrame{gen: gen, snap: snap})
	b.mu.Unlock()
}

func (h *boardHub) broadcast(b *hubBucket, frame hubFrame) {
	b.mu.Lock()
	defer b.mu.Unlock()
	h.broadcastLocked(b, frame)
}

func (h *boardHub) broadcastLocked(b *hubBucket, frame hubFrame) {
	for _, ch := range b.subs {
		select {
		case ch <- frame:
		default:
			select {
			case <-ch:
			default:
			}
			ch <- frame
		}
	}
}

func snapshotForRole(base *v1.BoardSnapshot, role oidc.Role) *v1.BoardSnapshot {
	if base == nil {
		return nil
	}
	tc := base.GetTaskCounts()
	var filtered *v1.TaskCounts
	if tc != nil {
		filtered = &v1.TaskCounts{
			UnackedEscalations:     tc.GetUnackedEscalations(),
			LocationCallbacks:      tc.GetLocationCallbacks(),
			ExpiringCertifications: tc.GetExpiringCertifications(),
		}
		if Authorize(role, sautiv1connect.ConsoleServiceListFollowUpsProcedure) {
			filtered.FollowUpsPending = tc.GetFollowUpsPending()
		}
		if Authorize(role, sautiv1connect.ConsoleServiceListDSRsProcedure) {
			filtered.DsrsOpen = tc.GetDsrsOpen()
			filtered.DsrsOverdue = tc.GetDsrsOverdue()
		}
		if Authorize(role, sautiv1connect.ConsoleServiceListBreachesProcedure) {
			filtered.BreachesOpen = tc.GetBreachesOpen()
		}
	}
	return &v1.BoardSnapshot{
		Sequence:                  base.GetSequence(),
		GeneratedAt:               base.GetGeneratedAt(),
		Control:                   base.GetControl(),
		Surge:                     base.GetSurge(),
		Incidents:                 base.GetIncidents(),
		Escalations:               base.GetEscalations(),
		TaskCounts:                filtered,
		Tool4Status:               base.GetTool4Status(),
		CapabilityAwareForwarding: base.GetCapabilityAwareForwarding(),
		TotalActiveCount:          base.GetTotalActiveCount(),
		Truncated:                 base.GetTruncated(),
	}
}
