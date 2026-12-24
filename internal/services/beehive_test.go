package services

import (
	"slices"
	"strings"
	"testing"

	"farmgm/internal/game/beehive"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/weather"
)

// 蜂箱（2026-11-20）：放置、搬移、那一格不能種、全部種滿跳過、產蜜、升級。
func TestBeehive(t *testing.T) {
	e := setup(t)
	defer func() { weather.Fixed = weather.Cloudy }()
	pid := e.player()
	e.setGoldRecorded(pid, 100_000)
	e.exec("UPDATE farms SET level = 2 WHERE player_id = $1", pid)
	_, err := e.s.PlaceBeehive(e.ctx, pid, 1)
	wantMsg(t, err, gameerr.Validation, "Lv.3")

	e.exec("UPDATE farms SET level = 3 WHERE player_id = $1", pid)
	r := e.ok(e.s.PlaceBeehive(e.ctx, pid, 1))
	if r.GoldDelta != -beehive.Price(1) {
		t.Fatal(r.Message)
	}
	r = e.ok(e.s.PlaceBeehive(e.ctx, pid, 2)) // 搬家
	if r.GoldDelta != -beehive.MoveFee() || !strings.Contains(r.Message, "搬到第 2 格") {
		t.Fatal(r.Message)
	}
	st := e.status(pid)
	if st.Beehive == nil || st.Beehive.Plot != 2 || st.Plots[1].State != rules.PlotBeehive || st.Plots[0].State != rules.PlotEmpty {
		t.Fatalf("%+v", st.Plots)
	}

	// 蜂箱那一格不能種；全部種滿會跳過
	e.ok(e.s.BuySeeds(e.ctx, pid, "wheat", 1))
	_, err = e.s.PlantCrop(e.ctx, pid, 2, "wheat")
	wantKind(t, err, gameerr.PlotOccupied)
	e.ok(e.s.PlantAll(e.ctx, pid, "wheat"))
	st = e.status(pid)
	if st.Plots[1].State != rules.PlotBeehive || st.EmptyPlots() != 0 {
		t.Fatalf("%+v", st.Plots)
	}
	_, err = e.s.PlaceBeehive(e.ctx, pid, 1)
	wantKind(t, err, gameerr.PlotOccupied) // 只能放在空地

	// 每 12 小時產一次蜂蜜（天氣不影響）
	_, err = e.s.CollectHoney(e.ctx, pid)
	wantMsg(t, err, gameerr.Validation, "還沒有蜂蜜")
	e.clock.Advance(float64(2 * beehive.IntervalSeconds()))
	e.ok(e.s.CollectHoney(e.ctx, pid))
	if e.qty(pid, beehive.Honey) != 2*beehive.HoneyPerInterval(1) {
		t.Fatal(e.qty(pid, beehive.Honey))
	}

	r = e.ok(e.s.UpgradeBeehive(e.ctx, pid))
	if r.GoldDelta != -beehive.Price(2) {
		t.Fatal(r.Message)
	}
	if v, _ := e.s.Beehive(e.ctx, pid); v.Hive.Level != 2 || v.Hive.Capacity() != beehive.Capacity(2) {
		t.Fatalf("%+v", v)
	}
	// 2026-11-21 起最高 Lv.5
	e.setGoldRecorded(pid, 400_000)
	for lv := 3; lv <= beehive.MaxLevel(); lv++ {
		if r := e.ok(e.s.UpgradeBeehive(e.ctx, pid)); r.GoldDelta != -beehive.Price(lv) {
			t.Fatal(lv, r.Message)
		}
	}
	_, err = e.s.UpgradeBeehive(e.ctx, pid)
	wantMsg(t, err, gameerr.Validation, "最高等級（Lv.5）")
	if v, _ := e.s.Beehive(e.ctx, pid); v.Hive.Level != 5 {
		t.Fatalf("%+v", v)
	}
	e.invariant()
}

