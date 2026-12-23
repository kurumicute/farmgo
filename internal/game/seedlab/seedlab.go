// Package seedlab 種子實驗室的純規則（Go 版新增，2026-11-13；設計見專案根目錄「種子實驗室流程圖.md」）。
//
//   - 農場達到開放等級（預設 Lv.5）後付金幣建造實驗室；一般種子經「鑑定」變成有 4 個基因（1–5 級）的特殊種子。
//   - 雜交：同品種一定相容（改良基因）；不同品種只有 Hybrids 表中的組合可以雜交，成功時得到雜交作物，失敗時得到母本品種。
//   - 每個基因先擲優勢遺傳（直接繼承較高的親本），沒中時 50% 繼承母本或父本，再擲升級／維持／退化；
//     催化劑（水晶）提高指定基因的升級機率。雜交只消耗父本，母本放回種子庫。
//   - 育苗：付金幣（藥草選用），在研究槽複製同基因的種子，每次 1–3 顆（不複製突變）；可以一次排程多次。
//   - 突變研究：消耗水晶，成功時種子帶上突變（含實驗室限定的夜光、豐收、水晶），突變會隨種子傳承。
//   - 數值都在 config.go（管理網站可調整），這裡一律經 Current() 讀取。
//
// 機率以萬分比（bp）整數表示；亂數由呼叫端傳入 u ∈ [0, 1)，方便測試。
package seedlab

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// MaxLevel 研究等級上限（研究槽數量 = 研究等級）。
const MaxLevel = 3

// Unlock 目前的開放等級。
func Unlock() int { return Current().UnlockLevel }

// Slots 研究槽數量（Lv.1 1 個、Lv.2 2 個、Lv.3 3 個）。
func Slots(level int) int { return max(1, min(level, MaxLevel)) }

// 擴充的上限（seed_labs.library_level、extra_slots 的 CHECK）。種子庫 2026-12-19 起 20 級（Migration 0060，原本 10 級）。
const (
	MaxLibraryLevel = 20
	oldLibraryLevel = 10 // 2026-12-19 前的上限：存過的設定快照只有 10 個價格時，後 10 級用預設價格補上
	MaxExtraSlots   = 5
)

// SlotsFor 研究槽數量 = 研究等級的槽數 + 額外購買的（超過目前設定的級數時以設定為準）。
func SlotsFor(level, extra int) int {
	return Slots(level) + max(0, min(extra, len(Current().ExtraSlotPrices)))
}

// LibraryCap 種子庫容量 = 設定的上限 + 每級格數 × 擴充等級（超過目前設定的級數時以設定為準）。
func LibraryCap(level int) int {
	c := Current()
	return c.LibraryCapacity + c.LibraryStep*max(0, min(level, len(c.LibraryPrices)))
}

// NextLibrary 種子庫下一級的價格；已滿級時 ok = false。
func NextLibrary(level int) (price int, ok bool) {
	p := Current().LibraryPrices
	if level < 0 || level >= len(p) {
		return 0, false
	}
	return p[level], true
}

// NextExtraSlot 下一個研究槽的價格；已買滿時 ok = false。研究等級要先到 MaxLevel。
func NextExtraSlot(extra int) (price int, ok bool) {
	p := Current().ExtraSlotPrices
	if extra < 0 || extra >= len(p) {
		return 0, false
	}
	return p[extra], true
}

// LevelFor 累積經驗對應的研究等級。
func LevelFor(exp int) int {
	c := Current()
	level := 1
	for l := 2; l <= MaxLevel; l++ {
		if exp >= c.LevelExp[l] {
			level = l
		}
	}
	return level
}

// NextLevelExp 下一級需要的累積經驗；已滿級時回傳 0。
func NextLevelExp(level int) int {
	if level >= MaxLevel {
		return 0
	}
	return Current().LevelExp[level+1]
}

