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

func TestVillageFestivals(t *testing.T) {
	for _, tc := range []struct {
		kind        string
		month       time.Month
		first, last int
		nextMonth   time.Month
		nextDay     int
	}{
		{"carnaval", time.February, 5, 9, time.February, 25},
		{"pascoa", time.March, 21, 28, time.April, 9},
		{"junina", time.June, 1, 24, time.June, 1},
		{"halloween", time.October, 15, 31, time.October, 15},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			open := time.Date(2027, tc.month, tc.first, 3, 0, 0, 0, time.UTC)
			closeAt := time.Date(2027, tc.month, tc.last+1, 3, 0, 0, 0, time.UTC)
			state := stateAt(t, open)
			putStrings(state, "residents", []string{"canela", "nina"})
			a := map[string]any{"type": tc.kind, "year": float64(2027), "event": "arrival", "utcOffset": float64(-180)}
			key := tc.kind + "2027"
			for _, instant := range []time.Time{open.AddDate(-1, 0, 0), open.Add(-time.Millisecond), closeAt, open.AddDate(1, 0, 0)} {
				if applyActionServer(state, a, instant) == nil || state[key] != nil {
					t.Fatal("invalid date or edition", instant)
				}
			}
			a["type"] = "newYear"
			if applyActionServer(state, a, open) == nil {
				t.Fatal("wrong festival")
			}
			a["type"] = tc.kind
			a["cat"] = "pingo"
			a["song"] = "wish"
			for _, id := range []string{"fountain", "bell", "music", "star", "family", "other"} {
				a["event"] = id
				if applyActionServer(state, a, open) == nil {
					t.Fatal("unexpected unlock", id)
				}
			}
			a["cat"] = "canela"
			for _, id := range []string{"arrival", "bell", "cookies", "gift", "sleigh", "fountain"} {
				a["event"] = id
				if err := applyActionServer(state, a, open); err != nil {
					t.Fatal(id, err)
				}
			}
			earned := mapValue(mapValue(state, key), "earned")
			if applyActionServer(state, a, closeAt.Add(-time.Millisecond)) != nil || earned["fountain"] != open.UnixMilli() {
				t.Fatal("duplicate changed timestamp", earned)
			}
			pet := map[string]any{"type": "care", "activity": "pet", "cat": "canela", "utcOffset": float64(-180)}
			if applyActionServer(state, pet, open) != nil || len(earned) != 6 {
				t.Fatal(earned)
			}
			pet["cat"] = "nina"
			if applyActionServer(state, pet, open) != nil || len(earned) != 8 || earned["star"] == nil {
				t.Fatal(earned)
			}
			saved, err := decodeStateMap(rawState(t, state))
			if err != nil {
				t.Fatal(err)
			}
			account := map[string]any{"coins": 73}
			if !mergeGuestPaintings(account, saved) || mergeGuestPaintings(account, saved) || account["coins"] != 73 || len(mapValue(mapValue(account, key), "earned")) != 8 {
				t.Fatal(account)
			}
			a["year"] = float64(2028)
			next := time.Date(2028, tc.nextMonth, tc.nextDay, 3, 0, 0, 0, time.UTC)
			if applyActionServer(saved, a, next) != nil || len(mapValue(mapValue(saved, tc.kind+"2028"), "earned")) != 1 || len(mapValue(mapValue(saved, key), "earned")) != 8 {
				t.Fatal("annual progress")
			}
		})
	}
}

func TestMovableFeasts(t *testing.T) {
	// Positive offset, leap day, two month boundaries and an early Easter.
	action := map[string]any{"utcOffset": float64(840)}
	for _, tc := range []struct {
		date string
		kind string
	}{
		{"2026-04-05", ""}, {"2027-02-10", ""},
		{"2028-02-29", "carnaval"}, {"2028-03-01", ""},
		{"2029-03-25", "pascoa"}, {"2029-04-01", "pascoa"}, {"2029-04-02", ""},
		{"2035-02-02", "carnaval"}, {"2035-03-25", "pascoa"},
		{"2040-02-14", "carnaval"}, {"2285-01-30", "carnaval"}, {"2285-02-04", ""},
	} {
		local, err := time.Parse("2006-01-02", tc.date)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := holiday(local.Add(-14*time.Hour), action)
		if got != tc.kind {
			t.Errorf("%s: got %q, want %q", tc.date, got, tc.kind)
		}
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

func TestMergeCompletesOnlyTheSameEdition(t *testing.T) {
	now := time.Date(2027, time.June, 12, 16, 0, 0, 0, time.UTC)
	account, guest := map[string]any{}, map[string]any{}
	for _, id := range fountainGoals[:6] {
		unlockChristmas(account, id, now, "junina2027")
	}
	unlockChristmas(guest, "family", now, "halloween2027")
	earned := mapValue(mapValue(account, "junina2027"), "earned")
	if !mergeGuestPaintings(account, guest) || earned["star"] != nil {
		t.Fatal("mixed albums", earned)
	}
	unlockChristmas(guest, "family", now.Add(time.Hour), "junina2027")
	if !mergeGuestPaintings(account, guest) || earned["star"] != now.Add(time.Hour).UnixMilli() || mergeGuestPaintings(account, guest) {
		t.Fatal("incomplete or repeated merge", earned)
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
