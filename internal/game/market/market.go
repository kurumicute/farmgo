// Package market 玩家市集與借花粉的規則（Go 版新增，2026-12-18，Migration 0058；設計見「玩家市集_流程圖.md」）。
//
// 玩家市集：每位玩家一間賣場（開店後可以升級增加格數），上架作物、加工品、山洞素材與特殊種子，照標價讓別人選數量購買。
// 市集不分群組（所有群組的賣場都看得到、買得到）。
//   - 上架時物品先從倉庫、素材背包或種子庫移出；72 小時到期，剩下的放在「待取回」。
//   - 擺攤費 = 上架總價 × ListFeePct%（最低 ListFeeMin、最高 ListFeeMax），上架時付、不退；
//     成交手續費 = 成交金額 × TradeFeePct%，從賣家收入扣。
//   - 最高價 = 參考價 × 倍率（種子與其他商品分開設定），沒有最低價。
//   - 防止小號轉金幣：雙方等級與建立天數門檻、每人每天買入總額、同一對玩家每天成交總額、買到的東西 24 小時內不能再上架。
//
// 讓市集比較多人用（2026-12-25 使用者要求，Migration 0070，見 orders.go）：
//   - 免費小攤位：沒開店也能放 StallSlots 件（賣場等級 0）。
//   - 收購單：貼「收什麼、幾個、每個多少」，金幣先扣住；別人直接交貨，不用開店。上限和一般購買算同一個額度。
//   - 官方收購：每天 OfficialCount 張，單價是參考價的 OfficialPct%，數量固定、每人有上限（會產生金幣，所以總價固定）。
//
// 借花粉：開放種子庫的種子讓「和自己有共同群組」的玩家借用花粉來雜交，借的人付謝禮給出借的人，另外付系統手續費；
// 雜交成功時出借的人也拿到一顆一樣的種子。數值可在管理網站「玩家市集與借花粉」調整（featurecfg key = ConfigKey）。
package market

import (
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/gameerr"
)

const ConfigKey = "market"

const (
	// MaxLevel 賣場最高等級（Lv.1 開店，之後升級 6 次）。
	MaxLevel = 7
	// TitleMaxLen 賣場標題最多幾個字。
	TitleMaxLen = 20
	// PageSize 市集總覽每頁幾件商品。
	PageSize = 10
	// MaxListQty 一格最多上架幾個（輸入框的上限）。
	MaxListQty = 9999
)

// Config 目前生效的設定。
type Config struct {
	Enabled      bool
	OpenGold     int               // 開店費
	UpgradeGold  [MaxLevel + 1]int // UpgradeGold[n]：從 Lv.n-1 升到 Lv.n 的費用（n = 2..MaxLevel）
	BaseSlots    int               // Lv.1 的格數
	SlotStep     int               // 每升一級增加幾格
	TitleGold    int               // 改標題的費用（每天最多改 1 次）
	ListHours    int               // 上架期限（小時）
	ListFeePct   int               // 擺攤費（上架總價的 %）
	ListFeeMin   int               // 擺攤費下限
	ListFeeMax   int               // 擺攤費上限
	TradeFeePct  int               // 成交手續費（成交金額的 %）
	SeedPriceX   int               // 特殊種子的最高價倍率（作物基本售價 ×）
	ItemPriceX   int               // 其他商品的最高價倍率（參考價 ×）
	SuggestLow   int               // 建議售價下限（參考價的 %）
	SuggestHigh  int               // 建議售價上限（參考價的 %）
	BuyerDayCap  int               // 每人每天買入總額
	PairDayCap   int               // 同一對玩家每天成交總額（雙向合計）
	ResaleHours  int               // 買到的東西幾小時內不能再上架
	MinLevel     int               // 雙方的農場等級門檻
	MinFarmDays  int               // 雙方的農場至少建立幾天
	MaterialRefs map[string]int    // 山洞素材的參考價

	// 小攤位、收購單、官方收購（2026-12-25）
	StallSlots       int // 沒開店的人可以放幾件（0 = 關閉）
	OrderSlots       int // 每人最多同時幾張收購單（0 = 關閉）
	OrderHours       int // 收購單期限（小時）
	OfficialCount    int // 每天幾張官方收購（0 = 關閉）
	OfficialValue    int // 每張官方收購的總價
	OfficialPct      int // 官方收購的單價（參考價的 %）
	OfficialSharePct int // 每人最多交總數的幾 %

	// 借花粉
	PollenSystemFee    int // 每次借用的固定手續費
	PollenFeePct       int // 另外收謝禮的 %
	PollenFeeX         int // 謝禮上限（作物基本售價 ×）
	PollenOpenMax      int // 每人最多開放幾顆種子
	PollenPerSeedDay   int // 每顆開放的種子每天最多借出幾次
	PollenPerBorrowDay int // 每人每天最多借用幾次
	PollenPairDay      int // 同一對玩家每天最多借用幾次
}

