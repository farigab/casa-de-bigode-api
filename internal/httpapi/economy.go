package httpapi

var furnitureCosts = map[string]float64{
	"scratcher": 0, "pillow": 0, "bed": 55, "toy": 38, "bowl": 48, "steps": 80,
	"tunnel": 90, "rug": 108, "puzzle": 128, "grass": 165, "bench": 48, "water": 44,
	"crate": 36, "lantern": 68, "planter": 82, "stool": 76, "cardboard": 24, "yarn": 30,
	"hammock": 74, "mat": 96, "track": 115, "feeder": 130, "tower": 175, "bell": 190,
}

var propertyCosts = map[string]float64{
	"tree": 50_000, "island": 120_000, "moon": 250_000, "village": 500_000,
	"glass": 750_000, "snow": 1_000_000,
}

var sceneRewards = map[string]float64{
	"home": 0, "high": 6, "sun": 10, "hide": 10, "play": 12, "bond": 6, "climb": 14,
	"snack": 12, "tunnel": 14, "puzzle": 18, "rug": 15, "grass": 20, "chase": 20,
	"memory-canela": 12, "memory-nina": 12, "memory-bento": 12, "memory-eclipse": 12,
	"memory-nuvem": 12, "memory-pingo": 12, "memory-moka": 12, "memory-salem": 12,
}
