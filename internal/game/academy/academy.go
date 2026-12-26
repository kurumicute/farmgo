// Package academy 農業學院（Go 版新增，2026-12-11，Migration 0056；設計見專案根目錄「金幣回收第三波_新玩法四項_流程圖.md」第 1 節）。
//
// 純規則，不碰資料庫：五條路線（種植、畜牧、加工、釣魚、植物育種家）每級的效果、每 5 級的特效節點、Lv.30 的大師技能、
// 研究費用、時間與素材。數值都可以在管理網站「新功能設定」的「農業學院」調整（featurecfg key = ConfigKey）。
//   - academy.go：設定。
//   - perks.go：依等級算出目前生效的效果（Perks），其他服務只看 Perks，不自己判斷等級。
//   - materials.go：研究素材的文字格式。
package academy

import (
	"math"
	"strings"
	"sync"
	"time"

	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/gameerr"
)

const (
	ConfigKey = "academy"
	// ToolCode 狀態（豐收祭、大漁汛上次發動的時間、今天有沒有送過沙漏）存在 farm_tools 的 settings。
	ToolCode = "academy"
	// MaxLevel 每條路線的等級上限。
	MaxLevel = 30
	// NodeStep 每幾級一個特效節點（也是要研究素材的等級）。
	NodeStep = 5
	// DoctorTitle 種植、畜牧、加工、釣魚四條路線都到 MaxLevel 的稱號（植物育種家不算在內）。
	DoctorTitle = "🎓 農學博士"
)

// 研究路線。Breed（植物育種家，2026-12-18，Migration 0057）加強種子實驗室，要先建造實驗室才能研究。
const (
	Plant = "plant"
	Ranch = "ranch"
	Craft = "craft"
	Fish  = "fish"
	Breed = "breed"
)

// Branch 一條路線的顯示資料。
type Branch struct{ Code, Name, Emoji string }

// BranchOrder 顯示順序。
var BranchOrder = []string{Plant, Ranch, Craft, Fish, Breed}

var Branches = map[string]Branch{
	Plant: {Plant, "種植", "🌾"},
	Ranch: {Ranch, "畜牧", "🐄"},
	Craft: {Craft, "加工", "🏭"},
	Fish:  {Fish, "釣魚", "🎣"},
	Breed: {Breed, "植物育種家", "🧬"},
}

// Config 目前生效的設定。
type Config struct {
	Enabled   bool // 關閉時不能開始新的研究；已經學會的效果照常（玩家花過金幣）
	MinLevel  int
	BasePrice int
	GrowthPct int // 每級價格倍率 %（135 = ×1.35）
	HourCap   int // 第 n 級研究 n 小時，最多 HourCap 小時

	// 每級的效果
	PlantPct, RanchPct, CraftPct  int
	FishRare, FishEpic, FishLegBP int // 萬分比

	// 種植的特效（2026-12-25：Lv.5、15、25 原本只有手動收成才有，改成自動收割、特殊種子都有效的效果）
	OrderPct, QualityBP, FindPct, MutationBP, SellPct int
	// 畜牧的特效
	ManurePct, CyclePct, FeedPct, TreatPct int
	// 加工的特效
	RefundPct, FullRolls, QueuePlus, GlassPerDay int
	// 釣魚的特效
	BaitPct, BitePct, FragmentBP, BasketPlus, TwinPct int
	// 大師技能
	FeastDays, FeastMult, BarnSlots, CraftLines, TideMinutes, TideDays, AnglerSlipPct, DoctorMult int
	// 植物育種家（2026-12-18）：每級收成取回 +，特效依序為時間、育苗費、雜交、多產育苗、突變、研究槽
	BreedInheritBP, BreedTimePct, BreedFeePct, BreedCrossBP, BreedCloneBP, BreedMutateBP, BreedSlots int

	// Materials 研究到那一級要的素材：路線 → 等級 → 素材（依填寫順序）
	Materials map[string]map[int][]Material
}

