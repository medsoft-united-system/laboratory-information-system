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
	dsn := os.Getenv("LIS_DB_DSN")
	if dsn == "" {
		return errors.New("LIS_DB_DSN is required")
	}
	setup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := pgx.Connect(setup, dsn)
	if err != nil {
		return errors.New("cannot connect to LIS database")
	}
	if len(os.Args) > 1 {
		if len(os.Args) != 3 || os.Args[1] != "migrate" || (os.Args[2] != "up" && os.Args[2] != "down") {
			conn.Close(setup)
			return errors.New("usage: lis [migrate up|down]")
		}
		err = migrations.Apply(setup, conn, os.Args[2] == "down")
		conn.Close(setup)
		if err != nil {
			return errors.New("database migration failed")
		}
		return nil
	}
	err = migrations.Apply(setup, conn, false)
	conn.Close(setup)
	if err != nil {
		return errors.New("database migration failed")
	}
	store, err := db.Open(setup, dsn)
	if err != nil {
		return err
	}
	defer store.Close()
	address := os.Getenv("LIS_HTTP_ADDR")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	server := &http.Server{
		Addr:              address,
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
	slog.Info("LIS starting", "address", address)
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
