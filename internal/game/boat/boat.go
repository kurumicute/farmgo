// Package boat 漁船與釣點（Go 版新增，2026-12-21，設計見「釣魚深化_流程圖.md」v11）。數值可在管理網站「釣魚深化」調整
// （featurecfg key = ConfigKey）。
//
//   - 漁船 6 級（Names）：Lv.1 舢舨開放 🌊 海岸；Lv.2 快艇上鉤更快；Lv.3 專業漁船可以出航到 ⛵ 外海、船上有 🧭 航海船商；Lv.4 冷藏艙售價加成；
//     Lv.5 深海探測可以出航到 🌀 深海；Lv.6 星海方舟可以當船長去 🌠 傳說海域（2026-12-28，legend.go）。
//     每級要有對應的農場等級；Lv.3、Lv.5、Lv.6 另外要釣魚掉的造船材料。
//   - 每種魚只屬於一個釣點（fish_types.spot），拋竿時只從目前釣點的魚抽；各釣點有自己的稀有度機率與拉扯加難。
//   - 海岸以上有 🔥 連竿（連續釣到，每連售價 +StreakPct%）與 ⭐ 品相（拉扯沒失誤 +Star3Pct%、失誤 1 次 +Star2Pct%）。
//     小溪全部是 0，售價和以前一樣。
//   - 造船材料：海岸釣到魚 PlankBP 機率掉 🪵 防水船板、外海出航釣到魚 HullBP 機率掉 🛡️ 耐壓艙板；連續 PlankPity／HullPity 條
//     沒掉，下一條一定掉（保底）。漁船升到用得到這個材料的等級以後就不再掉。
//   - 出航（第 2 批）：專業漁船可以出航到外海、深海探測可以出航到深海。每次付出航費，TripMinutes 分鐘內拋的竿都在那個釣點；
//     冷卻從出發算 CooldownMinutes，外海、深海共用；每天（台灣時間）最多 TripsPerDay 次。出航時要裝深海誘餌以上（SeaBaits）。
//     出發那天是暴風天時，傳說魚機率改成 StormLegendBP、所有魚的強力衝刺 +StormStrongPct。
//   - 海上（外海、深海）的傳說魚固定機率（各釣點稀有度設定的傳說那一格；魚餌、天氣、學院的傳說加成改加到史詩），
//     多拉 SeaLegendPulls 下、多 SeaLegendDodges 次竄動、體力 +SeaLegendStamina%、強力衝刺 +SeaLegendStrong%，不會無故脫鉤。
//   - 道具（第 3 批，items.go）：漁船 Lv.1 起可以買 🍤 誘魚粉、🔦 集魚燈、🧊 冰鮮箱、🧑‍🏫 釣魚師傅支援；海岸、出航釣到魚時會撿到 🍾 漂流瓶，
//     開出 🛟 保險扣、🪝 三叉鉤、🌟 幸運浮標、🗺️ 海圖。道具只在海岸以上有效。
//   - 釣魚機零件（第 4 批，DropParts）：手動釣魚在海岸、出航時掉 🔩 防鏽齒輪、⚙️ 防水馬達、💠 深海晶核，有保底。
//   - 漁船的等級、目前釣點、連竿、保底計數、出航狀態、道具效果存在 farm_tools（ToolCode）的 settings。
package boat

import (
	"encoding/json"
	"slices"
	"sync"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/numfmt"
)

const (
	ConfigKey = "fishing_boat"
	ToolCode  = "fishing_boat"
	MaxLevel  = 6
	priceMax  = 1_000_000_000
)

// 各級漁船的名稱與表情（等級 1–6）。
var (
	Names = []string{"舢舨", "快艇", "專業漁船", "冷藏艙", "深海探測", "星海方舟"}
	Emoji = []string{"🛶", "🚤", "⛵", "❄️", "🌀", "🌠"}
)

// 漁船等級解鎖的功能。
const (
	LevelCoast     = 1 // 🌊 海岸、連竿、品相
	LevelSpeedboat = 2 // 上鉤等待縮短
	LevelOffshore  = 3 // 出航到外海
	LevelMerchant  = 3 // 🧭 航海船商：出航中可以買魚餌、道具（2026-12-26）
	LevelColdStore = 4 // 售價加成
	LevelAbyss     = 5 // 出航到深海
	LevelLegend    = 6 // 當船長去傳說海域（2026-12-28）
)

