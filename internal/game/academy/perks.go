package academy

import (
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/balance"
)

// Levels 一座農場各路線的等級。
type Levels struct{ Plant, Ranch, Craft, Fish, Breed int }

func (l Levels) Of(branch string) int {
	switch branch {
	case Plant:
		return l.Plant
	case Ranch:
		return l.Ranch
	case Craft:
		return l.Craft
	case Fish:
		return l.Fish
	case Breed:
		return l.Breed
	}
	return 0
}

// Doctor 種植、畜牧、加工、釣魚四條路線都到 MaxLevel（植物育種家不算在內，2026-12-18 新增路線時維持原本的條件）。
func (l Levels) Doctor() bool { return min(l.Plant, l.Ranch, l.Craft, l.Fish) >= MaxLevel }

// Perks 依等級算好的效果；還沒解鎖的是 0／false（BarnSlots、QueueMax、Lines 是沒有學院時的原始值）。
type Perks struct {
	// 種植
	HarvestPct int  // 播種時收成數量 +%（小數部分換成多 1 個的機率）
	OrderPct   int  // 產地信譽：NPC 訂單的金幣 +%
	QualityBP  int  // 播種時的品質加成（和活動共用上限）
	FindPct    int  // 田間拾寶：收成時撿到素材的機率（手動、自動收割都算）
	MutationBP int  // 播種時的突變加成（和活動共用上限）
	SellPct    int  // 產地直銷：作物售價 +%（和活動、小鎮相加，共用上限）
	Feast      bool // 豐收祭
	// 畜牧
	RanchPct     int // 收動物產品多 1 份的機率
	ManurePct    int
	RanchMachine bool // 自動牧場機也適用
	CyclePct     int
	FeedPct      int
	TreatPct     int
	BarnSlots    int
	// 加工
	CraftPct     int // 領取時多 1 份的機率
	RefundPct    int
	CraftMachine bool // 自動加工機也適用
	FullRolls    int
	QueueMax     int
	GlassPerDay  int
	Lines        int
	// 釣魚（都只有手動釣魚）
	FishBP     map[string]int // 稀有度加成（萬分比）
	BaitPct    int
	BitePct    int
	FragmentBP int
	BasketPlus int
	TwinPct    int
	Tide       bool // 大漁汛
	Angler     bool // 真正的釣魚大師（2026-12-26）：無故脫鉤的機率降到 SlipPct%（所有釣點）
	SlipPct    int
	// 植物育種家（種子實驗室）
	Breed Breeder
}

// Breeder 植物育種家的效果（2026-12-18）；農學博士的加倍不適用。數值是加成或減少的量，0 = 沒有。
type Breeder struct {
	InheritBP int // 收成特殊種子時取回種子的機率 +（每級累加）
	TimePct   int // 育苗、雜交、突變研究的時間 -%
	FeePct    int // 育苗費 -%
	CrossBP   int // 不同品種雜交的成功率 +
	CloneBP   int // 育苗得到 2 顆以上、3 顆以上的機率各 +
	TwoBP     int // 育苗得到 2 顆以上的機率再 +（學院沒有，群組小鎮的種子實驗室；2026-12-19）
	ThreeBP   int // 育苗得到 3 顆以上的機率再 +（同上）
	FourBP    int // 育苗得到 4 顆的機率（同上）
	MutateBP  int // 突變研究成功率、育苗時複製原本突變的機率 +
	Slots     int // 研究槽 +
}

func addBP(bp, plus int) int { return max(0, min(10_000, bp+plus)) }

// Inherit 收成取回種子的機率。
func (b Breeder) Inherit(bp int) int { return addBP(bp, b.InheritBP) }

// Cross 不同品種雜交的成功率（同品種本來就 100%，呼叫端不必另外判斷）。
func (b Breeder) Cross(bp int) int { return addBP(bp, b.CrossBP) }

