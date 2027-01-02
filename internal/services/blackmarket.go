package services

// 黑市商人與賄賂嚮導（2027-01-02，規則見 game/blackmarket）：假幣除了換金幣以外的用途。
// 交易紀錄沿用 exchange（不需要 Migration），物品記成花掉的假幣，才能從紀錄算出假幣用到哪裡。

import (
	"context"
	"fmt"
	"slices"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/blackmarket"
	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/town"
	"farmgm/internal/game/treasure"
	"farmgm/internal/repositories/codex"
	"farmgm/internal/repositories/inventory"
	"farmgm/internal/repositories/titles"
)

// BlackMarketItem 黑市商人的一種商品。
type BlackMarketItem struct {
	blackmarket.Offer
	Desc  string
	Left  int  // 這週還能買幾個（名牌、稱號是 0）
	Owned bool // 已經有這個名牌、稱號
}

// BlackMarketView 黑市商人頁。
type BlackMarketView struct {
	Coins                 int // 背包裡的假幣
	CoinRate              int // 1 個假幣可以換多少金幣
	Items                 []BlackMarketItem
	GuideCost, GuideRolls int // 賄賂嚮導（沒有開放時是 0）
}

func blackMarketDesc(ctx context.Context, o blackmarket.Offer) string {
	switch {
	case o.Kind != town.KindItem:
		return townSpecialDesc(ctx, o.Special)
	case o.Code == exploration.AmberSeed, o.Code == exploration.MoonSeed:
		return txt(ctx, "稀有作物的種子，商店買不到")
	}
	return txt(ctx, "稀有素材，每週換一種")
}

// fakeCoins 背包裡的假幣數量。
func fakeCoins(ctx context.Context, t *db.Tx, farmID int64) (int, error) {
	return inventory.GetQuantity(ctx, t, farmID, exploration.FakeCoin, "normal", "none")
}

// spendCoins 花掉 n 個假幣（farm 必須已鎖定）；回傳剩下幾個。
func spendCoins(ctx context.Context, t *db.Tx, farmID int64, n int) (left int, err error) {
	have, err := fakeCoins(ctx, t, farmID)
	if err != nil {
		return 0, err
	}
	ok := have >= n
	if ok {
		if ok, err = inventory.Remove(ctx, t, farmID, exploration.FakeCoin, n, "normal", "none"); err != nil {
			return 0, err
		}
	}
	if !ok {
		return 0, gameerr.New(gameerr.InsufficientItems, "假幣不足：需要 %d 個，背包只有 %d 個。", n, have)
	}
	return have - n, nil
}

// BlackMarket 黑市商人頁的資料。
func (s *GameService) BlackMarket(ctx context.Context, playerID int64) (BlackMarketView, error) {
	return inTx(ctx, s, func(t *db.Tx) (BlackMarketView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return BlackMarketView{}, err
		}
		v := BlackMarketView{CoinRate: exploration.FakeCoinRate()}
		if v.Coins, err = fakeCoins(ctx, t, farm.ID); err != nil {
			return BlackMarketView{}, err
		}
		if cost, rolls, ok := blackmarket.Guide(); ok {
			v.GuideCost, v.GuideRolls = cost, rolls
		}
		tool, err := settingsTool(ctx, t, farm.ID, blackmarket.ToolCode, false)
		if err != nil {
			return BlackMarketView{}, err
		}
		now := s.now()
		st := town.ParseShop(toolSettings(tool), now)
		for _, o := range blackmarket.Offers(now) {
			it := BlackMarketItem{Offer: o, Desc: blackMarketDesc(ctx, o), Left: st.Left(o.Code, o.Weekly)}
			if o.Weekly == 0 {
				if it.Owned, err = townOwned(ctx, t, farm.ID, o.Special); err != nil {
					return BlackMarketView{}, err
				}
			}
			v.Items = append(v.Items, it)
		}
		return v, nil
	})
}

