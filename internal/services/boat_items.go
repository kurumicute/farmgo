package services

// 船上道具（第 3 批，2026-12-21；規則在 game/boat/items.go）：漁船頁買、用道具；拋竿時套用效果；
// 釣到魚時擲漂流瓶、三叉鉤；選好的稀有度的魚斷線、逃走、脫鉤時用保險扣救回來。

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/academy"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/inventory"
)

// BoatItemsState 目前開著的道具效果（面板顯示用）。
type BoatItemsState struct {
	PowderLeft  int        // 🍤 誘魚粉還剩幾竿
	LampUntil   *time.Time // 🔦 集魚燈（沒開時 nil）
	IceUntil    *time.Time // 🧊 冰鮮箱（沒開時 nil）
	MasterLeft  int        // 🧑‍🏫 釣魚師傅支援還剩幾竿
	TridentLeft int        // 🪝 三叉鉤還剩幾竿
	LuckyFloat  bool       // 🌟 幸運浮標
	Clips       int        // 🛟 保險扣持有數量（自動使用）
	ClipFor     []string   // 🛟 保險扣要救的稀有度
	// 隨機事件的效果（第 5-1 批）
	DolphinLeft int
	JellyLeft   int
	SchoolLeft  int
	Gull        bool
	Rainbow     bool
	DealerUntil *time.Time
}

// Any 有沒有任何道具或事件效果（或保險扣）。
func (b BoatItemsState) Any() bool {
	return b.PowderLeft > 0 || b.LampUntil != nil || b.IceUntil != nil || b.MasterLeft > 0 || b.TridentLeft > 0 || b.LuckyFloat || b.Clips > 0 ||
		b.DolphinLeft > 0 || b.JellyLeft > 0 || b.SchoolLeft > 0 || b.Gull || b.Rainbow || b.DealerUntil != nil
}

// BoatItemView 漁船頁的一個道具。
type BoatItemView struct {
	Code   string
	Label  string // 表情＋名稱
	Desc   string // 效果說明
	Have   int
	Price  int  // 商店價格（只能從漂流瓶開到時是 0）
	Usable bool // 可以按「使用」（保險扣是自動的）
	NoNeed bool // 用不到了（真正的釣魚大師不用請師傅支援）：不放進購買選單
	Reason string
}

func timePtr(until, now time.Time) *time.Time {
	if !now.Before(until) {
		return nil
	}
	return &until
}

// boatItemsState 目前的道具效果；clips 是保險扣的數量。
func boatItemsState(st boat.State, clips int, now time.Time) BoatItemsState {
	return BoatItemsState{PowderLeft: st.PowderLeft, LampUntil: timePtr(st.LampUntil, now), IceUntil: timePtr(st.IceUntil, now),
		MasterLeft: st.MasterLeft, TridentLeft: st.TridentLeft, LuckyFloat: st.LuckyFloat, Clips: clips, ClipFor: st.ClipRarities(),
		DolphinLeft: st.DolphinLeft, JellyLeft: st.JellyLeft, SchoolLeft: st.SchoolLeft, Gull: st.GullNext, Rainbow: st.RainbowNext,
		DealerUntil: timePtr(st.DealerUntil, now)}
}

