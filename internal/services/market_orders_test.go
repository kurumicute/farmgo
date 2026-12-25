package services

// 市集收購單、每日官方收購、免費小攤位、逛商品（Go 版新增，2026-12-25）：扣款與退款、額度、轉賣限制、金幣守恆、同時交貨。

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/market"
	"farmgm/internal/game/ranking"
	"farmgm/internal/game/seedlab"
)

func (e *env) wants(pid int64) []MarketWant {
	e.t.Helper()
	return must[MarketWantsView](e.t)(e.s.MarketWants(e.ctx, pid)).Wants
}

// playerWants 玩家貼的收購單（不含官方）。
func (e *env) playerWants(pid int64) []MarketWant {
	return slices.DeleteFunc(e.wants(pid), func(w MarketWant) bool { return w.Official })
}

func (e *env) myOrders(pid int64) MyBuyOrdersView {
	e.t.Helper()
	return must[MyBuyOrdersView](e.t)(e.s.MyBuyOrders(e.ctx, pid))
}

func (e *env) giveStack(pid int64, code, quality, mutation string, qty int) {
	e.t.Helper()
	e.exec(`INSERT INTO inventory_items (farm_id, item_code, quality, mutation, quantity) SELECT id, $2, $3, $4, $5 FROM farms WHERE player_id = $1`,
		pid, code, quality, mutation, qty)
}

func (e *env) stackOf(pid int64, code, quality, mutation string) int {
	e.t.Helper()
	return e.scalar(`SELECT coalesce(sum(i.quantity), 0)::int FROM inventory_items i JOIN farms f ON f.id = i.farm_id
		WHERE f.player_id = $1 AND i.item_code = $2 AND i.quality = $3 AND i.mutation = $4`, pid, code, quality, mutation)
}

