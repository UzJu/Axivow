package server

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
)

// TestRunReturnsShutdownError injects a failing shutdown to cover the branch
// where draining fails: Run must return that error instead of waiting for the
// 60s shutdown timeout.
func TestRunReturnsShutdownError(t *testing.T) {
	addr := freeAddr(t)
	s := New(config.Config{Listen: config.Listen{Address: addr}}, http.NotFoundHandler(), slog.Default())
	sentinel := errors.New("drain failed")
	s.shutdown = func(context.Context) error { return sentinel }
	lnCh := make(chan net.Listener, 1)
	s.serve = func(srv *http.Server, ln net.Listener) error {
		lnCh <- ln
		return srv.Serve(ln)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- s.Run(ctx) }()

	ln := <-lnCh // listener bound; Serve is running
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, sentinel) {
			t.Fatalf("Run returned %v, want %v", err, sentinel)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run waited instead of returning the injected shutdown error")
	}

	// The injected shutdown never closed the listener; close it so the Serve
	// goroutine started by Run can exit.
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
}

// TestRunReturnsServeError covers Serve failing before context cancellation
// (for example a broken listener): Run must return the error, not treat it as
// a clean shutdown.
func TestRunReturnsServeError(t *testing.T) {
	addr := freeAddr(t)
	s := New(config.Config{Listen: config.Listen{Address: addr}}, http.NotFoundHandler(), slog.Default())
	sentinel := errors.New("accept failed")
	s.serve = func(_ *http.Server, ln net.Listener) error {
		_ = ln.Close() // mirror http.Server.Serve, which closes the listener
		return sentinel
	}

	start := time.Now()
	if err := s.Run(context.Background()); !errors.Is(err, sentinel) {
		t.Fatalf("Run returned %v, want %v", err, sentinel)
	}
	if elapsed := time.Since(start); elapsed >= shutdownTimeout {
		t.Fatalf("Run waited %s instead of returning the serve error", elapsed)
	}
}

// TestRunTreatsServeClosedAsClean keeps http.ErrServerClosed from surfacing as
// a lifecycle failure.
func TestRunTreatsServeClosedAsClean(t *testing.T) {
	addr := freeAddr(t)
	s := New(config.Config{Listen: config.Listen{Address: addr}}, http.NotFoundHandler(), slog.Default())
	s.serve = func(_ *http.Server, ln net.Listener) error {
		_ = ln.Close()
		return http.ErrServerClosed
	}
	if err := s.Run(context.Background()); err != nil {
		t.Fatalf("Run returned %v, want nil for http.ErrServerClosed", err)
	}
}