// boatItemDesc 道具的效果說明（數值來自目前的設定）。
func boatItemDesc(ctx context.Context, code string) string {
	c := boat.Current()
	switch code {
	case boat.ItemPowder:
		return txf(ctx, "接下來 %d 竿上鉤等待 −%d%%", c.PowderCasts, c.PowderPct)
	case boat.ItemLamp:
		return txf(ctx, "%d 分鐘內史詩 +%s%%、傳說 +%s%%（海上的傳說加成改加到史詩）", c.LampMinutes, bpPctText(c.LampEpicBP),
			bpPctText(c.LampLegendBP))
	case boat.ItemIce:
		return txf(ctx, "%d 分鐘內釣到的魚售價 +%d%%", c.IceMinutes, c.IcePct)
	case boat.ItemMaster:
		return txf(ctx, "接下來 %d 竿脫鉤機率降到 %d%%", c.MasterCasts, c.MasterSlipPct)
	case boat.ItemClip:
		return txt(ctx, "自動使用：魚斷線、逃走、脫鉤時救回來，算釣到、連竿不斷（要救的稀有度在漁船頁選）")
	case boat.ItemTrident:
		return txf(ctx, "接下來 %d 竿，釣到時 %d%% 多 1 條一樣的魚", c.TridentCasts, c.TridentPct)
	case boat.ItemFloat:
		return txt(ctx, "下一竿至少是史詩魚（傳說海域：魚影變成史詩）")
	case boat.ItemChart:
		return txt(ctx, "出航冷卻立刻結束（還是算在每天的出航次數裡）")
	}
	return ""
}

// itemQuantities 船上道具的持有數量。
func itemQuantities(ctx context.Context, t *db.Tx, farmID int64) (map[string]int, error) {
	rows, err := db.QueryStructs[models.InventoryItem](ctx, t, `SELECT * FROM inventory_items
		WHERE farm_id = $1 AND item_code = ANY($2) AND quality = 'normal' AND mutation = 'none'`, farmID,
		append(slices.Clone(boat.ShopItems), boat.BottleItems...))
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, r := range rows {
		out[r.ItemCode] = r.Quantity
	}
	return out, nil
}

// BoatItemViews 漁船頁的道具清單：商店道具在前、漂流瓶道具在後。
func BoatItemViews(ctx context.Context, st boat.State, have map[string]int, now time.Time) []BoatItemView {
	var out []BoatItemView
	for _, code := range append(slices.Clone(boat.ShopItems), boat.BottleItems...) {
		v := BoatItemView{Code: code, Label: boat.ItemLabel(code), Desc: boatItemDesc(ctx, code), Have: have[code],
			Price: boat.ItemPrice(code)}
		if code != boat.ItemClip {
			if err := st.UseError(code, v.Have, now); err != nil {
				v.Reason = err.Error()
			} else {
				v.Usable = true
			}
		}
		out = append(out, v)
	}
	return out
}

// usableItems 有、而且現在可以按「使用」的道具（釣魚畫面的「使用道具」選單）。
func usableItems(ctx context.Context, st boat.State, p academy.Perks, have map[string]int, now time.Time) []BoatItemView {
	if st.Level < boat.LevelCoast {
		return nil
	}
	return slices.DeleteFunc(BoatItemViews(ctx, st, have, now), func(v BoatItemView) bool {
		return !v.Usable || v.Code == boat.ItemMaster && noNeedMaster(p)
	})
}

// slipPct 這一竿無故脫鉤的機率（%）：釣魚設定的基礎機率，🧑‍🏫 釣魚師傅支援、學院的真正的釣魚大師各自壓低（取最低的）。
// 海上的傳說魚本來就不會無故脫鉤；跳躍時硬拉、直接拉起掉魚是操作的結果，不受影響。
func slipPct(settings fishing.Settings, items boat.CastItems, p academy.Perks) int {
	pct := 100 - settings.BaseSuccessPct
	if items.Master {
		pct = min(pct, boat.Current().MasterSlipPct)
	}
	if p.Angler {
		pct = min(pct, p.SlipPct)
	}
	return pct
}

// noNeedMaster 已經是真正的釣魚大師：師傅支援沒有用處，不能買、不能用，剩下的次數也不會扣。
func noNeedMaster(p academy.Perks) bool { return p.Angler && p.SlipPct <= boat.Current().MasterSlipPct }

func noNeedMasterError(p academy.Perks) error {
	return gameerr.Validationf("🎣 你已經是真正的釣魚大師（脫鉤機率 %d%%），不用請師傅支援。", p.SlipPct)
}

