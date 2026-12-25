package bot

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/services"
)

// modalN 按下會開啟多欄輸入框的按鈕，依序填入各欄後送出。
func (p *player) modalN(label string, values ...string) {
	p.e.t.Helper()
	opener := p.click(label)
	var m *ui.Modal
	for _, en := range opener.Entries() {
		if en.Kind == "modal" {
			m = en.Modal
		}
	}
	if m == nil {
		p.e.t.Fatalf("「%s」沒有開啟輸入框：%v", label, opener.Kinds())
	}
	it := p.interaction()
	p.e.cmds.Registry.DispatchModal(p.e.ctx, it, m.CustomID(), values)
	p.update(it)
}

// 玩家市集（2026-12-18）：開店 → 上架 → 另一個伺服器的玩家逛賣場、選數量購買 → 賣家看到賣出。
func TestMarketPanel(t *testing.T) {
	e := setup(t)
	seller := e.makePlayer(alice, guildA, "阿明")
	buyer := e.makePlayer(bob, guildB, "小華") // 市集不分群組
	for _, p := range []*player{seller, buyer} {
		e.setLevel(p.panel.playerID, 5)
		e.setGold(p.panel.playerID, 100_000)
	}
	e.exec("UPDATE farms SET created_at = '2000-01-01'")
	e.setInventory(seller.panel.playerID, "wood", 10)

	seller.goPage("market")
	contains(t, seller.Text, "玩家市集", "目前沒有符合條件的商品")
	seller.click("我的賣場")
	contains(t, seller.Text, "開店說明")
	seller.click("開店")
	contains(t, seller.Text, "開店了", "阿明的賣場")
	seller.click("上架")
	seller.choose("選擇種類", "material")
	opts := seller.options("選擇要上架的物品")
	if len(opts) != 1 || !strings.Contains(opts[0], "wood") {
		t.Fatal(opts)
	}
	seller.choose("選擇要上架的物品", opts[0])
	if !seller.button("確定上架").Disabled {
		t.Fatal("還沒輸入數量與單價")
	}
	seller.modalN("數量與單價", "5", "400")
	contains(t, seller.Text, "總價 2,000", "全部賣掉實拿")
	if strings.Contains(seller.Text, "擺攤費") {
		t.Fatal("沒有擺攤費時不提：" + seller.Text)
	}
	seller.click("確定上架")
	contains(t, seller.Text, "已上架", "上架中 1／3")

	e.clock.Advance(60) // 手動時鐘：賣出時間要晚於開店時間才算新的賣出
	buyer.goPage("market")
	contains(t, buyer.Text, "🪵 **木材** **400** 金 ×5 ・ 阿明的農場", "第 1／1 頁（共 1 件")
	if slices.Contains(buyer.options("篩選"), "pollen") { // 2026-12-18：借花粉只在實驗室，不放在市集
		t.Fatal(buyer.options("篩選"))
	}
	goods := buyer.options("選擇要買的商品")
	if len(goods) != 1 {
		t.Fatal(goods)
	}
	buyer.choose("選擇要買的商品", goods[0]) // 2026-12-25：直接選商品，進賣場時已經選好
	contains(t, buyer.Text, "阿明的賣場", "已選：木材")
	if items := buyer.options("選擇商品"); len(items) != 1 || !buyer.button("確定購買").Disabled {
		t.Fatal(items)
	}
	buyer.click("5 個")
	contains(t, buyer.Text, "**2,000** 金")
	buyer.click("確定購買")
	contains(t, buyer.Text, "阿明", "×5")
	if got := e.scalar("SELECT quantity::bigint FROM inventory_items WHERE item_code = 'wood' AND farm_id = (SELECT id FROM farms WHERE player_id = $1)",
		buyer.panel.playerID); got != int64(5) {
		t.Fatal("買家要拿到 5 個木材", got)
	}

	seller.goPage("market_mine")
	contains(t, seller.Text, "小華的農場 買了 木材 ×5", "實拿 1,900", "上架中 0／3")
	if seller.button("上架").Disabled {
		t.Fatal("賣完後格子空出來，可以再上架")
	}
}

