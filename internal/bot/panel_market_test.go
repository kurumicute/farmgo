package bot

import (
	"slices"
	"strings"
	"testing"

	"farmgm/internal/bot/ui"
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
	contains(t, seller.Text, "玩家市集", "目前沒有符合條件的賣場")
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
	contains(t, buyer.Text, "阿明的賣場")
	if slices.Contains(buyer.options("篩選"), "pollen") { // 2026-12-18：借花粉只在實驗室，不放在市集
		t.Fatal(buyer.options("篩選"))
	}
	shops := buyer.options("選一間賣場逛逛")
	if len(shops) != 1 {
		t.Fatal(shops)
	}
	buyer.choose("選一間賣場逛逛", shops[0])
	items := buyer.options("選擇商品")
	if len(items) != 1 || !buyer.button("確定購買").Disabled {
		t.Fatal(items)
	}
	buyer.choose("選擇商品", items[0])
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
