package boat

// 隨機事件（2026-12-21 釣魚深化 v6，第 5-1 批）：海岸以上手動釣到魚時擲骰（小溪、自動釣魚機不會觸發）。
// 觸發後依權重抽一個事件：好事件 10 個、壞事件 4 個；順風、引擎故障只在出航中，順風每次出航最多 1 次。
// 「接下來 N 竿」「N 分鐘內」的效果記在漁船狀態，拋竿時和船上道具一起套用（Cast）。

import (
	"time"

	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/numfmt"
)

// 事件代碼（EventOrder 的順序對應設定的 event_weights）。
const (
	EvChest    = "chest"    // 💰 漂流寶箱：撿到金幣
	EvTourist  = "tourist"  // 🛥️ 觀光客買魚：剛釣到的魚可以用 1.5 倍賣掉
	EvDolphin  = "dolphin"  // 🐬 海豚帶路：接下來 5 竿上鉤 −50%
	EvSchool   = "school"   // 🐟 魚群經過：接下來 5 竿稀有、史詩機率提高
	EvGull     = "gull"     // 🐦 海鷗指路：下一竿至少稀有
	EvDealer   = "dealer"   // 🧑‍🍳 漁市大盤商：10 分鐘內售價 +15%
	EvNet      = "net"      // 🕸️ 網子纏到魚：多 1 條普通或稀有魚
	EvRainbow  = "rainbow"  // 🌈 彩虹：下一竿品相直接 ⭐⭐⭐
	EvHotHand  = "hot_hand" // 🔥 手感正好：連竿 +3
	EvTailwind = "tailwind" // ⛵ 順風：這次出航 +5 分鐘（出航中，每次最多 1 次）
	EvSeaLion  = "sea_lion" // 🦭 海獅搶魚：剛釣到的魚售價 −40%
	EvWave     = "wave"     // 🌊 大浪：魚餌被沖走 5 個
	EvJelly    = "jelly"    // 🪼 水母群：接下來 5 竿上鉤 +50%
	EvEngine   = "engine"   // 🔧 引擎故障：付修理費（出航中）
)

// EventOrder 事件的順序（前 10 個是好事件）。
var EventOrder = []string{EvChest, EvTourist, EvDolphin, EvSchool, EvGull, EvDealer, EvNet, EvRainbow, EvHotHand, EvTailwind,
	EvSeaLion, EvWave, EvJelly, EvEngine}

var eventLabels = map[string]string{EvChest: "💰 漂流寶箱", EvTourist: "🛥️ 觀光客買魚", EvDolphin: "🐬 海豚帶路", EvSchool: "🐟 魚群經過",
	EvGull: "🐦 海鷗指路", EvDealer: "🧑‍🍳 漁市大盤商", EvNet: "🕸️ 網子纏到魚", EvRainbow: "🌈 彩虹", EvHotHand: "🔥 手感正好",
	EvTailwind: "⛵ 順風", EvSeaLion: "🦭 海獅搶魚", EvWave: "🌊 大浪", EvJelly: "🪼 水母群", EvEngine: "🔧 引擎故障"}

// EventLabel 表情＋名稱。
func EventLabel(code string) string { return eventLabels[code] }

// GoodEvent 是不是好事件。
func GoodEvent(code string) bool {
	for _, c := range EventOrder[:10] {
		if c == code {
			return true
		}
	}
	return false
}

// tripOnly 只在出航中發生的事件。
func tripOnly(code string) bool { return code == EvTailwind || code == EvEngine }

// EventConfig 隨機事件的設定（漁船設定的一部分）。
type EventConfig struct {
	CoastBP         int   // 海岸每條魚觸發的機率（萬分比）
	TripBP          int   // 出航每條魚觸發的機率
	Weights         []int // 依 EventOrder
	ChestGold       []int // 漂流寶箱金幣：海岸、外海、深海各一組（最少、最多），共 6 個
	TouristPct      int   // 觀光客出價（售價的 %）
	DolphinCasts    int
	DolphinPct      int // 上鉤等待 −%
	SchoolCasts     int
	SchoolRareBP    int
	SchoolEpicBP    int
	DealerMinutes   int
	DealerPct       int // 售價 +%
	HotHand         int // 連竿 +N
	TailwindMinutes int
	SeaLionPct      int // 售價 −%
	WaveBait        int // 沖走幾個魚餌
	JellyCasts      int
	JellyPct        int   // 上鉤等待 +%
	EngineFees      []int // 修理費：外海、深海
	// 🎲 遭遇（2026-12-28，encounters.go）
	EncounterBP      []int // 每條魚遇到的機率（萬分比）：小溪、海岸、外海與深海、傳說海域
	EncounterWeights []int // 依 EncounterOrder
	EncounterGold    []int // 遭遇的金幣：小溪、海岸、外海、深海各一組（最少、最多），共 8 個
}

