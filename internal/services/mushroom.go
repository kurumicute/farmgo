package services

// 地下菇房（Go 版新增，2026-11-12；規則見 game/mushroom）。
//
// 菇床狀態存在 farm_tools（tool_code = mushroom.ToolCode）的 settings JSON：農場 Lv.4 以上第一次打開菇房時自動建立，
// 不用建造、不需要 Migration。投入木屑與收成都先鎖定農場列，再鎖菇房列，在同一筆交易中扣料、擲骰、發放與寫回狀態，
// 重複點擊或並行請求不會重複收成或重複扣料。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/mushroom"
	petrules "farmgm/internal/game/pets"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/weather"
	"farmgm/internal/repositories/catalog"
	"farmgm/internal/repositories/farms"
	"farmgm/internal/repositories/inventory"
	"farmgm/internal/repositories/items"
)

// MushroomBedView 一個菇床。
type MushroomBedView struct {
	No        int
	StartedAt time.Time
	ReadyAt   time.Time
	Sawdust   int
	Ready     bool
	Progress  float64 // 0..1
	RareText  string  // 稀有菇機率說明
}

// MushroomNutrientView 一種養分（依 mushroom.NutrientOrder）。
type MushroomNutrientView struct {
	Code, Name           string
	Plots, Pct           int
	Common, Rare         string // 菇類代碼
	CommonName, RareName string
}

// MushroomCellarView 地下菇房畫面。Unlocked 為 false 時只有 Level、UnlockLevel 有意義。
type MushroomCellarView struct {
	Unlocked    bool
	Level       int
	UnlockLevel int
	Beds        []MushroomBedView
	Nutrients   []MushroomNutrientView // 只列出目前有的養分
	Planted     int                    // 上方農田有作物的格數
	Remembered  bool                   // 農田空著，用的是自動收割機剛收走的作物（2026-12-22）
	SporePct    int                    // 上方農田的菌絲作物提供的稀有菇機率加成（百分點，2026-12-09）
	SachetPct   int                    // 幸運香包的稀有菇機率加成（百分點，2026-12-22 起顯示）
	DrizzlePct  int                    // 天氣奇遇・連綿細雨的稀有菇機率加成（百分點）
	Sawdust     int                    // 持有的木屑
	ReadyCount  int
	NextReadyAt *time.Time
	// CropNames 各養分目前對應的作物名稱（依 mushroom.NutrientOrder；管理網站可調整）
	CropNames map[string][]string
	// Hourglasses 持有的加速沙漏（2026-11-15）
	Hourglasses int
	Now         time.Time // 讀取的時間（面板計算剩餘時間用）
}

// cellarTool 讀取菇房列（直接查詢，不用 ListTools 的讀取快取，建立後同一筆交易內也讀得到）。
func cellarTool(ctx context.Context, t *db.Tx, farmID int64, forUpdate bool) (*models.FarmTool, error) {
	return settingsTool(ctx, t, farmID, mushroom.ToolCode, forUpdate)
}

func mushroomLocked(farm *models.Farm) error {
	return gameerr.Validationf("地下菇房在農場 Lv.%d 開放（目前 Lv.%d）。", mushroom.Unlock(), farm.Level)
}

// lockedCellar 已鎖定農場後取得（必要時建立）菇房列並鎖定，回傳菇床。
func (r *RanchService) lockedCellar(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) (*models.FarmTool, []mushroom.Bed, error) {
	if farm.Level < mushroom.Unlock() {
		return nil, nil, mushroomLocked(farm)
	}
	tool, err := cellarTool(ctx, t, farm.ID, true)
	if err != nil {
		return nil, nil, err
	}
	if tool == nil {
		beds := mushroom.NewBeds(now)
		if tool, err = items.AddTool(ctx, t, farm.ID, mushroom.ToolCode, now); err != nil {
			return nil, nil, err
		}
		return tool, beds, saveBeds(ctx, t, tool, beds)
	}
	beds, _ := mushroom.ParseBeds(tool.Settings, now)
	return tool, beds, nil
}

