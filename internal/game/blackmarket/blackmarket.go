// Package blackmarket 假幣的兩種用途（Go 版新增，2027-01-02 使用者要求：以前假幣只能換金幣）。只有規則，不碰資料庫。
//
//   - 🕶️ 黑市商人（⛰️ 山洞頁）：只收假幣。每週限量（台灣時間週一 00:00 重置）：自選方位的藏寶圖碎片、兩種稀有種子、
//     一種稀有素材（每週輪替，全服相同）；名牌與稱號每人 1 次。
//   - 🤝 賄賂嚮導：探險出發時多付假幣，這一趟多抽幾份獎勵（古代遺跡也可以）。
//
// 素材能上架市集、賣給每日官方收購，一定要限量，否則假幣會變成賺金幣的捷徑。商品都不縮短時間，和加成疊加無關。
// 這週買了幾個存在 farm_tools（ToolCode）的 settings JSON，格式與建設點商店相同（town.ShopState），不需要 Migration。
// 價格與上限可在管理網站「黑市商人」調整（featurecfg key = ConfigKey）；價格 0 = 不賣。
package blackmarket

import (
	"slices"
	"sync"
	"time"

	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/town"
)

const (
	ConfigKey = "black_market"
	ToolCode  = "black_market"  // farm_tools.tool_code
	BadgeCode = "black_regular" // 名牌「黑市熟客」（cosmetics.Badges）
	Title     = "黑市大亨"          // 稱號
)

// Materials 稀有素材的輪替順序（每週一種）。
var Materials = []string{"iron_ore", "gear", "crystal"}

var materialEmoji = map[string]string{"iron_ore": "⛓️", "gear": "⚙️", "crystal": "💎"}

// epoch 第 0 週的週一。
var epoch = town.WeekStart(time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC))

// WeekMaterial now 那一週賣的稀有素材。
func WeekMaterial(now time.Time) string {
	week := int(town.WeekStart(now).Sub(epoch).Hours()) / (7 * 24)
	n := len(Materials)
	return Materials[((week%n)+n)%n]
}

// Offer 一種商品與目前的價格。Weekly 是每人每週上限，0 = 每人 1 次（名牌、稱號）。
type Offer struct {
	town.Special
	Cost   int // 幾個假幣
	Weekly int
}

// Offers now 那一週的商品（顯示順序）；價格或每週上限設成 0 的不列出，整個關閉時是空的。
func Offers(now time.Time) []Offer {
	c := Current()
	if c.Enabled == 0 {
		return nil
	}
	item := func(code, emoji, name string) town.Special {
		return town.Special{Kind: town.KindItem, Code: code, Emoji: emoji, Name: name}
	}
	var out []Offer
	weekly := func(sp town.Special, cost, limit int) {
		if cost > 0 && limit > 0 {
			out = append(out, Offer{sp, cost, limit})
		}
	}
	once := func(sp town.Special, cost int) {
		if cost > 0 {
			out = append(out, Offer{sp, cost, 0})
		}
	}
	weekly(town.Special{Kind: town.KindPiece, Code: town.PieceCode, Emoji: "🧩", Name: "藏寶圖碎片"}, c.PieceCost, c.PieceWeekly)
	weekly(item(exploration.AmberSeed, "🍈", "琥珀瓜種子"), c.AmberCost, c.AmberWeekly)
	weekly(item(exploration.MoonSeed, "🌙", "月光花種子"), c.MoonCost, c.MoonWeekly)
	material := WeekMaterial(now)
	weekly(item(material, materialEmoji[material], exploration.MaterialName(material)), c.MaterialCost, c.MaterialWeekly)
	once(town.Special{Kind: town.KindBadge, Code: BadgeCode, Emoji: cosmetics.BadgeEmoji(BadgeCode), Name: "黑市熟客"}, c.BadgeCost)
	once(town.Special{Kind: town.KindTitle, Code: Title, Emoji: "🎩", Name: Title}, c.TitleCost)
	return out
}

// OfferOf 依代碼找這一週的商品。
func OfferOf(code string, now time.Time) (Offer, bool) {
	list := Offers(now)
	i := slices.IndexFunc(list, func(o Offer) bool { return o.Code == code })
	if i < 0 {
		return Offer{}, false
	}
	return list[i], true
}

// Guide 賄賂嚮導：要幾個假幣、多抽幾份；沒有開放時 ok = false。
func Guide() (cost, rolls int, ok bool) {
	c := Current()
	return c.GuideCost, c.GuideRolls, c.Enabled != 0 && c.GuideCost > 0 && c.GuideRolls > 0
}

// ---------- 設定 ----------

// Config 目前生效的設定。
type Config struct {
	Enabled        int // 1 = 開放（黑市商人與賄賂嚮導）
	PieceCost      int // 藏寶圖碎片
	PieceWeekly    int
	AmberCost      int // 琥珀瓜種子
	AmberWeekly    int
	MoonCost       int // 月光花種子
	MoonWeekly     int
	MaterialCost   int // 本週的稀有素材
	MaterialWeekly int
	BadgeCost      int // 名牌（每人 1 次）
	TitleCost      int // 稱號（每人 1 次）
	GuideCost      int // 賄賂嚮導一次要幾個假幣
	GuideRolls     int // 賄賂後多抽幾份
}

func defaults() featurecfg.Value {
	return featurecfg.Value{
		"enabled": 1, "piece_cost": 4, "piece_weekly": 2, "amber_cost": 2, "amber_weekly": 3, "moon_cost": 4, "moon_weekly": 3,
		"material_cost": 8, "material_weekly": 1, "badge_cost": 40, "title_cost": 100, "guide_cost": 3, "guide_rolls": 1,
	}
}

type field struct {
	key, label string
	low, high  int
	ptr        func(*Config) *int
}

const maxCost, maxWeekly = 10_000, 1000

var fields = []field{
	{"enabled", "開放黑市商人", 0, 1, func(c *Config) *int { return &c.Enabled }},
	{"piece_cost", "藏寶圖碎片的價格", 0, maxCost, func(c *Config) *int { return &c.PieceCost }},
	{"piece_weekly", "藏寶圖碎片每週上限", 0, maxWeekly, func(c *Config) *int { return &c.PieceWeekly }},
	{"amber_cost", "琥珀瓜種子的價格", 0, maxCost, func(c *Config) *int { return &c.AmberCost }},
	{"amber_weekly", "琥珀瓜種子每週上限", 0, maxWeekly, func(c *Config) *int { return &c.AmberWeekly }},
	{"moon_cost", "月光花種子的價格", 0, maxCost, func(c *Config) *int { return &c.MoonCost }},
	{"moon_weekly", "月光花種子每週上限", 0, maxWeekly, func(c *Config) *int { return &c.MoonWeekly }},
	{"material_cost", "稀有素材的價格", 0, maxCost, func(c *Config) *int { return &c.MaterialCost }},
	{"material_weekly", "稀有素材每週上限", 0, maxWeekly, func(c *Config) *int { return &c.MaterialWeekly }},
	{"badge_cost", "名牌的價格", 0, maxCost, func(c *Config) *int { return &c.BadgeCost }},
	{"title_cost", "稱號的價格", 0, maxCost, func(c *Config) *int { return &c.TitleCost }},
	{"guide_cost", "賄賂嚮導的價格", 0, maxCost, func(c *Config) *int { return &c.GuideCost }},
	{"guide_rolls", "賄賂嚮導多抽幾份", 0, 10, func(c *Config) *int { return &c.GuideRolls }},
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

func init() { featurecfg.Register(ConfigKey, "黑市商人", defaults, ValidateConfig) }
