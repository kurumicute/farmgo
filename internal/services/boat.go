package services

// 漁船與釣點（Go 版新增，2026-12-21，規則見 game/boat，設計見「釣魚深化_流程圖.md」）。
// 漁船狀態存在 farm_tools（boat.ToolCode）的 settings；造船材料放素材背包；交易紀錄沿用 buy_item（不需要新的類型）。

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/autofish"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/weather"
	"farmgm/internal/numfmt"
	fishrepo "farmgm/internal/repositories/fishing"
	"farmgm/internal/repositories/inventory"
	"farmgm/internal/repositories/items"
)

// BoatLevelInfo 漁船某一級的資訊（漁船頁的升級清單）。
type BoatLevelInfo struct {
	Level         int
	Label         string
	Price         int
	FarmLevel     int
	MaterialLabel string // "" = 不用材料
	MaterialQty   int
	Unlocks       string
	Owned         bool
}

// BoatSpot 可以切換的釣點（小溪、海岸；外海、深海要出航）。
type BoatSpot struct {
	Spot     int
	Label    string
	Unlocked bool
	Current  bool
}

// BoatView 漁船頁。
type BoatView struct {
	Level        int
	Label        string
	Spot         int
	SpotLabel    string
	Streak       int // 目前的連竿
	StreakPct    int
	FarmLevel    int
	Gold         int
	Levels       []BoatLevelInfo
	Spots        []BoatSpot
	Next         *BoatLevelInfo // 下一級（已經最高級時為 nil）
	MaterialHave int            // 下一級要的造船材料目前有幾個
	Ready        bool           // 現在可以升級
	Reason       string         // 不能升級的原因
	// 船上道具（第 3 批）
	Items      []BoatItemView
	Active     BoatItemsState
	TimedSlots int     // 集魚燈、冰鮮箱同時可以開幾個
	HoldLevel  int     // 📦 共用魚艙等級（組隊出航；2026-12-22 從釣具商店搬到漁船頁）
	Ship       int     // 現在搭的船的等級（組隊時可能是船長的船，比自己的高）
	Sea        SeaShop // 出航中：🧭 航海船商（道具的 Price 是岸上的原價，2026-12-26）
	Missed     string  // 🏝️ 沒上船的說明（用道具前看得到；沒有時是 ""）
	KeelLeft   int     // 🌠 今天還能撿幾個星海龍骨（2026-12-28）
}

// boatUnlocks 各級漁船解鎖的功能（說明文字）。
var boatUnlocks = []string{
	"🌊 可以去海岸釣魚（27 種海魚）、🔥 連竿、⭐ 品相",
	"上鉤等待縮短",
	"⛵ 可以出航到外海",
	"售價加成",
	"🌀 可以出航到深海",
	"🌠 可以出航到傳說海域（每天 1 次，最多 4 人）",
}

func boatUnlockText(level int) string {
	text := boatUnlocks[level-1]
	c := boat.Current()
	switch level {
	case boat.LevelSpeedboat:
		text = fmt.Sprintf("上鉤等待 −%d%%（海岸以上）", c.SpeedPct)
	case boat.LevelOffshore:
		text = fmt.Sprintf("⛵ 可以出航到外海；船上有 🧭 航海船商，出航中可以買魚餌、道具（貴 %d%%）", c.MerchantPct)
	case boat.LevelColdStore:
		text = fmt.Sprintf("❄️ 海岸以上的魚售價 +%d%%", c.ColdPct)
	case boat.LevelLegend:
		text = fmt.Sprintf("🌠 可以出航到傳說海域（每天 1 次，最多 %d 人）", boat.MaxCrew(fishing.SpotLegend))
	}
	return text
}

// BoatLevelInfos 各級漁船的條件與功能；owned 是目前的漁船等級（面板與測試共用）。
func BoatLevelInfos(owned int) []BoatLevelInfo {
	var out []BoatLevelInfo
	for lv := 1; lv <= boat.MaxLevel; lv++ {
		info := BoatLevelInfo{Level: lv, Label: boat.Label(lv), Price: boat.Price(lv), FarmLevel: boat.FarmLevel(lv),
			Unlocks: boatUnlockText(lv), Owned: owned >= lv}
		if code, qty := boat.Material(lv); qty > 0 {
			info.MaterialLabel, info.MaterialQty = boat.MaterialLabel(code), qty
		}
		out = append(out, info)
	}
	return out
}

