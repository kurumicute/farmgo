package town

import (
	"slices"
	"sync"

	"farmgm/internal/game/balance"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/gameerr"
)

// ConfigKey 管理網站「群組小鎮」的設定鍵。
const ConfigKey = "town"

// BuildingConfig 一棟建築的設定。
type BuildingConfig struct {
	Open      bool
	Effects   []int // 每級的加成（MaxLevel 個，不遞減）
	BuildBP   int   // 建造費率（B＝成員昨天平均收入的萬分比；2026-12-21 前是 S 的萬分比）
	UpkeepPct int   // 維護比例（加成帶來的收入的 %）
	MaxTotal  int   // Lv.1～10 建造費合計的上限（0 = 不限）：依 B 算出的合計超過時各級按比例壓低（2026-12-19）
}

// Config 目前生效的設定（唯讀）。
type Config struct {
	Enabled      bool
	MinLevel     int // 農場幾級以上才能捐
	MinDonation  int // 一次最少捐多少
	DailyCap     int // 每天手動捐款的上限（0 = 不限）
	GrowthPct    int // 建造費每級的倍率（%）
	MinBuild     int // Lv.1 的最低建造費
	MinUpkeepPct int // 最低維護費 = 最低建造費 × 這個 %
	UpkeepScale  int // 維護費倍率（%）：算好的維護費（含最低維護費）再乘上這個（2026-12-18 使用者要求再降 25%，預設 75；2026-12-19 再少 10%，預設 67；2026-12-21 再降 40%，預設 40）
	RunDays      int // 每次續約運轉幾天
	FundWeeks    int // 維護基金最多存幾次的維護費
	StallDays    int // 連續停工幾天降一級
	LockDays     int // 升級目標鎖定幾天
	GoldPerPoint int // 捐多少金幣得 1 點建設點
	PointValue   int // 1 點可以換價值多少金幣的道具
	RankBonus    [3]int
	Anonymous    bool // 繁榮榜上其他群組不顯示名稱
	Buildings    map[string]BuildingConfig
	RedeemItems  []string // 建設點商店可以換的道具（顯示順序；2026-11-29 改成可設定）
	// 建設點商店的限定商品（2026-12-26，special.go；依 Specials、Souvenirs 的順序，點數 0 = 不賣）
	SpecialPoints, SpecialWeekly []int // 每週限量的道具：1 個要幾點、每人每週最多幾個
	SouvenirPoints               []int // 小鎮收藏（名牌、稱號）：要幾點
	// 種子實驗室（2026-12-19）：每級加成是育苗 2、3、4 顆的機率（萬分比），另外附帶雜交成功率與研究時間
	SeedLabCrossPct     int // 雜交成功率加成 = 育苗加成 × 這個 %
	SeedLabThreePct     int // 育苗 3 顆以上的機率加成 = 育苗加成（2 顆以上）× 這個 %（2026-12-19：Lv.10 +30%）
	SeedLabFourPct      int // 育苗 4 顆的機率 = 育苗加成（2 顆以上）× 這個 %（2026-12-19：Lv.10 +20%）
	SeedLabTimePerLevel int // 育苗、雜交、突變研究的時間每級 -%
	// 投票暫停（2026-12-19）：群組成員投票讓建築到期後不再續約（不扣維護費、不降級），恢復也要投票
	VoteNeeded int // 需要幾票（小鎮成員比這個少時，全部成員都投就算通過）
	VoteHours  int // 一票的有效時間（小時）
}

