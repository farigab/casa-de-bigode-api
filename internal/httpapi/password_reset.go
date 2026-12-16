package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"casa-de-bigodes/backend/internal/security"
)

type passwordResetRequest struct {
	Email    string `json:"email"`
	Token    string `json:"token"`
	Password string `json:"password"`
}

func (s *Server) forgotPassword(w http.ResponseWriter, r *http.Request) {
	var in passwordResetRequest
	if decodeJSON(w, r, 4096, &in) != nil {
		writeError(w, 400, "invalid_request", "Informe o e-mail da conta")
		return
	}
	email, ok := normalizeEmail(in.Email)
	if ok && s.cfg.ResendAPIKey != "" && s.cfg.MailFrom != "" {
		var id string
		if err := s.db.QueryRow(r.Context(), `SELECT id::text FROM users WHERE email=$1 AND password_hash IS NOT NULL`, email).Scan(&id); err == nil {
			var raw [32]byte
			if _, err := rand.Read(raw[:]); err == nil {
				token := base64.RawURLEncoding.EncodeToString(raw[:])
				hash := sha256.Sum256([]byte(token))
				_, _ = s.db.Exec(r.Context(), `DELETE FROM password_resets WHERE user_id=$1; INSERT INTO password_resets(token_hash,user_id,expires_at) VALUES($1,$2,now()+interval '30 minutes')`, hash[:], id)
				link := strings.TrimRight(s.cfg.AppOrigin, "/") + "/?reset=" + url.QueryEscape(token)
				if err := s.sendResetEmail(r.Context(), email, link); err != nil {
					s.logger.Error("send password reset", "error", err)
				}
			}
		}
	}
	writeJSON(w, 200, map[string]string{"message": "Se houver uma conta com senha nesse e-mail, enviaremos um link de recuperação."})
}

func (s *Server) sendResetEmail(ctx context.Context, to, link string) error {
	payload, err := json.Marshal(map[string]any{
		"from": s.cfg.MailFrom, "to": []string{to}, "subject": "Casa de Bigodes · redefinição de senha",
		"html": fmt.Sprintf("<p>Toque no link para criar uma nova senha. O link expira em 30 minutos.</p><p><a href=\"%s\">Criar nova senha</a></p>", link),
		"text": fmt.Sprintf("Toque no link para criar uma nova senha. O link expira em 30 minutos.\n\n%s", link),
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.resend.com/emails", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.ResendAPIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Resend returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) {
	var in passwordResetRequest
	if decodeJSON(w, r, 4096, &in) != nil || len(in.Token) < 40 || len(in.Token) > 100 || len(in.Password) < 12 || len(in.Password) > 128 {
		writeError(w, 400, "invalid_reset", "Link ou senha inválidos. Use uma senha com pelo menos 12 caracteres.")
		return
	}
	hash := sha256.Sum256([]byte(in.Token))
	password, err := security.HashPassword(in.Password)
	if err != nil {
		writeError(w, 500, "internal_error", "Não foi possível redefinir a senha")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "internal_error", "Não foi possível redefinir a senha")
		return
	}
	defer tx.Rollback(r.Context())
	var id string
	err = tx.QueryRow(r.Context(), `DELETE FROM password_resets WHERE token_hash=$1 AND expires_at>now() RETURNING user_id::text`, hash[:]).Scan(&id)
	if err != nil {
		writeError(w, 400, "reset_expired", "O link expirou ou já foi usado. Solicite outro.")
		return
	}
	if _, err = tx.Exec(r.Context(), `UPDATE users SET password_hash=$2,updated_at=now() WHERE id=$1`, id, password); err != nil {
		writeError(w, 500, "internal_error", "Não foi possível redefinir a senha")
		return
	}
	if _, err = tx.Exec(r.Context(), `DELETE FROM sessions WHERE user_id=$1`, id); err != nil {
		writeError(w, 500, "internal_error", "Não foi possível redefinir a senha")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "internal_error", "Não foi possível redefinir a senha")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
