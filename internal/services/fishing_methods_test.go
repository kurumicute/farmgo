package services

import (
	"slices"
	"strings"
	"testing"

	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

func (e *env) gearQty(pid int64, code string) int {
	e.t.Helper()
	return e.scalar(`SELECT COALESCE(SUM(g.quantity), 0) FROM farm_fishing_gear g JOIN farms f ON f.id = g.farm_id
		WHERE f.player_id = $1 AND g.gear_code = $2`, pid, code)
}

// fightToFinish 照提示拉到最後 1 下（可以收尾的時候）。
func (e *env) fightToFinish(pid int64, v FishingView) FishingView {
	e.t.Helper()
	for range 200 {
		if v.Phase != "fighting" || len(v.FinishOptions) > 0 {
			return v
		}
		v = e.view(e.f.FishingAction(e.ctx, pid, v.ID, fishing.SmartAction(v.PolicyState(), fishing.Difficulty{}, bamboo), v.Turn))
	}
	e.t.Fatal("拉扯沒有結束")
	return v
}

// finishable 拋竿拉到可以收尾為止（最後 1 下剛好有竄動時，壓對就直接上岸了，再釣一條）。
func (e *env) finishable(pid int64) FishingView {
	e.t.Helper()
	for range 10 {
		if v := e.fightToFinish(pid, e.castAndHook(pid)); len(v.FinishOptions) > 0 {
			return v
		}
	}
	e.t.Fatal("一直沒有收尾的機會")
	return FishingView{}
}

func TestLureMethodUsesNoBait(t *testing.T) {
	e := setup(t)
	pid := e.coastSailor()
	e.ok(e.f.BuyFishingGear(e.ctx, pid, "lure_minnow", 2))
	_, err := e.f.SetFishingMethod(e.ctx, pid, "trolling")
	wantKind(t, err, gameerr.Validation)
	e.ok(e.f.SetFishingMethod(e.ctx, pid, fishing.MethodLure))
	if ov := e.fov(pid); ov.Method != fishing.MethodLure || ov.MethodLabel != "🎣 路亞" || ov.Tide == "" || ov.TideEnds == nil {
		t.Fatalf("%+v", ov)
	}
	_, err = e.f.StartFishing(e.ctx, pid) // 裝的是蚯蚓
	wantMsg(t, err, gameerr.Validation, "要裝假餌")
	e.ok(e.f.EquipFishingGear(e.ctx, pid, "lure_minnow"))
	v := e.view(e.f.StartFishing(e.ctx, pid))
	if v.Method != fishing.MethodLure || e.gearQty(pid, "lure_minnow") != 2 {
		t.Fatalf("%+v qty %d", v, e.gearQty(pid, "lure_minnow"))
	}
	// 只按收線：斷線或魚逃走，假餌掉 1 個
	e.clock.Set(v.BiteAt)
	v = e.view(e.f.HookFish(e.ctx, pid, v.ID))
	for v.Phase == "fighting" {
		v = e.view(e.f.FishingAction(e.ctx, pid, v.ID, "reel", v.Turn))
	}
	if (v.Status != "line_broken" && v.Status != "escaped") || e.gearQty(pid, "lure_minnow") != 1 {
		t.Fatalf("%s qty %d", v.Status, e.gearQty(pid, "lure_minnow"))
	}
	// 換回浮釣時不能用假餌
	e.ok(e.f.SetFishingMethod(e.ctx, pid, fishing.MethodFloat))
	_, err = e.f.StartFishing(e.ctx, pid)
	wantMsg(t, err, gameerr.Validation, "假餌只能用")
}

func TestFinishHaulAndNet(t *testing.T) {
	e := setup(t)
	habitsOn(t, 0.999) // 直接拉起不會掉魚；不會有巨物、招式
	pid := e.coastSailor()
	e.coastCatch(pid)
	v := e.finishable(pid)
	streak := e.boatState(pid).Streak // finishable 可能多釣了幾條
	if len(v.FinishOptions) != 2 || !slices.Contains(v.FinishOptions, fishing.FinishHaul) {
		t.Fatalf("%+v", v)
	}
	_, err := e.f.FishingAction(e.ctx, pid, v.ID, "jump", v.Turn)
	wantKind(t, err, gameerr.Validation)
	r := e.view(e.f.FishingAction(e.ctx, pid, v.ID, fishing.FinishHaul, v.Turn))
	if r.Status != "landed" || e.boatState(pid).Streak != streak+2 { // 直接拉起：連竿 +2
		t.Fatalf("%s streak %d", r.Status, e.boatState(pid).Streak)
	}
	v = e.finishable(pid)
	streak = e.boatState(pid).Streak
	r = e.view(e.f.FishingAction(e.ctx, pid, v.ID, v.FinishOptions[0], v.Turn)) // 抄網或魚鉤叉：一定上岸
	if r.Status != "landed" || r.LastText == nil || !strings.ContainsAny(*r.LastText, "🥅🪝") || e.boatState(pid).Streak != streak+1 {
		t.Fatalf("%s %v streak %d", r.Status, r.LastText, e.boatState(pid).Streak)
	}
}

func TestBottomAndTideWait(t *testing.T) {
	e := setup(t)
	pid := e.coastSailor()
	wait := func() float64 {
		v := e.view(e.f.StartFishing(e.ctx, pid))
		e.giveUp(pid, v)
		return v.BiteAt.Sub(v.StartedAt).Seconds()
	}
	e.fisher(3)
	float := wait()
	e.ok(e.f.SetFishingMethod(e.ctx, pid, fishing.MethodBottom))
	e.fisher(3)
	if bottom := wait(); bottom <= float {
		t.Fatalf("bottom %v float %v", bottom, float)
	}
}