// IdentifyFee 鑑定一顆種子的費用。
func IdentifyFee(seedPrice int) int {
	c := Current()
	return max(c.IdentifyFeeMin, seedPrice*c.IdentifyFeeMultiplier)
}

// ---------- 基因 ----------

const (
	GeneMin = 1
	GeneMax = 5
)

// Gene 代碼與名稱（依 GeneOrder 顯示與處理）。
const (
	GeneGrowth   = "growth"
	GeneYield    = "yield"
	GeneQuality  = "quality"
	GeneMutation = "mutation"
)

var (
	GeneOrder = []string{GeneGrowth, GeneYield, GeneQuality, GeneMutation}
	GeneNames = map[string]string{GeneGrowth: "生長", GeneYield: "產量", GeneQuality: "品質", GeneMutation: "突變"}
	GeneEmoji = map[string]string{GeneGrowth: "⏱️", GeneYield: "🧺", GeneQuality: "⭐", GeneMutation: "🧬"}
)

// Genes 4 個基因等級（1–5）。
type Genes struct {
	Growth   int `json:"growth"`
	Yield    int `json:"yield"`
	Quality  int `json:"quality"`
	Mutation int `json:"mutation"`
}

// Get 依代碼取得等級。
func (g Genes) Get(code string) int {
	switch code {
	case GeneGrowth:
		return g.Growth
	case GeneYield:
		return g.Yield
	case GeneQuality:
		return g.Quality
	case GeneMutation:
		return g.Mutation
	}
	return 0
}

// Set 依代碼設定等級（限制在 1–5）。
func (g *Genes) Set(code string, level int) {
	level = max(GeneMin, min(GeneMax, level))
	switch code {
	case GeneGrowth:
		g.Growth = level
	case GeneYield:
		g.Yield = level
	case GeneQuality:
		g.Quality = level
	case GeneMutation:
		g.Mutation = level
	}
}

// Total 4 個基因等級總和（4–20）。
func (g Genes) Total() int { return g.Growth + g.Yield + g.Quality + g.Mutation }

// Text 例如「生長 3／產量 5／品質 4／突變 2」。
func (g Genes) Text() string {
	parts := make([]string, len(GeneOrder))
	for i, code := range GeneOrder {
		parts[i] = fmt.Sprintf("%s %d", GeneNames[code], g.Get(code))
	}
	return strings.Join(parts, "／")
}

// Stars 例如「⏱️3 🧺5 ⭐4 🧬2」（下拉選單用的短格式）。
func (g Genes) Stars() string {
	parts := make([]string, len(GeneOrder))
	for i, code := range GeneOrder {
		parts[i] = fmt.Sprintf("%s%d", GeneEmoji[code], g.Get(code))
	}
	return strings.Join(parts, " ")
}

// ---------- 基因在種植時的效果（1 級沒有加成） ----------

// GrowthReductionPct 生長基因：生長時間減少的百分比（與溫室、風車相加，再和活動類加速相乘；下限沿用 balance.MinGrowSeconds）。
func GrowthReductionPct(level int) int { return Current().GrowthPctPerLevel * max(0, level-1) }

// YieldBonus 產量基因：每次收成增加的數量 = 作物原本收成數量 × 每級 % × (等級 − 1)，無條件進位
// （2026-11-14 改成百分比：原本每 2 級 +1，鑑定出的 1–2 級完全沒有加成）。baseQuantity 是作物目錄的收成數量。
func YieldBonus(level, baseQuantity int) int {
	pct := Current().YieldPctPerLevel * max(0, level-1) * max(0, baseQuantity)
	return (pct + 99) / 100
}

// QualityBonusBP 品質基因：品質加成（與農場等級、限時活動的加成相加）。
func QualityBonusBP(level int) int { return Current().QualityBPPerLevel * max(0, level-1) }

// MutationBonusBP 突變基因：種植時突變機率加成（種子本身沒有突變時才擲骰）。
func MutationBonusBP(level int) int { return Current().MutationBPPerLevel * max(0, level-1) }

