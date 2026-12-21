package services

import (
	"strings"
	"testing"

	"farmgm/internal/game/boat"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

// spotOf 魚種代碼 → 釣點（InitialFish）。
func spotOf(code string) int {
	for _, f := range fishing.InitialFish {
		if f.Code == code {
			return f.Spot
		}
	}
	return -1
}

func (e *env) farmLevel(pid int64, level, gold int) {
	e.t.Helper()
	e.exec("UPDATE farms SET level = $2, gold = $3 WHERE player_id = $1", pid, level, gold)
}

func TestBoatNeedsFarmLevelAndGold(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.farmLevel(pid, boat.FarmLevel(1)-1, 10_000_000)
	_, err := e.f.UpgradeBoat(e.ctx, pid)
	wantMsg(t, err, gameerr.Validation, "農場 Lv.")
	e.farmLevel(pid, boat.FarmLevel(1), boat.Price(1)-1)
	_, err = e.f.UpgradeBoat(e.ctx, pid)
	wantKind(t, err, gameerr.InsufficientGold)
	_, err = e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCoast)
	wantMsg(t, err, gameerr.Validation, "漁船")

	e.farmLevel(pid, boat.FarmLevel(1), boat.Price(1))
	r := e.ok(e.f.UpgradeBoat(e.ctx, pid))
	if r.Gold != 0 || !strings.Contains(r.Message, "舢舨") {
		t.Fatalf("%+v", r)
	}
	if n := e.scalar("SELECT count(*) FROM game_transactions WHERE event_type = 'buy_item' AND gold_delta = $1", -boat.Price(1)); n != 1 {
		t.Fatal(n)
	}
	v := must[BoatView](t)(e.f.FishingBoat(e.ctx, pid))
	if v.Level != 1 || v.Next == nil || v.Next.Level != 2 || v.Ready {
		t.Fatalf("%+v", v)
	}
	// Lv.3 專業漁船要防水船板
	e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCoast))
	e.exec("UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{level}', '2')::json WHERE tool_code = $1", boat.ToolCode)
	e.farmLevel(pid, 30, 10_000_000)
	_, err = e.f.UpgradeBoat(e.ctx, pid)
	wantMsg(t, err, gameerr.InsufficientItems, "防水船板")
	_, need := boat.Material(boat.LevelOffshore)
	e.give(pid, exploration.FishPlank, need)
	e.ok(e.f.UpgradeBoat(e.ctx, pid))
	if n := e.scalar("SELECT coalesce(sum(quantity), 0) FROM inventory_items WHERE item_code = $1", exploration.FishPlank); n != 0 {
		t.Fatal("船板沒扣", n)
	}
	if v := must[BoatView](t)(e.f.FishingBoat(e.ctx, pid)); v.Level != 3 || v.Spot != fishing.SpotCoast {
		t.Fatalf("%+v", v)
	}
}

func TestEachSpotOnlyHasItsOwnFish(t *testing.T) {
	for _, spot := range []int{fishing.SpotCreek, fishing.SpotCoast} {
		e := setup(t)
		pid := e.player()
		e.fisherWith(pid, "worm_bait", 5)
		if spot == fishing.SpotCoast {
			e.farmLevel(pid, boat.FarmLevel(1), boat.Price(1))
			e.ok(e.f.UpgradeBoat(e.ctx, pid))
			e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCoast))
		}
		seen := map[string]bool{}
		capturePools(t, seen)
		v := must[FishingView](t)(e.a.StartFishing(e.ctx, pid))
		if len(seen) == 0 || v.Spot != spot {
			t.Fatal(spot, v.Spot)
		}
		for code := range seen {
			if spotOf(code) != spot {
				t.Fatalf("%s 釣到了 %s（釣點 %d）", fishing.SpotNames[spot], code, spotOf(code))
			}
		}
		// 釣魚中不能換釣點
		_, err := e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCreek)
		if spot == fishing.SpotCoast {
			wantMsg(t, err, gameerr.Validation, "已經在釣魚")
		}
	}
}

func TestCoastStreakAndQualityRaisePrice(t *testing.T) {
	e := setup(t)
	e.fisher(11)
	pid := e.player()
	e.setFishingSettings(successPct(100))
	e.equipStarter(pid, 50)
	e.farmLevel(pid, boat.FarmLevel(1), boat.Price(1))
	e.ok(e.f.UpgradeBoat(e.ctx, pid))
	e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCoast))
	for i := 1; i <= 3; i++ {
		r := e.fight(pid, e.castAndHook(pid))
		if r.Status != "landed" {
			t.Fatal(r.Status)
		}
		if !strings.Contains(r.Boat, "連竿") || !strings.Contains(r.Boat, "品相") {
			t.Fatal(r.Boat)
		}
		var spec fishing.FishSpec
		for _, f := range fishing.InitialFish {
			if f.Code == r.Fish.Code {
				spec = f
			}
		}
		if spec.Spot != fishing.SpotCoast {
			t.Fatal(spec)
		}
		base := fishing.FishPrice(spec.MinPrice, spec.MaxPrice, spec.MinWeightG, spec.MaxWeightG, r.Fish.WeightG)
		if r.Fish.Price <= base { // 連竿 +2% 以上
			t.Fatalf("第 %d 竿：售價 %d 沒有加成（原價 %d）", i, r.Fish.Price, base)
		}
		if got := must[BoatView](t)(e.f.FishingBoat(e.ctx, pid)).Streak; got != i {
			t.Fatal("連竿", got, i)
		}
	}
	// 沒拉竿（missed）：連竿歸零
	v := e.view(e.f.StartFishing(e.ctx, pid))
	e.clock.Set(v.ReactDeadline.Add(10 * 1e9))
	if _, err := e.f.FishingState(e.ctx, pid); err != nil {
		t.Fatal(err)
	}
	if ov := e.fov(pid); ov.Streak != 0 {
		t.Fatal(ov.Streak)
	}
}

func TestPlankDropHasPity(t *testing.T) {
	st := boat.State{Level: 1}
	never := func() float64 { return 0.9999 }
	got := 0
	for i := 0; i < boat.Current().PlankPity; i++ {
		if st.Drop(fishing.SpotCoast, never) != "" {
			got++
		}
	}
	if got != 1 || st.PlankMiss != 0 {
		t.Fatal(got, st.PlankMiss)
	}
	if (&boat.State{Level: 3}).Drop(fishing.SpotCoast, func() float64 { return 0 }) != "" {
		t.Fatal("專業漁船以後不再掉船板")
	}
	if (&boat.State{Level: 1}).Drop(fishing.SpotCreek, func() float64 { return 0 }) != "" {
		t.Fatal("小溪不掉")
	}
}