// castItems 套用這一竿的船上道具；釣魚大師用不到師傅支援，次數留著。
func castItems(st *boat.State, spot int, p academy.Perks, now time.Time) boat.CastItems {
	items := st.Cast(spot, now)
	if items.Master && noNeedMaster(p) {
		st.MasterLeft++
		items.Master = false
	}
	return items
}

// BuyBoatItem 買船上道具（漁船 Lv.1 起）：扣金幣、放進素材背包。
func (f *FishingService) BuyBoatItem(ctx context.Context, playerID int64, code string, qty int) (ActionResult, error) {
	price := boat.ItemPrice(code)
	if price <= 0 {
		return ActionResult{}, gameerr.Validationf("這個道具不能用買的。")
	}
	if qty < 1 || qty > boat.ItemMaxBuy {
		return ActionResult{}, gameerr.Validationf("一次可以買 1～%d 個。", boat.ItemMaxBuy)
	}
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		_, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		if st.Level < boat.LevelCoast {
			return ActionResult{}, gameerr.Validationf("要先有漁船才能買船上道具。")
		}
		if p := perksOf(farm); code == boat.ItemMaster && noNeedMaster(p) {
			return ActionResult{}, noNeedMasterError(p)
		}
		sea := seaShopOf(st, f.now()) // 出航中只能跟 🧭 航海船商買，貴一點（sea.go）
		if err := sea.buyError(); err != nil {
			return ActionResult{}, err
		}
		total := sea.Cost(price * qty)
		if farm.Gold < total {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：需要 %s，目前只有 %s。", numfmt.Comma(total),
				numfmt.Comma(farm.Gold))
		}
		if err := f.ensureItemSpace(ctx, t, farm, code, qty); err != nil {
			return ActionResult{}, err
		}
		farm.Gold -= total
		if err := f.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		if err := inventory.Add(ctx, t, farm.ID, code, qty, "normal", "none"); err != nil {
			return ActionResult{}, err
		}
		desc := fmt.Sprintf("購買 %s ×%d，金幣 -%d", boat.ItemLabel(code), qty, total)
		if sea.AtSea() {
			desc += "（航海船商）"
		}
		if err := f.record(ctx, t, farm, rules.EvFishingBuy, desc, rec{ItemCode: code, Quantity: qty, GoldDelta: -total}); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "買了 %s ×%d（花費 %s 金幣）。到「🚤 漁船」頁按「使用」。", boat.ItemLabel(code), qty, numfmt.Comma(total))
		return result(msg, farm.Gold, -total, code, qty), nil
	})
}