// ExpressBP 種子帶的突變每次種下時出現的機率（萬分比）：珍稀變種、夜光作物依設定（2026-11-26 削弱），其他突變一定出現。
func ExpressBP(mutation string) int {
	switch mutation {
	case "variant":
		return Current().VariantExpressBP
	case "glow":
		return Current().GlowExpressBP
	}
	return 10_000
}

// Expresses 種子的突變這次種下是否出現；u 是 [0, 1) 的亂數。
func Expresses(mutation string, u float64) bool { return int(u*10_000) < ExpressBP(mutation) }

// ---------- 鑑定 ----------

// RollIdentify 鑑定：一般作物每個基因 1–2 級；稀有作物（商店不賣的，例如琥珀瓜、月光花）2–3 級。u < 0.5 時多 1 級。
func RollIdentify(rare bool, rng func() float64) Genes {
	low := 1
	if rare {
		low = 2
	}
	var g Genes
	for _, code := range GeneOrder {
		level := low
		if rng() < 0.5 {
			level++
		}
		g.Set(code, level)
	}
	return g
}

// ---------- 雜交 ----------

// Hybrid 一個雜交組合：雙親（順序不影響）→ 雜交作物代碼。SuccessBP、Minutes 是目前設定的值（FindHybrid 填入）。
type Hybrid struct {
	A, B      string
	Code      string
	SuccessBP int
	Minutes   int
}

// Hybrids 雜交作物的組合（固定；成功率與時間見 Current().Hybrids）。作物本身由 Migration 0039（12 種）、0054（10 種）
// 寫入 crop_types，商店不賣。親本可以是雜交作物（二代雜交，2026-12-09）。
var Hybrids = []Hybrid{
	{A: "wheat", B: "corn", Code: "golden_grain"},
	{A: "carrot", B: "tomato", Code: "rainbow_carrot"},
	{A: "strawberry", B: "grape", Code: "purple_berry"},
	{A: "pumpkin", B: "watermelon", Code: "honey_melon"},
	{A: "amber_melon", B: "pumpkin", Code: "lantern_gourd"},
	{A: "moonflower", B: "strawberry", Code: "starry_night_flower"},
	{A: "corn", B: "tomato", Code: "ruby_corn"},
	{A: "wheat", B: "strawberry", Code: "sakura_wheat"},
	{A: "carrot", B: "pumpkin", Code: "sunset_squash"},
	{A: "grape", B: "watermelon", Code: "jade_grape"},
	{A: "amber_melon", B: "watermelon", Code: "dawn_melon"},
	{A: "moonflower", B: "tomato", Code: "crimson_moon_flower"},
	// 2026-12-09 新增 10 種（Migration 0054）：機制型與搭配機器、設施的特殊作物，效果見 Traits；最後兩種要用雜交作物當親本（二代雜交）
	{A: "wheat", B: "carrot", Code: "flash_sprout"},
	{A: "watermelon", B: "moonflower", Code: "slumber_melon"},
	{A: "grape", B: "moonflower", Code: "gem_berry"},
	{A: "wheat", B: "tomato", Code: "spore_wheat"},
	{A: "pumpkin", B: "grape", Code: "woodear_gourd"},
	{A: "carrot", B: "watermelon", Code: "sugar_beet"},
	{A: "amber_melon", B: "corn", Code: "resin_cone"},
	{A: "strawberry", B: "corn", Code: "herb_berry"},
	{A: "lantern_gourd", B: "corn", Code: "gear_gourd"},
	{A: "rainbow_carrot", B: "moonflower", Code: "prism_flower"},
}

// CurrentHybrids 雜交組合與目前的成功率、時間（依 Hybrids 順序）。
func CurrentHybrids() []Hybrid {
	c := Current()
	out := make([]Hybrid, len(Hybrids))
	for i, h := range Hybrids {
		s := c.Hybrids[h.Code]
		h.SuccessBP, h.Minutes = s.SuccessBP, s.Minutes
		out[i] = h
	}
	return out
}

