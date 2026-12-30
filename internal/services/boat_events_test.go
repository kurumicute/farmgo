package services

// 隨機事件（釣魚深化第 5-1 批，2026-12-21）：只開一個事件（權重）、觸發機率 100%，逐一確認效果。

import (
	"strings"
	"testing"
	"time"

	"farmgm/internal/game/boat"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

// onlyEvent 只開 code 這個事件，海岸、出航每條魚都觸發。
func (e *env) onlyEvent(code string) {
	e.t.Helper()
	weights := make([]int, len(boat.EventOrder))
	for i, c := range boat.EventOrder {
		if c == code {
			weights[i] = 1
		}
	}
	e.mustFeature(boat.ConfigKey, featurecfg.Value{"event_coast_bp": 10_000, "event_trip_bp": 10_000, "event_weights": weights,
		"bottle_coast_bp": 0, "bottle_trip_bp": 0})
}

// goldGap 金幣合計和交易紀錄合計的差（測試準備時直接改過金幣；事件的金幣進出都要寫交易紀錄，差距不變）。
func (e *env) goldGap() int {
	e.t.Helper()
	return e.scalar("SELECT coalesce(sum(gold), 0) FROM farms") - e.scalar("SELECT coalesce(sum(gold_delta), 0) FROM game_transactions")
}

// coastCatch 在海岸釣到一條魚。
func (e *env) coastCatch(pid int64) FishingView {
	e.t.Helper()
	r := e.fight(pid, e.castAndHook(pid))
	if r.Status != "landed" {
		e.t.Fatal(r.Status)
	}
	return r
}

func (e *env) coastSailor() int64 {
	e.t.Helper()
	e.fisher(9)
	pid := e.sailor(1, "worm_bait")
	e.setFishingSettings(successPct(100))
	e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCoast))
	return pid
}

func TestEventChestAndTourist(t *testing.T) {
	e := setup(t)
	e.onlyEvent(boat.EvChest)
	pid := e.coastSailor()
	gap := e.goldGap()
	before := e.gold(pid)
	r := e.coastCatch(pid)
	if !strings.Contains(r.Event, "漂流寶箱") || e.gold(pid) < before+1_300 || e.gold(pid) > before+3_900 {
		t.Fatalf("%q %d", r.Event, e.gold(pid)-before)
	}
	if e.goldGap() != gap {
		t.Fatal("金幣與交易紀錄不一致")
	}

	// 觀光客：1.5 倍賣掉剛釣到的魚，只能賣一次；下一竿就走了
	e.onlyEvent(boat.EvTourist)
	r = e.coastCatch(pid)
	if r.Tourist != boat.TouristPrice(r.Fish.Price) || r.Tourist <= r.Fish.Price {
		t.Fatalf("出價 %d、售價 %d", r.Tourist, r.Fish.Price)
	}
	before = e.gold(pid)
	e.ok(e.f.SellToTourist(e.ctx, pid))
	if e.gold(pid) != before+r.Tourist || e.scalar("SELECT sold_price FROM farm_fish WHERE id = $1", r.Fish.ID) != r.Tourist {
		t.Fatal("賣給觀光客")
	}
	_, err := e.f.SellToTourist(e.ctx, pid)
	wantMsg(t, err, gameerr.Validation, "離開")
	r = e.coastCatch(pid)
	e.view(e.f.StartFishing(e.ctx, pid)) // 下一竿：觀光客走了
	_, err = e.f.SellToTourist(e.ctx, pid)
	wantMsg(t, err, gameerr.Validation, "離開")
	if e.goldGap() != gap {
		t.Fatal("金幣與交易紀錄不一致")
	}
}

func TestEventBadLuck(t *testing.T) {
	e := setup(t)
	// 海獅搶魚：售價 −40%
	e.onlyEvent(boat.EvSeaLion)
	pid := e.coastSailor()
	r := e.coastCatch(pid)
	if !strings.Contains(r.Event, "海獅") || e.scalar("SELECT price FROM farm_fish WHERE id = $1", r.Fish.ID) != r.Fish.Price {
		t.Fatalf("%q", r.Event)
	}
	// 大浪：魚餌沖走 5 個
	e.onlyEvent(boat.EvWave)
	left := e.baitLeft(pid)
	e.coastCatch(pid)
	if got := e.baitLeft(pid); got != left-1-boat.Current().Events.WaveBait {
		t.Fatal("大浪", left, got)
	}
	// 水母群：接下來 5 竿上鉤比較慢
	e.onlyEvent(boat.EvJelly)
	e.coastCatch(pid)
	if st := e.boatState(pid); st.JellyLeft != 5 {
		t.Fatal(st.JellyLeft)
	}
	// 引擎故障、順風只在出航中：海岸只開這兩個時不會發生
	e.onlyEvent(boat.EvEngine)
	if r := e.coastCatch(pid); strings.Contains(r.Event, "引擎") {
		t.Fatal("海岸不會引擎故障")
	}
}

