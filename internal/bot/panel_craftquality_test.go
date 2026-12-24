package bot

// 加工頁選品質、機器頁「各品質都做」、NPC 訂單看價值、販售有品質的加工品（2026-12-23）。

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"farmgm/internal/game/npcorder"
)

func (e *botEnv) setQuality(pid int64, code, quality string, qty int) {
	e.t.Helper()
	if _, err := e.admin.SetInventory(e.ctx, "root", pid, code, quality, "none", qty); err != nil {
		e.t.Fatal(err)
	}
}

func TestCraftPageQuality(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	e.setGold(pid, 50_000)
	p.goPage("build")
	p.choose("選擇要建造的設施", "mill")
	e.setInventory(pid, "wheat", 6)
	e.setQuality(pid, "wheat", "legendary", 9)
	p.goPage("craft")
	if got := p.options("開始加工"); !slices.Contains(got, "flour") || !slices.Contains(got, "flour|legendary") || slices.Contains(got, "flour|good") {
		t.Fatal(got)
	}
	p.choose("開始加工", "flour|legendary")
	contains(t, p.Text, "麵粉【傳說】", "最多可做 **3** 份")
	p.click("做 3")
	contains(t, p.Text, "✅", "3 份麵粉【傳說】", "加工中：麵粉【傳說】")
	e.clock.Advance(24 * 3600)
	p.goPage("main")
	p.goPage("craft")
	p.click("領取")
	p.goPage("sell")
	if got := p.options("選擇要賣"); !slices.Contains(got, "g|flour|legendary") {
		t.Fatal(got)
	}
	p.choose("選擇要賣", "g|flour|legendary")
	contains(t, p.Text, "麵粉【傳說】")
	p.click("賣 1")
	contains(t, p.Text, "✅", "麵粉【傳說】")
	p.goPage("backpack")
	contains(t, p.Text, "麵粉【傳說】")
	e.checkLedger()
}

func TestNpcOrdersPageShowsValue(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	p.goPage("orders")
	contains(t, p.Text, "價值 **", "約普通品質", "釣魚機零件")
	contains(t, p.Footer, "價值夠就能交")
}

// 訂單直接顯示在相關頁面（2026-12-24）：作物在農田頁、加工品在加工頁，可以交的按「交訂單」過去。
func TestOrderHintsOnPages(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	p.goPage("plots")
	notContains(t, p.Text, "訂單要的作物")
	p.goPage("orders") // 第一次打開才有訂單
	npc := ""
	for code, n := range npcorder.NPCs {
		if !n.VIP {
			npc = code
		}
	}
	later := e.clock.Now().Add(time.Hour)
	st := npcorder.State{NextID: 9, RefillAt: later, Orders: []npcorder.Order{
		{ID: 1, NPC: npc, Items: []npcorder.Line{{Code: "wheat", Qty: 10}}, Reward: 100, Expires: later},
		{ID: 2, NPC: npc, Items: []npcorder.Line{{Code: "flour", Qty: 2}}, Reward: 100, Expires: later}}}
	raw, err := json.Marshal(st.Encode())
	if err != nil {
		t.Fatal(err)
	}
	e.exec("UPDATE farm_tools SET settings = $1::json WHERE tool_code = $2", string(raw), npcorder.ToolCode)
	e.setInventory(pid, "wheat", 12)
	p.goPage("plots")
	contains(t, p.Text, "訂單要的作物", "✅ **小麥** ×10（持有 12）")
	notContains(t, p.Text, "麵粉")
	p.goPage("craft")
	contains(t, p.Text, "訂單要的加工品", "⬜ **麵粉** ×2（持有 0）")
	p.click("交訂單")
	contains(t, p.Text, "NPC 訂單")
	p.goPage("plots")
	p.click("交訂單")
	p.click("交貨 #1")
	contains(t, p.Text, "✅")
}
