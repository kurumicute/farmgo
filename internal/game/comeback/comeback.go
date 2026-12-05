// Package comeback 回歸禮包與回歸 7 日禮（Go 版新增，2026-12-04）。設計見專案根目錄的 上線動機五項_流程圖.md。
//
//   - 離開 ≥ Tiers[0].Days 天回來（打開面板時判斷），符合門檻就依離開天數發一級禮包（金幣 = 固定值 + 農場等級 × 每級加成、
//     道具、藏寶圖碎片、限時效果、第一次可能送名牌），並開始 TrackWindowDays 天的「回歸 7 日禮」。
//   - 回歸 7 日禮：回來的隔天起，每個台灣日期打開面板領下一格，中間斷掉不會重來，視窗到期後沒領的就沒了。
//   - 狀態存在 farm_feedback.records（State 的 key），不需要 Migration。
//
// 數值可在管理網站「回歸禮包」調整（featurecfg key = ConfigKey）。
package comeback

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/gameerr"
)

const ConfigKey = "comeback"

// BadgeCode 老朋友禮包第一次送的名牌（cosmetics.Badges）。
const BadgeCode = "dove"

// Reward 一份獎勵（一級禮包或 7 日禮的一格）。
type Reward struct {
	Gold         int            // 固定金幣
	GoldPerLevel int            // 每一農場等級再加的金幣（只有禮包用，7 日禮為 0）
	Items        map[string]int // 道具（balance.Items 的代碼）
	Fragments    int            // 藏寶圖碎片
	RareSeeds    int            // 稀有種子：琥珀瓜、月光花各幾顆
	BoostHours   int            // 灑水器＋雨衣稻草人效果（小時）
	TreatHours   int            // 寵物零食效果（小時）
	SachetHours  int            // 幸運香包效果（小時）
	Badge        bool           // 第一次領到時送名牌 BadgeCode
}

// Tier 一級回歸禮包：離開 ≥ Days 天。
type Tier struct {
	Days int
	Reward
}

// Config 目前生效的設定。
type Config struct {
	Enabled         bool
	MinLevel        int // 農場等級門檻
	MinFarmDays     int // 農場至少建立幾天
	MinCheckins     int // 累計簽到至少幾天（證明以前真的玩過，防小號）
	CooldownDays    int // 兩次回歸禮包至少間隔幾天
	TrackWindowDays int // 回歸 7 日禮的期限（從回來那天算）
	RefundWithered  bool
	Tiers           []Tier   // 依 Days 由小到大
	Track           []Reward // 回歸 7 日禮每一格
}

func reward(gold, perLevel int, items map[string]int, fragments, seeds, boost, treat, sachet int, badge bool) map[string]any {
	m := map[string]any{"gold": gold}
	if perLevel != 0 {
		m["gold_per_level"] = perLevel
	}
	if len(items) > 0 {
		it := map[string]any{}
		for k, v := range items {
			it[k] = v
		}
		m["items"] = it
	}
	for k, v := range map[string]int{"fragments": fragments, "rare_seeds": seeds, "boost_hours": boost, "treat_hours": treat, "sachet_hours": sachet} {
		if v != 0 {
			m[k] = v
		}
	}
	if badge {
		m["badge"] = 1
	}
	return m
}

func defaults() featurecfg.Value {
	tier := func(days int, r map[string]any) map[string]any { r["days"] = days; return r }
	return featurecfg.Value{
		"enabled": 1, "min_level": 5, "min_farm_days": 21, "min_checkins": 10, "cooldown_days": 45,
		"track_window_days": 14, "refund_withered": 1,
		"tiers": []any{
			tier(7, reward(3_000, 100, map[string]int{"fertilizer": 10, "earthworm": 3, "hourglass": 3}, 1, 0, 72, 0, 0, false)),
			tier(14, reward(6_000, 200, map[string]int{"fertilizer": 20, "earthworm": 5, "hourglass": 5}, 2, 0, 120, 24, 0, false)),
			tier(30, reward(10_000, 300, map[string]int{"fertilizer": 30, "earthworm": 8, "hourglass": 8}, 3, 0, 168, 48, 12, true)),
		},
		"track": []any{
			reward(500, 0, nil, 0, 0, 0, 0, 0, false),
			reward(0, 0, map[string]int{"fertilizer": 5}, 0, 0, 0, 0, 0, false),
			reward(1_000, 0, nil, 0, 0, 0, 0, 0, false),
			reward(0, 0, map[string]int{"hourglass": 3}, 0, 0, 0, 0, 0, false),
			reward(1_500, 0, nil, 0, 0, 0, 0, 0, false),
			reward(0, 0, nil, 1, 0, 0, 0, 0, false),
			reward(3_000, 0, nil, 0, 1, 0, 0, 0, false),
		},
	}
}

func intField(m map[string]any, key, label string, low, high, def int) (int, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return def, nil
	}
	return featurecfg.IntValue(v, label, low, high)
}

