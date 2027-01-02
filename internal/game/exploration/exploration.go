// Package exploration 山洞冒險：探索區域、掉落表、特殊事件、機器配方與等級門檻（純規則，不碰資料庫）。
// 對應 Python app/game/exploration.py。
//
// 探索的機率、數量與解鎖等級全部集中在本檔案；調整數值只改這裡（Migration 只寫死區域代碼）。
// 機率單位為萬分比（bp，10000 = 100%），亂數由呼叫端注入（Rng，回傳 [0, 1)），方便測試。
// 抽籤順序與 Python 完全相同：相同的亂數序列會得到相同結果。
package exploration

import (
	"strings"
)

// Rng 亂數來源，回傳 [0, 1) 的浮點數（對應 Python 的 random.random）。
type Rng func() float64

const TotalBP = 10_000

// ---------- 素材與特殊道具（存在 inventory_items，但放在獨立的素材背包，不佔倉庫空間；不能在商店購買或販售） ----------

// MaterialBagCapacity 素材背包上限（下列素材與假幣的總數）。模組層級可變狀態（Python MATERIAL_BAG_CAPACITY；測試會修改）。
var MaterialBagCapacity = 1000

// Material 名稱、稀有度、用途。
type Material struct {
	Name   string
	Rarity string
	Usage  string
}

// MaterialOrder 素材顯示順序（Python MATERIALS 的 dict 順序）。
var MaterialOrder = []string{
	"wood", "stone", "copper_ore", "iron_ore", "resin", "herb", "gear", "crystal", "ancient_core", "machine_core", Sawdust, "fake_coin",
}

var Materials = map[string]Material{
	"wood":         {"木材", "普通", "機器製作"},
	"stone":        {"石塊", "普通", "機器製作"},
	"copper_ore":   {"銅礦", "普通", "機器製作"},
	"iron_ore":     {"鐵礦", "稀有", "機器製作"},
	"resin":        {"樹脂", "普通", "機器製作"},
	"herb":         {"藥草", "普通", "機器製作、種子實驗室"},
	"gear":         {"齒輪", "稀有", "自動化機器"},
	"crystal":      {"水晶", "稀有", "高級機器製作、種子實驗室"},
	"ancient_core": {"古木核心", "極稀有", "高級機器製作"},
	"machine_core": {"機械核心", "極稀有", "高級機器製作"},
	Sawdust:        {"木屑", "普通", "地下菇房"}, // Go 版新增（2026-11-12）
	"fake_coin":    {"假幣", "特殊", "兌換金幣、黑市商人、賄賂嚮導"},
	// 釣魚素材（2026-12-21 釣魚深化）：只能靠釣魚拿到，不在 MaterialOrder（探險、商隊、市集都不會出現）
	FishPlank: {"防水船板", "稀有", "漁船升級（專業漁船）"},
	FishHull:  {"耐壓艙板", "極稀有", "漁船升級（深海探測）"},
	FishKeel:  {"星海龍骨", "極稀有", "漁船升級（星海方舟）"}, // 2026-12-28
	// 釣魚機零件（第 4 批）：只有手動釣魚掉，組裝自動釣魚機的組件
	FishGearPart: {"防鏽齒輪", "稀有", "自動釣魚機組件"},
	FishMotor:    {"防水馬達", "稀有", "自動釣魚機組件"},
	FishCore:     {"深海晶核", "極稀有", "自動釣魚機組件"},
	// 船上道具（第 3 批）：商店買或從漂流瓶開到，在漁船頁使用；不在 MaterialOrder、FishingMaterialOrder（不進圖鑑、市集）
	FishPowder:  {"誘魚粉", "釣魚道具", "接下來 60 竿上鉤更快（海岸以上）"},
	FishLamp:    {"集魚燈", "釣魚道具", "30 分鐘史詩、傳說魚變多（海岸以上）"},
	FishIceBox:  {"冰鮮箱", "釣魚道具", "30 分鐘釣到的魚售價提高（海岸以上）"},
	FishMaster:  {"釣魚師傅支援", "釣魚道具", "接下來 60 竿脫鉤機率降到 2%（海岸以上）"},
	FishClip:    {"保險扣", "釣魚道具", "魚斷線、逃走、脫鉤時自動救回來（海岸以上；要救的稀有度在漁船頁選）"},
	FishTrident: {"三叉鉤", "釣魚道具", "接下來 10 竿有機會多釣 1 條（海岸以上）"},
	FishFloat:   {"幸運浮標", "釣魚道具", "下一竿至少是史詩（海岸以上）"},
	FishChart:   {"海圖", "釣魚道具", "出航冷卻立刻結束"},
	// 🎫 出航券（2026-12-22 組隊出航）：管理網站「調整背包」發、每週拍賣的出航補給箱（2026-12-25）、週末釣魚大賽前三名（2026-12-27）；
	// 商店、漂流瓶都沒有，也不能上架市集
	FishTicketOffshore: {"出航券（外海）", "釣魚道具", "當船長組隊出航到外海 1 次，沒有船、漁船整備中也能用"},
	FishTicketAbyss:    {"出航券（深海）", "釣魚道具", "當船長組隊出航到深海 1 次，沒有船、漁船整備中也能用"},
	FishTicketLegend:   {"出航券（傳說海域）", "釣魚道具", "當船長組隊出航到傳說海域 1 次，沒有船、漁船整備中也能用（每天還是只能去 1 次）"},
}

