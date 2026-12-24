package services

// 自動釣魚機組件（釣魚深化第 4 批，2026-12-21）：組裝、釣點、海上售價、外海油錢、省餌與零件掉落。

import (
	"testing"
	"time"

	"farmgm/internal/game/autofish"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

// machine 有自動釣魚機（裝好釣具、qty 個蚯蚓）、金幣 gold 的玩家。
func (e *env) machine(qty, gold int) int64 {
	e.t.Helper()
	pid := e.player()
	e.s.AutoFishRng = func() float64 { return 0.3 }
	e.autoBait(pid, qty)
	e.setGoldRecorded(pid, 100_000)
	e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoFisher, 1))
	e.setGoldRecorded(pid, gold)
	return pid
}

func (e *env) setModules(pid int64, modules ...string) {
	e.t.Helper()
	list := "["
	for i, m := range modules {
		if i > 0 {
			list += ","
		}
		list += `"` + m + `"`
	}
	e.exec(`UPDATE farm_tools SET settings = jsonb_set(coalesce(settings::jsonb, '{}'), '{modules}', $2::jsonb)::json
		WHERE tool_code = $3 AND farm_id = (SELECT id FROM farms WHERE player_id = $1)`, pid, list+"]", balance.ToolAutoFisher)
}

func TestAutoFishModuleAssemble(t *testing.T) {
	e := setup(t)
	pid := e.machine(100, 2_000_000)
	_, err := e.s.AssembleAutoFishModule(e.ctx, pid, autofish.ModNav2)
	wantMsg(t, err, gameerr.Validation, "導航模組 I")
	_, err = e.s.AssembleAutoFishModule(e.ctx, pid, autofish.ModNav1)
	wantKind(t, err, gameerr.InsufficientItems)
	_, err = e.s.AssembleAutoFishModule(e.ctx, pid, "nope")
	wantKind(t, err, gameerr.Validation)
	price, parts := autofish.ModuleCost(autofish.ModNav1)
	e.give(pid, exploration.FishGearPart, parts[exploration.FishGearPart]+3)
	_, err = e.s.SetAutoFishSpot(e.ctx, pid, fishing.SpotCoast)
	wantMsg(t, err, gameerr.Validation, "導航模組 I")
	r := e.ok(e.s.AssembleAutoFishModule(e.ctx, pid, autofish.ModNav1))
	if r.Gold != 2_000_000-price || e.itemQty(pid, exploration.FishGearPart) != 3 {
		t.Fatal(r.Gold, e.itemQty(pid, exploration.FishGearPart))
	}
	_, err = e.s.AssembleAutoFishModule(e.ctx, pid, autofish.ModNav1)
	wantKind(t, err, gameerr.AlreadyExists)
	v := must[AutoFisherView](t)(e.s.AutoFisher(e.ctx, pid))
	if len(v.Modules) != 5 || !v.Modules[0].Installed || v.Modules[3].Ready || len(v.Spots) != 3 || !v.Spots[1].Unlocked || v.Spots[2].Unlocked {
		t.Fatalf("%+v", v)
	}
	_, err = e.s.SetAutoFishSpot(e.ctx, pid, fishing.SpotAbyss)
	wantMsg(t, err, gameerr.Validation, "深海")
	_, err = e.s.SetAutoFishSpot(e.ctx, pid, fishing.SpotOffshore)
	wantMsg(t, err, gameerr.Validation, "導航模組 II")
	e.ok(e.s.SetAutoFishSpot(e.ctx, pid, fishing.SpotCoast))
	if st := e.autoFish(pid); st.Spot != fishing.SpotCoast || st.PricePct != autofish.Current().SeaPricePct {
		t.Fatalf("%+v", st)
	}
	e.invariant()
}

func TestAutoFishCoastPriceAndBaitSaver(t *testing.T) {
	e := setup(t)
	pid := e.machine(100, 0)
	e.setModules(pid, autofish.ModNav1, autofish.ModBaitSaver)
	e.ok(e.s.SetAutoFishSpot(e.ctx, pid, fishing.SpotCoast))
	e.s.AutoFishRng = func() float64 { return 0.1 } // 0.1 × 100 < 20：每條都省餌
	e.clock.Advance((15 * time.Minute).Seconds())
	st := e.autoFish(pid)
	if st.Caught != 3 || st.BaitSaved != 3 || st.BaitUsed != 0 || e.baitLeft(pid) != 100 {
		t.Fatalf("%+v", st)
	}
	rows := e.rowsOf(`SELECT f.fish_code, f.weight_g, f.price FROM farm_fish f JOIN farms fa ON fa.id = f.farm_id WHERE fa.player_id = $1`, pid)
	if len(rows) != 3 {
		t.Fatal(rows)
	}
	for _, r := range rows {
		code, weight, price := r[0].(string), int(r[1].(int32)), int(r[2].(int32))
		if spotOf(code) != fishing.SpotCoast {
			t.Fatal("釣魚機在海岸釣到", code)
		}
		var spec fishing.FishSpec
		for _, f := range fishing.InitialFish {
			if f.Code == code {
				spec = f
			}
		}
		base := fishing.FishPrice(spec.MinPrice, spec.MaxPrice, spec.MinWeightG, spec.MaxWeightG, weight)
		if want := (base*autofish.Current().SeaPricePct + 50) / 100; price < want-1 || price > want+1 {
			t.Fatalf("%s 售價 %d，應該是 %d 的 60%%（%d）", code, price, base, want)
		}
	}
}

