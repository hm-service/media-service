package main

import (
	"context"
	"errors"
	"flag"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"hiromuraki.dev/content-service/media/internal/config"
	"hiromuraki.dev/content-service/media/internal/httpapi"
	"hiromuraki.dev/content-service/media/internal/logging"
)

const (
	exitFailure         = 1
	exitShutdownTimeout = 254
	shutdownTimeout     = 5 * time.Second
)

// version is overridden at build time with -X main.version=... .
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	logger := logging.New(os.Stdout, "media-service")
	cfg, err := config.Load(args...)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		logger.Error("configuration load failed", "error", err)
		return exitFailure
	}

	handler, err := httpapi.New(cfg, logger)
	if err != nil {
		logger.Error("configure media service failed", "error", err)
		return exitFailure
	}

	server := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    32 << 10,
	}
	listener, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		logger.Error("listen failed", "addr", cfg.Addr, "error", err)
		return exitFailure
	}

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signalCh)

	errCh := make(chan error, 1)
	go func() { errCh <- server.Serve(listener) }()
	logger.Info("server started", "addr", listener.Addr().String(), "cache_dir", cfg.CacheDir, "version", version, "start_at", time.Now())

	select {
	case err := <-errCh:
		logger.Error("server failed", "error", err)
		return exitFailure
	case sig := <-signalCh:
		signal.Stop(signalCh)
		name := signalName(sig)
		logger.Info("shutdown signal received", "signal", name)

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		shutdownErr := server.Shutdown(shutdownCtx)
		cancel()
		if shutdownErr != nil {
			logger.Error("server shutdown failed", "error", shutdownErr)
			_ = server.Close()
			return exitShutdownTimeout
		}
		logger.Info("server shutdown", "signal", name, "stop_at", time.Now())
		return 0
	}
}

func signalName(sig os.Signal) string {
	switch sig {
	case os.Interrupt:
		return "SIGINT"
	case syscall.SIGTERM:
		return "SIGTERM"
	default:
		return sig.String()
	}
}
