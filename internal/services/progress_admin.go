package services

// 管理員：新功能（每日簽到、寵物、特賣與升級、成就、稱號、圖鑑）的規則設定與單一玩家資料調整
// （對應 Python app/services/progress_admin.py；Python 以 mixin 由 AdminService 繼承，Go 直接是 AdminService 的方法）。
//
//   - 規則設定存在 feature_settings（見 game/featurecfg）；儲存後本程序立即生效，Bot 最晚 10 秒內套用。
//   - 調整玩家資料都不改金幣；每次調整寫一筆 admin_adjust 交易紀錄（金幣 0，玩家看得到）與管理操作紀錄。
//   - 數值錯誤訊息用 featurecfg.IntValue（數字加千分位，與 Python feature_config.int_value 相同）。

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/academy"
	"farmgm/internal/game/achievements"
	"farmgm/internal/game/aid"
	"farmgm/internal/game/auction"
	"farmgm/internal/game/autofish"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/blackmarket"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/caravan"
	"farmgm/internal/game/checkin"
	"farmgm/internal/game/comeback"
	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/dailyprice"
	"farmgm/internal/game/expansion"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishcup"
	"farmgm/internal/game/freshness"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/hourglass"
	"farmgm/internal/game/market"
	"farmgm/internal/game/mushroom"
	"farmgm/internal/game/pets"
	"farmgm/internal/game/pond"
	racing "farmgm/internal/game/race"
	"farmgm/internal/game/reminder"
	"farmgm/internal/game/reputation"
	"farmgm/internal/game/seedlab"
	"farmgm/internal/game/specialshop"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/game/town"
	"farmgm/internal/game/upgrades"
	"farmgm/internal/game/visit"
	"farmgm/internal/repositories/catalog"
	"farmgm/internal/repositories/crops"
	"farmgm/internal/repositories/featuresettings"
	petsrepo "farmgm/internal/repositories/pets"
	"farmgm/internal/repositories/titles"
)

// FeatureKeys 管理網站可調整的規則（顯示順序）。
var FeatureKeys = []string{checkin.ConfigKey, pets.ConfigKey, specialshop.ConfigKey, achievements.ConfigKey,
	exploration.ConfigKey, mushroom.ConfigKey, seedlab.ConfigKey, autofish.ConfigKey,
	hourglass.ConfigKey, aid.ConfigKey, expansion.ConfigKey, upgrades.ConfigKey, cosmetics.ConfigKey, reputation.ConfigKey, auction.ConfigKey,
	pond.ConfigKey, dailyprice.ConfigKey, // 2026-11-24：魚塘、消耗品每日加價
	boat.ConfigKey,                          // 2026-12-21：釣魚深化（漁船與釣點）
	town.ConfigKey,                          // 2026-11-29：群組小鎮
	freshness.ConfigKey, comeback.ConfigKey, // 2026-12-04：新鮮收成、回歸禮包
	fishcup.ConfigKey, visit.ConfigKey, reminder.ConfigKey, // 2026-12-04：週末釣魚大賽、參觀按讚、提醒私訊
	racing.ConfigKey,                     // 2026-12-10：動物競賽
	academy.ConfigKey, caravan.ConfigKey, // 2026-12-11：農業學院、商隊貿易
	market.ConfigKey,      // 2026-12-18：玩家市集與借花粉
	stewpot.ConfigKey,     // 2026-12-22：大鍋菜
	blackmarket.ConfigKey} // 2027-01-02：黑市商人與賄賂嚮導

// CodexEditable 可在管理網站調整的圖鑑分類（魚類圖鑑來自 farm_fish，不能在這裡改）。
var CodexEditable = []string{"crop", "animal", "goods", "material"}

const (
	AdminTitleSource = "admin"
	MaxStreak        = 10_000
)

// QualityNames 依 0–3 排列：普通、優良、稀有、傳說。
func QualityNames() []string {
	out := make([]string, len(balance.QualityOrder))
	for i, q := range balance.QualityOrder {
		out[i] = balance.Qualities[q]
	}
	return out
}

// ---------- 回傳資料 ----------

type FeatureKeyView struct {
	Key       string           `json:"key"`
	Label     string           `json:"label"`
	Current   featurecfg.Value `json:"current"`
	Defaults  featurecfg.Value `json:"defaults"`
	IsDefault bool             `json:"is_default"`
	UpdatedAt *time.Time       `json:"updated_at"`
	UpdatedBy *string          `json:"updated_by"`
}

type FeatureItemView struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	Price int    `json:"price"`
}

type FeatureAchievementView struct {
	Code         string         `json:"code"`
	Category     string         `json:"category"`
	CategoryName string         `json:"category_name"`
	Emoji        string         `json:"emoji"`
	Name         string         `json:"name"`
	Metric       string         `json:"metric"`
	Unit         string         `json:"unit"`
	MaxTarget    int            `json:"max_target"`
	Default      map[string]any `json:"default"`
	Current      map[string]any `json:"current"`
}

type FeatureLimits struct {
	PetLevels        int `json:"pet_levels"`
	GreenhouseLevels int `json:"greenhouse_levels"`
	CheckinDays      int `json:"checkin_days"`
	TitleMaxLen      int `json:"title_max_len"`
	FishBasketLevels int `json:"fish_basket_levels"` // 魚簍最多幾級（farms.fish_basket_level 的 CHECK 上限）
}

