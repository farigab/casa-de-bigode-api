package httpapi

import (
	"testing"
	"time"
)

func TestChristmasCollection(t *testing.T) {
	now := time.Date(2026, 12, 26, 2, 59, 59, 0, time.UTC)
	state := stateAt(t, now)
	putStrings(state, "residents", []string{"canela", "nina"})
	action := map[string]any{"type": "christmas-2026", "utcOffset": float64(-180), "cat": "canela"}
	run := func() {
		t.Helper()
		if err := applyActionServer(state, action, now); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"star", "family", "invalid"} {
		action["event"] = id
		if applyActionServer(state, action, now) == nil {
			t.Fatal(id)
		}
	}
	for _, id := range christmasGoals[:5] {
		action["event"] = id
		run()
	}
	action["event"] = "music"
	for _, song := range christmasSongs {
		action["song"] = song
		run()
		run()
	}
	action["type"] = "care"
	action["activity"] = "pet"
	run()
	earned := mapValue(mapValue(state, "christmas2026"), "earned")
	if len(earned) != 6 {
		t.Fatal(earned)
	}
	action["cat"] = "nina"
	run()
	if len(earned) != 8 {
		t.Fatal(earned)
	}
	saved := rawState(t, state)
	after, err := decodeStateMap(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := advanceStateServer(after, now.Add(24*time.Hour), true); err != nil {
		t.Fatal(err)
	}
	if len(mapValue(mapValue(after, "christmas2026"), "earned")) != 8 {
		t.Fatal("lost collection")
	}
	action["type"] = "christmas-2026"
	action["event"] = "arrival"
	if applyActionServer(after, action, now.Add(time.Second)) == nil {
		t.Fatal("after midnight")
	}
	if applyActionServer(after, action, now.Add(-26*24*time.Hour)) == nil {
		t.Fatal("too early")
	}
}

func TestGuestPaintings(t *testing.T) {
	account := map[string]any{"coins": 42}
	guest := map[string]any{"coins": 2}
	unlockChristmas(guest, "bell", time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC), "christmas2026")
	if !mergeGuestPaintings(account, guest) || mergeGuestPaintings(account, guest) || account["coins"] != 42 {
		t.Fatal(account)
	}
}

func TestAnnualChristmas(t *testing.T) {
	now := time.Date(2027, 12, 1, 3, 0, 0, 0, time.UTC)
	state := stateAt(t, now)
	action := map[string]any{"type": "christmas", "year": float64(2027), "event": "arrival", "utcOffset": float64(-180)}
	unlockChristmas(state, "bell", now.AddDate(-1, 0, 0), "christmas2026")
	if christmasAction(state, action, now.Add(-time.Second)) == nil || christmasAction(state, action, now) != nil {
		t.Fatal("local opening")
	}
	action["year"] = float64(2026)
	if christmasAction(state, action, now) == nil {
		t.Fatal("expired edition")
	}
	account := map[string]any{}
	if !mergeGuestPaintings(account, state) {
		t.Fatal("missing paintings")
	}
	for key, id := range map[string]string{"christmas2026": "bell", "christmas2027": "arrival"} {
		earned := mapValue(mapValue(account, key), "earned")
		if len(earned) != 1 || earned[id] == nil {
			t.Fatal(key, earned)
		}
	}
}

func TestNewYear(t *testing.T) {
	now := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	state := stateAt(t, now)
	a := map[string]any{"type": "newYear", "year": float64(2027), "event": "arrival", "utcOffset": float64(-180)}
	run := func(d time.Duration) bool { return applyActionServer(state, a, now.Add(d)) == nil }
	if run(-time.Second) || !run(0) {
		t.Fatal("opening")
	}
	a["event"] = "music"
	a["song"] = "bay"
	if run(time.Hour) {
		t.Fatal("music counted for New Year")
	}
	a["event"] = "fountain"
	putStrings(state, "residents", []string{"pingo"})
	a["cat"] = "pingo"
	if !run(168*time.Hour-time.Second) || run(168*time.Hour) {
		t.Fatal("closing")
	}
	if len(mapValue(mapValue(state, "newYear2027"), "earned")) != 2 {
		t.Fatal(state["newYear2027"])
	}
	account := map[string]any{}
	if !mergeGuestPaintings(account, state) || mapValue(mapValue(account, "newYear2027"), "earned")["fountain"] == nil {
		t.Fatal(account)
	}
}
