package services

import (
	"strings"
	"testing"

	"farmgm/internal/db/models"
	"farmgm/internal/game/fishing"
)

// habitsOn 開啟魚的習性（svctest 預設關閉），習性亂數固定回傳 r。
func habitsOn(t *testing.T, r float64) { habitsSeq(t, r) }

// habitsSeq 開啟魚的習性，習性亂數依序回傳 seq（用完從頭開始）。
func habitsSeq(t *testing.T, seq ...float64) {
	t.Helper()
	old, oldRng := fishing.HabitsEnabled, habitRng
	i := 0
	fishing.HabitsEnabled, habitRng = true, func() float64 {
		x := seq[i%len(seq)]
		i++
		return x
	}
	t.Cleanup(func() { fishing.HabitsEnabled, habitRng = old, oldRng })
}

// pickWhere 拋竿時挑第一條符合條件的魚（不看抽到的稀有度）。
func pickWhere(t *testing.T, ok func(models.FishType) bool) {
	t.Helper()
	pickFish = func(pools map[string][]models.FishType, _ string, _ fishing.RNG, _ func(models.FishType) float64) (models.FishType, bool) {
		for _, r := range fishing.Rarities {
			for _, f := range pools[r] {
				if ok(f) {
					return f, true
				}
			}
		}
		return models.FishType{}, false
	}
	t.Cleanup(func() { pickFish = fishing.PickFishWeighted[models.FishType] })
}

func TestBobberNibblesThenRealBite(t *testing.T) {
	e := setup(t)
	habitsSeq(t, 0.999, 0.999, 0.05, 0.5, 0.95) // 巨物不會出現；很警戒試探 4 次，時間分散開
	pickWhere(t, func(f models.FishType) bool { return f.Bite == "wary" })
	pid := e.player()
	e.equipStarter(pid, 10)
	v := e.view(e.f.StartFishing(e.ctx, pid))
	if v.Phase != "waiting" || v.Nibbles != 0 || v.NextChange == nil || !v.NextChange.Before(v.BiteAt) {
		t.Fatalf("%+v", v)
	}
	seen := 0
	for v.NextChange != nil {
		e.clock.Set(*v.NextChange)
		v = *must[*FishingView](t)(e.f.FishingState(e.ctx, pid))
		if v.Phase != "waiting" || v.Nibbles != seen+1 || !strings.Contains(v.NibbleText, "🎐") {
			t.Fatalf("nibble %d: %+v", seen, v)
		}
		seen++
	}
	if seen < 2 { // 很警戒：2～4 次
		t.Fatal(seen)
	}
	e.clock.Set(v.BiteAt)
	b := must[*FishingView](t)(e.f.FishingState(e.ctx, pid))
	if b.Phase != "bite" || b.BiteText != fishing.BiteText("wary") {
		t.Fatalf("%+v", b)
	}
	if h := e.view(e.f.HookFish(e.ctx, pid, v.ID)); h.Phase != "fighting" {
		t.Fatal(h.Phase)
	}
}

func TestEarlyHookScaresFish(t *testing.T) {
	e := setup(t)
	habitsOn(t, 0.5)
	pickWhere(t, func(f models.FishType) bool { return f.Bite == "nibble" })
	pid := e.player()
	e.equipStarter(pid, 10)
	v := e.view(e.f.StartFishing(e.ctx, pid))
	baitAfterCast := e.baitLeft(pid)
	react := v.ReactDeadline.Sub(v.BiteAt)
	e.clock.Advance(1)
	s := e.view(e.f.HookFish(e.ctx, pid, v.ID))
	if s.Phase != "waiting" || s.Scares != 1 || s.Nibbles != 0 || s.NextChange != nil {
		t.Fatalf("%+v", s)
	}
	if wait := s.BiteAt.Sub(e.clock.Now()).Seconds(); wait != 4 { // 3～5 秒，亂數 0.5
		t.Fatal(wait)
	}
	if s.ReactDeadline.Sub(s.BiteAt) != react || e.baitLeft(pid) != baitAfterCast {
		t.Fatal("reaction time and bait unchanged")
	}
	if s.LastText == nil || !strings.Contains(*s.LastText, "嚇跑") {
		t.Fatal(s.LastText)
	}
	// 嚇跑之後照常可以等真咬再拉
	e.clock.Set(s.BiteAt)
	if h := e.view(e.f.HookFish(e.ctx, pid, v.ID)); h.Phase != "fighting" {
		t.Fatal(h.Phase, h.Status, *h.LastText, h.BiteAt, e.clock.Now())
	}
	e.view(e.f.GiveUpFishing(e.ctx, pid, v.ID))
	// 同一竿嚇跑 2 次：魚走了（算沒有及時拉竿）
	v = e.view(e.f.StartFishing(e.ctx, pid))
	e.view(e.f.HookFish(e.ctx, pid, v.ID))
	gone := e.view(e.f.HookFish(e.ctx, pid, v.ID))
	if gone.Status != "missed" || gone.Phase != "ended" || !strings.Contains(*gone.LastText, "游走了") {
		t.Fatalf("%+v", gone)
	}
}

