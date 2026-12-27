package services

// 船上道具（釣魚深化第 3 批，2026-12-21）：買、用、拋竿時的效果、保險扣、三叉鉤、漂流瓶與海圖。

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/internal/game/boat"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

func (e *env) itemQty(pid int64, code string) int {
	e.t.Helper()
	return e.scalar(`SELECT coalesce(sum(i.quantity), 0)::int FROM inventory_items i JOIN farms f ON f.id = i.farm_id
		WHERE f.player_id = $1 AND i.item_code = $2`, pid, code)
}

func (e *env) boatState(pid int64) boat.State {
	e.t.Helper()
	raw := e.text(`SELECT t.settings::text FROM farm_tools t JOIN farms f ON f.id = t.farm_id
		WHERE f.player_id = $1 AND t.tool_code = $2`, pid, boat.ToolCode)
	m := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		e.t.Fatal(err)
	}
	return boat.Parse(m)
}

func TestBoatItemsBuyAndUse(t *testing.T) {
	e := setup(t)
	// 還沒有漁船：不能買
	other := e.player()
	e.farmLevel(other, 30, 100_000)
	_, err := e.f.BuyBoatItem(e.ctx, other, boat.ItemPowder, 1)
	wantMsg(t, err, gameerr.Validation, "漁船")

	pid := e.sailor(1, "worm_bait")
	price := boat.ItemPrice(boat.ItemPowder)
	r := e.ok(e.f.BuyBoatItem(e.ctx, pid, boat.ItemPowder, 2))
	if r.Gold != 1_000_000-2*price || e.itemQty(pid, boat.ItemPowder) != 2 {
		t.Fatal(r.Gold, e.itemQty(pid, boat.ItemPowder))
	}
	if n := e.scalar("SELECT count(*) FROM game_transactions WHERE event_type = 'fishing_buy' AND gold_delta = $1", -2*price); n != 1 {
		t.Fatal("交易紀錄", n)
	}
	_, err = e.f.BuyBoatItem(e.ctx, pid, boat.ItemClip, 1)
	wantMsg(t, err, gameerr.Validation, "不能用買的")
	_, err = e.f.BuyBoatItem(e.ctx, pid, boat.ItemLamp, 0)
	wantKind(t, err, gameerr.Validation)
	e.farmLevel(pid, 30, 100)
	_, err = e.f.BuyBoatItem(e.ctx, pid, boat.ItemIce, 1)
	wantKind(t, err, gameerr.InsufficientGold)
	e.farmLevel(pid, 30, 1_000_000)

	// 使用：誘魚粉累加次數；限時道具 Lv.1 只能開 1 個，冷藏艙可以開 2 個
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemPowder, false))
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemPowder, false))
	if st := e.boatState(pid); st.PowderLeft != 2*boat.Current().PowderCasts {
		t.Fatal(st.PowderLeft)
	}
	_, err = e.f.UseBoatItem(e.ctx, pid, boat.ItemPowder, false)
	wantKind(t, err, gameerr.InsufficientItems)
	e.give(pid, boat.ItemLamp, 2)
	e.give(pid, boat.ItemIce, 1)
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemLamp, false))
	_, err = e.f.UseBoatItem(e.ctx, pid, boat.ItemIce, false)
	wantMsg(t, err, gameerr.Validation, "只能開 1 個")
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemLamp, false)) // 同一個限時道具：延長
	if st := e.boatState(pid); st.LampUntil.Sub(e.clock.Now()) != 2*time.Duration(boat.Current().LampMinutes)*time.Minute {
		t.Fatal(st.LampUntil)
	}
	e.exec("UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{level}', '4')::json WHERE tool_code = $1", boat.ToolCode)
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemIce, false))
	// 保險扣不能按；海圖要在整備中才能用
	e.give(pid, boat.ItemClip, 1)
	e.give(pid, boat.ItemChart, 1)
	_, err = e.f.UseBoatItem(e.ctx, pid, boat.ItemClip, false)
	wantMsg(t, err, gameerr.Validation, "自動")
	_, err = e.f.UseBoatItem(e.ctx, pid, boat.ItemChart, false)
	wantMsg(t, err, gameerr.Validation, "不用海圖")
	bv := must[BoatView](t)(e.f.FishingBoat(e.ctx, pid))
	if len(bv.Items) != 8 || bv.TimedSlots != 2 || bv.Active.LampUntil == nil || bv.Active.IceUntil == nil || bv.Active.Clips != 1 {
		t.Fatalf("%+v", bv)
	}
	if ov := e.fov(pid); ov.Items.PowderLeft != 2*boat.Current().PowderCasts || ov.Items.Clips != 1 {
		t.Fatalf("%+v", ov.Items)
	}
}

