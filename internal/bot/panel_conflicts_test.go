package bot

import (
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/internal/game/balance"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/fishing"
)

// 道具與機器衝突的設定（2026-12-22）：在面板上按得到、按完看得到結果。

func TestFeastHoldButton(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.exec("UPDATE farms SET level = 20, academy_plant = 30 WHERE player_id = $1", pid)
	p.goPage("academy")
	if slices.Contains(p.labels(), "留給豐收祭") {
		t.Fatal("沒有自動收割機時不用顯示")
	}
	for code, n := range exploration.Machines["auto_harvester"].Materials {
		e.setInventory(pid, code, n)
	}
	if _, err := e.admin.BuildMachine(e.ctx, pid, "auto_harvester"); err != nil {
		t.Fatal(err)
	}
	p.goPage("academy")
	p.click("留給豐收祭")
	contains(t, p.Text, "作物留給豐收祭", "發動後自動恢復收成")
	p.click("恢復自動收割")
	contains(t, p.Text, "自動收割機照常收成")
	if !slices.Contains(p.labels(), "留給豐收祭") {
		t.Fatal("可以再打開", p.labels())
	}
}

func TestAutoFisherBaitMenu(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.admin.AutoFishRng = func() float64 { return 0.3 }
	e.exec("UPDATE farms SET level = 30 WHERE player_id = $1", pid)
	e.setGold(pid, 5_000_000)
	if _, err := e.admin.BuyItem(e.ctx, pid, balance.ToolAutoFisher, 1); err != nil {
		t.Fatal(err)
	}
	for _, g := range []struct {
		code string
		qty  int
	}{{"bamboo_rod", 1}, {"basic_line", 1}, {"worm_bait", 20}, {"lure_minnow", 1}} {
		if _, err := e.admin.BuyFishingGear(e.ctx, pid, g.code, g.qty); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.admin.EquipFishingGear(e.ctx, pid, fishing.LureCodes[0]); err != nil {
		t.Fatal(err)
	}
	p.goPage("autofisher")
	contains(t, p.Text, "你裝的是假餌，釣魚機不能用")
	if strings.Contains(p.Text, "先到「🛒 釣具商店」買") {
		t.Fatal("有魚餌可以選時不用叫玩家去買")
	}
	e.exec("UPDATE farm_fishing_gear SET quantity = 0 WHERE gear_code = 'worm_bait'") // 只剩假餌：要說去哪裡買
	p.goPage("autofisher")
	contains(t, p.Text, "👉 你身上沒有釣魚機能用的魚餌，先到「🛒 釣具商店」買")
	e.exec("UPDATE farm_fishing_gear SET quantity = 20 WHERE gear_code = 'worm_bait'")
	p.goPage("autofisher")
	if opts := strings.Join(p.options("釣魚機用哪種魚餌"), ","); opts != "equipped,worm_bait" {
		t.Fatal("只列出釣魚機能用的魚餌：", opts)
	}
	p.choose("釣魚機用哪種魚餌", "worm_bait")
	contains(t, p.Text, "🤖 釣魚機固定用普通蚯蚓")
	e.clock.Advance((10 * time.Minute).Seconds())
	p.goPage("autofisher")
	contains(t, p.Text, "運作中", "還能釣 **18** 條")
}
