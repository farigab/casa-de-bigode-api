package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

const (
	gameCycleMillis   = int64(time.Minute / time.Millisecond)
	maxOfflineMillis  = int64(8 * time.Hour / time.Millisecond)
	careCooldownMS    = int64(time.Minute / time.Millisecond)
	litterGestationMS = int64(time.Hour / time.Millisecond)
)

var furnitureLevels = map[string]int{
	"scratcher": 1, "pillow": 1, "bed": 1, "toy": 1, "bowl": 1, "steps": 2, "tunnel": 2,
	"rug": 3, "puzzle": 3, "grass": 4, "bench": 1, "water": 1, "crate": 1, "lantern": 2,
	"planter": 2, "stool": 2, "cardboard": 1, "yarn": 1, "hammock": 2, "mat": 2,
	"track": 3, "feeder": 3, "tower": 4, "bell": 5,
}

var propertyLevels = map[string]int{"home": 1, "tree": 2, "island": 3, "moon": 4, "village": 5, "glass": 5, "snow": 5}

var allCats = []string{"canela", "nina", "bento", "eclipse", "nuvem", "pingo", "moka", "salem"}
var allVisitors = []string{"canela", "nina", "bento", "eclipse", "nuvem", "pingo", "moka", "salem"}

var catFavorites = map[string][]string{
	"canela": {"scratcher", "steps"}, "nina": {"pillow", "bed"}, "bento": {"steps", "bowl"},
	"eclipse": {"tunnel", "puzzle"}, "nuvem": {"rug", "bed"}, "pingo": {"toy", "grass"},
	"moka": {"track", "toy"}, "salem": {"pillow", "yarn"},
}

var visitorNeeds = map[string][]string{
	"canela": {"scratcher", "toy"}, "nina": {"pillow"}, "bento": {"steps", "bowl"}, "eclipse": {"tunnel"},
	"nuvem": {"rug", "bed"}, "pingo": {"grass", "toy"}, "moka": {"track", "toy"}, "salem": {"pillow", "yarn"},
}

var catGenesServer = map[string]map[string]float64{
	"canela":  {"agility": .92, "curiosity": .55, "playfulness": .68, "sociability": .54, "energy": .78},
	"nina":    {"agility": .46, "curiosity": .88, "playfulness": .36, "sociability": .48, "energy": .40},
	"bento":   {"agility": .80, "curiosity": .72, "playfulness": .55, "sociability": .67, "energy": .73},
	"eclipse": {"agility": .66, "curiosity": .96, "playfulness": .64, "sociability": .38, "energy": .62},
	"nuvem":   {"agility": .34, "curiosity": .43, "playfulness": .31, "sociability": .62, "energy": .27},
	"pingo":   {"agility": .74, "curiosity": .70, "playfulness": .94, "sociability": .91, "energy": .86},
	"moka":    {"agility": .94, "curiosity": .82, "playfulness": .90, "sociability": .57, "energy": .92},
	"salem":   {"agility": .55, "curiosity": .72, "playfulness": .61, "sociability": .88, "energy": .52},
}

type serverActivity struct{ kind, scene string }

func decodeStateMap(raw json.RawMessage) (map[string]any, error) {
	var state map[string]any
	if err := json.Unmarshal(raw, &state); err != nil || state == nil {
		return nil, errors.New("invalid game state")
	}
	return state, nil
}

func encodeStateMap(state map[string]any) (json.RawMessage, error) {
	raw, err := json.Marshal(state)
	return json.RawMessage(raw), err
}

func mapValue(parent map[string]any, key string) map[string]any {
	value, _ := parent[key].(map[string]any)
	if value == nil {
		value = map[string]any{}
		parent[key] = value
	}
	return value
}

func numberValue(parent map[string]any, key string) float64 {
	switch value := parent[key].(type) {
	case float64:
		return value
	case float32:
		return float64(value)
	case int:
		return float64(value)
	case int64:
		return float64(value)
	case int32:
		return float64(value)
	default:
		return 0
	}
}

func stringsValue(parent map[string]any, key string) []string {
	if values, ok := parent[key].([]string); ok {
		return append([]string(nil), values...)
	}
	values, _ := parent[key].([]any)
	result := make([]string, 0, len(values))
	for _, value := range values {
		if text, ok := value.(string); ok {
			result = append(result, text)
		}
	}
	return result
}

