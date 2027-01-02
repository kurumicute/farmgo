package services

// 介紹網站的唯讀查詢（對應 Python app/site/server.py 的 StatsCache.get 與 build_guide）。
//
// 只輸出彙總數字與遊戲規則，不含任何玩家名稱、ID、農場、群組或伺服器名稱。查詢都在唯讀交易中執行；
// 快取由網站層（internal/site）負責。JSON 鍵名與 Python dict 相同；前端以 Object.entries 顯示的物件
// （守護者傷害、季節月份）用 OrderedMap 保留 Python 的順序。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/achievements"
	"farmgm/internal/game/autofish"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/checkin"
	"farmgm/internal/game/decor"
	eventrules "farmgm/internal/game/events"
	"farmgm/internal/game/expansion"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/fishing"
	geneticsrules "farmgm/internal/game/genetics"
	"farmgm/internal/game/hourglass"
	"farmgm/internal/game/mushroom"
	"farmgm/internal/game/news"
	"farmgm/internal/game/pets"
	"farmgm/internal/game/pond"
	"farmgm/internal/game/ranking"
	"farmgm/internal/game/ruins"
	"farmgm/internal/game/seasons"
	"farmgm/internal/game/seedlab"
	"farmgm/internal/game/specialshop"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/game/town"
	wb "farmgm/internal/game/worldboss"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/animals"
	"farmgm/internal/repositories/catalog"
	"farmgm/internal/repositories/crops"
	"farmgm/internal/repositories/events"
	"farmgm/internal/repositories/featuresettings"
	fishrepo "farmgm/internal/repositories/fishing"
	"farmgm/internal/repositories/genetics"
)

// SiteService 介紹網站的唯讀查詢。
type SiteService struct {
	db    *db.DB
	clock clock.Clock
}

// NewSiteService clk 為 nil 時使用系統時鐘（Python GuideCache 用 datetime.now(UTC)）。
func NewSiteService(d *db.DB, clk clock.Clock) *SiteService {
	if clk == nil {
		clk = clock.System{}
	}
	return &SiteService{db: d, clock: clk}
}

func (s *SiteService) now() time.Time { return s.clock.Now().UTC().Truncate(time.Microsecond) }

// SiteStats 首頁的彙總統計（不含任何個別資料）。
type SiteStats struct {
	Players      int        `json:"players"`
	Farms        int        `json:"farms"`
	Servers      int        `json:"servers"`
	Growing      int        `json:"growing"`
	ActionsToday int        `json:"actions_today"`
	LastActivity *time.Time `json:"last_activity"`
}

// Stats 「今天」依資料庫的實際日期（台灣時間）計算，與 Python 相同。
func (s *SiteService) Stats(ctx context.Context) (SiteStats, error) {
	var out SiteStats
	err := s.db.InTx(ctx, db.TxOptions{ReadOnly: true}, func(t *db.Tx) error {
		return t.QueryRow(ctx, `
			WITH since AS (SELECT date_trunc('day', now() AT TIME ZONE 'Asia/Taipei') AT TIME ZONE 'Asia/Taipei' AS at)
			SELECT (SELECT count(*) FROM players),
				(SELECT count(*) FROM farms),
				(SELECT count(*) FROM groups WHERE discord_guild_id IS NOT NULL),
				(SELECT count(*) FROM farm_plots WHERE crop_type_id IS NOT NULL),
				(SELECT count(*) FROM game_transactions WHERE created_at >= (SELECT at FROM since)),
				(SELECT max(created_at) FROM game_transactions)`).
			Scan(&out.Players, &out.Farms, &out.Servers, &out.Growing, &out.ActionsToday, &out.LastActivity)
	})
	return out, err
}

// Guide 操作手冊需要的遊戲設定（Python build_guide）。只輸出規則與數值，不含任何玩家、農場或群組資料。
func (s *SiteService) Guide(ctx context.Context) (*OrderedMap, error) {
	var out *OrderedMap
	err := s.db.InTx(ctx, db.TxOptions{ReadOnly: true}, func(t *db.Tx) error {
		g, err := buildGuide(ctx, t, s.now(), nil)
		out = g
		return err
	})
	return out, err
}

// ErrUnknownGuidePart 沒有這個手冊部分（GuideParts 沒有的名稱）。
var ErrUnknownGuidePart = fmt.Errorf("沒有這個手冊部分")

// GuidePart 操作手冊的其中一部分（GuideParts），只查詢這部分需要的資料。
func (s *SiteService) GuidePart(ctx context.Context, part string) (*OrderedMap, error) {
	keys, ok := GuideParts[part]
	if !ok {
		return nil, ErrUnknownGuidePart
	}
	var out *OrderedMap
	err := s.db.InTx(ctx, db.TxOptions{ReadOnly: true}, func(t *db.Tx) error {
		g, err := buildGuide(ctx, t, s.now(), keys)
		out = g
		return err
	})
	return out, err
}

func bpPct(bp int) float64 { return numfmt.RoundN(float64(bp)/100, 2) }

// siteDuration Python _duration：「X 小時 Y 分鐘」，不到 1 分鐘時為「N 秒」。
func siteDuration(seconds int) string {
	hours, minutes := seconds/60/60, seconds/60%60
	var parts []string
	if hours != 0 {
		parts = append(parts, fmt.Sprintf("%d 小時", hours))
	}
	if minutes != 0 {
		parts = append(parts, fmt.Sprintf("%d 分鐘", minutes))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%d 秒", seconds)
	}
	return strings.Join(parts, " ")
}

type siteNameQty struct {
	Name     string `json:"name"`
	Quantity int    `json:"quantity"`
}

type nameLevel struct {
	Name     string `json:"name"`
	MinLevel int    `json:"min_level"`
}

type nameChance struct {
	Name      string  `json:"name"`
	ChancePct float64 `json:"chance_pct"`
}

// guideEnv 建立手冊資料時共用的查詢結果（只在需要時才查，同一次請求內只查一次）。
type guideEnv struct {
	ctx context.Context
	t   *db.Tx
	now time.Time

	cropsLoaded bool
	allCrops    []models.CropType
	activeCrops []models.CropType // 啟用中、而且不是雜交作物
	names       map[string]string // 作物與加工品代碼 → 名稱

	itemNames map[string]string

	geneticsLoaded  bool
	geneticsVersion int
	gs              balance.GeneticsSettings
}

func (e *guideEnv) loadCrops() error {
	if e.cropsLoaded {
		return nil
	}
	all, err := crops.ListAll(e.ctx, e.t, false)
	if err != nil {
		return err
	}
	e.allCrops, e.names = all, map[string]string{}
	for _, c := range all {
		e.names[c.Code] = c.Name
		// 雜交作物不在介紹網站列出（只介紹「可以雜交出新作物」，不公開組合與品種），也不放進特賣
		if c.Active && !seedlab.IsHybrid(c.Code) {
			e.activeCrops = append(e.activeCrops, c)
		}
	}
	for code, g := range balance.Goods {
		e.names[code] = g.Name
	}
	e.cropsLoaded = true
	return nil
}

func (e *guideEnv) loadItemNames() error {
	if e.itemNames != nil {
		return nil
	}
	n, err := catalog.ItemNames(e.ctx, e.t)
	e.itemNames = n
	return err
}

func (e *guideEnv) loadGenetics() error {
	if e.geneticsLoaded {
		return nil
	}
	v, gs, err := genetics.Current(e.ctx, e.t)
	if err != nil {
		return err
	}
	e.geneticsVersion, e.gs, e.geneticsLoaded = v, gs, true
	return nil
}

// rareSeedCrops 商店不賣種子的稀有作物（不含雜交作物）。
func (e *guideEnv) rareSeedCrops() []string {
	out := []string{}
	for _, c := range e.activeCrops {
		if !c.ShopBuyable {
			out = append(out, c.Name)
		}
	}
	return out
}

// guideKey 手冊的一個頂層欄位與它的建立函式。
type guideKey struct {
	key   string
	needs []func(*guideEnv) error
	build func(e *guideEnv) (any, error)
}

func needCrops(e *guideEnv) error    { return e.loadCrops() }
func needItems(e *guideEnv) error    { return e.loadItemNames() }
func needGenetics(e *guideEnv) error { return e.loadGenetics() }
func guideOK(v any) (any, error)     { return v, nil }
func guideStart() map[string]any {
	return map[string]any{
		"gold": balance.InitialGold, "plots": balance.InitialPlots, "warehouse": balance.InitialWarehouseCapacity,
		"rename_cost": expansion.Current().RenameBase, "rename_max": expansion.Current().RenameMax,
		"rename_first_free": expansion.Current().RenameFirstFree, "rename_decay_days": expansion.Current().RenameDecayDays,
		"upgrade_prices": expansion.Current().LandPrices,
		"upgrade_plots":  balance.UpgradePlotsAdded, "max_plots": expansion.MaxPlots(),
		"land_base": expansion.Current().LandBase, "land_growth_pct": expansion.Current().LandGrowthPct,
		"wither_minutes": balance.WitherSeconds / 60, "steal_max": balance.StealMaxPerAction,
		"steal_plots_per_day": balance.StealPlotsPerVictimPerDay, "steal_attempts_per_day": balance.StealAttemptsPerVictimPerDay, "steal_thieves_per_day": balance.StealThievesPerVictimPerDay,
		"transfer_cooldown_days": balance.GroupTransferCooldownSeconds / 86400,
		"max_block_pct":          numfmt.Round(balance.DefenseMaxBlockChance * 100), "patrol_days": balance.PatrolDays,
		"barn_slots": balance.BarnSlots, "craft_max": balance.CraftMaxQuantity,
		"warehouse_step": expansion.WarehouseStep(), "warehouse_prices": expansion.Current().WarehousePrices,
		"warehouse_max": expansion.WarehouseMax(), "warehouse_late_base": expansion.Current().WarehouseLateBase,
		"warehouse_late_growth_pct": expansion.Current().WarehouseLateGrowthPct,
		// 所有種子和探險素材一樣放素材背包（Go 版新增）
		"material_bag_capacity": exploration.BagCapacity(),
	}
}