func TestDragBiteGetsLongerReaction(t *testing.T) {
	e := setup(t)
	habitsOn(t, 0.999)
	pid := e.player()
	e.equipStarter(pid, 10)
	pickWhere(t, func(f models.FishType) bool { return f.Bite == "strike" })
	v := e.view(e.f.StartFishing(e.ctx, pid))
	normal := v.ReactDeadline.Sub(v.BiteAt)
	if v.NextChange != nil || len(must[*FishingView](t)(e.f.FishingState(e.ctx, pid)).NibbleText) != 0 {
		t.Fatal("strike: no nibbles")
	}
	e.view(e.f.GiveUpFishing(e.ctx, pid, v.ID))
	pickWhere(t, func(f models.FishType) bool { return f.Bite == "drag" })
	d := e.view(e.f.StartFishing(e.ctx, pid))
	if got := d.ReactDeadline.Sub(d.BiteAt) - normal; got.Seconds() != 2 {
		t.Fatal(got)
	}
}

func TestGiantFish(t *testing.T) {
	e := setup(t)
	e.setFishingSettings(successPct(100))
	habitsOn(t, 0) // 一定是巨物（也一定出招：照提示操作還是拉得上來）
	pickWhere(t, func(f models.FishType) bool { return f.Rarity == "common" && f.Temper == "school" })
	pid := e.player()
	e.equipStarter(pid, 10)
	v := e.view(e.f.StartFishing(e.ctx, pid))
	code := e.text("SELECT fish_code FROM fishing_sessions WHERE id = $1", v.ID)
	col := func(c string) int { return e.scalar("SELECT "+c+" FROM fish_types WHERE code = $1", code) }
	ft := models.FishType{Code: code, MinPrice: col("min_price"), MaxPrice: col("max_price"), MinWeightG: col("min_weight_g"),
		MaxWeightG: col("max_weight_g"), Difficulty: col("difficulty"), Temper: "school"}
	plain := fishing.NewFightWith(fishing.DefaultSettings(), "common", ft.Difficulty, nil, func() float64 { return 0 },
		fishing.FightOpts{Temper: ft.Temper})
	e.clock.Set(v.BiteAt)
	h := e.view(e.f.HookFish(e.ctx, pid, v.ID))
	if !h.Giant || !strings.Contains(*h.LastText, "🐋") || h.Need < plain.Need {
		t.Fatalf("%+v", h)
	}
	r := e.fight(pid, h)
	if r.Status != "landed" || !r.Fish.Giant || r.Fish.WeightG != ft.MaxWeightG*120/100 || r.Fish.Price != ft.MaxPrice*2 {
		t.Fatalf("%+v max %d/%d", r.Fish, ft.MaxWeightG, ft.MaxPrice)
	}
	// 世界 Boss 積分照原價（重量超過最大值時就是最高價）
	if got := bossFishPoints(ft, r.Fish.WeightG, 10); got != bossFishPoints(ft, ft.MaxWeightG, 10) {
		t.Fatal(got)
	}
}

func TestBurrowMoveInService(t *testing.T) {
	e := setup(t)
	e.setFishingSettings(successPct(100))
	habitsOn(t, 0.0001) // 巨物機率 1%：0.0001×10000 = 1 < 100 還是巨物；用很小的數字讓招式一定出
	pickWhere(t, func(f models.FishType) bool { return f.Temper == "burrow" })
	pid := e.player()
	e.equipStarter(pid, 10)
	v := e.castAndHook(pid)
	for v.Phase == "fighting" && v.Move == "" {
		v = e.view(e.f.FishingAction(e.ctx, pid, v.ID, fishing.SmartAction(v.PolicyState(), fishing.Difficulty{}, bamboo), v.Turn))
	}
	if v.Phase == "fighting" {
		if v.Move != fishing.MoveBurrow || v.MoveText != fishing.MoveText[fishing.MoveBurrow] {
			t.Fatalf("%+v", v)
		}
		left := v.PullsLeft
		w := e.view(e.f.FishingAction(e.ctx, pid, v.ID, "wait", v.Turn))
		if w.PullsLeft != left-1 && w.Status != "landed" {
			t.Fatalf("wait during burrow counts: %d → %d", left, w.PullsLeft)
		}
		v = w
	}
	if r := e.fight(pid, v); r.Status != "landed" {
		t.Fatal(r.Status)
	}
}

// 招式結束後存檔再讀回來也要結束：以前歸零的欄位沒有清掉，鑽洞、衝刺、纏線會一直留著（2026-12-28 修正）。
func TestMoveEndsAfterSave(t *testing.T) {
	e := setup(t)
	habitsOn(t, 0.999) // 不會自己出招
	pickWhere(t, func(f models.FishType) bool { return f.Temper == "burrow" })
	pid := e.player()
	e.equipStarter(pid, 10)
	v := e.castAndHook(pid)
	e.exec(`UPDATE fishing_sessions SET state = (state::jsonb || '{"move":"burrow","move_left":1,"coil_twice":true,"inked":true,"dodge":null,"dodge_at":[],"need":9}')::json WHERE id = $1`, v.ID)
	v = e.view(e.f.FishingAction(e.ctx, pid, v.ID, "wait", v.Turn))
	if s := e.lastState(pid); s.Move != "" || s.MoveLeft != 0 || s.Inked || v.Move != "" {
		t.Fatalf("招式要結束：%+v", s)
	}
}