// 釣魚素材的代碼（放素材背包；掉落規則在 game/boat）。
const (
	FishPlank = "waterproof_plank" // 🪵 防水船板：海岸釣到魚時掉落
	FishHull  = "pressure_hull"    // 🛡️ 耐壓艙板：外海出航釣到魚時掉落
	FishKeel  = "star_keel"        // 🌠 星海龍骨：深海、傳說海域出航釣到魚時掉落，每天有上限（2026-12-28）
)

// 釣魚機零件的代碼（第 4 批；掉落規則在 game/boat，組件在 game/autofish）。
const (
	FishGearPart = "rustproof_gear"   // 🔩 防鏽齒輪：海岸、出航
	FishMotor    = "waterproof_motor" // ⚙️ 防水馬達：只有出航
	FishCore     = "abyss_core"       // 💠 深海晶核：只有深海
)

// FishingMaterialOrder 釣魚素材的顯示順序。
var FishingMaterialOrder = []string{FishPlank, FishHull, FishKeel, FishGearPart, FishMotor, FishCore}

// 船上道具的代碼（第 3 批；規則在 game/boat/items.go）。
const (
	FishPowder  = "fish_powder"  // 🍤 誘魚粉
	FishLamp    = "fish_lamp"    // 🔦 集魚燈
	FishIceBox  = "ice_box"      // 🧊 冰鮮箱
	FishMaster  = "fish_master"  // 🧑‍🏫 釣魚師傅支援（2026-12-26）
	FishClip    = "safety_clip"  // 🛟 保險扣
	FishTrident = "trident_hook" // 🪝 三叉鉤
	FishFloat   = "lucky_float"  // 🌟 幸運浮標
	FishChart   = "sea_chart"    // 🗺️ 海圖

	FishTicketOffshore = "ticket_offshore" // 🎫 出航券（外海）
	FishTicketAbyss    = "ticket_abyss"    // 🎫 出航券（深海）
	FishTicketLegend   = "ticket_legend"   // 🎫 出航券（傳說海域）
)

// FishingItemOrder 船上道具的顯示順序（放素材背包）。
var FishingItemOrder = []string{FishPowder, FishLamp, FishIceBox, FishMaster, FishClip, FishTrident, FishFloat, FishChart, FishTicketOffshore, FishTicketAbyss,
	FishTicketLegend}