// guideKeys 手冊所有頂層欄位（依 Python build_guide 的順序；Go 版新增的欄位放在後面）。
var guideKeys = []guideKey{
	{"genetics_version", []func(*guideEnv) error{needGenetics}, func(e *guideEnv) (any, error) { return guideOK(e.geneticsVersion) }},
	{"start", nil, func(e *guideEnv) (any, error) { return guideOK(guideStart()) }},
	{"crops", []func(*guideEnv) error{needCrops}, func(e *guideEnv) (any, error) {
		rows := []map[string]any{}
		for _, c := range e.activeCrops {
			rows = append(rows, map[string]any{
				"name": c.Name, "seed_price": c.SeedPrice, "grow_seconds": c.GrowSeconds, "harvest_quantity": c.HarvestQuantity,
				"sell_price": c.SellPrice, "variant_name": c.VariantName, "shop_buyable": c.ShopBuyable,
				"season_text": seasons.Describe(c.Seasons, c.HourStart, c.HourEnd),
				"in_season":   seasons.Available(c.Seasons, c.HourStart, c.HourEnd, e.now),
			})
		}
		return rows, nil
	}},
	{"exploration", []func(*guideEnv) error{needCrops}, func(e *guideEnv) (any, error) { return guideOK(buildExploration(e.names)) }},
	{"ruins", []func(*guideEnv) error{needItems}, func(e *guideEnv) (any, error) { return guideOK(buildRuins(e.itemNames)) }},
	{"news", nil, func(e *guideEnv) (any, error) { return guideOK(buildNews()) }},
	{"seasons", nil, func(e *guideEnv) (any, error) { return guideOK(buildSeasons(e.now)) }},
	{"fishing", nil, func(e *guideEnv) (any, error) { return buildFishing(e.ctx, e.t) }},
	{"world_boss", []func(*guideEnv) error{needItems}, func(e *guideEnv) (any, error) {
		return buildWorldBoss(e.ctx, e.t, e.itemNames, e.now)
	}},
	{"progress", nil, func(e *guideEnv) (any, error) { return guideOK(buildProgress()) }},
	{"special_shop", []func(*guideEnv) error{needCrops}, func(e *guideEnv) (any, error) {
		return guideOK(buildSpecialShop(e.activeCrops, e.now))
	}},
	{"pets", []func(*guideEnv) error{needCrops}, func(e *guideEnv) (any, error) { return guideOK(buildPets(e.activeCrops)) }},
	{"mushroom", []func(*guideEnv) error{needCrops}, func(e *guideEnv) (any, error) { return guideOK(buildMushroom(e.names)) }},
	{"seedlab", []func(*guideEnv) error{needCrops}, func(e *guideEnv) (any, error) { return guideOK(buildSeedLab(e.rareSeedCrops())) }},
	{"qualities", []func(*guideEnv) error{needGenetics}, func(e *guideEnv) (any, error) {
		qualities := []map[string]any{}
		for _, code := range balance.QualityOrder {
			qualities = append(qualities, map[string]any{"name": balance.Qualities[code],
				"chance_pct": bpPct(e.gs.QualityBP[code]), "price_mul": float64(e.gs.QualityPricePct[code]) / 100})
		}
		return qualities, nil
	}},
	{"level_bonus_pct", []func(*guideEnv) error{needGenetics}, func(e *guideEnv) (any, error) { return guideOK(bpPct(e.gs.LevelBonusBP)) }},
	{"level_bonus_max_pct", []func(*guideEnv) error{needGenetics}, func(e *guideEnv) (any, error) {
		return guideOK(bpPct(e.gs.LevelBonusMaxBP))
	}},
	{"mutations", []func(*guideEnv) error{needGenetics}, func(e *guideEnv) (any, error) {
		gs := e.gs
		effects := map[string]string{
			"giant":  fmt.Sprintf("收成數量 ×%d", gs.GiantMultiplier),
			"golden": fmt.Sprintf("售價 ×%s", pyG(float64(gs.GoldenPricePct)/100)),
			"fast": fmt.Sprintf("基本生長時間減少 %s（最短 %s，仍需澆水）", siteDuration(gs.FastReductionSeconds),
				siteDuration(balance.MinGrowSeconds)),
			"variant": fmt.Sprintf("長成獨立的稀有作物，售價 ×%s", pyG(float64(gs.VariantPricePct)/100)),
		}
		if v := geneticsrules.VariantPct("crimson_moon_flower", gs); v < gs.VariantPricePct { // 2026-11-23 削弱血月花、銀河花
			effects["variant"] += fmt.Sprintf("（血月花、銀河花 ×%s）", pyG(float64(v)/100))
		}
		mutations := []map[string]any{}
		for _, code := range []string{"giant", "golden", "fast", "variant"} {
			mutations = append(mutations, map[string]any{"name": balance.Mutations[code],
				"chance_pct": bpPct(gs.MutationBP[code]), "effect": effects[code]})
		}
		return mutations, nil
	}},
	{"decor", nil, func(*guideEnv) (any, error) { return guideOK(decorGuide()) }}, // 2026-11-16：庭院擺設的等級與價格
	{"items", nil, func(e *guideEnv) (any, error) {
		items := []map[string]any{}
		for _, code := range balance.ItemOrder {
			it := balance.ItemOf(code)
			desc := it.Desc
			if req := balance.ToolRequires(code); req != "" { // 面板的升級品有「⬆️ …的升級」標示，網站寫在說明裡
				desc = fmt.Sprintf("%s的升級，要先有%s才能買。%s", ToolName(req), ToolName(req), desc)
			}
			items = append(items, map[string]any{"name": it.Name, "price": it.Price, "kind": it.Kind, "description": desc})
		}
		return items, nil
	}},
	{"defenses", nil, func(e *guideEnv) (any, error) {
		defenses := []map[string]any{}
		for _, code := range balance.DefenseOrder {
			d := balance.DefenseOf(code)
			defenses = append(defenses, map[string]any{"name": d.Name, "price": d.Price, "max": d.MaxPerFarm,
				"chance_pct": numfmt.Round(d.BlockChance * 100), "range": d.Range, "second_field": d.SecondField})
		}
		return defenses, nil
	}},
	{"buildings", nil, func(e *guideEnv) (any, error) {
		buildings := []map[string]any{}
		for _, code := range balance.BuildingOrder {
			b := balance.BuildingOf(code)
			buildings = append(buildings, map[string]any{"code": code, "name": b.Name, "price": b.Price, "max": b.MaxPerFarm})
		}
		return buildings, nil
	}},
	{"animals", nil, func(e *guideEnv) (any, error) {
		allAnimals, err := animals.ListAll(e.ctx, e.t, false)
		if err != nil {
			return nil, err
		}
		rows := []map[string]any{}
		for _, a := range allAnimals {
			if !a.Active {
				continue
			}
			rows = append(rows, map[string]any{"name": a.Name, "price": a.Price, "feed_cost": a.FeedCost,
				"cycle_seconds": a.CycleSeconds, "product_name": a.ProductName, "product_quantity": a.ProductQuantity,
				"product_price": a.ProductPrice})
		}
		return rows, nil
	}},
	{"recipes", []func(*guideEnv) error{needCrops, needItems}, func(e *guideEnv) (any, error) {
		recipes := []map[string]any{}
		prices, err := goodPrices(e.ctx, e.t, e.now) // 加工品是這一期的浮動售價
		if err != nil {
			return nil, err
		}
		for _, code := range balance.RecipeOrder {
			rc := balance.Recipes[code]
			// 原料是雜交作物的配方（例如黑糖蜜）不列出：介紹網站不公開雜交作物（2026-12-09）
			if slices.ContainsFunc(rc.InputOrder, seedlab.IsHybrid) {
				continue
			}
			inputs := []siteNameQty{}
			for _, item := range rc.InputOrder {
				// 原料除了作物、加工品，還有動物產品（雞蛋、牛奶、羊毛）與素材（藥草），要查完整的物品名稱
				// （2026-11-29 修正：原本只查作物與加工品，這些原料在介紹網站顯示成 egg、milk 等代碼）
				name := nameOr(e.names, item)
				if name == item {
					name = nameOr(e.itemNames, item)
				}
				inputs = append(inputs, siteNameQty{name, rc.Inputs[item]})
			}
			recipes = append(recipes, map[string]any{"name": rc.Name, "building": balance.BuildingOf(rc.Building).Name,
				"building_price": balance.BuildingOf(rc.Building).Price, "inputs": inputs, "output_quantity": rc.OutputQty,
				"seconds": rc.Seconds, "sell_price": prices[rc.Output]})
		}
		return recipes, nil
	}},
	{"events", nil, func(e *guideEnv) (any, error) {
		// 只列啟用中的活動（名稱、效果與時段本來就會在 Discord 面板公開顯示）
		evs, err := events.ListAll(e.ctx, e.t)
		if err != nil {
			return nil, err
		}
		slices.SortFunc(evs, func(a, b models.GameEvent) int { return int(a.ID - b.ID) })
		rows := []map[string]any{}
		for i := range evs {
			if !evs[i].Enabled {
				continue
			}
			r := events.ToRule(&evs[i])
			rows = append(rows, map[string]any{"name": r.Name, "description": r.Description,
				"effects_text": eventrules.EffectsText(r), "schedule_text": eventrules.ScheduleText(r),
				"active_now": eventrules.IsActive(r, e.now)})
		}
		return rows, nil
	}},
	{"rankings", nil, func(e *guideEnv) (any, error) {
		// 只列啟用中的排名獎勵規則（規則本身會在 Discord「🎁 排名獎勵」公開顯示，不含任何得獎紀錄）
		rules, err := db.QueryStructs[models.RankingRewardRule](e.ctx, e.t, "SELECT * FROM ranking_reward_rules WHERE enabled ORDER BY id")
		if err != nil {
			return nil, err
		}
		rows := []map[string]any{}
		for _, r := range rules {
			texts := []string{}
			for _, x := range r.Rewards {
				texts = append(texts, ranking.RewardText(ranking.Reward{RewardType: x.RewardType, Amount: x.Amount}))
			}
			rows = append(rows, map[string]any{"name": r.Name, "scope": r.Scope, "metric": ranking.Metrics[r.Metric],
				"period": ranking.Periods[r.Period], "rewards": texts})
		}
		return map[string]any{"settle_grace_seconds": balance.RankingSettleGraceSeconds, "rules": rows}, nil
	}},
	// ---------- Go 版新增 ----------
	{"craft", nil, func(e *guideEnv) (any, error) { return guideOK(buildCraft()) }},
	{"groups", nil, func(e *guideEnv) (any, error) { return guideOK(buildGroups()) }},
	{"pond", nil, func(e *guideEnv) (any, error) { return guideOK(buildPond()) }},
	{"town", nil, func(e *guideEnv) (any, error) { return guideOK(buildTown()) }},
	{"engage", nil, func(e *guideEnv) (any, error) { return guideOK(buildEngage()) }},
	{"cards", []func(*guideEnv) error{needCrops}, buildCards},
}