func TestBoatItemsOnlyWorkFromCoast(t *testing.T) {
	e := setup(t)
	e.fisher(3)
	pid := e.sailor(1, "worm_bait")
	e.setFishingSettings(successPct(100))
	e.give(pid, boat.ItemPowder, 1)
	e.give(pid, boat.ItemFloat, 1)
	e.give(pid, boat.ItemIce, 1)
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemPowder, false))
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemFloat, false))
	_, err := e.f.UseBoatItem(e.ctx, pid, boat.ItemFloat, false)
	wantKind(t, err, gameerr.InsufficientItems) // 只有 1 個，已經用掉
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemIce, false))

	// 小溪：不扣次數、不用掉幸運浮標
	v := e.view(e.f.StartFishing(e.ctx, pid))
	if v.Items != "" {
		t.Fatal(v.Items)
	}
	e.giveUp(pid, v)
	if st := e.boatState(pid); st.PowderLeft != boat.Current().PowderCasts || !st.LuckyFloat {
		t.Fatalf("%+v", st)
	}
	// 海岸：幸運浮標至少史詩、誘魚粉扣 1 竿、冰鮮箱記在這一竿
	e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCoast))
	v = e.view(e.f.StartFishing(e.ctx, pid))
	if v.Rarity != "epic" && v.Rarity != "legendary" {
		t.Fatal(v.Rarity)
	}
	if !strings.Contains(v.Items, "誘魚粉") || !strings.Contains(v.Items, "幸運浮標") || !strings.Contains(v.Items, "冰鮮箱") {
		t.Fatal(v.Items)
	}
	if st := e.boatState(pid); st.PowderLeft != boat.Current().PowderCasts-1 || st.LuckyFloat {
		t.Fatalf("%+v", st)
	}
	if got := e.scalar("SELECT coalesce((state->>'ice_pct')::int, 0) FROM fishing_sessions WHERE id = $1", v.ID); got != boat.Current().IcePct {
		t.Fatal("冰鮮箱", got)
	}
}

// reelUntilEnd 一直收線直到拉扯結束（張力爆掉、斷線）。
func (e *env) reelUntilEnd(pid int64, v FishingView) FishingView {
	e.t.Helper()
	for range 300 {
		if v.Phase != "fighting" {
			return v
		}
		v = e.view(e.f.FishingAction(e.ctx, pid, v.ID, "reel", v.Turn))
	}
	e.t.Fatal("拉扯沒有結束")
	return v
}

func TestSafetyClipRescuesFailedFight(t *testing.T) {
	e := setup(t)
	e.fisher(5)
	pid := e.sailor(1, "worm_bait")
	e.setFishingSettings(successPct(100))
	e.give(pid, boat.ItemClip, 1)
	e.alwaysRarity("epic")

	// 小溪：保險扣不會用掉
	r := e.reelUntilEnd(pid, e.castAndHook(pid))
	if r.Status == "landed" || e.itemQty(pid, boat.ItemClip) != 1 {
		t.Fatal(r.Status, e.itemQty(pid, boat.ItemClip))
	}
	// 海岸：普通、稀有魚跑掉也不會用掉（2026-12-24）
	e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCoast))
	for _, rarity := range []string{"common", "rare"} {
		e.alwaysRarity(rarity)
		if r = e.reelUntilEnd(pid, e.castAndHook(pid)); r.Status == "landed" || e.itemQty(pid, boat.ItemClip) != 1 {
			t.Fatal(rarity, r.Status, e.itemQty(pid, boat.ItemClip))
		}
	}
	// 史詩魚：斷線改成釣到，扣 1 個
	e.alwaysRarity("epic")
	r = e.reelUntilEnd(pid, e.castAndHook(pid))
	if r.Status != "landed" || r.Fish == nil || !strings.Contains(r.Boat, "保險扣") || e.itemQty(pid, boat.ItemClip) != 0 {
		t.Fatalf("%s %q %d", r.Status, r.Boat, e.itemQty(pid, boat.ItemClip))
	}
	if got := must[BoatView](t)(e.f.FishingBoat(e.ctx, pid)).Streak; got != 1 {
		t.Fatal("救回來的魚也算連竿", got)
	}
	// 沒有保險扣了：照常失敗
	if r = e.reelUntilEnd(pid, e.castAndHook(pid)); r.Status == "landed" {
		t.Fatal(r.Status)
	}
}