// lockedBoat 鎖定並讀出漁船狀態（farm 必須已鎖定）。
func lockedBoat(ctx context.Context, t *db.Tx, farmID int64) (*models.FarmTool, boat.State, error) {
	tool, err := settingsTool(ctx, t, farmID, boat.ToolCode, true)
	if err != nil {
		return nil, boat.State{}, err
	}
	return tool, boat.Parse(toolSettings(tool)), nil
}

func saveBoat(ctx context.Context, t *db.Tx, farmID int64, tool *models.FarmTool, st boat.State, now time.Time) error {
	return saveSettingsTool(ctx, t, farmID, tool, boat.ToolCode, st.Encode(), now)
}

func boatView(ctx context.Context, t *db.Tx, farm *models.Farm, st boat.State, now time.Time) (BoatView, error) {
	v := BoatView{Level: st.Level, Label: boat.Label(st.Level), Spot: st.Spot, SpotLabel: fishing.SpotLabel(st.Spot),
		Streak: st.StreakNow(now), FarmLevel: farm.Level, Gold: farm.Gold, HoldLevel: st.HoldLevel, Sea: seaShopOf(st, now), Ship: st.ShipLevelNow(now),
		KeelLeft: st.KeelLeft(now)}
	v.StreakPct = boat.StreakBonusPct(v.Streak)
	v.Levels = BoatLevelInfos(st.Level)
	for _, spot := range []int{fishing.SpotCreek, fishing.SpotCoast} {
		v.Spots = append(v.Spots, BoatSpot{Spot: spot, Label: fishing.SpotLabel(spot), Unlocked: boat.SpotUnlocked(st.Level, spot),
			Current: st.Spot == spot})
	}
	have, err := itemQuantities(ctx, t, farm.ID)
	if err != nil {
		return v, err
	}
	v.Items, v.Active, v.TimedSlots = BoatItemViews(ctx, st, have, now), boatItemsState(st, have[boat.ItemClip], now), boat.TimedSlots(st.Level)
	if p := perksOf(farm); noNeedMaster(p) { // 真正的釣魚大師：師傅支援寫明用不到，不能買、不能用
		for i := range v.Items {
			if x := &v.Items[i]; x.Code == boat.ItemMaster {
				x.Usable, x.NoNeed, x.Desc = false, true, txt(ctx, "你已經是真正的釣魚大師，用不到了")
			}
		}
	}
	if st.Level < boat.MaxLevel {
		next := v.Levels[st.Level]
		v.Next = &next
		have := 0
		if code, qty := boat.Material(next.Level); qty > 0 {
			var err error
			if have, err = inventory.GetQuantity(ctx, t, farm.ID, code, "normal", "none"); err != nil {
				return v, err
			}
		}
		v.MaterialHave = have
		if err := boat.UpgradeError(st.Level, farm.Level, farm.Gold, have); err != nil {
			v.Reason = err.Error()
		} else {
			v.Ready = true
		}
	}
	return v, nil
}

// FishingBoat 漁船頁（只讀）。
func (f *FishingService) FishingBoat(ctx context.Context, playerID int64) (BoatView, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (BoatView, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return BoatView{}, err
		}
		tool, err := settingsTool(ctx, t, farm.ID, boat.ToolCode, false)
		if err != nil {
			return BoatView{}, err
		}
		st, now := boat.Parse(toolSettings(tool)), f.now()
		v, err := boatView(ctx, t, farm, st, now)
		if err != nil || st.Level < boat.LevelCoast || st.OnTrip(now) {
			return v, err
		}
		seat, err := partySeat(ctx, t, farm.ID, now)
		v.Missed = missedNote(ctx, seat)
		return v, err
	})
}

