package services

import (
	"strings"
	"testing"

	"farmgm/internal/game/balance"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/seedlab"
)

// TestSeedLabSpecialHybrids 2026-12-09 新增的特殊雜交作物：收成掉素材、菌絲麥的菇房加成、黑糖蜜配方、寶石莓被偷上限。
func TestSeedLabSpecialHybrids(t *testing.T) {
	e := setup(t)
	pid := e.labOwner("阿明", e.group("主群組"))
	e.exec(`INSERT INTO lab_seeds (farm_id, breeder_farm_id, crop_code, gene_growth, gene_yield, gene_quality, gene_mutation)
		SELECT id, id, c, 1, 1, 1, 1 FROM farms, unnest($2::text[]) AS c WHERE player_id = $1`,
		pid, []string{"woodear_gourd", "herb_berry", "spore_wheat", "spore_wheat"})

	// 菇木瓜：收成時額外得到木屑（u = 0 → 一定掉、數量取最小值 1）
	wood := e.labSeed(pid, "woodear_gourd")
	e.ok(e.s.PlantLabSeed(e.ctx, pid, wood.ID, 1))
	e.ok(e.s.WaterCrop(e.ctx, pid, 1))
	// 菌絲麥種 2 格：地下菇房（Lv.5 已開放）的稀有菇機率 +6%
	for plot := 2; plot <= 3; plot++ {
		spore := e.labSeed(pid, "spore_wheat")
		e.ok(e.s.PlantLabSeed(e.ctx, pid, spore.ID, plot))
	}
	if v := e.cellar(pid); v.SporePct != 6 {
		t.Fatalf("菌絲麥 2 格應該 +6%%：%d", v.SporePct)
	}
	e.s.LabRng = func() float64 { return 0 }
	e.clock.Advance(43200)
	r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1))
	if !strings.Contains(r.Message, "木屑 +1") || e.sawdust(pid) != 1 {
		t.Fatal(r.Message, e.sawdust(pid))
	}

	// 百草莓：u = 0.99 → 數量取最大值 2（掉落機率 100%，u = 0.99 也會掉）
	herb := e.labSeed(pid, "herb_berry")
	e.ok(e.s.PlantLabSeed(e.ctx, pid, herb.ID, 4))
	e.ok(e.s.WaterCrop(e.ctx, pid, 4))
	e.s.LabRng = func() float64 { return 0.99 }
	e.clock.Advance(21600)
	r = e.ok(e.s.HarvestCrop(e.ctx, pid, 4))
	if !strings.Contains(r.Message, "藥草 +2") || e.qty(pid, seedlab.MatHerb) != 2 {
		t.Fatal(r.Message, e.qty(pid, seedlab.MatHerb))
	}
	// 一般作物不掉素材
	if e.qty(pid, seedlab.MatResin) != 0 || e.qty(pid, "gear") != 0 {
		t.Fatal("不該掉其他素材")
	}

	// 黑糖蜜：果醬工坊用糖蜜甜菜加工（介紹網站不列出原料是雜交作物的配方）
	if FindRecipe("黑糖蜜") != "molasses" || balance.Recipes["molasses"].Inputs["sugar_beet"] != 3 {
		t.Fatal("找不到黑糖蜜配方")
	}
	// 寶石莓每次最多被偷 1 顆
	if balance.StealMax("gem_berry") != 1 || balance.StealMax("purple_berry") != balance.StealMaxPerAction {
		t.Fatal("寶石莓的被偷上限錯誤")
	}
	if exploration.Materials["gear"].Name == "" {
		t.Fatal("齒輪不是素材")
	}
	e.invariant()
}