func saveBeds(ctx context.Context, t *db.Tx, tool *models.FarmTool, beds []mushroom.Bed) error {
	settings := mushroom.EncodeBeds(beds)
	if v, ok := tool.Settings[cellarLastCropsKey]; ok {
		settings[cellarLastCropsKey] = v
	}
	_, err := db.UpdateByID(ctx, t, models.TableFarmTool, tool.ID, db.C("settings", settings))
	return err
}

// cellarLastCropsKey 菇房 settings：自動收割機最近一次收成前農田上的作物（2026-12-22）。自動收割機一開面板就把農田收空，
// 沒有這個記錄時，菇床只剩基本的穀物養分，種蔬菜、水果就換不到對應的菇。農田空著時才用；菇床全部收成後清掉。
const cellarLastCropsKey = "last_crops"

// rememberCrops 自動收割機收成前記下農田上的作物；還沒有菇房時不做任何事。
func rememberCrops(ctx context.Context, t *db.Tx, farm *models.Farm, planted []string) error {
	if farm.Level < mushroom.Unlock() || len(planted) == 0 {
		return nil
	}
	tool, err := cellarTool(ctx, t, farm.ID, true)
	if err != nil || tool == nil {
		return err
	}
	list := make([]any, len(planted))
	for i, code := range planted {
		list[i] = code
	}
	return saveToolSettings(ctx, t, tool, func(m map[string]any) { m[cellarLastCropsKey] = list })
}

// cellarCrops 決定菇種的作物：上方農田現在種的；農田空著時用自動收割機剛收走的（remembered = true）。
func cellarCrops(ctx context.Context, t *db.Tx, farmID int64, settings map[string]any) (list []string, remembered bool, err error) {
	if list, err = plantedCrops(ctx, t, farmID); err != nil || len(list) > 0 {
		return list, false, err
	}
	raw, _ := settings[cellarLastCropsKey].([]any)
	for _, v := range raw {
		if code, ok := v.(string); ok {
			list = append(list, code)
		}
	}
	return list, len(list) > 0, nil
}

// plantedCrops 上方農田有作物的格數對應的作物代碼（每格一個）。
func plantedCrops(ctx context.Context, t *db.Tx, farmID int64) ([]string, error) {
	plots, err := farms.ListPlots(ctx, t, farmID, false)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range plots {
		if p.Crop != nil {
			out = append(out, p.Crop.Code)
		}
	}
	return out, nil
}

// MushroomCellar 地下菇房畫面。Lv.4 以上第一次打開時建立菇房（4 個菇床同時開始生長）。
func (r *RanchService) MushroomCellar(ctx context.Context, playerID int64) (MushroomCellarView, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (MushroomCellarView, error) {
		farm, err := r.farmOf(ctx, t, playerID)
		if err != nil {
			return MushroomCellarView{}, err
		}
		v := MushroomCellarView{Level: farm.Level, UnlockLevel: mushroom.Unlock()}
		if farm.Level < mushroom.Unlock() {
			return v, nil
		}
		now := r.now()
		tool, err := cellarTool(ctx, t, farm.ID, false)
		if err != nil {
			return v, err
		}
		var beds []mushroom.Bed
		if tool == nil { // 第一次打開：鎖農場後建立（並行打開時只會建立一次）
			locked, err := r.lockedFarm(ctx, t, playerID)
			if err != nil {
				return v, err
			}
			if _, beds, err = r.lockedCellar(ctx, t, locked, now); err != nil {
				return v, err
			}
		} else {
			beds, _ = mushroom.ParseBeds(tool.Settings, now)
		}
		v.Unlocked, v.Now = true, now
		if v.Hourglasses, err = inventory.GetQuantity(ctx, t, farm.ID, balance.ItemHourglass, "normal", "none"); err != nil {
			return v, err
		}
		for i, b := range beds {
			bv := MushroomBedView{No: i + 1, StartedAt: b.StartedAt, ReadyAt: b.ReadyAt(), Sawdust: b.Sawdust,
				Ready: b.Ready(now), Progress: b.Progress(now)}
			if bv.Ready {
				v.ReadyCount++
			} else if v.NextReadyAt == nil || bv.ReadyAt.Before(*v.NextReadyAt) {
				at := bv.ReadyAt
				v.NextReadyAt = &at
			}
			v.Beds = append(v.Beds, bv)
		}
		crops, remembered, err := cellarCrops(ctx, t, farm.ID, toolSettings(tool))
		if err != nil {
			return v, err
		}
		v.Planted, v.Remembered = len(crops), remembered
		if all, err := catalog.ItemNames(ctx, t); err == nil {
			v.CropNames = map[string][]string{}
			for code, list := range mushroom.Current().NutrientCrops {
				for _, c := range list {
					name := c
					if n, ok := all[c]; ok {
						name = n
					}
					v.CropNames[code] = append(v.CropNames[code], name)
				}
			}
		}
		mix := mushroom.Mix(crops)
		if v.SachetPct, v.DrizzlePct, v.SporePct, err = r.cellarRareBonus(ctx, t, farm.ID, crops, now); err != nil {
			return v, err
		}
		for i := range v.Beds {
			v.Beds[i].RareText = mushroom.RareChanceText(v.Beds[i].Sawdust, v.RareBonus())
		}
		pct := mushroom.MixPct(mix)
		for _, code := range mushroom.NutrientOrder {
			if mix[code] == 0 {
				continue
			}
			n := mushroom.Nutrients[code]
			v.Nutrients = append(v.Nutrients, MushroomNutrientView{code, n.Name, mix[code], pct[code], n.Common, n.Rare,
				mushroom.SpeciesName(n.Common), mushroom.SpeciesName(n.Rare)})
		}
		if v.Sawdust, err = inventory.GetQuantity(ctx, t, farm.ID, exploration.Sawdust, "normal", "none"); err != nil {
			return v, err
		}
		return v, nil
	})
}