func TestMarketBuyOrder(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	buyer, seller := e.trader("買家", g), e.trader("賣家", g)
	cfg := market.Current()

	// 貼單的檢查：價格、總價、張數、不能收的東西、門檻
	post := func(pid int64, kind, code, quality string, qty, price int) error {
		_, err := e.s.PostBuyOrder(e.ctx, pid, kind, code, quality, qty, price)
		return err
	}
	wantMsg(t, post(buyer, "material", "crystal", "normal", 1, 75_001), gameerr.Validation, "最高 75,000")
	wantMsg(t, post(buyer, "material", "ancient_core", "normal", 1, 150_001), gameerr.Validation, "每天的成交上限")
	wantMsg(t, post(buyer, "material", "crystal", "normal", 13, 50_000), gameerr.Validation, "最多 600,000")
	wantMsg(t, post(buyer, "material", "crystal", "rare", 1, 100), gameerr.Validation, "不能指定品質")
	wantMsg(t, post(buyer, "material", "fake_coin", "normal", 1, 1), gameerr.Validation, "不能貼收購單")
	wantMsg(t, post(buyer, "crop", "crystal", "normal", 1, 1), gameerr.Validation, "不能貼收購單")
	wantMsg(t, post(buyer, "crop", seedlab.Hybrids[0].Code, "normal", 1, 1), gameerr.Validation, "不能貼收購單") // 還沒發現的配方
	wantMsg(t, post(buyer, "seed", "wheat", "normal", 1, 1), gameerr.Validation, "不能貼收購單")
	wantMsg(t, post(buyer, "crop", "wheat", "normal", 0, 1), gameerr.Validation, "數量要在")
	wantMsg(t, post(e.labOwner("新手", g), "crop", "wheat", "normal", 1, 1), gameerr.Validation, "建立滿")

	// 貼單：總價先扣住
	before := e.gold(buyer)
	if err := post(buyer, "material", "crystal", "normal", 5, 20_000); err != nil {
		t.Fatal(err)
	}
	if e.gold(buyer) != before-100_000 || e.myOrders(buyer).Escrow != 100_000 {
		t.Fatal("總價要先扣住", before-e.gold(buyer))
	}
	if len(e.playerWants(buyer)) != 0 {
		t.Fatal("自己的收購單不列在可以交的清單")
	}

	// 交貨：不用開店；自己的不能交、不夠不能交
	w := e.playerWants(seller)[0]
	if w.Can != 0 || w.Buyer != "買家的農場" || w.QtyLeft != 5 || w.Ref != 15_000 {
		t.Fatalf("%+v", w)
	}
	_, err := e.s.FillBuyOrder(e.ctx, seller, w.ID, 1)
	wantMsg(t, err, gameerr.Validation, "可以交的只有 0 個")
	_, err = e.s.FillBuyOrder(e.ctx, buyer, w.ID, 1)
	wantMsg(t, err, gameerr.Validation, "自己的收購單")
	e.give(seller, "crystal", 3)
	if h := must[[]MarketWant](t)(e.s.MarketWantsIHave(e.ctx, seller)); !slices.ContainsFunc(h, func(x MarketWant) bool { return x.ID == w.ID && x.Can == 3 }) {
		t.Fatalf("背包頁要提示有人在收：%+v", h)
	}
	_, err = e.s.FillBuyOrder(e.ctx, seller, w.ID, 6)
	wantMsg(t, err, gameerr.Validation, "只剩 5 個")
	sb, bb := e.gold(seller), e.gold(buyer)
	e.ok(e.s.FillBuyOrder(e.ctx, seller, w.ID, 2))
	if e.gold(seller)-sb != 38_000 || e.gold(buyer) != bb || e.qty(seller, "crystal") != 1 || e.qty(buyer, "crystal") != 0 {
		t.Fatal("賣家拿到扣掉手續費的金幣，買家不再扣款，東西先放在待領取", e.gold(seller)-sb)
	}
	// 賣家自己交的，不算「賣場有商品賣出」；買家的待辦提示可以領取
	if n := e.scalar("SELECT count(*)::int FROM market_trades WHERE pending_qty = 2 AND listing_id IS NULL"); n != 1 {
		t.Fatal(n)
	}
	if v := e.myOrders(buyer); len(v.Pending) != 1 || v.Pending[0].Qty != 2 || v.Orders[0].QtyLeft != 3 || v.Escrow != 60_000 {
		t.Fatalf("%+v", v)
	}
	e.ok(e.s.CollectBuyOrders(e.ctx, buyer))
	if e.qty(buyer, "crystal") != 2 {
		t.Fatal("領取")
	}
	_, err = e.s.CollectBuyOrders(e.ctx, buyer)
	wantMsg(t, err, gameerr.Validation, "還沒有收到")

	// 收到的東西 24 小時內不能上架、也不能交給別的收購單（避免轉手賺差價）
	other := e.trader("第三人", g)
	if err := post(other, "material", "crystal", "normal", 2, 30_000); err != nil {
		t.Fatal(err)
	}
	if x := e.playerWants(buyer)[0]; x.Have != 0 || x.Can != 0 {
		t.Fatalf("24 小時內在市集買到的不能轉賣：%+v", x)
	}
	if x := e.sellable(buyer, "material", "crystal"); x.Qty != 0 || x.Locked != 2 {
		t.Fatalf("%+v", x)
	}

	// 取消：退回還沒收到的部分
	bb = e.gold(buyer)
	e.ok(e.s.CancelBuyOrder(e.ctx, buyer, w.ID))
	if e.gold(buyer)-bb != 60_000 {
		t.Fatal(e.gold(buyer) - bb)
	}
	_, err = e.s.CancelBuyOrder(e.ctx, buyer, w.ID)
	wantMsg(t, err, gameerr.Validation, "已經結束")
	_, err = e.s.FillBuyOrder(e.ctx, seller, w.ID, 1)
	wantMsg(t, err, gameerr.Validation, "收滿、取消或到期")
	_, err = e.s.CancelBuyOrder(e.ctx, buyer, e.playerWants(buyer)[0].ID)
	wantMsg(t, err, gameerr.Validation, "已經結束") // 別人的

	// 張數上限
	for range cfg.OrderSlots {
		if err := post(buyer, "crop", "wheat", "normal", 1, 1); err != nil {
			t.Fatal(err)
		}
	}
	wantMsg(t, post(buyer, "crop", "wheat", "normal", 1, 1), gameerr.Validation, "最多同時貼 3 張")

	// 到期：背景退款，只退一次
	og := e.gold(other)
	e.clock.Advance(float64(cfg.OrderHours*3600 + 60))
	if n := must[int](t)(e.s.SettleBuyOrders(e.ctx)); n != 4 {
		t.Fatal(n)
	}
	if n := must[int](t)(e.s.SettleBuyOrders(e.ctx)); n != 0 {
		t.Fatal("不能重複退款", n)
	}
	if e.gold(other)-og != 60_000 {
		t.Fatal(e.gold(other) - og)
	}
	if n := e.scalar("SELECT count(*)::int FROM market_buy_orders WHERE status = 'open' AND farm_id IS NOT NULL"); n != 0 {
		t.Fatal(n)
	}
	e.invariant()
	for _, ev := range []string{"market_order", "market_official"} {
		if !slices.Contains(ranking.NetGoldExcluded, ev) {
			t.Fatal(ev + " 不算淨賺金幣")
		}
	}
}

