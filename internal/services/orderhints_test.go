package services

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"farmgm/internal/game/npcorder"
)

// setOrders 直接寫入 NPC 訂單。
func (e *env) setOrders(pid int64, st npcorder.State) {
	e.t.Helper()
	raw, err := json.Marshal(st.Encode())
	if err != nil {
		e.t.Fatal(err)
	}
	e.exec("UPDATE farm_tools SET settings = $1::json WHERE tool_code = $2 AND farm_id = (SELECT id FROM farms WHERE player_id = $3)",
		string(raw), npcorder.ToolCode, pid)
}

// anyNPC 隨便一個一般 NPC 的代碼。
func (e *env) anyNPC() string {
	for code, n := range npcorder.NPCs {
		if !n.VIP {
			return code
		}
	}
	e.t.Fatal("沒有 NPC")
	return ""
}

// 訂單要的作物列在農田頁、加工品列在加工頁（2026-12-24）。
func TestOrderHints(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	pid := e.farmer("阿明", g)
	hints := func() OrderHints { t.Helper(); return must[OrderHints](t)(e.r.OrderHints(e.ctx, pid, &g)) }
	if h := hints(); len(h.Crops)+len(h.Goods) != 0 { // 還沒打開過訂單頁：不建立訂單、也不產生合作訂單
		t.Fatalf("%+v", h)
	}
	if n := e.scalar("SELECT count(*) FROM farm_tools WHERE tool_code = '" + npcorder.ToolCode + "'"); n != 0 {
		t.Fatal(n)
	}
	must[NpcOrdersView](t)(e.r.NpcOrders(e.ctx, pid))
	now := e.clock.Now()
	st := npcorder.State{NextID: 9, RefillAt: now.Add(2 * time.Hour), Orders: []npcorder.Order{
		{ID: 1, NPC: e.anyNPC(), Items: []npcorder.Line{{Code: "wheat", Qty: 10}, {Code: "flour", Qty: 2}}, Reward: 100, Expires: now.Add(time.Hour)},
		{ID: 2, NPC: e.anyNPC(), Items: []npcorder.Line{{Code: "carrot", Qty: 3}}, Reward: 100, Expires: now.Add(time.Hour)}}}
	e.setOrders(pid, st)
	e.give(pid, "carrot", 3)
	e.give(pid, "wheat", 4)
	h := hints()
	page := must[NpcOrdersView](t)(e.r.NpcOrders(e.ctx, pid)) // 價值和訂單頁相同（2026-12-25）
	for i, l := range []NpcOrderLine{page.Orders[0].Items[0], page.Orders[1].Items[0]} {
		if x := h.Crops[i]; x.Need != l.Need || x.HaveValue != l.HaveValue || x.Use != l.Use || x.Need == 0 {
			t.Fatalf("%+v %+v", x, l)
		}
	}
	if len(h.Crops) != 2 || len(h.Goods) != 1 || h.Crops[0].Name != "小麥" || h.Crops[0].Qty != 10 || h.Crops[0].Have != 4 ||
		h.Crops[0].Enough || h.Crops[0].Ready || !h.Crops[1].Enough || !h.Crops[1].Ready || h.Goods[0].Name != "麵粉" || h.Goods[0].Group {
		t.Fatalf("%+v", h)
	}
	// 合作訂單：還沒交齊的作物；沒有群組時不列
	v := must[GroupOrderView](t)(e.r.GroupOrder(e.ctx, g, pid))
	e.give(pid, v.Lines[0].Code, 5)
	e.setInv(pid, v.Lines[0].Code, "good", "none", 5)
	e.ok(e.r.DeliverGroupOrder(e.ctx, g, pid, v.ID, v.Lines[0].Code, 1))
	v = must[GroupOrderView](t)(e.r.GroupOrder(e.ctx, g, pid))
	h = hints()
	group := 0
	for _, x := range h.Crops {
		if x.Group {
			l := v.Lines[slices.IndexFunc(v.Lines, func(l GroupOrderLine) bool { return l.Name == x.Name })]
			group++
			if x.Need != l.Need || x.Done != l.Done || x.Have != l.Have || x.HaveValue != l.HaveValue || x.Need == 0 {
				t.Fatalf("%+v", x)
			}
		}
	}
	if group != len(v.Lines) {
		t.Fatalf("%d %+v", group, h.Crops)
	}
	if solo := must[OrderHints](t)(e.r.OrderHints(e.ctx, pid, nil)); len(solo.Crops) != 2 {
		t.Fatalf("%+v", solo.Crops)
	}
	// 訂單逾時：順便補新的訂單（和訂單頁一樣）
	e.clock.Advance(3 * 3600)
	hints()
	if v := must[NpcOrdersView](t)(e.r.NpcOrders(e.ctx, pid)); len(v.Orders) == 0 || v.Orders[0].ID < 9 {
		t.Fatalf("%+v", v.Orders)
	}
}
