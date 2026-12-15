package httpapi

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	taskCapMillis      = int64(8 * time.Hour / time.Millisecond)
	taskIntervalMillis = int64(10 * time.Minute / time.Millisecond)
)

type taskRequest struct {
	Action string  `json:"action"`
	Cat    string  `json:"cat"`
	Kind   *string `json:"kind"`
}

type savedTask struct {
	Kind        string  `json:"kind"`
	StartedAt   int64   `json:"startedAt"`
	CollectedAt int64   `json:"collectedAt"`
	BankedCoins float64 `json:"bankedCoins,omitempty"`
}

type taskUpdateResult struct {
	Tasks        map[string]savedTask `json:"tasks"`
	CoinsAwarded float64              `json:"coinsAwarded"`
	Revision     int64                `json:"revision"`
	UpdatedAt    time.Time            `json:"updatedAt"`
}

func (s *Server) updateTask(w http.ResponseWriter, r *http.Request, current user) {
	var input taskRequest
	if err := decodeJSON(w, r, 4*1024, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Formato da tarefa inválido")
		return
	}
	if input.Action != "assign" && input.Action != "collect" {
		writeError(w, http.StatusBadRequest, "invalid_task_action", "Ação de tarefa inválida")
		return
	}
	if input.Cat != "canela" && input.Cat != "nina" && input.Cat != "bento" && input.Cat != "eclipse" && input.Cat != "nuvem" && input.Cat != "pingo" {
		writeError(w, http.StatusBadRequest, "invalid_cat", "Gato inválido")
		return
	}
	if input.Action == "assign" && input.Kind != nil && *input.Kind != "garden" && *input.Kind != "search" && *input.Kind != "welcome" {
		writeError(w, http.StatusBadRequest, "invalid_task_kind", "Atividade inválida")
		return
	}

	tx, err := s.db.Begin(r.Context())
	if err != nil {
		s.logger.Error("begin task update", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível registrar a tarefa")
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var stateJSON []byte
	var revision int64
	var updatedAt time.Time
	err = tx.QueryRow(r.Context(), `SELECT state,revision,updated_at FROM game_saves WHERE user_id=$1 FOR UPDATE`, current.ID).
		Scan(&stateJSON, &revision, &updatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "save_not_found", "Salve o progresso antes de enviar um gato")
			return
		}
		s.logger.Error("read save for task", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível carregar o progresso")
		return
	}
	state := make(map[string]json.RawMessage)
	if err := json.Unmarshal(stateJSON, &state); err != nil {
		writeError(w, http.StatusInternalServerError, "invalid_saved_game", "O progresso salvo está inválido")
		return
	}
	var residents []string
	if err := json.Unmarshal(state["residents"], &residents); err != nil || !contains(residents, input.Cat) {
		writeError(w, http.StatusBadRequest, "cat_not_resident", "Esse gato não mora na casa")
		return
	}
	var tasks map[string]savedTask
	if raw := state["tasks"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &tasks); err != nil {
			writeError(w, http.StatusInternalServerError, "invalid_saved_tasks", "As tarefas salvas estão inválidas")
			return
		}
	}
	if tasks == nil {
		tasks = make(map[string]savedTask)
	}
	now := time.Now().UnixMilli()
	currentTask, assigned := tasks[input.Cat]
	coinsAwarded := float64(0)
	changed := false
	switch {
	case input.Action == "collect":
		if assigned {
			coinsAwarded = earnedTaskCoins(state, input.Cat, currentTask, now)
			if coinsAwarded >= 1 {
				currentTask.CollectedAt = now
				currentTask.BankedCoins = 0
				tasks[input.Cat] = currentTask
				changed = true
			}
		}
	case input.Kind == nil: // Stop the task and collect its earned coins.
		if assigned {
			coinsAwarded = earnedTaskCoins(state, input.Cat, currentTask, now)
			delete(tasks, input.Cat)
			changed = true
		}
	case assigned && currentTask.Kind == *input.Kind:
		// Selecting the current activity is a no-op.
	default:
		banked := float64(0)
		if assigned {
			banked = earnedTaskCoins(state, input.Cat, currentTask, now)
		}
		tasks[input.Cat] = savedTask{Kind: *input.Kind, StartedAt: now, CollectedAt: now, BankedCoins: banked}
		changed = true
	}

	if changed {
		var coins float64
		if err := json.Unmarshal(state["coins"], &coins); err != nil || math.IsNaN(coins) || math.IsInf(coins, 0) || coins < 0 {
			writeError(w, http.StatusInternalServerError, "invalid_saved_game", "O saldo salvo está inválido")
			return
		}
		coins += coinsAwarded
		state["coins"], _ = json.Marshal(coins)
		state["tasks"], _ = json.Marshal(tasks)
		updatedState, err := json.Marshal(state)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "invalid_saved_game", "Não foi possível atualizar o progresso")
			return
		}
		err = tx.QueryRow(r.Context(), `UPDATE game_saves SET state=$2::jsonb,revision=revision+1,updated_at=now()
			WHERE user_id=$1 RETURNING revision,updated_at`, current.ID, string(updatedState)).Scan(&revision, &updatedAt)
		if err != nil {
			s.logger.Error("write game task", "user_id", current.ID, "error", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível registrar a tarefa")
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		s.logger.Error("commit game task", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível registrar a tarefa")
		return
	}
	writeJSON(w, http.StatusOK, taskUpdateResult{Tasks: tasks, CoinsAwarded: coinsAwarded, Revision: revision, UpdatedAt: updatedAt})
}

func contains(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func earnedTaskCoins(state map[string]json.RawMessage, cat string, task savedTask, now int64) float64 {
	var attributes map[string]float64
	_ = json.Unmarshal(state["attributes"], &attributes)
	points := attributes[cat]
	if points == 0 {
		points = 1
	}
	level := 1
	for _, threshold := range []float64{15, 45, 95, 165} {
		if points >= threshold {
			level++
		}
	}
	geneValues := map[string]map[string]float64{
		"canela":  {"garden": .92, "search": .55, "welcome": .54},
		"nina":    {"garden": .46, "search": .88, "welcome": .48},
		"bento":   {"garden": .80, "search": .72, "welcome": .67},
		"eclipse": {"garden": .66, "search": .96, "welcome": .38},
		"nuvem":   {"garden": .34, "search": .43, "welcome": .62},
		"pingo":   {"garden": .74, "search": .70, "welcome": .91},
		"moka":    {"garden": .94, "search": .82, "welcome": .57},
		"salem":   {"garden": .55, "search": .72, "welcome": .88},
	}
	rarityBonus := map[string]int{"canela": 0, "nina": 0, "bento": 1, "eclipse": 2, "nuvem": 2, "pingo": 3, "moka": 2, "salem": 1}[cat]
	levelBonus := max(0, level-1) * 2
	rate := 4 + math.Round(geneValues[cat][task.Kind]*4) + float64(levelBonus/2+rarityBonus)
	elapsed := min(taskCapMillis, max(int64(0), now-task.CollectedAt))
	return task.BankedCoins + math.Floor(float64(elapsed)/float64(taskIntervalMillis)*rate/6)
}