// 品質條件、扣除順序（先交品質低的）、每種品質各記一筆、手續費合計和一次算相同、不會交出黃金與珍稀變種。
func TestMarketBuyOrderQuality(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	buyer, seller := e.trader("買家", g), e.trader("賣家", g)
	e.giveStack(seller, "strawberry", "normal", "none", 9)
	e.giveStack(seller, "strawberry", "good", "giant", 3)
	e.giveStack(seller, "strawberry", "rare", "none", 2)
	e.giveStack(seller, "strawberry", "legendary", "golden", 4)
	e.ok(e.s.PostBuyOrder(e.ctx, buyer, "crop", "strawberry", "good", 10, 33))
	w := e.playerWants(seller)[0]
	if w.Have != 5 || w.Can != 5 || !strings.Contains(w.Name, "優良以上") {
		t.Fatalf("%+v", w)
	}
	before := e.gold(seller)
	e.ok(e.s.FillBuyOrder(e.ctx, seller, w.ID, 4))
	if got := e.gold(seller) - before; got != 4*33-4*33*5/100 || got != w.PayFor(4) {
		t.Fatal(got, w.PayFor(4))
	}
	if e.stackOf(seller, "strawberry", "normal", "none") != 9 || e.stackOf(seller, "strawberry", "good", "giant") != 0 ||
		e.stackOf(seller, "strawberry", "rare", "none") != 1 || e.stackOf(seller, "strawberry", "legendary", "golden") != 4 {
		t.Fatal("先交優良、再交稀有；普通與黃金不能動")
	}
	e.ok(e.s.CollectBuyOrders(e.ctx, buyer))
	if e.stackOf(buyer, "strawberry", "good", "giant") != 3 || e.stackOf(buyer, "strawberry", "rare", "none") != 1 {
		t.Fatal("買家收到的品質、突變要和交出來的一樣")
	}
	e.invariant()
}

// 額度：收購單和一般購買算同一個上限；倉庫滿了只領放得下的，剩下的留著。
func TestMarketBuyOrderCapsAndSpace(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	buyer, seller := e.trader("買家", g), e.trader("賣家", g)
	e.give(seller, "crystal", 10)
	e.ok(e.s.PostBuyOrder(e.ctx, buyer, "material", "crystal", "normal", 10, 40_000))
	w := e.playerWants(seller)[0]
	if w.Have != 10 || w.Can != 3 { // 同一對玩家每天 150,000
		t.Fatalf("%+v", w)
	}
	_, err := e.s.FillBuyOrder(e.ctx, seller, w.ID, 4)
	wantMsg(t, err, gameerr.Validation, "最多還能成交 3 個")
	e.ok(e.s.FillBuyOrder(e.ctx, seller, w.ID, 3))
	_, err = e.s.FillBuyOrder(e.ctx, seller, w.ID, 1)
	wantMsg(t, err, gameerr.Validation, "最多還能成交 0 個")
	e.clock.Advance(24 * 3600)
	e.ok(e.s.FillBuyOrder(e.ctx, seller, w.ID, 1))

	e.exec("DELETE FROM inventory_items i USING farms f WHERE f.id = i.farm_id AND f.player_id = $1", buyer)
	e.exec("UPDATE farms SET warehouse_capacity = 12 WHERE player_id = $1", buyer)
	e.give(buyer, "wheat", 10)
	e.giveStack(seller, "carrot", "normal", "none", 5)
	e.ok(e.s.PostBuyOrder(e.ctx, buyer, "crop", "carrot", "normal", 5, 10))
	i := slices.IndexFunc(e.playerWants(seller), func(x MarketWant) bool { return x.ItemCode == "carrot" })
	e.ok(e.s.FillBuyOrder(e.ctx, seller, e.playerWants(seller)[i].ID, 5))
	r := e.ok(e.s.CollectBuyOrders(e.ctx, buyer))
	if e.qty(buyer, "carrot") != 2 || e.qty(buyer, "crystal") != 4 || !strings.Contains(r.Message, "還有 3 個放不下") {
		t.Fatal(r.Message, e.qty(buyer, "carrot"), e.qty(buyer, "crystal"))
	}
	_, err = e.s.CollectBuyOrders(e.ctx, buyer)
	wantKind(t, err, gameerr.WarehouseFull)
	e.exec("UPDATE farms SET warehouse_capacity = 100 WHERE player_id = $1", buyer)
	e.ok(e.s.CollectBuyOrders(e.ctx, buyer))
	if e.qty(buyer, "carrot") != 5 {
		t.Fatal("剩下的要領得到")
	}
	e.invariant()
}