// 預設每級加成。
var (
	DefaultMarketEffects   = []int{3, 5, 7, 8, 9, 10, 11, 12, 13, 14}                // 售價 %
	DefaultWindmillEffects = []int{4, 7, 10, 11, 12, 13, 14, 15, 16, 17}             // 生長時間 %
	DefaultLabEffects      = []int{100, 200, 300, 350, 400, 450, 500, 550, 600, 650} // 品質萬分比
	DefaultShrineEffects   = []int{30, 60, 100, 115, 130, 145, 160, 175, 190, 200}   // 突變萬分比
	// DefaultSeedLabEffects 種子實驗室：育苗得到 2 顆以上的機率 +（萬分比；2026-12-19 使用者要求最高級 40%）。
	// 3 顆以上、4 顆的機率是這個值的 seedlab_three_pct%、seedlab_four_pct%（使用者要求 Lv.10 分別 +30%、+20%）
	DefaultSeedLabEffects = []int{800, 1200, 1600, 2000, 2400, 2700, 3000, 3300, 3600, 4000}
	// defaultBuildBP 建造費率（B 的萬分比）。2026-12-21 使用者要求改看成員昨天的平均收入、Lv.1～10 合計約 B × 107 天
	// （9441 × (1.5^10 − 1) / 0.5 / 10000 ≈ 107；以正式環境 2026-12-20 收入最高的群組約 1,000 萬）。原本看 S：市集 400、其他 300。
	defaultBuildBP = map[string]int{Market: 9441, Windmill: 9441, Lab: 9441, Shrine: 9441, SeedLab: 9441}
	// defaultMaxTotal 建造費合計上限（2026-12-19 使用者要求種子實驗室最多 1,000 萬；其他建築不限）
	defaultMaxTotal  = map[string]int{SeedLab: 10_000_000}
	defaultUpkeepPct = map[string]int{Market: 30, Windmill: 20, Lab: 15, Shrine: 15, SeedLab: 15} // 2026-12-18 使用者要求維護費少 50%（原本 60／40／30／30）
	// 研究所、神社 2026-12-18 開放；種子實驗室 2026-12-19 新增
	defaultOpen = map[string]bool{Market: true, Windmill: true, Lab: true, Shrine: true, SeedLab: true}
)

// optional 這棟建築可以在設定關閉（open_代碼）。
func optional(code string) bool { return code == Lab || code == Shrine || code == SeedLab }

func defaultEffects(code string) []int {
	switch code {
	case Market:
		return DefaultMarketEffects
	case Windmill:
		return DefaultWindmillEffects
	case Lab:
		return DefaultLabEffects
	case SeedLab:
		return DefaultSeedLabEffects
	}
	return DefaultShrineEffects
}

func defaults() featurecfg.Value {
	v := featurecfg.Value{"enabled": 1, "min_level": 2, "min_donation": 1_000, "daily_cap": 1_000_000,
		"growth_pct": 150, "min_build": 5_000, "min_upkeep_pct": 15, "upkeep_scale_pct": 40, "run_days": 7, "fund_weeks": 2,
		"stall_days": 14, "lock_days": 14, "gold_per_point": 10_000, "point_value": 1_000,
		"rank_bonus_1": 20, "rank_bonus_2": 10, "rank_bonus_3": 5, "anonymous": 0,
		"seedlab_cross_pct": 25, "seedlab_time_per_level": 2,
		"seedlab_three_pct": 75, "seedlab_four_pct": 50, "vote_needed": 3, "vote_hours": 72}
	v["redeem_items"] = toAnyStrings(DefaultRedeemItems)
	v["special_points"], v["special_weekly"] = toAny(defaultSpecialPoints), toAny(defaultSpecialWeekly)
	v["souvenir_points"] = toAny(defaultSouvenirPoints)
	for _, d := range Defs {
		v[d.Code+"_effects"] = toAny(defaultEffects(d.Code))
		v[d.Code+"_build_bp"] = defaultBuildBP[d.Code]
		v[d.Code+"_upkeep_pct"] = defaultUpkeepPct[d.Code]
		v[d.Code+"_max_total"] = defaultMaxTotal[d.Code]
		if optional(d.Code) {
			open := 0
			if defaultOpen[d.Code] {
				open = 1
			}
			v["open_"+d.Code] = open
		}
	}
	return v
}