var intFields = []struct {
	key, label string
	low, high  int
	def        int
	get        func(c *Config) *int
}{
	{"min_level", "開放等級", 1, 100, 3, func(c *Config) *int { return &c.MinLevel }},
	{"base_price", "研究費基本價", 1, 10_000_000, 1_250, func(c *Config) *int { return &c.BasePrice }},
	{"growth_pct", "每級價格倍率 %", 100, 200, 135, func(c *Config) *int { return &c.GrowthPct }},
	{"hour_cap", "研究時間上限（小時）", 1, 168, 24, func(c *Config) *int { return &c.HourCap }},
	{"plant_pct", "種植每級收成 +%", 0, 5, 1, func(c *Config) *int { return &c.PlantPct }},
	{"ranch_pct", "畜牧每級多 1 份的機率 %", 0, 3, 1, func(c *Config) *int { return &c.RanchPct }},
	{"craft_pct", "加工每級多 1 份的機率 %", 0, 3, 1, func(c *Config) *int { return &c.CraftPct }},
	{"fish_rare_bp", "釣魚每級稀有 +（萬分比）", 0, 100, 20, func(c *Config) *int { return &c.FishRare }},
	{"fish_epic_bp", "釣魚每級史詩 +（萬分比）", 0, 50, 8, func(c *Config) *int { return &c.FishEpic }},
	{"fish_legendary_bp", "釣魚每級傳說 +（萬分比）", 0, 20, 3, func(c *Config) *int { return &c.FishLegBP }},
	{"order_pct", "產地信譽：NPC 訂單的金幣 +%", 0, 100, 20, func(c *Config) *int { return &c.OrderPct }},
	{"quality_bp", "品質提升（萬分比）", 0, 1_000, 100, func(c *Config) *int { return &c.QualityBP }},
	{"find_pct", "田間拾寶機率 %", 0, 50, 5, func(c *Config) *int { return &c.FindPct }},
	{"mutation_bp", "突變提升（萬分比）", 0, 1_000, 100, func(c *Config) *int { return &c.MutationBP }},
	{"sell_pct", "產地直銷：作物售價 +%", 0, 50, 5, func(c *Config) *int { return &c.SellPct }},
	{"manure_pct", "天然堆肥機率 %", 0, 50, 10, func(c *Config) *int { return &c.ManurePct }},
	{"cycle_pct", "健康牧群：生產時間 -%", 0, 50, 10, func(c *Config) *int { return &c.CyclePct }},
	{"feed_pct", "省飼料：餵食費用 -%", 0, 50, 10, func(c *Config) *int { return &c.FeedPct }},
	{"treat_pct", "手作零食機率 %", 0, 50, 10, func(c *Config) *int { return &c.TreatPct }},
	{"refund_pct", "精準下料機率 %", 0, 50, 10, func(c *Config) *int { return &c.RefundPct }},
	{"full_rolls", "滿載加工：多擲幾次", 0, 5, 1, func(c *Config) *int { return &c.FullRolls }},
	{"queue_plus", "擴大排程：多幾張", 0, 10, 3, func(c *Config) *int { return &c.QueuePlus }},
	{"glass_per_day", "時間管理：每天送幾個沙漏", 0, 5, 1, func(c *Config) *int { return &c.GlassPerDay }},
	{"bait_pct", "惜餌機率 %", 0, 50, 10, func(c *Config) *int { return &c.BaitPct }},
	{"bite_pct", "快速上鉤 %", 0, 50, 10, func(c *Config) *int { return &c.BitePct }},
	{"fragment_bp", "水底尋寶：碎片 +（萬分比）", 0, 2_000, 100, func(c *Config) *int { return &c.FragmentBP }},
	{"basket_plus", "大魚簍：容量 +", 0, 500, 20, func(c *Config) *int { return &c.BasketPlus }},
	{"twin_pct", "雙魚上鉤機率 %", 0, 50, 5, func(c *Config) *int { return &c.TwinPct }},
	{"feast_days", "豐收祭冷卻（天）", 1, 60, 7, func(c *Config) *int { return &c.FeastDays }},
	{"feast_mult", "豐收祭倍數", 1, 5, 2, func(c *Config) *int { return &c.FeastMult }},
	{"barn_slots", "黃金畜舍：每座幾隻", 4, 8, 8, func(c *Config) *int { return &c.BarnSlots }}, // 3 座 × 8 = 24，選單最多 25 項
	{"craft_lines", "雙生產線：幾條線", 1, 2, 2, func(c *Config) *int { return &c.CraftLines }},
	{"tide_minutes", "大漁汛持續（分鐘）", 1, 240, 30, func(c *Config) *int { return &c.TideMinutes }},
	{"tide_days", "大漁汛每幾天 1 次", 1, 30, 1, func(c *Config) *int { return &c.TideDays }},
	{"angler_slip_pct", "真正的釣魚大師：脫鉤機率 %", 0, 100, 0, func(c *Config) *int { return &c.AnglerSlipPct }}, // 2026-12-26
	{"doctor_mult", "農學博士：機率特效 ×", 1, 3, 2, func(c *Config) *int { return &c.DoctorMult }},
	// 植物育種家（2026-12-18 使用者要求，效果給高一點）
	{"breed_inherit_bp", "育種家每級收成取回 +（萬分比）", 0, 200, 50, func(c *Config) *int { return &c.BreedInheritBP }},
	{"breed_time_pct", "快速育種：育苗、雜交、突變研究時間 -%", 0, 80, 30, func(c *Config) *int { return &c.BreedTimePct }},
	{"breed_fee_pct", "育苗補助：育苗費 -%", 0, 80, 30, func(c *Config) *int { return &c.BreedFeePct }},
	{"breed_cross_bp", "雜交專精：雜交成功率 +（萬分比）", 0, 5_000, 1_000, func(c *Config) *int { return &c.BreedCrossBP }},
	{"breed_clone_bp", "多產育苗：2 顆以上、3 顆以上機率各 +（萬分比）", 0, 5_000, 1_500, func(c *Config) *int { return &c.BreedCloneBP }},
	{"breed_mutate_bp", "突變專家：突變研究、育苗複製突變 +（萬分比）", 0, 5_000, 1_500, func(c *Config) *int { return &c.BreedMutateBP }},
	{"breed_slots", "育種大師：研究槽 +", 0, 3, 1, func(c *Config) *int { return &c.BreedSlots }},
}

