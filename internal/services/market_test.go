package services

// 玩家市集與借花粉（Go 版新增，2026-12-18）：開店、上架、購買（金幣守恆、價格上限、每日上限、24 小時不能轉賣）、
// 到期與取回、雜交種子的受贈標記、總覽翻頁與群組排序、借花粉的群組範圍與結果。

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/market"
	"farmgm/internal/game/seedlab"
)

// trader 建立 Lv.5、農場建立滿 10 天、有 1,000,000 金幣與種子實驗室的玩家。
func (e *env) trader(name string, groupID int64) int64 {
	e.t.Helper()
	pid := e.labOwner(name, groupID)
	e.exec("UPDATE farms SET created_at = $2 WHERE player_id = $1", pid, e.clock.Now().Add(-10*24*time.Hour))
	return pid
}

func (e *env) farmID(pid int64) int64 {
	e.t.Helper()
	return int64(e.scalar("SELECT id FROM farms WHERE player_id = $1", pid))
}

// putSeed 直接放一顆特殊種子到種子庫（breeder 是培育者的玩家，0 = 沒有紀錄）。
func (e *env) putSeed(pid int64, crop string, breeder int64, noClone bool) int64 {
	e.t.Helper()
	var b any
	if breeder != 0 {
		b = e.farmID(breeder)
	}
	return int64(e.scalar(`INSERT INTO lab_seeds (farm_id, breeder_farm_id, crop_code, gene_growth, gene_yield, gene_quality,
		gene_mutation, generation, mutation, status, no_clone, created_at, updated_at)
		VALUES ($1, $2, $3, 2, 2, 1, 1, 2, 'none', 'stored', $4, now(), now()) RETURNING id::int`, e.farmID(pid), b, crop, noClone))
}

func (e *env) sellable(pid int64, kind, code string) MarketSellable {
	e.t.Helper()
	for _, x := range must[[]MarketSellable](e.t)(e.s.MarketSellables(e.ctx, pid, kind)) {
		if strings.Contains(x.Key, "|"+code+"|") || strings.HasSuffix(x.Key, "|"+code) {
			return x
		}
	}
	e.t.Fatalf("沒有可以上架的 %s %s", kind, code)
	return MarketSellable{}
}

func (e *env) myShop(pid int64) MyMarketShopView {
	e.t.Helper()
	return must[MyMarketShopView](e.t)(e.s.MyMarketShop(e.ctx, pid))
}

