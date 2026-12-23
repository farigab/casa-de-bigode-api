package httpapi

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	guestCookieName = "cdb_guest"
	guestSessionTTL = 90 * 24 * time.Hour
)

type guestSessionRequest struct {
	LegacyState json.RawMessage `json:"legacyState"`
}

func (s *Server) guestSession(w http.ResponseWriter, r *http.Request) {
	if _, err := s.db.Exec(r.Context(), `DELETE FROM guest_saves WHERE expires_at<=now()`); err != nil {
		s.logger.Warn("clean expired guest saves", "error", err)
	}
	var input guestSessionRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(w, r, maxGameSaveBytes+8*1024, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_save", "O progresso local não pôde ser importado")
			return
		}
	}
	if cookie, err := r.Cookie(guestCookieName); err == nil && cookie.Value != "" {
		hash := sha256.Sum256([]byte(cookie.Value))
		var save gameSave
		err = s.db.QueryRow(r.Context(), `UPDATE guest_saves SET expires_at=$2,updated_at=now()
			WHERE token_hash=$1 AND expires_at>now() RETURNING state,revision,updated_at`, hash[:], time.Now().Add(guestSessionTTL)).Scan(&save.State, &save.Revision, &save.UpdatedAt)
		if err == nil {
			setGuestCookie(w, cookie.Value, s.cfg)
			writeJSON(w, http.StatusOK, save)
			return
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			s.logger.Error("read guest save", "error", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível carregar o progresso convidado")
			return
		}
	}
	state := newGameSave(time.Now())
	if len(input.LegacyState) > 0 {
		if len(input.LegacyState) > maxGameSaveBytes || !validSaveState(input.LegacyState) {
			writeError(w, http.StatusBadRequest, "invalid_save", "O progresso local não pôde ser importado")
			return
		}
		state = input.LegacyState
	}
	token, err := randomID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível criar o progresso convidado")
		return
	}
	hash := sha256.Sum256([]byte(token))
	var save gameSave
	err = s.db.QueryRow(r.Context(), `INSERT INTO guest_saves(token_hash,state,revision,expires_at)
		VALUES ($1,$2::jsonb - 'tasks' - 'litter' - 'kittens',1,$3) RETURNING state,revision,updated_at`, hash[:], string(state), time.Now().Add(guestSessionTTL)).Scan(&save.State, &save.Revision, &save.UpdatedAt)
	if err != nil {
		s.logger.Error("create guest save", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível criar o progresso convidado")
		return
	}
	setGuestCookie(w, token, s.cfg)
	writeJSON(w, http.StatusOK, save)
}

func (s *Server) guestAction(w http.ResponseWriter, r *http.Request) {
	var input gameCommandRequest
	if err := decodeJSON(w, r, 16*1024, &input); err != nil || input.Revision < 1 || len(input.Action) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_action", "Ação ou revisão inválida")
		return
	}
	s.mutateGuestSave(w, r, input.Revision, func(state json.RawMessage) (json.RawMessage, json.RawMessage, bool, error) {
		return validateAndApplyAction(state, input.Action, time.Now())
	})
}

func (s *Server) guestAdvance(w http.ResponseWriter, r *http.Request) {
	var input gameCommandRequest
	if err := decodeJSON(w, r, 4*1024, &input); err != nil || input.Revision < 1 {
		writeError(w, http.StatusBadRequest, "revision_required", "A revisão atual do progresso é obrigatória")
		return
	}
	s.mutateGuestSave(w, r, input.Revision, func(state json.RawMessage) (json.RawMessage, json.RawMessage, bool, error) {
		decoded, err := decodeStateMap(state)
		if err != nil {
			return nil, nil, false, err
		}
		before := json.RawMessage(append([]byte(nil), state...))
		if err := advanceStateServer(decoded, time.Now(), input.Returning); err != nil {
			return nil, nil, false, err
		}
		next, err := encodeStateMap(decoded)
		return next, before, !sameStateBytes(state, next), err
	})
}

