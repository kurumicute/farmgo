package services

// 黑市商人與賄賂嚮導（2027-01-02）：每週限量、碎片方位、名牌與稱號、假幣不夠時什麼都不動，以及探險多抽的份數。

import (
	"strings"
	"testing"

	"farmgm/internal/game/blackmarket"
	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/town"
)

func (e *env) blackMarket(pid int64) BlackMarketView {
	e.t.Helper()
	return must[BlackMarketView](e.t)(e.s.BlackMarket(e.ctx, pid))
}

func (e *env) coinsSpent() int {
	e.t.Helper()
	return e.scalar(`SELECT coalesce(sum(quantity), 0)::int FROM game_transactions
		WHERE event_type = 'exchange' AND item_code = 'fake_coin' AND gold_delta = 0`)
}

func TestBlackMarketWeeklyItems(t *testing.T) {
	e := setup(t)
	pid := e.explorer()
	e.give(pid, exploration.FakeCoin, 60)
	v := e.blackMarket(pid)
	if v.Coins != 60 || v.CoinRate != 100 || len(v.Items) != 6 || v.Items[1].Left != 3 || v.GuideCost != 3 {
		t.Fatalf("%+v", v)
	}
	gold := e.gold(pid)
	e.ok(e.s.BuyFromBlackMarket(e.ctx, pid, exploration.AmberSeed, "", 2))
	if e.itemQty(pid, exploration.AmberSeed) != 2 || e.itemQty(pid, exploration.FakeCoin) != 56 {
		t.Fatal(e.itemQty(pid, exploration.AmberSeed), e.itemQty(pid, exploration.FakeCoin))
	}
	_, err := e.s.BuyFromBlackMarket(e.ctx, pid, exploration.AmberSeed, "", 2)
	wantMsg(t, err, gameerr.Validation, "這週還能換 1 個")
	e.ok(e.s.BuyFromBlackMarket(e.ctx, pid, exploration.AmberSeed, "", 1))
	_, err = e.s.BuyFromBlackMarket(e.ctx, pid, exploration.AmberSeed, "", 1)
	wantMsg(t, err, gameerr.Validation, "已經換滿 3 個")
	// 稀有素材：只賣這一週的那一種
	now := e.clock.Now()
	material := blackmarket.WeekMaterial(now)
	e.ok(e.s.BuyFromBlackMarket(e.ctx, pid, material, "", 1))
	if e.itemQty(pid, material) != 1 {
		t.Fatal(material)
	}
	for _, code := range blackmarket.Materials {
		if code != material {
			_, err = e.s.BuyFromBlackMarket(e.ctx, pid, code, "", 1)
			wantMsg(t, err, gameerr.NotFound, "沒有賣這個")
		}
	}
	for _, qty := range []int{0, -1, 1001} {
		_, err = e.s.BuyFromBlackMarket(e.ctx, pid, exploration.MoonSeed, "", qty)
		wantMsg(t, err, gameerr.Validation, "數量不正確")
	}
	// 測試時鐘是 2026-01-01（週四）：四天後是下週一，次數重置、素材換一種
	e.clock.Advance(4 * 86400)
	v = e.blackMarket(pid)
	if v.Items[1].Left != 3 || v.Items[3].Left != 1 || v.Items[3].Code == material {
		t.Fatalf("%+v", v.Items)
	}
	// 花掉的假幣都記在交易紀錄，金幣不變
	if spent := e.coinsSpent(); spent != 3*2+8 || e.itemQty(pid, exploration.FakeCoin) != 60-spent || e.gold(pid) != gold {
		t.Fatal(spent, e.gold(pid))
	}
	e.invariant()
}