// Config 目前生效的設定（唯讀）。
type Config struct {
	Prices      []int // 升到 1–6 級的價格
	FarmLevels  []int // 升到 1–6 級要的農場等級
	PlankQty    int   // 升 Lv.3 要的防水船板
	HullQty     int   // 升 Lv.5 要的耐壓艙板
	PlankBP     int   // 海岸每條魚掉防水船板的機率（萬分比）
	HullBP      int   // 外海每條魚掉耐壓艙板的機率（萬分比）
	PlankPity   int   // 連續幾條沒掉，下一條一定掉
	HullPity    int
	RarityBP    map[int]map[string]int // 各釣點的稀有度機率（小溪用原本的釣魚設定）
	ExtraPulls  []int                  // 各釣點多拉幾下
	ExtraDodges []int                  // 各釣點多幾次竄動
	SpeedPct    int                    // 快艇：上鉤等待縮短 %
	ColdPct     int                    // 冷藏艙：售價 +%
	StreakPct   int                    // 每 1 連竿售價 +%
	StreakMax   int                    // 連竿加成上限 %
	StreakIdle  int                    // 幾分鐘沒拋竿連竿歸零（0 = 不限）
	Star3Pct    int
	Star2Pct    int
	Star3Tense  int // 張力沒超過最大張力的幾 % 才算 ⭐⭐⭐
	// 出航（第 2 批）
	TripFees         []int // 外海、深海的出航費
	TripMinutes      int   // 每次出航幾分鐘
	CooldownMinutes  int   // 從出發算幾分鐘後可以再出航
	TripsPerDay      int   // 每天最多出航幾次（台灣時間 00:00 重置）
	BasketWarn       int   // 出航前魚簍空位少於這個數字時先提醒
	StormLegendBP    int   // 暴風天出航的傳說魚機率（萬分比）
	StormStrongPct   int   // 暴風天出航：所有魚的強力衝刺 +%
	SeaLegendPulls   int   // 海上傳說魚多拉幾下
	SeaLegendDodges  int   // 海上傳說魚多幾次竄動
	SeaLegendStamina int   // 海上傳說魚體力 +%
	SeaLegendStrong  int   // 海上傳說魚強力衝刺 +%
	MerchantPct      int   // 🧭 航海船商：比岸上貴幾 %
	// 道具（第 3 批）
	ItemPrices    []int // 🍤 誘魚粉、🔦 集魚燈、🧊 冰鮮箱、🧑‍🏫 釣魚師傅支援的價格
	PowderCasts   int   // 誘魚粉：接下來幾竿
	PowderPct     int   // 誘魚粉：上鉤等待 −%
	LampMinutes   int   // 集魚燈：幾分鐘
	LampEpicBP    int   // 集魚燈：史詩 +（萬分比）
	LampLegendBP  int   // 集魚燈：傳說 +（萬分比；海上改加到史詩）
	IceMinutes    int   // 冰鮮箱：幾分鐘
	IcePct        int   // 冰鮮箱：售價 +%
	MasterCasts   int   // 釣魚師傅支援：接下來幾竿
	MasterSlipPct int   // 釣魚師傅支援：脫鉤機率降到幾 %
	BottleCoastBP int   // 海岸每條魚撿到漂流瓶的機率（萬分比）
	BottleTripBP  int   // 出航每條魚撿到漂流瓶的機率（萬分比）
	BottleWeights []int // 漂流瓶開出 🛟 保險扣、🪝 三叉鉤、🌟 幸運浮標、🗺️ 海圖的權重
	TridentCasts  int   // 三叉鉤：接下來幾竿
	TridentPct    int   // 三叉鉤：釣到時多 1 條的機率 %
	// 釣魚機零件（第 4 批）：只有手動釣魚掉，連續 *Pity 條沒掉下一條一定掉
	GearCoastBP int // 🔩 防鏽齒輪：海岸（萬分比）
	GearTripBP  int // 🔩 防鏽齒輪：出航
	GearPity    int
	MotorBP     int // ⚙️ 防水馬達：只有出航
	MotorPity   int
	CoreBP      int // 💠 深海晶核：只有深海
	CorePity    int
	// 隨機事件（第 5-1 批，events.go）
	Events EventConfig
	Habits HabitConfig  // 魚的習性（第 6 批）
	Quests QuestConfig  // 漁會委託（第 8 批）
	Upkeep UpkeepConfig // 漁船保養（第 9 批）
	Party  PartyConfig  // 組隊出航（2026-12-22，party.go）
	Legend LegendConfig // 傳說海域、深海魚群動向（2026-12-28，legend.go）
}

// SeaBaits 出航要裝的魚餌（深海誘餌以上；鐵板假餌是路亞用的出航魚餌）。
var SeaBaits = []string{"deep_sea_bait", "dragon_bait", "lure_jig"}

var rarityKeys = []string{"common", "rare", "epic", "legendary"}

func defaults() featurecfg.Value {
	return featurecfg.Value{
		"prices":        []int{50_000, 200_000, 450_000, 800_000, 1_700_000, 3_000_000},
		"farm_levels":   []int{8, 11, 12, 13, 14, 16}, // v11：對齊 VPS 上各等級玩家的收入；2026-12-21 舢舨（海岸）提前到農場 Lv.8
		"plank_qty":     18,
		"hull_qty":      9,
		"plank_bp":      250,
		"hull_bp":       500,
		"plank_pity":    50,
		"hull_pity":     25,
		"coast_bp":      []int{7000, 2000, 800, 200},
		"offshore_bp":   []int{5700, 2800, 1400, 100},
		"abyss_bp":      []int{5200, 3100, 1600, 100},
		"extra_pulls":   []int{0, 1, 1, 2},
		"extra_dodges":  []int{0, 0, 1, 1},
		"speed_pct":     15,
		"cold_pct":      5,
		"streak_pct":    2,
		"streak_max":    20,
		"streak_idle":   0, // 2026-12-24：10 分鐘 → 不限（關掉視窗、Bot 重啟不會斷連竿）
		"star3_pct":     15,
		"star2_pct":     5,
		"star3_tension": 80,
		// 出航（v6、v8）
		"trip_fees":          []int{5_000, 15_000},
		"trip_minutes":       30,
		"cooldown_minutes":   240,
		"trips_per_day":      3, // 2026-12-21 3 → 2；2026-12-23 使用者要求改回 3
		"basket_warn":        60,
		"storm_legend_bp":    150,
		"storm_strong_pct":   10,
		"sea_legend_pulls":   3,
		"sea_legend_dodges":  1,
		"sea_legend_stamina": 30,
		"sea_legend_strong":  10,
		"merchant_pct":       10, // 2026-12-26
		// 道具（第 3 批，v3 價格）
		"item_prices":     []int{3_000, 10_000, 15_000, 5_000},
		"master_casts":    60, // 2026-12-26
		"master_slip_pct": 2,
		"powder_casts":    60,
		"powder_pct":      40,
		"lamp_minutes":    30,
		"lamp_epic_bp":    500,
		"lamp_legend_bp":  200,
		"ice_minutes":     30,
		"ice_pct":         20,
		"bottle_coast_bp": 150,
		"bottle_trip_bp":  600,
		"bottle_weights":  []int{45, 35, 19, 1},
		"trident_casts":   10,
		"trident_pct":     25,
		// 釣魚機零件（第 4 批、v6 保底）
		"gear_coast_bp": 80,
		"gear_trip_bp":  200,
		"gear_pity":     150,
		"motor_bp":      400,
		"motor_pity":    30,
		"core_bp":       500,
		"core_pity":     25,
	}
}

type intField struct {
	key, label string
	low, high  int
	ptr        *int
}

