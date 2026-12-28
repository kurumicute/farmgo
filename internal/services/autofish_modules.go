package services

// 自動釣魚機組件與釣點（2026-12-21 釣魚深化第 4 批；規則在 game/autofish/modules.go）。

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/autofish"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/numfmt"
	fishrepo "farmgm/internal/repositories/fishing"
	"farmgm/internal/repositories/inventory"
	"farmgm/internal/repositories/items"
)

const (
	autoFishModulesKey = "modules"
	autoFishSpotKey    = "spot"
)

// autoFishModules 自動釣魚機裝了哪些組件（依 ModuleOrder；沒有機器時 nil）。
func autoFishModules(tool *models.FarmTool) []string {
	if tool == nil {
		return nil
	}
	raw, _ := tool.Settings[autoFishModulesKey].([]any)
	var out []string
	for _, code := range autofish.ModuleOrder {
		for _, r := range raw {
			if s, ok := r.(string); ok && s == code {
				out = append(out, code)
				break
			}
		}
	}
	return out
}

// autoFishSpot 自動釣魚機目前的釣點（組件不夠時回到小溪）。
func autoFishSpot(tool *models.FarmTool, installed []string) int {
	spot, _ := toInt(tool.Settings[autoFishSpotKey])
	if !autofish.SpotUnlocked(installed, spot) {
		return fishing.SpotCreek
	}
	return spot
}

// AutoFishPart 零件的持有數量。
type AutoFishPart struct {
	Code, Label string
	Have        int
}

// AutoFishPartNeed 組件要的一種零件。
type AutoFishPartNeed struct {
	Label      string
	Need, Have int
}

// AutoFishModuleView 🤖 釣魚機頁的一個組件。
type AutoFishModuleView struct {
	Code, Label, Desc string
	Price             int
	Parts             []AutoFishPartNeed
	Installed, Ready  bool
	Reason            string
}

// AutoFishSpotOption 釣魚機可以去的釣點。
type AutoFishSpotOption struct {
	Spot     int
	Label    string
	Unlocked bool
	Current  bool
}

// AutoFisherView 🤖 釣魚機頁。
type AutoFisherView struct {
	Status  AutoFishStatus
	Gold    int
	Modules []AutoFishModuleView
	Parts   []AutoFishPart
	Spots   []AutoFishSpotOption
	Baits   []AutoFishBaitOption // 可以指定給釣魚機的魚餌（2026-12-22；不含假餌）
}

// AutoFishBaitOption 釣魚機可以用的一種魚餌。
type AutoFishBaitOption struct {
	Code, Name, Emoji string
	Have              int
	Current           bool // 目前指定的就是這種
}

// partQuantities 零件的持有數量。
func partQuantities(ctx context.Context, t *db.Tx, farmID int64) (map[string]int, error) {
	return inventory.Quantities(ctx, t, farmID, autofish.PartOrder)
}

// moduleDesc 組件效果（依語言）。
func moduleDesc(ctx context.Context, code string) string {
	format, args := autofish.ModuleDesc(code)
	return txf(ctx, format, args...)
}

// AutoFisherModuleViews 組件清單（面板與測試共用）。
func AutoFisherModuleViews(ctx context.Context, installed []string, gold int, have map[string]int) []AutoFishModuleView {
	var out []AutoFishModuleView
	for _, code := range autofish.ModuleOrder {
		price, parts := autofish.ModuleCost(code)
		v := AutoFishModuleView{Code: code, Label: autofish.ModuleLabel(code), Desc: moduleDesc(ctx, code), Price: price,
			Installed: slices.Contains(installed, code)}
		for _, p := range autofish.PartOrder {
			if parts[p] > 0 {
				v.Parts = append(v.Parts, AutoFishPartNeed{Label: autofish.PartLabel(p), Need: parts[p], Have: have[p]})
			}
		}
		if !v.Installed {
			if err := autofish.AssembleError(code, installed, gold, have); err != nil {
				v.Reason = err.Error()
			} else {
				v.Ready = true
			}
		}
		out = append(out, v)
	}
	return out
}