// 借花粉頁：沒有同群組玩家開放花粉時說明原因，開始按鈕停用。
func TestLabPollenPanel(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	e.setLevel(p.panel.playerID, 5)
	e.setGold(p.panel.playerID, 100_000)
	p.goPage("lab")
	p.click("建造實驗室")
	p.click("確認建造")
	if !p.button("借花粉").Disabled {
		t.Fatal("種子庫沒有種子時不能借花粉")
	}
	p.goPage("lab_pollen")
	contains(t, p.Text, "借花粉雜交", "和你在同一個群組的玩家目前沒有開放花粉")
	if !p.button("借花粉雜交").Disabled {
		t.Fatal("沒有母本與花粉時不能開始")
	}

	// 阿明開放一顆小麥的花粉；同伺服器的小華借來和自己的小麥雜交（同品種＝改良基因）
	e.setInventory(p.panel.playerID, "seed_wheat", 1)
	if _, err := e.admin.IdentifySeeds(e.ctx, p.panel.playerID, "wheat", 1); err != nil {
		t.Fatal(err)
	}
	p.goPage("lab_seeds")
	p.choose("選擇種子", p.options("選擇種子")[0])
	p.modal("開放借花粉", "0")
	contains(t, p.Text, "開放借花粉，謝禮 0 金幣")
	p.goPage("lab_seeds")
	p.choose("選擇種子", p.options("選擇種子")[0])
	contains(t, p.Text, "🌸 開放借花粉中", "🔒 已鎖定")
	p.button("關閉借花粉")
	// 2026-12-19：開放借花粉的種子鎖定，種下選單停用
	if m := p.selectMenu("已鎖定不能種下"); m == nil || !m.Disabled {
		t.Fatal("開放借花粉的種子不能種下")
	}

	b := e.makePlayer(bob, guildA, "小華")
	e.setLevel(b.panel.playerID, 5)
	e.setGold(b.panel.playerID, 100_000)
	e.exec("UPDATE farms SET created_at = '2000-01-01'")
	b.goPage("lab")
	b.click("建造實驗室")
	b.click("確認建造")
	e.setInventory(b.panel.playerID, "seed_wheat", 1)
	if _, err := e.admin.IdentifySeeds(e.ctx, b.panel.playerID, "wheat", 1); err != nil {
		t.Fatal(err)
	}
	b.goPage("lab")
	b.click("借花粉")
	pollen := b.options("選擇借用的花粉")
	if len(pollen) != 1 {
		t.Fatal(pollen, b.Text)
	}
	b.choose("選擇母本", b.options("選擇母本")[0])
	b.choose("選擇借用的花粉", pollen[0])
	contains(t, b.Text, "改良基因", "阿明的農場", "＝ **200** 金")
	before := e.gold(b.panel.playerID)
	b.click("借花粉雜交")
	contains(t, b.Text, "借用 阿明的農場 的花粉")
	if before-e.gold(b.panel.playerID) != 200 {
		t.Fatal("手續費 200", before-e.gold(b.panel.playerID))
	}
}

// 收購單、官方收購、小攤位（2026-12-25）：貼單 → 別人從背包的提示一鍵交貨 → 買家領取；總覽直接列商品。
func TestMarketOrderPanel(t *testing.T) {
	e := setup(t)
	buyer := e.makePlayer(alice, guildA, "阿明")
	seller := e.makePlayer(bob, guildB, "小華")
	for _, p := range []*player{buyer, seller} {
		e.setLevel(p.panel.playerID, 5)
		e.setGold(p.panel.playerID, 200_000)
	}
	e.exec("UPDATE farms SET created_at = '2000-01-01'")
	e.setInventory(seller.panel.playerID, "crystal", 3)

	// 總覽：官方收購直接看得到
	buyer.goPage("market")
	contains(t, buyer.Text, "正在收購", "🏛️ 官方", "目前沒有符合條件的商品")
	buyer.click("收購單")
	contains(t, buyer.Text, "今天的官方收購", "目前沒有玩家在收東西")
	buyer.click("貼收購單")
	if !buyer.button("確定貼出").Disabled {
		t.Fatal("還沒選東西")
	}
	buyer.choose("選擇要收的東西", "crystal")
	contains(t, buyer.Text, "參考價 15,000 金", "最高 75,000 金")
	buyer.modalN("數量與單價", "5", "20000")
	contains(t, buyer.Text, "先扣住 **100,000** 金")
	buyer.click("確定貼出")
	contains(t, buyer.Text, "收購單貼出去了", "收到 **0／5**", "已先扣住 100,000")

	// 賣家：背包、販售頁都有提示；按進去已經選好，按一下就交
	for _, page := range []string{"sell", "backpack"} {
		seller.goPage(page)
		contains(t, seller.Text, "有人在收你手上的東西", "阿明的農場 收 💎 水晶 ×5", "你可以交 3 個")
	}
	seller.click("交貨給收購單")
	contains(t, seller.Text, "已選：水晶", "實拿 **57,000** 金")
	seller.click("全部交出（3）")
	contains(t, seller.Text, "交給 阿明的農場：水晶 ×3，實拿 57,000 金幣")
	if e.gold(seller.panel.playerID) != 257_000 {
		t.Fatal(e.gold(seller.panel.playerID))
	}
	seller.goPage("sell")
	if strings.Contains(seller.Text, "有人在收") {
		t.Fatal("手上沒有了就不提示：" + seller.Text)
	}

	// 買家：總覽提示可以領取，領取後取消剩下的
	buyer.goPage("main")
	contains(t, buyer.Text, "你的收購單收到 3 個")
	buyer.goPage("market_order_mine")
	contains(t, buyer.Text, "收到 **3／5**", "水晶 ×**3**")
	buyer.click("領取（3）")
	contains(t, buyer.Text, "領取：水晶 ×3")
	buyer.choose("取消收購單", buyer.options("取消收購單")[0])
	contains(t, buyer.Text, "退回 40,000 金幣", "還沒有貼收購單")
	if e.gold(buyer.panel.playerID) != 140_000 {
		t.Fatal(e.gold(buyer.panel.playerID))
	}

	// 品質選單只有作物、有品質的加工品才有
	buyer.goPage("market_order_new")
	buyer.choose("選擇種類", "crop")
	buyer.choose("選擇要收的東西", "wheat")
	buyer.choose("最低品質", "rare")
	contains(t, buyer.Text, "（稀有以上）")
}