// GuideParts 介紹網站分段讀取（2026-11-14）：首頁只讀 summary（功能卡片），操作手冊的每個欄位打開時才讀對應的部分。
// 值是這個部分包含的頂層欄位（與完整 /api/guide 相同的鍵與格式）。
var GuideParts = map[string][]string{
	"summary":      {"cards"},
	"farm":         {"start", "crops", "seasons"},
	"genetics":     {"genetics_version", "qualities", "level_bonus_pct", "level_bonus_max_pct", "mutations"},
	"shop":         {"start", "items", "decor"},
	"ranch":        {"start", "buildings", "animals"},
	"craft":        {"start", "recipes", "craft"},
	"fishing":      {"fishing"},
	"exploration":  {"exploration"},
	"mushroom":     {"mushroom"},
	"seedlab":      {"seedlab"},
	"ruins":        {"ruins"},
	"news":         {"news"},
	"steal":        {"start", "defenses"},
	"activities":   {"events", "groups"},
	"world_boss":   {"world_boss"},
	"pets":         {"pets"},
	"special_shop": {"special_shop"},
	"progress":     {"progress"},
	"rankings":     {"rankings"},
	"pond":         {"pond"},
	"town":         {"town"},
	"engage":       {"engage"}, // 上線動機五項（2026-12-04）
}

// buildGuide keys 為 nil 時建立全部欄位（完整 /api/guide），否則只建立指定的欄位（依 guideKeys 的順序）。
func buildGuide(ctx context.Context, t *db.Tx, now time.Time, keys []string) (*OrderedMap, error) {
	if err := featuresettings.Refresh(ctx, t, false); err != nil { // 管理網站調整過的簽到、寵物、特賣與成就數值
		return nil, err
	}
	e := &guideEnv{ctx: ctx, t: t, now: now}
	g := NewOrderedMap()
	for _, k := range guideKeys {
		if keys != nil && !slices.Contains(keys, k.key) {
			continue
		}
		for _, need := range k.needs {
			if err := need(e); err != nil {
				return nil, err
			}
		}
		v, err := k.build(e)
		if err != nil {
			return nil, err
		}
		g.Set(k.key, v)
	}
	return g, nil
}

// buildCraft 加工的規則（Go 版新增的欄位）：排隊上限、可以當原料的突變、取消訂單。
func buildCraft() map[string]any {
	mutations := []string{}
	for _, m := range CraftMutations {
		if m != "none" {
			mutations = append(mutations, balance.Mutations[m])
		}
	}
	return map[string]any{"queue_max": balance.CraftQueueMax, "mutations": mutations, "max_quantity": balance.CraftMaxQuantity}
}

// buildGroups 群組共同任務與競賽的種類（任務與競賽本身由管理員建立，這裡只有種類與規則）。
func buildGroups() map[string]any {
	metricNames := map[string]string{"quantity": "數量", "amount": "金額"}
	rewardNames := map[string]string{"gold": "金幣"}
	for _, code := range balance.QuestRewardTypes {
		if it, ok := balance.Items[code]; ok {
			rewardNames[code] = it.Name
		}
	}
	quests := []map[string]any{}
	for _, code := range balance.QuestTypeOrder {
		q := balance.QuestTypes[code]
		metrics := []string{}
		for _, m := range q.Metrics {
			metrics = append(metrics, metricNames[m])
		}
		quests = append(quests, map[string]any{"name": q.Name, "metrics": metrics})
	}
	rewards := []string{}
	for _, code := range balance.QuestRewardTypes {
		rewards = append(rewards, nameOr(rewardNames, code))
	}
	modes := []string{}
	for _, code := range balance.QuestRewardModeOrder {
		modes = append(modes, balance.QuestRewardModes[code])
	}
	comps := []map[string]any{}
	for _, code := range balance.CompetitionTypeOrder {
		c := balance.CompetitionTypes[code]
		comps = append(comps, map[string]any{"name": c.Name, "scoring": c.Desc})
	}
	return map[string]any{"quests": quests, "quest_rewards": rewards, "quest_reward_modes": modes,
		"competitions": comps, "competition_reward_ranks": balance.CompetitionRewardRanks,
		"max_days": balance.EventMaxDays, "transfer_cooldown_days": balance.GroupTransferCooldownSeconds / 86400}
}

// buildCards 首頁功能卡片需要的名稱與數字（一次載入，資料量小；詳細數值在操作手冊打開時才讀）。
func buildCards(e *guideEnv) (any, error) {
	names := func(order []string, name func(string) string) []string {
		out := []string{}
		for _, c := range order {
			out = append(out, name(c))
		}
		return out
	}
	allAnimals, err := animals.ListAll(e.ctx, e.t, false)
	if err != nil {
		return nil, err
	}
	animalNames := []string{}
	for _, a := range allAnimals {
		if a.Active {
			animalNames = append(animalNames, a.Name)
		}
	}
	buildings := []string{}
	for _, code := range balance.RecipeOrder {
		if n := balance.Buildings[balance.Recipes[code].Building].Name; !slices.Contains(buildings, n) {
			buildings = append(buildings, n)
		}
	}
	tools := []string{}
	for _, code := range balance.ItemOrder {
		if it := balance.Items[code]; it.Kind == "tool" {
			tools = append(tools, it.Name)
		}
	}
	cropTimes := []map[string]any{}
	for _, c := range e.activeCrops {
		cropTimes = append(cropTimes, map[string]any{"name": c.Name, "grow_seconds": c.GrowSeconds})
	}
	fishRarities := names(fishing.Rarities, func(r string) string { return fishing.RarityNames[r] })
	// 首頁的世界 Boss 出現時間：第一個啟用中的全服排程（沒有時用第一個排程）
	var boss any
	scheds, err := db.QueryStructs[models.WorldBossSchedule](e.ctx, e.t,
		"SELECT * FROM world_boss_schedules WHERE enabled ORDER BY (group_id IS NOT NULL), id LIMIT 1")
	if err != nil {
		return nil, err
	}
	if len(scheds) > 0 {
		sc := scheds[0]
		boss = map[string]any{"name": sc.Name, "interval_days": sc.IntervalDays,
			"time": fmt.Sprintf("%02d:%02d", sc.SpawnHour, sc.SpawnMinute)}
	}
	// 不公開原料是雜交作物的加工品（2026-12-09，例如黑糖蜜）
	publicRecipes := slices.DeleteFunc(slices.Clone(balance.RecipeOrder), func(c string) bool {
		return slices.ContainsFunc(balance.Recipes[c].InputOrder, seedlab.IsHybrid)
	})
	return map[string]any{
		"qualities":     names(balance.QualityOrder, func(q string) string { return balance.Qualities[q] }),
		"mutations":     names([]string{"giant", "golden", "fast", "variant"}, func(m string) string { return balance.Mutations[m] }),
		"animals":       animalNames,
		"buildings":     buildings,
		"recipes":       names(publicRecipes, func(c string) string { return balance.Recipes[c].Name }),
		"defenses":      names(balance.DefenseOrder, func(c string) string { return balance.DefenseOf(c).Name }),
		"tools":         tools,
		"areas":         names(exploration.AreaOrder, func(c string) string { return exploration.AreaOf(c).Name }),
		"machines":      names(exploration.MachineOrder, func(c string) string { return exploration.Machines[c].Name }),
		"rare_seeds":    e.rareSeedCrops(),
		"crop_times":    cropTimes,
		"fish_rarities": fishRarities,
		"boss":          boss,
		"transfer_days": balance.GroupTransferCooldownSeconds / 86400,
		"achievements":  len(achievements.Available()),
		"checkin_days":  len(checkin.Rewards()),
		"codex":         codexNames(),
		"rename_cost":   expansion.Current().RenameBase, "rename_max": expansion.Current().RenameMax,
		"rename_first_free": expansion.Current().RenameFirstFree, "rename_decay_days": expansion.Current().RenameDecayDays,
		"cellar_level": mushroom.Current().UnlockLevel,
		"lab_level":    seedlab.Unlock(),
	}, nil
}

// codexNames 圖鑑分類名稱（與 Discord「📖 圖鑑」相同）。
func codexNames() []string {
	out := []string{}
	for _, c := range CodexCategories {
		out = append(out, c.Name)
	}
	return out
}

func nameOr(names map[string]string, code string) string {
	if n, ok := names[code]; ok {
		return n
	}
	return code
}

