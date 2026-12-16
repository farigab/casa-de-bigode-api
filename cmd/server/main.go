package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"casa-de-bigodes/backend/internal/httpapi"
	"casa-de-bigodes/backend/internal/store"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := loadDotEnv(envOr("DOTENV_PATH", ".env")); err != nil {
		logger.Error("could not load environment file", "error", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := store.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		logger.Error("database initialization failed", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	sameSite := http.SameSiteLaxMode
	if strings.EqualFold(os.Getenv("COOKIE_SAME_SITE"), "none") {
		sameSite = http.SameSiteNoneMode
	} else if strings.EqualFold(os.Getenv("COOKIE_SAME_SITE"), "strict") {
		sameSite = http.SameSiteStrictMode
	}
	secureCookie := strings.EqualFold(os.Getenv("COOKIE_SECURE"), "true")
	if sameSite == http.SameSiteNoneMode && !secureCookie {
		logger.Error("COOKIE_SAME_SITE=none requires COOKIE_SECURE=true")
		os.Exit(1)
	}
	appOrigin := strings.TrimRight(envOr("APP_ORIGIN", "http://localhost:5173"), "/")
	api := httpapi.New(db, httpapi.Config{
		AppOrigin:         appOrigin,
		CookieSecure:      secureCookie,
		CookieSameSite:    sameSite,
		SessionTTL:        30 * 24 * time.Hour,
		GoogleClientID:    os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleSecret:      os.Getenv("GOOGLE_CLIENT_SECRET"),
		GoogleRedirectURL: os.Getenv("GOOGLE_REDIRECT_URL"),
		ResendAPIKey:      os.Getenv("RESEND_API_KEY"),
		MailFrom:          envOr("RESEND_FROM", "onboarding@resend.dev"),
	}, logger)

	serverAddr := envOr("SERVER_ADDR", ":"+envOr("PORT", "8080"))
	server := &http.Server{Addr: serverAddr, Handler: api.Handler(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second,
		IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}

	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cleanupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				if _, err := db.Exec(cleanupCtx, `DELETE FROM sessions WHERE expires_at <= now()`); err != nil {
					logger.Warn("session cleanup failed", "error", err)
				}
				cancel()
			}
		}
	}()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Error("server shutdown failed", "error", err)
		}
	}()

	logger.Info("Casa de Bigodes API starting", "addr", server.Addr, "app_origin", appOrigin)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("server stopped unexpectedly", "error", err)
		os.Exit(1)
	}
}

func loadDotEnv(path string) error {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024), 1024*1024)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, found := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !found || key == "" {
			return fmt.Errorf("%s:%d: expected KEY=VALUE", path, lineNumber)
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			unquoted, err := strconv.Unquote(value)
			if err != nil {
				return fmt.Errorf("%s:%d: invalid quoted value", path, lineNumber)
			}
			value = unquoted
		} else if len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'' {
			value = value[1 : len(value)-1]
		} else if comment := strings.Index(value, " #"); comment >= 0 {
			value = strings.TrimSpace(value[:comment])
		}
		if existing, alreadySet := os.LookupEnv(key); alreadySet && existing != "" {
			continue
		}
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("%s:%d: invalid environment key", path, lineNumber)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	return nil
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