// 免費小攤位與「去市集買」：沒開店也能上架；訂單缺的東西市集有賣時提示並直接列出。
func TestMarketStallAndHints(t *testing.T) {
	e := setup(t)
	seller := e.makePlayer(alice, guildA, "阿明")
	buyer := e.makePlayer(bob, guildA, "小華")
	for _, p := range []*player{seller, buyer} {
		e.setLevel(p.panel.playerID, 5)
		e.setGold(p.panel.playerID, 200_000)
	}
	e.exec("UPDATE farms SET created_at = '2000-01-01'")
	buyer.goPage("orders") // 先產生訂單，看它要什麼
	want := e.scalar(`SELECT settings->'orders'->0->'items'->0->>'code' FROM farm_tools WHERE tool_code = 'npc_orders'`)
	code, ok := want.(string)
	if !ok {
		t.Fatal(want)
	}
	e.setInventory(seller.panel.playerID, code, 1)
	seller.goPage("market_mine")
	contains(t, seller.Text, "我的小攤位（免費 1 格）", "開店說明", "不用開店也能賣")
	seller.click("上架")
	kind := "crop"
	for _, k := range []string{"crop", "good"} {
		seller.choose("選擇種類", k)
		if len(seller.options("選擇要上架的物品")) > 0 {
			kind = k
			break
		}
	}
	seller.choose("選擇要上架的物品", kind+"|"+code+"|normal|none")
	seller.modalN("數量與單價", "1", "5")
	seller.click("確定上架")
	contains(t, seller.Text, "已上架", "上架中 1／1", "我的小攤位")
	if !seller.button("上架").Disabled {
		t.Fatal("小攤位只有 1 格")
	}

	buyer.goPage("orders")
	contains(t, buyer.Text, "市集有賣：", "最低 5 金")
	buyer.click("去市集買")
	contains(t, buyer.Text, "只看你缺的東西", "**5** 金 ×1", "🏠 阿明的農場")
	buyer.choose("選擇要買的商品", buyer.options("選擇要買的商品")[0])
	contains(t, buyer.Text, "已選：")
	buyer.click("1 個")
	buyer.click("確定購買")
	contains(t, buyer.Text, "阿明的農場 的賣場買了")
	buyer.goPage("orders")
	if strings.Contains(buyer.Text, "市集有賣") {
		t.Fatal("賣完就不提示")
	}
}

