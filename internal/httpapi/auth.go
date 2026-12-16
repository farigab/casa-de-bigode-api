package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"casa-de-bigodes/backend/internal/security"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var input credentials
	if err := decodeJSON(w, r, 8*1024, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Dados de cadastro inválidos")
		return
	}
	email, ok := normalizeEmail(input.Email)
	if !ok || len(input.Password) < 12 || len(input.Password) > 128 {
		writeError(w, http.StatusBadRequest, "invalid_credentials", "Informe um e-mail válido e uma senha de 12 a 128 caracteres")
		return
	}
	passwordHash, err := security.HashPassword(input.Password)
	if err != nil {
		s.logger.Error("hash password", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível criar a conta")
		return
	}
	id, err := randomID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível criar a conta")
		return
	}
	displayName := strings.Split(email, "@")[0]
	var created user
	err = s.db.QueryRow(r.Context(), `INSERT INTO users(id,email,display_name,password_hash,legacy_import_allowed)
		VALUES($1,$2,$3,$4,FALSE) RETURNING id::text,email,display_name`, id, email, displayName, passwordHash).
		Scan(&created.ID, &created.Email, &created.DisplayName)
	if err != nil {
		if isUniqueViolation(err) {
			writeError(w, http.StatusConflict, "email_taken", "Já existe uma conta com esse e-mail")
			return
		}
		s.logger.Error("create user", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível criar a conta")
		return
	}
	if err := s.createSession(w, r, created.ID); err != nil {
		s.logger.Error("create session after register", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Conta criada, mas não foi possível iniciar a sessão")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]user{"user": created})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var input credentials
	if err := decodeJSON(w, r, 8*1024, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "E-mail ou senha incorretos")
		return
	}
	email, ok := normalizeEmail(input.Email)
	if !ok || len(input.Password) == 0 || len(input.Password) > 128 {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "E-mail ou senha incorretos")
		return
	}
	var current user
	var passwordHash pgtype.Text
	err := s.db.QueryRow(r.Context(), `SELECT id::text,email,display_name,password_hash FROM users WHERE email=$1`, email).
		Scan(&current.ID, &current.Email, &current.DisplayName, &passwordHash)
	if err != nil || !passwordHash.Valid || !security.VerifyPassword(passwordHash.String, input.Password) {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "E-mail ou senha incorretos")
		return
	}
	if err := s.createSession(w, r, current.ID); err != nil {
		s.logger.Error("create session", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível iniciar a sessão")
		return
	}
	writeJSON(w, http.StatusOK, map[string]user{"user": current})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookieName); err == nil && cookie.Value != "" {
		hash := sha256.Sum256([]byte(cookie.Value))
		if _, err := s.db.Exec(r.Context(), `DELETE FROM sessions WHERE token_hash=$1`, hash[:]); err != nil {
			s.logger.Error("delete session", "error", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível encerrar a sessão")
			return
		}
	}
	clearSessionCookie(w, s.cfg)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, current user) {
	writeJSON(w, http.StatusOK, map[string]user{"user": current})
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request, userID string) error {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	value := base64.RawURLEncoding.EncodeToString(random[:])
	hash := sha256.Sum256([]byte(value))
	expires := time.Now().Add(s.cfg.SessionTTL)
	if _, err := s.db.Exec(r.Context(), `INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,$3)`, hash[:], userID, expires); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: value, Path: "/", Expires: expires,
		MaxAge: int(s.cfg.SessionTTL.Seconds()), HttpOnly: true, Secure: s.cfg.CookieSecure, SameSite: s.cfg.CookieSameSite})
	return nil
}

func clearSessionCookie(w http.ResponseWriter, cfg Config) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: "", Path: "/", MaxAge: -1,
		Expires: time.Unix(1, 0), HttpOnly: true, Secure: cfg.CookieSecure, SameSite: cfg.CookieSameSite})
}

func normalizeEmail(raw string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if len(email) < 3 || len(email) > 254 || strings.ContainsAny(email, "\r\n\x00") {
		return "", false
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || !strings.Contains(email, "@") {
		return "", false
	}
	return email, true
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return false
}
