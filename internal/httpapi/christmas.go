package httpapi

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

var christmasGoals = []string{"arrival", "bell", "cookies", "gift", "sleigh", "music", "family"}
var christmasSongs = []string{"carol", "deck", "jingle", "silent", "wish"}
var fountainGoals = []string{"arrival", "bell", "cookies", "gift", "sleigh", "fountain", "family"}
var firstEdition = map[string]int{
	"christmas": 2026, "newYear": 2027, "carnaval": 2027,
	"pascoa": 2027, "junina": 2027, "halloween": 2027,
}

// Gregorian computus (Meeus/Jones/Butcher), as in christmasCats.ts.
// Return the day relative to March 1, so April 1 is March 32.
func easterInMarch(year int) int {
	century, cycle := year/100, year%19
	correction := (century - (century+8)/25 + 1) / 3
	moon := (19*cycle + century - century/4 - correction + 15) % 30
	week := (32 + 2*(century%4) + 2*(year%100/4) - moon - year%4) % 7
	exception := (cycle + 11*moon + 22*week) / 451
	return 22 + moon + week - 7*exception
}

// Use the server clock and the local UTC offset used by the village.
// Never accept an event date or a completion timestamp from the client.
func holiday(now time.Time, action map[string]any) (string, int) {
	offset, ok := action["utcOffset"].(float64)
	if !ok || offset < -720 || offset > 840 || offset != float64(int(offset)) {
		return "", 0
	}
	local := now.UTC().Add(time.Duration(offset) * time.Minute)
	y, m, d := local.Date()
	if y >= firstEdition["christmas"] && m == time.December {
		if d <= 25 {
			return "christmas", y
		}
		return "newYear", y + 1
	}
	switch {
	case y >= firstEdition["newYear"] && m == time.January && d == 1:
		return "newYear", y
	case m <= time.April:
		easter := time.Date(y, time.March, easterInMarch(y), 0, 0, 0, 0, time.UTC)
		days := easter.YearDay() - local.YearDay()
		if y >= firstEdition["carnaval"] && days >= 47 && days <= 51 {
			return "carnaval", y
		}
		if y >= firstEdition["pascoa"] && days >= 0 && days <= 7 {
			return "pascoa", y
		}
	case y >= firstEdition["junina"] && m == time.June && d <= 24:
		return "junina", y
	case y >= firstEdition["halloween"] && m == time.October && d >= 15:
		return "halloween", y
	}
	return "", 0
}

func holidayKeys(state map[string]any) []string {
	var keys []string
	for key := range state {
		if len(key) <= 4 {
			continue
		}
		if first, ok := firstEdition[key[:len(key)-4]]; ok {
			if year, err := strconv.Atoi(key[len(key)-4:]); err == nil && year >= first {
				keys = append(keys, key)
			}
		}
	}
	return keys
}

func holidayGoals(key string) []string {
	if strings.HasPrefix(key, "christmas") {
		return christmasGoals
	}
	return fountainGoals
}

func unlockChristmas(state map[string]any, goal string, now time.Time, key string) {
	earned := mapValue(mapValue(state, key), "earned")
	if _, ok := earned[goal]; !ok {
		earned[goal] = now.UnixMilli()
	}
	completeHoliday(earned, key)
}

// The last painting may arrive when the guest and account albums are combined.
func completeHoliday(earned map[string]any, key string) {
	if _, ok := earned["star"]; ok {
		return
	}
	var latest int64
	for _, id := range holidayGoals(key) {
		date := int64(numberValue(earned, id))
		if date <= 0 {
			return
		}
		latest = max(latest, date)
	}
	earned["star"] = latest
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
		if event == "fountain" && kind == "christmas" {
			return denied
		}
		cat, _ := action["cat"].(string)
		if !includes(stringsValue(state, "residents"), cat) {
			return denied
		}
	case "music":
		song, _ := action["song"].(string)
		playlist := christmasSongs
		if kind != "christmas" {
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
	for _, key := range holidayKeys(guest) {
		event, _ := guest[key].(map[string]any)
		earned, _ := event["earned"].(map[string]any)

		var target map[string]any
		for _, id := range append(holidayGoals(key), "star") {
			date := numberValue(earned, id)
			if date <= 0 {
				continue
			}
			target = mapValue(mapValue(account, key), "earned")
			if _, ok := target[id]; !ok {
				target[id] = date
				changed = true
			}
		}
		if target != nil {
			before := len(target)
			completeHoliday(target, key)
			changed = changed || len(target) != before
		}
	}
	return changed
}
