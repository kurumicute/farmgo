package fishing

import (
	"testing"
	"time"

	"farmgm/internal/clock"
)

var testMethods = MethodConfig{LayerWeight: 3, PredatorWeight: 3, LureOtherPct: 20, BottomWaitPct: 20, LureWaitPct: 30, LurePulls: 1,
	TideWeight: 3, RisingRareBP: 300, RisingEpicBP: 100, FallingWaitPct: 15}

func TestFishWeightByMethodAndTide(t *testing.T) {
	rising := TideRising
	cases := []struct {
		method, tide, layer string
		predator            bool
		fishTide            *string
		want                float64
	}{
		{MethodFloat, "", "top", false, nil, 3}, {"", "", "top", false, nil, 3}, {MethodFloat, "", "bottom", false, nil, 1},
		{MethodBottom, "", "bottom", false, nil, 3}, {MethodBottom, "", "top", true, nil, 1},
		{MethodLure, "", "mid", true, nil, 3}, {MethodLure, "", "mid", false, nil, 0.2},
		{MethodBottom, TideRising, "bottom", false, &rising, 9}, {MethodFloat, TideFalling, "mid", false, &rising, 1},
	}
	for _, c := range cases {
		if got := FishWeight(testMethods, SpotCoast, c.method, c.tide, c.layer, c.predator, c.fishTide); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestPickFishWeighted(t *testing.T) {
	pools := map[string][]string{"common": {"a", "b", "c"}}
	// weigh 為 nil：和 PickFish 一樣（同樣的亂數得到同樣的魚）
	for _, r := range []float64{0, 0.4, 0.99} {
		a, _ := PickFishWeighted(pools, "common", func() float64 { return r }, nil)
		b, _ := PickFish(pools, "common", func() float64 { return r })
		if a != b {
			t.Fatal(r, a, b)
		}
	}
	rng := seeded("weighted")
	counts := map[string]int{}
	for range 30_000 {
		f, _ := PickFishWeighted(pools, "common", rng, func(s string) float64 {
			if s == "c" {
				return 3
			}
			return 1
		})
		counts[f]++
	}
	if got := float64(counts["c"]) / 30_000; !approx(got, 0.6, 0.02) {
		t.Fatal(counts)
	}
	// 稀有度沒有魚時往低稀有度找（和 PickFish 相同）
	if f, ok := PickFishWeighted(pools, "epic", rng, func(string) float64 { return 1 }); !ok || f == "" {
		t.Fatal("fallback")
	}
}

func TestTideAt(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 21, h, m, 0, 0, clock.TaipeiTZ) }
	for _, c := range []struct {
		h, m int
		tide string
		endH int
	}{{0, 0, TideRising, 3}, {2, 59, TideRising, 3}, {3, 0, TideFalling, 6}, {7, 30, TideRising, 9}, {23, 59, TideFalling, 24}} {
		tide, end := TideAt(at(c.h, c.m).UTC())
		if tide != c.tide || !end.Equal(at(c.endH, 0)) {
			t.Errorf("%d:%02d → %s %v", c.h, c.m, tide, end)
		}
	}
	if got := NextRising(at(1, 0)); !got.Equal(at(6, 0)) {
		t.Fatal(got)
	}
	if got := NextRising(at(22, 0)); !got.Equal(at(24, 0)) {
		t.Fatal(got)
	}
}

func TestMethodError(t *testing.T) {
	for _, spot := range []int{SpotAbyss, SpotLegend} { // 2026-12-28 起深海也能浮釣（懸浮釣），三種釣法都可以用
		if MethodError(MethodFloat, spot, "deep_sea_bait") != "" || MethodError(MethodBottom, spot, "deep_sea_bait") != "" ||
			MethodError(MethodLure, spot, "lure_jig") != "" || MethodError(MethodLure, spot, "lure_minnow") == "" {
			t.Fatal("all methods in the abyss and the legend sea", spot)
		}
	}
	if MethodError(MethodLure, SpotCreek, "worm_bait") == "" || MethodError(MethodFloat, SpotCreek, "lure_minnow") == "" {
		t.Fatal("lure needs lure, lure needs lure method")
	}
	if MethodError(MethodLure, SpotOffshore, "lure_minnow") == "" || MethodError(MethodLure, SpotOffshore, "lure_jig") != "" ||
		MethodError(MethodLure, SpotCreek, "lure_jig") != "" {
		t.Fatal("jig offshore")
	}
}

func lastPull() State {
	return State{Need: 4, Progress: 3, DodgeAt: []int{}, MaxTension: 100, Tension: 50, Intent: "calm"}
}

func TestFinishNetGaffHaul(t *testing.T) {
	if !CanFinish(lastPull()) {
		t.Fatal("can finish")
	}
	d := "left"
	if s := lastPull(); func() bool { s.Dodge = &d; return CanFinish(s) }() {
		t.Fatal("not with a dodge")
	}
	if o := FinishOptions(30_000); o[0] != FinishNet {
		t.Fatal(o)
	}
	if o := FinishOptions(30_001); o[0] != FinishGaff {
		t.Fatal(o)
	}
	s, res, err := Finish(lastPull(), FinishNet, 5_000, func() float64 { return 0 })
	if err != nil || res != "landed" || s.Finish != FinishNet || s.Progress != s.Need || s.Turn != 1 {
		t.Fatal(s, res, err)
	}
	if _, _, err := Finish(lastPull(), FinishGaff, 5_000, nil); err == nil {
		t.Fatal("gaff only for big fish")
	}
	if _, _, err := Finish(State{Need: 4, Progress: 1}, FinishNet, 5_000, nil); err == nil {
		t.Fatal("only the last pull")
	}
	// 直接拉起：2 kg 以下一定成功；10 kg 以下 10%、更重 30% 掉魚
	for _, c := range []struct {
		weight int
		r      float64
		want   string
	}{{2_000, 0, "landed"}, {5_000, 0.09, "slipped"}, {5_000, 0.1, "landed"}, {20_000, 0.29, "slipped"}, {20_000, 0.3, "landed"}} {
		r := c.r
		if _, res, _ := Finish(lastPull(), FinishHaul, c.weight, func() float64 { return r }); res != c.want {
			t.Errorf("%+v: %s", c, res)
		}
	}
	if FinishStars(3, FinishNet) != 3 || FinishStars(1, FinishNet) != 2 || FinishStars(1, FinishGaff) != 1 || FinishStars(3, FinishGaff) != 2 ||
		FinishStars(2, FinishHaul) != 2 {
		t.Fatal("stars")
	}
}