func parse(raw featurecfg.Value) (*Config, error) {
	merged := defaults()
	for k, v := range eventDefaults() {
		merged[k] = v
	}
	for k, v := range upkeepDefaults() {
		merged[k] = v
	}
	for k, v := range partyDefaults() {
		merged[k] = v
	}
	for k, v := range questDefaults() {
		merged[k] = v
	}
	for k, v := range habitDefaults() {
		merged[k] = v
	}
	for k, v := range legendDefaults() {
		merged[k] = v
	}
	for k, v := range raw { // 之後新增的設定：之前存的快照沒有時用預設值
		merged[k] = v
	}
	c := &Config{RarityBP: map[int]map[string]int{}}
	var err error
	if c.Prices, err = featurecfg.IntList(merged["prices"], "漁船各級價格", 1, priceMax, LevelAbyss, MaxLevel); err != nil {
		return nil, err
	}
	if c.FarmLevels, err = featurecfg.IntList(merged["farm_levels"], "漁船各級需要的農場等級", 1, 100, LevelAbyss, MaxLevel); err != nil {
		return nil, err
	}
	if len(c.Prices) < MaxLevel { // 舊快照只有 5 級（2026-12-28 之前）：新的等級用預設值
		c.Prices = append(slices.Clone(c.Prices), defaults()["prices"].([]int)[len(c.Prices):]...)
	}
	if len(c.FarmLevels) < MaxLevel {
		last := c.FarmLevels[len(c.FarmLevels)-1]
		c.FarmLevels = append(slices.Clone(c.FarmLevels), max(last, defaults()["farm_levels"].([]int)[LevelLegend-1]))
	}
	for i := 1; i < MaxLevel; i++ {
		if c.FarmLevels[i] < c.FarmLevels[i-1] {
			return nil, gameerr.Validationf("漁船 Lv.%d 需要的農場等級不能比 Lv.%d 低。", i+1, i)
		}
	}
	for _, s := range []struct {
		spot  int
		key   string
		label string
	}{{fishing.SpotCoast, "coast_bp", "海岸"}, {fishing.SpotOffshore, "offshore_bp", "外海"}, {fishing.SpotAbyss, "abyss_bp", "深海"},
		{fishing.SpotLegend, "legend_bp", "傳說海域"}} {
		list, err := featurecfg.IntList(merged[s.key], s.label+"稀有度機率", 0, 10_000, 4, 4)
		if err != nil {
			return nil, err
		}
		total := 0
		m := map[string]int{}
		for i, r := range rarityKeys {
			m[r] = list[i]
			total += list[i]
		}
		if total != 10_000 {
			return nil, gameerr.Validationf("%s稀有度機率合計必須是 100%%（10000 萬分比）。", s.label)
		}
		c.RarityBP[s.spot] = m
	}
	if c.ExtraPulls, err = featurecfg.IntList(merged["extra_pulls"], "各釣點多拉幾下", 0, 10, 4, 4); err != nil {
		return nil, err
	}
	if c.ExtraDodges, err = featurecfg.IntList(merged["extra_dodges"], "各釣點多幾次竄動", 0, 5, 4, 4); err != nil {
		return nil, err
	}
	if c.TripFees, err = featurecfg.IntList(merged["trip_fees"], "出航費（外海、深海）", 0, priceMax, 2, 2); err != nil {
		return nil, err
	}
	if c.ItemPrices, err = featurecfg.IntList(merged["item_prices"], "道具價格（誘魚粉、集魚燈、冰鮮箱、釣魚師傅支援）", 1, priceMax, 3, 4); err != nil {
		return nil, err
	}
	if def := defaults()["item_prices"].([]int); len(c.ItemPrices) < len(def) { // 舊快照只有前 3 種：新道具用預設價格
		c.ItemPrices = append(slices.Clone(c.ItemPrices), def[len(c.ItemPrices):]...)
	}
	if c.BottleWeights, err = featurecfg.IntList(merged["bottle_weights"], "漂流瓶開出各道具的權重", 0, 10_000, 4, 4); err != nil {
		return nil, err
	}
	if c.BottleWeights[0]+c.BottleWeights[1]+c.BottleWeights[2]+c.BottleWeights[3] <= 0 {
		return nil, gameerr.Validationf("漂流瓶開出各道具的權重至少要有一個大於 0。")
	}
	for _, f := range []intField{
		{"plank_qty", "專業漁船要的防水船板", 0, 999, &c.PlankQty},
		{"hull_qty", "深海探測要的耐壓艙板", 0, 999, &c.HullQty},
		{"plank_bp", "防水船板掉落機率（萬分比）", 0, 10_000, &c.PlankBP},
		{"hull_bp", "耐壓艙板掉落機率（萬分比）", 0, 10_000, &c.HullBP},
		{"plank_pity", "防水船板保底（條）", 1, 10_000, &c.PlankPity},
		{"hull_pity", "耐壓艙板保底（條）", 1, 10_000, &c.HullPity},
		{"speed_pct", "快艇上鉤縮短 %", 0, 80, &c.SpeedPct},
		{"cold_pct", "冷藏艙售價加成 %", 0, 100, &c.ColdPct},
		{"streak_pct", "每 1 連竿售價加成 %", 0, 20, &c.StreakPct},
		{"streak_max", "連竿加成上限 %", 0, 200, &c.StreakMax},
		{"streak_idle", "幾分鐘沒拋竿連竿歸零（0 = 不限）", 0, 1440, &c.StreakIdle},
		{"star3_pct", "⭐⭐⭐ 品相售價加成 %", 0, 100, &c.Star3Pct},
		{"star2_pct", "⭐⭐ 品相售價加成 %", 0, 100, &c.Star2Pct},
		{"star3_tension", "⭐⭐⭐ 的張力上限（最大張力的 %）", 1, 100, &c.Star3Tense},
		{"trip_minutes", "每次出航幾分鐘", 1, 1440, &c.TripMinutes},
		{"cooldown_minutes", "出航冷卻（分鐘，從出發算）", 1, 10_080, &c.CooldownMinutes},
		{"trips_per_day", "每天最多出航幾次", 1, 100, &c.TripsPerDay},
		{"basket_warn", "出航前魚簍空位提醒（格）", 0, 1000, &c.BasketWarn},
		{"storm_legend_bp", "暴風天出航的傳說魚機率（萬分比）", 0, 10_000, &c.StormLegendBP},
		{"storm_strong_pct", "暴風天出航強力衝刺 +%", 0, 100, &c.StormStrongPct},
		{"sea_legend_pulls", "海上傳說魚多拉幾下", 0, 10, &c.SeaLegendPulls},
		{"sea_legend_dodges", "海上傳說魚多幾次竄動", 0, 5, &c.SeaLegendDodges},
		{"sea_legend_stamina", "海上傳說魚體力 +%", 0, 500, &c.SeaLegendStamina},
		{"sea_legend_strong", "海上傳說魚強力衝刺 +%", 0, 100, &c.SeaLegendStrong},
		{"merchant_pct", "航海船商比岸上貴幾 %", 0, 500, &c.MerchantPct},
		{"powder_casts", "誘魚粉有效幾竿", 1, 1000, &c.PowderCasts},
		{"powder_pct", "誘魚粉上鉤等待 −%", 0, 80, &c.PowderPct},
		{"lamp_minutes", "集魚燈有效幾分鐘", 1, 1440, &c.LampMinutes},
		{"lamp_epic_bp", "集魚燈史詩 +（萬分比）", 0, 10_000, &c.LampEpicBP},
		{"lamp_legend_bp", "集魚燈傳說 +（萬分比）", 0, 10_000, &c.LampLegendBP},
		{"ice_minutes", "冰鮮箱有效幾分鐘", 1, 1440, &c.IceMinutes},
		{"ice_pct", "冰鮮箱售價 +%", 0, 200, &c.IcePct},
		{"master_casts", "釣魚師傅支援有效幾竿", 1, 1000, &c.MasterCasts},
		{"master_slip_pct", "釣魚師傅支援：脫鉤機率降到 %", 0, 100, &c.MasterSlipPct},
		{"bottle_coast_bp", "海岸撿到漂流瓶（萬分比）", 0, 10_000, &c.BottleCoastBP},
		{"bottle_trip_bp", "出航撿到漂流瓶（萬分比）", 0, 10_000, &c.BottleTripBP},
		{"trident_casts", "三叉鉤有效幾竿", 1, 1000, &c.TridentCasts},
		{"trident_pct", "三叉鉤多 1 條的機率 %", 0, 100, &c.TridentPct},
		{"gear_coast_bp", "防鏽齒輪：海岸掉落（萬分比）", 0, 10_000, &c.GearCoastBP},
		{"gear_trip_bp", "防鏽齒輪：出航掉落（萬分比）", 0, 10_000, &c.GearTripBP},
		{"gear_pity", "防鏽齒輪保底（條）", 1, 10_000, &c.GearPity},
		{"motor_bp", "防水馬達：出航掉落（萬分比）", 0, 10_000, &c.MotorBP},
		{"motor_pity", "防水馬達保底（條）", 1, 10_000, &c.MotorPity},
		{"core_bp", "深海晶核：深海掉落（萬分比）", 0, 10_000, &c.CoreBP},
		{"core_pity", "深海晶核保底（條）", 1, 10_000, &c.CorePity},
	} {
		if *f.ptr, err = featurecfg.IntValue(merged[f.key], f.label, f.low, f.high); err != nil {
			return nil, err
		}
	}
	if c.Events, err = parseEvents(merged); err != nil {
		return nil, err
	}
	if c.Upkeep, err = parseUpkeep(merged); err != nil {
		return nil, err
	}
	if c.Party, err = parseParty(merged); err != nil {
		return nil, err
	}
	if c.Quests, err = parseQuests(merged); err != nil {
		return nil, err
	}
	if c.Habits, err = parseHabits(merged); err != nil {
		return nil, err
	}
	if c.Legend, err = parseLegend(merged); err != nil {
		return nil, err
	}
	return c, nil
}