func toAnyStrings(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

func toAny(list []int) []any {
	out := make([]any, len(list))
	for i, n := range list {
		out[i] = n
	}
	return out
}

type field struct {
	key, label string
	low, high  int
	ptr        func(*Config) *int
}

var fields = []field{
	{"min_level", "農場幾級以上才能捐", 1, 100, func(c *Config) *int { return &c.MinLevel }},
	{"min_donation", "一次最少捐多少", 1, 1_000_000_000, func(c *Config) *int { return &c.MinDonation }},
	{"daily_cap", "每天手動捐款上限（0 = 不限）", 0, 1_000_000_000_000, func(c *Config) *int { return &c.DailyCap }},
	{"growth_pct", "建造費每級倍率（%）", 100, 500, func(c *Config) *int { return &c.GrowthPct }},
	{"min_build", "Lv.1 最低建造費", 1, 1_000_000_000, func(c *Config) *int { return &c.MinBuild }},
	{"min_upkeep_pct", "最低維護費（最低建造費的 %）", 0, 1000, func(c *Config) *int { return &c.MinUpkeepPct }},
	{"upkeep_scale_pct", "維護費倍率（%，套在全部維護費上）", 0, 1000, func(c *Config) *int { return &c.UpkeepScale }},
	{"run_days", "每次續約運轉幾天", 1, 60, func(c *Config) *int { return &c.RunDays }},
	{"fund_weeks", "維護基金最多存幾次的維護費", 1, 52, func(c *Config) *int { return &c.FundWeeks }},
	{"stall_days", "連續停工幾天降一級", 1, 365, func(c *Config) *int { return &c.StallDays }},
	{"lock_days", "升級目標鎖定幾天", 1, 365, func(c *Config) *int { return &c.LockDays }},
	{"gold_per_point", "捐多少金幣得 1 點建設點", 1, 1_000_000_000, func(c *Config) *int { return &c.GoldPerPoint }},
	{"point_value", "1 點建設點換價值多少金幣的道具", 1, 1_000_000_000, func(c *Config) *int { return &c.PointValue }},
	{"rank_bonus_1", "繁榮榜第 1 名建設點加碼（%）", 0, 1000, func(c *Config) *int { return &c.RankBonus[0] }},
	{"rank_bonus_2", "繁榮榜第 2 名建設點加碼（%）", 0, 1000, func(c *Config) *int { return &c.RankBonus[1] }},
	{"rank_bonus_3", "繁榮榜第 3 名建設點加碼（%）", 0, 1000, func(c *Config) *int { return &c.RankBonus[2] }},
	{"seedlab_cross_pct", "種子實驗室：雜交成功率加成（育苗加成的 %）", 0, 200, func(c *Config) *int { return &c.SeedLabCrossPct }},
	{"seedlab_time_per_level", "種子實驗室：每級縮短研究時間（%）", 0, 8, func(c *Config) *int { return &c.SeedLabTimePerLevel }},
	{"vote_needed", "暫停／恢復建築需要幾票", 1, 25, func(c *Config) *int { return &c.VoteNeeded }},
	{"vote_hours", "暫停／恢復的投票有效幾小時", 1, 720, func(c *Config) *int { return &c.VoteHours }},
	{"seedlab_three_pct", "種子實驗室：3 顆以上的機率加成（2 顆加成的 %）", 0, 100, func(c *Config) *int { return &c.SeedLabThreePct }},
	{"seedlab_four_pct", "種子實驗室：4 顆的機率（2 顆加成的 %）", 0, 100, func(c *Config) *int { return &c.SeedLabFourPct }},
}

func flag(raw featurecfg.Value, key, label string) (bool, error) {
	n, err := featurecfg.IntValue(raw[key], label, 0, 1)
	return n == 1, err
}

// effectCap 這棟建築每級加成的上限（活動效果的範圍上限）。
func effectCap(d Def) int {
	switch d.Effect {
	case "sell_price_pct":
		return balance.EventSellPricePctRange.High - 100
	case "grow_reduction_pct":
		return balance.EventMaxGrowReductionPct
	case "quality_bonus_bp":
		return balance.EventMaxQualityBonusBP
	case "lab_clone_bp":
		return 5_000 // 種子實驗室：育苗 2、3、4 顆的機率最多各 +50%
	}
	return balance.EventMaxMutationBonusBP
}

func parse(raw featurecfg.Value) (*Config, error) {
	raw = withDefaults(raw)
	c := &Config{Buildings: map[string]BuildingConfig{}}
	var err error
	if c.Enabled, err = flag(raw, "enabled", "是否開放"); err != nil {
		return nil, err
	}
	if c.Anonymous, err = flag(raw, "anonymous", "繁榮榜匿名顯示其他群組"); err != nil {
		return nil, err
	}
	for _, f := range fields {
		n, err := featurecfg.IntValue(raw[f.key], f.label, f.low, f.high)
		if err != nil {
			return nil, err
		}
		*f.ptr(c) = n
	}
	for _, d := range Defs {
		b := BuildingConfig{Open: defaultOpen[d.Code]}
		if optional(d.Code) {
			if b.Open, err = flag(raw, "open_"+d.Code, d.Name+"是否開放"); err != nil {
				return nil, err
			}
		}
		if b.Effects, err = featurecfg.IntList(raw[d.Code+"_effects"], d.Name+"每級加成", 1, effectCap(d), MaxLevel, MaxLevel); err != nil {
			return nil, err
		}
		for i := 1; i < len(b.Effects); i++ {
			if b.Effects[i] < b.Effects[i-1] {
				return nil, gameerr.Validationf("%s每級加成不能比前一級低（Lv.%d）", d.Name, i+1)
			}
		}
		if b.BuildBP, err = featurecfg.IntValue(raw[d.Code+"_build_bp"], d.Name+"建造費率（成員昨天平均收入的萬分比）", 1, 1_000_000); err != nil {
			return nil, err
		}
		if b.UpkeepPct, err = featurecfg.IntValue(raw[d.Code+"_upkeep_pct"], d.Name+"維護比例（%）", 0, 1000); err != nil {
			return nil, err
		}
		if b.MaxTotal, err = featurecfg.IntValue(raw[d.Code+"_max_total"], d.Name+"建造費合計上限（0 = 不限）", 0, 1_000_000_000_000); err != nil {
			return nil, err
		}
		c.Buildings[d.Code] = b
	}
	if c.RedeemItems, err = redeemItems(raw["redeem_items"]); err != nil {
		return nil, err
	}
	if err = parseSpecials(raw, c); err != nil {
		return nil, err
	}
	return c, nil
}

// withDefaults 補上設定快照裡沒有的欄位（之後新增的建築與設定用預設值；2026-12-19），不改動原本的值。
func withDefaults(raw featurecfg.Value) featurecfg.Value {
	def := defaults()
	missing := false
	for k := range def {
		if _, ok := raw[k]; !ok {
			missing = true
			break
		}
	}
	if !missing {
		return raw
	}
	out := make(featurecfg.Value, len(def))
	for k, v := range raw {
		out[k] = v
	}
	for k, v := range def {
		if _, ok := out[k]; !ok {
			out[k] = v
		}
	}
	return out
}

// MaxRedeemItems 建設點商店最多幾種道具（Discord 選單最多 25 項）。
const MaxRedeemItems = 25

// redeemItems 建設點商店的道具：消耗型道具的代碼，不能重複。舊設定沒有這個欄位時用預設清單。
func redeemItems(raw any) ([]string, error) {
	if raw == nil {
		return DefaultRedeemItems, nil
	}
	list, ok := featurecfg.AsList(raw)
	if !ok || len(list) == 0 || len(list) > MaxRedeemItems {
		return nil, gameerr.Validationf("建設點商店的道具要有 1～%d 種", MaxRedeemItems)
	}
	out := make([]string, 0, len(list))
	for _, x := range list {
		code, _ := x.(string)
		it, ok := balance.Items[code]
		switch {
		case !ok:
			return nil, gameerr.Validationf("建設點商店：沒有「%v」這種道具", x)
		case it.Kind != "consumable":
			return nil, gameerr.Validationf("建設點商店：%s不是消耗型道具，不能換", it.Name)
		case slices.Contains(out, code):
			return nil, gameerr.Validationf("建設點商店：%s重複了", it.Name)
		}
		out = append(out, code)
	}
	return out, nil
}

// ValidateConfig 驗證並正規化設定。
func ValidateConfig(raw featurecfg.Value) (featurecfg.Value, error) {
	c, err := parse(raw)
	if err != nil {
		return nil, err
	}
	b01 := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	out := featurecfg.Value{"enabled": b01(c.Enabled), "anonymous": b01(c.Anonymous)}
	for _, f := range fields {
		out[f.key] = *f.ptr(c)
	}
	for _, d := range Defs {
		b := c.Buildings[d.Code]
		out[d.Code+"_effects"] = toAny(b.Effects)
		out[d.Code+"_build_bp"] = b.BuildBP
		out[d.Code+"_upkeep_pct"] = b.UpkeepPct
		out[d.Code+"_max_total"] = b.MaxTotal
		if optional(d.Code) {
			out["open_"+d.Code] = b01(b.Open)
		}
	}
	out["redeem_items"] = toAnyStrings(c.RedeemItems)
	out["special_points"], out["special_weekly"] = toAny(c.SpecialPoints), toAny(c.SpecialWeekly)
	out["souvenir_points"] = toAny(c.SouvenirPoints)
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

func init() {
	featurecfg.Register(ConfigKey, "群組小鎮", defaults, ValidateConfig)
}