// UpgradeBoat 買漁船（0 → 1 級）或升一級：扣金幣與造船材料。
func (f *FishingService) UpgradeBoat(ctx context.Context, playerID int64) (ActionResult, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		next := st.Level + 1
		code, qty := boat.Material(next)
		have := 0
		if qty > 0 {
			if have, err = inventory.GetQuantity(ctx, t, farm.ID, code, "normal", "none"); err != nil {
				return ActionResult{}, err
			}
		}
		if err := boat.UpgradeError(st.Level, farm.Level, farm.Gold, have); err != nil {
			return ActionResult{}, err
		}
		price := boat.Price(next)
		if qty > 0 {
			ok, err := inventory.Remove(ctx, t, farm.ID, code, qty, "normal", "none")
			if err != nil {
				return ActionResult{}, err
			}
			if !ok {
				return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "%s不夠。", boat.MaterialLabel(code))
			}
		}
		now := f.now()
		farm.Gold -= price
		if err := f.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		desc := fmt.Sprintf("漁船升到 Lv.%d %s，金幣 -%d", next, boat.Names[next-1], price)
		if qty > 0 {
			desc += fmt.Sprintf("、%s -%d", boat.MaterialLabel(code), qty)
		}
		if err := f.record(ctx, t, farm, rules.EvBuyItem, desc, rec{ItemCode: boat.ToolCode, Quantity: 1, GoldDelta: -price}); err != nil {
			return ActionResult{}, err
		}
		st.Level = next
		if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "%s 到手了（花費 %s 金幣）！%s。", boat.Label(next), numfmt.Comma(price), boatUnlockText(next))
		switch { // 🆕 新手逐步開放（第 9 批）
		case boat.NoviceEnabled && next == boat.LevelCoast:
			msg += "\n" + txt(ctx, "🆕 解鎖了：🎯 釣法（浮釣、底釣、路亞）、🌊 潮汐、📜 每天 3 個漁會委託。到「📜 委託」看阿海的教學委託！")
		case boat.NoviceEnabled && next == boat.LevelOffshore:
			msg += "\n" + txt(ctx, "🆕 解鎖了：⛵ 出航。完成第一次出航，阿海會送你 1 個 🍾 漂流瓶！")
		}
		if next == boat.LevelCoast {
			msg += txt(ctx, "\n在釣魚中心的釣點選單切換到「🌊 海岸」就可以開始釣海魚。")
		}
		return result(msg, farm.Gold, -price, "", 0), nil
	})
}

// SetFishingSpot 切換釣點（小溪、海岸）。釣魚中不能切換；切換後連竿歸零。
func (f *FishingService) SetFishingSpot(ctx context.Context, playerID int64, spot int) (ActionResult, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if spot != fishing.SpotCreek && spot != fishing.SpotCoast {
			return ActionResult{}, gameerr.Validationf("外海、深海、傳說海域要出航才能去。")
		}
		now := f.now()
		if err := f.ensureNotFishing(ctx, t, farm, now); err != nil {
			return ActionResult{}, err
		}
		tool, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		if st.OnTrip(now) {
			return ActionResult{}, gameerr.Validationf("出航中不能換釣點，從%s回來後再換。", fishing.SpotLabel(st.TripSpot))
		}
		if !boat.SpotUnlocked(st.Level, spot) {
			return ActionResult{}, gameerr.Validationf("要先買漁船 %s（農場 Lv.%d）才能去%s。", boat.Label(boat.LevelCoast),
				boat.FarmLevel(boat.LevelCoast), fishing.SpotLabel(spot))
		}
		if st.Spot == spot {
			return result(txf(ctx, "你已經在%s了。", fishing.SpotLabel(spot)), farm.Gold, 0, "", 0), nil
		}
		st.Spot, st.Streak = spot, 0
		if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "已切換到%s。", fishing.SpotLabel(spot)), farm.Gold, 0, "", 0), nil
	})
}

// SetFishingMethod 切換釣法（第 7 批）：浮釣、底釣、路亞，下一竿開始生效（釣魚中也可以換）。
func (f *FishingService) SetFishingMethod(ctx context.Context, playerID int64, method string) (ActionResult, error) {
	if !slices.Contains(fishing.Methods, method) {
		return ActionResult{}, gameerr.Validationf("沒有這種釣法。")
	}
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		now := f.now()
		tool, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		if boat.NoviceEnabled && st.ShipLevelNow(now) < boat.LevelCoast { // 新手逐步開放（第 9 批）；搭別人的船出航時也可以換
			return ActionResult{}, gameerr.Validationf("買了 🚤 漁船之後才能換釣法。")
		}
		st.Method = method
		if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "釣法換成%s，下一竿開始生效。", fishing.MethodLabel(method, st.SpotAt(now))), farm.Gold, 0, "", 0), nil
	})
}

// ---------- 拋竿與釣到魚（呼叫端都已鎖定農場列） ----------