// UseBoatItem 使用船上道具（保險扣是自動的，不能按）。
// 組隊出航沒上船、或現在出發會被留在岸上時，sure 為 false 就不用掉道具，只回傳要問的話（Ask；2026-12-25 玩家反映開完道具才知道沒上船）。
func (f *FishingService) UseBoatItem(ctx context.Context, playerID int64, code string, sure bool) (ActionResult, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		now := f.now()
		have, err := inventory.GetQuantity(ctx, t, farm.ID, code, "normal", "none")
		if err != nil {
			return ActionResult{}, err
		}
		if err := st.UseError(code, have, now); err != nil {
			return ActionResult{}, err
		}
		if p := perksOf(farm); code == boat.ItemMaster && noNeedMaster(p) {
			return ActionResult{}, noNeedMasterError(p)
		}
		seat, err := partySeat(ctx, t, farm.ID, now)
		if err != nil {
			return ActionResult{}, err
		}
		if !sure {
			ask, err := boatItemAsk(ctx, t, farm, st, seat, now)
			if err != nil {
				return ActionResult{}, err
			}
			if ask != "" {
				return ActionResult{Message: ask, Gold: farm.Gold, ItemCode: code, Ask: true}, nil
			}
		} else if seat.Missed() { // 已經知道自己沒上船，不用再說明
			if err := clearMissed(ctx, t, farm.ID, now); err != nil {
				return ActionResult{}, err
			}
		}
		ok, err := inventory.Remove(ctx, t, farm.ID, code, 1, "normal", "none")
		if err != nil {
			return ActionResult{}, err
		}
		if !ok { // 重複點擊：第二次已經不夠
			return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "%s用完了。", boat.ItemLabel(code))
		}
		st.Use(code, now)
		if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
			return ActionResult{}, err
		}
		var msg string
		if code == boat.ItemFloat && st.SpotAt(now) == fishing.SpotLegend { // 🌠 傳說海域：換掉現在的魚影
			if msg, err = f.floatShadow(ctx, t, farm, &st, now); err != nil {
				return ActionResult{}, err
			}
			if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
				return ActionResult{}, err
			}
			return result(msg, farm.Gold, 0, code, -1), nil
		}
		switch code {
		case boat.ItemPowder:
			msg = txf(ctx, "🍤 撒了誘魚粉：接下來 %d 竿（海岸以上）上鉤更快。", st.PowderLeft)
		case boat.ItemMaster:
			msg = txf(ctx, "🧑‍🏫 釣魚師傅來支援了：接下來 %d 竿（海岸以上）脫鉤機率降到 %d%%。", st.MasterLeft, boat.Current().MasterSlipPct)
		case boat.ItemTrident:
			msg = txf(ctx, "🪝 換上三叉鉤：接下來 %d 竿（海岸以上）釣到時有機會多 1 條。", st.TridentLeft)
		case boat.ItemFloat:
			msg = txt(ctx, "🌟 裝上幸運浮標：下一竿（海岸以上）至少是史詩魚！")
		case boat.ItemChart:
			msg = txt(ctx, "🗺️ 照著海圖找到捷徑：漁船整備完成，現在就可以再出航！")
		case boat.ItemLamp:
			msg = txf(ctx, "🔦 打開集魚燈：%s 前史詩、傳說魚變多（海岸以上）。", tsText(st.LampUntil))
		case boat.ItemIce:
			msg = txf(ctx, "🧊 打開冰鮮箱：%s 前釣到的魚售價 +%d%%（海岸以上）。", tsText(st.IceUntil), boat.Current().IcePct)
		}
		if seat != nil && seat.State == SeatWaiting && (code == boat.ItemLamp || code == boat.ItemIce) {
			msg += "\n" + txt(ctx, "⏱️ 船還沒出發，道具的時間現在就開始算了。")
		}
		return result(msg, farm.Gold, 0, code, -1), nil
	})
}

// SetClipRarities 選 🛟 保險扣要救哪些稀有度的魚（2026-12-27 使用者要求；空的 = 都不救，先存著）。出航中、釣魚中都能改。
func (f *FishingService) SetClipRarities(ctx context.Context, playerID int64, rarities []string) (ActionResult, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		if st.Level < boat.LevelCoast {
			return ActionResult{}, gameerr.Validationf("要先有漁船才能使用船上道具。")
		}
		if !st.SetClipRarities(rarities) {
			return ActionResult{}, gameerr.Validationf("找不到這個項目。")
		}
		if err := saveBoat(ctx, t, farm.ID, tool, st, f.now()); err != nil {
			return ActionResult{}, err
		}
		if len(st.ClipFor) == 0 {
			return result(txt(ctx, "🛟 保險扣先存著：魚跑掉時不會用掉。"), farm.Gold, 0, "", 0), nil
		}
		names := make([]string, len(st.ClipFor))
		for i, r := range st.ClipFor {
			names[i] = fishing.RarityEmoji[r] + " " + txt(ctx, fishing.RarityNames[r])
		}
		return result(txf(ctx, "🛟 保險扣改成只救：%s。", strings.Join(names, txt(ctx, "、"))), farm.Gold, 0, "", 0), nil
	})
}