// 同時交貨、取消：不會多收、多付或重複退款。
func TestMarketBuyOrderConcurrent(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	buyer := e.trader("買家", g)
	sellers := []int64{e.trader("甲", g), e.trader("乙", g), e.trader("丙", g), e.trader("丁", g)}
	start := e.scalar("SELECT sum(gold)::bigint FROM farms")
	for _, pid := range sellers {
		e.give(pid, "wood", 8)
	}
	var wg sync.WaitGroup
	run := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}
	check := func() {
		t.Helper()
		got := e.scalar("SELECT coalesce(sum(qty), 0)::int FROM market_trades")
		left := e.scalar("SELECT coalesce(sum(quantity), 0)::int FROM inventory_items WHERE item_code = 'wood'")
		if got+left != 32 {
			t.Fatal("東西要守恆", got, left)
		}
		fee := e.scalar("SELECT coalesce(sum(fee), 0)::int FROM market_trades")
		held := e.scalar("SELECT coalesce(sum(qty_left * unit_price), 0)::int FROM market_buy_orders WHERE status = 'open' AND farm_id IS NOT NULL")
		if end := e.scalar("SELECT sum(gold)::bigint FROM farms"); end != start-fee-held {
			t.Fatalf("金幣守恆：貼單前 %d，現在 %d，手續費 %d，扣住 %d", start, end, fee, held)
		}
		e.invariant()
	}
	// 四個人同時各交 4 個，只收 10 個：剛好兩個人交得成，不會收超過
	e.ok(e.s.PostBuyOrder(e.ctx, buyer, "material", "wood", "normal", 10, 1000))
	id := e.myOrders(buyer).Orders[0].ID
	for _, pid := range sellers {
		run(func() { e.s.FillBuyOrder(e.ctx, pid, id, 4) })
	}
	wg.Wait()
	if left := e.myOrders(buyer).Orders[0].QtyLeft; left != 2 {
		t.Fatal("剩", left)
	}
	check()
	// 一邊交一邊取消、背景到期退款：先後不一定，退的金幣和收到的東西要對得起來
	run(func() { e.s.FillBuyOrder(e.ctx, sellers[0], id, 1) })
	run(func() { e.s.FillBuyOrder(e.ctx, sellers[1], id, 1) })
	run(func() { e.s.CancelBuyOrder(e.ctx, buyer, id) })
	run(func() { e.s.CancelBuyOrder(e.ctx, buyer, id) })
	wg.Wait()
	if n := len(e.myOrders(buyer).Orders); n != 0 {
		t.Fatal("取消或收滿之後不能還開著", n)
	}
	check()
}

