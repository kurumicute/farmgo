package services

import (
	"testing"

	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/town"
)

// 建造費看成員昨天的平均收入 B（2026-12-21）：負的、沒有紀錄的成員算 0；別的群組的成員不算。
func TestTownBuildBaseFromMemberIncome(t *testing.T) {
	e := setup(t)
	home := e.group("主群組")
	a := e.townFarmer("阿明", home, 0)
	b := e.townFarmer("阿華", home, 0)
	e.townFarmer("阿美", home, 0) // 沒有紀錄：算 0
	other := e.townFarmer("外人", e.group("別的群組"), 0)
	// 測試時鐘 2026-01-01 08:00（台灣）：昨天是 2025-12-31
	e.exec("INSERT INTO farm_daily_stats (farm_id, day, net_gold) VALUES ($1, '2025-12-31', 300000), ($2, '2025-12-31', -50000), ($3, '2025-12-31', 9000000), ($1, '2025-12-30', 9000000)",
		e.farmID(a), e.farmID(b), e.farmID(other))
	v := e.town(a)
	if v.BuildBase != 100_000 {
		t.Fatal(v.BuildBase)
	}
	if m := e.townBuilding(a, town.Market); m.Target != town.BuildCost(town.Market, 1, 100_000) || m.Target != 94_410 {
		t.Fatalf("%+v", m)
	}
	e.exec("DELETE FROM farm_daily_stats WHERE day < '2026-01-01'")
	e.invariant()
}

// 一次性的改價調整：蓋好的等級依新價格重算，多付的依捐款比例退回；募集中的目標改成新價格，進度夠就升級。只能執行一次，試算不寫入。
func TestRepriceTownBuilds(t *testing.T) {
	e := setup(t)
	home := e.group("主群組")
	a := e.townFarmer("阿明", home, 300_000)
	b := e.townFarmer("阿華", home, 300_000)
	e.exec("INSERT INTO farm_daily_stats (farm_id, day, net_gold) VALUES ($1, '2025-12-31', 100000), ($2, '2025-12-31', 100000)",
		e.farmID(a), e.farmID(b))
	// 舊價格（B = 10 萬）：Lv.1 94,410，阿明 6 萬、阿華 34,410 蓋好；再捐 5 萬給 Lv.2（目標 141,615）
	e.ok(e.s.DonateTown(e.ctx, a, town.Market, town.KindUpgrade, 60_000))
	e.ok(e.s.DonateTown(e.ctx, b, town.Market, town.KindUpgrade, 60_000))
	e.ok(e.s.DonateTown(e.ctx, a, town.Market, town.KindUpgrade, 50_000))
	if m := e.townBuilding(a, town.Market); m.Level != 1 || m.Progress != 50_000 || m.Target != 141_615 {
		t.Fatalf("%+v", m)
	}
	// 收入降到 0：新價格全部是最低建造費（Lv.1 5,000、Lv.2 7,500、Lv.3 11,250、Lv.4 16,875、Lv.5 25,313）
	e.exec("DELETE FROM farm_daily_stats WHERE day < '2026-01-01'")
	goldA, goldB := e.gold(a), e.gold(b)

	dry := must[TownRepriceReport](t)(e.a.RepriceTownBuilds(e.ctx, "root", false))
	if dry.Applied || len(dry.Buildings) != 1 || e.gold(a) != goldA || e.townBuilding(a, town.Market).Level != 1 {
		t.Fatalf("%+v", dry)
	}
	rep := must[TownRepriceReport](t)(e.a.RepriceTownBuilds(e.ctx, "root", true))
	row := rep.Buildings[0]
	// 蓋好的 Lv.1 付了 94,410，新價格 5,000：退 89,410；募集中的 5 萬升到 Lv.4（7,500 + 11,250 + 16,875），剩 14,375 給 Lv.5
	if !rep.Applied || row.Paid != 94_410 || row.NewCost != 5_000 || row.Refund != 89_410 || row.NewLevel != 4 || row.Progress != 14_375 || row.NewTarget != 25_313 {
		t.Fatalf("%+v", row)
	}
	gotA, gotB := e.gold(a)-goldA, e.gold(b)-goldB
	if gotA+gotB != 89_410 || gotA <= gotB || len(rep.Refunds) != 2 {
		t.Fatal(gotA, gotB, rep.Refunds)
	}
	if m := e.townBuilding(a, town.Market); m.Level != 4 || m.Progress != 14_375 || m.Target != 25_313 || !m.TargetLocked {
		t.Fatalf("%+v", m)
	}
	if n := e.scalar("SELECT count(*) FROM game_transactions WHERE event_type = 'town_donate' AND gold_delta > 0"); n != 2 {
		t.Fatal(n)
	}
	_, err := e.a.RepriceTownBuilds(e.ctx, "root", true)
	wantMsg(t, err, gameerr.Validation, "已經調整過")
	e.invariant()
}
