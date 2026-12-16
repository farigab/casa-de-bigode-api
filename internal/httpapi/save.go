package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"
)

const maxGameSaveBytes = 1024 * 1024

type saveRequest struct {
	State    json.RawMessage `json:"state"`
	Revision *int64          `json:"revision"`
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
	writeError(w, http.StatusGone, "snapshot_writes_disabled", "O progresso agora é atualizado por ações do jogo")
}

type gameCommandRequest struct {
	Revision  int64           `json:"revision"`
	Action    json.RawMessage `json:"action,omitempty"`
	Returning bool            `json:"returning,omitempty"`
}

type gameCommandResponse struct {
	State       json.RawMessage `json:"state"`
	Revision    int64           `json:"revision"`
	UpdatedAt   time.Time       `json:"updatedAt"`
	BeforeState json.RawMessage `json:"beforeState,omitempty"`
}

func (s *Server) gameAction(w http.ResponseWriter, r *http.Request, current user) {
	var input gameCommandRequest
	if err := decodeJSON(w, r, 16*1024, &input); err != nil || input.Revision < 1 || len(input.Action) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_action", "Ação ou revisão inválida")
		return
	}
	s.mutateGameSave(w, r, current, input.Revision, func(state json.RawMessage) (json.RawMessage, json.RawMessage, bool, error) {
		return validateAndApplyAction(state, input.Action, time.Now())
	})
}