// FeatureCode 代碼與顯示名稱。
type FeatureCode struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// FeatureArea 探險設定編輯畫面的區域（代碼、emoji 固定）。
type FeatureArea struct {
	Code       string `json:"code"`
	Emoji      string `json:"emoji"`
	NeedsRuins bool   `json:"needs_ruins"`
}

// FeatureExplorationMeta 探險設定編輯畫面需要的清單。
type FeatureExplorationMeta struct {
	Areas       []FeatureArea `json:"areas"`
	DropItems   []FeatureCode `json:"drop_items"`
	PoolKinds   []FeatureCode `json:"pool_kinds"`
	RewardTypes []FeatureCode `json:"reward_types"`
	BonusKinds  []FeatureCode `json:"bonus_kinds"`
}

// FeatureNutrient 菇房的養分與對應的菇。
type FeatureNutrient struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	CommonName string `json:"common_name"`
	RareName   string `json:"rare_name"`
}

// FeatureCrop 作物（菇房養分的選項）。
type FeatureCrop struct {
	Code   string `json:"code"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
	// Fallback 沒有指定時算哪一種養分（雜交作物有自己的預設，2026-12-24）
	Fallback string `json:"fallback"`
}

// FeatureMushroomMeta 菇房設定編輯畫面需要的資料。
type FeatureMushroomMeta struct {
	BedCount   int               `json:"bed_count"`
	MaxSawdust int               `json:"max_sawdust"`
	Default    string            `json:"default_nutrient"`
	Nutrients  []FeatureNutrient `json:"nutrients"`
	Crops      []FeatureCrop     `json:"crops"`
}

// FeatureHybrid 種子實驗室設定畫面的雜交組合（雙親與目前售價、公式售價）。
type FeatureHybrid struct {
	Code         string `json:"code"`
	Name         string `json:"name"`
	AName        string `json:"a_name"`
	BName        string `json:"b_name"`
	SellPrice    int    `json:"sell_price"`
	FormulaPrice int    `json:"formula_price"` // 雙親目前售價的總和 × 1.5
}

// FeatureSeedLabMeta 種子實驗室設定畫面需要的資料。
type FeatureSeedLabMeta struct {
	Hybrids []FeatureHybrid `json:"hybrids"`
}

// FeatureSettingsView 各項規則目前的設定、預設值與最後修改者，以及編輯畫面需要的道具與成就清單。
type FeatureSettingsView struct {
	Keys         []FeatureKeyView         `json:"keys"`
	Items        []FeatureItemView        `json:"items"`
	Achievements []FeatureAchievementView `json:"achievements"`
	Limits       FeatureLimits            `json:"limits"`
	Exploration  FeatureExplorationMeta   `json:"exploration"`
	Mushroom     FeatureMushroomMeta      `json:"mushroom"`
	SeedLab      FeatureSeedLabMeta       `json:"seedlab"`
	Badges       []FeatureBadgeView       `json:"badges"`    // 名牌（2026-11-19）
	Cosmetics    []FeatureCosmeticKind    `json:"cosmetics"` // 外觀收藏的各種商品（名牌、主題、帽子、顏色）
	Defenses     []FeatureItemView        `json:"defenses"`  // 防守設施（設施與道具價格，2026-11-21）
	Buildings    []FeatureItemView        `json:"buildings"` // 建築（設施與道具價格）
	Pets         []FeaturePetView         `json:"pets"`      // 寵物（每種分開設定，2026-11-22）
}

// FeaturePetView 管理網站寵物設定的一種寵物。
type FeaturePetView struct {
	Code   string `json:"code"`
	Name   string `json:"name"`
	Emoji  string `json:"emoji"`
	Effect string `json:"effect"` // 效果說明（{pct} 換成 X）
}

// FeatureCosmeticKind 管理網站「外觀收藏」的一種商品。
type FeatureCosmeticKind struct {
	Key   string             `json:"key"` // 設定鍵（badge_prices…）
	Label string             `json:"label"`
	Items []FeatureBadgeView `json:"items"`
}

// FeatureBadgeView 管理網站「外觀收藏」的名牌清單。
type FeatureBadgeView struct {
	Code  string `json:"code"`
	Emoji string `json:"emoji"`
	Name  string `json:"name"`
	How   string `json:"how"`
}

type AdminGreenhouse struct {
	Level int `json:"level"`
	Max   int `json:"max"`
	Pct   int `json:"pct"`
}

type AdminPet struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	Emoji string `json:"emoji"`
	Level *int   `json:"level"` // nil = 沒有這隻寵物
	Max   int    `json:"max"`
	Pct   int    `json:"pct"`
}

type AdminTitles struct {
	Current *string     `json:"current"`
	Owned   []TitleInfo `json:"owned"`
	Known   []string    `json:"known"`
}

type AdminCheckin struct {
	CheckinStatus
	LastDay    *time.Time // 台灣日期
	LastStreak *int
	Today      time.Time
}

type AdminCodexEntry struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Got         bool   `json:"got"`
	Quantity    int    `json:"quantity"`
	BestQuality int    `json:"best_quality"` // 0–3
}

type AdminCodexCategory struct {
	Key        string            `json:"key"`
	Name       string            `json:"name"`
	Editable   bool              `json:"editable"`
	Discovered int               `json:"discovered"`
	Total      int               `json:"total"`
	Entries    []AdminCodexEntry `json:"entries"`
}

type AdminPurchase struct {
	ItemCode string `json:"item_code"`
	Name     string `json:"name"`
	Quantity int    `json:"quantity"`
}

type AdminWeekly struct {
	WeekStart time.Time       `json:"week_start"`
	Purchases []AdminPurchase `json:"purchases"`
}

// pyDate Python date 的 JSON（isoformat：台灣日期 YYYY-MM-DD）；前端以字串比較日期。
func pyDate(t time.Time) string { return db.TaipeiDate(t).Format(time.DateOnly) }

// MarshalJSON Python {**checkin_status, "last_day", "last_streak", "today"}；日期輸出 YYYY-MM-DD。
func (c AdminCheckin) MarshalJSON() ([]byte, error) {
	var lastDay *string
	if c.LastDay != nil {
		d := pyDate(*c.LastDay)
		lastDay = &d
	}
	return json.Marshal(struct {
		CheckinStatus
		LastDay    *string `json:"last_day"`
		LastStreak *int    `json:"last_streak"`
		Today      string  `json:"today"`
	}{c.CheckinStatus, lastDay, c.LastStreak, pyDate(c.Today)})
}

// MarshalJSON week_start 是 Python date（YYYY-MM-DD）。
func (w AdminWeekly) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		WeekStart string          `json:"week_start"`
		Purchases []AdminPurchase `json:"purchases"`
	}{pyDate(w.WeekStart), nonNil(w.Purchases)})
}

// AdminProgressView 管理網站「玩家調整」的新功能資料。
type AdminProgressView struct {
	Greenhouse   AdminGreenhouse      `json:"greenhouse"`
	Pets         []AdminPet           `json:"pets"`
	Titles       AdminTitles          `json:"titles"`
	Checkin      AdminCheckin         `json:"checkin"`
	Achievements []AchievementRow     `json:"achievements"`
	Codex        []AdminCodexCategory `json:"codex"`
	QualityNames []string             `json:"quality_names"`
	Weekly       AdminWeekly          `json:"weekly"`
}

// ---------- 規則設定 ----------

// checkTitles 商店稱號不可和成就稱號重複（兩邊都可以改，存檔時以另一邊目前的設定檢查）。
func checkTitles(key string, value featurecfg.Value) error {
	clash := map[string]bool{}
	switch key {
	case specialshop.ConfigKey:
		achTitles := achievements.Titles()
		list, _ := featurecfg.AsList(value["titles"])
		for _, v := range list {
			m, _ := featurecfg.AsMap(v)
			if title, _ := m["title"].(string); achTitles[title] {
				clash[title] = true
			}
		}
	case achievements.ConfigKey:
		shop := map[string]bool{}
		for _, t := range specialshop.TitleShop() {
			shop[t.Title] = true
		}
		for _, a := range achievements.ApplyConfig(value) {
			if a.Title != "" && shop[a.Title] {
				clash[a.Title] = true
			}
		}
	default:
		return nil
	}
	if len(clash) == 0 {
		return nil
	}
	names := make([]string, 0, len(clash))
	for t := range clash {
		names = append(names, t)
	}
	sort.Strings(names)
	return gameerr.Validationf("商店稱號與成就稱號不可重複：%s。", strings.Join(names, "、"))
}

// FeatureSettings 各項規則目前的設定、預設值與最後修改者，以及編輯畫面需要的道具與成就清單。
func (a *AdminService) FeatureSettings(ctx context.Context) (FeatureSettingsView, error) {
	stored, err := inTx(ctx, a.GameService, func(t *db.Tx) (map[string]models.FeatureSetting, error) {
		if err := featuresettings.Refresh(ctx, t, true); err != nil {
			return nil, err
		}
		return featuresettings.Rows(ctx, t)
	})
	if err != nil {
		return FeatureSettingsView{}, err
	}
	var v FeatureSettingsView
	for _, key := range FeatureKeys {
		k := FeatureKeyView{Key: key, Label: featurecfg.Label(key), Current: featurecfg.Get(key),
			Defaults: featurecfg.Defaults(key), IsDefault: featurecfg.IsDefault(key)}
		if row, ok := stored[key]; ok {
			at, by := row.UpdatedAt, row.UpdatedBy
			k.UpdatedAt, k.UpdatedBy = &at, &by
		}
		v.Keys = append(v.Keys, k)
	}
	for _, code := range balance.ItemOrder {
		it := balance.ItemOf(code)
		v.Items = append(v.Items, FeatureItemView{code, it.Name, it.Price})
	}
	for _, code := range balance.DefenseOrder {
		d := balance.DefenseOf(code)
		v.Defenses = append(v.Defenses, FeatureItemView{code, d.Name, d.Price})
	}
	for _, code := range balance.BuildingOrder {
		b := balance.BuildingOf(code)
		v.Buildings = append(v.Buildings, FeatureItemView{code, b.Name, b.Price})
	}
	for _, code := range pets.PetOrder {
		p := pets.Pets[code]
		v.Pets = append(v.Pets, FeaturePetView{code, p.Name, p.Emoji, strings.ReplaceAll(p.Effect, "{pct}", "X")})
	}
	for _, b := range cosmetics.Badges {
		v.Badges = append(v.Badges, FeatureBadgeView{b.Code, b.Emoji, b.Name, b.How})
	}
	for _, kind := range cosmetics.KindOrder {
		k := FeatureCosmeticKind{Key: kind + "_prices", Label: map[string]string{cosmetics.KindBadge: "📛 名牌",
			cosmetics.KindTheme: "🖼️ 農場主題", cosmetics.KindHat: "🎩 寵物帽子", cosmetics.KindColor: "🎨 寵物顏色"}[kind]}
		for _, it := range cosmetics.Items(kind) {
			how := ""
			if b, ok := cosmetics.FindBadge(it.Code); ok && kind == cosmetics.KindBadge {
				how = b.How
			}
			k.Items = append(k.Items, FeatureBadgeView{it.Code, it.Emoji, it.Name, how})
		}
		v.Cosmetics = append(v.Cosmetics, k)
	}
	categories := map[string]string{}
	for _, c := range achievements.Categories {
		categories[c.Code] = c.Name
	}
	current := achievements.ByCode()
	for _, base := range achievements.BaseAchievements {
		maxTarget := 1_000_000_000_000
		if achievements.PctMetrics[base.Metric] {
			maxTarget = 100
		}
		cur := base
		if c, ok := current[base.Code]; ok {
			cur = c
		}
		m := achievements.Metrics[base.Metric]
		v.Achievements = append(v.Achievements, FeatureAchievementView{
			Code: base.Code, Category: base.Category, CategoryName: categories[base.Category], Emoji: base.Emoji,
			Name: base.Name, Metric: m.Label, Unit: m.Unit, MaxTarget: maxTarget,
			Default: achievements.Editable(base), Current: achievements.Editable(cur),
		})
	}
	v.Limits = FeatureLimits{pets.LevelLimit, specialshop.GreenhouseLevelLimit, checkin.MaxCycleDays, specialshop.TitleMaxLen,
		autofish.MaxBasketLevel}
	meta, err := inTx(ctx, a.GameService, func(t *db.Tx) (featureMeta, error) {
		names, err := catalog.ItemNames(ctx, t)
		if err != nil {
			return featureMeta{}, err
		}
		all, err := crops.ListAll(ctx, t, false)
		return featureMeta{names, all}, err
	})
	if err != nil {
		return FeatureSettingsView{}, err
	}
	nameOf := func(code string) string {
		if crop, ok := strings.CutPrefix(code, "seed_"); ok {
			if n, ok := meta.names[crop]; ok {
				return n + "種子"
			}
		}
		if m, ok := exploration.Materials[code]; ok {
			return m.Name
		}
		if n, ok := meta.names[code]; ok {
			return n
		}
		return code
	}
	for _, code := range exploration.AreaOrder {
		ar := exploration.Areas[code]
		v.Exploration.Areas = append(v.Exploration.Areas, FeatureArea{code, ar.Emoji, ar.NeedsRuins})
	}
	for _, code := range exploration.DropItems() {
		v.Exploration.DropItems = append(v.Exploration.DropItems, FeatureCode{code, nameOf(code)})
	}
	for _, code := range exploration.PoolKinds {
		v.Exploration.PoolKinds = append(v.Exploration.PoolKinds, FeatureCode{code, exploration.RewardTypeLabels[code]})
		v.Exploration.BonusKinds = append(v.Exploration.BonusKinds, FeatureCode{code, exploration.RewardTypeLabels[code]})
	}
	for _, code := range exploration.RewardTypes {
		v.Exploration.RewardTypes = append(v.Exploration.RewardTypes, FeatureCode{code, exploration.RewardTypeLabels[code]})
	}
	v.Mushroom = FeatureMushroomMeta{BedCount: mushroom.BedCount, MaxSawdust: mushroom.MaxSawdust, Default: mushroom.DefaultNutrient}
	for _, code := range mushroom.NutrientOrder {
		n := mushroom.Nutrients[code]
		v.Mushroom.Nutrients = append(v.Mushroom.Nutrients, FeatureNutrient{code, n.Name,
			mushroom.SpeciesName(n.Common), mushroom.SpeciesName(n.Rare)})
	}
	byCode := map[string]models.CropType{}
	for _, c := range meta.crops {
		v.Mushroom.Crops = append(v.Mushroom.Crops, FeatureCrop{c.Code, c.Name, c.Active, mushroom.FallbackNutrient(c.Code)})
		byCode[c.Code] = c
	}
	v.SeedLab.Hybrids = []FeatureHybrid{}
	for _, h := range seedlab.Hybrids {
		a, b, c := byCode[h.A], byCode[h.B], byCode[h.Code]
		v.SeedLab.Hybrids = append(v.SeedLab.Hybrids, FeatureHybrid{h.Code, lookupName(c.Name, h.Code), lookupName(a.Name, h.A),
			lookupName(b.Name, h.B), c.SellPrice, seedlab.HybridPrice(a.SellPrice, b.SellPrice)})
	}
	return v, nil
}

func lookupName(name, code string) string {
	if name == "" {
		return code
	}
	return name
}

func checkFeatureKey(key string) error {
	if !slices.Contains(FeatureKeys, key) {
		return gameerr.NotFoundf("沒有「%s」這項設定。", key)
	}
	return nil
}

// UpdateFeatureSettings 驗證並儲存一項規則設定；回傳正規化後的設定（Python 回傳 {"key", "current"}）。
func (a *AdminService) UpdateFeatureSettings(ctx context.Context, actor, key string, raw featurecfg.Value) (featurecfg.Value, error) {
	if err := checkFeatureKey(key); err != nil {
		return nil, err
	}
	value, err := featurecfg.Validate(key, raw)
	if err != nil {
		return nil, err
	}
	if err := checkTitles(key, value); err != nil {
		return nil, err
	}
	if err := a.transaction(ctx, func(t *db.Tx) error {
		before := featurecfg.Get(key)
		if err := featuresettings.Save(ctx, t, key, value, actor, a.now()); err != nil {
			return err
		}
		return a.audit(ctx, t, actor, "update_feature_settings", "feature_settings", nil,
			map[string]any{"key": key, "before": before, "after": value})
	}); err != nil {
		return nil, err
	}
	featurecfg.SetCurrent(key, value) // 提交後才在本程序生效
	featuresettings.NotifyChanged()   // 其他程序（Redis 設定時）立即重新讀取
	return value, nil
}

// ResetFeatureSettings 還原成程式內的預設值（刪除資料列）；回傳預設值。
func (a *AdminService) ResetFeatureSettings(ctx context.Context, actor, key string) (featurecfg.Value, error) {
	if err := checkFeatureKey(key); err != nil {
		return nil, err
	}
	defaults := featurecfg.Defaults(key)
	if err := checkTitles(key, defaults); err != nil {
		return nil, err
	}
	if err := a.transaction(ctx, func(t *db.Tx) error {
		before := featurecfg.Get(key)
		if err := featuresettings.Remove(ctx, t, key); err != nil {
			return err
		}
		return a.audit(ctx, t, actor, "reset_feature_settings", "feature_settings", nil,
			map[string]any{"key": key, "before": before})
	}); err != nil {
		return nil, err
	}
	featurecfg.SetCurrent(key, nil)
	featuresettings.NotifyChanged()
	return defaults, nil
}

// ---------- 單一玩家：讀取 ----------

// AdminProgress 管理網站「玩家調整」的新功能資料：溫室、寵物、稱號、簽到、成就、圖鑑與本週特賣購買量。
func (a *AdminService) AdminProgress(ctx context.Context, playerID int64) (AdminProgressView, error) {
	return inTx(ctx, a.GameService, func(t *db.Tx) (AdminProgressView, error) {
		var v AdminProgressView
		farm, err := a.farmOf(ctx, t, playerID)
		if err != nil {
			return v, err
		}
		cats, err := codexCategories(ctx, t, farm.ID)
		if err != nil {
			return v, err
		}
		today := a.taipeiToday()
		last, err := lastCheckin(ctx, t, farm.ID)
		if err != nil {
			return v, err
		}
		owned, err := petsrepo.Levels(ctx, t, farm.ID)
		if err != nil {
			return v, err
		}
		start := specialshop.WeekStart(a.now())
		bought, err := weeklyBought(ctx, t, farm.ID, start)
		if err != nil {
			return v, err
		}
		items, err := catalog.ListItems(ctx, t)
		if err != nil {
			return v, err
		}
		v.Greenhouse = AdminGreenhouse{farm.GreenhouseLevel, specialshop.GreenhouseMaxLevel(),
			specialshop.GreenhousePct(farm.GreenhouseLevel)}
		for _, code := range pets.PetOrder {
			p := pets.Pets[code]
			var level *int
			if lv, ok := owned[code]; ok {
				level = &lv
			}
			v.Pets = append(v.Pets, AdminPet{code, p.Name, p.Emoji, level, pets.MaxLevel(code), pets.BonusPct(code, level)})
		}
		ts, err := titlesView(ctx, t, farm)
		if err != nil {
			return v, err
		}
		known := achievements.Titles()
		for _, s := range specialshop.TitleShop() {
			known[s.Title] = true
		}
		v.Titles = AdminTitles{Current: ts.Current, Owned: nonNil(ts.Owned), Known: make([]string, 0, len(known))}
		for title := range known {
			v.Titles.Known = append(v.Titles.Known, title)
		}
		sort.Strings(v.Titles.Known)
		status, err := a.checkinStatus(ctx, t, &farm.ID)
		if err != nil {
			return v, err
		}
		v.Checkin = AdminCheckin{CheckinStatus: status, Today: today}
		if last != nil {
			day, streak := db.TaipeiDate(last.Day), last.Streak
			v.Checkin.LastDay, v.Checkin.LastStreak = &day, &streak
		}
		ach, err := achievementView(ctx, t, farm, cats)
		if err != nil {
			return v, err
		}
		v.Achievements = nonNil(ach.Rows)
		v.QualityNames = QualityNames()
		v.Codex = []AdminCodexCategory{}
		for _, c := range cats {
			ac := AdminCodexCategory{Key: c.Key, Name: c.Name, Editable: slices.Contains(CodexEditable, c.Key),
				Discovered: c.Discovered, Total: c.Total, Entries: make([]AdminCodexEntry, 0, len(c.Entries))}
			for _, e := range c.Entries {
				best := 0
				if e.BestQuality != "" {
					best = max(0, slices.Index(v.QualityNames, e.BestQuality))
				}
				ac.Entries = append(ac.Entries, AdminCodexEntry{e.Code, e.Name, e.Got, e.Quantity, best})
			}
			v.Codex = append(v.Codex, ac)
		}
		v.Weekly = AdminWeekly{WeekStart: start, Purchases: []AdminPurchase{}}
		codes := make([]string, 0, len(bought))
		for code := range bought {
			codes = append(codes, code)
		}
		sort.Strings(codes)
		for _, code := range codes {
			name := code
			if e, ok := items.Map[code]; ok {
				name = e.Name
			}
			v.Weekly.Purchases = append(v.Weekly.Purchases, AdminPurchase{code, name, bought[code]})
		}
		return v, nil
	})
}

// ---------- 單一玩家：調整 ----------

// SetGreenhouseLevel 回傳是否有變更。
func (a *AdminService) SetGreenhouseLevel(ctx context.Context, actor string, playerID int64, level int) (bool, error) {
	level, err := featurecfg.IntValue(level, "溫室等級", 0, specialshop.GreenhouseMaxLevel())
	if err != nil {
		return false, err
	}
	return inTx(ctx, a.GameService, func(t *db.Tx) (bool, error) {
		farm, err := a.lockedFarm(ctx, t, playerID)
		if err != nil {
			return false, err
		}
		before := farm.GreenhouseLevel
		if before == level {
			return false, nil
		}
		farm.GreenhouseLevel = level
		if err := a.saveFarm(ctx, t, farm, db.C("greenhouse_level", level)); err != nil {
			return false, err
		}
		return true, a.adjust(ctx, t, farm, actor, "set_greenhouse_level", fmt.Sprintf("溫室等級 %d → %d", before, level),
			map[string]any{"before": before, "after": level}, rec{})
	})
}

func petLevelText(level *int) string {
	if level == nil {
		return "沒有"
	}
	return fmt.Sprintf("Lv%d", *level)
}

// SetPetLevel 設定寵物等級；level 為 nil 表示移除這隻寵物（不退費）。回傳是否有變更。
func (a *AdminService) SetPetLevel(ctx context.Context, actor string, playerID int64, petCode string, level *int) (bool, error) {
	pet, ok := pets.Pets[petCode]
	if !ok {
		return false, gameerr.NotFoundf("沒有「%s」這種寵物。", petCode)
	}
	if level != nil {
		n, err := featurecfg.IntValue(*level, pet.Name+"等級", 0, pets.MaxLevel(petCode))
		if err != nil {
			return false, err
		}
		level = &n
	}
	return inTx(ctx, a.GameService, func(t *db.Tx) (bool, error) {
		farm, err := a.lockedFarm(ctx, t, playerID)
		if err != nil {
			return false, err
		}
		row, err := petsrepo.Get(ctx, t, farm.ID, petCode)
		if err != nil {
			return false, err
		}
		var before *int
		if row != nil {
			lv := row.Level
			before = &lv
		}
		if (before == nil && level == nil) || (before != nil && level != nil && *before == *level) {
			return false, nil
		}
		switch {
		case level == nil:
			_, err = t.Exec(ctx, "DELETE FROM farm_pets WHERE farm_id = $1 AND pet_code = $2", farm.ID, petCode)
		case row == nil:
			err = db.Insert(ctx, t, models.TableFarmPet, db.C("farm_id", farm.ID), db.C("pet_code", petCode),
				db.C("level", *level), db.C("bought_at", a.now()))
		default:
			_, err = t.Exec(ctx, "UPDATE farm_pets SET level = $3 WHERE farm_id = $1 AND pet_code = $2", farm.ID, petCode, *level)
		}
		if err != nil {
			return false, err
		}
		return true, a.adjust(ctx, t, farm, actor, "set_pet_level",
			fmt.Sprintf("%s %s → %s", pet.Name, petLevelText(before), petLevelText(level)),
			map[string]any{"pet": petCode, "before": before, "after": level}, rec{})
	})
}

func (a *AdminService) GrantTitle(ctx context.Context, actor string, playerID int64, title string) (string, error) {
	title, _, err := featurecfg.TitleValue(title, "稱號", specialshop.TitleMaxLen, true)
	if err != nil {
		return "", err
	}
	return inTx(ctx, a.GameService, func(t *db.Tx) (string, error) {
		farm, err := a.lockedFarm(ctx, t, playerID)
		if err != nil {
			return "", err
		}
		owned, err := ownsTitle(ctx, t, farm.ID, title)
		if err != nil {
			return "", err
		}
		if owned {
			return "", gameerr.New(gameerr.AlreadyExists, "玩家已經擁有稱號「%s」。", title)
		}
		if err := titles.Grant(ctx, t, farm.ID, title, AdminTitleSource, a.now()); err != nil {
			return "", err
		}
		return title, a.adjust(ctx, t, farm, actor, "grant_title", fmt.Sprintf("給予稱號「%s」", title),
			map[string]any{"title": title}, rec{})
	})
}

func (a *AdminService) RevokeTitle(ctx context.Context, actor string, playerID int64, title string) error {
	return a.transaction(ctx, func(t *db.Tx) error {
		farm, err := a.lockedFarm(ctx, t, playerID)
		if err != nil {
			return err
		}
		found, err := db.QueryStruct[models.FarmTitle](ctx, t,
			"SELECT * FROM farm_titles WHERE farm_id = $1 AND title = $2", farm.ID, title)
		if err != nil {
			return err
		}
		if found == nil {
			return gameerr.NotFoundf("玩家沒有稱號「%s」。", title)
		}
		if _, err := t.Exec(ctx, "DELETE FROM farm_titles WHERE farm_id = $1 AND title = $2", farm.ID, title); err != nil {
			return err
		}
		if farm.Title != nil && *farm.Title == title {
			farm.Title = nil
			if err := a.saveFarm(ctx, t, farm, db.C("title", farm.Title)); err != nil {
				return err
			}
		}
		return a.adjust(ctx, t, farm, actor, "revoke_title", fmt.Sprintf("移除稱號「%s」", title),
			map[string]any{"title": title, "source": found.Source}, rec{})
	})
}

// SetActiveTitle 設定玩家目前顯示的稱號（必須已擁有；"" = 不顯示）。回傳是否有變更。
func (a *AdminService) SetActiveTitle(ctx context.Context, actor string, playerID int64, title string) (bool, error) {
	title = strings.TrimSpace(title)
	return inTx(ctx, a.GameService, func(t *db.Tx) (bool, error) {
		farm, err := a.lockedFarm(ctx, t, playerID)
		if err != nil {
			return false, err
		}
		if title != "" {
			ok, err := ownsTitle(ctx, t, farm.ID, title)
			if err != nil {
				return false, err
			}
			if !ok {
				return false, gameerr.NotFoundf("玩家沒有稱號「%s」。", title)
			}
		}
		before := farm.Title
		if deref(before) == title {
			return false, nil
		}
		farm.Title = strPtr(title)
		if err := a.saveFarm(ctx, t, farm, db.C("title", farm.Title)); err != nil {
			return false, err
		}
		show := func(s string) string {
			if s == "" {
				return "無"
			}
			return s
		}
		return true, a.adjust(ctx, t, farm, actor, "set_active_title",
			fmt.Sprintf("顯示稱號「%s」→「%s」", show(deref(before)), show(title)),
			map[string]any{"before": before, "after": farm.Title}, rec{})
	})
}

// SetCheckinStreak 設定目前的連續簽到天數（例如 Bot 停機讓玩家斷簽時補回）。
//
// 最近一次簽到是今天或昨天：直接改那一筆；否則補一筆「昨天」的簽到（不發獎），玩家今天簽到時就會接續。
func (a *AdminService) SetCheckinStreak(ctx context.Context, actor string, playerID int64, streak int) error {
	streak, err := featurecfg.IntValue(streak, "連續天數", 1, MaxStreak)
	if err != nil {
		return err
	}
	return a.transaction(ctx, func(t *db.Tx) error {
		farm, err := a.lockedFarm(ctx, t, playerID)
		if err != nil {
			return err
		}
		today := a.taipeiToday()
		last, err := lastCheckin(ctx, t, farm.ID)
		if err != nil {
			return err
		}
		yesterday := today.AddDate(0, 0, -1)
		var before int
		var where string
		if last != nil && !db.TaipeiDate(last.Day).Before(yesterday) {
			before = last.Streak
			if _, err := t.Exec(ctx, "UPDATE daily_checkins SET streak = $2 WHERE id = $1", last.ID, streak); err != nil {
				return err
			}
			where = "昨天"
			if db.TaipeiDate(last.Day).Equal(today) {
				where = "今天"
			}
		} else {
			if _, err := t.Exec(ctx, "INSERT INTO daily_checkins (farm_id, day, streak, gold, items, created_at) "+
				"VALUES ($1, $2, $3, 0, '{}'::json, $4)", farm.ID, db.DateParam(yesterday), streak, a.now()); err != nil {
				return err
			}
			where = "補登昨天"
		}
		return a.adjust(ctx, t, farm, actor, "set_checkin_streak", fmt.Sprintf("連續簽到 %d → %d 天（%s）", before, streak, where),
			map[string]any{"before": before, "after": streak}, rec{})
	})
}

// SetAchievementClaimed 標記成就為已領取（不發獎）或重設為未領取（玩家可以再領一次獎勵；已給的稱號不會收回）。
// 回傳是否有變更。
func (a *AdminService) SetAchievementClaimed(ctx context.Context, actor string, playerID int64, code string, claimed bool) (bool, error) {
	ach, ok := achievements.ByCode()[code]
	if !ok {
		return false, gameerr.NotFoundf("沒有「%s」這個成就。", code)
	}
	return inTx(ctx, a.GameService, func(t *db.Tx) (bool, error) {
		farm, err := a.lockedFarm(ctx, t, playerID)
		if err != nil {
			return false, err
		}
		has, err := exists(ctx, t, "SELECT 1 FROM farm_achievements WHERE farm_id = $1 AND code = $2", farm.ID, code)
		if err != nil {
			return false, err
		}
		if has == claimed {
			return false, nil
		}
		var text string
		if claimed {
			if _, err := t.Exec(ctx, "INSERT INTO farm_achievements (farm_id, code, gold, items, claimed_at) "+
				"VALUES ($1, $2, 0, '{}'::json, $3)", farm.ID, code, a.now()); err != nil {
				return false, err
			}
			text = fmt.Sprintf("成就「%s」標記為已領取（不發獎）", ach.Name)
		} else {
			if _, err := t.Exec(ctx, "DELETE FROM farm_achievements WHERE farm_id = $1 AND code = $2", farm.ID, code); err != nil {
				return false, err
			}
			text = fmt.Sprintf("成就「%s」重設為未領取", ach.Name)
		}
		return true, a.adjust(ctx, t, farm, actor, "set_achievement_claimed", text,
			map[string]any{"code": code, "claimed": claimed}, rec{})
	})
}

// SetCodexEntry 設定圖鑑的累計數量與最高品質；數量 0 = 改回未取得。魚類圖鑑來自魚簍紀錄，不能在這裡改。回傳是否有變更。
func (a *AdminService) SetCodexEntry(ctx context.Context, actor string, playerID int64, itemCode string,
	quantity, bestQuality int) (bool, error) {
	quantity, err := featurecfg.IntValue(quantity, "累計數量", 0, 1_000_000_000_000)
	if err != nil {
		return false, err
	}
	qualityNames := QualityNames()
	if bestQuality, err = featurecfg.IntValue(bestQuality, "最高品質", 0, len(qualityNames)-1); err != nil {
		return false, err
	}
	return inTx(ctx, a.GameService, func(t *db.Tx) (bool, error) {
		farm, err := a.lockedFarm(ctx, t, playerID)
		if err != nil {
			return false, err
		}
		cats, err := codexCategories(ctx, t, farm.ID)
		if err != nil {
			return false, err
		}
		names := map[string]string{}
		for _, c := range cats {
			if slices.Contains(CodexEditable, c.Key) {
				for _, e := range c.Entries {
					names[e.Code] = e.Name
				}
			}
		}
		name, ok := names[itemCode]
		if !ok {
			return false, gameerr.NotFoundf("「%s」不是可調整的圖鑑項目。", itemCode)
		}
		row, err := db.QueryStruct[models.FarmCodexEntry](ctx, t,
			"SELECT * FROM farm_codex WHERE farm_id = $1 AND item_code = $2", farm.ID, itemCode)
		if err != nil {
			return false, err
		}
		before := []int{0, 0}
		if row != nil {
			before = []int{row.Quantity, row.BestQuality}
		}
		wantBest := 0
		if quantity != 0 {
			wantBest = bestQuality
		}
		if before[0] == quantity && before[1] == wantBest {
			return false, nil
		}
		switch {
		case quantity == 0:
			if row != nil {
				_, err = t.Exec(ctx, "DELETE FROM farm_codex WHERE farm_id = $1 AND item_code = $2", farm.ID, itemCode)
			}
		case row == nil:
			_, err = t.Exec(ctx, "INSERT INTO farm_codex (farm_id, item_code, quantity, best_quality, first_at) "+
				"VALUES ($1, $2, $3, $4, $5)", farm.ID, itemCode, quantity, bestQuality, a.now())
		default:
			_, err = t.Exec(ctx, "UPDATE farm_codex SET quantity = $3, best_quality = $4 WHERE farm_id = $1 "+
				"AND item_code = $2", farm.ID, itemCode, quantity, bestQuality)
		}
		if err != nil {
			return false, err
		}
		after := "未取得"
		if quantity != 0 {
			after = fmt.Sprintf("%d（%s）", quantity, qualityNames[bestQuality])
		}
		return true, a.adjust(ctx, t, farm, actor, "set_codex_entry", fmt.Sprintf("圖鑑 %s → %s", name, after),
			map[string]any{"item_code": itemCode, "before": before, "after": []int{quantity, bestQuality}}, rec{})
	})
}

// ResetWeeklyPurchases 清除玩家本週的每週特賣購買量（可以重新買到限購數量）；回傳清除的項目數。
func (a *AdminService) ResetWeeklyPurchases(ctx context.Context, actor string, playerID int64) (int, error) {
	return inTx(ctx, a.GameService, func(t *db.Tx) (int, error) {
		farm, err := a.lockedFarm(ctx, t, playerID)
		if err != nil {
			return 0, err
		}
		start := specialshop.WeekStart(a.now())
		bought, err := weeklyBought(ctx, t, farm.ID, start)
		if err != nil {
			return 0, err
		}
		if len(bought) == 0 {
			return 0, nil
		}
		if _, err := t.Exec(ctx, "DELETE FROM weekly_shop_purchases WHERE farm_id = $1 AND week_start = $2",
			farm.ID, db.DateParam(start)); err != nil {
			return 0, err
		}
		return len(bought), a.adjust(ctx, t, farm, actor, "reset_weekly_purchases", "重設本週特賣購買量",
			map[string]any{"week_start": start.Format(time.DateOnly), "before": bought}, rec{})
	})
}

type featureMeta struct {
	names map[string]string
	crops []models.CropType
}