func eventDefaults() featurecfg.Value {
	out := featurecfg.Value{
		"event_coast_bp": 150, "event_trip_bp": 400,
		"event_weights":     []int{12, 10, 12, 10, 8, 8, 10, 8, 8, 6, 8, 8, 6, 6},
		"event_chest_gold":  []int{1_300, 3_900, 5_200, 13_000, 7_800, 19_500},
		"event_tourist_pct": 150, "event_dolphin_casts": 5, "event_dolphin_pct": 50,
		"event_school_casts": 5, "event_school_rare_bp": 2_000, "event_school_epic_bp": 500,
		"event_dealer_minutes": 10, "event_dealer_pct": 15, "event_hot_hand": 3, "event_tailwind_minutes": 5,
		"event_sea_lion_pct": 40, "event_wave_bait": 5, "event_jelly_casts": 5, "event_jelly_pct": 50,
		"event_engine_fees": []int{1_500, 4_000},
	}
	for k, v := range encounterDefaults() {
		out[k] = v
	}
	return out
}

func parseEvents(merged featurecfg.Value) (EventConfig, error) {
	var e EventConfig
	var err error
	if e.Weights, err = featurecfg.IntList(merged["event_weights"], "隨機事件權重（14 個）", 0, 10_000, len(EventOrder), len(EventOrder)); err != nil {
		return e, err
	}
	if e.ChestGold, err = featurecfg.IntList(merged["event_chest_gold"], "漂流寶箱金幣（海岸、外海、深海的最少與最多）", 0, priceMax, 6, 6); err != nil {
		return e, err
	}
	for i := 0; i < 6; i += 2 {
		if e.ChestGold[i] > e.ChestGold[i+1] {
			return e, gameerr.Validationf("漂流寶箱金幣的最少不能比最多大。")
		}
	}
	if e.EngineFees, err = featurecfg.IntList(merged["event_engine_fees"], "引擎故障修理費（外海、深海）", 0, priceMax, 2, 2); err != nil {
		return e, err
	}
	for _, f := range []intField{
		{"event_coast_bp", "海岸隨機事件機率（萬分比）", 0, 10_000, &e.CoastBP},
		{"event_trip_bp", "出航隨機事件機率（萬分比）", 0, 10_000, &e.TripBP},
		{"event_tourist_pct", "觀光客出價（售價的 %）", 100, 1_000, &e.TouristPct},
		{"event_dolphin_casts", "海豚帶路幾竿", 1, 100, &e.DolphinCasts},
		{"event_dolphin_pct", "海豚帶路上鉤等待 −%", 0, 80, &e.DolphinPct},
		{"event_school_casts", "魚群經過幾竿", 1, 100, &e.SchoolCasts},
		{"event_school_rare_bp", "魚群經過稀有 +（萬分比）", 0, 10_000, &e.SchoolRareBP},
		{"event_school_epic_bp", "魚群經過史詩 +（萬分比）", 0, 10_000, &e.SchoolEpicBP},
		{"event_dealer_minutes", "漁市大盤商幾分鐘", 1, 1440, &e.DealerMinutes},
		{"event_dealer_pct", "漁市大盤商售價 +%", 0, 200, &e.DealerPct},
		{"event_hot_hand", "手感正好連竿 +", 0, 50, &e.HotHand},
		{"event_tailwind_minutes", "順風出航 +分鐘", 0, 120, &e.TailwindMinutes},
		{"event_sea_lion_pct", "海獅搶魚售價 −%", 0, 100, &e.SeaLionPct},
		{"event_wave_bait", "大浪沖走幾個魚餌", 0, 100, &e.WaveBait},
		{"event_jelly_casts", "水母群幾竿", 1, 100, &e.JellyCasts},
		{"event_jelly_pct", "水母群上鉤等待 +%", 0, 500, &e.JellyPct},
	} {
		if *f.ptr, err = featurecfg.IntValue(merged[f.key], f.label, f.low, f.high); err != nil {
			return e, err
		}
	}
	err = parseEncounters(merged, &e)
	return e, err
}