func TestMarketShopListAndBuy(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	seller, buyer := e.trader("阿明", g), e.trader("阿華", g)
	cfg := market.Current()

	// 開店：等級與天數門檻、開店費
	newbie := e.labOwner("新手", g)
	_, err := e.s.OpenMarketShop(e.ctx, newbie)
	wantMsg(t, err, gameerr.Validation, "建立滿")
	before := e.gold(seller)
	e.ok(e.s.OpenMarketShop(e.ctx, seller))
	if e.gold(seller) != before-cfg.OpenGold {
		t.Fatal("開店費")
	}
	v := e.myShop(seller)
	if !v.Exists || !strings.HasSuffix(v.Title, "的賣場") || v.Slots != 3 || v.UpgradeCost != 50_000 {
		t.Fatalf("%+v", v)
	}
	_, err = e.s.OpenMarketShop(e.ctx, seller)
	wantMsg(t, err, gameerr.Validation, "已經有賣場")

	// 標題消毒、每天一次
	e.ok(e.s.SetMarketTitle(e.ctx, seller, "@everyone **好康**\nhttps://x.com 水晶<:a:123>"))
	if v = e.myShop(seller); v.Title != "everyone 好康 水晶" {
		t.Fatalf("%q", v.Title)
	}
	_, err = e.s.SetMarketTitle(e.ctx, seller, "再改一次")
	wantMsg(t, err, gameerr.Validation, "今天已經改過")

	// 上架水晶：價格上限、不收擺攤費、物品移出背包
	e.give(seller, "crystal", 5)
	sell := e.sellable(seller, "material", "crystal")
	if sell.Ref != 15_000 || sell.MaxPrice != 75_000 || sell.Qty != 5 {
		t.Fatalf("%+v", sell)
	}
	_, err = e.s.ListOnMarket(e.ctx, seller, sell.Key, 2, 75_001)
	wantMsg(t, err, gameerr.Validation, "最高 75,000")
	before = e.gold(seller)
	e.ok(e.s.ListOnMarket(e.ctx, seller, sell.Key, 4, 50_000))
	if fee := cfg.ListFee(200_000); fee != 0 || e.gold(seller) != before || e.qty(seller, "crystal") != 1 { // 擺攤費 2026-12-18 拿掉
		t.Fatalf("擺攤費 %d、金幣 %d、剩 %d", fee, before-e.gold(seller), e.qty(seller, "crystal"))
	}

	// 購買：不能買自己的、數量不夠、金幣守恆
	listing := e.myShop(seller).Active[0]
	_, err = e.s.BuyFromMarket(e.ctx, seller, listing.ListingID, 1)
	wantMsg(t, err, gameerr.Validation, "自己")
	_, err = e.s.BuyFromMarket(e.ctx, buyer, listing.ListingID, 5)
	wantMsg(t, err, gameerr.Validation, "只剩 4")
	e.clock.Advance(1)
	sb, bb := e.gold(seller), e.gold(buyer)
	e.ok(e.s.BuyFromMarket(e.ctx, buyer, listing.ListingID, 2))
	paid, got := bb-e.gold(buyer), e.gold(seller)-sb
	if paid != 100_000 || got != 95_000 || paid-got != cfg.TradeFee(100_000) || e.qty(buyer, "crystal") != 2 {
		t.Fatalf("付 %d、實拿 %d", paid, got)
	}
	// 同一對玩家每天 15 萬：再買 1 個（5 萬）剛好到上限，再多就拒絕
	e.ok(e.s.BuyFromMarket(e.ctx, buyer, listing.ListingID, 1))
	_, err = e.s.BuyFromMarket(e.ctx, buyer, listing.ListingID, 1)
	wantMsg(t, err, gameerr.Validation, "成交總額最多 150,000")

	// 賣出通知：賣家打開賣場後標成已看過
	ov := must[MarketOverview](t)(e.s.MarketOverview(e.ctx, seller, MarketQuery{Filter: MarketFilterAll, Page: 0}))
	if ov.UnseenSales != 2 {
		t.Fatalf("%+v", ov)
	}
	if v = e.myShop(seller); len(v.NewSales) != 2 || v.TodayCount != 2 || v.TodayNet != 142_500 || v.TodayFee != 7_500 {
		t.Fatalf("%+v", v)
	}
	if ov = must[MarketOverview](t)(e.s.MarketOverview(e.ctx, seller, MarketQuery{Filter: MarketFilterAll, Page: 0})); ov.UnseenSales != 0 {
		t.Fatal("看過之後不再提示")
	}

	// 24 小時內買到的不能再上架
	e.ok(e.s.OpenMarketShop(e.ctx, buyer))
	if s := e.sellable(buyer, "material", "crystal"); s.Qty != 0 || s.Locked != 3 {
		t.Fatalf("%+v", s)
	}
	_, err = e.s.ListOnMarket(e.ctx, buyer, "material|crystal|normal|none", 1, 100)
	wantMsg(t, err, gameerr.Validation, "24 小時")

	// 到期：剩下的放在待取回，取回後回到背包；休息中的賣場別人看不到
	e.clock.Advance((time.Duration(cfg.ListHours)*time.Hour + time.Minute).Seconds())
	if v = e.myShop(seller); len(v.Active) != 0 || len(v.Pending) != 1 || v.Pending[0].QtyLeft != 1 {
		t.Fatalf("%+v", v)
	}
	e.ok(e.s.CollectListings(e.ctx, seller))
	if e.qty(seller, "crystal") != 2 || len(e.myShop(seller).Pending) != 0 {
		t.Fatal("取回")
	}
	_, err = e.s.CollectListings(e.ctx, seller)
	wantMsg(t, err, gameerr.Validation, "沒有可以取回")
	if s := e.sellable(buyer, "material", "crystal"); s.Qty != 3 {
		t.Fatalf("24 小時後可以上架：%+v", s)
	}

	// 下架：擺攤費不退、物品直接取回
	e.ok(e.s.ListOnMarket(e.ctx, seller, sell.Key, 2, 100))
	id := e.myShop(seller).Active[0].ListingID
	e.ok(e.s.ToggleMarketShop(e.ctx, seller))
	_, err = e.s.BuyFromMarket(e.ctx, buyer, id, 1)
	wantMsg(t, err, gameerr.Validation, "休息中")
	if r := e.ok(e.s.CancelListing(e.ctx, seller, id)); strings.Contains(r.Message, "擺攤費") { // 沒付過就不提
		t.Fatal(r.Message)
	}
	if e.qty(seller, "crystal") != 2 {
		t.Fatal("下架取回")
	}

	// 交易類型不算淨賺金幣
	if n := e.scalar(`SELECT count(*)::int FROM game_transactions WHERE event_type IN ('market_shop', 'market_list_fee',
		'market_sale', 'market_purchase')`); n < 6 {
		t.Fatal(n)
	}
}