// HybridPrice 雜交作物的基礎價格 = 雙親價格總和 × 1.5（四捨五入）。
func HybridPrice(a, b int) int { return ((a+b)*3 + 1) / 2 }

// HybridPricePct 雜交作物的價格倍率（雙親價格總和的 %）：沒列出的是 150（HybridPrice）。
// 2026-12-09 新增的作物依玩法調整（Migration 0054 用同樣的倍率）：速生型便宜、長時間與二代雜交比較貴、
// 有附加效果（掉素材、菇房加成、加工）的作物賣價比較低。
var HybridPricePct = map[string]int{
	"flash_sprout": 60, "slumber_melon": 180, "gem_berry": 110, "spore_wheat": 100, "woodear_gourd": 140,
	"sugar_beet": 60, "resin_cone": 100, "herb_berry": 100, "gear_gourd": 100, "prism_flower": 200,
}

// HybridPriceOf 雜交作物 code 的價格（雙親價格 a、b；依 HybridPricePct 四捨五入）。
func HybridPriceOf(code string, a, b int) int {
	pct, ok := HybridPricePct[code]
	if !ok {
		return HybridPrice(a, b)
	}
	return ((a+b)*pct + 50) / 100
}

// ---------- 特殊作物的效果（2026-12-09） ----------

// Drop 收成時額外得到的素材：每次收成 ChanceBP 機率得到 Min–Max 個（放素材背包）。
type Drop struct {
	Material string
	Min, Max int
	ChanceBP int
}

// HarvestDrops 收成時會額外掉素材的雜交作物（和水晶作物一樣在收成時發放，自動收割機收成也算）。
var HarvestDrops = map[string]Drop{
	"woodear_gourd": {"sawdust", 1, 2, 10_000}, // 木屑：地下菇房、自動菇房機
	"resin_cone":    {MatResin, 1, 2, 10_000},  // 樹脂：雜交成功率
	"herb_berry":    {MatHerb, 1, 2, 10_000},   // 藥草：雜交縮短時間、育苗、幸運香包
	"gear_gourd":    {"gear", 1, 1, 2_500},     // 齒輪：機器製作、遺跡修復
}

// RollDrop 這次收成掉的素材數量（u1 決定掉不掉、u2 決定數量；不會掉時回傳 0）。
func RollDrop(d Drop, u1, u2 float64) int {
	if d.Max <= 0 || int(u1*10_000) >= d.ChanceBP {
		return 0
	}
	lo := max(1, d.Min)
	hi := max(lo, d.Max)
	return min(hi, lo+int(u2*float64(hi-lo+1)))
}

// Traits 特殊作物的效果說明（種子庫詳情、實驗室說明顯示；數值和程式一致）。只有取得過這種作物的種子才看得到。
var Traits = map[string]string{
	"flash_sprout":  "⚡ 速生：20 分鐘就成熟，單價很低；常上線勤收的人每小時收益最高，也最常擲到取回種子",
	"slumber_melon": "💤 長眠：要 48 小時才成熟，單價最高；適合不常上線，或交給🚜 自動收割機",
	"gem_berry":     "💎 硬殼：一次只收 2 顆但單價高，不太佔倉庫；每次最多被偷 1 顆",
	"spore_wheat":   "🍄 菌絲：農田每種 1 格，🍄 地下菇房的稀有菇機率 +3%（最多 +15%，自動菇房機收成也算）",
	"woodear_gourd": "🪵 菇木：每次收成額外得到 1–2 個木屑，🍄 自動菇房機會自動拿去補菇床",
	"sugar_beet":    "🍬 糖料：直接賣很便宜，在果醬工坊做成黑糖蜜才值錢，適合交給🏭 自動加工機",
	"resin_cone":    "🍯 松脂：每次收成額外得到 1–2 個樹脂（雜交時提高成功率）",
	"herb_berry":    "🌿 百草：每次收成額外得到 1–2 個藥草（雜交縮短時間、育苗、幸運香包）",
	"gear_gourd":    "⚙️ 機巧：每次收成有 25% 機率額外得到 1 個齒輪（製作機器、修復遺跡）",
	"prism_flower":  "🌈 七彩：二代雜交作物，培育成功率最低，但每小時收益是雜交作物裡最高的；育苗每次固定 1 顆（不會多得種子）",
}

