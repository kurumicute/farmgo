package bot

// 群組合作訂單頁（2026-12-06）：從 NPC 訂單頁進入、交貨、交齊後領獎。

import (
	"fmt"
	"testing"
)

func TestGroupOrderPanel(t *testing.T) {
	e := setup(t)
	a := e.makePlayer(alice, guildA, "阿明")
	b := e.makePlayer(bob, guildA, "小美")
	e.exec("UPDATE farms SET warehouse_capacity = 5000")
	a.goPage("orders")
	a.click("群組合作訂單")
	contains(t, a.Text, "群組合作訂單", "需要的物品", "你還沒有交貨")
	if a.selectMenu("選要交的物品") != nil {
		t.Fatal("沒有物品時不顯示交貨選單")
	}
	type line struct {
		code string
		qty  int
	}
	var lines []line
	for i := 0; i < 3; i++ {
		code, _ := e.scalar(fmt.Sprintf("SELECT items->%d->>'code' FROM group_orders", i)).(string)
		qty, _ := e.scalar(fmt.Sprintf("SELECT (items->%d->>'qty')::int FROM group_orders", i)).(int32)
		if code == "" || qty == 0 {
			t.Fatal("訂單物品", code, qty)
		}
		lines = append(lines, line{code, int(qty)})
	}
	price, _ := e.scalar("SELECT sell_price FROM crop_types WHERE code = '" + lines[0].code + "'").(int32)
	progress := func(n int) string { return "**" + money(n*int(price)) + "／" + money(lines[0].qty*int(price)) + "**" } // 價值
	e.setInventory(a.panel.playerID, lines[0].code, lines[0].qty)
	a.click("重新整理")
	// 選物品後再選數量（2026-12-19）：先交 1 個，再全部交
	a.choose("選要交的物品", lines[0].code)
	contains(t, a.Text, "選擇要交的數量", fmt.Sprintf("最多交 **%d** 個", lines[0].qty))
	a.click("交 1")
	contains(t, a.Text, "謝謝！", progress(1))
	if n, _ := e.scalar("SELECT COALESCE(SUM(quantity), 0)::int FROM inventory_items i JOIN farms f ON f.id = i.farm_id WHERE f.player_id = $1 AND item_code = $2", a.panel.playerID, lines[0].code).(int32); int(n) != lines[0].qty-1 {
		t.Fatal("只交 1 個")
	}
	a.choose("選要交的物品", lines[0].code)
	a.click("全部交")
	contains(t, a.Text, "謝謝！", progress(lines[0].qty))
	for _, l := range lines[1:] {
		e.setInventory(b.panel.playerID, l.code, l.qty)
	}
	b.goPage("aid") // 互助頁也能進
	b.click("群組合作訂單")
	b.choose("選要交的物品", lines[1].code)
	b.click("全部交")
	b.choose("選要交的物品", lines[2].code)
	b.click("全部交")
	contains(t, b.Text, "合作訂單交齊了", "領完成獎勵")
	before := e.gold(a.panel.playerID)
	a.click("重新整理")
	a.click("領完成獎勵")
	contains(t, a.Text, "領到合作訂單完成獎勵")
	if e.gold(a.panel.playerID) <= before {
		t.Fatal("領到金幣")
	}
	e.checkLedger()
}