// Clone 育苗得到 2 顆以上、3 顆以上的機率。
func (b Breeder) Clone(two, three int) (int, int) {
	return addBP(two, b.CloneBP+b.TwoBP), addBP(three, b.CloneBP+b.ThreeBP)
}

// Four 育苗得到 4 顆的機率（0 = 最多 3 顆）。
func (b Breeder) Four() int { return max(0, min(10_000, b.FourBP)) }

// MaxCopies 一次育苗最多幾顆。
func (b Breeder) MaxCopies() int {
	if b.Four() > 0 {
		return 4
	}
	return 3
}

// Mutate 突變研究成功率，或育苗時複製突變的機率（可以超過突變研究的成功率上限，最多 100%）。
func (b Breeder) Mutate(bp int) int { return addBP(bp, b.MutateBP) }

// Fee 育苗費（無條件進位）。
func (b Breeder) Fee(fee int) int { return (fee*(100-max(0, min(100, b.FeePct))) + 99) / 100 }

// Time 研究時間（秒以下捨去；原本超過 1 分鐘的最少 1 分鐘）。
func (b Breeder) Time(d time.Duration) time.Duration {
	if b.TimePct <= 0 {
		return d
	}
	out := (d * time.Duration(100-min(100, b.TimePct)) / 100).Truncate(time.Second)
	return max(out, min(d, time.Minute))
}

// Perks 目前等級生效的效果。
func (c *Config) Perks(l Levels) Perks {
	p := Perks{BarnSlots: balance.BarnSlots, QueueMax: balance.CraftQueueMax, Lines: 1}
	mult := 1
	if l.Doctor() {
		mult = c.DoctorMult
	}
	chance := func(pct int) int { return min(100, pct*mult) } // 農學博士：機率特效加倍（每級效果、滿載加工、大師技能不加倍）

	p.HarvestPct = l.Plant * c.PlantPct
	if l.Plant >= 5 {
		p.OrderPct = c.OrderPct
	}
	if l.Plant >= 10 {
		p.QualityBP = c.QualityBP
	}
	if l.Plant >= 15 {
		p.FindPct = chance(c.FindPct)
	}
	if l.Plant >= 20 {
		p.MutationBP = c.MutationBP
	}
	if l.Plant >= 25 {
		p.SellPct = c.SellPct
	}
	p.Feast = l.Plant >= MaxLevel

	p.RanchPct = min(100, l.Ranch*c.RanchPct)
	if l.Ranch >= 5 {
		p.ManurePct = chance(c.ManurePct)
	}
	p.RanchMachine = l.Ranch >= 10
	if l.Ranch >= 15 {
		p.CyclePct = c.CyclePct
	}
	if l.Ranch >= 20 {
		p.FeedPct = c.FeedPct
	}
	if l.Ranch >= 25 {
		p.TreatPct = chance(c.TreatPct)
	}
	if l.Ranch >= MaxLevel {
		p.BarnSlots = max(p.BarnSlots, c.BarnSlots)
	}

	p.CraftPct = min(100, l.Craft*c.CraftPct)
	if l.Craft >= 5 {
		p.RefundPct = chance(c.RefundPct)
	}
	p.CraftMachine = l.Craft >= 10
	if l.Craft >= 15 {
		p.FullRolls = c.FullRolls
	}
	if l.Craft >= 20 {
		p.QueueMax += c.QueuePlus
	}
	if l.Craft >= 25 {
		p.GlassPerDay = c.GlassPerDay
	}
	if l.Craft >= MaxLevel {
		p.Lines = c.CraftLines
	}

	if l.Fish > 0 {
		p.FishBP = map[string]int{"rare": l.Fish * c.FishRare, "epic": l.Fish * c.FishEpic, "legendary": l.Fish * c.FishLegBP}
	}
	if l.Fish >= 5 {
		p.BaitPct = chance(c.BaitPct)
	}
	if l.Fish >= 10 {
		p.BitePct = c.BitePct
	}
	if l.Fish >= 15 {
		p.FragmentBP = c.FragmentBP * mult
	}
	if l.Fish >= 20 {
		p.BasketPlus = c.BasketPlus
	}
	if l.Fish >= 25 {
		p.TwinPct = chance(c.TwinPct)
	}
	p.Tide = l.Fish >= MaxLevel
	if l.Fish >= MaxLevel {
		p.Angler, p.SlipPct = true, c.AnglerSlipPct
	}

	p.Breed.InheritBP = l.Breed * c.BreedInheritBP
	if l.Breed >= 5 {
		p.Breed.TimePct = c.BreedTimePct
	}
	if l.Breed >= 10 {
		p.Breed.FeePct = c.BreedFeePct
	}
	if l.Breed >= 15 {
		p.Breed.CrossBP = c.BreedCrossBP
	}
	if l.Breed >= 20 {
		p.Breed.CloneBP = c.BreedCloneBP
	}
	if l.Breed >= 25 {
		p.Breed.MutateBP = c.BreedMutateBP
	}
	if l.Breed >= MaxLevel {
		p.Breed.Slots = c.BreedSlots
	}
	return p
}