func includes(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func appendUnique(values []string, target string) []string {
	if includes(values, target) {
		return values
	}
	return append(values, target)
}

func putStrings(parent map[string]any, key string, values []string) { parent[key] = values }

func cloneState(state map[string]any) map[string]any {
	raw, _ := json.Marshal(state)
	var clone map[string]any
	_ = json.Unmarshal(raw, &clone)
	return clone
}

func currentPropertyID(state map[string]any) string {
	property, _ := state["property"].(string)
	if property == "" {
		return "home"
	}
	return property
}

func ownedProperties(state map[string]any) map[string]bool {
	result := map[string]bool{"home": true, currentPropertyID(state): true}
	otherHomes := mapValue(state, "otherHomes")
	for property := range otherHomes {
		result[property] = true
	}
	return result
}

func albumCount(state map[string]any) int {
	return len(mapValue(state, "album"))
}

func levelForPoints(points float64, thresholds []float64) int {
	level := 1
	for index := 1; index < len(thresholds); index++ {
		if points < thresholds[index] {
			break
		}
		level = index + 1
	}
	return level
}

func houseLevel(state map[string]any) int {
	discoveries := albumCount(state) - 1
	if discoveries < 0 {
		discoveries = 0
	}
	return levelForPoints(float64(discoveries), []float64{0, 3, 8, 14, 18})
}

func catLevel(state map[string]any, cat string) int {
	return levelForPoints(numberValue(mapValue(state, "attributes"), cat), []float64{1, 15, 45, 95, 165})
}

func affectionLevel(state map[string]any, cat string) int {
	return levelForPoints(numberValue(mapValue(state, "affection"), cat), []float64{0, 6, 18, 36})
}

func residents(state map[string]any) []string { return stringsValue(state, "residents") }
func visitors(state map[string]any) []string  { return stringsValue(state, "visitors") }
func ownsItem(state map[string]any, item string) bool {
	return includes(stringsValue(state, "owned"), item)
}

func layoutHas(state map[string]any, item string) bool {
	for _, value := range mapValue(state, "layout") {
		if value == item {
			return true
		}
	}
	return false
}

func itemSlot(state map[string]any, item string) string {
	for slot, value := range mapValue(state, "layout") {
		if value == item {
			return slot
		}
	}
	return ""
}

func serverFindFeature(state map[string]any, item, feature string) string {
	for slot, value := range mapValue(state, "layout") {
		if value != item {
			continue
		}
		if feature == "sun" && includes([]string{"window", "kitchen-0", "bedroom-0"}, slot) {
			return slot
		}
		if feature == "quiet" && (slot == "quiet" || slot == "bedroom-2") {
			return slot
		}
	}
	return ""
}

func visitorReadyServer(state map[string]any, cat string) bool {
	needs := visitorNeeds[cat]
	if len(needs) == 0 {
		return false
	}
	for _, item := range needs {
		if !layoutHas(state, item) {
			return false
		}
	}
	switch cat {
	case "nina":
		return serverFindFeature(state, "pillow", "sun") != ""
	case "pingo":
		return serverFindFeature(state, "grass", "sun") != ""
	case "eclipse":
		return serverFindFeature(state, "tunnel", "quiet") != ""
	default:
		return true
	}
}

func rareVisitorReadyServer(state map[string]any, cat string) bool {
	if cat == "eclipse" || cat == "nuvem" || cat == "moka" {
		if houseLevel(state) < 2 {
			return false
		}
		if cat == "eclipse" || cat == "moka" {
			for _, resident := range residents(state) {
				if affectionLevel(state, resident) >= 2 {
					return true
				}
			}
			return false
		}
		return true
	}
	if cat == "pingo" {
		if houseLevel(state) < 3 {
			return false
		}
		bonded, skilled := 0, false
		for _, resident := range residents(state) {
			if affectionLevel(state, resident) >= 3 {
				bonded++
			}
			if catLevel(state, resident) >= 2 {
				skilled = true
			}
		}
		return bonded >= 2 && skilled
	}
	return true
}

func propertyMemoryCount(state map[string]any, property string) int {
	memories := mapValue(mapValue(state, "propertyMemories"), property)
	count := 0
	for _, key := range []string{"flowerbed", "pond"} {
		if _, ok := memories[key]; ok {
			count++
		}
	}
	return count
}

func cafeSkillServer(state map[string]any, role, cat string) int {
	geneKey := map[string]string{"service": "sociability", "discovery": "curiosity", "play": "playfulness", "calm": "energy"}[role]
	gene := catGenesServer[cat][geneKey]
	if role == "calm" {
		gene = 1 - gene
	}
	return int(math.Round(gene*100)) + (catLevel(state, cat)-1)*10
}

func cafeUnlockReadyServer(state map[string]any) bool {
	knownScenes := 0
	album := mapValue(state, "album")
	for scene := range sceneRewards {
		if _, found := album[scene]; found {
			knownScenes++
		}
	}
	if knownScenes != len(sceneRewards) || len(residents(state)) != len(allCats) || numberValue(state, "coins") < 500 {
		return false
	}
	bonds, agility, curiosity, calm, sociability := 0, false, false, false, false
	traits := map[string]string{"canela": "Agilidade", "nina": "Curiosidade", "bento": "Agilidade", "eclipse": "Curiosidade", "nuvem": "Calma", "pingo": "Sociabilidade", "moka": "Agilidade", "salem": "Sociabilidade"}
	for _, cat := range residents(state) {
		if affectionLevel(state, cat) >= 3 {
			bonds++
		}
		if catLevel(state, cat) >= 2 {
			switch traits[cat] {
			case "Agilidade":
				agility = true
			case "Curiosidade":
				curiosity = true
			case "Calma":
				calm = true
			case "Sociabilidade":
				sociability = true
			}
		}
	}
	return bonds >= 4 && agility && curiosity && calm && sociability
}

func cafeTipServer(state map[string]any) float64 {
	crew := mapValue(mapValue(state, "cafe"), "crew")
	total := 0
	for _, role := range []string{"discovery", "service"} {
		if cat, _ := crew[role].(string); cat != "" {
			total += cafeSkillServer(state, role, cat)
		}
	}
	return float64(total / 100)
}

func validateAndApplyAction(raw json.RawMessage, actionRaw json.RawMessage, now time.Time) (json.RawMessage, json.RawMessage, bool, error) {
	state, err := decodeStateMap(raw)
	if err != nil {
		return nil, nil, false, err
	}
	var action map[string]any
	if err := json.Unmarshal(actionRaw, &action); err != nil || action == nil {
		return nil, nil, false, errors.New("invalid action")
	}
	next := cloneState(state)
	if err := advanceStateServer(next, now, false); err != nil {
		return nil, nil, false, err
	}
	beforeAction, err := encodeStateMap(next)
	if err != nil {
		return nil, nil, false, err
	}
	if err := applyActionServer(next, action, now); err != nil {
		return nil, nil, false, err
	}
	encoded, err := encodeStateMap(next)
	return encoded, beforeAction, !sameStateBytes(raw, encoded), err
}

func sameStateBytes(a, b json.RawMessage) bool {
	left, err1 := decodeStateMap(a)
	right, err2 := decodeStateMap(b)
	if err1 != nil || err2 != nil {
		return false
	}
	leftRaw, _ := json.Marshal(left)
	rightRaw, _ := json.Marshal(right)
	return string(leftRaw) == string(rightRaw)
}

func applyActionServer(state, action map[string]any, now time.Time) error {
	typeName, _ := action["type"].(string)
	coins := numberValue(state, "coins")
	nowMS := float64(now.UnixMilli())
	switch typeName {
	case "buy":
		item, _ := action["item"].(string)
		cost, known := furnitureCosts[item]
		if !known || ownsItem(state, item) || coins < cost || houseLevel(state) < furnitureLevels[item] {
			return errors.New("action_not_allowed")
		}
		putStrings(state, "owned", appendUnique(stringsValue(state, "owned"), item))
		state["coins"] = coins - cost
	case "rotate":
		item, _ := action["item"].(string)
		if !ownsItem(state, item) || itemSlot(state, item) == "" {
			return errors.New("action_not_allowed")
		}
		rotations := mapValue(state, "rotations")
		rotations[item] = (int(numberValue(rotations, item)) + 1) % 4
	case "place", "store":
		item, _ := action["item"].(string)
		if !ownsItem(state, item) {
			return errors.New("action_not_allowed")
		}
		layout := mapValue(state, "layout")
		source := itemSlot(state, item)
		if typeName == "store" {
			if source == "" {
				return errors.New("action_not_allowed")
			}
			delete(layout, source)
			return nil
		}
		slot, _ := action["slot"].(string)
		if !validSlot(slot) {
			return errors.New("action_not_allowed")
		}
		target, occupied := layout[slot]
		if source == slot || (occupied && source == "") {
			return errors.New("action_not_allowed")
		}
		if source != "" {
			if occupied {
				layout[source] = target
			} else {
				delete(layout, source)
			}
		}
		layout[slot] = item
	case "buy-property", "move-home":
		id, _ := action["id"].(string)
		price, known := propertyCosts[id]
		if id == "home" {
			price, known = 0, true
		}
		current := currentPropertyID(state)
		if !known || id == current {
			return errors.New("action_not_allowed")
		}
		owned := ownedProperties(state)[id]
		buying := typeName == "buy-property"
		if buying == owned || (buying && (coins < price || houseLevel(state) < propertyLevels[id])) {
			return errors.New("action_not_allowed")
		}
		layout := mapValue(state, "layout")
		homes := mapValue(state, "otherHomes")
		nextLayout := homes[id]
		homes[current] = layout
		delete(homes, id)
		state["property"] = id
		state["layout"] = nextLayout
		if state["layout"] == nil {
			state["layout"] = map[string]any{"back": "scratcher", "left": "pillow"}
		}
		if buying {
			state["coins"] = coins - price
		}
	case "visit-feature":
		property, _ := action["property"].(string)
		feature, _ := action["feature"].(string)
		cat, _ := action["cat"].(string)
		if property != currentPropertyID(state) || len(residents(state)) == 0 || (feature != "flowerbed" && feature != "pond") {
			return errors.New("action_not_allowed")
		}
		if cat != "" && !includes(residents(state), cat) {
			return errors.New("action_not_allowed")
		}
		memories := mapValue(mapValue(state, "propertyMemories"), property)
		if _, exists := memories[feature]; exists {
			return errors.New("action_not_allowed")
		}
		memories[feature] = nowMS
		state["coins"] = numberValue(state, "coins") + 12
	case "adopt-first-cat":
		cat, _ := action["cat"].(string)
		appearance, _ := action["appearance"].(string)
		name, _ := action["name"].(string)
		if len(residents(state)) != 0 || (cat != "canela" && cat != "nina") || !includes(allCats, appearance) || strings.TrimSpace(name) == "" {
			return errors.New("action_not_allowed")
		}
		if len([]rune(name)) > 20 {
			name = string([]rune(name)[:20])
		}
		putStrings(state, "residents", []string{cat})
		mapValue(state, "attributes")[cat] = float64(1)
		mapValue(state, "wellbeing")[cat] = map[string]any{"mood": 72, "energy": 84}
		mapValue(state, "customNames")[cat] = strings.TrimSpace(name)
		mapValue(state, "customLooks")[cat] = appearance
		if _, ok := mapValue(state, "album")["home"]; !ok {
			mapValue(state, "album")["home"] = nowMS
		}
	case "adopt":
		cat, _ := action["cat"].(string)
		if !includes(visitors(state), cat) || includes(residents(state), cat) || len(residents(state)) >= residentLimitServer(state) {
			return errors.New("action_not_allowed")
		}
		filtered := []string{}
		for _, visitor := range visitors(state) {
			if visitor != cat {
				filtered = append(filtered, visitor)
			}
		}
		putStrings(state, "visitors", filtered)
		putStrings(state, "residents", appendUnique(residents(state), cat))
		mapValue(state, "attributes")[cat] = float64(1)
		mapValue(state, "wellbeing")[cat] = map[string]any{"mood": 72, "energy": 84}
	case "litter-start", "litter-care", "litter-name", "litter-adopt":
		if err := applyLitterActionServer(state, action, typeName, nowMS); err != nil {
			return err
		}
	case "christmas-2026", "christmas", "newYear", "carnaval", "pascoa", "junina", "halloween":
		return christmasAction(state, action, now)
	case "care":
		if err := applyCareServer(state, action, nowMS); err != nil {
			return err
		}
		if action["activity"] == "pet" {
			christmasPet(state, action, now)
		}
	case "cafe-unlock", "cafe-upgrade":
		if err := applyCafeUpgradeServer(state, typeName, nowMS); err != nil {
			return err
		}
	case "cafe-toggle":
		cafe := mapValue(state, "cafe")
		if numberValue(cafe, "level") < 1 {
			return errors.New("action_not_allowed")
		}
		open, _ := cafe["open"].(bool)
		cafe["open"] = !open
		if !open {
			cafe["lastGuestAt"] = nowMS
		}
	case "cafe-assign":
		if err := assignCafeWorkerServer(state, action); err != nil {
			return err
		}
	case "cafe-menu":
		if err := updateCafeMenuServer(state, action); err != nil {
			return err
		}
	case "cafe-prep":
		if err := prepCafeOrderServer(state, action, nowMS); err != nil {
			return err
		}
	case "cafe-serve":
		if err := serveCafeOrderServer(state, action, nowMS); err != nil {
			return err
		}
	case "dismiss-recap":
		if state["recap"] == nil {
			return errors.New("action_not_allowed")
		}
		state["recap"] = nil
	default:
		return fmt.Errorf("unsupported_action")
	}
	return nil
}

func validSlot(slot string) bool {
	if includes([]string{"window", "back", "quiet", "left", "middle", "right", "living-left", "living-right"}, slot) {
		return true
	}
	for _, prefix := range []string{"kitchen-", "bedroom-", "garden-"} {
		if strings.HasPrefix(slot, prefix) {
			var index int
			if _, err := fmt.Sscanf(strings.TrimPrefix(slot, prefix), "%d", &index); err == nil && index >= 0 && index <= 7 {
				return true
			}
		}
	}
	return false
}

func residentLimitServer(state map[string]any) int {
	owned := ownedProperties(state)
	extra := 0
	for property := range propertyCosts {
		if owned[property] {
			extra++
		}
	}
	limit := houseLevel(state) + 2
	if limit > 6 {
		limit = 6
	}
	if limit+extra > len(allCats) {
		return len(allCats)
	}
	return limit + extra
}

func applyCareServer(state, action map[string]any, nowMS float64) error {
	cat, _ := action["cat"].(string)
	activity, _ := action["activity"].(string)
	if !includes(residents(state), cat) {
		return errors.New("action_not_allowed")
	}
	album := mapValue(state, "album")
	if activity == "memory" {
		scene := "memory-" + cat
		if affectionLevel(state, cat) < 4 {
			return errors.New("action_not_allowed")
		}
		if _, exists := album[scene]; exists {
			return errors.New("action_not_allowed")
		}
		album[scene] = nowMS
		state["coins"] = numberValue(state, "coins") + 12
		updateWellbeingServer(state, cat, 18, 5)
		return nil
	}
	if activity != "pet" && activity != "play" && activity != "practice" && activity != "explore" {
		return errors.New("action_not_allowed")
	}
	lastCare := mapValue(state, "lastCare")
	if nowMS-numberValue(lastCare, cat) < float64(careCooldownMS) {
		return errors.New("action_not_allowed")
	}
	item, _ := action["item"].(string)
	if activity == "explore" && (!includes(furnitureItemIDs(), item) || !layoutHas(state, item)) {
		return errors.New("action_not_allowed")
	}
	if activity == "practice" {
		favorite := false
		if item != "" {
			favorite = includes(catFavorites[cat], item) && layoutHas(state, item)
		} else {
			for _, candidate := range catFavorites[cat] {
				if layoutHas(state, candidate) {
					favorite = true
					break
				}
			}
		}
		if !favorite {
			return errors.New("action_not_allowed")
		}
	}
	lastCare[cat] = nowMS
	status := mapValue(mapValue(state, "wellbeing"), cat)
	tired := activity == "play" && numberValue(status, "energy") < 30
	points, xp, reward := 1.0, 0.0, 1.0
	switch activity {
	case "pet":
		points, xp, reward = 3, 1, 2
	case "play":
		points, xp, reward = 2, 2, 3
		if tired {
			xp = 1
		}
	case "practice":
		points, xp, reward = 2, 3, 3
	case "explore":
		if includes(catFavorites[cat], item) {
			points, xp = 2, 3
		}
	}
	affection := mapValue(state, "affection")
	threshold := numberValue(affection, cat) + points
	if threshold > 36 {
		threshold = 36
	}
	affection[cat] = threshold
	attributes := mapValue(state, "attributes")
	attributes[cat] = numberValue(attributes, cat) + xp
	mood, energy := 7.0, -6.0
	if activity == "pet" {
		mood, energy = 16, 4
	}
	if activity == "play" {
		mood, energy = 18, -14
		if tired {
			mood = 8
		}
	}
	if activity == "practice" {
		mood, energy = 8, -10
	}
	firstPet := activity == "pet"
	if _, exists := album["bond"]; exists {
		firstPet = false
	}
	if firstPet {
		album["bond"] = nowMS
		reward += 6
		mood += 8
	}
	updateWellbeingServer(state, cat, mood, energy)
	state["coins"] = numberValue(state, "coins") + reward
	return nil
}

func furnitureItemIDs() []string {
	ids := make([]string, 0, len(furnitureCosts))
	for id := range furnitureCosts {
		ids = append(ids, id)
	}
	return ids
}

func updateWellbeingServer(state map[string]any, cat string, moodDelta, energyDelta float64) {
	wellbeing := mapValue(state, "wellbeing")
	status := mapValue(wellbeing, cat)
	if _, ok := status["mood"]; !ok {
		status["mood"] = float64(72)
	}
	if _, ok := status["energy"]; !ok {
		status["energy"] = float64(84)
	}
	status["mood"] = math.Max(0, math.Min(100, numberValue(status, "mood")+moodDelta))
	status["energy"] = math.Max(0, math.Min(100, numberValue(status, "energy")+energyDelta))
}

type kittenVisualGenes struct{ coat, accent, pattern, eyes string }

var kittenVisualGenesServer = map[string]kittenVisualGenes{
	"canela":  {"#d98a4e", "#f5dfbd", "tabby", "#829445"},
	"nina":    {"#ead8b8", "#786052", "points", "#7196bd"},
	"bento":   {"#8e8a84", "#ddd4c4", "tabby", "#b48a45"},
	"eclipse": {"#393735", "#5b5752", "solid", "#d2ad50"},
	"nuvem":   {"#e4ded2", "#85868c", "points", "#83a5c3"},
	"pingo":   {"#f0e2c9", "#c7754b", "patches", "#8a9b54"},
	"moka":    {"#ca9556", "#704b35", "rosettes", "#c8943e"},
	"salem":   {"#55514e", "#eee8d9", "tuxedo", "#c59b46"},
}

func kittenAppearanceServer(parentA, parentB string, serial, index int) map[string]any {
	parents := []string{parentA, parentB}
	sort.Strings(parents)
	parentA, parentB = parents[0], parents[1]
	a, ok := kittenVisualGenesServer[parentA]
	if !ok {
		a = kittenVisualGenesServer["canela"]
	}
	b, ok := kittenVisualGenesServer[parentB]
	if !ok {
		b = kittenVisualGenesServer["nina"]
	}
	source := fmt.Sprintf("%s:%s:%d:%d", parentA, parentB, serial, index)
	seed := uint32(2166136261)
	for i := 0; i < len(source); i++ {
		seed = (seed ^ uint32(source[i])) * 16777619
	}
	choose := func(values []string, shift uint) string { return values[(seed>>shift)%uint32(len(values))] }
	patterns := []string{a.pattern}
	if a.pattern != b.pattern {
		patterns = []string{a.pattern, b.pattern, "patches"}
	}
	return map[string]any{"seed": float64(seed), "coat": choose([]string{a.coat, b.coat}, 0),
		"accent": choose([]string{a.accent, b.accent}, 5), "pattern": choose(patterns, 10),
		"eyes": choose([]string{a.eyes, b.eyes}, 15)}
}

func litterStartAllowedServer(state map[string]any, parents []string) bool {
	if houseLevel(state) < 2 || len(residents(state)) < 2 || len(parents) != 2 || parents[0] == parents[1] {
		return false
	}
	if !includes(residents(state), parents[0]) || !includes(residents(state), parents[1]) ||
		affectionLevel(state, parents[0]) < 2 || affectionLevel(state, parents[1]) < 2 {
		return false
	}
	bonded := 0
	for _, cat := range residents(state) {
		if affectionLevel(state, cat) >= 2 {
			bonded++
		}
	}
	if bonded < 2 {
		return false
	}
	litters, _ := state["litters"].([]any)
	for _, value := range litters {
		litter, _ := value.(map[string]any)
		if litter != nil && litter["completedAt"] == nil {
			return false
		}
	}
	return true
}

func applyLitterActionServer(state, action map[string]any, actionType string, nowMS float64) error {
	litters, _ := state["litters"].([]any)
	if litters == nil {
		litters = []any{}
	}
	if actionType == "litter-start" {
		parentValues, _ := action["parents"].([]any)
		parents := stringsValue(map[string]any{"values": parentValues}, "values")
		if len(parentValues) != 2 || !litterStartAllowedServer(state, parents) || !includes(allCats, parents[0]) || !includes(allCats, parents[1]) {
			return errors.New("action_not_allowed")
		}
		serial := len(litters) + 1
		looks := mapValue(state, "customLooks")
		firstLook, _ := looks[parents[0]].(string)
		secondLook, _ := looks[parents[1]].(string)
		if !includes(allCats, firstLook) {
			firstLook = parents[0]
		}
		if !includes(allCats, secondLook) {
			secondLook = parents[1]
		}
		kittens := make([]any, 3)
		for i := range kittens {
			kittens[i] = map[string]any{"id": fmt.Sprintf("litter-%d-kitten-%d", serial, i+1), "name": fmt.Sprintf("Filhote %d", i+1),
				"appearance": kittenAppearanceServer(firstLook, secondLook, serial, i), "care": []string{}}
		}
		parentsCopy := append([]string(nil), parents...)
		sort.Strings(parentsCopy)
		state["litters"] = append(litters, map[string]any{"id": fmt.Sprintf("litter-%d", serial), "parents": parentsCopy,
			"createdAt": nowMS, "readyAt": nowMS + float64(litterGestationMS), "kittens": kittens})
		return nil
	}
	litterID, _ := action["litter"].(string)
	kittenID, _ := action["kitten"].(string)
	for litterIndex, value := range litters {
		litter, _ := value.(map[string]any)
		if litter == nil || litter["id"] != litterID || litter["completedAt"] != nil {
			continue
		}
		if numberValue(litter, "readyAt") > nowMS {
			return errors.New("action_not_allowed")
		}
		kittens, _ := litter["kittens"].([]any)
		for kittenIndex, kittenValue := range kittens {
			kitten, _ := kittenValue.(map[string]any)
			if kitten == nil || kitten["id"] != kittenID || kitten["adoptedAt"] != nil {
				continue
			}
			if actionType == "litter-care" {
				care, _ := action["care"].(string)
				if !includes([]string{"warm", "feed", "play"}, care) {
					return errors.New("action_not_allowed")
				}
				cares := stringsValue(kitten, "care")
				if includes(cares, care) {
					return errors.New("action_not_allowed")
				}
				kitten["care"] = append(cares, care)
			} else if actionType == "litter-name" {
				name, _ := action["name"].(string)
				name = strings.TrimSpace(name)
				if name == "" {
					return errors.New("action_not_allowed")
				}
				if len([]rune(name)) > 20 {
					name = string([]rune(name)[:20])
				}
				kitten["name"] = name
			} else {
				cares := stringsValue(kitten, "care")
				if len(cares) != 3 || !includes(cares, "warm") || !includes(cares, "feed") || !includes(cares, "play") {
					return errors.New("action_not_allowed")
				}
				kitten["adoptedAt"] = nowMS
				if poem, ok := action["poem"].(string); ok {
					poem = strings.TrimSpace(poem)
					if len([]rune(poem)) > 700 {
						poem = string([]rune(poem)[:700])
					}
					if poem != "" {
						kitten["poem"] = poem
					}
				}
				state["coins"] = numberValue(state, "coins") + 8
			}
			kittens[kittenIndex] = kitten
			litter["kittens"] = kittens
			if actionType == "litter-adopt" {
				complete := true
				for _, candidate := range kittens {
					child, _ := candidate.(map[string]any)
					if child == nil || child["adoptedAt"] == nil {
						complete = false
						break
					}
				}
				if complete {
					litter["completedAt"] = nowMS
				}
			}
			litters[litterIndex] = litter
			state["litters"] = litters
			return nil
		}
	}
	return errors.New("action_not_allowed")
}

func applyCafeUpgradeServer(state map[string]any, action string, nowMS float64) error {
	cafe := mapValue(state, "cafe")
	level := int(numberValue(cafe, "level"))
	coins := numberValue(state, "coins")
	if action == "cafe-unlock" {
		if level != 0 || coins < 500 || !cafeUnlockReadyServer(state) {
			return errors.New("action_not_allowed")
		}
		cafe["level"], cafe["open"] = 1, true
		cafe["crew"], cafe["orders"] = map[string]any{}, []any{}
		cafe["menu"] = []any{map[string]any{"id": "latte", "enabled": true, "price": 14}, map[string]any{"id": "tea", "enabled": true, "price": 10}, map[string]any{"id": "cake", "enabled": true, "price": 16}, map[string]any{"id": "fish-cookie", "enabled": true, "price": 12}}
		cafe["orderSerial"], cafe["lastGuestAt"] = 0, nowMS
		state["coins"] = coins - 500
		return nil
	}
	if level == 1 {
		crew := mapValue(cafe, "crew")
		for _, role := range []string{"service", "discovery"} {
			cat, _ := crew[role].(string)
			if cat == "" || catLevel(state, cat) < 2 || cafeSkillServer(state, role, cat) < 65 {
				return errors.New("action_not_allowed")
			}
		}
		if coins < 900 {
			return errors.New("action_not_allowed")
		}
		cafe["level"], state["coins"] = 2, coins-900
		return nil
	}
	if level == 2 {
		crew := mapValue(cafe, "crew")
		for _, role := range []string{"play", "calm"} {
			cat, _ := crew[role].(string)
			if cat == "" || catLevel(state, cat) < 3 || cafeSkillServer(state, role, cat) < 70 {
				return errors.New("action_not_allowed")
			}
		}
		if coins < 1800 {
			return errors.New("action_not_allowed")
		}
		cafe["level"], state["coins"] = 3, coins-1800
		return nil
	}
	return errors.New("action_not_allowed")
}

func assignCafeWorkerServer(state, action map[string]any) error {
	cafe := mapValue(state, "cafe")
	if numberValue(cafe, "level") < 1 {
		return errors.New("action_not_allowed")
	}
	role, _ := action["role"].(string)
	if !includes([]string{"service", "discovery", "play", "calm"}, role) {
		return errors.New("action_not_allowed")
	}
	cat, _ := action["cat"].(string)
	crew := mapValue(cafe, "crew")
	if cat != "" {
		if !includes(residents(state), cat) {
			return errors.New("action_not_allowed")
		}
		for otherRole, worker := range crew {
			if otherRole != role && worker == cat {
				return errors.New("action_not_allowed")
			}
		}
		crew[role] = cat
	} else {
		delete(crew, role)
	}
	return nil
}

func updateCafeMenuServer(state, action map[string]any) error {
	cafe := mapValue(state, "cafe")
	if numberValue(cafe, "level") < 1 {
		return errors.New("action_not_allowed")
	}
	id, _ := action["item"].(string)
	enabled, ok := action["enabled"].(bool)
	price := numberValue(action, "price")
	if !ok || !includes([]string{"latte", "tea", "cake", "fish-cookie"}, id) || price < 5 || price > 40 || math.Trunc(price) != price {
		return errors.New("action_not_allowed")
	}
	menu, _ := cafe["menu"].([]any)
	found, anyEnabled := false, false
	for _, value := range menu {
		entry, _ := value.(map[string]any)
		if entry == nil {
			continue
		}
		if entry["id"] == id {
			entry["enabled"], entry["price"] = enabled, price
			found = true
		}
		active, _ := entry["enabled"].(bool)
		anyEnabled = anyEnabled || active
	}
	if !found || !anyEnabled {
		return errors.New("action_not_allowed")
	}
	return nil
}

func prepCafeOrderServer(state, action map[string]any, nowMS float64) error {
	cafe := mapValue(state, "cafe")
	opened, _ := cafe["open"].(bool)
	if !opened {
		return errors.New("action_not_allowed")
	}
	orderID, _ := action["order"].(string)
	orders, _ := cafe["orders"].([]any)
	for _, value := range orders {
		order, _ := value.(map[string]any)
		if order == nil || order["id"] != orderID {
			continue
		}
		if numberValue(order, "expiresAt") <= nowMS || numberValue(order, "step") >= 3 {
			return errors.New("action_not_allowed")
		}
		lastAction := numberValue(order, "lastActionAt")
		if lastAction > 0 {
			cooldown := 1200.0
			crew := mapValue(cafe, "crew")
			if worker, _ := crew["play"].(string); worker != "" {
				cooldown = math.Max(450, 1200-float64(int(math.Floor(float64(cafeSkillServer(state, "play", worker))/100))*200))
			}
			if nowMS-lastAction < cooldown {
				return errors.New("action_not_allowed")
			}
		}
		order["step"] = numberValue(order, "step") + 1
		order["lastActionAt"] = nowMS
		return nil
	}
	return errors.New("action_not_allowed")
}

func serveCafeOrderServer(state, action map[string]any, nowMS float64) error {
	cafe := mapValue(state, "cafe")
	opened, _ := cafe["open"].(bool)
	if !opened {
		return errors.New("action_not_allowed")
	}
	orderID, _ := action["order"].(string)
	orders, _ := cafe["orders"].([]any)
	menu, _ := cafe["menu"].([]any)
	for index, value := range orders {
		order, _ := value.(map[string]any)
		if order == nil || order["id"] != orderID {
			continue
		}
		if numberValue(order, "expiresAt") <= nowMS || numberValue(order, "step") < 3 {
			return errors.New("action_not_allowed")
		}
		item, _ := order["item"].(string)
		reward, found := 0.0, false
		for _, entryValue := range menu {
			entry, _ := entryValue.(map[string]any)
			if entry != nil && entry["id"] == item {
				reward = math.Max(0, numberValue(entry, "price")+cafeTipServer(state)-cafeSupplyCost[item])
				found = true
			}
		}
		if !found {
			return errors.New("action_not_allowed")
		}
		state["coins"] = numberValue(state, "coins") + reward
		cafe["orders"] = append(orders[:index], orders[index+1:]...)
		return nil
	}
	return errors.New("action_not_allowed")
}

var cafeSupplyCost = map[string]float64{"latte": 7, "tea": 4, "cake": 8, "fish-cookie": 6}

func advanceStateServer(state map[string]any, now time.Time, returning bool) error {
	// Process passive changes in the same transaction as each command so stale
	// browser snapshots never decide the account's progress or income.
	return advanceCyclesServer(state, now, returning)
}

func advanceCyclesServer(state map[string]any, now time.Time, returning bool) error {
	processedAt := numberValue(state, "processedAt")
	if processedAt <= 0 {
		return errors.New("invalid processed time")
	}
	cycle := int64(numberValue(state, "cycle"))
	nowMS := float64(now.UnixMilli())
	elapsed := nowMS - processedAt
	if elapsed < 0 {
		elapsed = 0
	}
	cycles := int64(math.Floor(math.Min(elapsed, float64(maxOfflineMillis)) / float64(gameCycleMillis)))
	cafe := mapValue(state, "cafe")
	orders, _ := cafe["orders"].([]any)
	activeOrders := make([]any, 0, len(orders))
	for _, value := range orders {
		order, _ := value.(map[string]any)
		if order != nil && numberValue(order, "expiresAt") > nowMS {
			activeOrders = append(activeOrders, value)
		}
	}
	cafe["orders"] = activeOrders
	if cycles < 1 {
		return nil
	}
	processed := processedAt + float64(cycles*gameCycleMillis)
	if elapsed > float64(maxOfflineMillis) {
		processed = nowMS - math.Mod(elapsed, float64(gameCycleMillis))
	}
	layout := mapValue(state, "layout")
	album := mapValue(state, "album")
	attributes := mapValue(state, "attributes")
	wellbeing := mapValue(state, "wellbeing")
	bonusRemainder := numberValue(state, "bonusRemainder")
	propertyBonus := map[string]float64{"home": 0, "tree": 25, "island": 50, "moon": 75, "village": 100, "glass": 125, "snow": 150}[currentPropertyID(state)]
	residentsNow := residents(state)
	visitorsNow := visitors(state)
	lure := mapValue(state, "lureProgress")
	gains := map[string]any{}
	scenesFound := []string{}
	arrivals := []string{}
	eligible := []string{}
	for _, cat := range allVisitors {
		if !includes(residentsNow, cat) && !includes(visitorsNow, cat) && visitorReadyServer(state, cat) && rareVisitorReadyServer(state, cat) {
			eligible = append(eligible, cat)
		}
	}
	for _, cat := range allVisitors {
		if !includes(eligible, cat) {
			delete(lure, cat)
		}
	}
	coins := numberValue(state, "coins")
	startingCoins := coins
	orderSerial := int64(numberValue(cafe, "orderSerial"))
	lastGuest := numberValue(cafe, "lastGuestAt")
	for step := int64(1); step <= cycles; step++ {
		currentCycle := cycle + step
		for _, cat := range residentsNow {
			status := mapValue(wellbeing, cat)
			if _, ok := status["mood"]; !ok {
				status["mood"] = float64(72)
			}
			if _, ok := status["energy"]; !ok {
				status["energy"] = float64(84)
			}
			energy := numberValue(status, "energy")
			mood := numberValue(status, "mood")
			act := activityForServer(cat, layout, int(currentCycle%6), energy, mood)
			applyRoutineServer(status, act.kind)
			if currentCycle%2 == 0 {
				bonusRemainder += propertyBonus
				activityCoins := 1.0
				if act.kind == "play" || act.kind == "climb" {
					activityCoins = 2
				}
				coins += activityCoins + math.Floor(bonusRemainder/100)
				bonusRemainder = math.Mod(bonusRemainder, 100)
			}
			attributePoints, found := attributes[cat].(float64)
			if !found {
				attributePoints = 1
			}
			attributes[cat] = attributePoints + 1
			gains[cat] = numberValue(gains, cat) + 1
			if act.scene != "" {
				if _, ok := album[act.scene]; !ok {
					eventAt := processed - float64(cycles-step)*float64(gameCycleMillis)
					album[act.scene] = eventAt
					coins += sceneRewards[act.scene]
					scenesFound = append(scenesFound, act.scene)
				}
			}
		}
		eventAt := processed - float64(cycles-step)*float64(gameCycleMillis)
		opened, _ := cafe["open"].(bool)
		menu, _ := cafe["menu"].([]any)
		if numberValue(cafe, "level") > 0 && opened && len(activeOrders) < 3 && eventAt-lastGuest >= 30_000 {
			enabled := []map[string]any{}
			for _, value := range menu {
				entry, _ := value.(map[string]any)
				if entry == nil {
					continue
				}
				if active, _ := entry["enabled"].(bool); active {
					enabled = append(enabled, entry)
				}
			}
			if len(enabled) > 0 {
				seed := uint32(int64(eventAt)^(orderSerial+17)) * 2654435761
				item, _ := enabled[int(seed)%len(enabled)]["id"].(string)
				crew := mapValue(cafe, "crew")
				patienceSkill := 0
				for _, role := range []string{"service", "calm"} {
					if cat, _ := crew[role].(string); cat != "" {
						patienceSkill += cafeSkillServer(state, role, cat)
					}
				}
				patienceBonus := math.Min(30_000, float64(patienceSkill*100))
				orderSerial++
				activeOrders = append(activeOrders, map[string]any{"id": fmt.Sprintf("order-%d", orderSerial), "customer": []string{"Lia", "Ravi", "Maya", "Theo", "Bia", "Noah"}[int(seed)%6], "item": item, "createdAt": eventAt, "expiresAt": eventAt + 90_000 + patienceBonus, "step": 0, "lastActionAt": 0})
				lastGuest = eventAt
			}
		}
		for _, cat := range eligible {
			if includes(visitorsNow, cat) {
				continue
			}
			attempt := int(numberValue(lure, cat)) + 1
			visitorIndex := 0
			for index, candidate := range allVisitors {
				if candidate == cat {
					visitorIndex = index
					break
				}
			}
			if attempt >= 3 || visitorRollServer(numberValue(album, "home"), int(currentCycle), visitorIndex) < .34 {
				visitorsNow = append(visitorsNow, cat)
				arrivals = append(arrivals, cat)
				delete(lure, cat)
			} else {
				lure[cat] = attempt
			}
		}
	}
	state["processedAt"], state["cycle"], state["coins"] = processed, float64(cycle+cycles), coins
	state["bonusRemainder"] = bonusRemainder
	putStrings(state, "visitors", visitorsNow)
	cafe["orders"], cafe["orderSerial"], cafe["lastGuestAt"] = activeOrders, float64(orderSerial), lastGuest
	previous, _ := state["recap"].(map[string]any)
	if returning && (coins > startingCoins || len(arrivals) > 0 || previous != nil) {
		oldScenes, _ := previous["scenes"].([]any)
		recapScenes := append([]any{}, oldScenes...)
		for _, scene := range scenesFound {
			recapScenes = append(recapScenes, scene)
		}
		oldGains, _ := previous["gains"].(map[string]any)
		recapGains := map[string]any{}
		for _, cat := range residentsNow {
			recapGains[cat] = numberValue(oldGains, cat) + numberValue(gains, cat)
		}
		recap := map[string]any{"elapsedMs": numberValue(previous, "elapsedMs") + float64(cycles*gameCycleMillis), "coins": numberValue(previous, "coins") + coins - startingCoins, "scenes": recapScenes, "gains": recapGains}
		oldVisitors, _ := previous["visitors"].([]any)
		if len(oldVisitors)+len(arrivals) > 0 {
			recappedVisitors := append([]any{}, oldVisitors...)
			for _, cat := range arrivals {
				recappedVisitors = append(recappedVisitors, cat)
			}
			recap["visitors"] = recappedVisitors
		}
		state["recap"] = recap
	}
	return nil
}

func activityForServer(cat string, layout map[string]any, cycle int, energy, mood float64) serverActivity {
	find := func(item string) bool {
		for _, value := range layout {
			if value == item {
				return true
			}
		}
		return false
	}
	feature := func(item, slot string) bool { return layout[slot] == item }
	place := func(item, kind, scene string) serverActivity {
		if find(item) {
			return serverActivity{kind, scene}
		}
		return serverActivity{"idle", ""}
	}
	if energy <= 50 || mood <= 30 {
		for _, item := range []string{"bed", "pillow", "rug"} {
			if find(item) {
				return serverActivity{"rest", ""}
			}
		}
		return serverActivity{"rest", ""}
	}
	toyInterval := 3
	if mood >= 90 {
		toyInterval = 2
	}
	if find("toy") && cycle%toyInterval == 0 {
		if includes([]string{"canela", "nina", "moka", "salem"}, cat) {
			return serverActivity{"play", "play"}
		}
		if cat == "pingo" {
			return serverActivity{"play", "chase"}
		}
	}
	choose := func(first, second serverActivity, firstItem, secondItem string) serverActivity {
		if cycle%2 == 0 {
			if find(firstItem) {
				return first
			}
			if find(secondItem) {
				return second
			}
		} else {
			if find(secondItem) {
				return second
			}
			if find(firstItem) {
				return first
			}
		}
		return serverActivity{"idle", ""}
	}
	switch cat {
	case "canela":
		return choose(place("steps", "climb", "climb"), place("scratcher", "climb", "high"), "steps", "scratcher")
	case "nina":
		bed := find("bed")
		quiet := feature("bed", "quiet") || feature("bed", "bedroom-2")
		if bed && quiet && cycle%2 == 0 {
			return serverActivity{"rest", "hide"}
		}
		if feature("pillow", "window") {
			return serverActivity{"rest", "sun"}
		}
		if bed && (quiet || !find("pillow")) {
			return serverActivity{"rest", "hide"}
		}
		if find("pillow") {
			return serverActivity{"rest", ""}
		}
		return serverActivity{"idle", ""}
	case "bento":
		return choose(place("bowl", "idle", "snack"), place("steps", "climb", ""), "bowl", "steps")
	case "eclipse":
		return choose(place("puzzle", "play", "puzzle"), place("tunnel", "play", "tunnel"), "puzzle", "tunnel")
	case "nuvem":
		if find("rug") {
			return serverActivity{"rest", "rug"}
		}
		if find("bed") {
			return serverActivity{"rest", ""}
		}
	case "pingo":
		if find("grass") {
			return serverActivity{"idle", "grass"}
		}
		if find("toy") {
			return serverActivity{"play", "chase"}
		}
	case "moka":
		if find("track") {
			return serverActivity{"play", ""}
		}
		if find("toy") {
			return serverActivity{"play", "chase"}
		}
	case "salem":
		if find("pillow") {
			return serverActivity{"rest", ""}
		}
		if find("yarn") {
			return serverActivity{"play", ""}
		}
	}
	return serverActivity{"idle", ""}
}

func applyRoutineServer(status map[string]any, activity string) {
	mood, energy := numberValue(status, "mood"), numberValue(status, "energy")
	moodDelta := -1.0
	if activity == "play" {
		moodDelta = 2
	} else if activity == "rest" {
		moodDelta = 5
	}
	energyDelta := 2.0
	switch activity {
	case "play":
		energyDelta = -5
	case "climb":
		energyDelta = -4
	case "rest":
		energyDelta = 6
	}
	status["mood"] = math.Max(0, math.Min(100, mood+moodDelta))
	status["energy"] = math.Max(0, math.Min(100, energy+energyDelta))
}

func visitorRollServer(seed float64, cycle, index int) float64 {
	a := uint32(uint64(seed))
	b := uint32(cycle+index*149) * 7328747
	value := (a ^ b) * 12582917
	return float64(value^(value>>16)) / 4294967296
}
