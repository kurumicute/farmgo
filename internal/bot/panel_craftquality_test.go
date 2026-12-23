package bot

// 加工頁選品質、機器頁「各品質都做」、NPC 訂單看價值、販售有品質的加工品（2026-12-23）。

import (
	"slices"
	"testing"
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