func encodeEvents(e EventConfig, out featurecfg.Value) {
	for k, v := range map[string]any{
		"event_coast_bp": e.CoastBP, "event_trip_bp": e.TripBP, "event_weights": e.Weights, "event_chest_gold": e.ChestGold,
		"event_tourist_pct": e.TouristPct, "event_dolphin_casts": e.DolphinCasts, "event_dolphin_pct": e.DolphinPct,
		"event_school_casts": e.SchoolCasts, "event_school_rare_bp": e.SchoolRareBP, "event_school_epic_bp": e.SchoolEpicBP,
		"event_dealer_minutes": e.DealerMinutes, "event_dealer_pct": e.DealerPct, "event_hot_hand": e.HotHand,
		"event_tailwind_minutes": e.TailwindMinutes, "event_sea_lion_pct": e.SeaLionPct, "event_wave_bait": e.WaveBait,
		"event_jelly_casts": e.JellyCasts, "event_jelly_pct": e.JellyPct, "event_engine_fees": e.EngineFees,
		"encounter_bp": e.EncounterBP, "encounter_weights": e.EncounterWeights, "encounter_gold": e.EncounterGold,
	} {
		out[k] = v
	}
}

// RollEvent 釣到魚時擲隨機事件（小溪沒有；傳說海域只有可以自己選的遭遇）：回傳事件代碼，沒發生為 ""。
func (s State) RollEvent(spot int, rng func() float64) string {
	if spot == fishing.SpotCreek || spot == fishing.SpotLegend {
		return ""
	}
	c := Current().Events
	trip := IsSea(spot)
	bp := c.CoastBP
	if trip {
		bp = c.TripBP
	}
	if rng()*10_000 >= float64(bp) {
		return ""
	}
	weights := make([]int, len(EventOrder))
	total := 0
	for i, code := range EventOrder {
		w := c.Weights[i]
		if tripOnly(code) && !trip || code == EvTailwind && s.TailwindUsed() {
			w = 0
		}
		weights[i] = w
		total += w
	}
	if total <= 0 {
		return ""
	}
	r := rng() * float64(total)
	for i, w := range weights {
		if r < float64(w) {
			return EventOrder[i]
		}
		r -= float64(w)
	}
	return ""
}

// TailwindUsed 這次出航已經順風過。
func (s State) TailwindUsed() bool {
	return !s.TailwindTrip.IsZero() && s.TailwindTrip.Equal(s.TripStart)
}

// ChestGold 漂流寶箱的金幣（依釣點）。
func ChestGold(spot int, rng func() float64) int {
	g := Current().Events.ChestGold
	i := 0
	switch spot {
	case fishing.SpotOffshore:
		i = 2
	case fishing.SpotAbyss, fishing.SpotLegend: // 傳說海域和深海相同
		i = 4
	}
	lo, hi := g[i], g[i+1]
	return lo + int(rng()*float64(hi-lo+1))
}

// EngineFee 引擎故障的修理費（外海、深海；傳說海域和深海相同）。
func EngineFee(spot int) int {
	if spot != fishing.SpotOffshore {
		return Current().Events.EngineFees[1]
	}
	return Current().Events.EngineFees[0]
}

// SeaLionPrice 海獅咬過的售價。
func SeaLionPrice(price int) int {
	return numfmt.Round(float64(price) * float64(100-Current().Events.SeaLionPct) / 100)
}

// TouristPrice 觀光客的出價。
func TouristPrice(price int) int {
	return numfmt.Round(float64(price) * float64(Current().Events.TouristPct) / 100)
}

// StreakCap 連竿加成到上限時的連竿數（手感正好不會超過；每竿加成是 0 時不限制）。
func StreakCap() int {
	c := Current()
	if c.StreakPct <= 0 {
		return 1 << 30
	}
	return (c.StreakMax + c.StreakPct - 1) / c.StreakPct
}

// ApplyEvent 把「接下來 N 竿」「N 分鐘內」的效果記進狀態（金幣、魚、魚餌由服務層處理）。
func (s *State) ApplyEvent(code string, now time.Time) {
	c := Current().Events
	switch code {
	case EvDolphin:
		s.DolphinLeft = c.DolphinCasts
	case EvJelly:
		s.JellyLeft = c.JellyCasts
	case EvSchool:
		s.SchoolLeft = c.SchoolCasts
	case EvGull:
		s.GullNext = true
	case EvRainbow:
		s.RainbowNext = true
	case EvDealer:
		start := now
		if now.Before(s.DealerUntil) {
			start = s.DealerUntil
		}
		s.DealerUntil = start.Add(time.Duration(c.DealerMinutes) * time.Minute)
	case EvHotHand:
		if limit := StreakCap(); s.Streak < limit {
			s.Streak = min(limit, s.Streak+c.HotHand)
		}
	case EvTailwind:
		s.TailwindTrip = s.TripStart
	}
}

// GullRarity 海鷗指路：普通改成稀有。
func GullRarity(rarity string) string {
	if rarity == "common" {
		return "rare"
	}
	return rarity
}