// MaterialOrder 可以上架的山洞素材（不含假幣：假幣能換金幣）與預設參考價（「玩家市集_流程圖.md」5-2 節）。
var MaterialOrder = []string{"sawdust", "wood", "stone", "resin", "herb", "copper_ore", "iron_ore", "gear", "crystal",
	"ancient_core", "machine_core"}

var materialDefaults = map[string]int{
	"sawdust": 100, "wood": 500, "stone": 500, "resin": 1000, "herb": 1250, "copper_ore": 2000,
	"iron_ore": 5000, "gear": 10000, "crystal": 15000, "ancient_core": 40000, "machine_core": 40000,
}

func defaults() featurecfg.Value {
	v := featurecfg.Value{
		"enabled": 1, "open_gold": 10_000,
		// 升級費用用方案 B（2026-12-18 使用者決定）：單級不超過 300 萬，全部升滿（含開店）累計 1,000 萬
		"upgrade_2": 50_000, "upgrade_3": 940_000, "upgrade_4": 1_500_000, "upgrade_5": 2_000_000,
		"upgrade_6": 2_500_000, "upgrade_7": 3_000_000,
		"base_slots": 3, "slot_step": 2, "title_gold": 500,
		"list_hours": 72, "list_fee_pct": 0, "list_fee_min": 0, // 擺攤費 2026-12-18 使用者要求拿掉（原本 3%、最低 20）
		"list_fee_max": 10_000, "trade_fee_pct": 5,
		"seed_price_x": 5, "item_price_x": 5, "suggest_low_pct": 80, "suggest_high_pct": 150,
		"buyer_day_cap": 600_000, "pair_day_cap": 150_000, "resale_hours": 24, "min_level": 5, "min_farm_days": 3,
		"stall_slots": 1, "order_slots": 3, "order_hours": 72,
		"official_count": 3, "official_value": 60_000, "official_pct": 120, "official_share_pct": 25,
		"pollen_system_fee": 200, "pollen_fee_pct": 10, "pollen_fee_x": 5, "pollen_open_max": 3,
		"pollen_per_seed_day": 3, "pollen_per_borrow_day": 2, "pollen_pair_day": 1,
	}
	for code, n := range materialDefaults {
		v["ref_"+code] = n
	}
	return v
}

type field struct {
	key, label string
	low, high  int
	ptr        func(*Config) *int
}

