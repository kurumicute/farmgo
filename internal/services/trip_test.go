package services

// 出航（釣魚深化第 2 批，2026-12-21）：外海、深海的出航費、時間、冷卻、每天次數、人機確認與海上傳說魚。

import (
	"strings"
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

// sailor 農場 Lv.30、金幣 1,000,000，漁船設成 level 級，裝好竹竿、基本釣線與 bait。
func (e *env) sailor(level int, bait string) int64 {
	e.t.Helper()
	pid := e.player()
	e.fisherWith(pid, bait, 50)
	e.farmLevel(pid, 30, 10_000_000)
	e.ok(e.f.UpgradeBoat(e.ctx, pid))
	e.exec("UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{level}', to_jsonb($1::int))::json WHERE tool_code = $2",
		level, boat.ToolCode)
	e.farmLevel(pid, 30, 1_000_000)
	return pid
}

func (e *env) giveUp(pid int64, v FishingView) {
	e.t.Helper()
	e.view(e.f.GiveUpFishing(e.ctx, pid, v.ID))
}

func TestTripNeedsProBoatAndSeaBait(t *testing.T) {
	e := setup(t)
	pid := e.sailor(2, "worm_bait")
	_, err := e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore)
	wantMsg(t, err, gameerr.Validation, "專業漁船")
	e.exec("UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{level}', '3')::json WHERE tool_code = $1", boat.ToolCode)
	_, err = e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore)
	wantMsg(t, err, gameerr.Validation, "深海誘餌")
	_, err = e.f.DepartFishing(e.ctx, pid, fishing.SpotAbyss)
	wantMsg(t, err, gameerr.Validation, "深海探測")
	_, err = e.f.DepartFishing(e.ctx, pid, fishing.SpotCoast)
	wantKind(t, err, gameerr.Validation)
	e.ok(e.a.BuyFishingGear(e.ctx, pid, "deep_sea_bait", 10))
	e.ok(e.f.EquipFishingGear(e.ctx, pid, "deep_sea_bait"))
	e.farmLevel(pid, 30, boat.TripFee(fishing.SpotOffshore)-1)
	_, err = e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore)
	wantKind(t, err, gameerr.InsufficientGold)
	if ov := e.fov(pid); len(ov.Trips) != 1 || ov.Trips[0].Ready || ov.TripsLeft != boat.Current().TripsPerDay {
		t.Fatalf("%+v", ov.Trips)
	}
}

func TestTripTimeCooldownAndDailyLimit(t *testing.T) {
	e := setup(t)
	start := time.Date(2026, 12, 21, 0, 30, 0, 0, clock.TaipeiTZ) // 台灣時間 00:30
	e.clock.Set(start)
	pid := e.sailor(3, "deep_sea_bait")
	fee := boat.TripFee(fishing.SpotOffshore)

	seen := map[string]bool{}
	capturePools(t, seen)
	v := e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
	if v.Phase != "waiting" || v.Spot != fishing.SpotOffshore || !strings.Contains(v.Trip, "出航費") {
		t.Fatalf("%+v", v)
	}
	for code := range seen {
		if spotOf(code) != fishing.SpotOffshore {
			t.Fatalf("外海釣到了 %s", code)
		}
	}
	if ov := e.fov(pid); ov.Gold != 1_000_000-fee || !ov.OnTrip || ov.TripsLeft != boat.Current().TripsPerDay-1 || ov.Spot != fishing.SpotOffshore {
		t.Fatalf("%+v", ov)
	}
	if n := e.scalar("SELECT count(*) FROM game_transactions WHERE event_type = 'fishing_buy' AND gold_delta = $1", -fee); n != 1 {
		t.Fatal("出航費交易", n)
	}
	e.giveUp(pid, v)
	_, err := e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCreek)
	wantMsg(t, err, gameerr.Validation, "出航中")
	_, err = e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore)
	wantMsg(t, err, gameerr.Validation, "已經在")
	// 出航中拋的竿都在外海
	v = e.view(e.f.StartFishing(e.ctx, pid))
	if v.Spot != fishing.SpotOffshore {
		t.Fatal(v.Spot)
	}
	e.giveUp(pid, v)

	// 30 分鐘後回到海岸；冷卻從出發算 4 小時
	e.clock.Set(start.Add(time.Duration(boat.Current().TripMinutes)*time.Minute + time.Second))
	v = e.view(e.f.StartFishing(e.ctx, pid))
	if v.Spot != fishing.SpotCoast {
		t.Fatal("回航後應該在海岸", v.Spot)
	}
	e.giveUp(pid, v)
	_, err = e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore)
	wantMsg(t, err, gameerr.Validation, "整備")
	cooldown := time.Duration(boat.Current().CooldownMinutes) * time.Minute
	for i := 1; i < boat.Current().TripsPerDay; i++ {
		e.clock.Set(start.Add(time.Duration(i) * cooldown))
		e.giveUp(pid, e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore)))
	}
	e.clock.Set(start.Add(time.Duration(boat.Current().TripsPerDay) * cooldown)) // 同一天超過次數
	_, err = e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore)
	wantMsg(t, err, gameerr.Validation, "今天已經出航")
	e.clock.Set(start.Add(24 * time.Hour)) // 隔天 00:30
	if ov := e.fov(pid); ov.TripsLeft != boat.Current().TripsPerDay {
		t.Fatal(ov.TripsLeft)
	}
	e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
}