func (s *Server) advanceGame(w http.ResponseWriter, r *http.Request, current user) {
	var input gameCommandRequest
	if err := decodeJSON(w, r, 4*1024, &input); err != nil || input.Revision < 1 {
		writeError(w, http.StatusBadRequest, "revision_required", "A revisão atual do progresso é obrigatória")
		return
	}
	s.mutateGameSave(w, r, current, input.Revision, func(state json.RawMessage) (json.RawMessage, json.RawMessage, bool, error) {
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

func (s *Server) mutateGameSave(w http.ResponseWriter, r *http.Request, current user, expectedRevision int64,
	mutate func(json.RawMessage) (json.RawMessage, json.RawMessage, bool, error)) {
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		s.logger.Error("begin game command", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível atualizar o progresso")
		return
	}
	defer tx.Rollback(r.Context())
	var state json.RawMessage
	var revision int64
	if err := tx.QueryRow(r.Context(), `SELECT state,revision FROM game_saves WHERE user_id=$1 FOR UPDATE`, current.ID).Scan(&state, &revision); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "save_not_found", "Inicialize ou migre o progresso primeiro")
		} else {
			s.logger.Error("read save for game command", "user_id", current.ID, "error", err)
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
		err = tx.QueryRow(r.Context(), `UPDATE game_saves SET state=$2::jsonb - 'tasks' - 'litter' - 'kittens',revision=revision+1,updated_at=now()
			WHERE user_id=$1 RETURNING state,revision,updated_at`, current.ID, string(next)).Scan(&saved.State, &saved.Revision, &saved.UpdatedAt)
	} else {
		err = tx.QueryRow(r.Context(), `SELECT state,revision,updated_at FROM game_saves WHERE user_id=$1`, current.ID).Scan(&saved.State, &saved.Revision, &saved.UpdatedAt)
	}
	if err != nil {
		s.logger.Error("save game command", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível atualizar o progresso")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		s.logger.Error("commit game command", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível atualizar o progresso")
		return
	}
	writeJSON(w, http.StatusOK, gameCommandResponse{State: saved.State, Revision: saved.Revision, UpdatedAt: saved.UpdatedAt, BeforeState: before})
}

func (s *Server) upgradeSave(w http.ResponseWriter, r *http.Request, current user) {
	var input saveRequest
	if err := decodeJSON(w, r, maxGameSaveBytes+8*1024, &input); err != nil || input.Revision == nil || *input.Revision < 1 || len(input.State) == 0 || len(input.State) > maxGameSaveBytes || !validSaveState(input.State) {
		writeError(w, http.StatusBadRequest, "invalid_save", "O save antigo não pôde ser atualizado")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível atualizar o save")
		return
	}
	defer tx.Rollback(r.Context())
	var currentState json.RawMessage
	var revision int64
	if err := tx.QueryRow(r.Context(), `SELECT state,revision FROM game_saves WHERE user_id=$1 FOR UPDATE`, current.ID).Scan(&currentState, &revision); err != nil {
		writeError(w, http.StatusNotFound, "save_not_found", "Progresso não encontrado")
		return
	}
	if revision != *input.Revision {
		writeError(w, http.StatusConflict, "save_conflict", "O progresso mudou em outra sessão")
		return
	}
	var old struct {
		Version     int     `json:"version"`
		Coins       float64 `json:"coins"`
		Cycle       int64   `json:"cycle"`
		ProcessedAt float64 `json:"processedAt"`
	}
	var upgraded struct {
		Version     int     `json:"version"`
		Coins       float64 `json:"coins"`
		Cycle       int64   `json:"cycle"`
		ProcessedAt float64 `json:"processedAt"`
	}
	if json.Unmarshal(currentState, &old) != nil || json.Unmarshal(input.State, &upgraded) != nil || old.Version != 10 || upgraded.Version != 11 || old.Coins != upgraded.Coins || old.Cycle != upgraded.Cycle || old.ProcessedAt != upgraded.ProcessedAt || !validVersion10Upgrade(currentState, input.State) {
		writeError(w, http.StatusConflict, "invalid_upgrade", "A atualização do save alterou dados do progresso")
		return
	}
	var saved gameSave
	if err := tx.QueryRow(r.Context(), `UPDATE game_saves SET state=$2::jsonb - 'tasks' - 'litter' - 'kittens',revision=revision+1,updated_at=now() WHERE user_id=$1 RETURNING state,revision,updated_at`, current.ID, string(input.State)).Scan(&saved.State, &saved.Revision, &saved.UpdatedAt); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível atualizar o save")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível atualizar o save")
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func validVersion10Upgrade(oldRaw, nextRaw json.RawMessage) bool {
	old, err := decodeStateMap(oldRaw)
	if err != nil {
		return false
	}
	next, err := decodeStateMap(nextRaw)
	if err != nil {
		return false
	}
	allowedNew := map[string]bool{"version": true, "wellbeing": true, "cafe": true, "litters": true}
	for key, value := range old {
		switch key {
		case "version", "tasks", "litter", "kittens", "wellbeing", "cafe":
			continue
		case "residents":
			oldResidents, _ := value.([]any)
			newResidents, _ := next[key].([]any)
			filtered := make([]any, 0, len(oldResidents))
			for _, resident := range oldResidents {
				if residentName, ok := resident.(string); ok && includes(allCats, residentName) {
					filtered = append(filtered, resident)
				}
			}
			if !reflect.DeepEqual(filtered, newResidents) {
				return false
			}
		default:
			if !reflect.DeepEqual(value, next[key]) {
				return false
			}
		}
	}
	for key := range next {
		if _, existed := old[key]; !existed && !allowedNew[key] {
			return false
		}
	}
	residents := stringsValue(next, "residents")
	oldWellbeing, _ := old["wellbeing"].(map[string]any)
	nextWellbeing, _ := next["wellbeing"].(map[string]any)
	expectedWellbeing := map[string]any{}
	for _, cat := range residents {
		oldStatus, _ := oldWellbeing[cat].(map[string]any)
		mood, okMood := oldStatus["mood"].(float64)
		energy, okEnergy := oldStatus["energy"].(float64)
		if !okMood || math.IsNaN(mood) || math.IsInf(mood, 0) {
			mood = 72
		}
		if !okEnergy || math.IsNaN(energy) || math.IsInf(energy, 0) {
			energy = 84
		}
		expectedWellbeing[cat] = map[string]any{"mood": math.Max(0, math.Min(100, math.Round(mood))), "energy": math.Max(0, math.Min(100, math.Round(energy)))}
	}
	if !reflect.DeepEqual(expectedWellbeing, nextWellbeing) {
		return false
	}
	oldCafe, _ := old["cafe"].(map[string]any)
	nextCafe, _ := next["cafe"].(map[string]any)
	if oldCafe == nil || nextCafe == nil {
		return false
	}
	for key, defaultValue := range map[string]any{"level": float64(0), "open": false, "crew": map[string]any{}, "menu": defaultCafeMenuServer(), "orders": []any{}, "orderSerial": float64(0), "lastGuestAt": numberValue(old, "processedAt")} {
		oldValue, exists := oldCafe[key]
		if !exists {
			oldValue = defaultValue
		}
		if key == "crew" {
			crew, _ := oldValue.(map[string]any)
			filtered := map[string]any{}
			for role, cat := range crew {
				if name, ok := cat.(string); ok && includes(allCats, name) {
					filtered[role] = cat
				}
			}
			oldValue = filtered
		}
		if !reflect.DeepEqual(oldValue, nextCafe[key]) {
			return false
		}
	}
	return true
}

func defaultCafeMenuServer() []any {
	return []any{map[string]any{"id": "latte", "enabled": true, "price": float64(14)}, map[string]any{"id": "tea", "enabled": true, "price": float64(10)}, map[string]any{"id": "cake", "enabled": true, "price": float64(16)}, map[string]any{"id": "fish-cookie", "enabled": true, "price": float64(12)}}
}

func (s *Server) initializeSave(w http.ResponseWriter, r *http.Request, current user) {
	s.createInitialSave(w, r, current, newGameSave(time.Now()), false)
}

func (s *Server) migrateSave(w http.ResponseWriter, r *http.Request, current user) {
	var input saveRequest
	if err := decodeJSON(w, r, maxGameSaveBytes+8*1024, &input); err != nil || len(input.State) == 0 || len(input.State) > maxGameSaveBytes || !validSaveState(input.State) {
		writeError(w, http.StatusBadRequest, "invalid_save", "O progresso local não pôde ser importado")
		return
	}
	s.createInitialSave(w, r, current, input.State, true)
}

func (s *Server) createInitialSave(w http.ResponseWriter, r *http.Request, current user, state json.RawMessage, legacy bool) {
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		s.logger.Error("begin initial game save", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível criar o progresso")
		return
	}
	defer tx.Rollback(r.Context())
	var importAllowed bool
	err = tx.QueryRow(r.Context(), `SELECT legacy_import_allowed FROM users WHERE id=$1 FOR UPDATE`, current.ID).Scan(&importAllowed)
	if err != nil {
		s.logger.Error("read legacy import eligibility", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível criar o progresso")
		return
	}
	if legacy && !importAllowed {
		writeError(w, http.StatusForbidden, "legacy_import_closed", "Esta conta não pode importar um progresso local")
		return
	}
	var saved gameSave
	err = tx.QueryRow(r.Context(), `INSERT INTO game_saves(user_id,state,revision)
		VALUES ($1,$2::jsonb - 'tasks' - 'litter' - 'kittens',1) ON CONFLICT (user_id) DO NOTHING
		RETURNING state,revision,updated_at`, current.ID, string(state)).Scan(&saved.State, &saved.Revision, &saved.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusConflict, "save_conflict", "O progresso já foi criado em outra sessão. Carregue o progresso salvo.")
		return
	}
	if err != nil {
		s.logger.Error("insert initial game save", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível criar o progresso")
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE users SET legacy_import_allowed=FALSE WHERE id=$1`, current.ID); err != nil {
		s.logger.Error("close legacy import", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível criar o progresso")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		s.logger.Error("commit initial game save", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível criar o progresso")
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func validSaveState(raw json.RawMessage) bool {
	var state struct {
		Version     *int     `json:"version"`
		Coins       *float64 `json:"coins"`
		ProcessedAt *float64 `json:"processedAt"`
		Cycle       *int64   `json:"cycle"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&state); err != nil {
		return false
	}
	return state.Version != nil && *state.Version == 11 && state.Coins != nil && !math.IsNaN(*state.Coins) &&
		!math.IsInf(*state.Coins, 0) && *state.Coins >= 0 && state.ProcessedAt != nil &&
		!math.IsNaN(*state.ProcessedAt) && !math.IsInf(*state.ProcessedAt, 0) && *state.ProcessedAt > 0 &&
		state.Cycle != nil && *state.Cycle >= 0
}

func newGameSave(now time.Time) json.RawMessage {
	state := map[string]any{
		"version": 11, "coins": 30, "processedAt": now.UnixMilli(), "cycle": 0,
		"owned": []string{"scratcher", "pillow"}, "layout": map[string]string{"back": "scratcher", "left": "pillow"},
		"attributes": map[string]float64{}, "affection": map[string]float64{}, "wellbeing": map[string]any{},
		"album": map[string]int64{"home": now.UnixMilli()}, "recap": nil, "residents": []string{}, "visitors": []string{},
		"lureProgress": map[string]int{}, "lastCare": map[string]float64{},
		"cafe": map[string]any{"level": 0, "open": false, "crew": map[string]any{},
			"menu":   []map[string]any{{"id": "latte", "enabled": true, "price": 14}, {"id": "tea", "enabled": true, "price": 10}, {"id": "cake", "enabled": true, "price": 16}, {"id": "fish-cookie", "enabled": true, "price": 12}},
			"orders": []any{}, "orderSerial": 0, "lastGuestAt": now.UnixMilli()},
		"customNames": map[string]string{}, "customLooks": map[string]string{}, "litters": []any{},
	}
	raw, _ := json.Marshal(state)
	return raw
}
