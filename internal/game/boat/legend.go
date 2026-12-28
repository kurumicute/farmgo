package boat

// 🌠 傳說海域與深海魚群動向的規則（Go 版新增，2026-12-28 使用者要求，設計見「傳說海域_流程圖.md」）。
//
//   - 出航：只能組隊（一個人也能開船），最多 LegendConfig.MaxCrew 人；船長要漁船 Lv.6 星海方舟或 1 張 🎫 出航券（傳說海域），
//     船員農場 Lv.CrewLevel。算在每天的出航次數裡，而且每人每天只能去 1 次（算出發那一天）。
//   - 👁️ 魚影：拋竿前先抽好（RollShadowRarity），存在漁船狀態；釣到、跑掉、放棄後才換下一個。上鉤後自己放棄，下一個一定是普通魚。
//   - 🌌 星光：三種釣法沒有對錯，上岸時亮起來售價變多、暗下去變少（Bet、Roll）；🎈 浮釣固定 ×1。
//   - 🔮 共鳴：釣上來 +1，滿 Combo 格時下一個魚影至少史詩；跑掉不加也不歸零。
//   - 🌠 星海龍骨（漁船 Lv.6 的素材）：漁船 Lv.5 以下在深海、傳說海域釣到魚時掉落，有保底，每天最多 KeelPerDay 個。
//   - 🌀 深海的魚群動向：每 SchoolMinutes 分鐘換一次，用對釣法稀有、史詩比較多，上鉤也比較快；沒用對只會慢一點。