// ValidateConfig 驗證並正規化設定。
func ValidateConfig(raw featurecfg.Value) (featurecfg.Value, error) {
	c, err := parse(raw)
	if err != nil {
		return nil, err
	}
	return encode(c), nil
}

func bpList(m map[string]int) []int {
	out := make([]int, len(rarityKeys))
	for i, r := range rarityKeys {
		out[i] = m[r]
	}
	return out
}

func encode(c *Config) featurecfg.Value {
	out := encodeBase(c)
	encodeEvents(c.Events, out)
	encodeHabits(c.Habits, out)
	encodeQuests(c.Quests, out)
	encodeUpkeep(c.Upkeep, out)
	encodeParty(c.Party, out)
	encodeLegend(c.Legend, out)
	return out
}

func encodeBase(c *Config) featurecfg.Value {
	return featurecfg.Value{
		"prices": c.Prices, "farm_levels": c.FarmLevels, "plank_qty": c.PlankQty, "hull_qty": c.HullQty,
		"plank_bp": c.PlankBP, "hull_bp": c.HullBP, "plank_pity": c.PlankPity, "hull_pity": c.HullPity,
		"coast_bp": bpList(c.RarityBP[fishing.SpotCoast]), "offshore_bp": bpList(c.RarityBP[fishing.SpotOffshore]),
		"abyss_bp": bpList(c.RarityBP[fishing.SpotAbyss]), "legend_bp": bpList(c.RarityBP[fishing.SpotLegend]), "extra_pulls": c.ExtraPulls, "extra_dodges": c.ExtraDodges,
		"speed_pct": c.SpeedPct, "cold_pct": c.ColdPct, "streak_pct": c.StreakPct, "streak_max": c.StreakMax,
		"streak_idle": c.StreakIdle, "star3_pct": c.Star3Pct, "star2_pct": c.Star2Pct, "star3_tension": c.Star3Tense,
		"trip_fees": c.TripFees, "trip_minutes": c.TripMinutes, "cooldown_minutes": c.CooldownMinutes,
		"trips_per_day": c.TripsPerDay, "basket_warn": c.BasketWarn, "storm_legend_bp": c.StormLegendBP,
		"storm_strong_pct": c.StormStrongPct, "sea_legend_pulls": c.SeaLegendPulls, "sea_legend_dodges": c.SeaLegendDodges,
		"sea_legend_stamina": c.SeaLegendStamina, "sea_legend_strong": c.SeaLegendStrong, "merchant_pct": c.MerchantPct,
		"item_prices": c.ItemPrices, "powder_casts": c.PowderCasts, "powder_pct": c.PowderPct, "lamp_minutes": c.LampMinutes,
		"lamp_epic_bp": c.LampEpicBP, "lamp_legend_bp": c.LampLegendBP, "ice_minutes": c.IceMinutes, "ice_pct": c.IcePct,
		"master_casts": c.MasterCasts, "master_slip_pct": c.MasterSlipPct,
		"bottle_coast_bp": c.BottleCoastBP, "bottle_trip_bp": c.BottleTripBP, "bottle_weights": c.BottleWeights,
		"trident_casts": c.TridentCasts, "trident_pct": c.TridentPct,
		"gear_coast_bp": c.GearCoastBP, "gear_trip_bp": c.GearTripBP, "gear_pity": c.GearPity, "motor_bp": c.MotorBP,
		"motor_pity": c.MotorPity, "core_bp": c.CoreBP, "core_pity": c.CorePity,
	}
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
	featurecfg.Register(ConfigKey, "釣魚深化（漁船與釣點）", fullDefaults, ValidateConfig)
}

// fullDefaults 補齊事件、委託、組隊等另外定義的欄位，沒改過設定時管理網站的卡片才不會空白（2026-12-22）。
func fullDefaults() featurecfg.Value {
	v, err := ValidateConfig(defaults())
	if err != nil {
		panic(err)
	}
	return v
}

