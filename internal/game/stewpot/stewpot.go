// Package stewpot 大鍋菜（Go 版新增，2026-12-22 使用者要求，設計見「大鍋菜_流程圖.md」）：同群組的人一起湊 4 格食材煮一鍋，
// 出過力的人各得 1 碗，吃了有 8 小時的增益。這裡只有規則（份量、每人上限、今日特選、菜色），不碰資料庫。
//
//   - 每格的目標依近 ActiveDays 天的活躍人數決定，開鍋時固定；沒有期限，沒湊滿就留到明天繼續。
//   - 4 人以上時每人只能放 1 種格子（一定要不同玩法的人合作）；開鍋滿 RelaxDays 天還沒煮好就放寬，
//     避免當初一起玩的人離開後，剩下的人永遠湊不滿。
//   - 數值可在管理網站「大鍋菜」調整（featurecfg key = ConfigKey）。
package stewpot

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"
	"sync"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/mushroom"
)

const (
	ConfigKey = "stew_pot"
	// ActiveDays 「活躍玩家」的認定：最近幾天有遊戲操作（同委託板）。
	ActiveDays = 7
)

// 四格食材（也是 group_pots、group_pot_contribs 的欄位名稱）。
const (
	Veg    = "veg"    // 🥬 主菜：作物
	Wild   = "wild"   // 🍄 山珍牧場：菇類、蜂蜜、雞蛋、牛奶
	Staple = "staple" // 🍞 主食：加工品
	Sea    = "sea"    // 🐟 海味：魚簍裡的普通、稀有魚
)

// Slot 一格食材。
type Slot struct{ Code, Name, Emoji, Hint string }

// Slots 顯示順序。
var Slots = []Slot{
	{Veg, "主菜", "🥬", "作物（黃金、珍稀變種不會放進去）"},
	{Wild, "山珍牧場", "🍄", "菇類、蜂蜜、雞蛋、牛奶"},
	{Staple, "主食", "🍞", "加工品"},
	{Sea, "海味", "🐟", "魚簍裡的普通、稀有魚（史詩、傳說不收）"},
}

// SlotOf 代碼 → 格子；不存在時回傳 false。
func SlotOf(code string) (Slot, bool) {
	i := slices.IndexFunc(Slots, func(s Slot) bool { return s.Code == code })
	if i < 0 {
		return Slot{}, false
	}
	return Slots[i], true
}

// 菜色（存在 group_pots.dish）與吃了之後的效果（farm_effects.effect_code）。
const (
	Garden  = "garden"
	Forest  = "forest"
	Stew    = "stew"
	Seafood = "seafood"

	EffectGarden  = "pot_garden"
	EffectForest  = "pot_forest"
	EffectStew    = "pot_stew"
	EffectSeafood = "pot_seafood"
)

// Dish 一道菜。
type Dish struct{ Code, Name, Emoji, Effect string }

// Dishes 顯示順序。
var Dishes = []Dish{
	{Garden, "田園鍋", "🥗", EffectGarden},
	{Forest, "山珍鍋", "🥘", EffectForest},
	{Stew, "奶油燉菜", "🍛", EffectStew},
	{Seafood, "海鮮鍋", "🍲", EffectSeafood},
}

// Effects 所有大鍋菜的效果代碼（同時只能有一種）。
var Effects = []string{EffectGarden, EffectForest, EffectStew, EffectSeafood}

// DishOf 代碼 → 菜色；不存在時回傳 false。
func DishOf(code string) (Dish, bool) {
	i := slices.IndexFunc(Dishes, func(d Dish) bool { return d.Code == code })
	if i < 0 {
		return Dish{}, false
	}
	return Dishes[i], true
}

// DishByEffect 效果代碼 → 菜色。
func DishByEffect(effect string) (Dish, bool) {
	i := slices.IndexFunc(Dishes, func(d Dish) bool { return d.Effect == effect })
	if i < 0 {
		return Dish{}, false
	}
	return Dishes[i], true
}