// boatInfo 拋竿時記在這一竿 state 的漁船資訊（舊的 Session 沒有：小溪、0 級、連竿 0）。
type boatInfo struct {
	Spot    int   `json:"spot"`
	Level   int   `json:"boat_level"`
	Streak  int   `json:"streak"`
	IcePct  int   `json:"ice_pct,omitempty"` // 🧊 冰鮮箱（第 3 批；漁市大盤商也加在這裡）
	Trident bool  `json:"trident,omitempty"` // 🪝 三叉鉤
	Rainbow bool  `json:"rainbow,omitempty"` // 🌈 彩虹（隨機事件）：品相 ⭐⭐⭐
	Dare    int   `json:"dare,omitempty"`    // 🧓 老漁夫的挑戰：這一竿釣出 ⭐⭐⭐ 的獎金（2026-12-28）
	Party   int64 `json:"party,omitempty"`   // 組隊出航：魚進哪一隊的魚艙（0 = 自己的魚簍，2026-12-22）
	Master  bool  `json:"master,omitempty"`  // 🧑‍🏫 釣魚師傅支援（引魚全錯、換成別條魚時要再算一次脫鉤機率，2026-12-28）
}

// landedFish 剛釣到、已經寫進魚簍的魚（隨機事件用）。
type landedFish struct {
	ID  int64
	Row *models.FishingSession
}

func withBoatInfo(raw json.RawMessage, b boatInfo) (json.RawMessage, error) {
	m, err := rawObject(raw)
	if err != nil {
		return nil, err
	}
	extra, _ := json.Marshal(b)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(extra, &fields); err != nil {
		return nil, err
	}
	for k, v := range fields {
		m[k] = v
	}
	return json.Marshal(m)
}

func readBoatInfo(raw json.RawMessage) boatInfo {
	var b boatInfo
	_ = json.Unmarshal(raw, &b)
	return b
}

// castStreak 這一竿開始時的連竿：換了釣點（出航、回航）、或上一次釣魚失敗（脫鉤、斷線、嚇跑魚、收竿放棄）就歸零。
// 沒有人操作而逾時的（關掉視窗、Bot 重啟；state 的 unattended）不算失敗：連竿不加也不減（2026-12-24 使用者要求）。
// 閒置的時間限制由設定 streak_idle 決定，預設 0 = 不限。
func castStreak(ctx context.Context, t *db.Tx, farmID int64, st boat.State, spot int, now time.Time) (int, error) {
	streak := st.StreakNow(now)
	if streak == 0 || spot == fishing.SpotCreek || st.StreakSpot != spot {
		return 0, nil
	}
	kept, found, err := db.QueryValue[bool](ctx, t, `SELECT status = 'landed' OR COALESCE(state->>'unattended', '') = 'true'
		FROM fishing_sessions WHERE farm_id = $1 AND ended_at IS NOT NULL ORDER BY id DESC LIMIT 1`, farmID)
	if err != nil {
		return 0, err
	}
	if !found || !kept {
		return 0, nil
	}
	return streak, nil
}

// maxBiteSpeedPct 上鉤加速的合計上限（%）。
const maxBiteSpeedPct = 80

// withBiteSpeed 漁船的上鉤加速：和魚餌、學院的上鉤速度相加（最多 maxBiteSpeedPct）。
func withBiteSpeed(effects fishing.Effects, pct int) fishing.Effects {
	if pct == 0 {
		return effects
	}
	out := maps.Clone(effects)
	if out == nil {
		out = fishing.Effects{}
	}
	out["bite_speed_pct"] = min(maxBiteSpeedPct, out["bite_speed_pct"]+pct)
	return out
}

// biteCapped 不靠大鍋菜，下一竿的上鉤加速是不是已經到上限（大鍋菜頁提醒海鮮鍋吃了不會更快，2026-12-28）；和拋竿時同一串計算。
func biteCapped(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) (bool, error) {
	equipped, err := fishrepo.EquippedGear(ctx, t, farm.ID)
	if err != nil {
		return false, err
	}
	tool, err := settingsTool(ctx, t, farm.ID, boat.ToolCode, false)
	if err != nil {
		return false, err
	}
	bst := boat.Parse(toolSettings(tool))
	spot, ship, tide := bst.SpotAt(now), bst.ShipLevelNow(now), ""
	if spot == fishing.SpotCoast {
		tide, _ = fishing.TideAt(now)
	}
	bait, perks := equipped["bait"].Gear, perksOf(farm)
	method := methodBiteSpeed(boat.Current().Habits.Method, castMethod(bst, ship, bait.Code), tide)
	_, school := schoolMatched(bst, castMethod(bst, ship, bait.Code), now)
	baitFx, err := seaBaitEffects(ctx, t, bait, spot)
	if err != nil {
		return false, err
	}
	method += school
	items := castItems(&bst, spot, perks, now) // bst 是副本，不會扣掉次數
	total := castBiteEffects(baitFx, perks, boat.BiteSpeedPct(ship, spot), items.BitePct, method, 0)["bite_speed_pct"]
	return total >= maxBiteSpeedPct, nil
}