// Hit 機率 pct% 有沒有中（u ∈ [0, 1)）。
func Hit(pct int, u float64) bool { return pct > 0 && u*100 < float64(pct) }

// FeedCost 省飼料後的餵食費用（無條件進位）。
func (p Perks) FeedCost(cost int) int { return (cost*(100-p.FeedPct) + 99) / 100 }

// OrderReward 產地信譽後的 NPC 訂單報酬（無條件捨去）。
func (p Perks) OrderReward(gold int) int { return gold * (100 + p.OrderPct) / 100 }

// Finds 田間拾寶會撿到的素材與比重（合計 100）；水晶的參考價是其他兩種的十幾倍，所以比較少見。
var Finds = []struct {
	Code   string
	Weight int
}{{"resin", 45}, {"herb", 45}, {"crystal", 10}}

// Find 撿到哪一種素材（u ∈ [0, 1)）。
func Find(u float64) string {
	n := int(u * 100)
	for _, f := range Finds {
		if n < f.Weight {
			return f.Code
		}
		n -= f.Weight
	}
	return Finds[0].Code
}

// CycleSeconds 健康牧群後的生產秒數。
func (p Perks) CycleSeconds(seconds int) int { return seconds * (100 - p.CyclePct) / 100 }

// Node 技能樹的一個節點。
type Node struct {
	Level       int
	Emoji, Name string
	Desc        string // 說明（%d 依 Args 代入，翻譯用同一個格式）
	Args        []any
}

