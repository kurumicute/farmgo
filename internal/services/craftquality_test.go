package services

// 各品質加工、貨單看價值、NPC 訂單給釣魚機零件（2026-12-23）。

import (
	"fmt"
	"strings"
	"testing"

	"farmgm/internal/game/autofish"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/gameerr"
)

func TestGoodHasQuality(t *testing.T) {
	for code, want := range map[string]bool{"flour": true, "bread": true, "cheese": false} {
		if GoodHasQuality(code) != want {
			t.Errorf("%s：應該是 %v", code, want)
		}
	}
	if !inputHasQuality("wheat") || inputHasQuality("egg") || inputHasQuality("milk") {
		t.Fatal("作物有品質，動物產品沒有")
	}
}

func (e *env) stock(pid int64, code, quality string) int {
	e.t.Helper()
	return e.scalar(`SELECT coalesce(sum(i.quantity), 0)::int FROM inventory_items i JOIN farms f ON f.id = i.farm_id
		WHERE f.player_id = $1 AND i.item_code = $2 AND i.quality = $3`, pid, code, quality)
}

// 稀有小麥做出稀有麵粉，賣價是普通的 150%；取消退回稀有小麥。
func TestCraftKeepsQuality(t *testing.T) {
	e := setup(t)
	f := e.farmer("牧場主", e.group("主群組"))
	e.setGoldRecorded(f, 100_000)
	e.ok(e.r.Build(e.ctx, f, "磨坊"))
	e.giveQ(f, "wheat", 5, "rare")
	e.giveQ(f, "wheat", 1, "legendary")
	e.giveQ(f, "wheat", 9, "good")

	rows := must[[]RecipeView](t)(e.r.Recipes(e.ctx, &f))
	got := fmt.Sprint(rows[0].Qualities) // 普通沒有原料：不列；傳說只有 1 個：不列
	if got != "[{good 5 120} {rare 2 150}]" {
		t.Fatal(got)
	}
	if v := rows[0].ForQuality(rows[0].Qualities[1]); *v.SellPrice != *rows[0].SellPrice*150/100 || v.InputValue != rows[0].InputValue*150/100 {
		t.Fatalf("%+v", v)
	}
	_, err := e.r.StartCraftQuality(e.ctx, f, "flour", 3, "rare")
	wantMsg(t, err, gameerr.InsufficientItems, "小麥【稀有】 需要 9、只有 6")
	r := e.ok(e.r.StartCraftQuality(e.ctx, f, "flour", 2, "rare")) // 稀有 5＋傳說 1
	if !strings.Contains(r.Message, "麵粉【稀有】") || !strings.Contains(r.Message, "用了 1 個更好的") {
		t.Fatal(r.Message)
	}
	o := e.orders(f, false)[0]
	if o.Quality != "rare" {
		t.Fatalf("%+v", o)
	}
	e.ok(e.r.CancelCraft(e.ctx, f, o.OrderID))
	if e.stock(f, "wheat", "rare") != 6 || e.stock(f, "wheat", "good") != 9 || e.stock(f, "wheat", "legendary") != 0 {
		t.Fatal("取消要退回稀有品質")
	}
	e.ok(e.r.StartCraftQuality(e.ctx, f, "flour", 2, "rare"))
	e.clock.Advance(24 * 3600)
	e.ok(e.r.CollectCraft(e.ctx, f, e.orders(f, false)[0].OrderID))
	n := e.stock(f, "flour", "rare")
	if n < 2 || e.stock(f, "flour", "normal") != 0 {
		t.Fatal("稀有麵粉", n, e.stock(f, "flour", "normal"))
	}
	bp := must[Backpack](t)(e.s.GetBackpack(e.ctx, f))
	want := e.goodPrice("flour") * 150 / 100
	if len(bp.Goods) != 1 || bp.Goods[0].Quality != "rare" || bp.Goods[0].Price != want {
		t.Fatalf("%+v", bp.Goods)
	}
	_, err = e.r.SellGoods(e.ctx, f, "flour", 1) // 普通品質沒有
	wantKind(t, err, gameerr.InsufficientItems)
	if r = e.ok(e.r.Sell(e.ctx, f, "麵粉", 1, "rare", "none")); r.GoldDelta != want {
		t.Fatal(r.Message)
	}
	_, err = e.r.StartCraftQuality(e.ctx, f, "cheese", 1, "rare")
	wantMsg(t, err, gameerr.Validation, "沒有品質之分")
	_, err = e.r.StartCraftQuality(e.ctx, f, "flour", 1, "bad")
	wantKind(t, err, gameerr.Validation)
	e.invariant()
}