// buildExploration 山洞冒險的規則（區域、機率、機器、培育配方、等級解鎖），全部來自 game/exploration。
func buildExploration(names map[string]string) map[string]any {
	name := func(code string) string {
		if m, ok := exploration.Materials[code]; ok {
			return m.Name
		}
		if crop, ok := strings.CutPrefix(code, "seed_"); ok {
			return nameOr(names, crop) + "種子"
		}
		return nameOr(names, code)
	}
	// 同一物品可能在不同等級各列一筆（提高機率），手冊只列最早可取得的等級
	items := func(a exploration.Area, kind string) []nameLevel {
		var order []string
		first := map[string]int{}
		for _, d := range a.Pools[kind] {
			if lv, ok := first[d.Item]; ok {
				first[d.Item] = min(lv, d.MinLevel)
				continue
			}
			order = append(order, d.Item)
			first[d.Item] = d.MinLevel
		}
		out := []nameLevel{}
		for _, code := range order {
			out = append(out, nameLevel{name(code), first[code]})
		}
		return out
	}
	typePct := func(key string) []nameChance {
		out := []nameChance{}
		for _, tp := range exploration.RewardTypes {
			out = append(out, nameChance{exploration.RewardTypeLabels[tp], bpPct(exploration.Current().RewardTypeBP[key][tp])})
		}
		return out
	}
	areas := []map[string]any{}
	for _, code := range exploration.AreaOrder {
		a := exploration.AreaOf(code)
		evs := []nameLevel{}
		for _, e := range a.Events {
			evs = append(evs, nameLevel{e.Name, e.MinLevel})
		}
		areas = append(areas, map[string]any{"emoji": a.Emoji, "name": a.Name, "description": a.Description,
			"unlock_level": a.UnlockLevel, "duration_seconds": a.DurationSeconds, "rolls": a.Rolls,
			"advanced_level": a.AdvancedLevel, "needs_ruins": a.NeedsRuins, "common": items(a, "common"),
			"rare": items(a, "rare"), "seeds": items(a, "seed"), "events": evs,
			"sawdust": []int{exploration.Current().SawdustDrop[code][0], exploration.Current().SawdustDrop[code][1]}})
	}
	materials := []map[string]any{}
	for _, code := range exploration.MaterialOrder {
		m := exploration.Materials[code]
		materials = append(materials, map[string]any{"name": m.Name, "rarity": m.Rarity, "usage": m.Usage})
	}
	machines := []map[string]any{}
	for _, code := range exploration.MachineOrder {
		m := exploration.Machines[code]
		mats := []siteNameQty{}
		for _, c := range m.MaterialOrder {
			mats = append(mats, siteNameQty{name(c), m.Materials[c]})
		}
		machines = append(machines, map[string]any{"emoji": m.Emoji, "name": m.Name, "unlock_level": m.UnlockLevel,
			"description": m.Description, "materials": mats})
	}
	unlocks := []map[string]any{}
	for _, n := range exploration.LevelUnlocks {
		unlocks = append(unlocks, map[string]any{"level": n.Level, "text": n.Text})
	}
	return map[string]any{
		"max_level":             balance.InitialLevel + (expansion.MaxPlots()-balance.InitialPlots)/balance.UpgradePlotsAdded,
		"fake_coin_value":       exploration.FakeCoinRate(),
		"material_bag_capacity": exploration.BagCapacity(),
		"reward_types":          map[string]any{"normal": typePct("normal"), "advanced": typePct("advanced")},
		"areas":                 areas, "materials": materials, "machines": machines,
		"level_unlocks": unlocks,
		"black_market":  blackMarketGuide(), // 黑市商人與賄賂嚮導（2027-01-02）
	}
}

// buildRuins 古代遺跡（群組修復）、遺跡守護者與額外探索的規則（固定數值，沒有任何群組資料）。
func buildRuins(itemNames map[string]string) map[string]any {
	area := exploration.AreaOf("ruins")
	stages := []map[string]any{}
	for _, st := range ruins.Stages {
		mats := []siteNameQty{}
		for _, c := range st.MaterialOrder {
			n, ok := itemNames[c]
			if !ok {
				n = exploration.MaterialName(c)
			}
			mats = append(mats, siteNameQty{n, st.Materials[c]})
		}
		stages = append(stages, map[string]any{"name": st.Name, "description": st.Description, "materials": mats})
	}
	damage := NewOrderedMap() // 前端以 Object.entries 顯示：維持 Python GUARDIAN_DAMAGE 的順序
	for _, rarity := range []string{"普通", "稀有", "極稀有"} {
		damage.Set(rarity, ruins.GuardianDamage[rarity])
	}
	return map[string]any{
		"stages": stages, "title": ruins.Title, "unlock_level": area.UnlockLevel,
		"cooldown_seconds": area.DurationSeconds, "rolls": area.Rolls,
		"extra_rolls": []int{exploration.RuinsExtra()[0], exploration.RuinsExtra()[1]},
		"guardian": map[string]any{"name": ruins.GuardianName, "hp_base": ruins.GuardianHPBase,
			"hp_per_member": ruins.GuardianHPPerMember, "hp_max": ruins.GuardianHPMax, "damage": damage,
			"expedition_damage": ruins.ExpeditionDamage, "bonus_rolls": ruins.DefeatBonusRolls},
	}
}

// buildPond 魚塘（Go 版新增，2026-11-25）：各級價格、容量與倍率、成長、天氣、繁殖與魚飼料（管理網站可調整）。
func buildPond() map[string]any {
	c := pond.Current()
	levels := []map[string]any{}
	for lv := 1; lv <= pond.MaxLevel(); lv++ {
		levels = append(levels, map[string]any{"level": lv, "price": pond.Price(lv), "capacity": pond.Capacity(lv),
			"epic_limit": pond.EpicLimit(lv), "grow_bonus_pct": pond.GrowBonusPct(lv), "premium_pct": pond.PremiumPct(lv),
			"feed_capacity": pond.FeedCapacity(lv), "rare_limit": pond.RareLimit(lv), "rare_premium_pct": pond.RarePremiumPct(lv)})
	}
	breed := []map[string]any{}
	for _, r := range pond.Rarities {
		breed = append(breed, map[string]any{"rarity": fishing.RarityEmoji[r] + " " + fishing.RarityNames[r], "pct": float64(c.BreedBP[r]) / 100})
	}
	return map[string]any{"unlock_level": c.UnlockLevel, "period_hours": pond.PeriodHours, "levels": levels,
		"grow_pct": c.GrowPct, "epic_share_pct": c.EpicSharePct, "feed_price": balance.ItemPrice(pond.FeedItem),
		"weather_pct": map[string]int{"sunny": c.SunnyPct, "cloudy": c.CloudyPct, "rainy": c.RainyPct, "storm": c.StormPct,
			"drought": c.DroughtPct},
		"breed_min": c.BreedMin, "breed_weight_pct": c.BreedWeight, "breed_pct": breed, "breed_per_day": c.BreedPerDay,
		"rare_level": pond.RareUnlockLevel()}
}

// buildNews 總覽的農場日報與傳聞挖寶規則。
func buildNews() map[string]any {
	return map[string]any{
		"max_headlines": news.MaxHeadlines, "rumor_chance_pct": numfmt.Round(news.RumorChance * 100),
		"rumor_true_pct": numfmt.Round(news.RumorTrueChance * 100), "dig_chance_pct": numfmt.Round(news.DigChance * 100),
		"treasure_gold": []int{news.TreasureGoldLow, news.TreasureGoldHigh},
	}
}

func buildSeasons(now time.Time) map[string]any {
	order := make([]string, len(seasons.Rotation))
	for i, s := range seasons.Rotation {
		order[i] = seasons.SeasonEmoji[s] + seasons.SeasonNames[s]
	}
	next := seasons.NextChange(now)
	// 季節每 rotation_days 天輪替一次（2026-11-15 起，原本依台灣月份）
	return map[string]any{"now_text": seasons.NowText(now), "current": seasons.SeasonNames[seasons.SeasonOf(now)],
		"rotation_days": seasons.RotationDays, "order": order, "next_at": next,
		"next_text": next.In(clock.TaipeiTZ).Format("1/2") + " 換成" + seasons.SeasonNames[seasons.SeasonOf(next)] + "季",
		// 非當季的作物售價加成（Go 版新增；商店只賣當季可以種的種子）
		"off_season_sell_pct": seasons.OffSeasonSellPct - 100}
}

// buildFishing 釣魚手冊：稀有度機率與售價、基礎成功率、時間設定、啟用中的釣具與魚種（只有規則與目錄，沒有玩家資料）。
func buildFishing(ctx context.Context, t *db.Tx) (map[string]any, error) {
	version, raw, err := fishrepo.CurrentSettings(ctx, t)
	if err != nil {
		return nil, err
	}
	s, err := decodeSettings(raw)
	if err != nil {
		return nil, err
	}
	fishTypes, err := fishrepo.ListFishTypes(ctx, t, true)
	if err != nil {
		return nil, err
	}
	allGear, err := fishrepo.ListGear(ctx, t, false)
	if err != nil {
		return nil, err
	}
	gearNames := map[string]string{}
	for _, gr := range allGear {
		gearNames[gr.Code] = gr.Emoji + " " + gr.Name
	}
	prices := make([]fishing.PriceRow, len(fishTypes))
	for i, f := range fishTypes {
		prices[i] = fishing.PriceRow{Rarity: f.Rarity, MinPrice: f.MinPrice, MaxPrice: f.MaxPrice}
	}
	rarities := []map[string]any{}
	for _, r := range fishing.Rarities {
		var span []int // 沒有魚時為 null（Python None）
		if lo, hi, ok := fishing.PriceSpan(prices, r); ok {
			span = []int{lo, hi}
		}
		d := s.Difficulty[r]
		rarities = append(rarities, map[string]any{"code": r, "name": fishing.RarityNames[r], "emoji": fishing.RarityEmoji[r],
			"chance_pct": bpPct(s.RarityBP[r]), "price": span, "stamina": d.Stamina, "surge_pct": d.SurgePct,
			"pulls": []int{fishing.Pulls[r][0], fishing.Pulls[r][1]}, "strong_pct": d.StrongPct, "chain_pct": d.ChainPct})
	}
	activeGear, err := fishrepo.ListGear(ctx, t, true)
	if err != nil {
		return nil, err
	}
	gear := []map[string]any{}
	for _, gr := range activeGear {
		gear = append(gear, map[string]any{"kind": gr.Kind, "kind_name": fishing.GearKindNames[gr.Kind], "name": gr.Name,
			"emoji": gr.Emoji, "price": gr.Price, "required_level": gr.RequiredLevel, "description": gr.Description,
			"effects_text": fishing.GearEffectsText(gr.Kind, gr.Effects)})
	}
	fish := []map[string]any{}
	for _, f := range fishTypes {
		baits := []string{}
		for _, b := range f.RequiredBaits {
			baits = append(baits, nameOr(gearNames, b))
		}
		fish = append(fish, map[string]any{"name": f.Name, "emoji": f.Emoji, "rarity": f.Rarity,
			"rarity_name": fishing.RarityNames[f.Rarity], "rarity_emoji": fishing.RarityEmoji[f.Rarity],
			"price": []int{f.MinPrice, f.MaxPrice}, "weight": []string{fishing.WeightText(f.MinWeightG), fishing.WeightText(f.MaxWeightG)},
			"description": f.Description, "limit_text": seasons.Describe(f.Seasons, f.HourStart, f.HourEnd), "baits": baits,
			"spot": f.Spot, "spot_name": fishing.SpotLabel(f.Spot)}) // 釣點（2026-12-21）
	}
	return map[string]any{
		"settings_version": version, "base_success_pct": s.BaseSuccessPct,
		"bite_wait": []int{s.BiteWaitMinSeconds, s.BiteWaitMaxSeconds}, "reaction_seconds": s.ReactionSeconds,
		"action_timeout_seconds": s.ActionTimeoutSeconds, "basket_capacity": s.BasketCapacity,
		"rarities": rarities, "gear": gear, "fish": fish,
		"auto_fish": autoFishGuide(),        // 2026-11-15 起：自動釣魚機與魚簍升級
		"boat":      boatGuide(s.RarityBP),  // 2026-12-21：漁船與釣點
		"habits":    habitsGuide(fishTypes), // 第 6 批：浮標、魚的招式、巨物
	}, nil
}