// HybridCodes 雜交作物代碼（依 Hybrids 順序）。
func HybridCodes() []string {
	out := make([]string, len(Hybrids))
	for i, h := range Hybrids {
		out[i] = h.Code
	}
	return out
}

// IsHybrid 是否為雜交作物。
func IsHybrid(code string) bool {
	return slices.ContainsFunc(Hybrids, func(h Hybrid) bool { return h.Code == code })
}

// FindHybrid 兩個不同品種的雜交組合（含目前的成功率與時間）；沒有時回傳 nil。
func FindHybrid(a, b string) *Hybrid {
	for _, h := range Hybrids {
		if (h.A == a && h.B == b) || (h.A == b && h.B == a) {
			s := Current().Hybrids[h.Code]
			h.SuccessBP, h.Minutes = s.SuccessBP, s.Minutes
			return &h
		}
	}
	return nil
}

// HybridParents 雜交作物的雙親；不是雜交作物時回傳 ("", "")。
func HybridParents(code string) (string, string) {
	for _, h := range Hybrids {
		if h.Code == code {
			return h.A, h.B
		}
	}
	return "", ""
}

// Compatible 兩個品種能否配對：同品種一定可以；不同品種要在雜交表中。
func Compatible(a, b string) bool { return a == b || FindHybrid(a, b) != nil }

// 培育材料
const (
	MatResin       = "resin"        // 樹脂（花粉）：提高雜交成功率
	MatHerb        = "herb"         // 藥草（營養液）：縮短培育時間
	MatCrystal     = "crystal"      // 水晶（催化劑）：指定 1 個基因升級機率提高；突變研究必要
	MatAncientCore = "ancient_core" // 古木核心：突變研究機率加倍
	MinJobMinutes  = 1
)

// CrossPlan 一次雜交的設定。
type CrossPlan struct {
	Mother, Father string // 作物代碼
	Resin, Herb    bool
	Catalyst       string // 基因代碼；"" = 不使用
}

// Result 雜交結果的品種與成功率；同品種時成功率 100%。
func (p CrossPlan) Result() (code string, successBP int, ok bool) {
	if p.Mother == p.Father {
		return p.Mother, 10_000, true
	}
	h := FindHybrid(p.Mother, p.Father)
	if h == nil {
		return "", 0, false
	}
	bp := h.SuccessBP
	if p.Resin {
		bp += Current().ResinSuccessBP
	}
	return h.Code, min(10_000, bp), true
}

// Duration 培育時間。
func (p CrossPlan) Duration() time.Duration {
	c := Current()
	minutes := c.SameSpeciesMinutes
	if p.Mother != p.Father {
		if h := FindHybrid(p.Mother, p.Father); h != nil {
			minutes = h.Minutes
		}
	}
	if p.Herb {
		minutes = minutes * (100 - c.HerbTimePct) / 100
	}
	return time.Duration(max(MinJobMinutes, minutes)) * time.Minute
}

// Materials 這次雜交消耗的素材。
func (p CrossPlan) Materials() map[string]int {
	out := map[string]int{}
	if p.Resin {
		out[MatResin] = 1
	}
	if p.Herb {
		out[MatHerb] = 1
	}
	if p.Catalyst != "" {
		out[MatCrystal] = 1
	}
	return out
}