// EffectFormat 效果說明的格式字串與參數（呼叫端翻譯後代入）。
func (d Dish) EffectFormat() (string, int) {
	c := Current()
	switch d.Code {
	case Garden:
		return "收成時每格 %d%% 機率多收 1 個", c.HarvestPct
	case Forest:
		return "出發的探險多抽 %d 份", c.ExploreRolls
	case Stew:
		return "開始的加工時間 -%d%%", c.CraftCutPct
	default:
		return "釣魚上鉤等待 -%d%%", c.BitePct
	}
}

// Config 目前生效的設定。
type Config struct {
	Enabled         int // 1 = 開放
	MinLevel        int // 放食材、吃一碗的農場等級
	PerPlayer       int // 每位活躍玩家的食材價值（整鍋 = 人數 × 這個值，平均分 4 格）
	MinPlayers      int // 至少算幾人
	MaxPlayers      int // 最多算幾人
	PlayerCap       int // 每人每鍋最多放的價值
	RelaxDays       int // 開鍋滿幾天還沒煮好，就不再限制每人的格數與價值
	SpecialPct      int // 今日特選的份量倍率（%）
	BowlValue       int // 放多少價值可以吃一碗
	BowlValueNovice int // 農場 NoviceLevel 以下的門檻
	NoviceLevel     int
	EatHours        int // 煮好後幾小時內可以吃
	BuffHours       int // 增益持續幾小時
	HarvestPct      int // 田園鍋：每格多收 1 個的機率（%）
	ExploreRolls    int // 山珍鍋：探險多抽幾份
	CraftCutPct     int // 奶油燉菜：加工時間減少（%）
	BitePct         int // 海鮮鍋：上鉤等待減少（%）
}

func defaults() featurecfg.Value {
	return featurecfg.Value{
		"enabled": 1, "min_level": 2, "per_player": 800, "min_players": 2, "max_players": 12, "player_cap": 1600, "relax_days": 3,
		"special_pct": 150, "bowl_value": 300, "bowl_value_novice": 100, "novice_level": 4, "eat_hours": 24, "buff_hours": 8,
		"harvest_pct": 10, "explore_rolls": 1, "craft_cut_pct": 20, "bite_pct": 15,
	}
}

type field struct {
	key, label string
	low, high  int
	ptr        func(*Config) *int
}

var fields = []field{
	{"enabled", "開放大鍋菜", 0, 1, func(c *Config) *int { return &c.Enabled }},
	{"min_level", "等級門檻", 1, 100, func(c *Config) *int { return &c.MinLevel }},
	{"per_player", "每位活躍玩家的食材價值", 1, 1_000_000, func(c *Config) *int { return &c.PerPlayer }},
	{"min_players", "至少算幾人", 1, 100, func(c *Config) *int { return &c.MinPlayers }},
	{"max_players", "最多算幾人", 1, 100, func(c *Config) *int { return &c.MaxPlayers }},
	{"player_cap", "每人每鍋最多放的價值", 1, 1_000_000, func(c *Config) *int { return &c.PlayerCap }},
	{"relax_days", "開鍋滿幾天後不再限制每人份量", 1, 365, func(c *Config) *int { return &c.RelaxDays }},
	{"special_pct", "今日特選的份量倍率（%）", 100, 1000, func(c *Config) *int { return &c.SpecialPct }},
	{"bowl_value", "吃一碗要放的價值", 1, 1_000_000, func(c *Config) *int { return &c.BowlValue }},
	{"bowl_value_novice", "新手吃一碗要放的價值", 1, 1_000_000, func(c *Config) *int { return &c.BowlValueNovice }},
	{"novice_level", "農場幾級以下算新手", 0, 100, func(c *Config) *int { return &c.NoviceLevel }},
	{"eat_hours", "煮好後幾小時內可以吃", 1, 168, func(c *Config) *int { return &c.EatHours }},
	{"buff_hours", "增益持續幾小時", 1, 48, func(c *Config) *int { return &c.BuffHours }},
	{"harvest_pct", "田園鍋：每格多收 1 個的機率（%）", 0, 100, func(c *Config) *int { return &c.HarvestPct }},
	{"explore_rolls", "山珍鍋：探險多抽幾份", 0, 10, func(c *Config) *int { return &c.ExploreRolls }},
	{"craft_cut_pct", "奶油燉菜：加工時間減少（%）", 0, 90, func(c *Config) *int { return &c.CraftCutPct }},
	{"bite_pct", "海鮮鍋：上鉤等待減少（%）", 0, 80, func(c *Config) *int { return &c.BitePct }},
}