// AutoFisher 🤖 釣魚機頁（會先結算）。
func (s *GameService) AutoFisher(ctx context.Context, playerID int64) (AutoFisherView, error) {
	return inTx(ctx, s, func(t *db.Tx) (AutoFisherView, error) {
		farm, st, err := s.autoFishFarm(ctx, t, playerID)
		if err != nil {
			return AutoFisherView{}, err
		}
		have, err := partQuantities(ctx, t, farm.ID)
		if err != nil {
			return AutoFisherView{}, err
		}
		v := AutoFisherView{Status: st, Gold: farm.Gold, Modules: AutoFisherModuleViews(ctx, st.Modules, farm.Gold, have)}
		for _, code := range autofish.PartOrder {
			v.Parts = append(v.Parts, AutoFishPart{Code: code, Label: autofish.PartLabel(code), Have: have[code]})
		}
		for _, spot := range []int{fishing.SpotCreek, fishing.SpotCoast, fishing.SpotOffshore} {
			v.Spots = append(v.Spots, AutoFishSpotOption{Spot: spot, Label: fishing.SpotLabel(spot),
				Unlocked: autofish.SpotUnlocked(st.Modules, spot), Current: st.Owned && st.Spot == spot})
		}
		if !st.Owned || !autofish.Current().ConsumeBait {
			return v, nil
		}
		baits, err := fishrepo.OwnedBaits(ctx, t, farm.ID)
		if err != nil {
			return v, err
		}
		for _, b := range baits {
			if cur := b.Gear.Code == st.Bait; !fishing.IsLure(b.Gear.Code) && (cur || b.Owned.Quantity > 0) {
				v.Baits = append(v.Baits, AutoFishBaitOption{b.Gear.Code, b.Gear.Name, b.Gear.Emoji, b.Owned.Quantity, cur})
			}
		}
		return v, nil
	})
}

// lockedAutoFisher 鎖定農場、先結算，回傳自動釣魚機（沒有時回傳錯誤）。
func (s *GameService) lockedAutoFisher(ctx context.Context, t *db.Tx, playerID int64) (*models.Farm, *models.FarmTool, error) {
	farm, err := s.lockedFarm(ctx, t, playerID)
	if err != nil {
		return nil, nil, err
	}
	tool, err := items.GetTool(ctx, t, farm.ID, balance.ToolAutoFisher)
	if err != nil {
		return nil, nil, err
	}
	if tool == nil {
		return nil, nil, gameerr.Validationf("還沒有自動釣魚機，先到商店購買。")
	}
	if _, err := s.settleAutoFish(ctx, t, farm); err != nil { // 先用原本的設定結算到現在
		return nil, nil, err
	}
	return farm, tool, nil
}

// AssembleAutoFishModule 組裝組件：扣零件與金幣（同一筆交易），裝上就是永久的。
func (s *GameService) AssembleAutoFishModule(ctx context.Context, playerID int64, code string) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, tool, err := s.lockedAutoFisher(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		installed := autoFishModules(tool)
		have, err := partQuantities(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		if err := autofish.AssembleError(code, installed, farm.Gold, have); err != nil {
			return ActionResult{}, err
		}
		price, parts := autofish.ModuleCost(code)
		var used []string
		for _, p := range autofish.PartOrder {
			if parts[p] == 0 {
				continue
			}
			ok, err := inventory.Remove(ctx, t, farm.ID, p, parts[p], "normal", "none")
			if err != nil {
				return ActionResult{}, err
			}
			if !ok {
				return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "%s不夠。", autofish.PartLabel(p))
			}
			used = append(used, fmt.Sprintf("%s -%d", autofish.PartLabel(p), parts[p]))
		}
		farm.Gold -= price
		if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		next := append(slices.Clone(installed), code)
		list := make([]any, len(next))
		for i, m := range next {
			list[i] = m
		}
		if err := setAutoFishSetting(ctx, t, tool, autoFishModulesKey, list); err != nil {
			return ActionResult{}, err
		}
		desc := fmt.Sprintf("自動釣魚機組裝 %s，金幣 -%d、%s", autofish.ModuleLabel(code), price, strings.Join(used, "、"))
		if err := s.record(ctx, t, farm, rules.EvBuyItem, desc, rec{ItemCode: "auto_fisher_module", Quantity: 1, GoldDelta: -price}); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🔧 裝上%s（花費 %s 金幣）：%s。", autofish.ModuleLabel(code), numfmt.Comma(price), moduleDesc(ctx, code))
		switch code {
		case autofish.ModNav1:
			msg += txt(ctx, "\n用「📍 釣魚機的釣點」選單切換到 🌊 海岸。")
		case autofish.ModNav2:
			msg += txt(ctx, "\n用「📍 釣魚機的釣點」選單切換到 ⛵ 外海（要裝 🦑 深海誘餌以上）。")
		}
		return result(msg, farm.Gold, -price, "", 0), nil
	})
}