// ---------- 等級 ----------

// Label 某一級漁船的表情＋名稱（例如「🛶 舢舨」）；0 級是「沒有漁船」。
func Label(level int) string {
	if level < 1 || level > MaxLevel {
		return "沒有漁船"
	}
	return Emoji[level-1] + " " + Names[level-1]
}

// Price 升到 level 的價格；超出範圍時是 0。
func Price(level int) int {
	if level < 1 || level > MaxLevel {
		return 0
	}
	return Current().Prices[level-1]
}

// FarmLevel 升到 level 要的農場等級。
func FarmLevel(level int) int {
	if level < 1 || level > MaxLevel {
		return 0
	}
	return Current().FarmLevels[level-1]
}

// Material 升到 level 要的造船材料（代碼與數量；不用材料時 qty 為 0）。
func Material(level int) (code string, qty int) {
	c := Current()
	switch level {
	case LevelOffshore:
		return exploration.FishPlank, c.PlankQty
	case LevelAbyss:
		return exploration.FishHull, c.HullQty
	case LevelLegend:
		return exploration.FishKeel, c.Legend.KeelQty
	}
	return "", 0
}

// MaterialLabel 造船材料的表情＋名稱。
func MaterialLabel(code string) string {
	switch code {
	case exploration.FishPlank:
		return "🪵 " + exploration.Materials[code].Name
	case exploration.FishHull:
		return "🛡️ " + exploration.Materials[code].Name
	case exploration.FishKeel:
		return "🌠 " + exploration.Materials[code].Name
	}
	return exploration.Materials[code].Name
}

// UpgradeError 升到下一級還缺什麼（可以升級時回傳 nil）；have：目前有的造船材料數量。
func UpgradeError(level, farmLevel, gold, have int) error {
	next := level + 1
	if next > MaxLevel {
		return gameerr.New(gameerr.AlreadyExists, "漁船已經是最高等級了。")
	}
	if need := FarmLevel(next); farmLevel < need {
		return gameerr.Validationf("%s要農場 Lv.%d（目前 Lv.%d）。", Label(next), need, farmLevel)
	}
	if code, qty := Material(next); qty > 0 && have < qty {
		return gameerr.New(gameerr.InsufficientItems, "%s還缺 %s（%d / %d），在%s釣魚會撿到。", Label(next), MaterialLabel(code),
			have, qty, dropSpotName(code))
	}
	if price := Price(next); gold < price {
		return gameerr.New(gameerr.InsufficientGold, "金幣不足：%s要 %s 金幣，目前只有 %s。", Label(next),
			numfmt.Comma(price), numfmt.Comma(gold))
	}
	return nil
}

func dropSpotName(code string) string {
	switch code {
	case exploration.FishHull:
		return "⛵ 外海出航時"
	case exploration.FishKeel:
		return "🌀 深海、🌠 傳說海域出航時"
	}
	return "🌊 海岸"
}

// SpotUnlocked 這個漁船等級可不可以去這個釣點（外海、深海要出航，另外判斷）。
func SpotUnlocked(level, spot int) bool {
	switch spot {
	case fishing.SpotCreek:
		return true
	case fishing.SpotCoast:
		return level >= LevelCoast
	case fishing.SpotOffshore:
		return level >= LevelOffshore
	case fishing.SpotAbyss:
		return level >= LevelAbyss
	case fishing.SpotLegend:
		return level >= LevelLegend
	}
	return false
}

// RarityBP 釣點的稀有度機率；小溪回傳 creek（原本的釣魚設定）。
func RarityBP(spot int, creek map[string]int) map[string]int {
	if spot == fishing.SpotCreek {
		return creek
	}
	if m, ok := Current().RarityBP[spot]; ok {
		return m
	}
	return creek
}

// ExtraPulls 釣點多拉幾下、多幾次竄動。
func ExtraPulls(spot int) (pulls, dodges int) {
	c := Current()
	if spot == fishing.SpotLegend {
		return c.Legend.Pulls, c.Legend.Dodges
	}
	if spot < 0 || spot >= len(c.ExtraPulls) {
		return 0, 0
	}
	return c.ExtraPulls[spot], c.ExtraDodges[spot]
}

// BiteSpeedPct 漁船讓上鉤等待縮短的 %（快艇以上，小溪也算：船停在岸邊一樣快）。
func BiteSpeedPct(level, spot int) int {
	if level >= LevelSpeedboat && spot != fishing.SpotCreek {
		return Current().SpeedPct
	}
	return 0
}

// ---------- 連竿與品相 ----------

// Stars 品相：拉扯中失誤（壓錯方向）次數與張力最高到最大張力的幾 %。
func Stars(mistakes int, peakPct float64) int {
	if peakPct > float64(Current().Star3Tense) {
		mistakes++
	}
	switch mistakes {
	case 0:
		return 3
	case 1:
		return 2
	}
	return 1
}

// StarText 品相的星星（1–3 顆）。
func StarText(stars int) string {
	switch stars {
	case 3:
		return "⭐⭐⭐"
	case 2:
		return "⭐⭐"
	}
	return "⭐"
}

// StarPct 品相的售價加成 %。
func StarPct(stars int) int {
	c := Current()
	switch stars {
	case 3:
		return c.Star3Pct
	case 2:
		return c.Star2Pct
	}
	return 0
}

// StreakBonusPct 連竿的售價加成 %（不超過上限）。
func StreakBonusPct(streak int) int {
	return min(Current().StreakMax, max(0, streak)*Current().StreakPct)
}

// Bonus 釣到魚時的售價加成 %：小溪一律 0；海岸以上 = 連竿＋品相（＋冷藏艙）。
func Bonus(level, spot, streak, stars int) int {
	if spot == fishing.SpotCreek {
		return 0
	}
	pct := StreakBonusPct(streak) + StarPct(stars)
	if level >= LevelColdStore {
		pct += Current().ColdPct
	}
	return pct
}

// ApplyBonus 售價 × (1 + pct%)，四捨五入。
func ApplyBonus(price, pct int) int {
	if pct <= 0 {
		return price
	}
	return numfmt.Round(float64(price) * float64(100+pct) / 100)
}

// ---------- 狀態 ----------

