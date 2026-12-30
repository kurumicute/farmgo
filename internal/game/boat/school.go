package boat

// 🧭 魚群動向（2026-12-28 只有 🌀 深海；2026-12-30 使用者要求「換釣法沒有機率加成好像也沒必要，給釣法加點玩法」，🌊 海岸、🌊 外海也有）。
//
//   - 魚群每隔幾分鐘換一次地方，用跟得上的釣法：稀有、史詩比較多，上鉤比較快，拉扯時還能用 1 次那種釣法的絕招。
//   - 海岸、外海沒跟對時和以前一樣，沒有損失；深海沒跟對會慢一點。
//   - 海岸依台灣時間換（同一時間大家看到的都一樣）；出航依出發時間換（同一艘船看到的都一樣）。
//   - 小溪沒有魚群動向；傳說海域看魚影（legend.go）。

import (
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
)

// School 一個釣點的魚群動向。
type School struct {
	Minutes int // 幾分鐘換一次地方
	RareBP  int // 跟對：稀有 +（萬分比）
	EpicBP  int // 跟對：史詩 +（萬分比）
	WaitPct int // 跟對：上鉤等待 −%
	MissPct int // 沒跟對：上鉤等待 +%
}

// nearSpots 設定清單的順序。
var nearSpots = []int{fishing.SpotCoast, fishing.SpotOffshore}

func schoolDefaults() featurecfg.Value {
	return featurecfg.Value{
		"near_school_minutes": []int{10, 5}, "near_match_rare_bp": []int{500, 500}, "near_match_epic_bp": []int{300, 500},
		"near_match_wait_pct": []int{10, 10}, "school_skills": 1,
	}
}

// parseSchools 海岸、外海的魚群動向（深海的設定在 legend.go，2026-12-28 就有了）。
func parseSchools(merged featurecfg.Value, c *LegendConfig) error {
	near := make([]School, len(nearSpots))
	for _, f := range []struct {
		key, label string
		low, high  int
		set        func(s *School, n int)
	}{
		{"near_school_minutes", "海岸、外海魚群幾分鐘換一次地方", 1, 1_440, func(s *School, n int) { s.Minutes = n }},
		{"near_match_rare_bp", "海岸、外海跟對釣法：稀有 +（萬分比）", 0, 10_000, func(s *School, n int) { s.RareBP = n }},
		{"near_match_epic_bp", "海岸、外海跟對釣法：史詩 +（萬分比）", 0, 10_000, func(s *School, n int) { s.EpicBP = n }},
		{"near_match_wait_pct", "海岸、外海跟對釣法：上鉤等待 −%", 0, 80, func(s *School, n int) { s.WaitPct = n }},
	} {
		list, err := featurecfg.IntList(merged[f.key], f.label, f.low, f.high, len(nearSpots), len(nearSpots))
		if err != nil {
			return err
		}
		for i := range near {
			f.set(&near[i], list[i])
		}
	}
	c.Schools = map[int]School{fishing.SpotAbyss: {c.SchoolMinutes, c.MatchRareBP, c.MatchEpicBP, c.MatchWaitPct, c.MissWaitPct}}
	for i, spot := range nearSpots {
		c.Schools[spot] = near[i]
	}
	var err error
	c.SchoolSkills, err = featurecfg.IntValue(merged["school_skills"], "跟對魚群時拉扯能用幾次絕招", 0, 5)
	return err
}

func encodeSchools(c LegendConfig, out featurecfg.Value) {
	var minutes, rare, epic, wait []int
	for _, spot := range nearSpots {
		s := c.Schools[spot]
		minutes, rare, epic, wait = append(minutes, s.Minutes), append(rare, s.RareBP), append(epic, s.EpicBP), append(wait, s.WaitPct)
	}
	out["near_school_minutes"], out["near_match_rare_bp"], out["near_match_epic_bp"], out["near_match_wait_pct"] = minutes, rare, epic, wait
	out["school_skills"] = c.SchoolSkills
}

// SchoolOf 這個釣點的魚群動向設定；沒有魚群動向時 ok = false。
func SchoolOf(spot int) (School, bool) {
	s, ok := Current().Legend.Schools[spot]
	return s, ok
}

// AimAt 這個釣點的拋竿按鈕是 3 顆釣法（🌊 海岸、外海、🌀 深海看魚群動向，🌠 傳說海域看魚影）；小溪沒有。
func AimAt(spot int) bool {
	_, ok := SchoolOf(spot)
	return ok || spot == fishing.SpotLegend
}

// School 現在的魚群動向（適合的釣法）與換地方的時間；沒有魚群動向的釣點 method 是 ""。
func (s State) School(now time.Time) (method string, until time.Time) {
	spot := s.SpotAt(now)
	c, ok := SchoolOf(spot)
	if !ok {
		return "", time.Time{}
	}
	start := s.TripStart
	if !IsSea(spot) { // 海岸：從台灣時間 00:00 算起
		y, m, d := now.In(clock.TaipeiTZ).Date()
		start = time.Date(y, m, d, 0, 0, 0, 0, clock.TaipeiTZ)
	}
	return fishing.SchoolAt(start, now, time.Duration(c.Minutes)*time.Minute)
}

// SchoolEffects 用對釣法時的稀有度加成（回傳新的 map）。
func SchoolEffects(spot int, effects fishing.Effects, matched bool) fishing.Effects {
	c, ok := SchoolOf(spot)
	if !matched || !ok {
		return effects
	}
	return CastItems{RareBP: c.RareBP, EpicBP: c.EpicBP}.Effects(effects)
}

// SchoolBitePct 用對／沒用對釣法的上鉤加速 %。
func SchoolBitePct(spot int, matched bool) int {
	c, _ := SchoolOf(spot)
	if matched {
		return c.WaitPct
	}
	return -c.MissPct
}