func TestTripCheckBeforeDeparture(t *testing.T) {
	e := setup(t)
	guardOn(t)
	pid := e.sailor(3, "deep_sea_bait")
	check := e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
	if check.Phase != "check" || e.fov(pid).Gold != 1_000_000 {
		t.Fatalf("%+v", check)
	}
	failed := e.view(e.f.AnswerFishingCheck(e.ctx, pid, e.wrongAnswer()))
	if failed.Phase != "check_failed" {
		t.Fatalf("%+v", failed)
	}
	if ov := e.fov(pid); ov.Gold != 1_000_000 || ov.OnTrip || ov.TripsLeft != boat.Current().TripsPerDay { // 答錯不出發、不扣錢
		t.Fatalf("%+v", ov)
	}
	e.exec("UPDATE fishing_guards SET locked_until = NULL")
	e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
	v := e.view(e.f.AnswerFishingCheck(e.ctx, pid, *e.guard().Answer))
	if v.Phase != "waiting" || v.Spot != fishing.SpotOffshore || e.fov(pid).Gold != 1_000_000-boat.TripFee(fishing.SpotOffshore) {
		t.Fatalf("%+v", v)
	}
	// 出航中不定期抽查
	e.giveUp(pid, v)
	e.forceCheck(0)
	if v := e.view(e.f.StartFishing(e.ctx, pid)); v.Phase != "waiting" {
		t.Fatalf("出航中不應該定期抽查：%+v", v)
	}
}

// 按了出航、還沒答題就改按「開始釣魚」：取消那次出航，答對只是一般拋竿。
func TestTripCancelledByNormalCast(t *testing.T) {
	e := setup(t)
	guardOn(t)
	pid := e.sailor(3, "deep_sea_bait")
	e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
	if v := e.view(e.f.StartFishing(e.ctx, pid)); v.Phase != "check" {
		t.Fatalf("%+v", v)
	}
	v := e.view(e.f.AnswerFishingCheck(e.ctx, pid, *e.guard().Answer))
	if v.Spot == fishing.SpotOffshore || e.fov(pid).OnTrip {
		t.Fatalf("%+v", v)
	}
}

// 海上傳說魚：多拉幾下、體力更多，不會無故脫鉤（亂數固定在「會脫鉤」也不會）。
func TestSeaLegendNeverSlips(t *testing.T) {
	e := setup(t)
	e.mustFeature(boat.ConfigKey, featurecfg.Value{"offshore_bp": []int{0, 0, 0, 10_000}, "storm_legend_bp": 10_000})
	pid := e.sailor(3, "deep_sea_bait")
	e.setFishingSettings(successPct(50))
	rng := e.f.FishingRng
	e.f.FishingRng = func() float64 { return 0.99 } // 成功率 50% 時 0.99 一定會擲到脫鉤
	v := e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
	e.f.FishingRng = rng
	if v.Rarity != "legendary" {
		t.Fatal(v.Rarity)
	}
	if e.text("SELECT coalesce(state->>'slip_turn', '') FROM fishing_sessions WHERE id = $1", v.ID) != "" {
		t.Fatal("海上傳說魚不應該有脫鉤回合")
	}
	e.clock.Set(v.BiteAt)
	v = e.view(e.f.HookFish(e.ctx, pid, v.ID))
	low := fishing.Pulls["legendary"][0]
	pulls, _ := boat.ExtraPulls(fishing.SpotOffshore)
	if v.Need < low+pulls+boat.Current().SeaLegendPulls || !strings.Contains(*v.LastText, "不會脫鉤") {
		t.Fatalf("%+v", v)
	}
	base := fishing.DefaultSettings().Difficulty["legendary"].Stamina
	got := e.scalar("SELECT (settings->'difficulty'->'legendary'->>'stamina')::int FROM fishing_sessions WHERE id = $1", v.ID)
	if got <= base {
		t.Fatal("體力沒有增加", got, base)
	}
	if r := e.fight(pid, v); r.Status != "landed" {
		t.Fatal(r.Status, deref(r.LastText))
	}
}