// Nodes 一條路線的節點，每 5 級一個（釣魚 Lv.30 有兩個）；說明用目前的設定值，依等級排序。
func (c *Config) Nodes(branch string) []Node {
	switch branch {
	case Plant:
		return []Node{
			{5, "🧑‍🌾", "產地信譽", "NPC 訂單的金幣報酬 +%d%%", []any{c.OrderPct}},
			{10, "✨", "品質提升", "品質機率 +%g%%", []any{bp(c.QualityBP)}},
			{15, "🔍", "田間拾寶", "每收成 1 格 %d%% 機率撿到樹脂、藥草或水晶（水晶較少見）", []any{c.FindPct}},
			{20, "🧬", "突變提升", "突變機率 +%g%%", []any{bp(c.MutationBP)}},
			{25, "🏷️", "產地直銷", "作物售價 +%d%%", []any{c.SellPct}},
			{30, "🎆", "豐收祭", "每 %d 天 1 次，立刻收成所有成熟作物，數量 ×%d", []any{c.FeastDays, c.FeastMult}},
		}
	case Ranch:
		return []Node{
			{5, "💩", "天然堆肥", "收動物產品時 %d%% 機率多得 1 個化肥", []any{c.ManurePct}},
			{10, "🤖", "機器適用", "自動牧場機收集時也有學院加成", nil},
			{15, "💪", "健康牧群", "動物的生產時間 -%d%%", []any{c.CyclePct}},
			{20, "🌾", "省飼料", "餵食費用 -%d%%", []any{c.FeedPct}},
			{25, "🦴", "手作零食", "收動物產品時 %d%% 機率多得 1 個寵物零食", []any{c.TreatPct}},
			{30, "🏰", "黃金畜舍", "每座畜舍可以養 %d 隻（原本 %d 隻）", []any{c.BarnSlots, balance.BarnSlots}},
		}
	case Craft:
		return []Node{
			{5, "⚖️", "精準下料", "領取加工品時 %d%% 機率退回 1 個原料", []any{c.RefundPct}},
			{10, "🤖", "機器適用", "自動加工機領取時也有學院加成", nil},
			{15, "📦", "滿載加工", "滿 %d 份的訂單多擲 %d 次「多 1 份」", []any{balance.CraftMaxQuantity, c.FullRolls}},
			{20, "📋", "擴大排程", "每種設施的排隊上限 +%d 張", []any{c.QueuePlus}},
			{25, "⏳", "時間管理", "每天第一次領取加工品，送 %d 個加速沙漏", []any{c.GlassPerDay}},
			{30, "⚙️", "雙生產線", "每種設施同時加工 %d 張訂單", []any{c.CraftLines}},
		}
	case Fish:
		return []Node{
			{5, "🪱", "惜餌", "拋竿時 %d%% 機率不消耗魚餌", []any{c.BaitPct}},
			{10, "⚡", "快速上鉤", "上鉤速度 +%d%%", []any{c.BitePct}},
			{15, "🗺️", "水底尋寶", "釣到魚時藏寶圖碎片的機率 +%g%%", []any{bp(c.FragmentBP)}},
			{20, "🧺", "大魚簍", "魚簍容量 +%d", []any{c.BasketPlus}},
			{25, "🐟", "雙魚上鉤", "釣到魚時 %d%% 機率多得 1 條一樣的魚", []any{c.TwinPct}},
			{30, "🌊", "大漁汛", "每 %d 天 1 次，%d 分鐘內手動釣魚不會出現普通魚", []any{c.TideDays, c.TideMinutes}},
			{30, "🎣", "真正的釣魚大師", "手動釣魚的脫鉤機率降到 %d%%", []any{c.AnglerSlipPct}},
		}
	case Breed:
		return []Node{
			{5, "⏩", "快速育種", "育苗、雜交、突變研究的時間 -%d%%", []any{c.BreedTimePct}},
			{10, "💰", "育苗補助", "育苗費 -%d%%", []any{c.BreedFeePct}},
			{15, "🧪", "雜交專精", "不同品種雜交的成功率 +%g%%", []any{bp(c.BreedCrossBP)}},
			{20, "🌱", "多產育苗", "育苗得到 2 顆以上、3 顆以上的機率各 +%g%%", []any{bp(c.BreedCloneBP)}},
			{25, "☢️", "突變專家", "突變研究成功率、育苗複製突變的機率各 +%g%%", []any{bp(c.BreedMutateBP)}},
			{30, "🔬", "育種大師", "種子實驗室的研究槽 +%d 個", []any{c.BreedSlots}},
		}
	}
	return nil
}

func bp(n int) float64 { return float64(n) / 100 }

// NodesAt 第 level 級解鎖的節點（沒有時是 nil）。
func (c *Config) NodesAt(branch string, level int) []Node {
	var out []Node
	for _, n := range c.Nodes(branch) {
		if n.Level == level {
			out = append(out, n)
		}
	}
	return out
}