// boatLanded 海岸以上釣到魚：連竿 +1、擲造船材料（有保底）；回傳結算畫面的說明。
func (f *FishingService) boatLanded(ctx context.Context, t *db.Tx, farm *models.Farm, info boatInfo, stars int,
	fish landedFish, event string, now time.Time) (string, error) {
	if info.Spot == fishing.SpotCreek {
		return "", nil
	}
	tool, st, err := lockedBoat(ctx, t, farm.ID)
	if err != nil {
		return "", err
	}
	st.Streak = info.Streak + 1
	text := txf(ctx, "🔥 連竿 %d（+%d%%）　%s 品相 +%d%%", st.Streak, boat.StreakBonusPct(st.Streak), boat.StarText(stars),
		boat.StarPct(stars))
	if code := st.Drop(info.Spot, f.FishingRng); code != "" {
		if err := inventory.Add(ctx, t, farm.ID, code, 1, "normal", "none"); err != nil {
			return "", err
		}
		have, err := inventory.GetQuantity(ctx, t, farm.ID, code, "normal", "none")
		if err != nil {
			return "", err
		}
		_, need := boat.Material(boat.LevelOffshore)
		if code != exploration.FishPlank {
			_, need = boat.Material(boat.LevelAbyss)
		}
		text += "\n" + txf(ctx, "%s 撿到 1 個（%d / %d）", boat.MaterialLabel(code), have, need)
	}
	if st.DropKeel(info.Spot, now, f.FishingRng) { // 🌠 星海龍骨（2026-12-28）：深海、傳說海域，每天有上限
		if err := inventory.Add(ctx, t, farm.ID, exploration.FishKeel, 1, "normal", "none"); err != nil {
			return "", err
		}
		have, err := inventory.GetQuantity(ctx, t, farm.ID, exploration.FishKeel, "normal", "none")
		if err != nil {
			return "", err
		}
		_, need := boat.Material(boat.LevelLegend)
		text += "\n" + txf(ctx, "%s 撿到 1 個（%d / %d，今天還能撿 %d 個）", boat.MaterialLabel(exploration.FishKeel), have, need, st.KeelLeft(now))
	}
	if state, _, err := decodeState(fish.Row.State); err != nil {
		return "", err
	} else if note := matchedLanded(ctx, &st, info.Spot, state); note != "" { // 🎖️ 熟練度、🔮 共鳴（2026-12-28）
		text += "\n" + note
	}
	// 釣魚機零件（第 4 批）：組件都裝好後用不到的零件就不再掉
	machine, err := items.GetTool(ctx, t, farm.ID, balance.ToolAutoFisher)
	if err != nil {
		return "", err
	}
	for _, code := range st.DropParts(info.Spot, autofish.NeededParts(autoFishModules(machine)), f.FishingRng) {
		if err := inventory.Add(ctx, t, farm.ID, code, 1, "normal", "none"); err != nil {
			return "", err
		}
		have, err := inventory.GetQuantity(ctx, t, farm.ID, code, "normal", "none")
		if err != nil {
			return "", err
		}
		text += "\n" + txf(ctx, "%s 撿到 1 個（共 %d 個，組裝釣魚機組件用）", autofish.PartLabel(code), have)
	}
	if event != "" { // 🎲 隨機事件（第 5-1 批）
		note, err := f.boatEvent(ctx, t, farm, &st, info, fish, event, now)
		if err != nil {
			return "", err
		}
		text += "\n" + note
	}
	return text, saveBoat(ctx, t, farm.ID, tool, st, now)
}

// ---------- 出航（第 2 批） ----------

// TripOption 釣魚中心的出航按鈕。
type TripOption struct {
	Spot   int
	Label  string
	Fee    int
	Ready  bool   // 現在可以出航
	Reason string // 不能出航的原因
}

