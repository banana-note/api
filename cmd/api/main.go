package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/banana-note/api/internal/httpapi"
	"github.com/banana-note/api/internal/notes"
	store "github.com/banana-note/api/internal/postgres"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func run(log *slog.Logger) error {
	dsn := os.Getenv("DATABASE_URL")
	u, err := url.Parse(dsn)
	if err != nil || u == nil || u.Scheme != "postgres" && u.Scheme != "postgresql" || u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1" {
		return errors.New("DATABASE_URL must be a local PostgreSQL URL")
	}
	q := u.Query()
	q.Set("connect_timeout", "5")
	u.RawQuery = q.Encode()
	db, err := gorm.Open(postgres.Open(u.String()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return errors.New("database connection failed; check local PostgreSQL and DATABASE_URL")
	}
	sqlDB, err := db.DB()
	if err != nil {
		return errors.New("database pool unavailable")
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(5)
	sqlDB.SetMaxIdleConns(2)
	sqlDB.SetConnMaxIdleTime(5 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		return errors.New("database ping failed")
	}
	var version int64
	if err := db.WithContext(ctx).Raw("SELECT version_id FROM goose_db_version WHERE is_applied = true ORDER BY id DESC LIMIT 1").Scan(&version).Error; err != nil || version != 1 {
		return errors.New("database migration must be version 1; run goose up explicitly (see README)")
	}
	origins := []string{"http://127.0.0.1:5173", "http://localhost:5173"}
	if raw := os.Getenv("ALLOWED_ORIGINS"); raw != "" {
		origins = strings.Split(raw, ",")
	}
	for _, origin := range origins {
		o, e := url.Parse(origin)
		if e != nil || o.Scheme != "http" || o.Hostname() != "127.0.0.1" && o.Hostname() != "localhost" && o.Hostname() != "::1" || o.Path != "" || o.RawQuery != "" || o.Fragment != "" || o.User != nil {
			return errors.New("ALLOWED_ORIGINS must contain local HTTP origins")
		}
	}
	gin.SetMode(gin.ReleaseMode)
	r := httpapi.New(notes.New(store.New(db, notes.ValidateStored)), origins, log)
	server := &http.Server{Addr: "127.0.0.1:8080", Handler: r, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	stop, stopSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignal()
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	log.Info("API ready", "address", "http://127.0.0.1:8080")
	select {
	case err := <-done:
		return err
	case <-stop.Done():
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := server.Shutdown(ctx)
		if err != nil {
			_ = server.Close()
		}
		return err
	}
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("startup/shutdown failed", "reason", err.Error())
		os.Exit(1)
	}
}