// State 一座農場的漁船（Level 0 表示還沒有漁船，只能在小溪釣）。
type State struct {
	Level     int       `json:"level"`
	Spot      int       `json:"spot"`               // 目前的釣點（沒有出航時：小溪或海岸）
	Streak    int       `json:"streak"`             // 連竿
	LastCast  time.Time `json:"last_cast,omitzero"` // 上次拋竿（閒置太久連竿歸零）
	PlankMiss int       `json:"plank_miss"`         // 防水船板連續沒掉的條數（保底）
	HullMiss  int       `json:"hull_miss"`
	// 出航（第 2 批）
	StreakSpot        int       `json:"streak_spot,omitempty"`         // 連竿是在哪個釣點累積的（換釣點、出航、回航都歸零）
	TripSpot          int       `json:"trip_spot,omitempty"`           // 最近一次出航的釣點（外海、深海；0 = 沒出航過）
	TripStart         time.Time `json:"trip_start,omitzero"`           // 最近一次出發的時間
	TripStorm         bool      `json:"trip_storm,omitempty"`          // 最近一次出航是暴風天
	TripDay           string    `json:"trip_day,omitempty"`            // TripsToday 是哪一天（台灣時間 2006-01-02）
	TripsToday        int       `json:"trips_today,omitempty"`         // 這一天出航了幾次
	PendingTrip       int       `json:"pending_trip,omitempty"`        // 按了出航、正在做人機確認的釣點（答對才出發）
	TripsSinceService int       `json:"trips_since_service,omitempty"` // 上次保養後出航了幾次（第 9 批）
	// 道具（第 3 批）
	PowderLeft  int       `json:"powder_left,omitempty"`  // 🍤 誘魚粉還剩幾竿
	LampUntil   time.Time `json:"lamp_until,omitzero"`    // 🔦 集魚燈到什麼時候
	IceUntil    time.Time `json:"ice_until,omitzero"`     // 🧊 冰鮮箱到什麼時候
	MasterLeft  int       `json:"master_left,omitempty"`  // 🧑‍🏫 釣魚師傅支援還剩幾竿
	TridentLeft int       `json:"trident_left,omitempty"` // 🪝 三叉鉤還剩幾竿
	LuckyFloat  bool      `json:"lucky_float,omitempty"`  // 🌟 幸運浮標：下一竿（海岸以上）至少史詩
	ChartTrip   time.Time `json:"chart_trip,omitzero"`    // 🗺️ 海圖結束了哪一次出航（= 那次的 TripStart）的冷卻
	ClipFor     []string  `json:"clip_for,omitzero"`      // 🛟 保險扣要救哪些稀有度（nil = 沒選過，用預設；空的 = 都不救）
	// 釣魚機零件的保底計數（第 4 批）
	GearMiss  int `json:"gear_miss,omitempty"`
	MotorMiss int `json:"motor_miss,omitempty"`
	CoreMiss  int `json:"core_miss,omitempty"`
	// 隨機事件的效果（第 5-1 批）
	DolphinLeft  int       `json:"dolphin_left,omitempty"`  // 🐬 海豚帶路還剩幾竿
	JellyLeft    int       `json:"jelly_left,omitempty"`    // 🪼 水母群還剩幾竿
	SchoolLeft   int       `json:"school_left,omitempty"`   // 🐟 魚群經過還剩幾竿
	GullNext     bool      `json:"gull_next,omitempty"`     // 🐦 下一竿至少稀有
	RainbowNext  bool      `json:"rainbow_next,omitempty"`  // 🌈 下一竿品相 ⭐⭐⭐
	Method       string    `json:"method,omitempty"`        // 選的釣法（第 7 批；"" = 浮釣）
	DealerUntil  time.Time `json:"dealer_until,omitzero"`   // 🧑‍🍳 漁市大盤商到什麼時候
	TailwindTrip time.Time `json:"tailwind_trip,omitzero"`  // ⛵ 順風用在哪一次出航（= 那次的 TripStart）
	TouristFish  int64     `json:"tourist_fish,omitempty"`  // 🛥️ 觀光客想買的魚（下一竿前有效）
	TouristPrice int       `json:"tourist_price,omitempty"` // 觀光客的出價
	// 🎲 遭遇（2026-12-28，encounters.go）
	Encounter     *Encounter `json:"encounter,omitempty"`      // 正在等玩家選的遭遇（下一竿前有效）
	LastEncounter string     `json:"last_encounter,omitempty"` // 上一次遇到的（不會連續兩次一樣）
	Dare          int        `json:"dare,omitempty"`           // 🧓 接受了老漁夫的挑戰：下一竿釣出 ⭐⭐⭐ 的獎金
	// 組隊出航（2026-12-22，party.go）：沒有船的人也會有一列 Level 0 的狀態
	Party        int64     `json:"party,omitempty"`         // 最近一次出航是哪一隊（0 = 單人）
	ShipLevel    int       `json:"ship_level,omitempty"`    // 那一隊的船的等級（出航券算 Lv.3、Lv.5）
	LeftTrip     time.Time `json:"left_trip,omitzero"`      // 提早下船的那一次出航（= 那次的 TripStart）
	PendingParty int64     `json:"pending_party,omitempty"` // 按了準備好了、正在做人機確認的隊伍
	HoldLevel    int       `json:"hold_level,omitempty"`    // 📦 共用魚艙等級（自己當船長時用）
	LowShare     bool      `json:"low_share,omitempty"`     // 當船長時收比較低的分成（上次的選擇，下次開船沿用）
	// 🌠 傳說海域（2026-12-28，legend.go）
	LegendDay     string         `json:"legend_day,omitempty"`     // 哪一天去過傳說海域（台灣時間，算出發那天）
	Shadow        *Shadow        `json:"shadow,omitempty"`         // 👁️ 目前的魚影
	ShadowSession int64          `json:"shadow_session,omitempty"` // 目前的魚影是在哪一竿結束之後抽的（同一竿不會重抽）
	Resonance     int            `json:"resonance,omitempty"`      // 🔮 共鳴幾格
	Mastery       map[string]int `json:"mastery,omitempty"`        // 🎖️ 各釣法的熟練度（選對而且釣上來的次數）
	SeaBait       string         `json:"sea_bait,omitempty"`       // 浮釣、底釣用的魚餌（從路亞換回來時用這個）
	CoastBait     string         `json:"coast_bait,omitempty"`     // 同上，在海岸用的（2026-12-30）
	CoastLure     string         `json:"coast_lure,omitempty"`     // 在海岸用的假餌
	KeelMiss      int            `json:"keel_miss,omitempty"`      // 🌠 星海龍骨連續沒掉的條數（保底）
	KeelDay       string         `json:"keel_day,omitempty"`       // KeelToday 是哪一天
	KeelToday     int            `json:"keel_today,omitempty"`     // 這一天掉了幾個
}

