package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

type dotsRoom struct {
	Code            string `json:"code"`
	Host            string `json:"host"`
	Guest           string `json:"guest"`
	Horizontal      []bool `json:"horizontal"`
	Vertical        []bool `json:"vertical"`
	HorizontalOwner []int  `json:"horizontalOwner"`
	VerticalOwner   []int  `json:"verticalOwner"`
	Boxes           []int  `json:"boxes"`
	Turn            int    `json:"turn"`
	Status          string `json:"status"`
	Player          int    `json:"player"`
}

func readDotsRoom(tx interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, ctx context.Context, code string, player user, lock bool) (dotsRoom, error) {
	var room dotsRoom
	var hostID, guestID string
	var horizontal, vertical, horizontalOwner, verticalOwner, boxes []byte
	suffix := ""
	if lock {
		suffix = " FOR UPDATE"
	}
	err := tx.QueryRow(ctx, `SELECT code,host_id::text,COALESCE(guest_id::text,''),host_name,guest_name,horizontal,vertical,horizontal_owner,vertical_owner,boxes,turn,status FROM dots_rooms WHERE code=$1`+suffix, code).
		Scan(&room.Code, &hostID, &guestID, &room.Host, &room.Guest, &horizontal, &vertical, &horizontalOwner, &verticalOwner, &boxes, &room.Turn, &room.Status)
	if err != nil {
		return room, err
	}
	if player.ID == hostID {
		room.Player = 0
	} else if player.ID == guestID && guestID != "" {
		room.Player = 1
	} else {
		return room, errors.New("not a player")
	}
	_ = json.Unmarshal(horizontal, &room.Horizontal)
	_ = json.Unmarshal(vertical, &room.Vertical)
	_ = json.Unmarshal(horizontalOwner, &room.HorizontalOwner)
	_ = json.Unmarshal(verticalOwner, &room.VerticalOwner)
	_ = json.Unmarshal(boxes, &room.Boxes)
	return room, nil
}

func (s *Server) createDotsRoom(w http.ResponseWriter, r *http.Request, current user) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	for tries := 0; tries < 5; tries++ {
		var entropy [6]byte
		if _, err := rand.Read(entropy[:]); err != nil {
			writeError(w, http.StatusInternalServerError, "room_create_failed", "Não foi possível criar a sala")
			return
		}
		code := make([]byte, len(entropy))
		for i := range code {
			code[i] = alphabet[entropy[i]&31]
		}
		_, err := s.db.Exec(r.Context(), `INSERT INTO dots_rooms(code,host_id,host_name) VALUES($1,$2,$3)`, string(code), current.ID, current.DisplayName)
		if err == nil {
			room, _ := readDotsRoom(s.db, r.Context(), string(code), current, false)
			writeJSON(w, http.StatusCreated, room)
			return
		}
	}
	writeError(w, http.StatusInternalServerError, "room_create_failed", "Não foi possível criar a sala")
}

func (s *Server) joinDotsRoom(w http.ResponseWriter, r *http.Request, current user) {
	code := strings.ToUpper(strings.TrimSpace(r.PathValue("code")))
	if len(code) != 6 {
		writeError(w, http.StatusBadRequest, "invalid_code", "Código de sala inválido")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "internal_error", "Não foi possível entrar na sala")
		return
	}
	defer tx.Rollback(r.Context())
	var hostID, guestID string
	err = tx.QueryRow(r.Context(), `SELECT host_id::text,COALESCE(guest_id::text,'') FROM dots_rooms WHERE code=$1 FOR UPDATE`, code).Scan(&hostID, &guestID)
	if err != nil {
		writeError(w, 404, "room_not_found", "Sala não encontrada")
		return
	}
	if hostID == current.ID {
	} else if guestID == current.ID {
	} else if guestID != "" {
		writeError(w, 409, "room_full", "Esta sala já tem dois jogadores")
		return
	} else {
		_, err = tx.Exec(r.Context(), `UPDATE dots_rooms SET guest_id=$2,guest_name=$3,status='playing',updated_at=now() WHERE code=$1`, code, current.ID, current.DisplayName)
		if err != nil {
			writeError(w, 500, "internal_error", "Não foi possível entrar na sala")
			return
		}
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "internal_error", "Não foi possível entrar na sala")
		return
	}
	room, err := readDotsRoom(s.db, r.Context(), code, current, false)
	if err != nil {
		writeError(w, 403, "not_a_player", "Você não participa desta sala")
		return
	}
	writeJSON(w, 200, room)
}