// Sawdust 木屑：每次探險（含古代遺跡）在原本的掉落之外固定再帶回 SawdustDrop 個，投入地下菇房提高稀有菇機率（Go 版新增）。
const Sawdust = "sawdust"

// SawdustDrop 各區域每次探險帶回的木屑數量 [low, high]：古老森林最多，其他區域差不多。
var SawdustDrop = map[string][2]int{
	"grassland": {2, 3},
	"forest":    {3, 4},
	"mine":      {2, 3},
	"ruins":     {2, 3},
}

// RollSawdust 依區域抽木屑數量並加進探索結果（在 Explore 之後呼叫，不影響原本掉落的抽籤順序）。
func RollSawdust(r *Result, rng Rng) {
	d, ok := Current().SawdustDrop[r.Area]
	if !ok {
		return
	}
	r.Add(Sawdust, d[0]+min(d[1]-d[0], int(rng()*float64(d[1]-d[0]+1))))
}

const (
	FakeCoin            = "fake_coin"
	FakeCoinValue       = 100 // 1 個假幣 = 100 金幣
	FakeCoinMaxExchange = 9999
)

// RareCrop 稀有作物：種子參考價、生長秒數、收成數量、單位售價、變種代碼與名稱（Migration 0014 寫入相同數值）。
type RareCrop struct {
	Code        string
	Name        string
	SeedPrice   int
	GrowSeconds int
	HarvestQty  int
	SellPrice   int
	VariantCode string
	VariantName string
}

// DefaultRareCrops 稀有種子是作物種子（crop_types.shop_buyable = false，商店不販售，只能探索或培育取得）。
func DefaultRareCrops() []RareCrop {
	return []RareCrop{
		{"amber_melon", "琥珀瓜", 200, 12 * 3600, 3, 120, "golden_amber_melon", "黃金琥珀瓜"},
		{"moonflower", "月光花", 500, 24 * 3600, 2, 450, "starflower", "星辰花"},
	}
}

// RareCrops 模組層級可變狀態（Python RARE_CROPS；測試會保留並重設）。修改後用 ResetRareCrops 還原。
var RareCrops = DefaultRareCrops()

// ResetRareCrops 把 RareCrops 還原為預設值（測試用，對應 conftest 的保留與重設）。
func ResetRareCrops() { RareCrops = DefaultRareCrops() }

const (
	AmberSeed = "seed_amber_melon"
	MoonSeed  = "seed_moonflower"
)

// RareSeedCodes 稀有作物種子的物品代碼（和素材一樣放素材背包，不佔倉庫）。
func RareSeedCodes() []string {
	out := make([]string, 0, len(RareCrops))
	for _, c := range RareCrops {
		out = append(out, "seed_"+c.Code)
	}
	return out
}

// ---------- 獎勵類型機率 ----------

var RewardTypes = []string{"common", "rare", "seed", "fake_coin", "event"}

var RewardTypeLabels = map[string]string{
	"common": "普通素材", "rare": "稀有素材", "seed": "稀有種子", "fake_coin": "假幣", "event": "特殊事件",
}

var RewardTypeBP = map[string]map[string]int{
	"normal":   {"common": 6500, "rare": 2000, "seed": 800, "fake_coin": 500, "event": 200},
	"advanced": {"common": 4500, "rare": 3000, "seed": 1200, "fake_coin": 800, "event": 500},
}

// Fallback 抽到的類型在目前等級沒有可掉落的物品時，依序改用下列類型（例如礦坑沒有種子 → 稀有素材）
var Fallback = map[string]string{"seed": "rare", "rare": "common", "event": "common", "fake_coin": "common", "common": "common"}

const FullPoolLevel = 16 // Lv.16：三個區域都改用高級探索（完整獎勵池）

// Drop 掉落項目。
type Drop struct {
	Item     string
	MinLevel int
	Weight   int
	QtyMin   int
	QtyMax   int
}