func TestMarketBuyerLimitsAndUpgrade(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	seller, buyer := e.trader("阿明", g), e.trader("阿華", g)
	// 等級門檻（賣家降級後買家就買不到）
	e.ok(e.s.OpenMarketShop(e.ctx, seller))
	e.give(seller, "wood", 10)
	e.ok(e.s.ListOnMarket(e.ctx, seller, "material|wood|normal|none", 10, 10))
	id := e.myShop(seller).Active[0].ListingID
	e.exec("UPDATE farms SET level = 4 WHERE player_id = $1", seller)
	_, err := e.s.BuyFromMarket(e.ctx, buyer, id, 1)
	wantMsg(t, err, gameerr.Validation, "Lv.5")
	e.exec("UPDATE farms SET level = 5 WHERE player_id = $1", seller)
	// 金幣不足
	e.setGold(buyer, 5)
	_, err = e.s.BuyFromMarket(e.ctx, buyer, id, 1)
	wantKind(t, err, gameerr.InsufficientGold)

	// 升級：格數 +2、滿了不能再上架
	for range 2 {
		e.give(seller, "stone", 1)
		e.ok(e.s.ListOnMarket(e.ctx, seller, "material|stone|normal|none", 1, 10))
	}
	e.give(seller, "herb", 1)
	_, err = e.s.ListOnMarket(e.ctx, seller, "material|herb|normal|none", 1, 10)
	wantMsg(t, err, gameerr.Validation, "賣場已滿")
	e.ok(e.s.UpgradeMarketShop(e.ctx, seller))
	if v := e.myShop(seller); v.Level != 2 || v.Slots != 5 || v.UpgradeCost != 940_000 { // 方案 B
		t.Fatalf("%+v", v)
	}
	e.ok(e.s.ListOnMarket(e.ctx, seller, "material|herb|normal|none", 1, 10))
	// 不能賣的東西：假幣、消耗品
	e.give(seller, "fake_coin", 1)
	_, err = e.s.ListOnMarket(e.ctx, seller, "material|fake_coin|normal|none", 1, 10)
	wantMsg(t, err, gameerr.Validation, "不能在市集賣")
}

