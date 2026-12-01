package app

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"ai-guard-proxy/internal/config"
	"ai-guard-proxy/internal/plugin"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const Version = "v1.0.0"

func Run(cfg *config.Config) error {
	targetURL, err := url.Parse(cfg.Server.Upstream)
	if err != nil {
		return err
	}

	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(targetURL)
			pr.SetXForwarded()
		},
		FlushInterval: -1, // Zero-buffer SSE streaming
		Transport: &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   10 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:          256,
			MaxIdleConnsPerHost:   128,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: time.Duration(cfg.Server.ResponseHeaderTimeoutSec) * time.Second,
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			log.Printf("[ERROR] upstream error: %v", err)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":{"message":"upstream inference service unavailable","type":"upstream_error"}}`))
		},
	}

	limiter := plugin.NewConcurrencyLimiter(cfg.Limiter, cfg.Server.ProtectedPrefixes)
	protectedProxy := plugin.Chain(
		proxy,
		plugin.Recovery(),
		plugin.AccessLog(),
		limiter.Middleware(),
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.Handle("/metrics", promhttp.Handler())
	mux.Handle("/", protectedProxy)

	srv := &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// WriteTimeout is intentionally omitted to support long-running SSE streams
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("[INFO] ai-guard-proxy %s listening on %s -> upstream %s",
			Version, cfg.Server.Listen, cfg.Server.Upstream)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		return err
	case sig := <-stop:
		log.Printf("[INFO] received signal %s, shutting down gracefully...", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
}
