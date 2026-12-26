package services

// 建設點商店的限定商品（2026-12-26，規則見 game/town/special.go）：每週限量的道具、小鎮收藏。

import (
	"context"
	"fmt"

	"farmgm/internal/db"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/town"
	"farmgm/internal/game/treasure"
	"farmgm/internal/repositories/inventory"
	"farmgm/internal/repositories/titles"
	townrepo "farmgm/internal/repositories/town"
)

func townSpecialDesc(ctx context.Context, sp town.Special) string {
	switch sp.Kind {
	case town.KindPiece:
		return txt(ctx, "自選北、東、南、西，4 種各 1 片就能去尋寶")
	case town.KindBadge:
		return txt(ctx, "名牌：顯示在排行榜、日報的名字前面")
	case town.KindTitle:
		return txt(ctx, "稱號：顯示在你的農場名稱旁")
	}
	return boatItemDesc(ctx, sp.Code)
}

// townOwned 有沒有這個收藏。
func townOwned(ctx context.Context, t *db.Tx, farmID int64, sp town.Special) (bool, error) {
	if sp.Kind == town.KindTitle {
		return ownsTitle(ctx, t, farmID, sp.Code)
	}
	owned, err := ownedCosmetics(ctx, t, farmID, sp.Kind)
	_, has := owned[sp.Code]
	return has, err
}

// townSpecials 填入限定商品（管理網站設成 0 點的不列出）。
func (s *GameService) townSpecials(ctx context.Context, t *db.Tx, farmID int64, v *TownShopView) error {
	now := s.now()
	tool, err := settingsTool(ctx, t, farmID, boat.ToolCode, false)
	if err != nil {
		return err
	}
	ship := boat.Parse(toolSettings(tool))
	v.HasBoat = ship.Level >= boat.LevelCoast
	if sea := seaShopOf(ship, now); sea.AtSea() {
		v.SeaUntil = &sea.Until
	}
	if tool, err = settingsTool(ctx, t, farmID, town.ShopToolCode, false); err != nil {
		return err
	}
	st := town.ParseShop(toolSettings(tool), now)
	for _, sp := range town.Specials {
		if _, points, weekly, ok := town.SpecialOf(sp.Code); ok {
			v.Specials = append(v.Specials, TownSpecialItem{Special: sp, Desc: townSpecialDesc(ctx, sp), Points: points,
				Weekly: weekly, Left: st.Left(sp.Code, weekly), NeedBoat: sp.Kind == town.KindItem && !v.HasBoat})
		}
	}
	for _, sp := range town.Souvenirs {
		if _, points, _, ok := town.SpecialOf(sp.Code); ok {
			owned, err := townOwned(ctx, t, farmID, sp)
			if err != nil {
				return err
			}
			v.Souvenirs = append(v.Souvenirs, TownSpecialItem{Special: sp, Desc: townSpecialDesc(ctx, sp), Points: points, Owned: owned})
		}
	}
	return nil
}