// 自動加工機預設只用普通品質；改成各品質都做之後，每種品質各做各的。
func TestProcessorQuality(t *testing.T) {
	e := setup(t)
	f := e.farmer("牧場主", e.group("主群組"))
	e.setGoldRecorded(f, 100_000)
	e.ok(e.r.Build(e.ctx, f, "磨坊"))
	e.exec(`INSERT INTO farm_tools (farm_id, tool_code, enabled, settings, acquired_at) SELECT id, 'auto_processor', true, '{"recipe":"flour"}', now() FROM farms WHERE player_id = $1`, f)
	e.giveQ(f, "wheat", 2, "good")
	e.giveQ(f, "wheat", 7, "rare")
	run := func() int {
		if _, err := e.x.RunMachines(e.ctx, f); err != nil {
			t.Fatal(err)
		}
		return len(e.orders(f, false))
	}
	if run() != 0 {
		t.Fatal("預設不用有品質的作物")
	}
	e.ok(e.x.SetProcessorQuality(e.ctx, f, true))
	if run() != 1 {
		t.Fatal("要開 1 張")
	}
	if o := e.orders(f, false)[0]; o.Quality != "rare" || o.Quantity != 2 || e.stock(f, "wheat", "rare") != 1 || e.stock(f, "wheat", "good") != 2 {
		t.Fatalf("%+v", o)
	}
}

// NPC 訂單看價值：10 個普通小麥的訂單，交 5 個傳說就夠；同時給釣魚機零件。
func TestNpcOrderValueAndParts(t *testing.T) {
	e := setup(t)
	f := e.farmer("牧場主", e.group("主群組"))
	e.setGoldRecorded(f, 100_000)
	e.s.TreasureRng = func() float64 { return 0.99 }
	e.s.PartRng = func() float64 { return 0 }
	v := must[NpcOrdersView](t)(e.r.NpcOrders(e.ctx, f))
	id := v.Orders[0].ID
	e.exec(`UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{orders,0,items}', '[{"code":"wheat","qty":10}]')::json
		WHERE tool_code = 'npc_orders' AND farm_id = (SELECT id FROM farms WHERE player_id = $1)`, f)
	line := func() NpcOrderLine { return must[NpcOrdersView](t)(e.r.NpcOrders(e.ctx, f)).Orders[0].Items[0] }
	e.setInv(f, "wheat", "legendary", "none", 4)
	if l := line(); l.Enough || l.Have != 4 || l.HaveValue != l.Need*8/10 {
		t.Fatalf("%+v", l)
	}
	_, err := e.r.DeliverNpcOrder(e.ctx, f, id)
	wantMsg(t, err, gameerr.InsufficientItems, "需要價值")
	e.setInv(f, "wheat", "legendary", "none", 7)
	e.setInv(f, "wheat", "normal", "none", 1)
	if l := line(); !l.Enough || l.Use != 6 { // 普通 1＋傳說 5（900 ÷ 200，進位）
		t.Fatalf("%+v", l)
	}
	r := e.ok(e.r.DeliverNpcOrder(e.ctx, f, id))
	if !strings.Contains(r.Message, "防鏽齒輪") || e.stock(f, exploration.FishGearPart, "normal") != autofish.Current().OrderPartMin {
		t.Fatal(r.Message)
	}
	if e.stock(f, "wheat", "legendary") != 2 || e.stock(f, "wheat", "normal") != 0 {
		t.Fatal(e.stock(f, "wheat", "legendary"))
	}
	e.invariant()
}