// 蜂箱授粉讓周圍作物收成變多（2026-12-24）：只算蜂箱放好之後種下的；不在周圍的格子沒有。
func TestBeehiveYieldBonus(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.setGoldRecorded(pid, 500_000)
	e.exec("UPDATE farms SET level = 3, warehouse_capacity = 1000 WHERE player_id = $1", pid)
	e.exec(`INSERT INTO farm_plots (farm_id, plot_number) SELECT f.id, n FROM farms f, generate_series(5, 16) AS n
		WHERE f.player_id = $1`, pid)
	e.s.PetRng = func() float64 { return 0 } // 小數部分一律進位
	e.ok(e.s.BuySeeds(e.ctx, pid, "wheat", 3))
	e.ok(e.s.PlantCrop(e.ctx, pid, 1, "wheat")) // 蜂箱還沒放
	e.clock.Advance(1)
	e.ok(e.s.PlaceBeehive(e.ctx, pid, 6))
	e.clock.Advance(1)
	e.ok(e.s.PlantCrop(e.ctx, pid, 2, "wheat"))  // 周圍
	e.ok(e.s.PlantCrop(e.ctx, pid, 16, "wheat")) // 不在周圍
	e.exec("UPDATE farm_plots SET remaining_quantity = 50, mutation = 'none', quality = 'normal', watered_at = planted_at, ready_at = planted_at + interval '1 minute' WHERE crop_type_id IS NOT NULL")
	e.clock.Advance(120)
	for plot, want := range map[int]int{1: 50, 2: 54, 16: 50} { // Lv.1 +8%
		r := e.ok(e.s.HarvestCrop(e.ctx, pid, plot))
		if r.Quantity != want || strings.Contains(r.Message, "蜜蜂授粉 +4 個") != (want == 54) {
			t.Errorf("第 %d 格：%d，應該是 %d（%s）", plot, r.Quantity, want, r.Message)
		}
	}
	e.invariant()
}

// 拆除蜂箱（2026-11-20）：蜂蜜先收進倉庫、倉庫放不下時不拆、拆完那一格可以種、重新放置要再付放置費。
func TestRemoveBeehive(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.setGoldRecorded(pid, 100_000)
	e.exec("UPDATE farms SET level = 3 WHERE player_id = $1", pid)
	_, err := e.s.RemoveBeehive(e.ctx, pid)
	wantMsg(t, err, gameerr.Validation, "還沒有蜂箱")

	e.ok(e.s.PlaceBeehive(e.ctx, pid, 1))
	e.ok(e.s.UpgradeBeehive(e.ctx, pid))
	e.clock.Advance(float64(2 * beehive.IntervalSeconds())) // Lv.2 每次 4 罐，共 8 罐

	// 倉庫放不下全部蜂蜜：不拆
	e.exec("UPDATE farms SET warehouse_capacity = 2 WHERE player_id = $1", pid)
	_, err = e.s.RemoveBeehive(e.ctx, pid)
	wantMsg(t, err, gameerr.WarehouseFull, "還有 8 罐蜂蜜")
	if v, _ := e.s.Beehive(e.ctx, pid); !v.Hive.Placed() {
		t.Fatal("失敗時蜂箱要保留")
	}
	e.exec("UPDATE farms SET warehouse_capacity = 200 WHERE player_id = $1", pid)

	gold := e.gold(pid)
	r := e.ok(e.s.RemoveBeehive(e.ctx, pid))
	if !strings.Contains(r.Message, "已拆除第 1 格") || !strings.Contains(r.Message, "8 罐蜂蜜") || e.qty(pid, beehive.Honey) != 8 {
		t.Fatal(r.Message, e.qty(pid, beehive.Honey))
	}
	if e.gold(pid) != gold {
		t.Fatal("拆除不退費也不收費")
	}
	if v, _ := e.s.Beehive(e.ctx, pid); v.Hive.Placed() || !slices.Contains(v.EmptyPlots, 1) {
		t.Fatalf("%+v", v)
	}
	st := e.status(pid)
	if st.Beehive != nil || st.Plots[0].State != rules.PlotEmpty {
		t.Fatalf("%+v", st.Plots[0])
	}
	e.ok(e.s.BuySeeds(e.ctx, pid, "wheat", 1))
	e.ok(e.s.PlantCrop(e.ctx, pid, 1, "wheat")) // 那一格可以種了
	_, err = e.s.RemoveBeehive(e.ctx, pid)
	wantMsg(t, err, gameerr.Validation, "還沒有蜂箱")

	// 重新放置要再付放置費，等級從 Lv.1 開始
	r = e.ok(e.s.PlaceBeehive(e.ctx, pid, 2))
	if r.GoldDelta != -beehive.Price(1) {
		t.Fatal(r.Message)
	}
	if v, _ := e.s.Beehive(e.ctx, pid); v.Hive.Level != 1 || v.Hive.Honey != 0 {
		t.Fatalf("%+v", v.Hive)
	}
	e.invariant()
}

