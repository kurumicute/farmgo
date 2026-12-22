package stewpot

import (
	"slices"
	"testing"
	"time"

	"farmgm/internal/game/featurecfg"
)

func TestTargetsAndLimits(t *testing.T) {
	c := Current()
	for _, x := range [][3]int{{0, 400, 4}, {1, 400, 4}, {2, 400, 2}, {3, 600, 2}, {4, 800, 1}, {10, 2000, 1}, {12, 2400, 1}, {29, 2400, 1}} {
		if got := c.SlotTarget(x[0]); got != x[1] {
			t.Errorf("%d 人每格 %d，應為 %d", x[0], got, x[1])
		}
		if got := SlotLimit(x[0]); got != x[2] {
			t.Errorf("%d 人可以放 %d 格，應為 %d", x[0], got, x[2])
		}
	}
	// 只有自己一個人也煮得完：4 格合計不超過每人上限
	if c.SlotTarget(1)*len(Slots) > c.PlayerCap {
		t.Error("1 個人煮不完")
	}
	if c.BowlNeed(4) != 100 || c.BowlNeed(5) != 300 {
		t.Error(c.BowlNeed(4), c.BowlNeed(5))
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if c.Relaxed(at, at.AddDate(0, 0, 3).Add(-time.Second)) || !c.Relaxed(at, at.AddDate(0, 0, 3)) {
		t.Error("滿 3 天才放寬")
	}
}

func TestNeed(t *testing.T) {
	five := []int{100, 100, 100, 100, 100}
	for _, x := range [][3]int{{100, 300, 3}, {100, 301, 4}, {150, 300, 2}, {100, 9999, 5}, {100, 0, 1}} {
		if got := Need(five, x[0], x[1]); got != x[2] {
			t.Errorf("Need(%d%%, %d) = %d，應為 %d", x[0], x[1], got, x[2])
		}
	}
	if Need(nil, 100, 5) != 0 || Need([]int{10, 200}, 100, 100) != 2 {
		t.Error("單價不同時依順序累加")
	}
}

func TestSpecial(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) // 台灣 08:00
	list := StapleItems()
	first := Special(1, now, Staple, list)
	reversed := slices.Clone(list)
	slices.Reverse(reversed)
	if first == "" || Special(1, now.Add(15*time.Hour), Staple, reversed) != first {
		t.Error("同一天、不管名單順序都一樣")
	}
	seen := map[string]bool{}
	for i := range 60 {
		seen[Special(1, now.AddDate(0, 0, i), Staple, list)] = true
	}
	if len(seen) < 8 {
		t.Error("每天會換", len(seen))
	}
	if Special(1, now, Staple, nil) != "" {
		t.Error("沒有候選")
	}
	for _, bad := range []string{"lucky_sachet", "pet_treat", "shiitake", "honey"} {
		if slices.Contains(list, bad) {
			t.Error("主食不收", bad)
		}
	}
	if slices.Contains(WildItems, "wool") || !FishRarityOK("rare") || FishRarityOK("epic") || FishRarityOK("legendary") {
		t.Error("不收的食材")
	}
}

func TestConfig(t *testing.T) {
	v := defaults()
	v["bite_pct"] = 81
	if _, err := ValidateConfig(v); err == nil {
		t.Error("上鉤加速最多 80%")
	}
	out, err := ValidateConfig(featurecfg.Value{"min_players": 5, "max_players": 3})
	if err != nil || out["max_players"] != 5 || out["buff_hours"] != 8 {
		t.Error(out, err)
	}
	for _, d := range Dishes {
		if x, ok := DishByEffect(d.Effect); !ok || x.Code != d.Code || !slices.Contains(Effects, d.Effect) {
			t.Error(d)
		}
		if f, n := d.EffectFormat(); f == "" || n <= 0 {
			t.Error(d.Name)
		}
	}
	if _, ok := DishOf("nope"); ok {
		t.Error("不存在的菜色")
	}
	if _, ok := SlotOf("nope"); ok {
		t.Error("不存在的格子")
	}
}
