package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

var accountCodePattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type socialVisit struct {
	ID          int64  `json:"id"`
	VisitorName string `json:"visitorName"`
	CatID       string `json:"catId"`
	CreatedAt   string `json:"createdAt"`
}

func (s *Server) socialHouse(w http.ResponseWriter, r *http.Request, current user) {
	id := r.PathValue("id")
	if !accountCodePattern.MatchString(id) || strings.EqualFold(id, current.ID) {
		writeError(w, http.StatusBadRequest, "invalid_house_code", "Código de casa inválido")
		return
	}
	var ownerID, displayName string
	var raw json.RawMessage
	err := s.db.QueryRow(r.Context(), `SELECT u.id::text,u.display_name,g.state
		FROM users u JOIN game_saves g ON g.user_id=u.id WHERE u.id=$1`, id).
		Scan(&ownerID, &displayName, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "house_not_found", "Não encontramos uma casa salva com esse código")
		return
	}
	if err != nil {
		s.logger.Error("read social house", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "social_error", "Não foi possível abrir esta casa")
		return
	}
	state, err := decodeStateMap(raw)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "social_error", "Não foi possível abrir esta casa")
		return
	}
	// Only send fields needed to draw the home and its cats.
	public := map[string]any{"version": state["version"], "processedAt": state["processedAt"], "cycle": state["cycle"],
		"owned": state["owned"], "layout": state["layout"], "property": state["property"], "otherHomes": state["otherHomes"],
		"residents": state["residents"], "visitors": []any{}, "lureProgress": map[string]any{}, "attributes": state["attributes"],
		"affection": state["affection"], "wellbeing": state["wellbeing"], "customNames": state["customNames"],
		"customLooks": state["customLooks"], "album": map[string]any{"home": state["processedAt"]}, "lastCare": map[string]any{},
		"coins": 0, "recap": nil, "cafe": map[string]any{"level": 0, "open": false, "crew": map[string]any{}, "menu": []any{}, "orders": []any{}, "orderSerial": 0, "lastGuestAt": 0}, "litters": []any{}}
	var alreadySent bool
	err = s.db.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM social_snacks
		WHERE owner_id=$1 AND visitor_id=$2 AND visit_day=CURRENT_DATE)`, ownerID, current.ID).Scan(&alreadySent)
	if err != nil {
		s.logger.Error("check social snack", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "social_error", "Não foi possível abrir esta casa")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"owner": map[string]string{"id": ownerID, "displayName": displayName},
		"state": public, "canSnack": !alreadySent})
}

func (s *Server) socialSnack(w http.ResponseWriter, r *http.Request, current user) {
	id := r.PathValue("id")
	if !accountCodePattern.MatchString(id) || strings.EqualFold(id, current.ID) {
		writeError(w, http.StatusBadRequest, "invalid_house_code", "Código de casa inválido")
		return
	}
	var input struct {
		CatID string `json:"catId"`
	}
	if err := decodeJSON(w, r, 2*1024, &input); err != nil || !validCatID(input.CatID) {
		writeError(w, http.StatusBadRequest, "invalid_cat", "Escolha um gato da casa")
		return
	}
	var raw json.RawMessage
	err := s.db.QueryRow(r.Context(), `SELECT state FROM game_saves WHERE user_id=$1`, id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "house_not_found", "Não encontramos uma casa salva com esse código")
		return
	}
	if err != nil {
		s.logger.Error("read house for social snack", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "social_error", "Não foi possível deixar o petisco")
		return
	}
	state, err := decodeStateMap(raw)
	if err != nil || !includes(stringsValue(state, "residents"), input.CatID) {
		writeError(w, http.StatusBadRequest, "cat_not_in_house", "Esse gato não mora nesta casa")
		return
	}
	var visit socialVisit
	err = s.db.QueryRow(r.Context(), `INSERT INTO social_snacks(owner_id,visitor_id,visitor_name,cat_id)
		VALUES($1,$2,$3,$4) RETURNING id,visitor_name,cat_id,to_char(created_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		id, current.ID, current.DisplayName, input.CatID).
		Scan(&visit.ID, &visit.VisitorName, &visit.CatID, &visit.CreatedAt)
	if isUniqueViolation(err) {
		writeError(w, http.StatusConflict, "snack_already_sent", "Você já deixou um petisco para esta casa hoje")
		return
	}
	if err != nil {
		s.logger.Error("leave social snack", "user_id", current.ID, "owner_id", id, "error", err)
		writeError(w, http.StatusInternalServerError, "social_error", "Não foi possível deixar o petisco")
		return
	}
	writeJSON(w, http.StatusCreated, visit)
}

func validCatID(id string) bool {
	switch id {
	case "canela", "nina", "bento", "eclipse", "nuvem", "pingo", "moka", "salem":
		return true
	default:
		return false
	}
}

func (s *Server) socialInbox(w http.ResponseWriter, r *http.Request, current user) {
	rows, err := s.db.Query(r.Context(), `SELECT id,visitor_name,cat_id,to_char(created_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"')
		FROM social_snacks WHERE owner_id=$1 ORDER BY created_at DESC LIMIT 30`, current.ID)
	if err != nil {
		s.logger.Error("read social visits", "user_id", current.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "social_error", "Não foi possível carregar as visitas")
		return
	}
	defer rows.Close()
	visits := make([]socialVisit, 0, 10)
	for rows.Next() {
		var visit socialVisit
		if err := rows.Scan(&visit.ID, &visit.VisitorName, &visit.CatID, &visit.CreatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, "social_error", "Não foi possível carregar as visitas")
			return
		}
		visits = append(visits, visit)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "social_error", "Não foi possível carregar as visitas")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"visits": visits})
}