// LevelText 一條路線到第 level 級時的每級效果合計（%s、%d 依 Args 代入，翻譯用同一個格式）。
func (c *Config) LevelText(branch string, level int) (string, []any) {
	switch branch {
	case Plant:
		return "收成數量 +%d%%", []any{level * c.PlantPct}
	case Ranch:
		return "收動物產品 %d%% 機率多 1 份", []any{min(100, level*c.RanchPct)}
	case Craft:
		return "領加工品每張訂單 %d%% 機率多 1 份", []any{min(100, level*c.CraftPct)}
	case Breed:
		return "收成特殊種子取回種子的機率 +%g%%", []any{bp(level * c.BreedInheritBP)}
	}
	return "手動釣魚稀有 +%g%%、史詩 +%g%%、傳說 +%g%%", []any{bp(level * c.FishRare), bp(level * c.FishEpic), bp(level * c.FishLegBP)}
}

// ---------- 大師技能與每日沙漏的狀態（farm_tools.settings） ----------

// State 上次發動的時間與今天送過的沙漏。
type State struct {
	FeastAt  *time.Time
	TideAt   *time.Time
	GlassDay string // 台灣日期
	GlassN   int
	// FeastHold 豐收祭可以發動時，自動收割機先不收成熟的作物（2026-12-22）
	FeastHold bool
}

func parseTime(v any) *time.Time {
	s, _ := v.(string)
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return &t
	}
	return nil
}

// Parse 讀出 settings（nil 或格式不對的欄位當成沒有）。
func Parse(settings map[string]any) State {
	st := State{FeastAt: parseTime(settings["feast_at"]), TideAt: parseTime(settings["tide_at"])}
	st.GlassDay, _ = settings["glass_day"].(string)
	st.FeastHold, _ = settings["feast_hold"].(bool)
	switch n := settings["glass_n"].(type) {
	case float64:
		st.GlassN = int(n)
	case int:
		st.GlassN = n
	case int64:
		st.GlassN = int(n)
	}
	return st
}

// Encode 寫回 settings。
func (s State) Encode() map[string]any {
	out := map[string]any{"glass_day": s.GlassDay, "glass_n": s.GlassN}
	if s.FeastAt != nil {
		out["feast_at"] = s.FeastAt.UTC().Format(time.RFC3339Nano)
	}
	if s.TideAt != nil {
		out["tide_at"] = s.TideAt.UTC().Format(time.RFC3339Nano)
	}
	if s.FeastHold {
		out["feast_hold"] = true
	}
	return out
}

// Day 台灣日期。
func Day(t time.Time) string { return t.In(clock.TaipeiTZ).Format("2006-01-02") }

// GlassLeft 今天還能送幾個沙漏。
func (s State) GlassLeft(perDay int, now time.Time) int {
	if s.GlassDay != Day(now) {
		return perDay
	}
	return max(0, perDay-s.GlassN)
}

// FeastReadyAt 豐收祭可以再發動的時間（從上次發動開始算 FeastDays 天；沒發動過時是零值）。
func (c *Config) FeastReadyAt(s State) time.Time {
	if s.FeastAt == nil {
		return time.Time{}
	}
	return s.FeastAt.Add(time.Duration(c.FeastDays) * 24 * time.Hour)
}

// TideReadyAt 大漁汛可以再發動的時間：台灣時間的日期換過 TideDays 天（預設隔天 00:00）。
func (c *Config) TideReadyAt(s State) time.Time {
	if s.TideAt == nil {
		return time.Time{}
	}
	l := s.TideAt.In(clock.TaipeiTZ)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, clock.TaipeiTZ).AddDate(0, 0, c.TideDays)
}

// TideEnd 這次大漁汛結束的時間（沒發動過時是零值）。
func (c *Config) TideEnd(s State) time.Time {
	if s.TideAt == nil {
		return time.Time{}
	}
	return s.TideAt.Add(time.Duration(c.TideMinutes) * time.Minute)
}

// TideOn at（拋竿的時間）是不是在大漁汛期間。
func (c *Config) TideOn(s State, at time.Time) bool {
	return s.TideAt != nil && !at.Before(*s.TideAt) && at.Before(c.TideEnd(s))
}