// tripOptions 漁船解鎖的出航釣點（外海、深海）。
func tripOptions(st boat.State, bait string, gold int, now time.Time) []TripOption {
	var out []TripOption
	for _, spot := range []int{fishing.SpotOffshore, fishing.SpotAbyss} {
		if !boat.SpotUnlocked(st.Level, spot) {
			continue
		}
		o := TripOption{Spot: spot, Label: fishing.SpotLabel(spot), Fee: boat.TripFee(spot)}
		if err := st.DepartError(spot, bait, gold, now); err != nil {
			o.Reason = err.Error()
		} else {
			o.Ready = true
		}
		out = append(out, o)
	}
	return out
}

func equippedBaitCode(ctx context.Context, t *db.Tx, farmID int64) (string, error) {
	equipped, err := fishrepo.EquippedGear(ctx, t, farmID)
	if err != nil {
		return "", err
	}
	if b, ok := equipped["bait"]; ok && b.Owned.Quantity > 0 {
		return b.Gear.Code, nil
	}
	return "", nil
}

// DepartFishing 出航到外海或深海：先做一次人機確認（答對才出發、才扣出航費，見 AnswerFishingCheck），
// 關閉人機確認時直接出發。去外海馬上拋第一竿；去深海先看魚群動向選釣法（2026-12-28）。
func (f *FishingService) DepartFishing(ctx context.Context, playerID int64, spot int) (FishingView, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (FishingView, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return FishingView{}, err
		}
		if err := f.ensureNotFishing(ctx, t, farm, now); err != nil {
			return FishingView{}, err
		}
		if p, err := lockedParty(ctx, t, farm.ID, now); err != nil { // 組隊出航（2026-12-22）：在船上等出發、或上一趟還沒結算
			return FishingView{}, err
		} else if p != nil {
			return FishingView{}, partyBusy(p)
		}
		if _, err := f.settleAutoFish(ctx, t, farm); err != nil {
			return FishingView{}, err
		}
		tool, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return FishingView{}, err
		}
		bait, err := equippedBaitCode(ctx, t, farm.ID)
		if err != nil {
			return FishingView{}, err
		}
		if err := st.DepartError(spot, bait, farm.Gold, now); err != nil {
			return FishingView{}, err
		}
		if !fishing.GuardEnabled {
			return f.departAndCast(ctx, t, farm, tool, st, spot, now)
		}
		guard, err := f.guardRow(ctx, t, farm)
		if err != nil {
			return FishingView{}, err
		}
		if guard.LockedUntil != nil && now.Before(*guard.LockedUntil) {
			return FishingView{}, gameerr.Validationf("人機確認沒有通過，釣魚暫停中，請稍後再試。")
		}
		st.PendingTrip, st.PendingParty = spot, 0
		if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
			return FishingView{}, err
		}
		return guardCheckView(ctx, t, guard, now, txt(ctx, "⛵ 出航前先做一次人機確認：答對才出發、才扣出航費。"))
	})
}

// departAndCast 扣出航費、出發，並拋第一竿（深海先選釣法；呼叫端已鎖定農場列與漁船）。
func (f *FishingService) departAndCast(ctx context.Context, t *db.Tx, farm *models.Farm, tool *models.FarmTool, st boat.State,
	spot int, now time.Time) (FishingView, error) {
	bait, err := equippedBaitCode(ctx, t, farm.ID)
	if err != nil {
		return FishingView{}, err
	}
	if err := st.DepartError(spot, bait, farm.Gold, now); err != nil {
		return FishingView{}, err
	}
	fee := boat.TripFee(spot)
	farm.Gold -= fee
	if err := f.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
		return FishingView{}, err
	}
	if err := f.record(ctx, t, farm, rules.EvFishingBuy, fmt.Sprintf("出航到%s，出航費 -%d", fishing.SpotLabel(spot), fee),
		rec{ItemCode: boat.TripItemCode, GoldDelta: -fee}); err != nil {
		return FishingView{}, err
	}
	storm := weather.Today(now).Code == weather.Storm
	st.Depart(spot, storm, now)
	if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
		return FishingView{}, err
	}
	if err := clearMissed(ctx, t, farm.ID, now); err != nil {
		return FishingView{}, err
	}
	if err := f.questTrip(ctx, t, farm, now); err != nil { // 教學委託：完成第一次出航（第 9 批）
		return FishingView{}, err
	}
	v, err := f.firstCast(ctx, t, farm, st, now)
	if err != nil {
		return FishingView{}, err
	}
	v.Trip = txf(ctx, "⛵ 出航到%s（出航費 %s 金幣）！%d 分鐘內拋的竿都在這裡。", fishing.SpotLabel(spot), numfmt.Comma(fee),
		boat.Current().TripMinutes)
	if storm {
		v.Trip += "\n" + txf(ctx, "⛈️ 暴風出航：傳說魚機率 %s%%，但魚的強力衝刺變多。", bpPctText(boat.Current().StormLegendBP))
	}
	return v, nil
}