// 保險扣要救哪些稀有度自己選（2026-12-27 使用者要求）：沒選過時史詩、傳說；可以加普通、稀有，也可以都不救先存著。
func TestSafetyClipRarityChoice(t *testing.T) {
	e := setup(t)
	e.fisher(5)
	pid := e.sailor(1, "worm_bait")
	e.setFishingSettings(successPct(100))
	e.give(pid, boat.ItemClip, 3)
	e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCoast))
	view := func() BoatView { return must[BoatView](t)(e.f.FishingBoat(e.ctx, pid)) }
	lose := func(rarity string) (saved bool) {
		t.Helper()
		e.alwaysRarity(rarity)
		before := e.itemQty(pid, boat.ItemClip)
		r := e.reelUntilEnd(pid, e.castAndHook(pid))
		used := before - e.itemQty(pid, boat.ItemClip)
		if saved = r.Status == "landed"; saved != (used == 1) || used > 1 {
			t.Fatal(rarity, r.Status, used)
		}
		return saved
	}
	if got := view().Active.ClipFor; !slices.Equal(got, []string{"epic", "legendary"}) {
		t.Fatal("預設史詩、傳說", got)
	}
	if r := e.ok(e.f.SetClipRarities(e.ctx, pid, []string{"rare", "common", "rare"})); !strings.Contains(r.Message, "⚪ 普通、🔵 稀有") {
		t.Fatal(r.Message)
	}
	if got := e.fov(pid).Items.ClipFor; !slices.Equal(got, []string{"common", "rare"}) {
		t.Fatal("依稀有度排好、去掉重複", got)
	}
	if !lose("common") || !lose("rare") || lose("epic") {
		t.Fatal("只救選的稀有度")
	}
	if r := e.ok(e.f.SetClipRarities(e.ctx, pid, nil)); !strings.Contains(r.Message, "先存著") {
		t.Fatal(r.Message)
	}
	if got := view().Active.ClipFor; len(got) != 0 || lose("epic") || lose("common") {
		t.Fatal("都不救時不會用掉，也不會變回預設", got)
	}
	_, err := e.f.SetClipRarities(e.ctx, pid, []string{"epic", "mythic"})
	wantKind(t, err, gameerr.Validation)
	e.ok(e.f.SetClipRarities(e.ctx, pid, []string{"epic"}))
	if !lose("epic") {
		t.Fatal("改回來就會救")
	}
	_, err = e.f.SetClipRarities(e.ctx, e.farmer("沒有船", e.group("別群")), []string{"epic"})
	wantMsg(t, err, gameerr.Validation, "要先有漁船")
}

func TestTridentAndBottle(t *testing.T) {
	e := setup(t)
	e.fisher(9)
	e.mustFeature(boat.ConfigKey, featurecfg.Value{"trident_pct": 100, "bottle_coast_bp": 10_000, "bottle_weights": []int{0, 0, 1, 0}})
	pid := e.sailor(1, "worm_bait")
	e.setFishingSettings(successPct(100))
	e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCoast))
	e.give(pid, boat.ItemTrident, 1)
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemTrident, false))
	before := e.fov(pid).Basket
	r := e.fight(pid, e.castAndHook(pid))
	if r.Status != "landed" || !strings.Contains(r.Boat, "三叉鉤") || !strings.Contains(r.Boat, "漂流瓶") {
		t.Fatalf("%s %q", r.Status, r.Boat)
	}
	if got := e.fov(pid).Basket; got != before+2 {
		t.Fatal("三叉鉤多 1 條", got, before)
	}
	if e.itemQty(pid, boat.ItemFloat) != 1 {
		t.Fatal("漂流瓶開出幸運浮標")
	}
	if st := e.boatState(pid); st.TridentLeft != boat.Current().TridentCasts-1 {
		t.Fatal(st.TridentLeft)
	}
}

func TestBottleRollRates(t *testing.T) {
	setup(t) // 設定回到預設值（其他測試可能改過）
	if boat.RollBottle(fishing.SpotCreek, func() float64 { return 0 }) != "" {
		t.Fatal("小溪不撿漂流瓶")
	}
	if boat.RollBottle(fishing.SpotCoast, func() float64 { return 0.99 }) != "" {
		t.Fatal("機率外")
	}
	seed := uint64(11)
	rng := func() float64 {
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		return float64(seed>>11) / float64(1<<53)
	}
	n, got, found := 400_000, map[string]int{}, 0
	for range n {
		if code := boat.RollBottle(fishing.SpotOffshore, rng); code != "" {
			got[code]++
			found++
		}
	}
	if pct := float64(found) * 100 / float64(n); pct < 5.8 || pct > 6.2 {
		t.Fatal("出航漂流瓶 6%", pct)
	}
	if clip := float64(got[boat.ItemClip]) * 100 / float64(found); clip < 43 || clip > 47 {
		t.Fatal("保險扣 45%", clip)
	}
	if got[boat.ItemChart] == 0 {
		t.Fatal("海圖 1%")
	}
}

func TestSeaChartEndsCooldown(t *testing.T) {
	e := setup(t)
	pid := e.sailor(3, "deep_sea_bait")
	e.give(pid, boat.ItemChart, 1)
	v := e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
	_, err := e.f.UseBoatItem(e.ctx, pid, boat.ItemChart, false)
	wantMsg(t, err, gameerr.Validation, "出航中")
	e.giveUp(pid, v)
	e.clock.Advance(float64((boat.Current().TripMinutes + 1) * 60))
	_, err = e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore)
	wantMsg(t, err, gameerr.Validation, "整備")
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemChart, false))
	if ov := e.fov(pid); ov.NextTripAt != nil || ov.TripsLeft != boat.Current().TripsPerDay-1 {
		t.Fatalf("%+v", ov)
	}
	e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
	if ov := e.fov(pid); !ov.OnTrip || ov.TripsLeft != boat.Current().TripsPerDay-2 || e.itemQty(pid, boat.ItemChart) != 0 {
		t.Fatalf("%+v", ov)
	}
}