func parseReward(v any, label string, tier bool) (Reward, error) {
	m, ok := featurecfg.AsMap(v)
	if !ok {
		return Reward{}, gameerr.Validationf("%s的格式不正確。", label)
	}
	var r Reward
	var err error
	if r.Gold, err = intField(m, "gold", label+"的金幣", 0, 10_000_000, 0); err != nil {
		return r, err
	}
	if tier {
		if r.GoldPerLevel, err = intField(m, "gold_per_level", label+"的每級金幣", 0, 1_000_000, 0); err != nil {
			return r, err
		}
	}
	if r.Items, err = featurecfg.ItemsValue(m["items"], label, 10, 999); err != nil {
		return r, err
	}
	for _, f := range []struct {
		key, name string
		high      int
		ptr       *int
	}{
		{"fragments", "藏寶圖碎片", 20, &r.Fragments},
		{"rare_seeds", "稀有種子", 20, &r.RareSeeds},
		{"boost_hours", "灑水器與雨衣稻草人效果（小時）", 24 * 30, &r.BoostHours},
		{"treat_hours", "寵物零食效果（小時）", 24 * 30, &r.TreatHours},
		{"sachet_hours", "幸運香包效果（小時）", 24 * 30, &r.SachetHours},
	} {
		if *f.ptr, err = intField(m, f.key, label+"的"+f.name, 0, f.high, 0); err != nil {
			return r, err
		}
	}
	badge, err := intField(m, "badge", label+"的名牌", 0, 1, 0)
	r.Badge = badge == 1
	return r, err
}

func parse(raw featurecfg.Value) (*Config, error) {
	d := defaults()
	get := func(key string) any {
		if v, ok := raw[key]; ok {
			return v
		}
		return d[key] // 之後新增的 key：舊快照沒有時用預設值
	}
	c := &Config{}
	var enabled, refund int
	for _, f := range []struct {
		key, label string
		low, high  int
		ptr        *int
	}{
		{"enabled", "是否開放", 0, 1, &enabled},
		{"min_level", "農場等級門檻", 1, 100, &c.MinLevel},
		{"min_farm_days", "農場至少建立幾天", 0, 3650, &c.MinFarmDays},
		{"min_checkins", "累計簽到至少幾天", 0, 3650, &c.MinCheckins},
		{"cooldown_days", "兩次禮包至少間隔幾天", 1, 3650, &c.CooldownDays},
		{"track_window_days", "回歸 7 日禮的期限（天）", 1, 60, &c.TrackWindowDays},
		{"refund_withered", "乾枯作物退種子", 0, 1, &refund},
	} {
		n, err := featurecfg.IntValue(get(f.key), f.label, f.low, f.high)
		if err != nil {
			return nil, err
		}
		*f.ptr = n
	}
	c.Enabled, c.RefundWithered = enabled == 1, refund == 1
	tiers, ok := featurecfg.AsList(get("tiers"))
	if !ok || len(tiers) < 1 || len(tiers) > 5 {
		return nil, gameerr.Validationf("回歸禮包要有 1–5 級。")
	}
	for i, v := range tiers {
		label := fmt.Sprintf("第 %d 級禮包", i+1)
		r, err := parseReward(v, label, true)
		if err != nil {
			return nil, err
		}
		m, _ := featurecfg.AsMap(v)
		days, err := intField(m, "days", label+"的離開天數", 1, 3650, 0)
		if err != nil {
			return nil, err
		}
		if days == 0 {
			return nil, gameerr.Validationf("%s要設定離開幾天。", label)
		}
		c.Tiers = append(c.Tiers, Tier{days, r})
	}
	sort.SliceStable(c.Tiers, func(i, j int) bool { return c.Tiers[i].Days < c.Tiers[j].Days })
	for i := 1; i < len(c.Tiers); i++ {
		if c.Tiers[i].Days == c.Tiers[i-1].Days {
			return nil, gameerr.Validationf("兩級禮包的離開天數不能相同（%d 天）。", c.Tiers[i].Days)
		}
	}
	track, ok := featurecfg.AsList(get("track"))
	if !ok || len(track) > 14 {
		return nil, gameerr.Validationf("回歸 7 日禮最多 14 格。")
	}
	for i, v := range track {
		r, err := parseReward(v, fmt.Sprintf("回歸 7 日禮第 %d 格", i+1), false)
		if err != nil {
			return nil, err
		}
		c.Track = append(c.Track, r)
	}
	if len(c.Track) >= c.TrackWindowDays {
		return nil, gameerr.Validationf("回歸 7 日禮的格數（%d）要少於期限天數（%d），回來當天不能領。", len(c.Track), c.TrackWindowDays)
	}
	return c, nil
}

func encodeReward(r Reward, tier bool) map[string]any {
	m := reward(r.Gold, 0, r.Items, r.Fragments, r.RareSeeds, r.BoostHours, r.TreatHours, r.SachetHours, r.Badge)
	if tier {
		m["gold_per_level"] = r.GoldPerLevel
	}
	return m
}