func TestMarketHybridSeedsAreGifted(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	breeder, buyer := e.trader("阿明", g), e.trader("阿華", g)
	e.ok(e.s.OpenMarketShop(e.ctx, breeder))
	// 同款的 3 顆黃金穀物種子一起上架；最高價 = 作物基本售價 × 5。世代、培育者不同也算同款（2026-12-24）
	e.putSeed(breeder, "golden_grain", breeder, false)
	old := e.putSeed(breeder, "golden_grain", breeder, false)
	e.putSeed(breeder, "golden_grain", 0, false)
	e.exec("UPDATE lab_seeds SET generation = generation + 3 WHERE id = $1", old)
	other := e.putSeed(breeder, "golden_grain", breeder, false) // 基因不同：不是同款
	e.exec("UPDATE lab_seeds SET gene_yield = gene_yield + 1 WHERE id = $1", other)
	var s MarketSellable
	for _, x := range must[[]MarketSellable](t)(e.s.MarketSellables(e.ctx, breeder, "seed")) {
		if x.Qty == 3 {
			s = x
		}
	}
	price := e.scalar("SELECT sell_price FROM crop_types WHERE code = 'golden_grain'")
	if s.Qty != 3 || s.MaxPrice != price*5 || strings.Contains(s.Name, "代") || s.Seed.Breeder != "" { // 混了不同培育者：不寫是誰培育的
		t.Fatalf("%+v（售價 %d）", s, price)
	}
	_, err := e.s.ListOnMarket(e.ctx, breeder, s.Key, 4, 100)
	wantMsg(t, err, gameerr.Validation, "只有 3 顆")
	e.ok(e.s.ListOnMarket(e.ctx, breeder, s.Key, 3, 100))
	if n := e.scalar("SELECT count(*)::int FROM lab_seeds WHERE status = 'listed'"); n != 3 {
		t.Fatal(n)
	}
	if st := e.scalar("SELECT CASE status WHEN 'stored' THEN 1 ELSE 0 END FROM lab_seeds WHERE id = $1", other); st != 1 {
		t.Fatal("不同款的不會被上架")
	}
	// 市集買到的雜交種子只能種下或再上架：不能育苗、雜交、突變研究、分享、開放借花粉（2026-12-18 使用者要求）
	id := e.myShop(breeder).Active[0].ListingID
	e.ok(e.s.BuyFromMarket(e.ctx, buyer, id, 2))
	got := e.labSeed(buyer, "golden_grain")
	if !got.NoClone || !got.MarketLocked || got.BreederID != e.farmID(breeder) || got.Breeder == "" {
		t.Fatalf("%+v", got)
	}
	var second int64
	for _, x := range must[SeedLabView](t)(e.s.SeedLab(e.ctx, buyer)).Seeds {
		if x.ID != got.ID {
			second = x.ID
		}
	}
	e.setInv(buyer, "crystal", "normal", "none", 10)
	for _, f := range []func() (ActionResult, error){
		func() (ActionResult, error) { return e.s.StartClone(e.ctx, buyer, got.ID, 1, false) },
		func() (ActionResult, error) { return e.s.StartCross(e.ctx, buyer, got.ID, second, false, false, "") },
		func() (ActionResult, error) { return e.s.StartMutation(e.ctx, buyer, got.ID, false) },
		func() (ActionResult, error) { return e.s.ShareLabSeed(e.ctx, g, buyer, got.ID, breeder) },
		func() (ActionResult, error) { return e.s.SetPollen(e.ctx, buyer, got.ID, true, 0) },
	} {
		_, err := f()
		wantMsg(t, err, gameerr.Validation, "只能種下或再上架")
	}
	e.ok(e.s.PlantLabSeed(e.ctx, buyer, got.ID, 1)) // 可以種下
	// 分享給別人的雜交種子是受贈；一般特殊種子不是
	third := e.trader("小華", g)
	hy := e.putSeed(breeder, "golden_grain", breeder, false)
	wheat := e.putSeed(breeder, "wheat", breeder, false)
	e.ok(e.s.ShareLabSeed(e.ctx, g, breeder, hy, third))
	e.ok(e.s.ShareLabSeed(e.ctx, g, breeder, wheat, third))
	if e.scalar("SELECT no_clone::int FROM lab_seeds WHERE id = $1", hy) != 1 ||
		e.scalar("SELECT no_clone::int FROM lab_seeds WHERE id = $1", wheat) != 0 {
		t.Fatal("分享的受贈標記")
	}
	// 別人送的雜交種子只能種下或再分享：不能育苗、雜交（當母本或父本）、突變研究、上架、開放借花粉（2026-12-18 使用者要求）
	gift := must[SeedLabView](t)(e.s.SeedLab(e.ctx, third))
	var giftView LabSeedView
	for _, x := range gift.Seeds {
		if x.ID == hy {
			giftView = x
		}
	}
	if !giftView.NoClone || giftView.MarketLocked {
		t.Fatalf("%+v", giftView)
	}
	e.setInv(third, "crystal", "normal", "none", 10)
	e.ok(e.s.OpenMarketShop(e.ctx, third))
	for _, f := range []func() (ActionResult, error){
		func() (ActionResult, error) { return e.s.StartClone(e.ctx, third, hy, 1, false) },
		func() (ActionResult, error) { return e.s.StartCross(e.ctx, third, hy, wheat, false, false, "") },
		func() (ActionResult, error) { return e.s.StartCross(e.ctx, third, wheat, hy, false, false, "") },
		func() (ActionResult, error) { return e.s.StartMutation(e.ctx, third, hy, false) },
		func() (ActionResult, error) { return e.s.SetPollen(e.ctx, third, hy, true, 0) },
		func() (ActionResult, error) {
			return e.s.ListOnMarket(e.ctx, third, "seed|"+strconv.FormatInt(hy, 10), 1, 100)
		},
	} {
		_, err := f()
		wantMsg(t, err, gameerr.Validation, "只能種下或再分享")
	}
	for _, x := range must[[]MarketSellable](t)(e.s.MarketSellables(e.ctx, third, "seed")) {
		if strings.Contains(x.Key, strconv.FormatInt(hy, 10)) {
			t.Fatalf("受贈的雜交種子不能出現在上架清單：%+v", x)
		}
	}
	e.ok(e.s.ShareLabSeed(e.ctx, g, third, hy, buyer)) // 可以再分享
	e.ok(e.s.PlantLabSeed(e.ctx, buyer, hy, 2))        // 可以種下（第 1 格已經種了市集買的）
}