func TestBlackMarketPiecesAndKeepsakes(t *testing.T) {
	e := setup(t)
	pid := e.explorer()
	e.give(pid, exploration.FakeCoin, 150)
	_, err := e.s.BuyFromBlackMarket(e.ctx, pid, town.PieceCode, "", 1)
	wantMsg(t, err, gameerr.Validation, "方位")
	r := e.ok(e.s.BuyFromBlackMarket(e.ctx, pid, town.PieceCode, "n", 1))
	if !strings.Contains(r.Message, "北方碎片") {
		t.Fatal(r.Message)
	}
	e.ok(e.s.BuyFromBlackMarket(e.ctx, pid, town.PieceCode, "s", 1))
	_, err = e.s.BuyFromBlackMarket(e.ctx, pid, town.PieceCode, "e", 1) // 四個方位共用每週 2 片
	wantMsg(t, err, gameerr.Validation, "換滿")
	if tv := must[TreasureView](t)(e.s.TreasureMap(e.ctx, pid)); tv.Pieces["n"] != 1 || tv.Pieces["s"] != 1 || tv.Pieces["e"] != 0 {
		t.Fatalf("%+v", tv.Pieces)
	}
	// 建設點商店的每週次數分開算
	if st := e.townShop(pid); st.Specials[3].Code != town.PieceCode || st.Specials[3].Left != st.Specials[3].Weekly {
		t.Fatalf("%+v", st.Specials[3])
	}
	_, err = e.s.BuyFromBlackMarket(e.ctx, pid, blackmarket.BadgeCode, "", 2)
	wantMsg(t, err, gameerr.Validation, "數量不正確")
	e.ok(e.s.BuyFromBlackMarket(e.ctx, pid, blackmarket.BadgeCode, "", 1))
	e.ok(e.s.BuyFromBlackMarket(e.ctx, pid, blackmarket.Title, "", 1))
	e.give(pid, exploration.FakeCoin, 200)
	for _, code := range []string{blackmarket.BadgeCode, blackmarket.Title} {
		_, err = e.s.BuyFromBlackMarket(e.ctx, pid, code, "", 1)
		wantMsg(t, err, gameerr.AlreadyExists, "已經有")
	}
	v := e.blackMarket(pid)
	if v.Coins != 150+200-8-40-100 || !v.Items[4].Owned || !v.Items[5].Owned {
		t.Fatalf("%+v", v)
	}
	owned := false
	for _, b := range must[BadgeView](t)(e.s.Badges(e.ctx, pid)).Items {
		owned = owned || b.Code == blackmarket.BadgeCode && b.Owned && b.Source == cosmetics.SourceMarket && b.Price == 0
	}
	if !owned {
		t.Fatal("名牌頁要看得到黑市熟客")
	}
	if _, err := e.p.SetTitle(e.ctx, pid, blackmarket.Title); err != nil {
		t.Fatal(err)
	}
	if TitleSource(cosmetics.SourceMarket) != "黑市商人" || cosmetics.SourceNames[cosmetics.SourceMarket] != "黑市商人" {
		t.Fatal(TitleSource(cosmetics.SourceMarket))
	}
	e.invariant()
}

// 假幣不夠、素材背包放不下：整筆取消，不扣假幣也不扣次數。
func TestBlackMarketRollsBack(t *testing.T) {
	e := setup(t)
	pid := e.explorer()
	e.give(pid, exploration.FakeCoin, 3)
	_, err := e.s.BuyFromBlackMarket(e.ctx, pid, exploration.MoonSeed, "", 1)
	wantMsg(t, err, gameerr.InsufficientItems, "假幣不足：需要 4 個，背包只有 3 個")
	if v := e.blackMarket(pid); v.Coins != 3 || v.Items[2].Left != 3 || e.coinsSpent() != 0 {
		t.Fatalf("%+v", v)
	}
	old := exploration.MaterialBagCapacity
	t.Cleanup(func() { exploration.MaterialBagCapacity = old })
	exploration.MaterialBagCapacity = 10
	e.give(pid, "stone", 20)
	_, err = e.s.BuyFromBlackMarket(e.ctx, pid, exploration.AmberSeed, "", 1)
	wantMsg(t, err, gameerr.WarehouseFull, "素材背包空間不足")
	if v := e.blackMarket(pid); v.Coins != 3 || v.Items[1].Left != 3 || e.coinsSpent() != 0 {
		t.Fatalf("%+v", v)
	}
	e.invariant()
}

// 同時按很多次：名牌只會買到一次，假幣只扣一次。
func TestBlackMarketConcurrentBuy(t *testing.T) {
	e := setup(t)
	pid := e.explorer()
	e.give(pid, exploration.FakeCoin, 200)
	if ok, errs := race(t, 5, func(int) (ActionResult, error) {
		return e.s.BuyFromBlackMarket(e.ctx, pid, blackmarket.BadgeCode, "", 1)
	}); ok != 1 || errs != 4 {
		t.Fatal(ok, errs)
	}
	if n := e.itemQty(pid, exploration.FakeCoin); n != 160 {
		t.Fatal(n)
	}
}