import (
	"slices"
	"time"

	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

// LegendConfig 傳說海域與深海魚群動向的設定（管理網站「釣魚深化」卡片調整）。
type LegendConfig struct {
	Fee       int // 出航費
	Pulls     int // 多拉幾下（預設和深海一樣是 2：2026-12-28 使用者要求釣魚時間和深海差不多）
	Dodges    int // 多幾次竄動
	StormBP   int // 暴風天的傳說魚機率（萬分比）
	MaxCrew   int // 最多幾個人（含船長）
	CrewLevel int // 船員的農場等級
	Combo     int // 🔮 共鳴幾格換一個史詩以上的魚影（0 = 關掉）
	// 🌌 星光，依釣法的順序（浮釣、底釣、路亞）：亮起來的機率 %、亮起來和暗下去時售價變成幾 %
	BetPct, BetWin, BetLose []int
	// 🌠 星海龍骨
	KeelQty    int
	KeelBP     int
	KeelPity   int
	KeelPerDay int
	// 🌀 深海的魚群動向
	SchoolMinutes int // 幾分鐘換一次
	MatchRareBP   int // 用對釣法：稀有 +（萬分比）
	MatchEpicBP   int // 用對釣法：史詩 +（萬分比）
	MatchWaitPct  int // 用對釣法：上鉤等待 −%
	MissWaitPct   int // 沒用對：上鉤等待 +%
}

func legendDefaults() featurecfg.Value {
	return featurecfg.Value{
		"legend_bp":  []int{4_500, 3_500, 1_650, 350},
		"legend_fee": 30_000, "legend_pulls": 2, "legend_dodges": 1, "legend_storm_bp": 450, "legend_max_crew": 4,
		"legend_crew_level": 13, "legend_combo": 5,
		"legend_bet_pct": []int{100, 50, 20}, "legend_bet_win": []int{100, 160, 400}, "legend_bet_lose": []int{100, 50, 30},
		"keel_qty": 25, "keel_bp": 300, "keel_pity": 40, "keel_per_day": 2,
		"abyss_school_minutes": 5, "abyss_match_rare_bp": 500, "abyss_match_epic_bp": 500, "abyss_match_wait_pct": 10,
		"abyss_miss_wait_pct": 20,
	}
}

func parseLegend(merged featurecfg.Value) (LegendConfig, error) {
	var c LegendConfig
	var err error
	for _, f := range []intField{
		{"legend_fee", "傳說海域的出航費", 0, priceMax, &c.Fee},
		{"legend_pulls", "傳說海域多拉幾下", 0, 10, &c.Pulls},
		{"legend_dodges", "傳說海域多幾次竄動", 0, 5, &c.Dodges},
		{"legend_storm_bp", "傳說海域暴風天的傳說魚機率（萬分比）", 0, 10_000, &c.StormBP},
		{"legend_max_crew", "傳說海域最多幾個人（含船長）", 1, 10, &c.MaxCrew},
		{"legend_crew_level", "傳說海域船員的農場等級", 1, 100, &c.CrewLevel},
		{"legend_combo", "共鳴幾格換一個史詩以上的魚影（0 = 關掉）", 0, 100, &c.Combo},
		{"keel_qty", "星海方舟要的星海龍骨", 0, 999, &c.KeelQty},
		{"keel_bp", "星海龍骨掉落機率（萬分比）", 0, 10_000, &c.KeelBP},
		{"keel_pity", "星海龍骨保底（條）", 1, 10_000, &c.KeelPity},
		{"keel_per_day", "星海龍骨每天最多幾個", 0, 1_000, &c.KeelPerDay},
		{"abyss_school_minutes", "深海魚群幾分鐘換一次地方", 1, 1_440, &c.SchoolMinutes},
		{"abyss_match_rare_bp", "深海用對釣法：稀有 +（萬分比）", 0, 10_000, &c.MatchRareBP},
		{"abyss_match_epic_bp", "深海用對釣法：史詩 +（萬分比）", 0, 10_000, &c.MatchEpicBP},
		{"abyss_match_wait_pct", "深海用對釣法：上鉤等待 −%", 0, 80, &c.MatchWaitPct},
		{"abyss_miss_wait_pct", "深海沒用對釣法：上鉤等待 +%", 0, 500, &c.MissWaitPct},
	} {
		if *f.ptr, err = featurecfg.IntValue(merged[f.key], f.label, f.low, f.high); err != nil {
			return c, err
		}
	}
	for _, f := range []struct {
		key, label string
		low, high  int
		ptr        *[]int
	}{
		{"legend_bet_pct", "傳說海域星光亮起來的機率（%）", 0, 100, &c.BetPct},
		{"legend_bet_win", "傳說海域星光亮起來時的售價（%）", 1, 2_000, &c.BetWin},
		{"legend_bet_lose", "傳說海域星光暗下去時的售價（%）", 1, 2_000, &c.BetLose},
	} {
		if *f.ptr, err = featurecfg.IntList(merged[f.key], f.label, f.low, f.high, len(fishing.Methods), len(fishing.Methods)); err != nil {
			return c, err
		}
	}
	return c, nil
}

func encodeLegend(c LegendConfig, out featurecfg.Value) {
	for k, v := range map[string]int{
		"legend_fee": c.Fee, "legend_pulls": c.Pulls, "legend_dodges": c.Dodges, "legend_storm_bp": c.StormBP,
		"legend_max_crew": c.MaxCrew, "legend_crew_level": c.CrewLevel, "legend_combo": c.Combo,
		"keel_qty": c.KeelQty, "keel_bp": c.KeelBP, "keel_pity": c.KeelPity, "keel_per_day": c.KeelPerDay,
		"abyss_school_minutes": c.SchoolMinutes, "abyss_match_rare_bp": c.MatchRareBP, "abyss_match_epic_bp": c.MatchEpicBP,
		"abyss_match_wait_pct": c.MatchWaitPct, "abyss_miss_wait_pct": c.MissWaitPct,
	} {
		out[k] = v
	}
	out["legend_bet_pct"], out["legend_bet_win"], out["legend_bet_lose"] = c.BetPct, c.BetWin, c.BetLose
}

// ---------- 每天 1 次 ----------

// LegendVisited 今天（台灣時間）已經去過傳說海域。
func (s State) LegendVisited(now time.Time) bool {
	return s.LegendDay != "" && s.LegendDay == DayKey(now)
}

func legendVisitedError() error {
	return gameerr.Validationf("🌠 今天已經去過傳說海域了（每天 1 次，台灣時間 00:00 重置），還是可以去外海、深海。")
}

// MaxCrew 去這個釣點的船最多幾個人（含船長）。
func MaxCrew(spot int) int {
	c := Current()
	if spot == fishing.SpotLegend {
		return min(c.Party.MaxCrew, c.Legend.MaxCrew)
	}
	return c.Party.MaxCrew
}

// ---------- 星海龍骨 ----------

// KeelLeft 今天還能掉幾個星海龍骨（漁船已經是最高級時用不到，回傳 0）。
func (s State) KeelLeft(now time.Time) int {
	if s.Level >= LevelLegend {
		return 0
	}
	got := 0
	if s.KeelDay == DayKey(now) {
		got = s.KeelToday
	}
	return max(0, Current().Legend.KeelPerDay-got)
}

// DropKeel 在深海、傳說海域釣到魚時擲星海龍骨：今天的份拿完了就不掉，也不累積保底。
func (s *State) DropKeel(spot int, now time.Time, rng func() float64) bool {
	if (spot != fishing.SpotAbyss && spot != fishing.SpotLegend) || s.KeelLeft(now) <= 0 {
		return false
	}
	c := Current().Legend
	if s.KeelMiss+1 < c.KeelPity && rng()*10_000 >= float64(c.KeelBP) {
		s.KeelMiss++
		return false
	}
	if day := DayKey(now); s.KeelDay != day {
		s.KeelDay, s.KeelToday = day, 0
	}
	s.KeelMiss = 0
	s.KeelToday++
	return true
}

// ---------- 魚影 ----------

// Shadow 傳說海域目前的魚影：只決定稀有度，釣到哪一種魚看用哪種釣法。
type Shadow struct {
	Rarity string `json:"rarity"`
}

// Bet 傳說海域一種釣法的星光：亮起來的機率 %，亮起來、暗下去時售價變成幾 %。
type Bet struct{ Pct, Win, Lose int }

// BetOf 這種釣法的星光。
func BetOf(method string) Bet {
	c := Current().Legend
	i := max(0, slices.Index(fishing.Methods, method))
	return Bet{c.BetPct[i], c.BetWin[i], c.BetLose[i]}
}

// Sure 魚價固定不變，不用看星光。
func (b Bet) Sure() bool { return b.Pct >= 100 && b.Win == 100 }

// Roll 釣上來時星光亮不亮：回傳有沒有亮起來、售價變成幾 %。
func (b Bet) Roll(rng func() float64) (won bool, pct int) {
	if rng()*100 < float64(b.Pct) {
		return true, b.Win
	}
	return false, b.Lose
}

// ShadowRoll 抽魚影的條件。
type ShadowRoll struct {
	Effects   fishing.Effects // 魚餌、天氣、活動、小鳥、學院的稀有度加成
	HasLegend bool            // 現在有傳說魚可以釣
	BigTide   bool            // 大漁汛：不會出現普通魚影
	GaveUp    bool            // 上一條上鉤後自己放棄：一定是普通魚，不會用掉道具和共鳴
}

// ComboFull 共鳴滿了：下一個魚影至少史詩。
func (s State) ComboFull() bool {
	combo := Current().Legend.Combo
	return combo > 0 && s.Resonance >= combo
}

// RollShadowRarity 抽下一個魚影的稀有度，並用掉相關的效果。同時有好幾個保證時只用一個，其他留到之後：
// 共鳴滿 → 🌟 幸運浮標 → 🐦 海鷗指路。🐟 魚群經過在共鳴滿、用幸運浮標、大漁汛時不扣次數。
func (s *State) RollShadowRarity(o ShadowRoll, now time.Time, rng func() float64) string {
	low := "common"
	if o.BigTide {
		low = "rare"
	}
	if o.GaveUp {
		return low
	}
	c := Current()
	full, float := s.ComboFull(), false
	if full {
		s.Resonance = 0
	} else if s.LuckyFloat {
		s.LuckyFloat, float = false, true
	}
	var ci CastItems
	if now.Before(s.LampUntil) {
		ci.EpicBP, ci.LegendBP = c.LampEpicBP, c.LampLegendBP
	}
	if s.SchoolLeft > 0 && !full && !float && !o.BigTide {
		s.SchoolLeft--
		ci.RareBP += c.Events.SchoolRareBP
		ci.EpicBP += c.Events.SchoolEpicBP
	}
	rarityBP := map[string]int{}
	for k, v := range c.RarityBP[fishing.SpotLegend] {
		rarityBP[k] = v
	}
	if o.BigTide {
		rarityBP["common"] = 0
	}
	rarity := RollSeaRarity(rarityBP, ci.Effects(o.Effects), s.SeaLegendBP(fishing.SpotLegend), o.HasLegend, rng)
	switch {
	case full || float:
		return FloatRarity(rarity)
	case s.GullNext && !o.BigTide: // 大漁汛本來就沒有普通魚影：留到之後
		s.GullNext = false
		return GullRarity(rarity)
	}
	return rarity
}

// ShadowUpgradable 幸運浮標能不能用在現在的魚影（史詩、傳說的魚影用了也不會更好）。
func (s State) ShadowUpgradable() bool {
	return s.Shadow == nil || s.Shadow.Rarity == "common" || s.Shadow.Rarity == "rare"
}

// ---------- 熟練度 ----------

// AddMastery 釣上來（深海要跟對魚群動向）：這種釣法的熟練度 +1，回傳新的次數。
func (s *State) AddMastery(method string) int {
	if s.Mastery == nil {
		s.Mastery = map[string]int{}
	}
	s.Mastery[method]++
	return s.Mastery[method]
}

// ---------- 深海的魚群動向 ----------

// School 深海現在的魚群動向（適合的釣法）與換地方的時間；不是在深海出航時 method 是 ""。
func (s State) School(now time.Time) (method string, until time.Time) {
	if s.SpotAt(now) != fishing.SpotAbyss {
		return "", time.Time{}
	}
	return fishing.SchoolAt(s.TripStart, now, time.Duration(Current().Legend.SchoolMinutes)*time.Minute)
}

// SchoolEffects 用對釣法時的稀有度加成（回傳新的 map）。
func SchoolEffects(effects fishing.Effects, matched bool) fishing.Effects {
	if !matched {
		return effects
	}
	c := Current().Legend
	return CastItems{RareBP: c.MatchRareBP, EpicBP: c.MatchEpicBP}.Effects(effects)
}

// SchoolBitePct 深海用對／沒用對釣法的上鉤加速 %。
func SchoolBitePct(matched bool) int {
	c := Current().Legend
	if matched {
		return c.MatchWaitPct
	}
	return -c.MissWaitPct
}

// ---------- 魚餌 ----------

// JigCode 鐵板假餌：出航用路亞時要裝的假餌。
const JigCode = "lure_jig"

// ChooseMethod 這個釣點要先選釣法再拋竿（🌀 深海、🌠 傳說海域）。
func ChooseMethod(spot int) bool { return spot == fishing.SpotAbyss || spot == fishing.SpotLegend }

// LegendBaitError 去傳說海域要帶兩種餌：路亞用的鐵板假餌、浮釣和底釣用的深海誘餌或龍涎香餌（可以時回傳 nil）。
func LegendBaitError(jigs, baits int) error {
	switch {
	case jigs <= 0:
		return gameerr.Validationf("🌠 去傳說海域要帶 🪝 鐵板假餌（路亞用），請到釣具商店購買。")
	case baits <= 0:
		return gameerr.Validationf("🌠 去傳說海域要帶 🦑 深海誘餌或 🐉 龍涎香餌（浮釣、底釣用），請到釣具商店購買。")
	}
	return nil
}

// LegendBaitWarn 魚餌少於這個數量時，出航頁先提醒（不擋）。
const LegendBaitWarn = 60
