package httpapi

import (
	"crypto/sha256"
	"errors"
	"github.com/jackc/pgx/v5"
	"net/http"
)

func (s *Server) presence(w http.ResponseWriter, r *http.Request, current user) {
	var input struct {
		Seen  string `json:"seen"`
		Owner string `json:"owner"`
	}
	if err := decodeJSON(w, r, 1024, &input); err != nil || input.Owner != current.ID {
		writeError(w, 400, "invalid_presence", "Conta inválida")
		return
	}
	cookie, _ := r.Cookie(sessionCookieName)
	hash := sha256.Sum256([]byte(cookie.Value))
	var code string
	var amount, revision int64
	err := s.db.QueryRow(r.Context(), `
 WITH active AS (
 UPDATE sessions SET active_at=now() WHERE token_hash=$1 AND user_id=$2 AND expires_at>now() RETURNING user_id
 ), ack AS (
 UPDATE coin_gifts SET seen_at=now() WHERE user_id IN (SELECT user_id FROM active) AND campaign=$3 AND seen_at IS NULL
 )
 SELECT c.code,c.amount,g.revision FROM active
 JOIN coin_gifts a USING(user_id) JOIN game_saves g USING(user_id)
 JOIN coin_campaigns c ON c.code=a.campaign
 WHERE a.seen_at IS NULL AND a.campaign<>$3 ORDER BY c.sent_at,c.code LIMIT 1`, hash[:], current.ID, input.Seen).Scan(&code, &amount, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		s.logger.Error("presence", "error", err)
		writeError(w, 500, "presence_error", "Não foi possível consultar os presentes")
		return
	}
	writeJSON(w, 200, map[string]any{"code": code, "amount": amount, "revision": revision})
}
