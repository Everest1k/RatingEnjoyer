package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"ratingenjoyer/internal/app"
	"ratingenjoyer/internal/faceit"
	webserver "ratingenjoyer/internal/http"
	"ratingenjoyer/internal/postgres"
	"ratingenjoyer/migrations"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(logger); err != nil {
		logger.Error("ratingenjoyer", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("set DATABASE_URL")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("configure PostgreSQL: %w", err)
	}
	defer db.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := migrations.Apply(startup, db); err != nil {
		return fmt.Errorf("prepare PostgreSQL: %w", err)
	}
	if len(os.Args) == 2 && os.Args[1] == "migrate" {
		logger.Info("migrations applied")
		return nil
	}
	key := os.Getenv("FACEIT_API_KEY")
	if key == "" {
		return fmt.Errorf("set FACEIT_API_KEY")
	}
	store := &postgres.Store{DB: db}
	if err := store.Requeue(startup); err != nil {
		return fmt.Errorf("recover import queue: %w", err)
	}
	service := &app.Service{Repo: store, Source: faceit.New(faceit.BaseURL, key), Logger: logger}
	handler, err := webserver.New(service, logger)
	if err != nil {
		return err
	}
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	server := &http.Server{
		Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second,
	}
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		service.Work(ctx)
	}()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	logger.Info("HTTP server", "address", addr)
	err = server.ListenAndServe()
	stop()
	<-workerDone
	<-shutdownDone
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