// RareBonus 木屑以外的稀有菇機率加成合計（百分點）。
func (v MushroomCellarView) RareBonus() int { return v.SachetPct + v.DrizzlePct + v.SporePct }

// cellarRareBonus 木屑以外的稀有菇機率加成（百分點）：幸運香包、天氣奇遇・連綿細雨、上方農田的菌絲作物（畫面與收成共用）。
func (r *RanchService) cellarRareBonus(ctx context.Context, t *db.Tx, farmID int64, crops []string, now time.Time) (sachet, drizzle, spore int, err error) {
	on, err := r.boostActive(ctx, t, farmID, balance.ItemLuckySachet, now)
	if err != nil {
		return 0, 0, 0, err
	}
	if on {
		sachet = balance.SachetRarePct
	}
	if weather.HasLuck(now, weather.LuckDrizzle) {
		drizzle = weather.DrizzleRarePct
	}
	return sachet, drizzle, mushroom.SporeBonus(crops), nil // 菌絲麥（種子實驗室，2026-12-09）
}

// AddSawdust 在菇床投入木屑。bedNo = 0 表示依序把每個菇床補到上限（木屑不夠時能補多少補多少）。
func (r *RanchService) AddSawdust(ctx context.Context, playerID int64, bedNo, quantity int) (ActionResult, error) {
	if bedNo < 0 || bedNo > mushroom.BedCount {
		return ActionResult{}, gameerr.Validationf("菇床編號必須是 1–%d。", mushroom.BedCount)
	}
	if bedNo > 0 && (quantity <= 0 || quantity > mushroom.MaxSawdust) {
		return ActionResult{}, gameerr.Validationf("木屑數量必須是 1–%d。", mushroom.MaxSawdust)
	}
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		now := r.now()
		tool, beds, err := r.lockedCellar(ctx, t, farm, now)
		if err != nil {
			return ActionResult{}, err
		}
		msg, total, err := r.addSawdust(ctx, t, farm, tool, beds, bedNo, quantity)
		if err != nil {
			return ActionResult{}, err
		}
		return result(msg, farm.Gold, 0, exploration.Sawdust, total), nil
	})
}