func TestEventTripOnly(t *testing.T) {
	e := setup(t)
	e.fisher(9)
	e.setFishingSettings(successPct(100))
	e.onlyEvent(boat.EvTailwind)
	pid := e.sailor(3, "deep_sea_bait")
	gap := e.goldGap()
	v := e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
	e.clock.Set(v.BiteAt)
	r := e.fight(pid, e.view(e.f.HookFish(e.ctx, pid, v.ID)))
	st := e.boatState(pid)
	if !strings.Contains(r.Event, "順風") || !st.TripEnd().Equal(st.TripStart.Add(35*time.Minute)) {
		t.Fatalf("%q %v", r.Event, st.TripEnd().Sub(st.TripStart))
	}
	// 每次出航最多 1 次：再釣一條不會再順風
	r = e.fight(pid, e.castAndHook(pid))
	if strings.Contains(r.Event, "順風") {
		t.Fatal("順風只有 1 次")
	}
	// 引擎故障：修理費（金幣不夠就扣到 0）
	e.onlyEvent(boat.EvEngine)
	e.setGoldRecorded(pid, 1_000)
	gap = e.goldGap()
	r = e.fight(pid, e.castAndHook(pid))
	if !strings.Contains(r.Event, "引擎故障") || e.gold(pid) < 0 || e.gold(pid) > r.Fish.Price+1_000 {
		t.Fatalf("%q %d", r.Event, e.gold(pid))
	}
	if e.goldGap() != gap {
		t.Fatal("金幣與交易紀錄不一致")
	}
}

func TestEventEffectsNextCasts(t *testing.T) {
	e := setup(t)
	e.onlyEvent(boat.EvGull)
	pid := e.coastSailor()
	gap := e.goldGap()
	e.coastCatch(pid)
	if st := e.boatState(pid); !st.GullNext {
		t.Fatal("海鷗")
	}
	e.onlyEvent("") // 之後不再觸發事件
	if r := e.coastCatch(pid); r.Fish.Rarity == "common" {
		t.Fatal("海鷗指路：至少稀有")
	}
	e.onlyEvent(boat.EvRainbow)
	e.coastCatch(pid)
	e.onlyEvent("")
	if r := e.coastCatch(pid); !strings.Contains(r.Boat, "⭐⭐⭐") {
		t.Fatalf("彩虹：%q", r.Boat)
	}
	e.onlyEvent(boat.EvHotHand)
	r := e.coastCatch(pid)
	if !strings.Contains(r.Event, "手感正好") || e.boatState(pid).Streak < 4 {
		t.Fatalf("%q %d", r.Event, e.boatState(pid).Streak)
	}
	e.onlyEvent(boat.EvDealer)
	e.coastCatch(pid)
	if st := e.boatState(pid); !st.DealerUntil.After(e.clock.Now()) {
		t.Fatal("大盤商")
	}
	if ov := e.fov(pid); ov.Items.DealerUntil == nil {
		t.Fatal("釣魚中心顯示事件效果")
	}
	e.onlyEvent(boat.EvNet)
	before := e.fov(pid).Basket
	r = e.coastCatch(pid)
	if !strings.Contains(r.Event, "網子") || e.fov(pid).Basket != before+2 {
		t.Fatalf("%q", r.Event)
	}
	if e.goldGap() != gap {
		t.Fatal("金幣與交易紀錄不一致")
	}
}

// 小溪不會觸發；機率、好壞比例照設定。
func TestEventRollRates(t *testing.T) {
	setup(t)
	var st boat.State
	if st.RollEvent(fishing.SpotCreek, func() float64 { return 0 }) != "" {
		t.Fatal("小溪沒有事件")
	}
	seed := uint64(7)
	rng := func() float64 {
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		return float64(seed>>11) / float64(1<<53)
	}
	n, found, good := 400_000, 0, 0
	trip := map[string]int{}
	for range n {
		if code := st.RollEvent(fishing.SpotCoast, rng); code != "" {
			found++
			if boat.GoodEvent(code) {
				good++
			}
			if code == boat.EvTailwind || code == boat.EvEngine {
				t.Fatal("海岸沒有出航事件", code)
			}
		}
		if code := st.RollEvent(fishing.SpotAbyss, rng); code != "" {
			trip[code]++
		}
	}
	if pct := float64(found) * 100 / float64(n); pct < 1.4 || pct > 1.6 {
		t.Fatal("海岸 1.5%", pct)
	}
	if pct := float64(good) * 100 / float64(found); pct < 78 || pct > 84 {
		t.Fatal("好事件約 80%", pct)
	}
	if trip[boat.EvTailwind] == 0 || trip[boat.EvEngine] == 0 {
		t.Fatal("出航有順風、引擎故障", trip)
	}
}