// Parent 雜交雙親的資料。
type Parent struct {
	Genes      Genes
	Generation int
	Mutation   string // "none" = 沒有
}

// Child 雜交或繼承後的子代。
type Child struct {
	Genes      Genes
	Generation int
	Mutation   string
}

// CrossMutations 雜交時自然產生的突變（只有一般種植就有的四種；實驗室限定的突變要用突變研究取得）。
var CrossMutations = []string{"giant", "golden", "fast", "variant"}

// LabMutations 突變研究可能得到的突變（依此順序擲骰，各占相同機率）。
var LabMutations = []string{"giant", "golden", "fast", "variant", "glow", "bountiful", "crystal"}

// Inherit 雜交的基因繼承：每個基因以一次亂數決定來源——u < 優勢遺傳機率時取較高的親本，否則剩下的區間前半母本、後半父本
// （優勢遺傳 0% 時就是原本的 50%／50%）；再擲升級／維持／退化（催化劑提高指定基因的升級機率），
// 世代 = 較大的世代 + 1；雙親有突變時有機會遺傳，否則依子代突變基因擲自然突變。
func Inherit(mother, father Parent, catalyst string, rng func() float64) Child {
	c := Current()
	var g Genes
	for _, code := range GeneOrder {
		a, b := mother.Genes.Get(code), father.Genes.Get(code)
		level := a
		dom := float64(c.DominantBP) / 10_000
		switch u := rng(); {
		case u < dom:
			level = max(a, b)
		case dom >= 1 || (u-dom)/(1-dom) >= 0.5:
			level = b
		}
		up := c.GeneUpBP
		if code == catalyst {
			up += c.CatalystUpBP
		}
		u := int(rng() * 10_000)
		switch {
		case u < up:
			level++
		case u < up+c.GeneDownBP:
			level--
		}
		g.Set(code, level)
	}
	child := Child{Genes: g, Generation: max(mother.Generation, father.Generation) + 1, Mutation: "none"}
	var inherited []string
	for _, m := range []string{mother.Mutation, father.Mutation} {
		if m != "" && m != "none" && !slices.Contains(inherited, m) {
			inherited = append(inherited, m)
		}
	}
	u := rng()
	if len(inherited) > 0 {
		if int(u*10_000) < c.InheritMutationBP {
			child.Mutation = inherited[min(len(inherited)-1, int(rng()*float64(len(inherited))))]
		}
		return child
	}
	if int(u*10_000) < c.CrossMutationPerLvBP*g.Mutation {
		child.Mutation = CrossMutations[min(len(CrossMutations)-1, int(rng()*float64(len(CrossMutations))))]
	}
	return child
}

// Success 依成功率擲骰。
func Success(successBP int, u float64) bool { return int(u*10_000) < successBP }

// ---------- 突變研究 ----------

// MutateChanceBP 突變研究成功率：基礎 + 突變基因每級加成，使用古木核心時加倍，不超過上限。
func MutateChanceBP(geneMutation int, ancientCore bool) int {
	c := Current()
	bp := c.MutateBaseBP + c.MutatePerLevelBP*max(0, geneMutation-1)
	if ancientCore {
		bp *= 2
	}
	return min(c.MutateMaxBP, bp)
}

// RollLabMutation 突變研究成功時得到的突變（不會和目前的突變相同）。
func RollLabMutation(current string, u float64) string {
	var pool []string
	for _, m := range LabMutations {
		if m != current {
			pool = append(pool, m)
		}
	}
	return pool[min(len(pool)-1, int(u*float64(len(pool))))]
}

// ---------- 育苗 ----------

// CloneHarvest 這顆種子種下後一次收成的數量：作物目錄的收成數量 + 產量基因加成（不含突變，例如巨型作物的加倍）。
func CloneHarvest(g Genes, baseQuantity int) int {
	return max(0, baseQuantity) + YieldBonus(g.Yield, baseQuantity)
}