// RedeemTownSpecial 用建設點換限定商品 qty 個；piece 是藏寶圖碎片的方位（其他商品不用）。
func (s *GameService) RedeemTownSpecial(ctx context.Context, playerID int64, code, piece string, qty int) (ActionResult, error) {
	sp, points, weekly, ok := town.SpecialOf(code)
	if !ok {
		return ActionResult{}, gameerr.NotFoundf("建設點不能換「%s」。", code)
	}
	souvenir := weekly == 0
	if qty < 1 || qty > 1000 || (souvenir && qty != 1) {
		return ActionResult{}, gameerr.Validationf("數量不正確。")
	}
	if _, known := treasure.PieceNames[piece]; sp.Kind == town.KindPiece && !known {
		return ActionResult{}, gameerr.Validationf("請先選碎片的方位。")
	}
	need := points * qty
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if err := s.ashore(ctx, t, farm.ID); err != nil { // 出航中人在海上：不能用這裡補船上道具（sea.go）
			return ActionResult{}, err
		}
		now := s.now()
		if souvenir {
			owned, err := townOwned(ctx, t, farm.ID, sp)
			if err != nil {
				return ActionResult{}, err
			}
			if owned {
				return ActionResult{}, gameerr.New(gameerr.AlreadyExists, "你已經有「%s」了。", sp.Name)
			}
		} else {
			if sp.Kind == town.KindItem {
				if _, ship, err := lockedBoat(ctx, t, farm.ID); err != nil {
					return ActionResult{}, err
				} else if ship.Level < boat.LevelCoast {
					return ActionResult{}, gameerr.Validationf("要先有漁船才用得到「%s」。", sp.Name)
				}
			}
			tool, err := settingsTool(ctx, t, farm.ID, town.ShopToolCode, true)
			if err != nil {
				return ActionResult{}, err
			}
			st := town.ParseShop(toolSettings(tool), now)
			if err := st.CheckWeekly(sp, weekly, qty); err != nil {
				return ActionResult{}, err
			}
			st.Used[sp.Code] += qty
			if err := saveSettingsTool(ctx, t, farm.ID, tool, town.ShopToolCode, st.Encode(), now); err != nil {
				return ActionResult{}, err
			}
		}
		pts, err := townrepo.Points(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		have := town.Points(pts.DonatedTotal, pts.BonusPoints, pts.SpentPoints)
		if have < need {
			return ActionResult{}, gameerr.Validationf("建設點不足：需要 %d 點，目前只有 %d 點。", need, have)
		}
		if err := townrepo.SpendPoints(ctx, t, farm.ID, need); err != nil {
			return ActionResult{}, err
		}
		r, desc, msg := rec{Quantity: qty}, fmt.Sprintf("用 %d 點建設點換 %d 個%s", need, qty, sp.Name), ""
		switch sp.Kind {
		case town.KindItem:
			if err := s.ensureItemSpace(ctx, t, farm, sp.Code, qty); err != nil {
				return ActionResult{}, err
			}
			if err := inventory.Add(ctx, t, farm.ID, sp.Code, qty, "normal", "none"); err != nil {
				return ActionResult{}, err
			}
			r.ItemCode = sp.Code
			msg = txf(ctx, "🎁 用 %d 點建設點換到 %d 個%s（剩 %d 點）。", need, qty, sp.Name, have-need)
		case town.KindPiece:
			for range qty {
				if _, err := s.addPiece(ctx, t, farm, piece, now); err != nil {
					return ActionResult{}, err
				}
			}
			msg = txf(ctx, "🧩 用 %d 點建設點換到 %d 片%s方碎片（剩 %d 點）。", need, qty, pieceName(ctx, piece), have-need)
		case town.KindBadge:
			if _, err := grantCosmetic(ctx, t, farm.ID, cosmetics.KindBadge, sp.Code, cosmetics.SourceTown, now); err != nil {
				return ActionResult{}, err
			}
			desc = fmt.Sprintf("用 %d 點建設點換名牌「%s」", need, sp.Name)
			msg = txf(ctx, "%s 用 %d 點建設點換到名牌「%s」（剩 %d 點）。到「📛 名牌」裝備。", sp.Emoji, need, txt(ctx, sp.Name), have-need)
		case town.KindTitle:
			if err := titles.Grant(ctx, t, farm.ID, sp.Code, cosmetics.SourceTown, now); err != nil {
				return ActionResult{}, err
			}
			desc = fmt.Sprintf("用 %d 點建設點換稱號「%s」", need, sp.Name)
			msg = txf(ctx, "%s 用 %d 點建設點換到稱號「%s」（剩 %d 點）。到「🎖️ 稱號」選用。", sp.Emoji, need, txt(ctx, sp.Name), have-need)
		}
		if err := s.record(ctx, t, farm, rules.EvExchange, desc, r); err != nil {
			return ActionResult{}, err
		}
		return result(msg, farm.Gold, 0, r.ItemCode, qty), nil
	})
}

// townSpecialGuide 介紹網站的限定商品表：名稱、點數、每週上限（0 = 每人 1 次）。
func townSpecialGuide() []map[string]any {
	out := []map[string]any{}
	for _, list := range [][]town.Special{town.Specials, town.Souvenirs} {
		for _, sp := range list {
			if _, points, weekly, ok := town.SpecialOf(sp.Code); ok {
				out = append(out, map[string]any{"name": sp.Emoji + " " + sp.Name, "kind": sp.Kind, "points": points, "weekly": weekly})
			}
		}
	}
	return out
}
