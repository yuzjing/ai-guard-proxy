package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ai-guard-proxy/internal/config"
)

var (
	errQueueFull    = errors.New("concurrency queue is full")
	errQueueTimeout = errors.New("concurrency queue timed out")
)

type bucketLimiter struct {
	sem      chan struct{}
	waiting  atomic.Int64
	maxQueue int64
}

type ConcurrencyLimiter struct {
	cfg      config.LimiterConfig
	prefixes []string
	buckets  sync.Map // map[string]*bucketLimiter
}

func NewConcurrencyLimiter(cfg config.LimiterConfig, protectedPrefixes []string) *ConcurrencyLimiter {
	return &ConcurrencyLimiter{
		cfg:      cfg,
		prefixes: protectedPrefixes,
	}
}

func (c *ConcurrencyLimiter) Middleware() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !c.isProtected(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}

			rawKey := extractKey(r)
			rule := c.matchRule(rawKey)

			var (
				keyBucketID   string
				keyLabel      string
				maxActive     int
				maxQueue      int
				queueTimeout  time.Duration
				userHeader    string
				userMaxActive int
				userMaxQueue  int
			)

			if rule != nil {
				maxActive = rule.MaxConcurrent
				maxQueue = rule.MaxQueue
				queueTimeout = time.Duration(rule.QueueTimeoutSec) * time.Second
				userHeader = rule.UserHeader
				userMaxActive = rule.UserMaxConcurrent
				userMaxQueue = rule.UserMaxQueue

				if rule.SharePool {
					keyBucketID = "pool:" + rule.Name
					keyLabel = "pool:" + rule.Name
				} else {
					keyBucketID = "key:" + rawKey
					keyLabel = rule.Name + ":" + maskKey(rawKey)
				}
			} else {
				maxActive = c.cfg.Default.MaxConcurrent
				maxQueue = c.cfg.Default.MaxQueue
				queueTimeout = time.Duration(c.cfg.Default.QueueTimeoutSec) * time.Second
				keyBucketID = "key:" + rawKey
				keyLabel = "default:" + maskKey(rawKey)
			}

			deadline := time.Now().Add(queueTimeout)

			// Layer 1 (Optional): Per-user limit inside a shared pool (e.g. OpenWebUI)
			var releaseUser func()
			if userHeader != "" {
				if userID := strings.TrimSpace(r.Header.Get(userHeader)); userID != "" {
					userBucketID := fmt.Sprintf("user:%s:%s", keyBucketID, userID)
					userLabel := fmt.Sprintf("user:%s:%s", rule.Name, userID)
					ul := c.getOrCreateBucket(userBucketID, userMaxActive, userMaxQueue)

					rel, err, reason := acquireSlot(r.Context(), ul, userLabel, time.Until(deadline))
					if err != nil {
						RequestsTotal.WithLabelValues(userLabel, reason).Inc()
						handleAcquireErr(w, err, queueTimeout)
						return
					}
					releaseUser = rel
				}
			}

			// Layer 2: API Key / Shared Pool limit
			kl := c.getOrCreateBucket(keyBucketID, maxActive, maxQueue)
			releaseKey, err, reason := acquireSlot(r.Context(), kl, keyLabel, time.Until(deadline))
			if err != nil {
				if releaseUser != nil {
					releaseUser()
				}
				RequestsTotal.WithLabelValues(keyLabel, reason).Inc()
				handleAcquireErr(w, err, queueTimeout)
				return
			}

			if releaseUser != nil {
				defer releaseUser()
			}
			defer releaseKey()

			RequestsTotal.WithLabelValues(keyLabel, "allowed").Inc()
			next.ServeHTTP(w, r)
		})
	}
}

func (c *ConcurrencyLimiter) isProtected(path string) bool {
	for _, p := range c.prefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

func (c *ConcurrencyLimiter) matchRule(rawKey string) *config.RuleConfig {
	for i := range c.cfg.Rules {
		r := &c.cfg.Rules[i]
		if r.Key != "" && r.Key == rawKey {
			return r
		}
		if r.KeyPrefix != "" && strings.HasPrefix(rawKey, r.KeyPrefix) {
			return r
		}
	}
	return nil
}

func (c *ConcurrencyLimiter) getOrCreateBucket(id string, maxActive, maxQueue int) *bucketLimiter {
	if v, ok := c.buckets.Load(id); ok {
		return v.(*bucketLimiter)
	}
	nb := &bucketLimiter{
		sem:      make(chan struct{}, maxActive),
		maxQueue: int64(maxQueue),
	}
	actual, _ := c.buckets.LoadOrStore(id, nb)
	return actual.(*bucketLimiter)
}

func acquireSlot(ctx context.Context, b *bucketLimiter, label string, timeout time.Duration) (func(), error, string) {
	// Fast path: non-blocking acquire
	select {
	case b.sem <- struct{}{}:
		InflightRequests.WithLabelValues(label).Inc()
		return func() {
			<-b.sem
			InflightRequests.WithLabelValues(label).Dec()
		}, nil, ""
	default:
	}

	if b.maxQueue <= 0 {
		return nil, errQueueFull, "rejected_queue_full"
	}
	if timeout <= 0 {
		return nil, errQueueTimeout, "rejected_timeout"
	}

	if b.waiting.Add(1) > b.maxQueue {
		b.waiting.Add(-1)
		return nil, errQueueFull, "rejected_queue_full"
	}

	QueuedRequests.WithLabelValues(label).Inc()
	waitStart := time.Now()
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case b.sem <- struct{}{}:
		b.waiting.Add(-1)
		QueuedRequests.WithLabelValues(label).Dec()
		QueueWaitSeconds.WithLabelValues(label).Observe(time.Since(waitStart).Seconds())
		InflightRequests.WithLabelValues(label).Inc()
		return func() {
			<-b.sem
			InflightRequests.WithLabelValues(label).Dec()
		}, nil, ""
	case <-timer.C:
		b.waiting.Add(-1)
		QueuedRequests.WithLabelValues(label).Dec()
		return nil, errQueueTimeout, "rejected_timeout"
	case <-ctx.Done():
		b.waiting.Add(-1)
		QueuedRequests.WithLabelValues(label).Dec()
		return nil, ctx.Err(), "client_aborted_in_queue"
	}
}

func handleAcquireErr(w http.ResponseWriter, err error, timeout time.Duration) {
	if errors.Is(err, context.Canceled) {
		return // Client closed connection; no response needed
	}
	msg := fmt.Sprintf("Concurrency limit exceeded (queued timeout %s). Please retry.", timeout.Round(time.Second))
	if errors.Is(err, errQueueFull) {
		msg = "Too many concurrent inference requests and queue is full."
	}
	writeOpenAIError(w, http.StatusTooManyRequests, msg, "rate_limit_error", "concurrency_limit_exceeded")
}

func writeOpenAIError(w http.ResponseWriter, code int, msg, errType, errCode string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": msg,
			"type":    errType,
			"code":    errCode,
		},
	})
}

func extractKey(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	}
	if apiKey := r.Header.Get("api-key"); apiKey != "" {
		return strings.TrimSpace(apiKey)
	}
	return "anonymous"
}

func maskKey(raw string) string {
	if raw == "" || raw == "anonymous" {
		return "anonymous"
	}
	if len(raw) <= 10 {
		return raw[:min(3, len(raw))] + "***"
	}
	return raw[:6] + "..." + raw[len(raw)-4:]
}
