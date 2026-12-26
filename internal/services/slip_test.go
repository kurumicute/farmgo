package services

// 🧑‍🏫 釣魚師傅支援、真正的釣魚大師（2026-12-26）：無故脫鉤的機率。

import (
	"testing"

	"farmgm/internal/game/academy"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

func TestSlipPct(t *testing.T) {
	base := fishing.Settings{BaseSuccessPct: 90}
	master, angler := boat.CastItems{Master: true}, academy.Perks{Angler: true}
	for _, c := range []struct {
		name  string
		s     fishing.Settings
		items boat.CastItems
		p     academy.Perks
		want  int
	}{
		{"沒有加成", base, boat.CastItems{}, academy.Perks{}, 10},
		{"師傅支援", base, master, academy.Perks{}, 2},
		{"釣魚大師", base, boat.CastItems{}, angler, 0},
		{"兩個都有取最低", base, master, angler, 0},
		{"設定本來就更低時不會變高", fishing.Settings{BaseSuccessPct: 99}, master, academy.Perks{}, 1},
	} {
		if got := slipPct(c.s, c.items, c.p); got != c.want {
			t.Errorf("%s：%d%%，應該是 %d%%", c.name, got, c.want)
		}
	}
}

// slips 在目前的釣點拋 n 竿，回傳有幾竿會無故脫鉤。
func (e *env) slips(pid int64, n int) int {
	e.t.Helper()
	out := 0
	for range n {
		v := e.view(e.f.StartFishing(e.ctx, pid))
		out += e.scalar("SELECT count(*) FROM fishing_sessions WHERE id = $1 AND state->>'slip_turn' IS NOT NULL", v.ID)
		e.giveUp(pid, v)
	}
	return out
}

func TestMasterSupportLowersSlip(t *testing.T) {
	e := setup(t)
	pid := e.sailor(1, "worm_bait")
	e.setFishingSettings(successPct(50)) // 沒有道具時一半的竿會脫鉤，差別才明顯
	e.mustFeature(boat.ConfigKey, featurecfg.Value{"master_casts": 40})
	e.exec("UPDATE farm_fishing_gear SET quantity = 9999")
	e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCoast))
	if n := e.slips(pid, 40); n < 8 {
		t.Fatal("沒有道具時應該有一半左右脫鉤", n)
	}
	if ov := e.fov(pid); ov.BaseSuccessPct != 50 {
		t.Fatal(ov.BaseSuccessPct)
	}
	// 5,000 金；用 1 個接下來 40 竿（測試設定）
	if r := e.ok(e.f.BuyBoatItem(e.ctx, pid, boat.ItemMaster, 2)); r.GoldDelta != -10_000 {
		t.Fatalf("%+v", r)
	}
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemMaster, false))
	if ov := e.fov(pid); ov.BaseSuccessPct != 98 || ov.Items.MasterLeft != 40 {
		t.Fatal(ov.BaseSuccessPct, ov.Items.MasterLeft)
	}
	// 小溪沒有效果、不扣次數
	e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCreek))
	e.slips(pid, 1)
	e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCoast))
	if left := e.boatState(pid).MasterLeft; left != 40 {
		t.Fatal("小溪不能扣次數", left)
	}
	if n := e.slips(pid, 40); n > 7 { // 2%：40 竿平均 0.8 次
		t.Fatal("師傅支援的 40 竿不應該常常脫鉤", n)
	}
	if left := e.boatState(pid).MasterLeft; left != 0 {
		t.Fatal(left)
	}
	if n := e.slips(pid, 40); n < 8 {
		t.Fatal("次數用完就恢復", n)
	}
}

func TestTrueFishingMasterNeverSlips(t *testing.T) {
	e := setup(t)
	pid := e.sailor(1, "worm_bait")
	e.setFishingSettings(successPct(50))
	e.exec("UPDATE farm_fishing_gear SET quantity = 9999")
	e.give(pid, boat.ItemMaster, 2)
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemMaster, false))
	left := e.boatState(pid).MasterLeft
	e.academyAt(pid, 0, 0, 0, academy.MaxLevel-1)
	if ov := e.fov(pid); ov.BaseSuccessPct == 100 {
		t.Fatal("Lv.29 還不是釣魚大師")
	}
	e.academyAt(pid, 0, 0, 0, academy.MaxLevel)
	for _, spot := range []int{fishing.SpotCreek, fishing.SpotCoast} { // 所有釣點都有效
		e.ok(e.f.SetFishingSpot(e.ctx, pid, spot))
		if n := e.slips(pid, 25); n != 0 {
			t.Fatal("真正的釣魚大師不會脫鉤", spot, n)
		}
	}
	if ov := e.fov(pid); ov.BaseSuccessPct != 100 {
		t.Fatal(ov.BaseSuccessPct)
	}
	// 師傅支援用不到了：剩下的次數不扣、不能再買或用，漁船頁寫明原因
	if now := e.boatState(pid).MasterLeft; now != left {
		t.Fatal("剩下的次數不能白白扣掉", now, left)
	}
	_, err := e.f.BuyBoatItem(e.ctx, pid, boat.ItemMaster, 1)
	wantMsg(t, err, gameerr.Validation, "真正的釣魚大師")
	_, err = e.f.UseBoatItem(e.ctx, pid, boat.ItemMaster, false)
	wantMsg(t, err, gameerr.Validation, "真正的釣魚大師")
	for _, i := range must[BoatView](t)(e.f.FishingBoat(e.ctx, pid)).Items {
		if i.Code == boat.ItemMaster && (i.Usable || !i.NoNeed || i.Have != 1) {
			t.Fatalf("%+v", i)
		}
	}
}