// bossSource 手冊數值的來源（Python _boss_source）：未結束的全服活動（進行中優先，其次最早開始的）
// → 第一個啟用的全服排程 → 程式預設值。只看全服（group_id NULL）：伺服器自己的活動不公開。
// itemOrder 是 settings.items 的鍵順序（資料庫中的 JSON 順序；預設值依 wb.DefaultItemOrder）。
type bossSource struct {
	settings  wb.Settings
	itemOrder []string
	rewards   wb.Rewards
	minutes   int
	current   map[string]any // nil = 沒有進行中的全服活動
	source    map[string]any
}

func loadBossSource(ctx context.Context, t *db.Tx, now time.Time) (bossSource, error) {
	evs, err := db.QueryStructs[models.WorldBossEvent](ctx, t,
		"SELECT * FROM world_boss_events WHERE group_id IS NULL AND status <> 'ended' ORDER BY starts_at, id")
	if err != nil {
		return bossSource{}, err
	}
	var views, live []BossView
	for i := range evs {
		v, err := EventView(ctx, t, &evs[i], now, nil)
		if err != nil {
			return bossSource{}, err
		}
		views = append(views, v)
		if v.State != "ended" && v.State != "defeated" {
			live = append(live, v)
		}
	}
	if len(live) > 0 {
		views = live
	}
	if len(views) > 0 {
		v := views[0]
		for _, x := range views {
			if x.State == "active" {
				v = x
				break
			}
		}
		supplies := []map[string]any{}
		for _, sp := range v.Supplies {
			supplies = append(supplies, map[string]any{"name": sp.Name, "emoji": sp.Emoji, "progress": sp.Progress, "target": sp.Target})
		}
		current := map[string]any{"name": v.Name, "state": v.State, "state_label": v.StateLabel, "hp": v.HP,
			"max_hp": v.MaxHP, "hp_pct": v.HPPct, "starts_at": v.StartsAt, "ends_at": v.EndsAt,
			"participants": v.Participants, "supplies": supplies}
		return bossSource{settings: v.Settings, itemOrder: jsonKeyOrder(v.RawSettings, "items"), rewards: v.Rewards,
			minutes: int(v.EndsAt.Sub(v.StartsAt).Seconds()) / 60, current: current,
			source: map[string]any{"kind": "event", "name": v.Name}}, nil
	}
	sc, err := db.QueryStruct[models.WorldBossSchedule](ctx, t,
		"SELECT * FROM world_boss_schedules WHERE enabled AND group_id IS NULL ORDER BY id LIMIT 1")
	if err != nil {
		return bossSource{}, err
	}
	if sc != nil {
		return bossSource{settings: decodeBossSettings(sc.Settings), itemOrder: jsonKeyOrder(sc.Settings, "items"),
			rewards: decodeBossRewards(sc.Rewards), minutes: sc.DurationMinutes,
			source: map[string]any{"kind": "schedule", "name": sc.Name}}, nil
	}
	return bossSource{settings: wb.DefaultSettings(), itemOrder: wb.DefaultItemOrder, rewards: wb.DefaultRewards(),
		minutes: wb.DefaultDurationHours * 60, source: map[string]any{"kind": "default", "name": nil}}, nil
}

// jsonKeyOrder JSON 物件 raw[key] 的鍵順序（資料庫的 JSON 欄位保留寫入時的順序，Python 讀出的 dict 也是這個順序）。
func jsonKeyOrder(raw json.RawMessage, key string) []string {
	var top map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(top[key]))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return keys
		}
		keys = append(keys, tok.(string))
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return keys
		}
	}
	return keys
}

// buildWorldBoss 世界 Boss 手冊：補給類型與效果、捐獻類別、積分規則、限制、獎勵、本場全服活動狀態，以及啟用中的
// 固定出現排程（名稱、全服或伺服器、出現時間與獎勵；不含伺服器名稱或任何玩家資料）。
func buildWorldBoss(ctx context.Context, t *db.Tx, names map[string]string, now time.Time) (map[string]any, error) {
	src, err := loadBossSource(ctx, t, now)
	if err != nil {
		return nil, err
	}
	s := src.settings
	scheds, err := db.QueryStructs[models.WorldBossSchedule](ctx, t, "SELECT * FROM world_boss_schedules WHERE enabled ORDER BY id")
	if err != nil {
		return nil, err
	}
	schedules := []map[string]any{}
	for _, sc := range scheds {
		scope := "全服"
		if sc.GroupID != nil {
			scope = "指定伺服器"
		}
		schedules = append(schedules, map[string]any{"name": sc.Name, "scope": scope, "global": sc.GroupID == nil, "interval_days": sc.IntervalDays,
			"time": fmt.Sprintf("%02d:%02d", sc.SpawnHour, sc.SpawnMinute), "duration_minutes": sc.DurationMinutes,
			"max_hp": sc.MaxHP, "rewards": NewBossRewardsText(decodeBossRewards(sc.Rewards), names)})
	}
	eff := s.Effects
	effectText := map[string]string{
		"food":      fmt.Sprintf("沒有糧食時出勤率 %d%%，補滿時 100%%", eff.BaseUptimePct),
		"medical":   fmt.Sprintf("補滿時救回 %d%% 的缺勤時間", eff.MedicalRecoveryPct),
		"combat":    fmt.Sprintf("補滿時傷害 +%d%%", eff.CombatAttackPct),
		"equipment": fmt.Sprintf("補滿時傷害 +%d%%", eff.EquipmentAttackPct),
	}
	supplies := []map[string]any{}
	for _, code := range wb.Supplies {
		info := wb.SupplyInfos[code]
		supplies = append(supplies, map[string]any{"code": code, "emoji": info.Emoji, "name": info.Name, "effect": info.Effect,
			"description": info.Desc, "effect_text": effectText[code], "target": s.SupplyTargets[code]})
	}
	categories := []map[string]any{}
	for _, code := range wb.Categories {
		c := wb.CategoryInfos[code]
		categories = append(categories, map[string]any{"emoji": c.Emoji, "name": c.Name})
	}
	order := src.itemOrder
	if len(order) != len(s.Items) { // 順序資訊不完整時（例如 JSON 格式不符）依代碼排序
		order = slices.Sorted(maps.Keys(s.Items))
	}
	items := []map[string]any{}
	for _, code := range order {
		v, ok := s.Items[code]
		if !ok || v.Points <= 0 {
			continue
		}
		items = append(items, map[string]any{"name": nameOr(names, code), "supply": wb.SupplyInfos[v.Supply].Name, "points": v.Points})
	}
	var current any
	if src.current != nil {
		current = src.current
	}
	return map[string]any{
		"source": src.source, "current": current, "supplies": supplies, "categories": categories, "items": items,
		"gold_per_point": s.GoldPerPoint, "special_crop_gold_per_point": s.SpecialGoldPerPoint(), "base_damage_per_hour": s.BaseDamagePerHour,
		"instant_damage_per_point": s.InstantDamagePerPoint, "ratio_cap_pct": eff.RatioCapPct, "limits": s.Limits,
		"duration_hours":   wb.DefaultDurationHours, // 管理員手動建立活動的預設時長
		"duration_minutes": src.minutes,             // 本場（或排程）的持續時間
		"rewards":          NewBossRewardsText(src.rewards, names), "schedules": schedules,
	}, nil
}

// buildProgress 每日簽到、成就與圖鑑的規則（只有固定設定，沒有玩家資料）。
func buildProgress() map[string]any {
	cats := map[string]achievements.Category{}
	for _, c := range achievements.Categories {
		cats[c.Code] = c
	}
	days := []map[string]any{}
	for i, r := range checkin.Rewards() {
		days = append(days, map[string]any{"day": i + 1, "reward": checkin.RewardText(r)})
	}
	list := []map[string]any{}
	for _, a := range achievements.Available() {
		c := cats[a.Category]
		var title any // 沒有稱號時為 null（Python None）
		if a.Title != "" {
			title = a.Title
		}
		list = append(list, map[string]any{"category": c.Emoji + " " + c.Name, "name": a.Emoji + " " + a.Name,
			"description": a.Description(), "reward": achievements.RewardText(a), "title": title})
	}
	codex := []string{}
	for _, c := range CodexCategories { // 與 Discord「📖 圖鑑」的分類相同（含 Go 版新增的菇類、特殊種子）
		name := c.Name
		if c.Key == "crop" {
			name += "（含珍稀變種）"
		}
		codex = append(codex, c.Emoji+" "+name)
	}
	return map[string]any{"checkin": days, "achievements": list, "codex": codex}
}