// Event 特殊事件。FakeCoins 為 [low, high]；Bonus 是額外抽幾次的獎勵類型（例如 {"rare"} = 再抽 1 個稀有素材）。
type Event struct {
	Code        string
	Name        string
	Description string
	MinLevel    int
	Weight      int
	FakeCoins   [2]int
	Bonus       []string
}

// LevelNote 介面顯示的等級解鎖說明。
type LevelNote struct {
	Level int
	Text  string
}

// PoolKinds 掉落池類型的順序（Python pools 的 dict 順序）。
var PoolKinds = []string{"common", "rare", "seed", "fake_coin"}

// Area 探索區域。
type Area struct {
	Code            string
	Emoji           string
	Name            string
	Description     string
	UnlockLevel     int
	DurationSeconds int // 探險時間：出發後經過這段時間才回來，期間不能去其他區域
	Rolls           int // 每次探索抽幾次獎勵
	AdvancedLevel   int // 達到此等級改用高級探索機率
	LevelNotes      []LevelNote
	Pools           map[string][]Drop
	Events          []Event
	// true：要所屬群組把古代遺跡修復完成才能進入（ruins 套件），等級只是另一個門檻
	NeedsRuins bool
}

func chest(fake [2]int) Event {
	return Event{"treasure_chest", "🎁 特殊寶箱", "發現一個上鎖的寶箱，裡面有假幣與稀有素材！", 1, 6, fake, []string{"rare"}}
}