var fields = []field{
	{"open_gold", "開店費", 0, 100_000_000, func(c *Config) *int { return &c.OpenGold }},
	{"upgrade_2", "升到 Lv.2 的費用", 0, 1_000_000_000, func(c *Config) *int { return &c.UpgradeGold[2] }},
	{"upgrade_3", "升到 Lv.3 的費用", 0, 1_000_000_000, func(c *Config) *int { return &c.UpgradeGold[3] }},
	{"upgrade_4", "升到 Lv.4 的費用", 0, 1_000_000_000, func(c *Config) *int { return &c.UpgradeGold[4] }},
	{"upgrade_5", "升到 Lv.5 的費用", 0, 1_000_000_000, func(c *Config) *int { return &c.UpgradeGold[5] }},
	{"upgrade_6", "升到 Lv.6 的費用", 0, 1_000_000_000, func(c *Config) *int { return &c.UpgradeGold[6] }},
	{"upgrade_7", "升到 Lv.7 的費用", 0, 1_000_000_000, func(c *Config) *int { return &c.UpgradeGold[7] }},
	{"base_slots", "Lv.1 的格數", 1, 25, func(c *Config) *int { return &c.BaseSlots }},
	{"slot_step", "每升一級增加幾格", 0, 5, func(c *Config) *int { return &c.SlotStep }},
	{"title_gold", "改標題的費用", 0, 1_000_000, func(c *Config) *int { return &c.TitleGold }},
	{"list_hours", "上架期限（小時）", 1, 720, func(c *Config) *int { return &c.ListHours }},
	{"list_fee_pct", "擺攤費（上架總價的 %）", 0, 50, func(c *Config) *int { return &c.ListFeePct }},
	{"list_fee_min", "擺攤費下限", 0, 1_000_000, func(c *Config) *int { return &c.ListFeeMin }},
	{"list_fee_max", "擺攤費上限", 0, 100_000_000, func(c *Config) *int { return &c.ListFeeMax }},
	{"trade_fee_pct", "成交手續費（成交金額的 %）", 0, 50, func(c *Config) *int { return &c.TradeFeePct }},
	{"seed_price_x", "特殊種子最高價（作物基本售價 ×）", 1, 100, func(c *Config) *int { return &c.SeedPriceX }},
	{"item_price_x", "其他商品最高價（參考價 ×）", 1, 100, func(c *Config) *int { return &c.ItemPriceX }},
	{"suggest_low_pct", "建議售價下限（參考價的 %）", 1, 1000, func(c *Config) *int { return &c.SuggestLow }},
	{"suggest_high_pct", "建議售價上限（參考價的 %）", 1, 1000, func(c *Config) *int { return &c.SuggestHigh }},
	{"buyer_day_cap", "每人每天買入總額", 0, 1_000_000_000, func(c *Config) *int { return &c.BuyerDayCap }},
	{"pair_day_cap", "同一對玩家每天成交總額", 0, 1_000_000_000, func(c *Config) *int { return &c.PairDayCap }},
	{"resale_hours", "買到的東西幾小時內不能再上架", 0, 720, func(c *Config) *int { return &c.ResaleHours }},
	{"min_level", "等級門檻", 1, 100, func(c *Config) *int { return &c.MinLevel }},
	{"min_farm_days", "農場至少建立幾天", 0, 365, func(c *Config) *int { return &c.MinFarmDays }},
	{"stall_slots", "免費小攤位可以放幾件（0 = 關閉）", 0, 5, func(c *Config) *int { return &c.StallSlots }},
	{"order_slots", "每人最多同時幾張收購單（0 = 關閉）", 0, 10, func(c *Config) *int { return &c.OrderSlots }},
	{"order_hours", "收購單期限（小時）", 1, 720, func(c *Config) *int { return &c.OrderHours }},
	{"official_count", "每天幾張官方收購（0 = 關閉）", 0, 6, func(c *Config) *int { return &c.OfficialCount }},
	{"official_value", "每張官方收購的總價", 100, 10_000_000, func(c *Config) *int { return &c.OfficialValue }},
	{"official_pct", "官方收購單價（參考價的 %）", 50, 300, func(c *Config) *int { return &c.OfficialPct }},
	{"official_share_pct", "官方收購每人最多交總數的幾 %", 1, 100, func(c *Config) *int { return &c.OfficialSharePct }},
	{"pollen_system_fee", "借花粉的固定手續費", 0, 1_000_000, func(c *Config) *int { return &c.PollenSystemFee }},
	{"pollen_fee_pct", "借花粉另外收謝禮的 %", 0, 100, func(c *Config) *int { return &c.PollenFeePct }},
	{"pollen_fee_x", "謝禮上限（作物基本售價 ×）", 0, 100, func(c *Config) *int { return &c.PollenFeeX }},
	{"pollen_open_max", "每人最多開放幾顆種子", 0, 25, func(c *Config) *int { return &c.PollenOpenMax }},
	{"pollen_per_seed_day", "每顆種子每天最多借出幾次", 0, 100, func(c *Config) *int { return &c.PollenPerSeedDay }},
	{"pollen_per_borrow_day", "每人每天最多借用幾次", 0, 100, func(c *Config) *int { return &c.PollenPerBorrowDay }},
	{"pollen_pair_day", "同一對玩家每天最多借用幾次", 0, 100, func(c *Config) *int { return &c.PollenPairDay }},
}

