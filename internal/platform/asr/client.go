// Package asr is the loopback ASR adapter for development and testing
// (ADR-0052). It talks only to a local sidecar, never to SSRA-CX, never to
// a foreign speech API, and never to the KotevIQ llama-server ports on this
// host. Production serving of Sunbird SALT is a separate, later stack.
package asr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"sautihealth.com/sauti/internal/assist"
	"sautihealth.com/sauti/internal/platform/egress"
)

// ErrBusy reports that the sidecar rejected a concurrent transcription.
var ErrBusy = errors.New("asr: sidecar busy")

// ErrSidecar reports a sidecar or transport failure.
var ErrSidecar = errors.New("asr: sidecar error")

// ErrIdentity reports a loopback listener that is not the SautiCare
// DEV/TEST sidecar (wrong model, SSRA-CX, or a host LLM).
var ErrIdentity = errors.New("asr: loopback listener is not the SautiCare DEV/TEST sidecar")

// DefaultSpeechTimeout is the client deadline. It is independent of the
// IVR ARI operation budget (3 s).
const DefaultSpeechTimeout = 8 * time.Second

// Client is the egress-guarded HTTP adapter for the loopback sidecar.
type Client struct {
	base     string
	endpoint string
	http     *http.Client
	breaker  *Breaker
}

// NewClient validates a loopback sidecar URL and builds an allowlisted client.
func NewClient(rawURL string, timeout time.Duration) (*Client, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("asr: sidecar URL must be an http(s) URL")
	}
	host := strings.ToLower(u.Hostname())
	if err := refuseForeignOrReserved(host, u.Port()); err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = DefaultSpeechTimeout
	}
	base := strings.TrimRight(rawURL, "/")
	return &Client{
		base:     base,
		endpoint: base + "/v1/transcribe",
		http:     egress.NewClient([]string{host}, timeout),
		breaker:  NewBreaker(3, 15*time.Second),
	}, nil
}

func refuseForeignOrReserved(host, port string) error {
	ip := net.ParseIP(host)
	loopback := host == "localhost" || (ip != nil && ip.IsLoopback())
	if !loopback {
		return fmt.Errorf("asr: sidecar host %q is not loopback", host)
	}
	switch port {
	case "8081", "8082":
		return fmt.Errorf("asr: port %s is a KotevIQ llama-server, not SautiCare ASR", port)
	case "8003", "18001", "8090":
		return fmt.Errorf("asr: port %s is an SSRA-CX listener; SautiCare must not call it", port)
	}
	return nil
}

type transcribeReply struct {
	Text     string `json:"text"`
	Language string `json:"language"`
	Error    string `json:"error"`
}

type healthReply struct {
	Status   string `json:"status"`
	Role     string `json:"role"`
	Identity string `json:"identity"`
	SHA256   string `json:"sha256"`
}

// Ready checks sidecar health and identity. A failed check does not belong
// on the IVR dispatch readiness probe.
func (c *Client) Ready(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSidecar, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return fmt.Errorf("%w: read: %w", ErrSidecar, err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: health HTTP %d", ErrSidecar, resp.StatusCode)
	}
	var h healthReply
	if err := json.Unmarshal(body, &h); err != nil {
		return fmt.Errorf("%w: %w", ErrIdentity, err)
	}
	if err := checkDevIdentity(h); err != nil {
		return err
	}
	return nil
}

func checkDevIdentity(h healthReply) error {
	id := strings.ToLower(h.Identity + " " + h.Role)
	if strings.Contains(id, "ssra") || strings.Contains(id, "kotev") || strings.Contains(id, "llama") {
		return fmt.Errorf("%w: %s", ErrIdentity, h.Identity)
	}
	if h.Role != "dev-test-asr" && !strings.Contains(h.Identity, "DEV/TEST") {
		return fmt.Errorf("%w: role %s identity %s", ErrIdentity, h.Role, h.Identity)
	}
	return nil
}

// BreakerOpen reports whether speech calls are being refused locally.
func (c *Client) BreakerOpen() bool {
	return c != nil && c.breaker.Open()
}

// Transcribe posts in-memory audio to the sidecar. The audio is not stored.
func (c *Client) Transcribe(ctx context.Context, audio []byte, language string) (assist.Transcript, error) {
	if err := c.breaker.Allow(); err != nil {
		return assist.Transcript{}, err
	}
	if err := CheckLanguage(language); err != nil {
		return assist.Transcript{}, err
	}
	if err := CheckLandmarkAudio(audio); err != nil {
		return assist.Transcript{}, fmt.Errorf("%w: %w", ErrSidecar, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(audio))
	if err != nil {
		return assist.Transcript{}, err
	}
	req.Header.Set("Content-Type", "audio/wav")
	req.Header.Set("X-Sauti-Synthetic", "1")
	q := req.URL.Query()
	q.Set("language", language)
	req.URL.RawQuery = q.Encode()
	resp, err := c.http.Do(req)
	if err != nil {
		c.breaker.Failure()
		return assist.Transcript{}, fmt.Errorf("%w: %w", ErrSidecar, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		c.breaker.Failure()
		return assist.Transcript{}, fmt.Errorf("%w: read: %w", ErrSidecar, err)
	}
	if resp.StatusCode == http.StatusServiceUnavailable {
		c.breaker.Failure()
		return assist.Transcript{}, ErrBusy
	}
	var reply transcribeReply
	_ = json.Unmarshal(body, &reply)
	if resp.StatusCode != http.StatusOK {
		c.breaker.Failure()
		msg := reply.Error
		if msg == "" {
			msg = strings.TrimSpace(string(body))
		}
		return assist.Transcript{}, fmt.Errorf("%w: HTTP %d %s", ErrSidecar, resp.StatusCode, msg)
	}
	c.breaker.Success()
	return assist.Transcript{Text: strings.TrimSpace(reply.Text), Language: language, LandmarkOnly: true}, nil
}