var Areas = map[string]Area{
	"grassland": {
		Code: "grassland", Emoji: "🌿", Name: "青青草原",
		Description: "微風吹拂的草原，適合收集木材、石塊與藥草，偶爾能撿到琥珀種子。",
		UnlockLevel: 1, DurationSeconds: 8 * 3600, Rolls: 3, AdvancedLevel: FullPoolLevel,
		LevelNotes: []LevelNote{{2, "草原進階素材：銅礦"}, {4, "草原稀有發現：鐵礦、稀有發現事件"},
			{15, "極稀有探索事件"}, {16, "完整獎勵池（高級探索）"}},
		Pools: map[string][]Drop{
			"common": {{"wood", 1, 3, 2, 4}, {"stone", 1, 3, 2, 4}, {"herb", 1, 2, 1, 3},
				{"copper_ore", 2, 1, 1, 2}},
			"rare":      {{"iron_ore", 4, 1, 1, 2}},
			"seed":      {{AmberSeed, 1, 1, 1, 1}},
			"fake_coin": {{FakeCoin, 1, 1, 1, 2}},
		},
		Events: []Event{
			chest([2]int{2, 4}),
			{"rare_find", "🔍 草原稀有發現", "在草叢深處發現一處隱密的寶地。", 4, 3, [2]int{1, 1}, []string{"rare", "seed"}},
			{"ancient_ruins", "🏛️ 古代遺跡", "草原下竟然埋著古代遺跡！", 15, 1, [2]int{5, 10}, []string{"rare", "rare"}},
		},
	},
	"forest": {
		Code: "forest", Emoji: "🌲", Name: "古老森林",
		Description: "千年古樹林立的森林，盛產樹脂與齒輪，深處藏著古木核心與月光種子。",
		UnlockLevel: 5, DurationSeconds: 16 * 3600, Rolls: 4, AdvancedLevel: 9,
		LevelNotes: []LevelNote{{6, "森林進階素材：鐵礦"}, {7, "森林稀有發現：古木核心、稀有發現事件"},
			{9, "森林高級探索獎勵"}, {14, "高級機器素材：古木核心機率提高"}, {15, "極稀有探索事件"}},
		Pools: map[string][]Drop{
			"common": {{"wood", 5, 3, 3, 5}, {"resin", 5, 3, 2, 4}, {"herb", 5, 2, 2, 3},
				{"iron_ore", 6, 1, 1, 2}},
			"rare":      {{"gear", 5, 3, 1, 2}, {"ancient_core", 7, 1, 1, 1}, {"ancient_core", 14, 1, 1, 1}},
			"seed":      {{MoonSeed, 5, 1, 1, 1}},
			"fake_coin": {{FakeCoin, 5, 1, 1, 3}},
		},
		Events: []Event{
			chest([2]int{2, 5}),
			{"rare_find", "🔍 森林稀有發現", "在古樹樹洞裡找到前人留下的寶藏。", 7, 3, [2]int{1, 2}, []string{"rare", "seed"}},
			{"ancient_ruins", "🏛️ 森林古代遺跡", "藤蔓後方出現一座古代神殿！", 15, 1, [2]int{5, 10}, []string{"rare", "rare"}},
		},
	},
	"mine": {
		Code: "mine", Emoji: "⛏️", Name: "神秘礦坑",
		Description: "深不見底的礦坑，有銅礦、鐵礦與水晶，運氣好能挖到機械核心。",
		UnlockLevel: 10, DurationSeconds: 24 * 3600, Rolls: 5, AdvancedLevel: FullPoolLevel,
		LevelNotes: []LevelNote{{11, "礦坑進階素材：鐵礦"}, {13, "礦坑稀有發現：機械核心機率提高、稀有發現事件"},
			{14, "高級機器素材：機械核心機率再提高"}, {15, "極稀有探索事件"},
			{16, "完整獎勵池（高級探索）"}},
		Pools: map[string][]Drop{
			"common": {{"stone", 10, 3, 3, 5}, {"copper_ore", 10, 3, 2, 4}, {"iron_ore", 11, 2, 1, 3}},
			"rare": {{"iron_ore", 10, 2, 1, 2}, {"gear", 10, 2, 1, 2}, {"crystal", 10, 2, 1, 2},
				{"machine_core", 10, 1, 1, 1}, {"machine_core", 13, 1, 1, 1},
				{"machine_core", 14, 1, 1, 1}},
			"seed":      {},
			"fake_coin": {{FakeCoin, 10, 1, 2, 4}},
		},
		Events: []Event{
			chest([2]int{3, 6}),
			{"rare_find", "🔍 礦坑稀有發現", "鎬子敲開一條閃閃發光的礦脈！", 13, 3, [2]int{1, 2}, []string{"rare", "rare"}},
			{"ancient_ruins", "🏛️ 地底遺跡", "礦坑最深處通往一座失落的地底城市！", 15, 1, [2]int{5, 10},
				[]string{"rare", "rare", "rare"}},
		},
	},
}

// 古代遺跡：所屬群組修好後的「額外」探索，不佔一次一趟的名額，按下立即拿到獎勵，冷卻 1 天。
// 掉落以古老森林為模板（等級門檻配合 Lv.4 開放而提前），每次再多抽 RuinsExtraRolls 份（2026-11-09 使用者要求）。
const (
	RuinsUnlockLevel     = 4
	RuinsCooldownSeconds = 24 * 3600
)

// RuinsExtraRolls 遺跡探索每次額外多抽的份數範圍 [low, high]。
var RuinsExtraRolls = [2]int{1, 2}