// BuyFromBlackMarket 用假幣買 qty 個商品；piece 是藏寶圖碎片的方位（其他商品不用）。
func (s *GameService) BuyFromBlackMarket(ctx context.Context, playerID int64, code, piece string, qty int) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		now := s.now()
		o, ok := blackmarket.OfferOf(code, now)
		if !ok { // 稀有素材每週換一種：畫面停在上週時也會走到這裡
			return ActionResult{}, gameerr.NotFoundf("黑市商人現在沒有賣這個，請重新打開黑市商人頁。")
		}
		once := o.Weekly == 0
		if qty < 1 || qty > 1000 || (once && qty != 1) {
			return ActionResult{}, gameerr.Validationf("數量不正確。")
		}
		if _, known := treasure.PieceNames[piece]; o.Kind == town.KindPiece && !known {
			return ActionResult{}, gameerr.Validationf("請先選碎片的方位。")
		}
		if once {
			owned, err := townOwned(ctx, t, farm.ID, o.Special)
			if err != nil {
				return ActionResult{}, err
			}
			if owned {
				return ActionResult{}, gameerr.New(gameerr.AlreadyExists, "你已經有「%s」了。", o.Name)
			}
		} else {
			tool, err := settingsTool(ctx, t, farm.ID, blackmarket.ToolCode, true)
			if err != nil {
				return ActionResult{}, err
			}
			st := town.ParseShop(toolSettings(tool), now)
			if err := st.CheckWeekly(o.Special, o.Weekly, qty); err != nil {
				return ActionResult{}, err
			}
			st.Used[o.Code] += qty
			if err := saveSettingsTool(ctx, t, farm.ID, tool, blackmarket.ToolCode, st.Encode(), now); err != nil {
				return ActionResult{}, err
			}
		}
		need := o.Cost * qty
		left, err := spendCoins(ctx, t, farm.ID, need)
		if err != nil {
			return ActionResult{}, err
		}
		desc, msg := fmt.Sprintf("黑市商人：用 %d 個假幣買 %d 個%s", need, qty, o.Name), ""
		switch o.Kind {
		case town.KindItem:
			if err := s.ensureItemSpace(ctx, t, farm, o.Code, qty); err != nil { // 先扣假幣再檢查：假幣也佔素材背包
				return ActionResult{}, err
			}
			if err := inventory.Add(ctx, t, farm.ID, o.Code, qty, "normal", "none"); err != nil {
				return ActionResult{}, err
			}
			if err := codex.Register(ctx, t, farm.ID, o.Code, qty, "", now); err != nil { // 和探險帶回來的一樣登記圖鑑
				return ActionResult{}, err
			}
			msg = txf(ctx, "%s 用 %d 個假幣買到 %d 個%s（剩 %d 個假幣）。", o.Emoji, need, qty, txt(ctx, o.Name), left)
		case town.KindPiece:
			for range qty {
				if _, err := s.addPiece(ctx, t, farm, piece, now); err != nil {
					return ActionResult{}, err
				}
			}
			desc = fmt.Sprintf("黑市商人：用 %d 個假幣買 %d 片%s方碎片", need, qty, treasure.PieceNames[piece])
			msg = txf(ctx, "🧩 用 %d 個假幣買到 %d 片%s方碎片（剩 %d 個假幣）。", need, qty, pieceName(ctx, piece), left)
		case town.KindBadge:
			if _, err := grantCosmetic(ctx, t, farm.ID, cosmetics.KindBadge, o.Code, cosmetics.SourceMarket, now); err != nil {
				return ActionResult{}, err
			}
			desc = fmt.Sprintf("黑市商人：用 %d 個假幣買名牌「%s」", need, o.Name)
			msg = txf(ctx, "%s 用 %d 個假幣買到名牌「%s」（剩 %d 個假幣）。到「📛 名牌」裝備。", o.Emoji, need, txt(ctx, o.Name), left)
		case town.KindTitle:
			if err := titles.Grant(ctx, t, farm.ID, o.Code, cosmetics.SourceMarket, now); err != nil {
				return ActionResult{}, err
			}
			desc = fmt.Sprintf("黑市商人：用 %d 個假幣買稱號「%s」", need, o.Name)
			msg = txf(ctx, "%s 用 %d 個假幣買到稱號「%s」（剩 %d 個假幣）。到「🎖️ 稱號」選用。", o.Emoji, need, txt(ctx, o.Name), left)
		}
		if err := s.record(ctx, t, farm, rules.EvExchange, desc, rec{ItemCode: exploration.FakeCoin, Quantity: need}); err != nil {
			return ActionResult{}, err
		}
		return result(msg, farm.Gold, 0, o.Code, qty), nil
	})
}

// payGuide 賄賂嚮導：扣假幣並寫交易紀錄，回傳這趟多抽幾份（farm 必須已鎖定）。
func (s *GameService) payGuide(ctx context.Context, t *db.Tx, farm *models.Farm, areaName string) (rolls, cost int, err error) {
	cost, rolls, ok := blackmarket.Guide()
	if !ok {
		return 0, 0, gameerr.Validationf("現在不能賄賂嚮導，請取消後再出發。")
	}
	if _, err := spendCoins(ctx, t, farm.ID, cost); err != nil {
		return 0, 0, err
	}
	return rolls, cost, s.record(ctx, t, farm, rules.EvExchange,
		fmt.Sprintf("賄賂嚮導：%s，用 %d 個假幣多抽 %d 份", areaName, cost, rolls), rec{ItemCode: exploration.FakeCoin, Quantity: cost})
}

// blackMarketGuide 介紹網站的黑市商人與賄賂嚮導。稀有素材每週輪替，所以寫成一列，輪替的素材另外列出。
func blackMarketGuide() map[string]any {
	offers, materials := []map[string]any{}, []string{}
	for _, o := range blackmarket.Offers(time.Now()) {
		name := o.Emoji + " " + o.Name
		if slices.Contains(blackmarket.Materials, o.Code) {
			name = "💎 稀有素材"
		}
		offers = append(offers, map[string]any{"name": name, "kind": o.Kind, "cost": o.Cost, "weekly": o.Weekly})
	}
	for _, code := range blackmarket.Materials {
		materials = append(materials, exploration.MaterialName(code))
	}
	cost, rolls, ok := blackmarket.Guide()
	if !ok {
		cost, rolls = 0, 0
	}
	return map[string]any{"offers": offers, "materials": materials, "guide_cost": cost, "guide_rolls": rolls}
}
