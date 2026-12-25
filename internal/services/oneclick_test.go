package services

// 一鍵收成並重種（Go 版新增，2026-11-18）。

import (
	"slices"
	"strings"
	"testing"

	"farmgm/internal/game/balance"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/seedlab"
)

func TestHarvestAndReplantKeepsCropsAndBuysSeeds(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.setGoldRecorded(pid, 1_000)
	e.grow(pid, 1, "wheat")
	e.grow(pid, 2, "wheat")
	e.grow(pid, 3, "carrot")
	e.give(pid, "seed_wheat", 1) // 小麥種子有 1 顆，另一顆要補買
	e.clock.Advance(2*3600 + 60) // 小麥、胡蘿蔔都成熟，還沒乾枯
	gold := e.status(pid).Gold
	m := e.ok(e.s.HarvestAndReplant(e.ctx, pid)).Message
	if !strings.Contains(m, "🌱 重種：") || !strings.Contains(m, "在 2 格種下小麥（購買 1 顆種子）") || !strings.Contains(m, "在 1 格種下胡蘿蔔（購買 1 顆種子）") {
		t.Fatal(m)
	}
	st := e.status(pid)
	want := map[int]string{1: "wheat", 2: "wheat", 3: "carrot"}
	for _, p := range st.Plots {
		code, ok := want[p.PlotNumber]
		if !ok {
			if p.State != rules.PlotEmpty { // 原本空著的土地不會被種
				t.Fatal(p.PlotNumber, p.State)
			}
			continue
		}
		if p.CropCode == nil || *p.CropCode != code || p.State == rules.PlotEmpty || p.State == rules.PlotReady {
			t.Fatalf("第 %d 格：%+v", p.PlotNumber, p)
		}
	}
	if n := e.qty(pid, "seed_wheat"); n != 0 {
		t.Fatal("小麥種子應該用完", n)
	}
	if st.Gold >= gold {
		t.Fatal("應該扣了補買種子的錢", gold, st.Gold)
	}
	if !e.goldMatchesTransactions() {
		t.Fatal("金幣與交易紀錄不一致")
	}
}

func TestHarvestAndReplantWithoutGoldStillHarvests(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.grow(pid, 1, "wheat")
	e.clock.Advance(2*3600 + 60) // 小麥、胡蘿蔔都成熟，還沒乾枯
	e.setGoldRecorded(pid, 0)
	m := e.ok(e.s.HarvestAndReplant(e.ctx, pid)).Message
	if !strings.Contains(m, "收成 1 格") || !strings.Contains(m, "金幣不足") {
		t.Fatal(m)
	}
	if p := e.status(pid).Plots[0]; p.State != rules.PlotEmpty {
		t.Fatal(p.State)
	}
}

// addLabSeed 直接放一顆特殊種子到種子庫（四種基因都是 gene 級），回傳 ID。
func (e *env) addLabSeed(pid int64, crop, mutation string, gene int) int64 {
	e.t.Helper()
	return int64(e.scalar(`INSERT INTO lab_seeds (farm_id, breeder_farm_id, crop_code, gene_growth, gene_yield, gene_quality, gene_mutation,
		generation, mutation, status, created_at, updated_at)
		SELECT id, id, $2, $4, $4, $4, $4, 1, $3, 'stored', $5, $5 FROM farms WHERE player_id = $1 RETURNING id::int`,
		pid, crop, mutation, gene, e.clock.Now()))
}

// statusOf 特殊種子的狀態。
func (e *env) statusOf(id int64) string {
	e.t.Helper()
	return e.text("SELECT status FROM lab_seeds WHERE id = $1", id)
}