// 每日官方收購：每天 3 張、每種一張、同一天不變、每人上限、依品質付錢、隔天換新。
func TestMarketOfficialOrders(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	a, b := e.trader("甲", g), e.trader("乙", g)
	cfg := market.Current()
	list := e.wants(a)
	if len(list) != cfg.OfficialCount || !list[0].Official || list[0].Kind != "crop" || list[1].Kind != "good" || list[2].Kind != "material" {
		t.Fatalf("%+v", list)
	}
	for _, w := range list {
		if w.QtyTotal < market.OfficialMinQty || w.QtyTotal > market.OfficialMaxQty || w.QtyTotal*w.UnitPrice > cfg.OfficialValue ||
			w.UnitPrice != cfg.OfficialPrice(w.Ref) || seedlab.IsHybrid(w.ItemCode) {
			t.Fatalf("%+v", w)
		}
	}
	if again := e.wants(b); again[0].ID != list[0].ID || len(again) != len(list) {
		t.Fatal("同一天大家看到的是同一批")
	}
	// 作物：先交普通，稀有的付比較多；每人最多 25%
	w := list[0]
	e.giveStack(a, w.ItemCode, "normal", "none", 1)
	e.giveStack(a, w.ItemCode, "rare", "none", 500)
	w = e.wants(a)[0]
	if w.Share != cfg.OfficialShare(w.QtyTotal) || w.Can != w.Share {
		t.Fatalf("%+v", w)
	}
	before := e.gold(a)
	e.ok(e.s.FillBuyOrder(e.ctx, a, w.ID, w.Can))
	got := e.gold(a) - before
	if got != w.PayFor(w.Can) || (w.Can > 1 && got <= w.Can*w.UnitPrice) {
		t.Fatal("品質越好付越多、不收手續費", got, w.PayFor(w.Can))
	}
	if e.stackOf(a, w.ItemCode, "normal", "none") != 0 {
		t.Fatal("先交品質低的")
	}
	_, err := e.s.FillBuyOrder(e.ctx, a, w.ID, 1)
	wantMsg(t, err, gameerr.Validation, "每人每張最多交")
	// 大家合起來最多就是總數
	e.giveStack(b, w.ItemCode, "normal", "none", 500)
	if x := e.wants(b)[0]; x.QtyLeft != w.QtyTotal-w.Can || x.Can > x.QtyLeft || x.Can == 0 {
		t.Fatalf("%+v", x)
	}
	// 等級不夠：看得到單子，但不寫可以交，也交不出去
	e.exec("UPDATE farms SET level = 4 WHERE player_id = $1", b)
	if x := e.wants(b)[0]; x.Can != 0 || len(must[[]MarketWant](t)(e.s.MarketWantsIHave(e.ctx, b))) != 0 {
		t.Fatalf("%+v", x)
	}
	_, err = e.s.FillBuyOrder(e.ctx, b, w.ID, 1)
	wantMsg(t, err, gameerr.Validation, "Lv.5")
	e.exec("UPDATE farms SET level = 5 WHERE player_id = $1", b)
	// 隔天換新，舊的收工
	e.clock.Advance(24 * 3600)
	must[int](t)(e.s.SettleBuyOrders(e.ctx))
	if n := e.scalar("SELECT count(*)::int FROM market_buy_orders WHERE official_day IS NOT NULL AND status = 'open'"); n != cfg.OfficialCount {
		t.Fatal(n)
	}
	_, err = e.s.FillBuyOrder(e.ctx, b, w.ID, 1)
	wantMsg(t, err, gameerr.Validation, "收滿、取消或到期")
	if x := e.wants(a); x[0].ID == w.ID || x[0].Delivered != 0 {
		t.Fatalf("%+v", x[0])
	}
	e.invariant()
}

// 官方收購每天發出去的金幣有上限（會產生金幣，設定改了也要在範圍內）。
func TestOfficialOrdersAreBounded(t *testing.T) {
	cfg := market.Current()
	pool := []market.OfficialItem{{Kind: "crop", Code: "a", Ref: 7}, {Kind: "crop", Code: "b", Ref: 800}, {Kind: "crop", Code: "c", Ref: 49_999}}
	seen := map[string]bool{}
	for d := range 400 {
		day := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC).AddDate(0, 0, d).Format("2006-01-02")
		list := cfg.OfficialOrders(day, pool, pool)
		codes := map[string]bool{}
		for _, o := range list {
			if o.Qty < market.OfficialMinQty || o.Qty > market.OfficialMaxQty || o.Qty*o.Price > cfg.OfficialValue || codes[o.Item.Code] {
				t.Fatalf("%s %+v", day, o)
			}
			codes[o.Item.Code], seen[o.Item.Code] = true, true
		}
		if !slices.Equal(list, cfg.OfficialOrders(day, pool, pool)) {
			t.Fatal("同一天要一樣")
		}
	}
	if !seen["a"] || !seen["b"] || seen["c"] { // c 太貴，總價買不到 4 個
		t.Fatal(seen)
	}
}

