package services

import (
	"context"
	"testing"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/game/academy"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/repositories/farms"
	"farmgm/internal/repositories/repotest"
)

// 生長加速出錯的回收（2026-12-23）：退回當天的土地與研究、超額販售扣回、留 10%；通知後的花費自己負擔；只能執行一次。
func TestClawbackGrowthExcess(t *testing.T) {
	e := setup(t)
	pid := e.labOwner("阿明", e.group("主群組"))
	id := e.farmID(pid)
	tx := func(ev rules.EventType, item string, gold int) {
		t.Helper()
		repotest.Tx(t, e.d, func(ctx context.Context, dt *db.Tx) error {
			farm, err := farms.GetByID(ctx, dt, id, true)
			if err != nil {
				return err
			}
			farm.Gold += gold
			if err := e.s.saveFarm(ctx, dt, farm, db.C("gold", farm.Gold)); err != nil {
				return err
			}
			return e.s.record(ctx, dt, farm, ev, "測試", rec{ItemCode: item, Quantity: 1, GoldDelta: gold})
		})
	}
	// 昨天：最好的一天賣 100,000；學院種植 Lv.4
	e.exec("UPDATE farms SET academy_plant = 4, academy_breed = 9 WHERE player_id = $1", pid)
	tx(rules.EvSell, "wheat", 100_000)
	day := taipeiDayStart(e.clock.Now()).Add(24 * time.Hour)
	e.clock.Advance(day.Sub(e.clock.Now()).Seconds() + 60)
	opening, level := e.gold(pid), e.status(pid).Level
	plots := e.scalar("SELECT count(*) FROM farm_plots WHERE farm_id = $1", id)

	// 今天：賣 20,100,000、沙漏 500,000、外觀 1,000,000，擴建 2 格，種植升到 Lv.5、Lv.6 研究中
	tx(rules.EvSell, "slumber_melon", 20_100_000)
	tx(rules.EvBuyItem, balance.ItemHourglass, -500_000)
	tx(rules.EvBuyItem, "theme_night", -1_000_000)
	e.ok(e.s.UpgradeFarm(e.ctx, pid))
	e.ok(e.s.UpgradeFarm(e.ctx, pid))
	needs := academy.Current().Needs(academy.Plant, 5)
	if len(needs) == 0 {
		t.Fatal("Lv.5 要有素材")
	}
	for _, m := range needs {
		e.give(pid, m.Code, m.Qty)
	}
	e.ok(e.s.StartResearch(e.ctx, pid, academy.Plant, 5))
	e.clock.Advance(academy.Current().Duration(5).Seconds())
	e.ok(e.s.ClaimResearch(e.ctx, pid))
	e.ok(e.s.StartResearch(e.ctx, pid, academy.Plant, 6))
	// 新土地：一格一般種子、一格特殊種子
	e.give(pid, "seed_wheat", 1)
	e.ok(e.s.PlantCrop(e.ctx, pid, plots+1, "wheat"))
	e.ok(e.s.PlantLabSeed(e.ctx, pid, e.putSeed(pid, "wheat", 0, false), plots+2))
	seeds := e.bpQty(pid, "seed_wheat")

	p := GrowthClawbackParams{FarmIDs: []int64{id}, DayStart: day, ExcessUntil: e.clock.Now().Add(time.Minute), GrantPct: 10}
	want := opening + 100_000 + (20_000_000-500_000)/10
	before := e.gold(pid)
	dry := must[GrowthClawbackReport](t)(e.a.ClawbackGrowthExcess(e.ctx, "root", p, false))
	if r := dry.Rows[0]; dry.Applied || r.GoldAfter != want || r.Excess != 20_000_000 || r.Costs != 500_000 || r.Grant != 1_950_000 ||
		r.Opening != opening || r.LevelAfter != level || r.PlotsAfter != plots || r.CancelledJob == "" || r.Academy["種植"] != "5 → 4" {
		t.Fatalf("%+v", dry)
	}
	if e.gold(pid) != before || e.scalar("SELECT count(*) FROM farm_plots WHERE farm_id = $1", id) != plots+2 {
		t.Fatal("試算不能寫入")
	}

	// 通知之後買 50,000 的東西：從留下的金幣扣
	e.clock.Advance(3600)
	p.NoticeAt = e.clock.Now()
	e.clock.Advance(60)
	tx(rules.EvBuyItem, "theme_beach", -50_000)
	r := must[GrowthClawbackReport](t)(e.a.ClawbackGrowthExcess(e.ctx, "root", p, true))
	if !r.Applied || e.gold(pid) != want-50_000 {
		t.Fatalf("金幣 %d，應該是 %d：%+v", e.gold(pid), want-50_000, r)
	}
	if got := e.status(pid); got.Level != level || len(got.Plots) != plots {
		t.Fatalf("等級 %d、土地 %d", got.Level, len(got.Plots))
	}
	if e.scalar("SELECT academy_plant FROM farms WHERE id = $1", id) != 4 || e.scalar("SELECT academy_breed FROM farms WHERE id = $1", id) != 9 ||
		e.scalar("SELECT count(*) FROM academy_research WHERE farm_id = $1", id) != 0 {
		t.Fatal("學院沒有退回")
	}
	for _, m := range needs {
		if got := e.scalar("SELECT coalesce(sum(quantity), 0) FROM inventory_items WHERE farm_id = $1 AND item_code = $2", id, m.Code); got != m.Qty {
			t.Fatalf("素材 %s：%d，應該是 %d", m.Code, got, m.Qty)
		}
	}
	if e.bpQty(pid, "seed_wheat") != seeds+1 || e.scalar("SELECT count(*) FROM lab_seeds WHERE farm_id = $1 AND status = 'stored'", id) != 1 {
		t.Fatal("種子沒有退還")
	}
	if got := e.scalar("SELECT goods_sales_income FROM farm_daily_stats WHERE farm_id = $1 ORDER BY day DESC LIMIT 1", id); got != 100_000 {
		t.Fatalf("今天的販售統計 %d，應該回到最好的一天", got)
	}
	e.invariant()
	_, err := e.a.ClawbackGrowthExcess(e.ctx, "root", p, true)
	wantMsg(t, err, gameerr.Validation, "已經執行過")
	e.clock.Advance(86_400)
	_, err = e.a.ClawbackGrowthExcess(e.ctx, "root", p, true)
	wantMsg(t, err, gameerr.Validation, "只能在出錯的當天")
}