func ruinsArea(forest Area) Area {
	shift := RuinsUnlockLevel - forest.UnlockLevel
	lv := func(level int) int { return max(RuinsUnlockLevel, level+shift) }

	notes := []LevelNote{{RuinsUnlockLevel, "所屬群組修復完成後即可額外探索（每天一次，不佔一般探險）"}}
	for _, n := range forest.LevelNotes {
		notes = append(notes, LevelNote{lv(n.Level), strings.ReplaceAll(n.Text, "森林", "遺跡")})
	}
	pools := make(map[string][]Drop, len(forest.Pools))
	for kind, pool := range forest.Pools {
		out := make([]Drop, len(pool))
		for i, d := range pool {
			d.MinLevel = lv(d.MinLevel) // 等同 Python dataclasses.replace
			out[i] = d
		}
		pools[kind] = out
	}
	return Area{
		Code: "ruins", Emoji: "🏛️", Name: "古代遺跡",
		Description: "群組合力修復的古代遺跡，藏著和古老森林一樣豐富的資源，而且每次都會多找到一些東西。",
		UnlockLevel: RuinsUnlockLevel, DurationSeconds: RuinsCooldownSeconds, Rolls: forest.Rolls,
		AdvancedLevel: lv(forest.AdvancedLevel),
		LevelNotes:    notes,
		Pools:         pools,
		Events: []Event{
			chest([2]int{2, 5}),
			{"rare_find", "🔍 遺跡稀有發現", "在倒塌的石柱下找到前人留下的寶藏。", lv(7), 3, [2]int{1, 2},
				[]string{"rare", "seed"}},
			{"ancient_ruins", "👑 失落王座", "遺跡最深處的王座下藏著古代王國的寶藏！", lv(15), 1, [2]int{5, 10},
				[]string{"rare", "rare"}},
		},
		NeedsRuins: true,
	}
}

func init() {
	Areas["ruins"] = ruinsArea(Areas["forest"])
}

var AreaOrder = []string{"grassland", "forest", "mine", "ruins"}

// ---------- 機器（存在 farm_tools；製作一次永久持有，可啟用／停用） ----------

// Machine 機器。MaterialOrder 保留 Python dict 的素材順序。
type Machine struct {
	Code          string
	Emoji         string
	Name          string
	UnlockLevel   int
	Materials     map[string]int
	MaterialOrder []string
	Description   string
}

var Machines = map[string]Machine{
	// 自動牧場機（Go 版新增，2026-11-29，取代種子製造機：材料、解鎖等級相同）
	AutoRanch: {AutoRanch, "🐄", "自動牧場機", 3,
		map[string]int{"wood": 10, "stone": 10, "copper_ore": 5, "gear": 3}, []string{"wood", "stone", "copper_ore", "gear"},
		"自動收集動物的產物，再用金幣餵食"},
	"auto_harvester": {"auto_harvester", "🚜", "自動收割機", 5,
		map[string]int{"wood": 20, "iron_ore": 10, "gear": 5}, []string{"wood", "iron_ore", "gear"},
		"自動收成成熟和乾枯的作物（新鮮收成只有手動收成才有）"},
	"auto_processor": {"auto_processor", "🏭", "自動加工機", 8,
		map[string]int{"stone": 15, "copper_ore": 15, "iron_ore": 10, "machine_core": 1},
		[]string{"stone", "copper_ore", "iron_ore", "machine_core"},
		"自動領取加工品，再用倉庫的原料接著做；原料不會被自動販售機賣掉"},
	// 自動菇房機（Go 版新增，2026-11-29，取代稀有作物培育器：材料、解鎖等級相同）
	AutoCellar: {AutoCellar, "🍄", "自動菇房機", 12,
		map[string]int{"wood": 20, "herb": 15, "crystal": 5, "ancient_core": 1},
		[]string{"wood", "herb", "crystal", "ancient_core"},
		"自動收成菇床，再補滿木屑"},
}

// 機器代碼（Go 版新增的兩台）。
const (
	AutoRanch  = "auto_ranch"
	AutoCellar = "auto_cellar"
)

var MachineOrder = []string{AutoRanch, "auto_harvester", "auto_processor", AutoCellar}

// RemovedMachines 已移除的機器（2026-11-29 使用者要求：種子製造機、稀有作物培育器很少用到）。
// 正式環境持有種子製造機的農場由 Migration 0051 退還製作素材；稀有作物培育器沒有人製作過。
// 舊的交易紀錄仍有這些代碼，所以名稱查詢與保留代碼繼續認得。
var RemovedMachines = map[string]string{"seed_maker": "種子製造機", "rare_incubator": "稀有作物培育器"}

