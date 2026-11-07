package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"laboratory-information-system/lis/internal/httpui"
	"laboratory-information-system/lis/internal/infrastructure/db"
	"laboratory-information-system/lis/migrations"
)

func main() {
	if err := run(); err != nil {
		slog.Error("LIS stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig(os.Getenv, os.Args[1:])
	if err != nil {
		return err
	}
	setup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err = applyMigrations(setup, cfg); err != nil {
		return err
	}
	if cfg.migration != "" {
		return nil
	}
	store, err := db.Open(setup, cfg.dsn)
	if err != nil {
		return err
	}
	defer store.Close()
	server := &http.Server{
		Addr:              cfg.address,
		Handler:           httpui.NewHandler(store),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stopped := make(chan error, 1)
	go func() { stopped <- server.ListenAndServe() }()
	slog.Info("LIS starting", "address", cfg.address)
	select {
	case err := <-stopped:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

func applyMigrations(ctx context.Context, cfg config) error {
	dbConfig, err := pgx.ParseConfig(cfg.dsn)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	database := stdlib.OpenDB(*dbConfig)
	defer database.Close()
	if err = database.PingContext(ctx); err != nil {
		return errors.New("cannot connect to LIS database")
	}
	if err = migrations.Apply(ctx, database, cfg.migration == "down"); err != nil {
		return errors.New("database migration failed")
	}
	return nil
}
