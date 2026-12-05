package outbound

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/ViseonDev/Deltapay/internal/backoff"
	"github.com/ViseonDev/Deltapay/internal/clock"
	"github.com/ViseonDev/Deltapay/observe"
	"github.com/ViseonDev/Deltapay/pg"
	"github.com/ViseonDev/Deltapay/webhooks"
)

// Headers sent with every delivery, besides webhooks.Header.
const (
	HeaderEventID    = "Deltapay-Event-Id"
	HeaderEventType  = "Deltapay-Event-Type"
	HeaderDeliveryID = "Deltapay-Delivery-Id"
	HeaderAttempt    = "Deltapay-Attempt"
)

// SenderConfig configures a Sender. Zero fields take the defaults shown.
type SenderConfig struct {
	// Client sends requests. Default: SafeTransport, 15s timeout, no redirects.
	// Replace it only in tests or behind your own egress proxy.
	Client       *http.Client
	BatchSize    int           // default 50
	Concurrency  int           // requests in flight per batch, default 8
	PollInterval time.Duration // default 1s
	Lease        time.Duration // default 2m; must exceed the client timeout
	MaxAttempts  int           // default 15 (about three days with the default backoff)
	Backoff      backoff.Policy
	UserAgent    string // default "deltapay-webhooks/1"
	Clock        clock.Clock
	Logger       *slog.Logger
	// Metrics receives webhook_delivery_total{outcome} (delivered, retry,
	// dead, disabled) and webhook_delivery_seconds. Default observe.Nop.
	Metrics observe.Metrics
}

// Sender posts claimed deliveries to their endpoints.
type Sender struct {
	store Store
	db    pg.DBTX
	cfg   SenderConfig
}

// NewSender returns a Sender.
func NewSender(store Store, db pg.DBTX, cfg SenderConfig) *Sender {
	if cfg.Client == nil {
		cfg.Client = &http.Client{
			Transport: SafeTransport(),
			Timeout:   15 * time.Second,
		}
	}
	// never follow redirects, they could point anywhere (ssrf)
	cfg.Client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 50
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 8
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = time.Second
	}
	if cfg.Lease <= 0 {
		cfg.Lease = 2 * time.Minute
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 15
	}
	if cfg.Backoff.Base <= 0 {
		cfg.Backoff = backoff.Policy{Base: 30 * time.Second, Max: 12 * time.Hour, Rand: cfg.Backoff.Rand}
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "deltapay-webhooks/1"
	}
	if cfg.Clock == nil {
		cfg.Clock = clock.System{}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.Metrics == nil {
		cfg.Metrics = observe.Nop{}
	}
	return &Sender{store: store, db: db, cfg: cfg}
}

// Run sends deliveries until ctx is cancelled, then returns nil.
func (s *Sender) Run(ctx context.Context) error {
	timer := time.NewTimer(s.cfg.PollInterval)
	defer timer.Stop()
	for {
		n, err := s.ProcessBatch(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			s.cfg.Logger.ErrorContext(ctx, "webhooks: batch failed", "err", err)
		}
		if err == nil && n == s.cfg.BatchSize {
			continue
		}
		timer.Reset(s.cfg.PollInterval)
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
	}
}

// ProcessBatch claims one batch, sends it and records the outcomes.
// It returns how many deliveries were claimed.
func (s *Sender) ProcessBatch(ctx context.Context) (int, error) {
	ds, err := s.store.Claim(ctx, s.db, s.cfg.Clock.Now(), s.cfg.Lease, s.cfg.BatchSize)
	if err != nil {
		return 0, err
	}
	var (
		mu   sync.Mutex
		errs []error
		wg   sync.WaitGroup
		sem  = make(chan struct{}, s.cfg.Concurrency)
	)
	for _, d := range ds {
		if ctx.Err() != nil {
			break // unsent deliveries keep their lease and are reclaimed later
		}
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			if err := s.deliver(ctx, d); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return len(ds), errors.Join(errs...)
}

// deliver sends d and records the outcome; the error is a storage failure.
func (s *Sender) deliver(ctx context.Context, d Delivery) error {
	started := s.cfg.Clock.Now()
	status, sendErr := s.send(ctx, d)
	s.cfg.Metrics.Observe("webhook_delivery_seconds", s.cfg.Clock.Now().Sub(started).Seconds())
	now := s.cfg.Clock.Now()
	count := func(outcome string) { s.cfg.Metrics.Add("webhook_delivery_total", 1, observe.L("outcome", outcome)) }
	log := s.cfg.Logger.With("delivery_id", d.ID, "endpoint_id", d.EndpointID, "event_id", d.EventID, "attempt", d.Attempts)
	switch {
	case sendErr == nil && status >= 200 && status < 300:
		count("delivered")
		return s.store.MarkDelivered(ctx, s.db, d.ID, now, status)
	case status == http.StatusGone:
		// 410: receiver wants us to stop. disable endpoint, keep the delivery row
		count("disabled")
		log.WarnContext(ctx, "webhooks: endpoint returned 410, disabling")
		if err := s.store.SetActive(ctx, s.db, d.EndpointID, false, now); err != nil {
			return err
		}
		return s.store.MarkDead(ctx, s.db, d.ID, now, status, "410 Gone: endpoint disabled")
	}
	reason := describe(status, sendErr)
	if d.Attempts >= s.cfg.MaxAttempts {
		count("dead")
		log.ErrorContext(ctx, "webhooks: delivery dead", "reason", reason)
		return s.store.MarkDead(ctx, s.db, d.ID, now, status, reason)
	}
	next := now.Add(s.cfg.Backoff.Delay(d.Attempts))
	count("retry")
	log.InfoContext(ctx, "webhooks: delivery failed, will retry", "reason", reason, "next", next)
	return s.store.MarkFailed(ctx, s.db, d.ID, next, status, reason)
}

func (s *Sender) send(ctx context.Context, d Delivery) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(d.Payload))
	if err != nil {
		return 0, err
	}
	h := req.Header
	h.Set("Content-Type", "application/json")
	h.Set("User-Agent", s.cfg.UserAgent)
	h.Set(webhooks.Header, webhooks.Sign(d.Secret, s.cfg.Clock.Now(), d.Payload))
	h.Set(HeaderEventID, d.EventID)
	h.Set(HeaderEventType, d.Topic)
	h.Set(HeaderDeliveryID, d.ID)
	h.Set(HeaderAttempt, strconv.Itoa(d.Attempts))
	resp, err := s.cfg.Client.Do(req)
	if err != nil {
		return 0, err
	}
	// drain a bit so the conn gets reused, but don't read huge bodies
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

func describe(status int, err error) string {
	if err != nil {
		return err.Error()
	}
	return fmt.Sprintf("HTTP %d", status)
}