// CloneFee 每次育苗的費用 = 作物售價 × 一次收成的數量（含產量基因）× CloneFeePct%，無條件進位
// （2026-11-16 使用者要求：例如售價 300、一次收成 3 個、50% → 450 金幣；原本依基因總和計算）。
func CloneFee(g Genes, sellPrice, baseQuantity int) int {
	total := max(0, sellPrice) * CloneHarvest(g, baseQuantity) * Current().CloneFeePct
	return (total + 99) / 100
}

// CloneMinutes 每次育苗的分鐘數：作物生長時間（growSeconds，作物本身的生長時間，不含基因與加速）× CloneGrowPct%，
// 無條件進位，限制在 CloneMinMinutes–CloneMaxMinutes 之間（2026-12-09 使用者要求：生長時間越短，育苗越快）。
func CloneMinutes(growSeconds int) int {
	c := Current()
	m := (max(0, growSeconds)*c.CloneGrowPct + 5999) / 6000
	return max(c.CloneMinMinutes, min(c.CloneMaxMinutes, m))
}

// CloneDuration 排程 batches 次育苗的總時間。
func CloneDuration(growSeconds, batches int) time.Duration {
	return time.Duration(CloneMinutes(growSeconds)*max(1, batches)) * time.Minute
}

// CloneChanceBP 每次育苗得到 2 顆以上、3 顆的機率（加藥草時各增加 CloneHerbBonusBP，上限 100%）。
func CloneChanceBP(herb bool) (two, three int) {
	c := Current()
	two, three = c.CloneTwoBP, c.CloneThreeBP
	if herb {
		two, three = two+c.CloneHerbBonusBP, three+c.CloneHerbBonusBP
	}
	return min(10_000, two), min(10_000, three)
}

// cloneFixedCrops 育苗每次固定 1 顆的作物（2026-12-09 使用者要求：七彩星花不會多得種子，排程 N 次就是 N 顆）。
var cloneFixedCrops = map[string]bool{"prism_flower": true}

// CloneFixed 這種作物育苗是否每次固定 1 顆（沒有 2、3 顆的機率，加藥草也沒有用）。
func CloneFixed(crop string) bool { return cloneFixedCrops[crop] }

// RollCloneCopies 一次育苗得到的顆數（1–3）：u < 3 顆的機率 → 3；u < 2 顆以上的機率 → 2；否則 1。
// CloneFixed 的作物一律 1 顆。
func RollCloneCopies(crop string, herb bool, u float64) int {
	return RollCloneCopiesPlus(crop, herb, 0, u)
}

// RollCloneCopiesPlus 同 RollCloneCopies，2 顆以上、3 顆的機率再各加 plusBP（農業學院・植物育種家，2026-12-18）。
func RollCloneCopiesPlus(crop string, herb bool, plusBP int, u float64) int {
	two, three := CloneChanceBP(herb)
	return RollCopies(crop, two+plusBP, three+plusBP, 0, u)
}

// RollCopies 依「2 顆以上、3 顆以上、4 顆」的機率（萬分比，已含所有加成）擲出這次育苗的顆數（2026-12-19；
// 4 顆只有群組小鎮的種子實驗室會給）。u < 4 顆 → 4；u < 3 顆以上 → 3；u < 2 顆以上 → 2；否則 1。七彩星花固定 1 顆。
func RollCopies(crop string, two, three, four int, u float64) int {
	if CloneFixed(crop) {
		return 1
	}
	two, three = max(0, min(10_000, two)), max(0, min(10_000, three))
	four = max(0, min(10_000, four))
	switch n := int(u * 10_000); {
	case n < four:
		return 4
	case n < max(three, four):
		return 3
	case n < max(two, three, four):
		return 2
	}
	return 1
}

// CloneOdds 依「至少 2、3、4 顆」的機率算出剛好 1～4 顆的機率（萬分比，index 0 = 1 顆）。
func CloneOdds(two, three, four int) [4]int {
	four = max(0, min(10_000, four))
	three = max(three, four)
	two = max(two, three)
	return [4]int{10_000 - two, two - three, three - four, four}
}