// castItemsNote 拋竿畫面的道具說明（沒用到道具時是 ""）。
func castItemsNote(ctx context.Context, ci boat.CastItems, st boat.State) string {
	var parts []string
	if ci.Powder {
		parts = append(parts, txf(ctx, "🍤 誘魚粉（剩 %d 竿）", st.PowderLeft))
	}
	if ci.Lamp {
		parts = append(parts, txt(ctx, "🔦 集魚燈"))
	}
	if ci.Ice {
		parts = append(parts, txt(ctx, "🧊 冰鮮箱"))
	}
	if ci.Master {
		parts = append(parts, txf(ctx, "🧑‍🏫 釣魚師傅支援（剩 %d 竿）", st.MasterLeft))
	}
	if ci.Trident {
		parts = append(parts, txf(ctx, "🪝 三叉鉤（剩 %d 竿）", st.TridentLeft))
	}
	if ci.Float {
		parts = append(parts, txt(ctx, "🌟 幸運浮標：這一竿至少是史詩"))
	}
	// 隨機事件的效果（第 5-1 批）
	if ci.Dolphin {
		parts = append(parts, txf(ctx, "🐬 海豚帶路（剩 %d 竿）", st.DolphinLeft))
	}
	if ci.Jelly {
		parts = append(parts, txf(ctx, "🪼 水母群（剩 %d 竿）", st.JellyLeft))
	}
	if ci.School {
		parts = append(parts, txf(ctx, "🐟 魚群經過（剩 %d 竿）", st.SchoolLeft))
	}
	if ci.Gull {
		parts = append(parts, txt(ctx, "🐦 海鷗指路：這一竿至少是稀有"))
	}
	if ci.Rainbow {
		parts = append(parts, txt(ctx, "🌈 彩虹：釣到的話品相 ⭐⭐⭐"))
	}
	if ci.Dealer {
		parts = append(parts, txt(ctx, "🧑‍🍳 漁市大盤商"))
	}
	if len(parts) == 0 {
		return ""
	}
	return "🧰 " + strings.Join(parts, txt(ctx, "、"))
}

// rescueWithClip 保險扣（海岸以上）：玩家選的稀有度的魚斷線、逃走、脫鉤時扣 1 個保險扣，改成釣到。回傳有沒有救回來。
// 沒選過時只救史詩、傳說（2026-12-24 使用者要求：留給值錢的魚；2026-12-27 起可以自己選）。
func rescueWithClip(ctx context.Context, t *db.Tx, farmID int64, spot int, rarity, res string) (bool, error) {
	if spot == fishing.SpotCreek || !slices.Contains(boat.RescueStatuses, res) {
		return false, nil
	}
	_, st, err := lockedBoat(ctx, t, farmID)
	if err != nil || !slices.Contains(st.ClipRarities(), rarity) {
		return false, err
	}
	return inventory.Remove(ctx, t, farmID, boat.ItemClip, 1, "normal", "none")
}

// boatBottle 漂流瓶（海岸、出航）：撿到時直接打開，道具放進素材背包；回傳結算畫面的說明。
func (f *FishingService) boatBottle(ctx context.Context, t *db.Tx, farmID int64, spot int) (string, error) {
	code := boat.RollBottle(spot, f.FishingRng)
	if code == "" {
		return "", nil
	}
	if err := inventory.Add(ctx, t, farmID, code, 1, "normal", "none"); err != nil {
		return "", err
	}
	return txf(ctx, "🍾 撿到漂流瓶：%s ×1", boat.ItemLabel(code)), nil
}

// tridentFish 三叉鉤：釣到時 TridentPct% 多 1 條一樣的魚（比照學院「雙魚上鉤」，魚簍滿了就不給）。
func (f *FishingService) tridentFish(ctx context.Context, t *db.Tx, farm *models.Farm, row *models.FishingSession,
	now time.Time) (string, error) {
	if f.FishingRng()*100 >= float64(boat.Current().TridentPct) {
		return "", nil
	}
	ok, err := f.extraFish(ctx, t, farm, row, now)
	if err != nil || !ok {
		return "", err
	}
	return txt(ctx, "🪝 三叉鉤：多釣到 1 條一樣的魚！"), nil
}