// buildPets 寵物規則；cat_odds：每種啟用中的作物在貓咪 Lv0～最高級時，每格實際多收多少（與遊戲相同算法）。
// 2026-11-22 起每種寵物的價格與加成分開設定：最上層的數值是貓咪的（貓咪表格與舉例用），pets 每一項帶自己的數值。
func buildPets(activeCrops []models.CropType) map[string]any {
	cat := pets.Of(pets.Cat)
	maxLevel := len(cat.UpgradePrices)
	odds := []map[string]any{}
	for _, c := range activeCrops {
		levels := []string{}
		for lv := 0; lv <= maxLevel; lv++ {
			levels = append(levels, pets.OddsText(c.HarvestQuantity, pets.BonusPct(pets.Cat, &lv)))
		}
		odds = append(odds, map[string]any{"name": c.Name, "quantity": c.HarvestQuantity, "levels": levels})
	}
	list := []map[string]any{}
	for _, code := range pets.PetOrder {
		p, c := pets.Pets[code], pets.Of(code)
		top := len(c.UpgradePrices)
		list = append(list, map[string]any{"name": p.Emoji + " " + p.Name, "role": p.Role,
			"effect":    strings.ReplaceAll(p.Effect, "{pct}", "X"),
			"buy_price": c.BuyPrice, "upgrade_prices": c.UpgradePrices, "base_pct": c.BasePct, "pct_per_level": c.PctPerLevel,
			"max_level": top, "max_pct": pets.BonusPct(code, &top)})
	}
	return map[string]any{"cat_odds": odds, "buy_price": cat.BuyPrice, "upgrade_prices": cat.UpgradePrices,
		"base_pct": cat.BasePct, "pct_per_level": cat.PctPerLevel, "max_level": maxLevel,
		"max_pct": pets.BonusPct(pets.Cat, &maxLevel), "pets": list,
		"defense_cap_pct": numfmt.Round(balance.DefenseMaxBlockChance * 100)}
}

// buildSpecialShop 商店「特賣與升級」：溫室價格、本週特賣（所有玩家相同）與稱號商店（沒有玩家資料）。
func buildSpecialShop(activeCrops []models.CropType, now time.Time) map[string]any {
	start := specialshop.WeekStart(now)
	refs := make([]specialshop.CropRef, len(activeCrops))
	for i, c := range activeCrops {
		refs[i] = specialshop.CropRef{Code: c.Code, Name: c.Name, SeedPrice: c.SeedPrice, ShopBuyable: c.ShopBuyable}
	}
	offers := []map[string]any{}
	for _, o := range specialshop.WeeklyOffers(start, refs) {
		offers = append(offers, map[string]any{"name": o.CropName + "種子", "price": o.Price,
			"original_price": o.OriginalPrice, "limit": o.Limit, "rare": o.Rare})
	}
	titles := []map[string]any{}
	for _, x := range specialshop.TitlesOnSale(now) {
		item := map[string]any{"title": x.Title, "price": x.Price}
		if x.End != nil {
			item["end"] = x.End.Format("2006-01-02") // 販售到這一天（含）
		}
		titles = append(titles, item)
	}
	return map[string]any{
		"greenhouse": map[string]any{"per_level": specialshop.GreenhousePctPerLevel(), "prices": specialshop.GreenhousePrices()},
		"weekly": map[string]any{"week_start": start.Format("2006-01-02"),
			"ends_at": specialshop.WeekEndsAt(start).In(clock.TaipeiTZ).Format(time.RFC3339), "offers": offers,
			// 每週特賣的規則（管理網站可調整）
			"normal_deals": specialshop.ConfigInt("normal_deals"), "normal_discount_pct": specialshop.ConfigInt("normal_discount_pct"),
			"normal_limit": specialshop.ConfigInt("normal_limit"), "rare_limit": specialshop.ConfigInt("rare_limit")},
		"titles": titles,
	}
}

// buildSeedLab 種子實驗室的規則（不列出雜交組合與雜交作物）。rareSeeds：商店不賣種子的稀有作物（特殊種子的來源說明）。
func buildSeedLab(rareSeeds []string) map[string]any {
	c := seedlab.Current()
	minMin, maxMin := c.SameSpeciesMinutes, c.SameSpeciesMinutes
	for _, h := range seedlab.CurrentHybrids() {
		minMin, maxMin = min(minMin, h.Minutes), max(maxMin, h.Minutes)
	}
	two, three := seedlab.CloneChanceBP(false)
	htwo, hthree := seedlab.CloneChanceBP(true)
	mutations := []map[string]any{}
	for _, m := range []struct{ code, effect string }{
		{"glow", fmt.Sprintf("售價 ×%s", pyG(float64(balance.GlowPricePct)/100))},
		{"bountiful", fmt.Sprintf("收成數量 +%d%%（至少 +1）", balance.BountifulBonusPct)},
		{"crystal", fmt.Sprintf("收成時額外得到 %d–%d 個水晶", balance.CrystalDropMin, balance.CrystalDropMax)},
	} {
		mutations = append(mutations, map[string]any{"name": balance.Mutations[m.code], "effect": m.effect})
	}
	return map[string]any{
		"unlock_level": c.UnlockLevel, "build_gold": c.BuildGold, "capacity": c.LibraryCapacity,
		"identify_multiplier": c.IdentifyFeeMultiplier, "identify_min": c.IdentifyFeeMin,
		"min_minutes": minMin, "max_minutes": maxMin, "mutate_minutes": c.MutateMinutes, "mutate_crystal": c.MutateCrystal,
		"mutate_base_pct": bpPct(c.MutateBaseBP), "mutate_level_pct": bpPct(c.MutatePerLevelBP), "mutate_max_pct": bpPct(c.MutateMaxBP),
		"growth_pct": c.GrowthPctPerLevel, "yield_pct": c.YieldPctPerLevel, "quality_pct": bpPct(c.QualityBPPerLevel),
		"mutation_pct": bpPct(c.MutationBPPerLevel), "inherit_pct": bpPct(c.InheritBP),
		"resin_pct": bpPct(c.ResinSuccessBP), "herb_pct": c.HerbTimePct, "catalyst_pct": bpPct(c.CatalystUpBP),
		"share_send": c.ShareSendPerDay, "share_receive": c.ShareReceiveSenders, "max_slots": seedlab.MaxLevel,
		"hybrid_count": len(seedlab.Hybrids), "lab_mutations": mutations,
		// 2026-11-14 起：基因升降、突變遺傳、研究經驗與等級、雜交作物售價、稀有種子來源
		"gene_up_pct": bpPct(c.GeneUpBP), "gene_down_pct": bpPct(c.GeneDownBP),
		"inherit_mutation_pct": bpPct(c.InheritMutationBP), "hybrid_price_mul": 1.5,
		// 2026-11-26：種子帶珍稀變種、夜光作物時每次種下出現的機率
		"variant_express_pct": bpPct(c.VariantExpressBP), "glow_express_pct": bpPct(c.GlowExpressBP),
		"exp": map[string]any{"identify": c.ExpIdentify, "cross": c.ExpCross, "cross_fail": c.ExpCrossFail, "mutate": c.ExpMutate,
			"clone": c.ExpClone},
		"level_exp": []int{c.LevelExp[2], c.LevelExp[3]}, "rare_seeds": rareSeeds,
		// 2026-11-15 起：優勢遺傳、育苗
		"dominant_pct": bpPct(c.DominantBP), "clone_herb": c.CloneHerb, "clone_fee_pct": c.CloneFeePct,
		// 2026-12-09：育苗時間依作物生長時間（生長時間 × %，最短、最長分鐘數）
		"clone_grow_pct": c.CloneGrowPct, "clone_min_minutes": c.CloneMinMinutes, "clone_max_minutes": c.CloneMaxMinutes,
		"clone_max_batches": c.CloneMaxBatches, "clone_mutation_pct": bpPct(c.CloneMutationBP), // 2026-12-12
		"clone_two_pct": bpPct(two), "clone_three_pct": bpPct(three),
		"clone_herb_two_pct": bpPct(htwo), "clone_herb_three_pct": bpPct(hthree),
		// 擴充與加速沙漏（2026-11-15）
		"library_step": c.LibraryStep, "library_prices": c.LibraryPrices, "extra_slot_prices": c.ExtraSlotPrices,
		"hourglass_cut_pct": hourglass.Current().CutPct,
	}
}

// autoFishGuide 自動釣魚機與魚簍升級（Go 版新增，數值在管理網站「自動釣魚與魚簍」調整）。
func autoFishGuide() map[string]any {
	c := autofish.Current()
	upgrades := []map[string]any{}
	for i, capacity := range c.BasketCapacities {
		upgrades = append(upgrades, map[string]any{"capacity": capacity, "price": c.BasketPrices[i]})
	}
	speed := []map[string]any{}
	for i, m := range c.SpeedIntervals {
		speed = append(speed, map[string]any{"minutes": m, "price": c.SpeedPrices[i]})
	}
	return map[string]any{"machine_price": c.MachinePrice, "interval_minutes": c.IntervalMinutes, "auto_sell": c.AutoSellFish,
		"auto_sell_max_hours": c.AutoSellMaxHours, "basket_upgrades": upgrades, "consume_bait": c.ConsumeBait,
		"bait_per_catch": c.BaitPerCatch, "speed": speed,
		// 組件（2026-12-21 第 4 批）：依 autofish.ModuleOrder
		"modules": autofish.ModuleOrder, "module_prices": c.ModulePrices, "module_gears": c.ModuleGears,
		"module_motors": c.ModuleMotors, "module_cores": c.ModuleCores, "sea_price_pct": c.SeaPricePct,
		"cold_price_pct": c.ColdPricePct, "offshore_minutes": c.OffshoreMinutes, "offshore_fastest": autofish.OffshoreFastest(), "fuel": c.Fuel, "fuel_saver_pct": c.FuelSaverPct,
		"bait_saver_pct": c.BaitSaverPct}
}

