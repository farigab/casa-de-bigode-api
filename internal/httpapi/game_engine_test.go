package httpapi

import (
	"encoding/json"
	"testing"
	"time"
)

func stateAt(t *testing.T, now time.Time) map[string]any {
	t.Helper()
	state, err := decodeStateMap(newGameSave(now))
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func rawState(t *testing.T, state map[string]any) json.RawMessage {
	t.Helper()
	raw, err := encodeStateMap(state)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestServerActionPurchaseUsesCanonicalBalance(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	state := stateAt(t, now)
	state["coins"] = float64(200)
	if err := applyActionServer(state, map[string]any{"type": "buy", "item": "bed"}, now); err != nil {
		t.Fatal(err)
	}
	if got := numberValue(state, "coins"); got != 145 {
		t.Fatalf("coins = %v, want 145", got)
	}
	if !ownsItem(state, "bed") {
		t.Fatal("bed was not added to owned furniture")
	}

	tooPoor := stateAt(t, now)
	if err := applyActionServer(tooPoor, map[string]any{"type": "buy", "item": "bed"}, now); err == nil {
		t.Fatal("purchase with insufficient coins was accepted")
	}
}

func TestServerCareRewardAndCooldown(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	state := stateAt(t, now)
	if err := applyActionServer(state, map[string]any{"type": "adopt-first-cat", "cat": "canela", "appearance": "canela", "name": "Canela"}, now); err != nil {
		t.Fatal(err)
	}
	firstCare := now.Add(time.Second)
	if err := applyActionServer(state, map[string]any{"type": "care", "cat": "canela", "activity": "pet"}, firstCare); err != nil {
		t.Fatal(err)
	}
	if got := numberValue(state, "coins"); got != 38 {
		t.Fatalf("first-pet coins = %v, want 38 (2 care + 6 bond)", got)
	}
	if got := numberValue(mapValue(state, "lastCare"), "canela"); got != float64(firstCare.UnixMilli()) {
		t.Fatalf("lastCare = %v, want server time %d", got, firstCare.UnixMilli())
	}
	tooSoon := firstCare.Add(time.Duration(careCooldownMS)*time.Millisecond - time.Millisecond)
	if err := applyActionServer(state, map[string]any{"type": "care", "cat": "canela", "activity": "pet"}, tooSoon); err == nil {
		t.Fatal("care was accepted before its cooldown ended")
	}
	allowed := firstCare.Add(time.Duration(careCooldownMS) * time.Millisecond)
	if err := applyActionServer(state, map[string]any{"type": "care", "cat": "canela", "activity": "pet"}, allowed); err != nil {
		t.Fatal(err)
	}
	if got := numberValue(state, "coins"); got != 40 {
		t.Fatalf("second-pet coins = %v, want 40", got)
	}
}

func TestServerAdvanceCalculatesCycleIncomeAndScene(t *testing.T) {
	start := time.UnixMilli(1_800_000_000_000)
	state := stateAt(t, start)
	if err := applyActionServer(state, map[string]any{"type": "adopt-first-cat", "cat": "canela", "appearance": "canela", "name": "Canela"}, start); err != nil {
		t.Fatal(err)
	}
	if err := advanceStateServer(state, start.Add(2*time.Minute), true); err != nil {
		t.Fatal(err)
	}
	if got := numberValue(state, "coins"); got != 38 {
		t.Fatalf("coins after two cycles = %v, want 38; residents=%#v layout=%#v album=%#v", got, state["residents"], state["layout"], state["album"])
	}
	if got := numberValue(state, "cycle"); got != 2 {
		t.Fatalf("cycle = %v, want 2", got)
	}
	if got := numberValue(mapValue(state, "album"), "high"); got != float64(start.Add(time.Minute).UnixMilli()) {
		t.Fatalf("high scene timestamp = %v", got)
	}
	recap, _ := state["recap"].(map[string]any)
	if recap == nil || numberValue(recap, "coins") != 8 {
		t.Fatalf("recap = %#v, want 8 earned coins", recap)
	}
}

func TestVersion10UpgradePreservesProgressAndRejectsBalanceChanges(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	old := stateAt(t, now)
	old["version"] = float64(10)
	delete(old, "wellbeing")
	oldRaw := rawState(t, old)
	next := cloneState(old)
	next["version"] = float64(11)
	next["wellbeing"] = map[string]any{}
	nextRaw := rawState(t, next)
	if !validVersion10Upgrade(oldRaw, nextRaw) {
		t.Fatal("valid v10 normalization was rejected")
	}

	tampered := cloneState(next)
	tampered["coins"] = numberValue(tampered, "coins") + 1
	if validVersion10Upgrade(oldRaw, rawState(t, tampered)) {
		t.Fatal("upgrade that changed the balance was accepted")
	}
	tampered = cloneState(next)
	putStrings(tampered, "owned", appendUnique(stringsValue(tampered, "owned"), "tower"))
	if validVersion10Upgrade(oldRaw, rawState(t, tampered)) {
		t.Fatal("upgrade that added furniture was accepted")
	}
}

func TestNewGameSaveHasExpectedCanonicalDefaults(t *testing.T) {
	state := stateAt(t, time.UnixMilli(1_800_000_000_000))
	if !validSaveState(rawState(t, state)) {
		t.Fatal("server-created initial save failed validation")
	}
	if numberValue(state, "coins") != 30 || numberValue(state, "cycle") != 0 {
		t.Fatalf("unexpected initial economy: coins=%v cycle=%v", state["coins"], state["cycle"])
	}
	if !ownsItem(state, "scratcher") || !ownsItem(state, "pillow") {
		t.Fatal("initial furniture is missing")
	}
}