// LevelUnlocks 等級解鎖總覽（介面顯示用；實際判斷以 UnlockLevel／MinLevel 為準）。
var LevelUnlocks = []LevelNote{
	{1, "青青草原"}, {2, "草原進階素材"}, {3, "自動牧場機"}, {4, "草原稀有發現、古代遺跡（群組修復後）"},
	{5, "古老森林、自動收割機"}, {6, "森林進階素材"}, {7, "森林稀有發現"}, {8, "自動加工機"},
	{9, "森林高級探索獎勵"}, {10, "神秘礦坑"},
	{11, "礦坑進階素材"}, {12, "自動菇房機"}, {13, "礦坑稀有發現"}, {14, "高級機器素材"},
	{15, "極稀有探索事件"}, {16, "三個區域完整探索獎勵池"},
}

// ---------- 規則 ----------

// FindArea 以代碼（不分大小寫）或中文名稱找區域；找不到回傳 ""。
func FindArea(key string) string {
	key = strings.TrimSpace(key)
	for _, code := range AreaOrder {
		if strings.ToLower(key) == code || key == Areas[code].Name {
			return code
		}
	}
	return ""
}

func IsAdvanced(area Area, level int) bool { return level >= area.AdvancedLevel }

func Eligible(pool []Drop, level int) []Drop {
	var out []Drop
	for _, d := range pool {
		if level >= d.MinLevel && d.Weight > 0 {
			out = append(out, d)
		}
	}
	return out
}

// PossibleItems 這個區域可能掉落的所有物品代碼；level 為 nil 表示所有等級。
func PossibleItems(area Area, level *int) map[string]bool {
	lv := 10_000
	if level != nil {
		lv = *level
	}
	items := map[string]bool{}
	for _, pool := range area.Pools {
		for _, d := range Eligible(pool, lv) {
			items[d.Item] = true
		}
	}
	if d, ok := Current().SawdustDrop[area.Code]; ok && d[1] > 0 { // 每次探險固定帶回木屑
		items[Sawdust] = true
	}
	for _, e := range area.Events {
		if lv >= e.MinLevel && e.FakeCoins[1] > 0 {
			items[FakeCoin] = true
			break
		}
	}
	return items
}

func weighted[T any](entries []T, weight func(T) int, u float64) T {
	total := 0
	for _, e := range entries {
		total += weight(e)
	}
	point := u * float64(total)
	cumulative := 0
	for _, e := range entries {
		cumulative += weight(e)
		if point < float64(cumulative) {
			return e
		}
	}
	return entries[len(entries)-1]
}

func RollType(bp map[string]int, u float64) string {
	point := int(u * TotalBP)
	cumulative := 0
	for _, t := range RewardTypes {
		cumulative += bp[t]
		if point < cumulative {
			return t
		}
	}
	return RewardTypes[len(RewardTypes)-1]
}

// Result 一次探索的結果。Items 為物品代碼 → 數量，ItemOrder 保留取得順序。
type Result struct {
	Area      string
	Advanced  bool
	Items     map[string]int
	ItemOrder []string
	Events    []string // 觸發的特殊事件名稱
	Types     []string // 每次抽到（含改用）的獎勵類型
}

func NewResult(area string, advanced bool) *Result {
	return &Result{Area: area, Advanced: advanced, Items: map[string]int{}}
}

func (r *Result) Add(item string, qty int) {
	if qty <= 0 {
		return
	}
	if _, ok := r.Items[item]; !ok {
		r.ItemOrder = append(r.ItemOrder, item)
	}
	r.Items[item] += qty
}

func (r *Result) Total() int {
	total := 0
	for _, v := range r.Items {
		total += v
	}
	return total
}

func qty(drop Drop, rng Rng) int {
	return drop.QtyMin + min(drop.QtyMax-drop.QtyMin, int(rng()*float64(drop.QtyMax-drop.QtyMin+1)))
}