// buildMushroom 地下菇房（Go 版新增）：開放等級、生長時間、養分對應的作物與菇、木屑的稀有機率、菇與料理的售價。
func buildMushroom(names map[string]string) map[string]any {
	cfg := mushroom.Current()
	nutrients := []map[string]any{}
	for _, code := range mushroom.NutrientOrder {
		n := mushroom.Nutrients[code]
		crops := []string{}
		for _, c := range cfg.NutrientCrops[code] { // 雜交作物不列名稱（種子實驗室的雜交表不公開）
			crops = append(crops, nameOr(names, c))
		}
		nutrients = append(nutrients, map[string]any{"name": n.Name, "crops": crops, "default": code == mushroom.DefaultNutrient,
			"common": mushroom.SpeciesName(n.Common), "common_price": balance.Goods[n.Common].SellPrice,
			"rare": mushroom.SpeciesName(n.Rare), "rare_price": balance.Goods[n.Rare].SellPrice})
	}
	rare := []map[string]any{}
	for i, p := range cfg.RarePct {
		rare = append(rare, map[string]any{"sawdust": i, "pct": p, "guaranteed": mushroom.GuaranteedRare(i, cfg.YieldPerBed)})
	}
	sawdust := []map[string]any{}
	for _, code := range exploration.AreaOrder {
		a := exploration.AreaOf(code)
		d := exploration.Current().SawdustDrop[code]
		sawdust = append(sawdust, map[string]any{"area": a.Emoji + " " + a.Name, "min": d[0], "max": d[1]})
	}
	return map[string]any{"unlock_level": cfg.UnlockLevel, "beds": mushroom.BedCount, "grow_seconds": cfg.GrowSeconds,
		"yield_per_bed": cfg.YieldPerBed, "max_sawdust": mushroom.MaxSawdust, "nutrients": nutrients, "rare": rare,
		"sawdust_drop": sawdust}
}

// decorGuide 庭院擺設依等級分組：[{emoji, name, price, items}]（同一等級價格相同；不同時取最低價）。
func decorGuide() []map[string]any {
	out := []map[string]any{}
	for _, tier := range []decor.Tier{decor.Common, decor.Fine, decor.Rare, decor.Festival, decor.Seasonal} {
		names, price := []string{}, 0
		for _, it := range decor.Catalog {
			if it.Tier != tier || it.Tier == decor.Auction { // 拍賣限定不在說明網站的商店價格表
				continue
			}
			name := it.Name
			if it.Season != "" {
				name = seasons.SeasonEmoji[it.Season] + seasons.SeasonNames[it.Season] + "：" + name
			}
			names = append(names, name)
			if price == 0 || it.Price < price {
				price = it.Price
			}
		}
		if len(names) > 0 {
			out = append(out, map[string]any{"emoji": tier.Emoji, "name": tier.Name, "price": price, "items": names})
		}
	}
	return out
}

// buildTown 群組小鎮（Go 版新增，2026-11-29）：捐款門檻、各級加成與最低建造費、費率、維護與建設點（管理網站可調整）。
func buildTown() map[string]any {
	c := town.Current()
	levels := make([]map[string]any, 0, town.MaxLevel)
	for lv := 1; lv <= town.MaxLevel; lv++ {
		levels = append(levels, map[string]any{"level": lv, "market": town.EffectOf(town.Market, lv),
			"windmill": town.EffectOf(town.Windmill, lv), "min_build": town.MinBuild(lv),
			"lab": float64(town.EffectOf(town.Lab, lv)) / 100, "shrine": float64(town.EffectOf(town.Shrine, lv)) / 100, // 萬分比換成 %
			"seedlab": float64(town.EffectOf(town.SeedLab, lv)) / 100}) // 種子實驗室：育苗 2 顆以上的機率（3 顆以上、4 顆依設定的比例；2026-12-19）
	}
	rate := func(code string) map[string]any {
		b := c.Buildings[code]
		return map[string]any{"build_pct": float64(b.BuildBP) / 100, "upkeep_pct": float64(b.UpkeepPct*c.UpkeepScale) / 100, // 含維護費倍率
			"max_total": b.MaxTotal} // 建造費合計上限（0 = 不限；2026-12-19）
	}
	// 2026-12-21：建造費看成員昨天的平均收入 B；每棟 Lv.1～10 合計約 B × build_days（以市集的費率），最少 min_total（全部用最低建造費）
	minTotal, growthSum := 0, 0.0
	for lv := 1; lv <= town.MaxLevel; lv++ {
		minTotal += town.MinBuild(lv)
		growthSum += math.Pow(float64(c.GrowthPct)/100, float64(lv-1))
	}
	buildDays := int(math.Round(float64(c.Buildings[town.Market].BuildBP) / 10000 * growthSum))
	return map[string]any{"enabled": c.Enabled, "min_level": c.MinLevel, "min_donation": c.MinDonation, "daily_cap": c.DailyCap,
		"build_days": buildDays, "min_total": minTotal,
		"growth": float64(c.GrowthPct) / 100, "min_upkeep_pct": float64(c.MinUpkeepPct*c.UpkeepScale) / 100, "run_days": c.RunDays, "fund_weeks": c.FundWeeks,
		"stall_days": c.StallDays, "vote_needed": c.VoteNeeded, "vote_hours": c.VoteHours, "lock_days": c.LockDays, "gold_per_point": c.GoldPerPoint, "point_value": c.PointValue,
		"rank_bonus": c.RankBonus[:], "market": rate(town.Market), "windmill": rate(town.Windmill), "lab": rate(town.Lab), "shrine": rate(town.Shrine), "levels": levels,
		"seedlab": rate(town.SeedLab), "seedlab_cross_pct": c.SeedLabCrossPct, "seedlab_time_per_level": c.SeedLabTimePerLevel,
		"seedlab_three_pct": c.SeedLabThreePct, "seedlab_four_pct": c.SeedLabFourPct,
		"redeem_items": redeemNames(c.RedeemItems), "specials": townSpecialGuide()}
}

// redeemNames 建設點商店道具的名稱（依顯示順序）。
func redeemNames(codes []string) []string {
	out := make([]string, 0, len(codes))
	for _, code := range codes {
		out = append(out, balance.ItemOf(code).Name)
	}
	return out
}

// boatGuide 漁船與釣點（Go 版新增，2026-12-21）：各級價格、需要的農場等級與材料、各釣點的稀有度機率、連竿與品相加成（管理網站可調整）。
func boatGuide(creek map[string]int) map[string]any {
	c := boat.Current()
	levels := []map[string]any{}
	for lv := 1; lv <= boat.MaxLevel; lv++ {
		l := map[string]any{"level": lv, "name": boat.Label(lv), "price": boat.Price(lv), "farm_level": boat.FarmLevel(lv),
			"unlocks": boatUnlockText(lv), "material": "", "material_qty": 0}
		if code, qty := boat.Material(lv); qty > 0 {
			l["material"], l["material_qty"] = boat.MaterialLabel(code), qty
		}
		levels = append(levels, l)
	}
	spots := []map[string]any{}
	for _, spot := range fishing.Spots {
		chances := []float64{}
		for _, r := range fishing.Rarities {
			chances = append(chances, bpPct(boat.RarityBP(spot, creek)[r]))
		}
		spots = append(spots, map[string]any{"spot": spot, "name": fishing.SpotLabel(spot), "chances": chances})
	}
	return map[string]any{"levels": levels, "spots": spots, "streak_pct": c.StreakPct, "streak_max": c.StreakMax,
		"streak_idle": c.StreakIdle, "star3_pct": c.Star3Pct, "star2_pct": c.Star2Pct, "star3_tension": c.Star3Tense,
		"plank_bp": c.PlankBP, "plank_pity": c.PlankPity, "hull_bp": c.HullBP, "hull_pity": c.HullPity,
		// 出航（第 2 批）
		"trip_fees": c.TripFees, "trip_minutes": c.TripMinutes, "cooldown_minutes": c.CooldownMinutes,
		"merchant_pct": c.MerchantPct, "speed_pct": c.SpeedPct, "cold_pct": c.ColdPct,
		"trips_per_day": c.TripsPerDay, "basket_warn": c.BasketWarn, "service_every": c.Upkeep.Every, "service_fees": c.Upkeep.Fees,
		"novice_catches": boat.NoviceCatches, "sea_legend_bp": c.RarityBP[fishing.SpotOffshore]["legendary"],
		"storm_legend_bp": c.StormLegendBP, "storm_strong_pct": c.StormStrongPct, "sea_legend_pulls": c.SeaLegendPulls,
		"sea_legend_dodges": c.SeaLegendDodges, "sea_legend_stamina": c.SeaLegendStamina, "sea_legend_strong": c.SeaLegendStrong,
		// 船上道具（第 3 批）
		"item_prices": c.ItemPrices, "powder_casts": c.PowderCasts, "powder_pct": c.PowderPct, "lamp_minutes": c.LampMinutes,
		"lamp_epic_bp": c.LampEpicBP, "lamp_legend_bp": c.LampLegendBP, "ice_minutes": c.IceMinutes, "ice_pct": c.IcePct,
		"master_casts": c.MasterCasts, "master_slip_pct": c.MasterSlipPct,
		"trident_casts": c.TridentCasts, "trident_pct": c.TridentPct, "bottle_coast_bp": c.BottleCoastBP,
		"bottle_trip_bp": c.BottleTripBP, "bottle_weights": c.BottleWeights,
		// 釣魚機零件（第 4 批）
		"gear_coast_bp": c.GearCoastBP, "gear_trip_bp": c.GearTripBP, "gear_pity": c.GearPity, "motor_bp": c.MotorBP,
		"motor_pity": c.MotorPity, "core_bp": c.CoreBP, "core_pity": c.CorePity,
		"events": boatEventsGuide(c.Events),
		// 組隊出航（2026-12-22）
		"party": map[string]any{"max_crew": c.Party.MaxCrew, "recruit_minutes": c.Party.RecruitMinutes, "share_pct": c.Party.SharePct, "share_low_pct": c.Party.Share(true),
			"hold_base": boat.HoldCapacity(0), "hold_step": c.Party.HoldStep, "hold_prices": c.Party.HoldPrices, "result_days": c.Party.ResultDays,
			"farm_levels": []int{boat.CrewFarmLevel(fishing.SpotOffshore), boat.CrewFarmLevel(fishing.SpotAbyss), boat.CrewFarmLevel(fishing.SpotLegend)}},
		"legend": legendGuide(c.Legend)}
}