// 市集、收購單各頁的英文畫面不能留中文（2026-12-25）。
func TestMarketPagesTranslated(t *testing.T) {
	at := time.Now().Add(10 * time.Hour)
	item := func(code string, again, mine, same bool) services.MarketOffer {
		return services.MarketOffer{MarketItemView: services.MarketItemView{ListingID: 1, Kind: "material", ItemCode: code, Name: "Wood", QtyLeft: 2,
			QtyTotal: 3, UnitPrice: 5, ExpiresAt: at}, FarmID: 2, Title: "Shop", Owner: "Ann", Again: again, Mine: mine, SameGroup: same}
	}
	official := services.MarketWant{ID: 1, Official: true, Kind: "crop", ItemCode: "wheat", Quality: "normal", Name: "Wheat", QtyTotal: 9, QtyLeft: 9,
		UnitPrice: 24, Ref: 20, ExpiresAt: at, Share: 3}
	full := official
	full.Have, full.Delivered = 5, 3
	can := services.MarketWant{ID: 2, Buyer: "Ann", Kind: "material", ItemCode: "wood", Quality: "normal", Name: "Wood", QtyTotal: 9, QtyLeft: 5,
		UnitPrice: 10, Ref: 500, ExpiresAt: at, Have: 4, Can: 4}
	capped := can
	capped.ID, capped.Can = 3, 0
	wants := []services.MarketWant{official, full, can, capped, can, can}
	hints := map[string]services.MarketHint{"wood": {Price: 5, Qty: 2}}
	shop := services.MyMarketShopView{Enabled: true, Slots: 1, IsOpen: true, Title: "Stall", OpenGold: 10000, Blocked: "x"}
	mine := services.MyBuyOrdersView{Enabled: true, Slots: 3, Hours: 72, Gold: 100, Orders: []services.MarketWant{can, official}, Escrow: 50,
		Pending: []services.MarketPending{{Name: "Wood", Qty: 3}}}
	mine.Orders[1].ExpiresAt = time.Now().Add(-time.Hour)
	goods := []services.MarketOrderable{{Kind: "crop", Code: "wheat", Name: "Wheat", HasQuality: true, Cheapest: 9, Have: 1,
		Refs: map[string]int{"normal": 20, "good": 24, "rare": 30, "legendary": 40}}}
	ctx := context.Background()
	for _, lang := range []string{i18n.Default, "en"} {
		check := func(name string, setup func(p *Panel), build func(p *Panel) (*ui.Embed, error)) {
			t.Helper()
			p := offlinePanel(lang)
			setup(p)
			e, err := build(p)
			if err != nil {
				t.Fatal(name, err)
			}
			checkEnglish(t, lang, name, pageText(t, p, e))
		}
		none := func(*Panel) {}
		for _, v := range []services.MarketOverview{{Pages: 1, Filter: "all"},
			{Enabled: true, Filter: "all", Pages: 2, Total: 4, Offers: []services.MarketOffer{item("wood", false, false, true), item("wood", true, true, false)},
				Wants: wants, UnseenSales: 1, PendingReturn: 1, Received: 2},
			{Enabled: true, Filter: "all", Codes: []string{"wood"}, Pages: 1}} {
			check("市集", none, func(p *Panel) (*ui.Embed, error) { return p.buildMarket(ctx, v) })
		}
		for id := range int64(4) {
			check("收購單", func(p *Panel) { p.mkt.want = id }, func(p *Panel) (*ui.Embed, error) {
				return p.buildMarketOrders(ctx, services.MarketWantsView{Enabled: id != 3, Wants: wants[:min(len(wants), int(id)*2)], Slots: 3, Pending: 2})
			})
		}
		check("額度滿", func(p *Panel) { p.mkt.want = 1 }, func(p *Panel) (*ui.Embed, error) {
			return p.buildMarketOrders(ctx, services.MarketWantsView{Enabled: true, Wants: []services.MarketWant{full}, Slots: 3})
		})
		check("我的收購單", none, func(p *Panel) (*ui.Embed, error) { return p.buildMarketOrderMine(ctx, mine) })
		check("沒有收購單", none, func(p *Panel) (*ui.Embed, error) {
			return p.buildMarketOrderMine(ctx, services.MyBuyOrdersView{Slots: 3, Hours: 72, Blocked: "x"})
		})
		for _, price := range []int{0, 5, 99_999_999} {
			check("貼收購單", func(p *Panel) {
				p.startOrder("crop")
				p.mkt.orderCode, p.mkt.orderQuality, p.mkt.orderQty, p.mkt.orderPrice = "wheat", "rare", 5, price
			}, func(p *Panel) (*ui.Embed, error) { return p.buildMarketOrderNew(ctx, marketOrderData{mine, goods}) })
		}
		check("還沒選東西", func(p *Panel) { p.startOrder("") }, func(p *Panel) (*ui.Embed, error) {
			return p.buildMarketOrderNew(ctx, marketOrderData{mine, goods})
		})
		check("小攤位", none, func(p *Panel) (*ui.Embed, error) { return p.buildMarketMine(ctx, shop) })
		check("提示", none, func(p *Panel) (*ui.Embed, error) {
			e := &ui.Embed{Description: p.marketHint(hints, [][2]string{{"wood", "Wood"}})}
			p.wantsHint(e, wants, 0)
			p.marketHintButton(hints, btn{row: 1})
			return e, nil
		})
	}
}