func TestAutoFishOffshoreFuelAndSeaBait(t *testing.T) {
	e := setup(t)
	pid := e.machine(100, 250)
	e.setModules(pid, autofish.ModNav1, autofish.ModNav2)
	e.ok(e.s.SetAutoFishSpot(e.ctx, pid, fishing.SpotOffshore))
	e.clock.Advance((30 * time.Minute).Seconds())
	if st := e.autoFish(pid); !st.NeedSeaBait || st.Caught != 0 || st.NextAt != nil {
		t.Fatalf("沒有深海誘餌要暫停 %+v", st)
	}
	e.exec(`UPDATE fishing_gear SET price = 1, required_level = 1 WHERE code = 'deep_sea_bait'`)
	e.setGoldRecorded(pid, 1_000)
	e.ok(e.f.BuyFishingGear(e.ctx, pid, "deep_sea_bait", 50))
	e.ok(e.f.EquipFishingGear(e.ctx, pid, "deep_sea_bait"))
	e.setGoldRecorded(pid, 250) // 油錢只夠 2 條
	minutes := autofish.Current().OffshoreMinutes
	e.clock.Advance(float64(minutes * 3 * 60))
	st := e.autoFish(pid)
	if st.Caught != 2 || st.FuelUsed != 2*autofish.Current().Fuel || !st.NoFuel || st.Interval != time.Duration(minutes)*time.Minute {
		t.Fatalf("%+v", st)
	}
	if e.gold(pid) != 250-st.FuelUsed {
		t.Fatal(e.gold(pid))
	}
	if n := e.scalar("SELECT count(*) FROM game_transactions WHERE event_type = 'fishing_buy' AND gold_delta = $1", -st.FuelUsed); n != 1 {
		t.Fatal("油錢交易", n)
	}
	// 省油模組：油錢減半
	e.setModules(pid, autofish.ModNav1, autofish.ModNav2, autofish.ModFuelSaver)
	if st := e.autoFish(pid); st.Fuel != autofish.Current().Fuel/2 {
		t.Fatalf("%+v", st)
	}
	e.invariant()
}

// 外海的速度跟著加速等級變快（2026-12-24）：10 → 8 → 6 分鐘；加速滿級一天約 240 條。
func TestOffshoreIntervalFollowsSpeed(t *testing.T) {
	setup(t)
	for level, want := range []int{10, 8, 6, 6} {
		if got := autofish.SpotInterval(fishing.SpotOffshore, level); got != time.Duration(want)*time.Minute {
			t.Errorf("加速 Lv.%d：%s，應該是 %d 分鐘", level, got, want)
		}
	}
	if autofish.OffshoreFastest() != 6 || autofish.SpotInterval(fishing.SpotCoast, 2) != 3*time.Minute {
		t.Fatal(autofish.OffshoreFastest(), autofish.SpotInterval(fishing.SpotCoast, 2))
	}
}

func TestPartDrops(t *testing.T) {
	setup(t)
	all := autofish.NeededParts(nil)
	if !all[exploration.FishGearPart] || !all[exploration.FishMotor] || !all[exploration.FishCore] {
		t.Fatal(all)
	}
	if len(autofish.NeededParts(autofish.ModuleOrder)) != 0 {
		t.Fatal("組件都裝好就不再需要零件")
	}
	always := func() float64 { return 0 }
	if got := (&boat.State{}).DropParts(fishing.SpotCreek, all, always); len(got) != 0 {
		t.Fatal("小溪不掉零件", got)
	}
	if got := (&boat.State{}).DropParts(fishing.SpotCoast, all, always); len(got) != 1 || got[0] != exploration.FishGearPart {
		t.Fatal("海岸只掉防鏽齒輪", got)
	}
	if got := (&boat.State{}).DropParts(fishing.SpotAbyss, all, always); len(got) != 3 {
		t.Fatal("深海三種都可能掉", got)
	}
	if got := (&boat.State{}).DropParts(fishing.SpotOffshore, map[string]bool{exploration.FishMotor: true}, always); len(got) != 1 ||
		got[0] != exploration.FishMotor {
		t.Fatal("用不到的零件不掉", got)
	}
	st := boat.State{}
	never := func() float64 { return 0.9999 }
	got := 0
	for range boat.Current().MotorPity {
		got += len(st.DropParts(fishing.SpotOffshore, map[string]bool{exploration.FishMotor: true}, never))
	}
	if got != 1 || st.MotorMiss != 0 {
		t.Fatal("防水馬達保底", got, st.MotorMiss)
	}
}