func parse(raw featurecfg.Value) (*Config, error) {
	c := &Config{}
	base := defaults()
	for _, f := range fields {
		v, ok := raw[f.key]
		if !ok { // 之後新增的欄位：已儲存的設定沒有時用預設值
			v = base[f.key]
		}
		n, err := featurecfg.IntValue(v, f.label, f.low, f.high)
		if err != nil {
			return nil, err
		}
		*f.ptr(c) = n
	}
	c.MaxPlayers = max(c.MinPlayers, c.MaxPlayers)
	return c, nil
}

// ValidateConfig 驗證並正規化設定。
func ValidateConfig(raw featurecfg.Value) (featurecfg.Value, error) {
	c, err := parse(raw)
	if err != nil {
		return nil, err
	}
	out := featurecfg.Value{}
	for _, f := range fields {
		out[f.key] = *f.ptr(c)
	}
	return out, nil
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

func init() { featurecfg.Register(ConfigKey, "大鍋菜", defaults, ValidateConfig) }

// ---------- 份量 ----------

// SlotTarget 每一格的目標份量（開鍋時依活躍人數決定）。
func (c *Config) SlotTarget(active int) int {
	total := min(c.MaxPlayers, max(c.MinPlayers, active)) * c.PerPlayer
	return max(1, (total+len(Slots)-1)/len(Slots))
}

// Relaxed 開鍋太久還沒煮好：不再限制每人的格數與份量。
func (c *Config) Relaxed(openedAt, now time.Time) bool {
	return !now.Before(openedAt.AddDate(0, 0, c.RelaxDays))
}

// SlotLimit 每人可以放幾種格子（players 是開鍋時的活躍人數）。
func SlotLimit(players int) int {
	switch {
	case players <= 1:
		return len(Slots)
	case players <= 3:
		return 2
	default:
		return 1
	}
}

// BowlNeed 吃一碗要放多少份量。
func (c *Config) BowlNeed(level int) int {
	if level <= c.NoviceLevel {
		return min(c.BowlValue, c.BowlValueNovice)
	}
	return c.BowlValue
}

// Value 價值 price 的食材算多少份量（pct：今日特選的倍率，一般是 100）。
func Value(price, pct int) int { return price * pct / 100 }

// Need 要放幾個才會達到 want 份量（prices 依放入順序，單價可以不同，例如魚）；不夠時回傳全部。
func Need(prices []int, pct, want int) int {
	sum := 0
	for i, p := range prices {
		if sum += p; Value(sum, pct) >= want {
			return i + 1
		}
	}
	return len(prices)
}

// ---------- 今日特選 ----------

// Special 這個群組今天（台灣時間）這一格的特選食材：依群組、日期、格子決定，同一天不會變。candidates 為空時回傳 ""。
func Special(groupID int64, now time.Time, slot string, candidates []string) string {
	if len(candidates) == 0 {
		return ""
	}
	list := slices.Clone(candidates)
	slices.Sort(list)
	sum := sha256.Sum256(fmt.Appendf(nil, "stewpot-%d-%s-%s", groupID, now.In(clock.TaipeiTZ).Format("2006-01-02"), slot))
	return list[binary.BigEndian.Uint64(sum[:8])%uint64(len(list))]
}

// notFood 加工品裡不是食物的道具。
var notFood = []string{balance.ItemLuckySachet, balance.ItemPetTreat}

// WildItems 山珍牧場收的食材（羊毛不能吃）。
var WildItems = append(slices.Clone(mushroom.SpeciesOrder), "honey", "egg", "milk")

// StapleItems 主食收的加工品（balance.GoodOrder 裡扣掉菇類、蜂蜜與不是食物的道具）。
func StapleItems() []string {
	var out []string
	for _, code := range balance.GoodOrder {
		if !slices.Contains(WildItems, code) && !slices.Contains(notFood, code) {
			out = append(out, code)
		}
	}
	return out
}

// FishRarityOK 這個稀有度的魚可以放進鍋裡（史詩、傳說不收，避免誤放）。
func FishRarityOK(rarity string) bool { return rarity == "common" || rarity == "rare" }