// addSawdust 已鎖定農場與菇房後投入木屑（bedNo = 0：依序把每個菇床補到上限）。回傳訊息與投入的數量。
func (r *RanchService) addSawdust(ctx context.Context, t *db.Tx, farm *models.Farm, tool *models.FarmTool, beds []mushroom.Bed,
	bedNo, quantity int) (string, int, error) {
	have, err := inventory.GetQuantity(ctx, t, farm.ID, exploration.Sawdust, "normal", "none")
	if err != nil {
		return "", 0, err
	}
	add := make([]int, len(beds))
	total := 0
	if bedNo > 0 {
		b := beds[bedNo-1]
		if b.Sawdust+quantity > mushroom.MaxSawdust {
			return "", 0, gameerr.Validationf("菇床 #%d 這一批已投入 %d 個木屑，最多 %d 個。", bedNo, b.Sawdust, mushroom.MaxSawdust)
		}
		add[bedNo-1], total = quantity, quantity
	} else {
		left := have
		for i, b := range beds {
			n := min(left, mushroom.MaxSawdust-b.Sawdust)
			add[i] = n
			left -= n
			total += n
		}
		if total == 0 && have > 0 {
			return "", 0, gameerr.Validationf("每個菇床這一批都已投入 %d 個木屑了。", mushroom.MaxSawdust)
		}
	}
	if have < total || total == 0 {
		need := max(total, 1)
		return "", 0, gameerr.New(gameerr.InsufficientItems,
			"木屑不足：需要 %d 個、只有 %d 個。木屑可以在每次探險取得（古老森林最多）。", need, have)
	}
	ok, err := inventory.Remove(ctx, t, farm.ID, exploration.Sawdust, total, "normal", "none")
	if err != nil {
		return "", 0, err
	}
	if !ok {
		return "", 0, gameerr.New(gameerr.InsufficientItems, "木屑不足。")
	}
	var parts []string
	for i := range beds {
		if add[i] == 0 {
			continue
		}
		beds[i].Sawdust += add[i]
		parts = append(parts, txf(ctx, "#%d +%d（%d/%d）", i+1, add[i], beds[i].Sawdust, mushroom.MaxSawdust))
	}
	if err := saveBeds(ctx, t, tool, beds); err != nil {
		return "", 0, err
	}
	text := txt(ctx, "地下菇房投入木屑：") + strings.Join(parts, txt(ctx, "、"))
	if err := r.record(ctx, t, farm, rules.EvCraftStart, truncRunes(text, 200),
		rec{ItemCode: exploration.Sawdust, Quantity: total}); err != nil {
		return "", 0, err
	}
	msg := txf(ctx, "%s，共 %d 個木屑。", text, total)
	if bedNo == 0 {
		short := 0
		for _, b := range beds {
			short += mushroom.MaxSawdust - b.Sawdust
		}
		if short > 0 { // 「全部補滿」時木屑不夠：依序補，先把前面的菇床補滿（投滿才有保底稀有菇）
			msg += txf(ctx, "木屑用完了，其餘菇床還差 %d 個（全部補滿共需 %d 個）。", short, short+total)
		}
	}
	return msg, total, nil
}

// HarvestMushrooms 收成所有長好的菇床：依上方農田目前的作物與投入的木屑擲骰，菇類放進倉庫，菇床立即開始下一批（木屑歸零）。
// 倉庫放不下全部時，依菇床編號收成放得下的部分；一個都放不下時不收成。
func (r *RanchService) HarvestMushrooms(ctx context.Context, playerID int64) (ActionResult, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		now := r.now()
		tool, beds, err := r.lockedCellar(ctx, t, farm, now)
		if err != nil {
			return ActionResult{}, err
		}
		msg, total, err := r.harvestMushrooms(ctx, t, farm, tool, beds, now)
		if err != nil {
			return ActionResult{}, err
		}
		return result(msg, farm.Gold, 0, "", total), nil
	})
}