func TestChildNoClone(t *testing.T) {
	gifted := ParentFlag{"golden_grain", true}
	own := ParentFlag{"golden_grain", false}
	corn := ParentFlag{"corn", false}
	for _, c := range []struct {
		child   string
		parents []ParentFlag
		want    bool
	}{
		{"golden_grain", []ParentFlag{gifted, own}, true},   // 同品種改良：任一親本受贈
		{"golden_grain", []ParentFlag{own, own}, false},     // 自己的
		{"golden_grain", []ParentFlag{gifted, corn}, true},  // 雜交失敗得到母本品種
		{"gear_melon", []ParentFlag{gifted, corn}, false},   // 二代雜交：新的作物算自己培育的
		{"corn", []ParentFlag{corn, {"corn", true}}, false}, // 一般作物沒有受贈
	} {
		if got := ChildNoClone(c.child, c.parents...); got != c.want {
			t.Errorf("%s %+v：%v", c.child, c.parents, got)
		}
	}
	if !seedlab.IsHybrid("golden_grain") || seedlab.IsHybrid("corn") {
		t.Fatal("雜交作物判斷")
	}
}

func TestMarketOverviewPagingAndGroups(t *testing.T) {
	e := setup(t)
	home, away := e.group("主群組"), e.group("別的群組")
	viewer := e.trader("看的人", home)
	open := func(name string, gid int64) {
		pid := e.trader(name, gid)
		e.ok(e.s.OpenMarketShop(e.ctx, pid))
		e.give(pid, "wood", 1)
		e.ok(e.s.ListOnMarket(e.ctx, pid, "material|wood|normal|none", 1, 100))
	}
	for i := range 3 {
		open(fmt.Sprintf("本群組%d", i), home)
	}
	for i := range 23 {
		open(fmt.Sprintf("別群組%02d", i), away)
	}
	svc := e.s.InGroupContext(&home)
	ov := must[MarketOverview](t)(svc.MarketOverview(e.ctx, viewer, MarketQuery{Filter: MarketFilterAll, Page: 0}))
	if ov.Total != 26 || ov.Pages != 3 || len(ov.Offers) != 10 || ov.OpenShops != 26 || ov.GroupShops != 3 {
		t.Fatalf("%+v", ov)
	}
	for i, x := range ov.Offers { // 同樣的商品、同價：先上架的在前，本群組的先開店
		if x.SameGroup != (i < 3) || x.Again != (i > 0) || x.Mine {
			t.Fatalf("%d %+v", i, x)
		}
	}
	last := must[MarketOverview](t)(svc.MarketOverview(e.ctx, viewer, MarketQuery{Filter: MarketFilterAll, Page: 9}))
	if last.Page != 2 || len(last.Offers) != 6 || last.Offers[0].Again {
		t.Fatalf("超過最後一頁時退到最後一頁：%+v", last)
	}
	grp := must[MarketOverview](t)(svc.MarketOverview(e.ctx, viewer, MarketQuery{Filter: MarketFilterGroup, Page: 0}))
	if grp.Total != 3 || grp.Pages != 1 {
		t.Fatalf("%+v", grp)
	}
	if m := must[MarketOverview](t)(svc.MarketOverview(e.ctx, viewer, MarketQuery{Filter: MarketFilterCrop, Page: 0})); m.Total != 0 {
		t.Fatalf("%+v", m)
	}
	// 別的群組的賣場也看得到、買得到
	away0 := ov.Offers[3]
	shop := must[MarketShopView](t)(svc.MarketShopDetail(e.ctx, viewer, away0.FarmID))
	e.ok(svc.BuyFromMarket(e.ctx, viewer, shop.Items[0].ListingID, 1))
	if n := e.scalar("SELECT count(*)::int FROM market_trades WHERE group_id = $1", home); n != 1 {
		t.Fatal("成交紀錄記下買家所在的群組")
	}
}