func defaults() featurecfg.Value {
	v := featurecfg.Value{"enabled": 1}
	for _, f := range intFields {
		v[f.key] = f.def
	}
	for _, b := range BranchOrder {
		v["materials_"+b] = defaultMaterials[b]
	}
	return v
}

func parse(raw featurecfg.Value) (*Config, error) {
	c := &Config{Enabled: true, Materials: map[string]map[int][]Material{}}
	if v, ok := raw["enabled"]; ok {
		n, err := featurecfg.IntValue(v, "是否開放", 0, 1)
		if err != nil {
			return nil, err
		}
		c.Enabled = n == 1
	}
	for _, f := range intFields {
		v, ok := raw[f.key]
		if !ok { // 之後新增的 key：舊快照沒有時用預設值
			v = f.def
		}
		n, err := featurecfg.IntValue(v, f.label, f.low, f.high)
		if err != nil {
			return nil, err
		}
		*f.get(c) = n
	}
	for _, b := range BranchOrder {
		v, ok := raw["materials_"+b]
		if !ok {
			v = defaultMaterials[b]
		}
		s, ok := v.(string)
		if !ok {
			return nil, gameerr.Validationf("%s的研究素材要是文字。", Branches[b].Name)
		}
		m, err := ParseMaterials(s)
		if err != nil {
			return nil, gameerr.Validationf("%s的研究素材：%s", Branches[b].Name, err.Error())
		}
		c.Materials[b] = m
	}
	if p := c.Price(MaxLevel); p > PriceLimit {
		return nil, gameerr.Validationf("研究費太高：Lv.%d 要 %d 金幣，上限 %d。請降低基本價或每級倍率。", MaxLevel, p, PriceLimit)
	}
	return c, nil
}

// PriceLimit 單一等級研究費的上限（農場金幣是 32 位元整數）。
const PriceLimit = 1_000_000_000

// ValidateConfig 驗證並正規化設定。
func ValidateConfig(raw featurecfg.Value) (featurecfg.Value, error) {
	c, err := parse(raw)
	if err != nil {
		return nil, err
	}
	out := featurecfg.Value{"enabled": 0}
	if c.Enabled {
		out["enabled"] = 1
	}
	for _, f := range intFields {
		out[f.key] = *f.get(c)
	}
	for _, b := range BranchOrder {
		out["materials_"+b] = FormatMaterials(c.Materials[b])
	}
	return out, nil
}

var (
	cfgMu      sync.Mutex
	cfgVersion = -1
	cfgCache   *Config
)

// Current 目前生效的設定（呼叫端不可修改）。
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

// Price 研究到第 level 級的價格 = BasePrice × (GrowthPct/100)^(level−1)，四捨五入。
func (c *Config) Price(level int) int {
	if level < 1 {
		return 0
	}
	v := math.Round(float64(c.BasePrice) * math.Pow(float64(c.GrowthPct)/100, float64(level-1)))
	return int(min(v, float64(math.MaxInt32)))
}

// Duration 研究到第 level 級要多久。
func (c *Config) Duration(level int) time.Duration {
	return time.Duration(min(level, c.HourCap)) * time.Hour
}

// Needs 研究到第 level 級要的素材（nil = 只要金幣）。超過 MaxLevel 的等級比照 MaxLevel。
func (c *Config) Needs(branch string, level int) []Material {
	if level%NodeStep != 0 {
		return nil
	}
	return c.Materials[branch][min(level, MaxLevel)]
}

// NextNeeds 從 level 之後，下一個要素材的等級與素材（level 0 = 沒有）。
func (c *Config) NextNeeds(branch string, level int) (int, []Material) {
	for lv := level + 1; lv <= MaxLevel; lv++ {
		if m := c.Needs(branch, lv); len(m) > 0 {
			return lv, m
		}
	}
	return 0, nil
}

func init() {
	featurecfg.Register(ConfigKey, "農業學院", defaults, ValidateConfig)
}

// ValidBranch 是不是研究路線之一。
func ValidBranch(branch string) bool {
	_, ok := Branches[strings.TrimSpace(branch)]
	return ok
}