// 特殊種子種的土地收成後種回同作物、同突變的特殊種子（2026-12-25）：每一種留下基因合計最高的 1 顆，其他從高的開始種；
// 別種突變、開放借花粉、在播種機鎖定的不動；不夠的格子留空，不會改種（也不會補買）一般種子。
func TestHarvestAndReplantLabSeeds(t *testing.T) {
	e := setup(t)
	pid := e.labOwner("阿明", e.group("主群組"))
	e.s.LabRng = func() float64 { return 0.99 } // 收成不會取回種子
	plant := func(ids ...int64) {
		t.Helper()
		e.ok(e.s.PlantLabSeeds(e.ctx, pid, ids))
		e.ok(e.s.WaterAll(e.ctx, pid))
		e.clock.Advance(2*3600 + 60)
	}
	replant := func() string { t.Helper(); return e.ok(e.s.HarvestAndReplant(e.ctx, pid)).Message }
	planted := func(want ...int64) {
		t.Helper()
		var got []int64
		for _, id := range want {
			if e.statusOf(id) == "planted" {
				got = append(got, id)
			}
		}
		if n := e.scalar("SELECT count(*)::int FROM farm_plots WHERE lab_seed_id IS NOT NULL"); !slices.Equal(got, want) || n != len(want) {
			t.Fatal(got, want, n)
		}
	}

	// 3 格普通突變的特殊小麥：種子庫剩 3 顆同種（基因 2、5、3），留下最好的，種另外 2 顆
	plant(e.addLabSeed(pid, "wheat", "none", 1), e.addLabSeed(pid, "wheat", "none", 1), e.addLabSeed(pid, "wheat", "none", 1))
	low, best, mid := e.addLabSeed(pid, "wheat", "none", 2), e.addLabSeed(pid, "wheat", "none", 5), e.addLabSeed(pid, "wheat", "none", 3)
	golden, carrot := e.addLabSeed(pid, "wheat", "golden", 5), e.addLabSeed(pid, "carrot", "none", 5)
	gold := e.status(pid).Gold
	m := replant()
	if !strings.Contains(m, "🌱 重種：🧪 在 2 格種下特殊小麥；種子不夠（最好的 1 顆會留著），還有 1 格空著") {
		t.Fatal(m)
	}
	planted(mid, low)
	if n := e.scalar("SELECT lab_seed_id::int FROM farm_plots WHERE plot_number = 1"); int64(n) != mid {
		t.Fatal("好的先種", n, mid)
	}
	if e.statusOf(best) != "stored" || e.statusOf(golden) != "stored" || e.statusOf(carrot) != "stored" || e.status(pid).Gold != gold {
		t.Fatal("留 1 顆，別種不動，也不花錢買種子", m)
	}

	// 只剩 1 顆：不種
	e.ok(e.s.WaterAll(e.ctx, pid))
	e.clock.Advance(2*3600 + 60)
	if m = replant(); !strings.Contains(m, "特殊小麥的種子不夠（最好的 1 顆會留著），沒有重種") {
		t.Fatal(m)
	}
	planted()

	// 同突變才算同一種；一樣好時留下能育苗的
	plant(golden)
	free, gift := e.addLabSeed(pid, "wheat", "golden", 4), e.addLabSeed(pid, "wheat", "golden", 4)
	e.exec("UPDATE lab_seeds SET no_clone = true WHERE id = $1", gift)
	if m = replant(); !strings.Contains(m, "在 1 格種下特殊小麥✨"+balance.Mutations["golden"]) {
		t.Fatal(m)
	}
	planted(gift)
	if e.statusOf(free) != "stored" || e.statusOf(best) != "stored" {
		t.Fatal(e.statusOf(free), e.statusOf(best))
	}

	// 開放借花粉、在播種機鎖定的不種；最好的就是它們時，剩下的那顆可以種
	e.ok(e.s.WaterAll(e.ctx, pid))
	e.clock.Advance(2*3600 + 60)
	open, kept := e.addLabSeed(pid, "wheat", "golden", 5), e.addLabSeed(pid, "wheat", "golden", 5)
	e.exec("UPDATE lab_seeds SET pollen_open = true WHERE id = $1", open)
	e.exec(`INSERT INTO farm_tools (farm_id, tool_code, enabled, acquired_at, settings)
		SELECT id, $2, false, $3, json_build_object('keep_seeds', json_build_array($4::bigint)) FROM farms WHERE player_id = $1`,
		pid, balance.ToolAutoPlanterPlus, e.clock.Now(), kept)
	replant()
	planted(free)
	if e.statusOf(open) != "stored" || e.statusOf(kept) != "stored" {
		t.Fatal(e.statusOf(open), e.statusOf(kept))
	}

	// 鎖定的不是最好的：最好的那顆還是要留，沒有可以種的
	e.ok(e.s.WaterAll(e.ctx, pid))
	e.clock.Advance(2*3600 + 60)
	top := e.addLabSeed(pid, "wheat", "golden", 5)
	e.exec("UPDATE lab_seeds SET gene_yield = 1 WHERE id IN ($1, $2)", open, kept)
	if m = replant(); !strings.Contains(m, "最好的 1 顆會留著") || e.statusOf(top) != "stored" {
		t.Fatal(m)
	}
	planted()
	e.exec("UPDATE lab_seeds SET gene_yield = 5 WHERE id IN ($1, $2)", open, kept)
	e.ok(e.s.PlantLabSeeds(e.ctx, pid, []int64{top}))

	// 收成取回的種子也能馬上種回去；一般種子的土地照舊重種
	e.ok(e.s.WaterAll(e.ctx, pid))
	e.grow(pid, 2, "wheat")
	e.exec("UPDATE lab_seeds SET pollen_open = false")
	e.exec("UPDATE farm_tools SET settings = '{}' WHERE tool_code = $1", balance.ToolAutoPlanterPlus)
	e.exec("UPDATE lab_seeds SET status = 'used' WHERE id = $1", open)
	e.clock.Advance(2*3600 + 60)
	e.s.LabRng = func() float64 { return 0 }
	m = replant()
	if n := e.scalar("SELECT count(*)::int FROM lab_seeds WHERE mutation = 'golden' AND status = 'stored'"); n != 1 || e.statusOf(kept) != "stored" {
		t.Fatal("留下 1 顆，種下的是剛取回的", n, m)
	}
	if !strings.Contains(m, "在 1 格種下小麥") || !strings.Contains(m, "在 1 格種下特殊小麥✨") {
		t.Fatal(m)
	}
	if seedlab.Current().InheritBP <= 0 {
		t.Fatal("這個測試需要有取回的機率")
	}
	e.invariant()
}