func TestPollenLending(t *testing.T) {
	e := setup(t)
	home, other := e.group("主群組"), e.group("別的群組")
	borrower, lender := e.trader("阿華", home), e.trader("阿明", home)
	stranger := e.trader("陌生人", other)
	cfg := market.Current()
	e.s.LabRng = func() float64 { return 0 } // 一定成功

	corn := e.putSeed(lender, "corn", lender, false)
	e.exec("UPDATE lab_seeds SET mutation = 'giant' WHERE id = $1", corn)
	price := e.scalar("SELECT sell_price FROM crop_types WHERE code = 'corn'")
	_, err := e.s.SetPollen(e.ctx, lender, corn, true, price*cfg.PollenFeeX+1)
	wantMsg(t, err, gameerr.Validation, "謝禮")
	e.ok(e.s.SetPollen(e.ctx, lender, corn, true, 100))
	far := e.putSeed(stranger, "corn", stranger, false)
	e.ok(e.s.SetPollen(e.ctx, stranger, far, true, 0))

	// 只列出有共同群組的玩家
	offers := must[[]PollenOfferView](t)(e.s.InGroupContext(&home).PollenOffers(e.ctx, borrower))
	if len(offers) != 1 || offers[0].SeedID != corn || offers[0].GroupName != "主群組" || offers[0].Total() != 100+200+10 {
		t.Fatalf("%+v", offers)
	}
	wheat := e.putSeed(borrower, "wheat", borrower, false)
	_, err = e.s.StartPollenCross(e.ctx, borrower, wheat, far, false, false, "")
	wantMsg(t, err, gameerr.Validation, "沒有共同的群組")

	// 借用：借的人付 310，出借的人收 100
	bb, lb := e.gold(borrower), e.gold(lender)
	e.ok(e.s.InGroupContext(&home).StartPollenCross(e.ctx, borrower, wheat, corn, false, false, ""))
	if bb-e.gold(borrower) != 310 || e.gold(lender)-lb != 100 {
		t.Fatalf("借的人付 %d、出借的人收 %d", bb-e.gold(borrower), e.gold(lender)-lb)
	}
	if e.scalar("SELECT CASE status WHEN 'stored' THEN 1 ELSE 0 END FROM lab_seeds WHERE id = $1", corn) != 1 {
		t.Fatal("出借的種子不會被用掉")
	}
	// 同一對玩家每天 1 次
	wheat2 := e.putSeed(borrower, "wheat", borrower, false)
	e.exec("UPDATE seed_labs SET extra_slots = 2 WHERE farm_id = $1", e.farmID(borrower))
	_, err = e.s.StartPollenCross(e.ctx, borrower, wheat2, corn, false, false, "")
	wantMsg(t, err, gameerr.Validation, "今天已經借過")

	// 出借的人之後丟掉種子，已經借出的花粉照樣能用；成功時雙方各一顆，突變照規則傳下去
	e.exec("UPDATE lab_seeds SET status = 'used' WHERE id = $1", corn)
	e.clock.Advance((3 * time.Hour).Seconds())
	r := e.ok(e.s.CollectLab(e.ctx, borrower))
	if !strings.Contains(r.Message, "雜交成功") || !strings.Contains(r.Message, "也拿到一顆") {
		t.Fatal(r.Message)
	}
	mine, theirs := e.labSeed(borrower, "golden_grain"), e.labSeed(lender, "golden_grain")
	if mine.Genes != theirs.Genes || mine.Mutation != theirs.Mutation || mine.NoClone || theirs.NoClone ||
		mine.BreederID != e.farmID(borrower) || mine.CoBreederID != e.farmID(lender) || theirs.BreederID != e.farmID(borrower) {
		t.Fatalf("%+v\n%+v", mine, theirs)
	}
	if n := e.scalar("SELECT count(*)::int FROM pollen_loans WHERE status = 'used' AND success AND lender_got"); n != 1 {
		t.Fatal(n)
	}
	// 共同培育的種子兩人都可以育苗
	e.ok(e.s.StartClone(e.ctx, lender, theirs.ID, 1, false))

	// 取消：謝禮與手續費不退，花粉紀錄改成取消
	e.clock.Advance((24 * time.Hour).Seconds())
	pea := e.putSeed(lender, "wheat", lender, false)
	e.ok(e.s.SetPollen(e.ctx, lender, pea, true, 0))
	e.ok(e.s.StartPollenCross(e.ctx, borrower, wheat2, pea, false, false, ""))
	slot := 0
	for _, j := range e.lab(borrower).Jobs {
		if j.PollenFrom != "" {
			slot = j.Slot
		}
	}
	gold := e.gold(borrower)
	e.ok(e.s.CancelLabJob(e.ctx, borrower, slot))
	if e.gold(borrower) != gold || e.scalar("SELECT count(*)::int FROM pollen_loans WHERE status = 'cancelled'") != 1 {
		t.Fatal("取消")
	}
	// 每人最多開放 3 顆
	for range cfg.PollenOpenMax - 1 {
		e.ok(e.s.SetPollen(e.ctx, lender, e.putSeed(lender, "wheat", lender, false), true, 0))
	}
	_, err = e.s.SetPollen(e.ctx, lender, e.putSeed(lender, "wheat", lender, false), true, 0)
	wantMsg(t, err, gameerr.Validation, "最多只能開放")
}