// DropParts 釣到魚時擲釣魚機零件（只有手動釣魚；need 是還用得到的零件，用不到的不掉也不累積保底）：回傳掉落的零件代碼。
// 🔩 防鏽齒輪：海岸 GearCoastBP、出航 GearTripBP；⚙️ 防水馬達：出航 MotorBP；💠 深海晶核：深海、傳說海域 CoreBP。
func (s *State) DropParts(spot int, need map[string]bool, rng func() float64) []string {
	c := Current()
	type roll struct {
		code      string
		bp, pity  int
		miss      *int
		available bool
	}
	rolls := []roll{
		{exploration.FishGearPart, c.GearCoastBP, c.GearPity, &s.GearMiss, spot == fishing.SpotCoast},
		{exploration.FishGearPart, c.GearTripBP, c.GearPity, &s.GearMiss, IsSea(spot)},
		{exploration.FishMotor, c.MotorBP, c.MotorPity, &s.MotorMiss, IsSea(spot)},
		{exploration.FishCore, c.CoreBP, c.CorePity, &s.CoreMiss, spot == fishing.SpotAbyss || spot == fishing.SpotLegend},
	}
	var out []string
	for _, r := range rolls {
		if !r.available || !need[r.code] {
			continue
		}
		if *r.miss+1 >= r.pity || rng()*10_000 < float64(r.bp) {
			*r.miss = 0
			out = append(out, r.code)
			continue
		}
		*r.miss++
	}
	return out
}

// Parse 讀取 farm_tools.settings（格式錯誤或沒有時是 0 級）。
func Parse(settings map[string]any) State {
	var s State
	if len(settings) > 0 {
		if data, err := json.Marshal(settings); err == nil {
			_ = json.Unmarshal(data, &s)
		}
	}
	s.Level = min(MaxLevel, max(0, s.Level))
	if !SpotUnlocked(s.Level, s.Spot) || s.Spot > fishing.SpotCoast {
		s.Spot = fishing.SpotCreek
	}
	return s
}

// Encode 寫回 farm_tools.settings。
func (s State) Encode() map[string]any {
	data, _ := json.Marshal(s)
	out := map[string]any{}
	_ = json.Unmarshal(data, &out)
	return out
}

// StreakNow 現在的連竿（有設定閒置上限時，閒置太久歸零）。
func (s State) StreakNow(now time.Time) int {
	idle := time.Duration(Current().StreakIdle) * time.Minute
	if s.LastCast.IsZero() || (idle > 0 && now.Sub(s.LastCast) > idle) {
		return 0
	}
	return s.Streak
}

// Drop 釣到魚時擲造船材料（rng 回傳 [0, 1)）：回傳掉落的材料代碼（沒掉為 ""），並更新保底計數。
// 海岸掉防水船板、外海掉耐壓艙板；漁船已經升到用得到這個材料的等級就不再掉。深海、傳說海域掉星海龍骨（DropKeel）。
func (s *State) Drop(spot int, rng func() float64) string {
	c := Current()
	var code string
	var bp, pity int
	var miss *int
	switch {
	case spot == fishing.SpotCoast && s.Level < LevelOffshore:
		code, bp, pity, miss = exploration.FishPlank, c.PlankBP, c.PlankPity, &s.PlankMiss
	case spot == fishing.SpotOffshore && s.Level < LevelAbyss:
		code, bp, pity, miss = exploration.FishHull, c.HullBP, c.HullPity, &s.HullMiss
	default:
		return ""
	}
	if *miss+1 >= pity || rng()*10_000 < float64(bp) {
		*miss = 0
		return code
	}
	*miss++
	return ""
}

// ---------- 出航 ----------

// IsSea 外海、深海、傳說海域（要出航的釣點）。
func IsSea(spot int) bool {
	return spot == fishing.SpotOffshore || spot == fishing.SpotAbyss || spot == fishing.SpotLegend
}

// TripFee 出航到這個釣點的費用（不用出航的釣點為 0）。
func TripFee(spot int) int {
	switch {
	case !IsSea(spot):
		return 0
	case spot == fishing.SpotLegend:
		return Current().Legend.Fee
	}
	return Current().TripFees[spot-fishing.SpotOffshore]
}

// SeaBait 這個魚餌可不可以出航。
func SeaBait(code string) bool { return slices.Contains(SeaBaits, code) }

// DayKey 出航次數算哪一天（台灣時間）。
func DayKey(now time.Time) string { return now.In(clock.TaipeiTZ).Format("2006-01-02") }

// TripEnd 這次出航結束的時間（沒出航過時為零值）。
func (s State) TripEnd() time.Time {
	if s.TripStart.IsZero() {
		return time.Time{}
	}
	minutes := Current().TripMinutes
	if s.TailwindUsed() { // ⛵ 順風（隨機事件）：這次出航多幾分鐘
		minutes += Current().Events.TailwindMinutes
	}
	return s.TripStart.Add(time.Duration(minutes) * time.Minute)
}

// CooldownEnd 下次可以出航的時間（沒出航過時為零值）。
func (s State) CooldownEnd() time.Time {
	if s.TripStart.IsZero() {
		return time.Time{}
	}
	if !s.ChartTrip.IsZero() && s.ChartTrip.Equal(s.TripStart) { // 用了海圖：回來就可以再出航
		return s.TripEnd()
	}
	return s.TripStart.Add(time.Duration(Current().CooldownMinutes) * time.Minute)
}

// Cooling 漁船還在整備（出航冷卻）中。
func (s State) Cooling(now time.Time) bool { return now.Before(s.CooldownEnd()) }

// coolingError 整備中不能出航的說明。
func (s State) coolingError(now time.Time) error {
	left := int(s.CooldownEnd().Sub(now).Minutes()) + 1
	return gameerr.Validationf("漁船還在整備，%d 小時 %d 分後才能再出航。", left/60, left%60)
}

// NextTripAt 下一次可以出航的時間（提醒私訊用；還沒出航過時零值）：冷卻結束，當天次數用完時延到隔天台灣時間 00:00。
func (s State) NextTripAt() time.Time {
	at := s.CooldownEnd()
	if at.IsZero() {
		return at
	}
	if s.TripsUsed(at) >= Current().TripsPerDay {
		y, m, d := at.In(clock.TaipeiTZ).Date()
		at = time.Date(y, m, d+1, 0, 0, 0, 0, clock.TaipeiTZ)
	}
	return at
}

