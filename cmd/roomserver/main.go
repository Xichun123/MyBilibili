package main

import (
	"context"
	"flag"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"mybilibili/internal/diag"
	"mybilibili/internal/roomserver"
)

func main() {
	addr := flag.String("addr", envOr("ROOM_ADDR", "127.0.0.1:8090"), "HTTP listen address")
	trustProxy := flag.Bool("trust-proxy", envBoolOr("ROOM_TRUST_PROXY", true), "Trust X-Forwarded-For / X-Real-IP headers from reverse proxy")
	maxRooms := flag.Int("max-rooms", envIntOr("ROOM_MAX_ROOMS", 200), "Maximum concurrent rooms")
	maxConns := flag.Int("max-conns", envIntOr("ROOM_MAX_CONNS", 1000), "Maximum concurrent connections")
	maxMembers := flag.Int("max-members", envIntOr("ROOM_MAX_MEMBERS", 16), "Maximum members per room")
	flag.Parse()

	diag.InitWriter(os.Stderr)
	dlog := diag.Logger("roomserver")

	hub := roomserver.NewHub(roomserver.Config{
		MaxRooms:          *maxRooms,
		MaxConnections:    *maxConns,
		MaxRoomMembers:    *maxMembers,
		TrustProxyHeaders: *trustProxy,
	})
	defer hub.Close()

	srv := &http.Server{
		Addr:              *addr,
		Handler:           hub,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		dlog.Info("roomserver_listening",
			"addr", *addr,
			"max_rooms", *maxRooms,
			"max_conns", *maxConns,
			"max_members", *maxMembers,
			"trust_proxy", *trustProxy,
		)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		dlog.Error("roomserver_listen_failed", "err", err)
		os.Exit(1)
	case sig := <-sigCh:
		dlog.Info("roomserver_shutting_down", "signal", sig.String())
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			dlog.Warn("roomserver_shutdown_error", "err", err)
		}
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envIntOr(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}

func envBoolOr(key string, fallback bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}