// 第二塊農田的蜂箱（2026-12-06 使用者要求）：每塊農田各放 1 個、各自產蜜與升級；同一塊農田再選空地是搬家。
func TestSecondBeehive(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.setGoldRecorded(pid, 200_000)
	e.exec("UPDATE farms SET level = 3 WHERE player_id = $1", pid)
	e.exec(`INSERT INTO farm_plots (farm_id, plot_number) SELECT f.id, n FROM farms f, generate_series(5, 20) AS n
		WHERE f.player_id = $1`, pid)
	e.ok(e.s.PlaceBeehive(e.ctx, pid, 1))
	r := e.ok(e.s.PlaceBeehive(e.ctx, pid, 17)) // 第二塊農田：新蜂箱
	if r.GoldDelta != -beehive.Price(1) || !strings.Contains(r.Message, "第 2 個蜂箱") {
		t.Fatal(r.Message)
	}
	r = e.ok(e.s.PlaceBeehive(e.ctx, pid, 20)) // 同一塊農田：搬家
	if r.GoldDelta != -beehive.MoveFee() || !strings.Contains(r.Message, "從第 17 格搬到第 20 格") {
		t.Fatal(r.Message)
	}
	st := e.status(pid)
	if len(st.Hives) != 2 || st.Plots[0].State != rules.PlotBeehive || st.Plots[19].State != rules.PlotBeehive || st.Plots[16].State != rules.PlotEmpty {
		t.Fatalf("%+v", st.Hives)
	}
	if v := must[BeehiveView](t)(e.s.Beehive(e.ctx, pid)); len(v.Hives) != 2 || v.Fields != 2 ||
		!slices.Contains(v.Covered, 2) || !slices.Contains(v.Covered, 19) || slices.Contains(v.EmptyPlots, 20) {
		t.Fatalf("%+v", v)
	}
	// 兩格蜂箱都不能種
	e.ok(e.s.PlantAll(e.ctx, pid, "wheat"))
	if st := e.status(pid); st.Plots[0].State != rules.PlotBeehive || st.Plots[19].State != rules.PlotBeehive {
		t.Fatal("蜂箱那一格不種")
	}
	// 各自產蜜：兩個都滿 2 批
	e.clock.Advance(float64(2 * beehive.IntervalSeconds()))
	e.ok(e.s.CollectHoney(e.ctx, pid))
	if e.qty(pid, beehive.Honey) != 2*2*beehive.HoneyPerInterval(1) {
		t.Fatal(e.qty(pid, beehive.Honey))
	}
	// 各自升級、拆除
	e.ok(e.s.UpgradeBeehiveAt(e.ctx, pid, 20))
	v := must[BeehiveView](t)(e.s.Beehive(e.ctx, pid))
	if v.Hives[0].Level != 1 || v.Hives[1].Level != 2 {
		t.Fatalf("%+v", v.Hives)
	}
	_, err := e.s.UpgradeBeehiveAt(e.ctx, pid, 5)
	wantMsg(t, err, gameerr.NotFound, "第 5 格沒有蜂箱")
	e.ok(e.s.RemoveBeehiveAt(e.ctx, pid, 1))
	if v := must[BeehiveView](t)(e.s.Beehive(e.ctx, pid)); len(v.Hives) != 1 || v.Hive.Plot != 20 || v.Hive.Level != 2 {
		t.Fatalf("拆掉第一個後第二個變成第一個：%+v", v.Hives)
	}
	e.invariant()
}