func dropWeight(d Drop) int   { return d.Weight }
func eventWeight(e Event) int { return e.Weight }

// rollItem 抽一個指定類型的物品；目前等級沒有可掉落的物品時依 Fallback 改用其他類型。
func rollItem(area Area, kind string, level int, rng Rng, result *Result) {
	seen := map[string]bool{}
	for !seen[kind] {
		seen[kind] = true
		entries := Eligible(area.Pools[kind], level)
		if len(entries) > 0 {
			drop := weighted(entries, dropWeight, rng())
			result.Add(drop.Item, qty(drop, rng))
			result.Types = append(result.Types, kind)
			return
		}
		kind = Fallback[kind]
	}
}

// Explore 產生一次探索的全部獎勵（不檢查解鎖與是否正在探險，由服務層驗證）。extraRolls：額外多抽幾份（守護者獎勵）。
func Explore(areaCode string, level int, rng Rng, extraRolls int) *Result {
	cfg := Current()
	area := cfg.Areas[areaCode]
	advanced := IsAdvanced(area, level)
	bp := cfg.RewardTypeBP["normal"]
	if advanced {
		bp = cfg.RewardTypeBP["advanced"]
	}
	result := NewResult(areaCode, advanced)
	for i := 0; i < area.Rolls+max(0, extraRolls); i++ {
		kind := RollType(bp, rng())
		if kind == "event" {
			var events []Event
			for _, e := range area.Events {
				if level >= e.MinLevel {
					events = append(events, e)
				}
			}
			if len(events) > 0 {
				event := weighted(events, eventWeight, rng())
				result.Events = append(result.Events, event.Name)
				result.Types = append(result.Types, "event")
				low, high := event.FakeCoins[0], event.FakeCoins[1]
				if high > 0 {
					result.Add(FakeCoin, low+min(high-low, int(rng()*float64(high-low+1))))
				}
				for _, bonus := range event.Bonus {
					rollItem(area, bonus, level, rng, result)
				}
				continue
			}
			kind = Fallback["event"]
		}
		rollItem(area, kind, level, rng, result)
	}
	return result
}

// DryWell 乾涸的古井（天氣奇遇，2026-11-20）：連續放晴時，古代遺跡探索額外觸發的事件。
// 不放進 Areas 的事件表（不會被一般抽籤抽到，也不受管理網站的區域設定影響），由服務層在乾旱日呼叫 AddDryWell。
var DryWell = Event{Code: "dry_well", Name: "🏜️ 乾涸的古井", Description: "連日放晴，遺跡裡的古井見底了，井底藏著閃閃發光的東西！",
	MinLevel: 1, Bonus: []string{"rare", "rare", "seed"}}

// DryWellCrystal 乾涸的古井另外帶回的水晶數量 [low, high]。
var DryWellCrystal = [2]int{1, 2}

// AddDryWell 把乾涸的古井的獎勵加進 res（依遺跡的掉落池抽 Bonus，另外加水晶）。
func AddDryWell(res *Result, level int, rng Rng) {
	area := Current().Areas["ruins"]
	res.Events = append(res.Events, DryWell.Name)
	res.Types = append(res.Types, "event")
	for _, bonus := range DryWell.Bonus {
		rollItem(area, bonus, level, rng, res)
	}
	low, high := DryWellCrystal[0], DryWellCrystal[1]
	res.Add("crystal", low+min(high-low, int(rng()*float64(high-low+1))))
}

// MissingMaterials 缺少的素材 → 還差幾個。
func MissingMaterials(machine Machine, have map[string]int) map[string]int {
	out := map[string]int{}
	for code, need := range machine.Materials {
		if have[code] < need {
			out[code] = need - have[code]
		}
	}
	return out
}

func MaterialName(code string) string {
	if m, ok := Materials[code]; ok {
		return m.Name
	}
	return code
}
