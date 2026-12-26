package bot

import (
	"testing"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/boat"
	"farmgm/internal/services"
)

// 2026-12-21 使用者回報：有可以更換的裝備時，釣魚中心的「切換釣點、釣法」選單被擠掉（按鈕太多，元件列不夠）。
// 有漁船、有多的魚竿與魚餌、週末大賽也開著時，兩個選單都要在，而且不超過 Discord 的元件限制。
func TestFishingCenterKeepsSpotSelectWithEquipSelect(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "漁夫")
	p.readyToFish()
	p.buyGear("wooden_rod", 0)    // 已經有竹製魚竿：不會自動裝備，出現在「更換裝備」
	p.buyGear("premium_bait", 10) // 同上
	gold, level := boat.Price(1)+10_000, boat.FarmLevel(1)
	must[services.FarmValues](t)(e.admin.SetFarmValues(e.ctx, "test", p.panel.playerID, &gold, &level))
	p.goPage("boat")
	p.click("購買")
	p.click("確定花")
	p.goPage("fishing")
	if p.selectMenu("更換裝備") == nil {
		t.Fatal("要有更換裝備選單")
	}
	if p.selectMenu("切換釣點") == nil {
		t.Fatal("有更換裝備選單時，切換釣點的選單被擠掉了")
	}
	for _, label := range []string{"開始釣魚", "我的魚簍", "魚類圖鑑", "漁船", "釣具商店", "魚塘", "釣魚機", "釣魚排行榜", "回總覽", "說明"} {
		p.button(label)
	}
	width := map[int]int{}
	for _, it := range p.panel.View.Items() {
		if _, ok := it.(*ui.Select); ok {
			width[it.ItemRow()] += ui.MaxRowItems
		} else {
			width[it.ItemRow()]++
		}
		if it.ItemRow() >= ui.MaxRows {
			t.Fatal("超過 5 列", it.ItemRow())
		}
	}
	for row, w := range width {
		if w > ui.MaxRowItems {
			t.Fatal(row, w)
		}
	}
}

// 2026-12-21 使用者要求：釣具商店可以賣掉不要的釣具（裝備中的不能賣），拿回商店價格的一半，魚餌一次賣掉全部。
func TestFishShopSellUnwantedGear(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "漁夫")
	p.readyToFish()
	p.buyGear("wooden_rod", 0)
	p.buyGear("premium_bait", 10)
	for _, bait := range []bool{true, false} { // 魚餌和魚竿、魚線各自列在自己那一頁
		p.fishShop(bait)
		s := p.selectMenu("賣掉不要的釣具")
		if s == nil {
			t.Fatal("找不到賣掉釣具的選單")
		}
		for _, o := range s.Options {
			if o.Value == "bamboo_rod" || o.Value == "basic_line" || o.Value == "worm_bait" {
				t.Fatal("裝備中的不能列出來賣", o.Value)
			}
			if (o.Value == "premium_bait") != bait {
				t.Fatal("列在錯的那一頁", o.Value)
			}
		}
	}
	gold := func() int64 { return e.scalar("SELECT gold FROM farms WHERE player_id = $1", p.panel.playerID).(int64) }
	before := gold()
	p.choose("賣掉不要的釣具", "wooden_rod")
	contains(t, p.Text, "確認賣掉", "木製魚竿", "300")
	p.click("取消")
	notContains(t, p.Text, "確認賣掉")
	p.choose("賣掉不要的釣具", "wooden_rod")
	p.click("確認賣掉")
	contains(t, p.Text, "賣掉了", "300")
	p.fishShop(true)
	p.choose("賣掉不要的釣具", "premium_bait")
	p.click("確認賣掉")
	contains(t, p.Text, "×10", "拿回 30 金幣")
	if got := gold(); got != before+300+30 {
		t.Fatal(before, got)
	}
	if s := p.selectMenu("賣掉不要的釣具"); s != nil {
		t.Fatal("賣完後不應該還有可以賣的釣具", s.Options)
	}
	p.goPage("fishing")
	if p.selectMenu("更換裝備") != nil {
		t.Fatal("賣掉之後更換裝備選單應該沒有選項")
	}
}
