package httpapi

import (
	"errors"
	"strconv"
	"time"
)

var christmasGoals = []string{"arrival", "bell", "cookies", "gift", "sleigh", "music", "family"}
var christmasSongs = []string{"carol", "deck", "jingle", "silent", "wish"}

// Use the server clock and the local UTC offset used by the village.
// Never accept an event date or a completion timestamp from the client.
func holiday(now time.Time, action map[string]any) (string, int) {
	offset, ok := action["utcOffset"].(float64)
	if !ok || offset < -720 || offset > 840 || offset != float64(int(offset)) {
		return "", 0
	}
	y, m, d := now.UTC().Add(time.Duration(offset) * time.Minute).Date()
	if y >= 2026 && m == time.December {
		if d <= 25 {
			return "christmas", y
		}
		return "newYear", y + 1
	}
	if y >= 2027 && m == time.January && d == 1 {
		return "newYear", y
	}
	return "", 0
}

func christmasKeys(state map[string]any) []string {
	var keys []string
	for key := range state {
		if (len(key) == 13 && key[:9] == "christmas") || (len(key) == 11 && key[:7] == "newYear") {
			if year, err := strconv.Atoi(key[len(key)-4:]); err == nil && year >= 2026 {
				keys = append(keys, key)
			}
		}
	}
	return keys
}

func holidayGoals(key string) []string {
	if len(key) == 11 && key[:7] == "newYear" {
		return []string{"arrival", "bell", "cookies", "gift", "sleigh", "fountain", "family"}
	}
	return christmasGoals
}

func unlockChristmas(state map[string]any, goal string, now time.Time, key string) {
	earned := mapValue(mapValue(state, key), "earned")
	if _, ok := earned[goal]; !ok {
		earned[goal] = now.UnixMilli()
	}
	for _, id := range holidayGoals(key) {
		if _, ok := earned[id]; !ok {
			return
		}
	}
	if _, ok := earned["star"]; !ok {
		earned["star"] = now.UnixMilli()
	}
}

func christmasPet(state, action map[string]any, now time.Time) {
	kind, year := holiday(now, action)
	key := kind + strconv.Itoa(year)
	if kind == "" {
		return
	}
	cat, _ := action["cat"].(string)
	pets := mapValue(mapValue(state, key), "pets")
	pets[cat] = true
	for _, id := range stringsValue(state, "residents") {
		if pets[id] != true {
			return
		}
	}
	unlockChristmas(state, "family", now, key)
}

func christmasAction(state, action map[string]any, now time.Time) error {
	denied := errors.New("action_not_allowed")
	kind, year := holiday(now, action)
	key := kind + strconv.Itoa(year)
	legacy := action["type"] == "christmas-2026" && kind == "christmas" && year == 2026
	if kind == "" || (!legacy && (action["type"] != kind || action["year"] != float64(year))) {
		return denied
	}
	event, _ := action["event"].(string)
	switch event {
	case "arrival":
	case "bell", "cookies", "gift", "sleigh", "fountain":
		if event == "fountain" && kind != "newYear" {
			return denied
		}
		cat, _ := action["cat"].(string)
		if !includes(stringsValue(state, "residents"), cat) {
			return denied
		}
	case "music":
		song, _ := action["song"].(string)
		playlist := christmasSongs
		if kind == "newYear" {
			return denied
		}
		if !includes(playlist, song) {
			return denied
		}
		songs := mapValue(mapValue(state, key), "songs")
		songs[song] = true
		for _, id := range playlist {
			if songs[id] != true {
				return nil
			}
		}
	default:
		return denied
	}
	unlockChristmas(state, event, now, key)
	return nil
}

// A returning player's permanent house wins on sign-in, but a painting
// already earned while visiting as a guest must not disappear.
func mergeGuestPaintings(account, guest map[string]any) bool {
	changed := false
	for _, key := range christmasKeys(guest) {
		event, _ := guest[key].(map[string]any)
		earned, _ := event["earned"].(map[string]any)

		for _, id := range append(holidayGoals(key), "star") {
			date := numberValue(earned, id)
			if date <= 0 {
				continue
			}
			target := mapValue(mapValue(account, key), "earned")
			if _, ok := target[id]; !ok {
				target[id] = date
				changed = true
			}
		}
	}
	return changed
}
