package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

const maxGameSaveBytes = 1024 * 1024

type saveRequest struct {
	State            json.RawMessage `json:"state"`
	ExpectedRevision int64           `json:"expectedRevision"`
}

type gameSave struct {
	State     json.RawMessage `json:"state"`
	Revision  int64           `json:"revision"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

func (s *Server) getSave(w http.ResponseWriter, r *http.Request, current user) {
	var save gameSave
	err := s.db.QueryRow(r.Context(), `SELECT state,revision,updated_at FROM game_saves WHERE user_id=$1`, current.ID).
		Scan(&save.State, &save.Revision, &save.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "save_not_found", "Esta conta ainda não tem um progresso salvo")
			return
		}
		s.logger.Error("read game save", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível carregar o progresso")
		return
	}
	writeJSON(w, http.StatusOK, save)
}

func (s *Server) putSave(w http.ResponseWriter, r *http.Request, current user) {
	var input saveRequest
	if err := decodeJSON(w, r, maxGameSaveBytes+8*1024, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Formato do progresso inválido")
		return
	}
	if len(input.State) == 0 || len(input.State) > maxGameSaveBytes || input.ExpectedRevision < 0 {
		writeError(w, http.StatusBadRequest, "invalid_save", "Progresso inválido ou maior que 1 MB")
		return
	}
	var state struct {
		Version     *int     `json:"version"`
		Coins       *float64 `json:"coins"`
		ProcessedAt *float64 `json:"processedAt"`
		Cycle       *int64   `json:"cycle"`
	}
	decoder := json.NewDecoder(bytes.NewReader(input.State))
	if err := decoder.Decode(&state); err != nil || state.Version == nil || *state.Version != 8 || state.Coins == nil ||
		math.IsNaN(*state.Coins) || math.IsInf(*state.Coins, 0) || *state.Coins < 0 || state.ProcessedAt == nil ||
		math.IsNaN(*state.ProcessedAt) || math.IsInf(*state.ProcessedAt, 0) || *state.ProcessedAt <= 0 || state.Cycle == nil || *state.Cycle < 0 {
		writeError(w, http.StatusBadRequest, "invalid_save", "Versão ou valores do progresso são inválidos")
		return
	}
	var saved gameSave
	err := s.db.QueryRow(r.Context(), `INSERT INTO game_saves(user_id,state,revision)
		SELECT $1,jsonb_set($2::jsonb,'{tasks}','{}'::jsonb,true),1 WHERE $3=0
		ON CONFLICT (user_id) DO UPDATE SET state=jsonb_set(EXCLUDED.state,'{tasks}',COALESCE(game_saves.state->'tasks','{}'::jsonb),true),revision=game_saves.revision+1,updated_at=now()
		WHERE game_saves.revision=$3
		RETURNING state,revision,updated_at`, current.ID, string(input.State), input.ExpectedRevision).
		Scan(&saved.State, &saved.Revision, &saved.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusConflict, "save_conflict", "O progresso mudou em outra gravação. Sincronize novamente antes de salvar")
			return
		}
		s.logger.Error("write game save", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível salvar o progresso")
		return
	}
	writeJSON(w, http.StatusOK, saved)
}