func TestSeaRarityLegendFixed(t *testing.T) {
	seed := uint64(7)
	rng := func() float64 { // 固定的亂數（xorshift）
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		return float64(seed>>11) / float64(1<<53)
	}
	bp := map[string]int{"common": 5700, "rare": 2800, "epic": 1400, "legendary": 100}
	bait := fishing.Effects{"rare_bp": 300, "legendary_bp": 500}
	n, got := 200_000, map[string]int{}
	for range n {
		got[boat.RollSeaRarity(bp, bait, 100, true, rng)]++
	}
	if pct := float64(got["legendary"]) * 100 / float64(n); pct < 0.9 || pct > 1.1 {
		t.Fatal("傳說魚應該固定 1%", pct)
	}
	if epic := float64(got["epic"]) * 100 / float64(n); epic < 17 { // 魚餌的傳說加成改加到史詩（14% + 5%）
		t.Fatal(epic)
	}
	if boat.RollSeaRarity(bp, bait, 10_000, false, rng) == "legendary" {
		t.Fatal("沒有傳說魚可以釣時不出傳說")
	}
}

func TestHullDropsOffshoreOnly(t *testing.T) {
	st := boat.State{Level: 3}
	never := func() float64 { return 0.9999 }
	got := 0
	for range boat.Current().HullPity {
		if st.Drop(fishing.SpotOffshore, never) != "" {
			got++
		}
	}
	if got != 1 || (&boat.State{Level: 3}).Drop(fishing.SpotAbyss, func() float64 { return 0 }) != "" ||
		(&boat.State{Level: 5}).Drop(fishing.SpotOffshore, func() float64 { return 0 }) != "" {
		t.Fatal(got)
	}
}

// 🔧 漁船保養（第 9 批）：出航 10 次後要保養才能再出航；費用看最後一次去哪裡。
func TestTripNeedsService(t *testing.T) {
	e := setup(t)
	pid := e.sailor(5, "deep_sea_bait")
	_, err := e.f.ServiceBoat(e.ctx, pid)
	wantMsg(t, err, gameerr.Validation, "不用保養")
	every := boat.Current().Upkeep.Every
	e.exec(`UPDATE farm_tools SET settings = jsonb_set(jsonb_set(settings::jsonb, '{trips_since_service}', to_jsonb($1::int)),
		'{trip_spot}', '3')::json WHERE tool_code = $2`, every, boat.ToolCode)
	_, err = e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore)
	wantMsg(t, err, gameerr.Validation, "要先保養")
	fee := boat.Current().Upkeep.Fees[1] // 最後一次去深海
	if ov := e.fov(pid); ov.ServiceFee != fee || ov.ServiceLeft != 0 || ov.Trips[0].Ready {
		t.Fatalf("%+v", ov)
	}
	gold := e.gold(pid)
	e.ok(e.f.ServiceBoat(e.ctx, pid))
	if e.gold(pid) != gold-fee || e.boatState(pid).TripsSinceService != 0 {
		t.Fatal(e.gold(pid), e.boatState(pid))
	}
	if ov := e.fov(pid); ov.ServiceFee != 0 || ov.ServiceLeft != every {
		t.Fatalf("%+v", ov)
	}
	e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
	if e.boatState(pid).TripsSinceService != 1 {
		t.Fatal(e.boatState(pid))
	}
}