func parse(raw featurecfg.Value) (*Config, error) {
	c := &Config{MaterialRefs: map[string]int{}}
	n, err := featurecfg.IntValue(raw["enabled"], "開放玩家市集", 0, 1)
	if err != nil {
		return nil, err
	}
	c.Enabled = n == 1
	for _, f := range fields {
		n, err := featurecfg.IntValue(raw[f.key], f.label, f.low, f.high)
		if err != nil {
			return nil, err
		}
		*f.ptr(c) = n
	}
	for _, code := range MaterialOrder {
		n, err := featurecfg.IntValue(raw["ref_"+code], "素材參考價（"+code+"）", 1, 10_000_000)
		if err != nil {
			return nil, err
		}
		c.MaterialRefs[code] = n
	}
	if c.ListFeeMin > c.ListFeeMax {
		return nil, gameerr.Validationf("擺攤費下限不能大於上限。")
	}
	if c.SuggestLow > c.SuggestHigh {
		return nil, gameerr.Validationf("建議售價下限不能大於上限。")
	}
	return c, nil
}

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
	for _, f := range fields {
		out[f.key] = *f.ptr(c)
	}
	for _, code := range MaterialOrder {
		out["ref_"+code] = c.MaterialRefs[code]
	}
	return out, nil
}

var (
	cfgMu      sync.Mutex
	cfgVersion = -1
	cfgCache   *Config
)

// Current 目前生效的設定（管理網站存的設定缺欄位時，用預設值補上）。
func Current() *Config {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if v := featurecfg.Version(); cfgCache == nil || cfgVersion != v {
		raw := defaults()
		for k, x := range featurecfg.Get(ConfigKey) {
			raw[k] = x
		}
		c, err := parse(raw)
		if err != nil {
			c, _ = parse(defaults())
		}
		cfgCache, cfgVersion = c, v
	}
	return cfgCache
}

// ---------- 賣場 ----------

// Slots 賣場 Lv.level 的格數；0 級是免費小攤位。
func (c *Config) Slots(level int) int {
	if level <= 0 {
		return c.StallSlots
	}
	return c.BaseSlots + (max(1, level)-1)*c.SlotStep
}

// UpgradeCost 從 Lv.level 升到下一級的費用；已經最高級時 ok = false。
func (c *Config) UpgradeCost(level int) (int, bool) {
	if level < 1 || level >= MaxLevel {
		return 0, false
	}
	return c.UpgradeGold[level+1], true
}

// HasListFee 有沒有擺攤費（比例與下限都是 0 時不收，畫面也不提）。
func (c *Config) HasListFee() bool { return c.ListFeePct > 0 || c.ListFeeMin > 0 }

