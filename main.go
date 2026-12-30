package main

import (
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}
}

func run() error {
	c, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	if os.Getenv("AFS_BASE_URL") == "" {
		slog.Warn("AFS_BASE_URL is unset; share links use localhost")
	}
	s, err := openStore(c)
	if err != nil {
		return errors.New("cannot open AFS data directory")
	}
	srv := &http.Server{
		Addr:              c.Addr,
		Handler:           newHandler(c, s),
		MaxHeaderBytes:    32 << 10,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Minute,
		WriteTimeout:      31 * time.Minute,
		IdleTimeout:       time.Minute,
		// net/http diagnostics can include remote addresses and request data.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			s.cleanup()
		case <-failed:
			return errors.New("HTTP server failed")
		case <-ctx.Done():
			stop()
			deadline, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := srv.Shutdown(deadline); err != nil {
				srv.Close()
				return errors.New("HTTP shutdown timed out")
			}
			return nil
		}
	}
}