func TestBlackMarketSettings(t *testing.T) {
	e := setup(t)
	pid := e.explorer()
	e.give(pid, exploration.FakeCoin, 50)
	e.mustFeature(blackmarket.ConfigKey, featurecfg.Value{"piece_cost": 0, "amber_cost": 5, "amber_weekly": 1, "guide_cost": 0})
	v := e.blackMarket(pid)
	if len(v.Items) != 5 || v.Items[0].Code != exploration.AmberSeed || v.Items[0].Cost != 5 || v.Items[0].Left != 1 || v.GuideCost != 0 {
		t.Fatalf("%+v", v)
	}
	_, err := e.s.BuyFromBlackMarket(e.ctx, pid, town.PieceCode, "n", 1)
	wantMsg(t, err, gameerr.NotFound, "沒有賣這個")
	_, err = e.x.ExploreGuided(e.ctx, pid, "grassland", true)
	wantMsg(t, err, gameerr.Validation, "不能賄賂嚮導")
	e.mustFeature(blackmarket.ConfigKey, featurecfg.Value{"enabled": 0})
	if v = e.blackMarket(pid); len(v.Items) != 0 || v.GuideCost != 0 || e.overview(pid).GuideCost != 0 {
		t.Fatalf("%+v", v)
	}
}

// 賄賂嚮導：出發時扣假幣、多抽 1 份；假幣不夠、已經在探險時不扣。
func TestGuideAddsOneRoll(t *testing.T) {
	e := setup(t)
	pid := e.explorer()
	_, err := e.x.ExploreGuided(e.ctx, pid, "grassland", true)
	wantMsg(t, err, gameerr.InsufficientItems, "假幣不足：需要 3 個，背包只有 0 個")
	if e.overview(pid).Trip != nil {
		t.Fatal("假幣不夠不能出發")
	}
	e.give(pid, exploration.FakeCoin, 7)
	if ov := e.overview(pid); ov.Coins != 7 || ov.GuideCost != 3 || ov.GuideRolls != 1 {
		t.Fatalf("%+v", ov)
	}
	trip := must[ExploreOutcome](t)(e.x.ExploreGuided(e.ctx, pid, "grassland", true)).Trip
	// 亂數固定 0：草原每份 2 個木材，平常 3 份共 6 個
	if trip.GuideRolls != 1 || trip.GuideCost != 3 || e.itemQty(pid, exploration.FakeCoin) != 4 ||
		e.scalar(`SELECT count(*) FROM exploration_logs WHERE rewards::text = '{"wood": 8, "sawdust": 2}'`) != 1 {
		t.Fatalf("%+v", trip)
	}
	if trip.DurationSeconds != exploration.Areas["grassland"].DurationSeconds {
		t.Fatal("賄賂嚮導不能改變探險時間")
	}
	_, err = e.x.ExploreGuided(e.ctx, pid, "grassland", true)
	wantMsg(t, err, gameerr.Validation, "一次只能去一個區域")
	if e.itemQty(pid, exploration.FakeCoin) != 4 || e.coinsSpent() != 3 {
		t.Fatal("沒有出發不能扣假幣")
	}
	e.invariant()
}

func TestGuideWorksInRuins(t *testing.T) {
	e := setup(t)
	smallStages(t)
	pid := e.explorer()
	e.setFarm(pid, "level", 4)
	e.give(pid, exploration.FakeCoin, 3)
	_, err := e.x.ExploreGuided(e.ctx, pid, "ruins", true) // 遺跡還沒修好
	wantMsg(t, err, gameerr.Validation, "還沒修好")
	if e.itemQty(pid, exploration.FakeCoin) != 3 {
		t.Fatal("沒有進去不能扣假幣")
	}
	e.repair(pid)
	r := must[ExploreOutcome](t)(e.x.ExploreGuided(e.ctx, pid, "ruins", true)).Reward
	if r.GuideRolls != 1 || r.GuideCost != 3 || r.Items[0].Quantity != 3*(4+1+1) || e.itemQty(pid, exploration.FakeCoin) != 0 {
		t.Fatalf("%+v", r)
	}
}