// ListFee 擺攤費：上架總價 × ListFeePct%（無條件進位），夾在 [ListFeeMin, ListFeeMax]。
func (c *Config) ListFee(total int) int {
	fee := (total*c.ListFeePct + 99) / 100
	return min(c.ListFeeMax, max(c.ListFeeMin, fee))
}

// TradeFee 成交手續費：成交金額 × TradeFeePct%（無條件捨去）。
func (c *Config) TradeFee(total int) int { return total * c.TradeFeePct / 100 }

// MaxPrice 最高單價：參考價 × 倍率（參考價至少算 1）。
func (c *Config) MaxPrice(ref int, seed bool) int {
	x := c.ItemPriceX
	if seed {
		x = c.SeedPriceX
	}
	return max(1, ref) * x
}

// Suggest 建議售價區間（參考價 × SuggestLow%～SuggestHigh%，至少 1）。
func (c *Config) Suggest(ref int) (int, int) {
	return max(1, ref*c.SuggestLow/100), max(1, ref*c.SuggestHigh/100)
}

// ---------- 借花粉 ----------

// PollenMaxFee 謝禮上限：作物基本售價 × PollenFeeX。
func (c *Config) PollenMaxFee(sellPrice int) int { return max(0, sellPrice) * c.PollenFeeX }

// PollenSystemCharge 借用時系統收的手續費：固定費用＋謝禮 × PollenFeePct%（無條件捨去）。
func (c *Config) PollenSystemCharge(fee int) int { return c.PollenSystemFee + fee*c.PollenFeePct/100 }

// ---------- 賣場標題 ----------

var (
	titleURL   = regexp.MustCompile(`(?i)(https?://\S*|www\.\S*|discord\.gg/\S*|\S+\.(com|net|org|gg|io|tw|me|xyz|app)(/\S*)?)`)
	titleEmoji = regexp.MustCompile(`<a?:\w*:\d*>|<[@#][!&]?\d*>|<t:\d+(:\w)?>`)
	titleMarks = strings.NewReplacer("@", "", "*", "", "_", "", "~", "", "`", "", "|", "", ">", "", "<", "", "#", "",
		"[", "", "]", "", "(", "", ")", "", "\\", "", ":", "")
)

// CleanTitle 整理賣場標題（會出現在 Discord 與網站）：去掉換行、@、網址、Discord 表情與標記、Markdown 符號，
// 連續空白合成一個；結果是 1–TitleMaxLen 個字，否則回傳錯誤。
func CleanTitle(raw string) (string, error) {
	s := titleEmoji.ReplaceAllString(raw, "")
	s = titleURL.ReplaceAllString(s, "")
	s = titleMarks.Replace(s)
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) { // 換行、零寬字元
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "", gameerr.Validationf("賣場標題不能空白（網址、@、表情符號代碼與 Markdown 符號會被去掉）。")
	}
	if utf8.RuneCountInString(s) > TitleMaxLen {
		return "", gameerr.Validationf("賣場標題最多 %d 個字。", TitleMaxLen)
	}
	return s, nil
}

// StallTitle 免費小攤位的標題「〇〇的小攤位」。
func StallTitle(farmName string) string { return ownerTitle(farmName, "的小攤位") }

// DefaultTitle 預設標題「〇〇的賣場」（農場名稱太長時截斷）。
func DefaultTitle(farmName string) string { return ownerTitle(farmName, "的賣場") }

func ownerTitle(farmName, suffix string) string {
	name, _ := CleanTitle(farmName)
	name = strings.TrimSuffix(name, "的農場") // 「阿明的農場」→「阿明的賣場」，不要變成「阿明的農場的賣場」
	limit := TitleMaxLen - utf8.RuneCountInString(suffix)
	if r := []rune(name); len(r) > limit {
		name = string(r[:limit])
	}
	if strings.TrimSpace(name) == "" {
		return "我" + suffix
	}
	return name + suffix
}

func init() {
	featurecfg.Register(ConfigKey, "玩家市集與借花粉", defaults, ValidateConfig)
}
