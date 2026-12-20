package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Config struct {
	AppOrigin         string
	CookieSecure      bool
	CookieSameSite    http.SameSite
	SessionTTL        time.Duration
	GoogleClientID    string
	GoogleSecret      string
	GoogleRedirectURL string
	ResendAPIKey      string
	MailFrom          string
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

type Server struct {
	db      *pgxpool.Pool
	cfg     Config
	logger  *slog.Logger
	limiter *limiter
}

type user struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
}

const sessionCookieName = "cdb_session"

func New(db *pgxpool.Pool, cfg Config, logger *slog.Logger) *Server {
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 30 * 24 * time.Hour
	}
	if cfg.CookieSameSite == 0 {
		cfg.CookieSameSite = http.SameSiteLaxMode
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{db: db, cfg: cfg, logger: logger, limiter: newLimiter()}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("POST /api/auth/register", s.rateLimit(5, time.Minute, s.register))
	mux.HandleFunc("POST /api/auth/login", s.rateLimit(10, time.Minute, s.login))
	mux.HandleFunc("POST /api/auth/password/forgot", s.rateLimit(4, time.Hour, s.forgotPassword))
	mux.HandleFunc("POST /api/auth/password/reset", s.rateLimit(8, time.Hour, s.resetPassword))
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.HandleFunc("GET /api/auth/me", s.withAuth(s.me))
	mux.HandleFunc("GET /api/auth/google/start", s.googleStart)
	mux.HandleFunc("GET /api/auth/google/callback", s.googleCallback)
	mux.HandleFunc("POST /api/game/presence", s.withAuth(s.presence))
	mux.HandleFunc("GET /api/social/house/{id}", s.rateLimit(60, time.Minute, s.withAuth(s.socialHouse)))
	mux.HandleFunc("POST /api/social/house/{id}/snacks", s.rateLimit(12, time.Minute, s.withAuth(s.socialSnack)))
	mux.HandleFunc("GET /api/social/visits", s.withAuth(s.socialInbox))
	mux.HandleFunc("GET /api/game/save", s.withAuth(s.getSave))
	mux.HandleFunc("PUT /api/game/save", s.withAuth(s.putSave))
	mux.HandleFunc("POST /api/game/save/initialize", s.withAuth(s.initializeSave))
	mux.HandleFunc("POST /api/game/save/migrate", s.withAuth(s.migrateSave))
	mux.HandleFunc("POST /api/game/save/upgrade", s.withAuth(s.upgradeSave))
	mux.HandleFunc("POST /api/game/actions", s.withAuth(s.gameAction))
	mux.HandleFunc("POST /api/game/advance", s.withAuth(s.advanceGame))
	mux.HandleFunc("POST /api/guest/session", s.rateLimit(30, time.Minute, s.guestSession))
	mux.HandleFunc("POST /api/guest/actions", s.rateLimit(120, time.Minute, s.guestAction))
	mux.HandleFunc("POST /api/guest/advance", s.rateLimit(30, time.Minute, s.guestAdvance))
	mux.HandleFunc("POST /api/guest/claim", s.withAuth(s.claimGuestSave))
	mux.HandleFunc("POST /api/dots/rooms", s.withAuth(s.createDotsRoom))
	mux.HandleFunc("POST /api/dots/rooms/{code}/join", s.withAuth(s.joinDotsRoom))
	mux.HandleFunc("GET /api/dots/rooms/{code}", s.withAuth(s.getDotsRoom))
	mux.HandleFunc("POST /api/dots/rooms/{code}/moves", s.withAuth(s.moveDotsRoom))
	return s.securityHeaders(s.corsAndCSRF(mux))
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.db.Ping(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database_unavailable", "Banco de dados indisponível")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) corsAndCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && origin == s.cfg.AppOrigin {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Add("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			if origin != s.cfg.AppOrigin {
				writeError(w, http.StatusForbidden, "origin_forbidden", "Origem não autorizada")
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet && origin != "" && origin != s.cfg.AppOrigin {
			writeError(w, http.StatusForbidden, "origin_forbidden", "Origem não autorizada")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withAuth(next func(http.ResponseWriter, *http.Request, user)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil || cookie.Value == "" {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "Entre na sua conta para continuar")
			return
		}
		hash := sha256.Sum256([]byte(cookie.Value))
		var current user
		err = s.db.QueryRow(r.Context(), `SELECT u.id::text, u.email, u.display_name
			FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.expires_at>now()`, hash[:]).Scan(&current.ID, &current.Email, &current.DisplayName)
		if err != nil {
			clearSessionCookie(w, s.cfg)
			writeError(w, http.StatusUnauthorized, "session_expired", "Sua sessão expirou. Entre novamente")
			return
		}
		next(w, r, current)
	}
}

func (s *Server) rateLimit(max int, window time.Duration, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			ip = r.RemoteAddr
		}
		allowed, retryAfter := s.limiter.allow(ip+" "+r.Pattern, max, window)
		if !allowed {
			seconds := int(retryAfter.Seconds()) + 1
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			writeError(w, http.StatusTooManyRequests, "rate_limited", "Muitas tentativas. Aguarde e tente novamente")
			return
		}
		next(w, r)
	}
}

type limiterEntry struct {
	count int
	start time.Time
}

type limiter struct {
	mu      sync.Mutex
	entries map[string]limiterEntry
}

func newLimiter() *limiter { return &limiter{entries: make(map[string]limiterEntry)} }

func (l *limiter) allow(key string, max int, window time.Duration) (bool, time.Duration) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	entry := l.entries[key]
	if entry.start.IsZero() || now.Sub(entry.start) >= window {
		entry = limiterEntry{start: now}
	}
	entry.count++
	l.entries[key] = entry
	if len(l.entries) > 10_000 {
		for candidate, old := range l.entries {
			if now.Sub(old.start) >= window {
				delete(l.entries, candidate)
			}
		}
	}
	return entry.count <= max, maxDuration(0, window-now.Sub(entry.start))
}

func randomID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	bytes[6] = (bytes[6] & 0x0f) | 0x40
	bytes[8] = (bytes[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(bytes[:])
	return encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:], nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": code, "message": message})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, out any) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("more than one JSON value")
		}
		return err
	}
	return nil
}