// 免費小攤位：沒開店也能放 1 件，賣得掉；開店後商品留著、格數變多。
func TestMarketFreeStall(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	seller, buyer := e.trader("阿明", g), e.trader("阿華", g)
	if v := e.myShop(seller); v.Exists || v.Slots != 1 {
		t.Fatalf("%+v", v)
	}
	e.give(seller, "wood", 5)
	before := e.gold(seller)
	e.ok(e.s.ListOnMarket(e.ctx, seller, "material|wood|normal|none", 2, 100))
	v := e.myShop(seller)
	if v.Exists || v.Level != 0 || len(v.Active) != 1 || !strings.HasSuffix(v.Title, "的小攤位") || e.gold(seller) != before {
		t.Fatalf("%+v", v)
	}
	_, err := e.s.ListOnMarket(e.ctx, seller, "material|wood|normal|none", 1, 100)
	wantMsg(t, err, gameerr.Validation, "免費小攤位只能放 1 件")
	_, err = e.s.UpgradeMarketShop(e.ctx, seller)
	wantMsg(t, err, gameerr.Validation, "先開店")
	_, err = e.s.SetMarketTitle(e.ctx, seller, "便宜賣")
	wantMsg(t, err, gameerr.Validation, "先開店")
	e.clock.Advance(60)
	e.ok(e.s.BuyFromMarket(e.ctx, buyer, v.Active[0].ListingID, 1))
	// 開店：標題換成賣場，還在架上的商品與沒看過的成交都留著
	e.ok(e.s.OpenMarketShop(e.ctx, seller))
	v = e.myShop(seller)
	if !v.Exists || v.Level != 1 || v.Slots != 3 || len(v.Active) != 1 || len(v.NewSales) != 1 || !strings.HasSuffix(v.Title, "的賣場") {
		t.Fatalf("%+v", v)
	}
	e.ok(e.s.ListOnMarket(e.ctx, seller, "material|wood|normal|none", 1, 100))
	e.invariant()
}

// 逛商品：同樣的商品排在一起、便宜的在前；缺東西時提示最低價，「去市集買」只列那些東西。
func TestMarketOffersSortedAndHints(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	a, b, c := e.trader("甲", g), e.trader("乙", g), e.trader("丙", g)
	list := func(pid int64, code string, price int) {
		t.Helper()
		e.give(pid, code, 1)
		e.ok(e.s.OpenMarketShop(e.ctx, pid))
		e.ok(e.s.ListOnMarket(e.ctx, pid, "material|"+code+"|normal|none", 1, price))
		e.clock.Advance(1)
	}
	list(a, "herb", 900)
	e.give(a, "crystal", 1)
	e.ok(e.s.ListOnMarket(e.ctx, a, "material|crystal|normal|none", 1, 9000))
	e.clock.Advance(1)
	list(b, "herb", 700)
	ov := must[MarketOverview](t)(e.s.MarketOverview(e.ctx, c, MarketQuery{}))
	var got []int
	for _, x := range ov.Offers {
		got = append(got, x.UnitPrice)
	}
	if !slices.Equal(got, []int{700, 900, 9000}) || ov.Offers[0].Again || !ov.Offers[1].Again || ov.Offers[2].Again {
		t.Fatalf("藥草最近上架所以在前、便宜的先：%v", got)
	}
	if only := must[MarketOverview](t)(e.s.MarketOverview(e.ctx, c, MarketQuery{Filter: MarketFilterCrop, Codes: []string{"crystal"}})); only.Total != 1 ||
		only.Offers[0].ItemCode != "crystal" {
		t.Fatalf("%+v", only)
	}
	// 實驗室：藥草用完了 → 提示最低價；手上有的不提示、自己賣的不算
	hint := must[SeedLabView](t)(e.s.SeedLab(e.ctx, c)).Market
	if hint["herb"].Price != 700 || hint["crystal"].Price != 9000 || len(hint) != 2 {
		t.Fatalf("%+v", hint)
	}
	e.give(c, "herb", 1)
	if hint = must[SeedLabView](t)(e.s.SeedLab(e.ctx, c)).Market; hint["herb"].Price != 0 {
		t.Fatalf("%+v", hint)
	}
	if hint = must[SeedLabView](t)(e.s.SeedLab(e.ctx, a)).Market; hint["herb"].Price != 700 || hint["crystal"].Price != 0 {
		t.Fatalf("自己賣的不算：%+v", hint)
	}
}