func (s *Server) getDotsRoom(w http.ResponseWriter, r *http.Request, current user) {
	room, err := readDotsRoom(s.db, r.Context(), strings.ToUpper(r.PathValue("code")), current, false)
	if err != nil {
		writeError(w, 404, "room_not_found", "Sala não encontrada ou você não participa dela")
		return
	}
	writeJSON(w, 200, room)
}

func (s *Server) moveDotsRoom(w http.ResponseWriter, r *http.Request, current user) {
	var input struct {
		Orientation string `json:"orientation"`
		Index       int    `json:"index"`
	}
	if err := decodeJSON(w, r, 1024, &input); err != nil || (input.Orientation != "horizontal" && input.Orientation != "vertical") {
		writeError(w, 400, "invalid_move", "Jogada inválida")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "internal_error", "Não foi possível registrar a jogada")
		return
	}
	defer tx.Rollback(r.Context())
	room, err := readDotsRoom(tx, r.Context(), strings.ToUpper(r.PathValue("code")), current, true)
	if err != nil {
		writeError(w, 404, "room_not_found", "Sala não encontrada")
		return
	}
	if room.Status != "playing" || room.Player != room.Turn {
		writeError(w, 409, "not_your_turn", "Aguarde sua vez")
		return
	}
	edges := &room.Horizontal
	max := 12
	if input.Orientation == "vertical" {
		edges = &room.Vertical
	}
	if input.Index < 0 || input.Index >= max || (*edges)[input.Index] {
		writeError(w, 409, "edge_taken", "Essa linha já foi desenhada")
		return
	}
	(*edges)[input.Index] = true
	edgeOwners := &room.HorizontalOwner
	if input.Orientation == "vertical" {
		edgeOwners = &room.VerticalOwner
	}
	(*edgeOwners)[input.Index] = room.Player
	completed := false
	for box := 0; box < 9; box++ {
		if room.Boxes[box] != -1 {
			continue
		}
		x, y := box%3, box/3
		top := y*4 + x
		bottom := (y+1)*4 + x
		left := y*3 + x
		right := y*3 + x + 1
		if room.Horizontal[top] && room.Horizontal[bottom] && room.Vertical[left] && room.Vertical[right] {
			room.Boxes[box] = room.Player
			completed = true
		}
	}
	if !completed {
		room.Turn = 1 - room.Turn
	}
	remaining := false
	for _, owner := range room.Boxes {
		if owner < 0 {
			remaining = true
			break
		}
	}
	if !remaining {
		room.Status = "finished"
	}
	h, _ := json.Marshal(room.Horizontal)
	v, _ := json.Marshal(room.Vertical)
	ho, _ := json.Marshal(room.HorizontalOwner)
	vo, _ := json.Marshal(room.VerticalOwner)
	b, _ := json.Marshal(room.Boxes)
	_, err = tx.Exec(r.Context(), `UPDATE dots_rooms SET horizontal=$2::jsonb,vertical=$3::jsonb,horizontal_owner=$4::jsonb,vertical_owner=$5::jsonb,boxes=$6::jsonb,turn=$7,status=$8,updated_at=now() WHERE code=$1`, room.Code, string(h), string(v), string(ho), string(vo), string(b), room.Turn, room.Status)
	if err != nil {
		writeError(w, 500, "internal_error", "Não foi possível registrar a jogada")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "internal_error", "Não foi possível registrar a jogada")
		return
	}
	writeJSON(w, 200, room)
}