// MutateDuration 突變研究的時間。
func MutateDuration() time.Duration { return time.Duration(Current().MutateMinutes) * time.Minute }

// CropSpec 雜交作物的目錄資料（測試夾具用來重設；正式資料由 Migration 0039、0054 寫入）。價格由雙親依 HybridPriceOf 計算。
type CropSpec struct {
	Code, Name               string
	GrowSeconds, HarvestQty  int
	VariantCode, VariantName string
	Seasons                  []string // nil = 不限
}

// HybridCrops 雜交作物（依 Hybrids 順序；0039 的 12 種＋0054 的 10 種）。
var HybridCrops = []CropSpec{
	{"golden_grain", "黃金穀物", 7200, 3, "sun_grain", "太陽穀", nil},
	{"rainbow_carrot", "彩虹蘿蔔", 14400, 4, "aurora_carrot", "極光蘿蔔", []string{"spring", "autumn", "winter"}},
	{"purple_berry", "紫莓", 43200, 5, "midnight_berry", "午夜紫莓", nil},
	{"honey_melon", "蜜糖瓜", 64800, 4, "sugar_crystal_melon", "糖晶瓜", []string{"spring", "summer", "autumn"}},
	{"lantern_gourd", "燈籠瓜", 43200, 4, "golden_lantern_gourd", "金燈籠瓜", []string{"summer", "autumn", "winter"}},
	{"starry_night_flower", "星夜花", 86400, 3, "galaxy_flower", "銀河花", []string{"spring", "winter"}},
	{"ruby_corn", "紅寶玉米", 14400, 4, "blaze_corn", "烈焰玉米", []string{"spring", "summer", "winter"}},
	{"sakura_wheat", "櫻花麥", 18000, 4, "night_sakura_wheat", "夜櫻麥", nil},
	{"sunset_squash", "夕陽瓜", 28800, 4, "afterglow_squash", "晚霞瓜", []string{"summer", "autumn", "winter"}},
	{"jade_grape", "翡翠葡萄", 72000, 5, "imperial_jade_grape", "帝王翡翠葡萄", []string{"spring", "summer", "autumn"}},
	{"dawn_melon", "曙光瓜", 72000, 3, "corona_melon", "日冕瓜", nil},
	{"crimson_moon_flower", "赤月花", 64800, 3, "blood_moon_flower", "血月花", []string{"spring", "winter"}},
	// 2026-12-09 新增（Migration 0054）
	{"flash_sprout", "閃電芽菜", 1200, 2, "thunder_sprout", "雷光芽菜", nil},
	{"slumber_melon", "沉睡巨瓜", 172800, 4, "dream_melon", "夢境巨瓜", []string{"spring", "summer", "winter"}},
	{"gem_berry", "寶石莓", 57600, 2, "diamond_berry", "鑽石莓", nil},
	{"spore_wheat", "菌絲麥", 10800, 3, "golden_spore_wheat", "金孢麥", nil},
	{"woodear_gourd", "菇木瓜", 43200, 4, "ancient_wood_gourd", "古木瓜", []string{"summer", "autumn"}},
	{"sugar_beet", "糖蜜甜菜", 36000, 4, "crystal_beet", "晶糖甜菜", nil},
	{"resin_cone", "琥珀松果", 28800, 3, "golden_cone", "金松果", nil},
	{"herb_berry", "百草莓", 21600, 4, "ginseng_berry", "人蔘莓", []string{"spring", "summer", "winter"}},
	{"gear_gourd", "齒輪瓜", 43200, 3, "brass_gourd", "黃銅瓜", nil},
	{"prism_flower", "七彩星花", 86400, 3, "aurora_prism_flower", "極光星花", []string{"spring", "autumn", "winter"}},
}