// SetAutoFishBait 指定自動釣魚機用哪種魚餌（"" = 跟著裝備中的魚餌）；先用原本的魚餌結算到現在，再從現在開始算。
func (s *GameService) SetAutoFishBait(ctx context.Context, playerID int64, code string) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, tool, err := s.lockedAutoFisher(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		msg := txt(ctx, "🤖 釣魚機改成跟著你裝備的魚餌。")
		if code != "" {
			if fishing.IsLure(code) {
				return ActionResult{}, gameerr.Validationf("假餌只能自己用路亞釣，釣魚機不能用。")
			}
			owned, err := fishrepo.GetOwned(ctx, t, farm.ID, code, false)
			if err != nil {
				return ActionResult{}, err
			}
			if owned == nil || owned.Kind != "bait" {
				return ActionResult{}, gameerr.Validationf("你沒有這種魚餌，請先到「🛒 釣具商店」購買。")
			}
			gear, err := fishrepo.GetGear(ctx, t, code, false)
			if err != nil || gear == nil {
				return ActionResult{}, err
			}
			msg = txf(ctx, "🤖 釣魚機固定用%s，不會用到你裝備的其他魚餌。", txt(ctx, gear.Name))
		}
		if err := setAutoFishSetting(ctx, t, tool, autoFishBaitKey, code); err != nil {
			return ActionResult{}, err
		}
		if err := setAutoFishLast(ctx, t, tool, s.now()); err != nil {
			return ActionResult{}, err
		}
		return result(msg, farm.Gold, 0, "", 0), nil
	})
}

// SetAutoFishSpot 切換自動釣魚機的釣點（先用原本的釣點結算到現在，再從現在開始算）。
func (s *GameService) SetAutoFishSpot(ctx context.Context, playerID int64, spot int) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, tool, err := s.lockedAutoFisher(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		installed := autoFishModules(tool)
		switch {
		case spot == fishing.SpotAbyss:
			return ActionResult{}, gameerr.Validationf("釣魚機到不了 🌀 深海，深海只能自己出航。")
		case spot == fishing.SpotLegend:
			return ActionResult{}, gameerr.Validationf("釣魚機到不了 🌠 傳說海域，只能自己出航。")
		case spot < fishing.SpotCreek || spot > fishing.SpotAbyss:
			return ActionResult{}, gameerr.Validationf("這不是釣魚機可以去的釣點。")
		case !autofish.SpotUnlocked(installed, spot):
			need := autofish.ModNav1
			if spot == fishing.SpotOffshore {
				need = autofish.ModNav2
			}
			return ActionResult{}, gameerr.Validationf("釣魚機要裝%s才能去%s。", autofish.ModuleLabel(need), fishing.SpotLabel(spot))
		case autoFishSpot(tool, installed) == spot:
			return ActionResult{}, gameerr.Validationf("釣魚機已經在%s了。", fishing.SpotLabel(spot))
		}
		now := s.now()
		if err := setAutoFishSetting(ctx, t, tool, autoFishSpotKey, spot); err != nil {
			return ActionResult{}, err
		}
		if err := setAutoFishLast(ctx, t, tool, now); err != nil {
			return ActionResult{}, err
		}
		interval := autofish.SpotInterval(spot, autoFishSpeed(tool))
		msg := txf(ctx, "🤖 釣魚機移到%s：每 %d 分鐘 1 條", fishing.SpotLabel(spot), int(interval.Minutes()))
		if pct := autofish.PricePct(installed, spot); pct < 100 {
			msg += txf(ctx, "，售價 %d%%", pct)
		}
		if fuel := autofish.FuelPerFish(installed, spot); fuel > 0 {
			msg += txf(ctx, "，每條油錢 %s 金幣", numfmt.Comma(fuel))
		}
		return result(msg+txt(ctx, "。"), farm.Gold, 0, "", 0), nil
	})
}