// TestPollenOpenSeedLocked 開放借花粉的種子鎖定：不能種下、當父本或丟棄，仍可以當母本；關閉後解除（2026-12-19 使用者要求）。
func TestPollenOpenSeedLocked(t *testing.T) {
	e := setup(t)
	home := e.group("主群組")
	lender := e.trader("阿明", home)
	open := e.putSeed(lender, "wheat", lender, false)
	other := e.putSeed(lender, "wheat", lender, false)
	e.ok(e.s.SetPollen(e.ctx, lender, open, true, 0))

	_, err := e.s.PlantLabSeed(e.ctx, lender, open, 1)
	wantMsg(t, err, gameerr.Validation, "已鎖定")
	_, err = e.s.PlantLabSeeds(e.ctx, lender, []int64{open})
	wantMsg(t, err, gameerr.Validation, "已鎖定")
	for _, s := range must[[]LabSeedView](t)(e.s.PlantableLabSeeds(e.ctx, lender)) {
		if s.ID == open {
			t.Fatal("開放借花粉的種子不應該出現在種植選單")
		}
	}
	_, err = e.s.StartCross(e.ctx, lender, other, open, false, false, "")
	wantMsg(t, err, gameerr.Validation, "已鎖定")
	_, err = e.s.DiscardLabSeeds(e.ctx, lender, []int64{open})
	wantMsg(t, err, gameerr.Validation, "已鎖定")
	if st := e.text("SELECT status FROM lab_seeds WHERE id = $1", open); st != "stored" {
		t.Fatalf("種子應該還在種子庫：%s", st)
	}

	// 當母本可以（母本完成後放回種子庫）
	e.ok(e.s.StartCross(e.ctx, lender, open, other, false, false, ""))

	// 關閉借花粉後解除鎖定
	third := e.putSeed(lender, "wheat", lender, false)
	e.ok(e.s.SetPollen(e.ctx, lender, third, true, 0))
	e.ok(e.s.SetPollen(e.ctx, lender, third, false, 0))
	e.ok(e.s.DiscardLabSeeds(e.ctx, lender, []int64{third}))
}

// 農場改名後，預設的賣場標題跟著換；玩家自己取的標題不動（2026-12-26 使用者反映：改名後有些地方還是舊名字）。
func TestRenameFarmUpdatesDefaultShopTitle(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	shop, stall, custom := e.trader("阿明", g), e.trader("阿華", g), e.trader("阿芳", g)
	e.ok(e.s.OpenMarketShop(e.ctx, shop))
	e.give(stall, "crystal", 1)
	e.ok(e.s.ListOnMarket(e.ctx, stall, e.sellable(stall, "material", "crystal").Key, 1, 10_000)) // 自動擺出免費小攤位
	e.ok(e.s.OpenMarketShop(e.ctx, custom))
	e.ok(e.s.SetMarketTitle(e.ctx, custom, "買不了吃虧"))
	for _, pid := range []int64{shop, stall, custom} {
		e.ok(e.s.RenameFarm(e.ctx, pid, fmt.Sprintf("新名字%d", pid)))
	}
	for pid, want := range map[int64]string{shop: fmt.Sprintf("新名字%d的賣場", shop), stall: fmt.Sprintf("新名字%d的小攤位", stall), custom: "買不了吃虧"} {
		if v := e.myShop(pid); v.Title != want {
			t.Errorf("賣場標題 %q，應該是 %q", v.Title, want)
		}
	}
}
