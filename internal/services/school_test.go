package services

// 🧭 海岸、外海的魚群動向，與在釣魚畫面直接用船上道具（2026-12-30）。

import (
	"slices"
	"testing"
	"time"

	"farmgm/internal/game/boat"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

func (e *env) baitCode(pid int64) string {
	e.t.Helper()
	return e.fov(pid).Bait.Code
}

// 海岸：跟對魚群時史詩變多、上鉤比較快、拉扯有 1 次絕招；沒跟對和以前一樣。
func TestCoastSchoolBonus(t *testing.T) {
	e := setup(t)
	pid := e.coastSailor()
	e.ok(e.f.BuyFishingGear(e.ctx, pid, "lure_minnow", 20))
	e.mustFeature(boat.ConfigKey, featurecfg.Value{"near_match_epic_bp": []int{10_000, 10_000}, "near_match_wait_pct": []int{50, 50}})
	aim := e.fov(pid).Aim
	if aim == nil || aim.Spot != fishing.SpotCoast || aim.School == "" || aim.EpicBP != 10_000 || len(aim.Choices) != 3 || aim.SchoolUntil.Sub(e.clock.Now()) > 10*time.Minute {
		t.Fatalf("%+v", aim)
	}
	epic := map[bool]int{}
	for i := range 24 {
		school, _ := e.boatState(pid).School(e.clock.Now())
		method := fishing.Methods[i%3]
		v := e.view(e.f.StartFishingAt(e.ctx, pid, fishing.SpotCoast, method))
		st, matched := e.lastState(pid), method == school
		if skills := map[bool]int{true: 1}[matched]; st.Matched != matched || st.Skills != skills || v.Matched != matched {
			t.Fatalf("%s 魚群 %s：%+v", method, school, st)
		}
		if e.text("SELECT rarity FROM fishing_sessions ORDER BY id DESC LIMIT 1") == "epic" {
			epic[matched]++
		}
		if v.Aim != nil {
			t.Fatal("正在釣魚時不用選釣法")
		}
		e.giveUp(pid, v)
	}
	if epic[true] < 4 || epic[false] > 2 { // 跟對 8 竿（加成開到最大，約一半是史詩）、沒跟對 16 竿（平常 8%）
		t.Fatal(epic)
	}
	// 小溪沒有魚群動向
	e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCreek))
	if a := e.fov(pid).Aim; a != nil {
		t.Fatalf("%+v", a)
	}
	_, err := e.f.StartFishingAt(e.ctx, pid, fishing.SpotCoast, fishing.MethodFloat) // 舊畫面的釣法按鈕
	wantMsg(t, err, gameerr.Validation, "你已經不在🌊 海岸了")
}

// 按釣法按鈕會自動換魚餌，換回來時用上次的那一種；沒有假餌時說明去哪裡買，釣法和裝備都不變。
func TestCoastMethodSwapsBait(t *testing.T) {
	e := setup(t)
	pid := e.coastSailor()
	e.ok(e.f.BuyFishingGear(e.ctx, pid, "special_bait", 5))
	e.ok(e.f.EquipFishingGear(e.ctx, pid, "worm_bait"))
	cast := func(method string) {
		t.Helper()
		e.giveUp(pid, e.view(e.f.StartFishingAt(e.ctx, pid, fishing.SpotCoast, method)))
	}
	cast(fishing.MethodBottom)
	_, err := e.f.StartFishingAt(e.ctx, pid, fishing.SpotCoast, fishing.MethodLure)
	wantMsg(t, err, gameerr.InsufficientItems, "路亞假餌")
	if e.baitCode(pid) != "worm_bait" || e.boatState(pid).Method != fishing.MethodBottom {
		t.Fatal(e.baitCode(pid), e.boatState(pid).Method)
	}
	e.ok(e.f.BuyFishingGear(e.ctx, pid, "lure_minnow", 5))
	e.ok(e.f.EquipFishingGear(e.ctx, pid, "worm_bait"))
	cast(fishing.MethodLure)
	if e.baitCode(pid) != "lure_minnow" {
		t.Fatal(e.baitCode(pid))
	}
	cast(fishing.MethodFloat)
	if e.baitCode(pid) != "worm_bait" { // 上次用的，不是比較貴的特殊魚餌
		t.Fatal(e.baitCode(pid))
	}
}

// 釣魚畫面直接用道具：列出有的道具，用了之後效果、剩下的數量都跟著變；在小溪沒有用，不列出。
func TestUsableItemsOnFishingScreen(t *testing.T) {
	e := setup(t)
	pid := e.coastSailor()
	e.give(pid, boat.ItemPowder, 2)
	codes := func(items []BoatItemView) (out []string) {
		for _, i := range items {
			out = append(out, i.Code)
		}
		return out
	}
	r := e.coastCatch(pid)
	if !slices.Contains(codes(r.Usable), boat.ItemPowder) || r.Effects.PowderLeft != 0 || !slices.Contains(codes(e.fov(pid).Usable), boat.ItemPowder) {
		t.Fatal(codes(r.Usable), r.Effects)
	}
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemPowder, false))
	next := *must[*NextCast](t)(ptrOf(e.f.FishingNext(e.ctx, pid)))
	if next.Effects.PowderLeft == 0 || next.Aim == nil || next.Aim.School == "" {
		t.Fatalf("%+v", next)
	}
	e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCreek))
	if got := codes(e.fov(pid).Usable); len(got) != 0 {
		t.Fatal("小溪用不到船上道具", got)
	}
}

func ptrOf[T any](v T, err error) (*T, error) { return &v, err }