func (s *Server) mutateGuestSave(w http.ResponseWriter, r *http.Request, expectedRevision int64,
	mutate func(json.RawMessage) (json.RawMessage, json.RawMessage, bool, error)) {
	cookie, err := r.Cookie(guestCookieName)
	if err != nil || cookie.Value == "" {
		writeError(w, http.StatusUnauthorized, "guest_session_missing", "Sessão convidada não encontrada")
		return
	}
	hash := sha256.Sum256([]byte(cookie.Value))
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		s.logger.Error("begin guest command", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível atualizar o progresso")
		return
	}
	defer tx.Rollback(r.Context())
	var state json.RawMessage
	var revision int64
	if err := tx.QueryRow(r.Context(), `SELECT state,revision FROM guest_saves WHERE token_hash=$1 AND expires_at>now() FOR UPDATE`, hash[:]).Scan(&state, &revision); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusUnauthorized, "guest_session_expired", "A sessão convidada expirou")
		} else {
			s.logger.Error("read guest save for command", "error", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível atualizar o progresso")
		}
		return
	}
	if revision != expectedRevision {
		writeError(w, http.StatusConflict, "save_conflict", "O progresso mudou em outra sessão. Carregue o progresso mais recente.")
		return
	}
	next, before, changed, err := mutate(state)
	if err != nil || !validSaveState(next) {
		writeError(w, http.StatusConflict, "invalid_action", "A ação não é válida para o progresso atual")
		return
	}
	var saved gameSave
	if changed {
		err = tx.QueryRow(r.Context(), `UPDATE guest_saves SET state=$2::jsonb - 'tasks' - 'litter' - 'kittens',revision=revision+1,updated_at=now(),expires_at=$3
			WHERE token_hash=$1 RETURNING state,revision,updated_at`, hash[:], string(next), time.Now().Add(guestSessionTTL)).Scan(&saved.State, &saved.Revision, &saved.UpdatedAt)
	} else {
		err = tx.QueryRow(r.Context(), `UPDATE guest_saves SET expires_at=$2 WHERE token_hash=$1 RETURNING state,revision,updated_at`, hash[:], time.Now().Add(guestSessionTTL)).Scan(&saved.State, &saved.Revision, &saved.UpdatedAt)
	}
	if err != nil {
		s.logger.Error("save guest command", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível atualizar o progresso")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		s.logger.Error("commit guest command", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível atualizar o progresso")
		return
	}
	setGuestCookie(w, cookie.Value, s.cfg)
	writeJSON(w, http.StatusOK, gameCommandResponse{State: saved.State, Revision: saved.Revision, UpdatedAt: saved.UpdatedAt, BeforeState: before})
}

func (s *Server) claimGuestSave(w http.ResponseWriter, r *http.Request, current user) {
	cookie, err := r.Cookie(guestCookieName)
	if err != nil || cookie.Value == "" {
		writeJSON(w, http.StatusOK, map[string]bool{"claimed": false})
		return
	}
	hash := sha256.Sum256([]byte(cookie.Value))
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		s.logger.Error("begin guest claim", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível vincular o progresso convidado")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err := tx.Exec(r.Context(), `SELECT id FROM users WHERE id=$1 FOR UPDATE`, current.ID); err != nil {
		s.logger.Error("lock account for guest claim", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível vincular o progresso convidado")
		return
	}
	var state json.RawMessage
	err = tx.QueryRow(r.Context(), `SELECT state FROM guest_saves WHERE token_hash=$1 AND expires_at>now() FOR UPDATE`, hash[:]).Scan(&state)
	claimed := false
	if err == nil {
		cmd, insertErr := tx.Exec(r.Context(), `INSERT INTO game_saves(user_id,state,revision)
			VALUES ($1,$2::jsonb - 'tasks' - 'litter' - 'kittens',1) ON CONFLICT (user_id) DO NOTHING`, current.ID, string(state))
		if insertErr != nil {
			s.logger.Error("copy guest save to account", "user_id", current.ID, "error", insertErr)
			writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível vincular o progresso convidado")
			return
		}
		claimed = cmd.RowsAffected() == 1
		if !claimed {
			guest, _ := decodeStateMap(state)
			if _, ok := guest["christmas2026"]; ok {
				var raw json.RawMessage
				if err := tx.QueryRow(r.Context(), "SELECT state FROM game_saves WHERE user_id=$1 FOR UPDATE", current.ID).Scan(&raw); err != nil {
					writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível consultar o álbum")
					return
				}
				account, err := decodeStateMap(raw)
				if err != nil {
					writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível abrir o álbum")
					return
				}
				if mergeGuestPaintings(account, guest) {
					event, _ := json.Marshal(account["christmas2026"])
					if _, err := tx.Exec(r.Context(), "UPDATE game_saves SET state=jsonb_set(state,'{christmas2026}',$2::jsonb), revision=revision+1, updated_at=now() WHERE user_id=$1", current.ID, string(event)); err != nil {
						writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível guardar as pinturas")
						return
					}
				}
			}
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM guest_saves WHERE token_hash=$1`, hash[:]); err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível vincular o progresso convidado")
			return
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		s.logger.Error("read guest save for claim", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível vincular o progresso convidado")
		return
	}
	if err == nil {
		if _, err := tx.Exec(r.Context(), `UPDATE users SET legacy_import_allowed=FALSE WHERE id=$1`, current.ID); err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível vincular o progresso convidado")
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		s.logger.Error("commit guest claim", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível vincular o progresso convidado")
		return
	}
	clearGuestCookie(w, s.cfg)
	writeJSON(w, http.StatusOK, map[string]bool{"claimed": claimed})
}

func setGuestCookie(w http.ResponseWriter, token string, cfg Config) {
	http.SetCookie(w, &http.Cookie{Name: guestCookieName, Value: token, Path: "/", Expires: time.Now().Add(guestSessionTTL), MaxAge: int(guestSessionTTL.Seconds()), HttpOnly: true, Secure: cfg.CookieSecure, SameSite: cfg.CookieSameSite})
}

func clearGuestCookie(w http.ResponseWriter, cfg Config) {
	http.SetCookie(w, &http.Cookie{Name: guestCookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: cfg.CookieSecure, SameSite: cfg.CookieSameSite})
}