// legendGuide 🌠 傳說海域與魚群動向（2026-12-28）。
func legendGuide(c boat.LegendConfig) map[string]any {
	bets := []map[string]any{}
	for _, m := range fishing.Methods {
		b := boat.BetOf(m)
		bets = append(bets, map[string]any{"name": fishing.BetNames[m], "hint": fishing.StarHints[m], "sure": b.Sure(), "pct": b.Pct, "win": boat.BPText(b.Win), "lose": boat.BPText(b.Lose)})
	}
	schools := []map[string]any{} // 🧭 魚群動向（2026-12-30 起海岸、外海也有）
	for _, spot := range []int{fishing.SpotCoast, fishing.SpotOffshore, fishing.SpotAbyss} {
		s := c.Schools[spot]
		schools = append(schools, map[string]any{"name": fishing.SpotLabel(spot), "minutes": s.Minutes, "rare_pct": bpPct(s.RareBP), "epic_pct": bpPct(s.EpicBP), "wait_pct": s.WaitPct, "miss_pct": s.MissPct})
	}
	return map[string]any{"fee": c.Fee, "captain_level": boat.CaptainFarmLevel(fishing.SpotLegend), "crew_level": c.CrewLevel, "max_crew": boat.MaxCrew(fishing.SpotLegend),
		"bets": bets, "combo": c.Combo, "boat": boat.Label(boat.LevelLegend), "keel_qty": c.KeelQty, "keel_per_day": c.KeelPerDay, "keel_bp": c.KeelBP, "keel_pity": c.KeelPity,
		"schools": schools, "school_skills": c.SchoolSkills}
}

// stewGuide 大鍋菜（2026-12-22）：份量、門檻與增益（管理網站可調整）。
func stewGuide() map[string]any {
	c := stewpot.Current()
	return map[string]any{"enabled": c.Enabled != 0, "min_level": c.MinLevel, "bowl": c.BowlValue, "special_pct": c.SpecialPct, "relax_days": c.RelaxDays,
		"eat_hours": c.EatHours, "buff_hours": c.BuffHours, "harvest_pct": c.HarvestPct, "explore_rolls": c.ExploreRolls,
		"craft_cut_pct": c.CraftCutPct, "bite_pct": c.BitePct}
}

// encounterGuide 🎲 遭遇（2026-12-28）：名稱、哪裡會遇到、可以怎麼選。
func encounterGuide(e boat.EventConfig) []map[string]any {
	effects := map[string]string{
		boat.EnCrates:  "三個箱子選 1 個：一個裝滿金幣、一個有零錢、一個沒有好東西（海岸以上是水母）",
		boat.EnOctopus: "看牠的腳猜牠要出什麼：贏了拿金幣，平手沒事，輸了少 2 個魚餌",
		boat.EnOtter:   fmt.Sprintf("用 %d 個魚餌換一顆石頭：%d%% 是寶石，賣很多金幣", boat.OtterBait, boat.OtterWinPct),
		boat.EnDare:    fmt.Sprintf("付押金，下一竿釣出 ⭐⭐⭐ 就拿回 %d 倍", boat.DarePrizeMul),
		boat.EnFog:     fmt.Sprintf("聽兩邊的動靜選方向：對了遇到魚群（接下來 %d 竿好魚變多），錯了 %d 竿上鉤變慢，也可以等霧散", e.SchoolCasts, boat.EncounterJelly),
		boat.EnTurtle:  fmt.Sprintf("慢慢解開：%d 竿上鉤變慢，換 1 個船上道具；剪斷網子：馬上拿到金幣", boat.TurtleSlow),
		boat.EnSiren:   fmt.Sprintf("靠過去有 %d%% 機率下一竿至少是史詩魚，不然會迷路掉魚餌；也可以離開", boat.SirenWinPct),
		boat.EnChests: fmt.Sprintf("🪵 木箱一定有一些金幣；🥈 銀箱 %d%% 機率拿到約 2 倍；🌟 星光箱 %d%% 機率拿到約 8 倍，不然是空的",
			boat.ChestSilverOdds, boat.ChestStarOdds),
		boat.EnGate: fmt.Sprintf("隨時可以拿了就走；再開一道門有 %d%% 機率金幣變成 %s 倍，不然什麼都沒有，最多 %d 道",
			boat.GateOdds, boat.BPText(boat.GateGrowPct), boat.GateDoors),
		boat.EnScale: fmt.Sprintf("🫧 共鳴 +%d；🌊 %d%% 機率共鳴 +%d；🌌 %d%% 機率直接滿格，不然共鳴歸零",
			boat.ScaleSmall, boat.ScaleMidOdds, boat.ScaleMid, boat.ScaleBigOdds),
		boat.EnWhale: fmt.Sprintf("🎵 眼前的魚影至少變成稀有；🌊 %d%% 機率至少變成史詩；🌌 %d%% 機率變成傳說；沒跟上的話魚影小一號",
			boat.WhaleDiveOdds, boat.WhaleRideOdds),
		boat.EnGhost: fmt.Sprintf("付金幣猜珍珠在哪個貝殼（三個機會一樣），猜中拿回 %s 倍；也可以看看就好", boat.BPText(boat.GhostPrizePct)),
		boat.EnMirror: fmt.Sprintf("讓剛釣到的魚照一照：%d%% 機率魚價變成 ×%s，不然變成 ×%s；也可以直接收好",
			boat.MirrorOdds, boat.BPText(boat.MirrorBright), boat.BPText(boat.MirrorDim)),
		boat.EnMeteor: fmt.Sprintf("選金幣、大魚（下一竿至少史詩）或寶物（%d%% 機率拿到 1 個船上道具）", boat.MeteorGiftPct),
	}
	rows := []map[string]any{}
	for i, code := range boat.EncounterOrder {
		if e.EncounterWeights[i] <= 0 {
			continue
		}
		where := "海岸、外海、深海"
		switch creek, legend := boat.EncounterAt(code, fishing.SpotCreek), boat.EncounterAt(code, fishing.SpotLegend); {
		case legend && !boat.EncounterAt(code, fishing.SpotCoast):
			where = "只在傳說海域"
		case creek && legend:
			where = "全部釣點"
		case creek:
			where = "傳說海域以外"
		case legend:
			where = "海岸以上"
		}
		rows = append(rows, map[string]any{"label": boat.EncounterLabel(code), "where": where, "effect": effects[code]})
	}
	return rows
}

// boatEventsGuide 隨機事件（2026-12-21 釣魚深化第 5-1 批）：觸發機率、各事件的機率（海岸、出航）與效果。
func boatEventsGuide(e boat.EventConfig) map[string]any {
	coastTotal, tripTotal := 0, 0
	for i, code := range boat.EventOrder {
		tripTotal += e.Weights[i]
		if code != boat.EvTailwind && code != boat.EvEngine {
			coastTotal += e.Weights[i]
		}
	}
	pct := func(w, total int) float64 {
		if total <= 0 {
			return 0
		}
		return math.Round(float64(w)*1000/float64(total)) / 10
	}
	effects := map[string]string{
		boat.EvChest: fmt.Sprintf("撿到金幣：海岸 %s～%s、外海 %s～%s、深海 %s～%s", numfmt.Comma(e.ChestGold[0]), numfmt.Comma(e.ChestGold[1]),
			numfmt.Comma(e.ChestGold[2]), numfmt.Comma(e.ChestGold[3]), numfmt.Comma(e.ChestGold[4]), numfmt.Comma(e.ChestGold[5])),
		boat.EvTourist:  fmt.Sprintf("剛釣到的魚可以用售價的 %d%% 當場賣掉（下一竿前按「💰 賣給觀光客」，不賣就留在魚簍）", e.TouristPct),
		boat.EvDolphin:  fmt.Sprintf("接下來 %d 竿上鉤等待 −%d%%", e.DolphinCasts, e.DolphinPct),
		boat.EvSchool:   fmt.Sprintf("接下來 %d 竿稀有 +%s%%、史詩 +%s%%", e.SchoolCasts, bpPctText(e.SchoolRareBP), bpPctText(e.SchoolEpicBP)),
		boat.EvGull:     "下一竿至少是稀有魚",
		boat.EvDealer:   fmt.Sprintf("%d 分鐘內釣到的魚售價 +%d%%（和冰鮮箱相加）", e.DealerMinutes, e.DealerPct),
		boat.EvNet:      "多得 1 條這個釣點的普通或稀有魚（魚簍滿了改給等值金幣；不算排行榜）",
		boat.EvRainbow:  "下一竿釣到的話品相直接 ⭐⭐⭐",
		boat.EvHotHand:  fmt.Sprintf("連竿 +%d（不超過加成上限）", e.HotHand),
		boat.EvTailwind: fmt.Sprintf("出航中才有：這次出航多 %d 分鐘（每次出航最多 1 次）", e.TailwindMinutes),
		boat.EvSeaLion:  fmt.Sprintf("剛釣到的魚被咬了一口，售價 −%d%%", e.SeaLionPct),
		boat.EvWave:     fmt.Sprintf("裝備中的魚餌被沖走 %d 個（不夠就沖走剩下的；假餌最多 1 個）", e.WaveBait),
		boat.EvJelly:    fmt.Sprintf("接下來 %d 竿上鉤等待 +%d%%", e.JellyCasts, e.JellyPct),
		boat.EvEngine: fmt.Sprintf("出航中才有：付修理費 外海 %s、深海 %s 金幣（金幣不夠就扣到 0，不會變負數）",
			numfmt.Comma(e.EngineFees[0]), numfmt.Comma(e.EngineFees[1])),
	}
	rows := []map[string]any{}
	for i, code := range boat.EventOrder {
		if e.Weights[i] <= 0 {
			continue
		}
		coast := pct(e.Weights[i], coastTotal)
		if code == boat.EvTailwind || code == boat.EvEngine {
			coast = 0
		}
		rows = append(rows, map[string]any{"label": boat.EventLabel(code), "good": boat.GoodEvent(code), "coast_pct": coast,
			"trip_pct": pct(e.Weights[i], tripTotal), "effect": effects[code]})
	}
	return map[string]any{"coast_bp": e.CoastBP, "trip_bp": e.TripBP, "rows": rows, "encounter_bp": e.EncounterBP, "encounters": encounterGuide(e)}
}