// harvestMushrooms 已鎖定農場與菇房後收成所有長好的菇床；沒有長好的菇床時回傳 Validation 錯誤。回傳訊息與收成的朵數。
func (r *RanchService) harvestMushrooms(ctx context.Context, t *db.Tx, farm *models.Farm, tool *models.FarmTool, beds []mushroom.Bed,
	now time.Time) (string, int, error) {
	var ready []int
	var next *time.Time
	for i, b := range beds {
		if b.Ready(now) {
			ready = append(ready, i)
		} else if at := b.ReadyAt(); next == nil || at.Before(*next) {
			next = &at
		}
	}
	if len(ready) == 0 {
		return "", 0, gameerr.Validationf("菇床還沒長好，還需要 %s。",
			rules.FormatDuration(rules.RemainingSeconds(next, now)))
	}
	// 兔子（2026-11-18）：每個菇床收成數量 +X%（小數部分依機率多 1 朵）
	rabbit, err := r.petPct(ctx, t, farm.ID, petrules.Rabbit)
	if err != nil {
		return "", 0, err
	}
	// 天氣奇遇・連綿細雨（2026-11-20）：每床多收（稀有機率見 cellarRareBonus）
	drizzle := weather.HasLuck(now, weather.LuckDrizzle)
	yields := make([]int, len(ready))
	for k := range ready {
		yields[k] = mushroom.Yield() + petrules.BonusQuantity(mushroom.Yield(), rabbit, r.PetRng())
		if drizzle {
			yields[k] += weather.DrizzleExtraYield
		}
	}
	// 倉庫空間：能收幾個菇床就收幾個
	fit, need := 0, 0
	var spaceErr error
	for fit < len(ready) {
		if err := r.ensureSpace(ctx, t, farm, need+yields[fit]); err != nil {
			spaceErr = err
			break
		}
		need += yields[fit]
		fit++
	}
	if fit == 0 {
		if gameerr.Is(spaceErr, gameerr.WarehouseFull) {
			return "", 0, gameerr.New(gameerr.WarehouseFull, "%s菇會留在菇床上，清出空間後再收成。", spaceErr.Error())
		}
		return "", 0, spaceErr
	}
	crops, _, err := cellarCrops(ctx, t, farm.ID, tool.Settings)
	if err != nil {
		return "", 0, err
	}
	mix := mushroom.Mix(crops)
	sachetPct, drizzlePct, sporePct, err := r.cellarRareBonus(ctx, t, farm.ID, crops, now)
	if err != nil {
		return "", 0, err
	}
	extraRare := sachetPct + drizzlePct + sporePct
	got := map[string]int{}
	rare := 0
	for k, i := range ready[:fit] {
		for _, code := range mushroom.RollWith(mix, beds[i].Sawdust, yields[k], extraRare, r.MushroomRng) {
			got[code]++
			if mushroom.SpeciesMap[code].Rare {
				rare++
			}
		}
		beds[i] = mushroom.Bed{StartedAt: now} // 立即開始下一批，木屑歸零
	}
	if fit == len(ready) {
		delete(tool.Settings, cellarLastCropsKey)
	}
	if err := saveBeds(ctx, t, tool, beds); err != nil {
		return "", 0, err
	}
	var parts []string
	total := 0
	for _, code := range mushroom.SpeciesOrder {
		n := got[code]
		if n == 0 {
			continue
		}
		if err := inventory.Add(ctx, t, farm.ID, code, n, "normal", "none"); err != nil {
			return "", 0, err
		}
		// 每種菇各一筆交易紀錄（craft_collect 會登記圖鑑）
		if err := r.record(ctx, t, farm, rules.EvCraftCollect, fmt.Sprintf("地下菇房收成 %d 個%s", n, mushroom.SpeciesName(code)),
			rec{ItemCode: code, Quantity: n}); err != nil {
			return "", 0, err
		}
		parts = append(parts, fmt.Sprintf("%s ×%d", mushroom.SpeciesName(code), n))
		total += n
	}
	msg := txf(ctx, "🍄 收成 %d 個菇床：%s", fit, strings.Join(parts, txt(ctx, "、")))
	if rare > 0 {
		msg += txf(ctx, "（✨ 稀有菇 %d 朵）", rare)
	}
	if drizzle {
		msg += txf(ctx, "（🌧️ 連綿細雨：每床 +%d 朵、稀有 +%d%%）", weather.DrizzleExtraYield, weather.DrizzleRarePct)
	}
	msg += txt(ctx, "。菇床已開始長下一批。")
	if fit < len(ready) {
		msg += txf(ctx, "倉庫空間不足，還有 %d 個菇床沒收成。", len(ready)-fit)
	}
	return msg, total, nil
}