// ValidateConfig 驗證並正規化設定。
func ValidateConfig(raw featurecfg.Value) (featurecfg.Value, error) {
	c, err := parse(raw)
	if err != nil {
		return nil, err
	}
	b01 := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	tiers := make([]any, len(c.Tiers))
	for i, t := range c.Tiers {
		m := encodeReward(t.Reward, true)
		m["days"] = t.Days
		tiers[i] = m
	}
	track := make([]any, len(c.Track))
	for i, r := range c.Track {
		track[i] = encodeReward(r, false)
	}
	return featurecfg.Value{"enabled": b01(c.Enabled), "min_level": c.MinLevel, "min_farm_days": c.MinFarmDays,
		"min_checkins": c.MinCheckins, "cooldown_days": c.CooldownDays, "track_window_days": c.TrackWindowDays,
		"refund_withered": b01(c.RefundWithered), "tiers": tiers, "track": track}, nil
}

var (
	cfgMu      sync.Mutex
	cfgVersion = -1
	cfgCache   *Config
)

// Current 目前生效的設定。
func Current() *Config {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if v := featurecfg.Version(); cfgCache == nil || cfgVersion != v {
		c, err := parse(featurecfg.Get(ConfigKey))
		if err != nil {
			c, _ = parse(defaults())
		}
		cfgCache, cfgVersion = c, v
	}
	return cfgCache
}

// TierFor 離開 away 這麼久時對應的禮包（最大的那一級）；不到第一級時 ok = false。
func (c *Config) TierFor(away time.Duration) (int, bool) {
	days := int(away / (24 * time.Hour))
	idx := -1
	for i, t := range c.Tiers {
		if days >= t.Days {
			idx = i
		}
	}
	return idx, idx >= 0
}

// GoldFor 一份獎勵在這個農場等級的金幣。
func (r Reward) GoldFor(level int) int { return r.Gold + r.GoldPerLevel*max(0, level) }

// ---------- 狀態（farm_feedback.records） ----------

// records 的 key（records 是 map[string]int，和個人紀錄共用；名稱加 cb_ 前綴避免撞到）。
const (
	KeyGiftAt  = "cb_at"      // 上次領回歸禮包的時間（Unix 秒）
	KeyUntil   = "cb_until"   // 回歸 7 日禮的期限（Unix 秒）
	KeyClaimed = "cb_claimed" // 回歸 7 日禮已領幾格
	KeyDay     = "cb_day"     // 回歸 7 日禮上次領的台灣日期（YYYYMMDD）；回來當天設為那天，隔天才能領第 1 格
)

// State 回歸狀態。
type State struct {
	GiftAt  int64
	Until   int64
	Claimed int
	Day     int
}

// ParseState 從 farm_feedback.records 讀出回歸狀態。
func ParseState(records map[string]int) State {
	return State{int64(records[KeyGiftAt]), int64(records[KeyUntil]), records[KeyClaimed], records[KeyDay]}
}

// Apply 把狀態寫回 records（其他 key 不動）。
func (s State) Apply(records map[string]int) map[string]int {
	out := make(map[string]int, len(records)+4)
	for k, v := range records {
		out[k] = v
	}
	out[KeyGiftAt], out[KeyUntil], out[KeyClaimed], out[KeyDay] = int(s.GiftAt), int(s.Until), s.Claimed, s.Day
	return out
}

// DayNumber 台灣日期的 YYYYMMDD。
func DayNumber(t time.Time, tz *time.Location) int {
	y, m, d := t.In(tz).Date()
	return y*10000 + int(m)*100 + d
}

// CooldownOver 距離上次回歸禮包已經夠久（沒領過也算）。
func (c *Config) CooldownOver(s State, now time.Time) bool {
	return s.GiftAt == 0 || now.Sub(time.Unix(s.GiftAt, 0)) >= time.Duration(c.CooldownDays)*24*time.Hour
}

// NextTrack 今天可以領的回歸 7 日禮是第幾格（0 起算）；不能領時 ok = false。
func (c *Config) NextTrack(s State, now time.Time, today int) (int, bool) {
	if s.Until == 0 || !now.Before(time.Unix(s.Until, 0)) || s.Claimed >= len(c.Track) || s.Day == today {
		return 0, false
	}
	return s.Claimed, true
}

// Start 發回歸禮包時的新狀態：開始回歸 7 日禮（回來當天記成已領過，隔天才能領第 1 格）。
func (c *Config) Start(now time.Time, today int) State {
	return State{GiftAt: now.Unix(), Until: now.Add(time.Duration(c.TrackWindowDays) * 24 * time.Hour).Unix(), Claimed: 0, Day: today}
}

func init() {
	featurecfg.Register(ConfigKey, "回歸禮包", defaults, ValidateConfig)
}