// firstCast 出發後的第一個畫面：外海直接拋第一竿；深海、傳說海域先選釣法，但一樣先確認裝備和空間，不行就不出發。
func (f *FishingService) firstCast(ctx context.Context, t *db.Tx, farm *models.Farm, st boat.State, now time.Time) (FishingView, error) {
	if !boat.ChooseMethod(st.SpotAt(now)) {
		return f.cast(ctx, t, farm, now)
	}
	if _, err := castGear(ctx, t, farm.ID, st, now); err != nil {
		return FishingView{}, err
	}
	if _, err := f.castRoom(ctx, t, farm, st, now); err != nil {
		return FishingView{}, err
	}
	return f.aimPage(ctx, t, farm, st, now)
}

// bpPctText 萬分比 → 百分比文字（150 → 1.5）。
func bpPctText(bp int) string { return strconv.FormatFloat(float64(bp)/100, 'f', -1, 64) }

// seaFightSettings 這一竿的拉扯設定：暴風天出航、海上傳說魚的體力與強力衝刺加成寫進這一竿保存的設定（之後每回合都用它）。
func seaFightSettings(raw json.RawMessage, rarity string, staminaPct, strongPct int) (json.RawMessage, error) {
	if staminaPct == 0 && strongPct == 0 {
		return raw, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	diffs, _ := m["difficulty"].(map[string]any)
	d, _ := diffs[rarity].(map[string]any)
	if d == nil {
		return raw, nil
	}
	if v, ok := d["stamina"].(float64); ok {
		d["stamina"] = numfmt.Round(v * float64(100+staminaPct) / 100)
	}
	if v, ok := d["strong_pct"].(float64); ok {
		d["strong_pct"] = min(100, int(v)+strongPct)
	}
	return json.Marshal(m)
}

// seaChances 海上的稀有度機率（顯示用）：傳說固定 legendBP，其他照釣點機率分剩下的部分。
func seaChances(rarityBP map[string]int, effects fishing.Effects, legendBP int) map[string]float64 {
	rest := maps.Clone(rarityBP)
	rest["legendary"] = 0
	out := fishing.RarityChances(rest, boat.SeaEffects(effects))
	legend := float64(legendBP) / 100
	for k, v := range out {
		out[k] = numfmt.RoundN(v*(100-legend)/100, 1)
	}
	out["legendary"] = legend
	return out
}

// ServiceBoat 🔧 漁船保養（第 9 批）：出航次數到了才要保養，付錢後出航次數重新算。
func (f *FishingService) ServiceBoat(ctx context.Context, playerID int64) (ActionResult, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		now := f.now()
		tool, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		if !st.NeedsService() {
			return ActionResult{}, gameerr.New(gameerr.Validation, "漁船現在不用保養，再出航 %d 次才要保養。", st.TripsBeforeService())
		}
		fee := st.ServiceFee()
		if farm.Gold < fee {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：保養要 %s，目前只有 %s。", numfmt.Comma(fee),
				numfmt.Comma(farm.Gold))
		}
		farm.Gold -= fee
		if err := f.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		if err := f.record(ctx, t, farm, rules.EvBuyItem, fmt.Sprintf("漁船保養，金幣 -%d", fee),
			rec{ItemCode: boat.ServiceItemCode, Quantity: 1, GoldDelta: -fee}); err != nil {
			return ActionResult{}, err
		}
		st.TripsSinceService = 0
		if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "🔧 漁船保養好了（花了 💰 %s），可以再出航 %d 次。", numfmt.Comma(fee), boat.Current().Upkeep.Every),
			farm.Gold, -fee, "", 0), nil
	})
}
