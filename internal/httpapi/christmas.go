package httpapi

import (
	"errors"
	"time"
)

var christmasGoals = []string{"arrival", "bell", "cookies", "gift", "sleigh", "music", "family"}
var christmasSongs = []string{"carol", "deck", "jingle", "silent", "wish"}

// Use the server clock and the local UTC offset used by the village.
// Never accept an event date or a completion timestamp from the client.
func christmasOpen(now time.Time, action map[string]any) bool {
	offset, ok := action["utcOffset"].(float64)
	if !ok || offset < -720 || offset > 840 || offset != float64(int(offset)) {
		return false
	}
	y, m, d := now.UTC().Add(time.Duration(offset) * time.Minute).Date()
	return y == 2026 && m == time.December && d >= 23 && d <= 25
}

func unlockChristmas(state map[string]any, goal string, now time.Time) {
	earned := mapValue(mapValue(state, "christmas2026"), "earned")
	if _, ok := earned[goal]; !ok {
		earned[goal] = now.UnixMilli()
	}
	for _, id := range christmasGoals {
		if _, ok := earned[id]; !ok {
			return
		}
	}
	if _, ok := earned["star"]; !ok {
		earned["star"] = now.UnixMilli()
	}
}

func christmasPet(state, action map[string]any, now time.Time) {
	if !christmasOpen(now, action) {
		return
	}
	cat, _ := action["cat"].(string)
	pets := mapValue(mapValue(state, "christmas2026"), "pets")
	pets[cat] = true
	for _, id := range stringsValue(state, "residents") {
		if pets[id] != true {
			return
		}
	}
	unlockChristmas(state, "family", now)
}

func christmasAction(state, action map[string]any, now time.Time) error {
	denied := errors.New("action_not_allowed")
	if !christmasOpen(now, action) {
		return denied
	}
	event, _ := action["event"].(string)
	switch event {
	case "arrival":
	case "bell", "cookies", "gift", "sleigh":
		cat, _ := action["cat"].(string)
		if !includes(stringsValue(state, "residents"), cat) {
			return denied
		}
	case "music":
		song, _ := action["song"].(string)
		if !includes(christmasSongs, song) {
			return denied
		}
		songs := mapValue(mapValue(state, "christmas2026"), "songs")
		songs[song] = true
		for _, id := range christmasSongs {
			if songs[id] != true {
				return nil
			}
		}
	default:
		return denied
	}
	unlockChristmas(state, event, now)
	return nil
}

// A returning player's permanent house wins on sign-in, but a painting
// already earned while visiting as a guest must not disappear.
func mergeGuestPaintings(account, guest map[string]any) bool {
	event, _ := guest["christmas2026"].(map[string]any)
	earned, _ := event["earned"].(map[string]any)
	changed := false
	for _, id := range append(christmasGoals, "star") {
		date := numberValue(earned, id)
		if date <= 0 {
			continue
		}
		target := mapValue(mapValue(account, "christmas2026"), "earned")
		if _, ok := target[id]; !ok {
			target[id] = date
			changed = true
		}
	}
	return changed
}