// OnTrip 現在是不是出航中（出航時間內拋的竿都在外海、深海）。
func (s State) OnTrip(now time.Time) bool {
	return IsSea(s.TripSpot) && !s.TripStart.IsZero() && now.Before(s.TripEnd()) && !s.LeftTrip.Equal(s.TripStart)
}

// SpotAt 現在拋竿的釣點：出航中是外海、深海，其他時候是小溪或海岸。
func (s State) SpotAt(now time.Time) int {
	if s.OnTrip(now) {
		return s.TripSpot
	}
	return s.Spot
}

// TripsUsed 今天（台灣時間）已經出航幾次。
func (s State) TripsUsed(now time.Time) int {
	if s.TripDay != DayKey(now) {
		return 0
	}
	return s.TripsToday
}

// TripsLeft 今天還能出航幾次。
func (s State) TripsLeft(now time.Time) int { return max(0, Current().TripsPerDay-s.TripsUsed(now)) }

// DepartError 現在能不能出航到這個釣點（可以時回傳 nil）；bait 是目前裝備的魚餌代碼。
// 出航費夠不夠由呼叫端另外判斷（要先扣金幣）。
func (s State) DepartError(spot int, bait string, gold int, now time.Time) error {
	if !IsSea(spot) {
		return gameerr.Validationf("只有外海、深海、傳說海域要出航。")
	}
	if spot == fishing.SpotLegend {
		return gameerr.Validationf("🌠 傳說海域只能組隊出航（一個人也能開船），請到「⛵ 出航」按「組隊・傳說海域」。")
	}
	if !SpotUnlocked(s.Level, spot) {
		return gameerr.Validationf("出航到%s要漁船 %s（目前：%s）。", fishing.SpotLabel(spot), Label(NeedLevel(spot)), Label(s.Level))
	}
	if s.NeedsService() && !s.OnTrip(now) { // 🔧 保養（第 9 批）
		return gameerr.Validationf("🔧 漁船出航 %d 次了，要先保養（%s 金幣）才能再出航。", s.TripsSinceService, numfmt.Comma(s.ServiceFee()))
	}
	return s.tripError(spot, bait, gold, now)
}

// tripError 單人、組隊共同的條件：不在出航中、今天的次數、冷卻、魚餌、出航費。
func (s State) tripError(spot int, bait string, gold int, now time.Time) error {
	return s.tripCheck(spot, bait, gold, now, true)
}

// tripCheck 同 tripError；cooldown = false 時不看漁船整備（上別人的船、用出航券時）。
func (s State) tripCheck(spot int, bait string, gold int, now time.Time, cooldown bool) error {
	if s.OnTrip(now) {
		return gameerr.Validationf("已經在%s了，回來後才能再出航。", fishing.SpotLabel(s.TripSpot))
	}
	if s.TripsLeft(now) <= 0 {
		return gameerr.Validationf("今天已經出航 %d 次了，台灣時間 00:00 重置。", Current().TripsPerDay)
	}
	if spot == fishing.SpotLegend && s.LegendVisited(now) { // 出航券、海圖也不能多去一次
		return legendVisitedError()
	}
	if cooldown && s.Cooling(now) {
		return s.coolingError(now)
	}
	if !SeaBait(bait) {
		return gameerr.Validationf("出航要裝 🦑 深海誘餌、🐉 龍涎香餌或鐵板假餌，請到釣具商店購買並裝備。")
	}
	if fee := TripFee(spot); gold < fee {
		return gameerr.New(gameerr.InsufficientGold, "出航費要 %s 金幣，目前只有 %s。", numfmt.Comma(fee), numfmt.Comma(gold))
	}
	return nil
}

// Depart 出發（呼叫端已扣出航費）：記下出發時間、今天的次數；回來後停在海岸。
func (s *State) Depart(spot int, storm bool, now time.Time) {
	day := DayKey(now)
	if s.TripDay != day {
		s.TripDay, s.TripsToday = day, 0
	}
	s.TripsToday++
	s.TripsSinceService++
	s.TripSpot, s.TripStart, s.TripStorm, s.PendingTrip = spot, now, storm, 0
	s.LeftTrip = time.Time{}                       // 上一趟提早下船的紀錄（🎫 出航券無視冷卻，兩趟可能緊接著）
	s.Party, s.ShipLevel, s.PendingParty = 0, 0, 0 // 單人；組隊由 DepartParty 填
	s.Spot, s.Streak = fishing.SpotCoast, 0
	s.Shadow, s.Resonance = nil, 0 // 魚影和共鳴每趟重新開始
	if spot == fishing.SpotLegend {
		s.LegendDay = day
	}
}

// SeaLegendBP 海上這一竿的傳說魚機率（萬分比）：暴風天出航用 StormLegendBP，其他用釣點稀有度設定的傳說那一格。
func (s State) SeaLegendBP(spot int) int {
	if s.TripStorm {
		return StormLegendBP(spot)
	}
	return Current().RarityBP[spot]["legendary"]
}

// StormLegendBP 暴風天出航到這個釣點的傳說魚機率（萬分比）。
func StormLegendBP(spot int) int {
	if spot == fishing.SpotLegend {
		return Current().Legend.StormBP
	}
	return Current().StormLegendBP
}

// SeaEffects 海上的稀有度加成：傳說加成改加到史詩（傳說魚機率固定）。
func SeaEffects(effects fishing.Effects) fishing.Effects {
	if effects["legendary_bp"] == 0 {
		return effects
	}
	out := fishing.Effects{}
	for k, v := range effects {
		out[k] = v
	}
	out["epic_bp"] += out["legendary_bp"]
	delete(out, "legendary_bp")
	return out
}

// RollSeaRarity 海上抽稀有度：先用 legendBP 決定是不是傳說魚（hasLegend = 這個釣點現在有傳說魚可以釣），
// 不是的話照釣點的機率在普通、稀有、史詩之間抽。
func RollSeaRarity(rarityBP map[string]int, effects fishing.Effects, legendBP int, hasLegend bool, rng func() float64) string {
	if hasLegend && rng()*10_000 < float64(legendBP) {
		return "legendary"
	}
	rest := map[string]int{}
	for k, v := range rarityBP {
		rest[k] = v
	}
	rest["legendary"] = 0
	return fishing.RollRarity(rest, SeaEffects(effects), rng)
}
