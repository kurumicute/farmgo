package fishing

import (
	"testing"
)

// rateWith 照提示操作的成功率與平均回合（有個性招式）。
func rateWith(s Settings, rarity string, rod, line Effects, policy Policy, seed string, n int, opts FightOpts, habit *Habit) (float64, float64) {
	rng := seeded(seed)
	wins, turns := 0, 0
	for range n {
		result, t := SimulateWith(s, rarity, rod, line, policy, rng, 3, 200, opts, habit)
		if result == "landed" {
			wins++
		}
		turns += t
	}
	return float64(wins) / float64(n), float64(turns) / float64(n)
}

func TestTempersKeepSensiblePlayRate(t *testing.T) {
	// 招式照提示做都過得去：照提示操作的成功率維持在基礎成功率附近（設計：82～88%，和 v8 一樣），回合不會因此變多太多。
	s := DefaultSettings()
	for _, temper := range Tempers {
		habit := &Habit{Rng: seeded("habit-" + temper), Moves: DefaultMoves()}
		for _, r := range Rarities {
			for _, g := range gears {
				rate, turns := rateWith(s, r, g.rod, g.line, SmartAction, temper+r+g.name, trials(2000), FightOpts{Temper: temper}, habit)
				base, baseTurns := rateWith(s, r, g.rod, g.line, SmartAction, temper+r+g.name, trials(2000), FightOpts{}, nil)
				if rate < 0.82 || rate > 0.95 || rate < base-0.05 {
					t.Errorf("%s/%s/%s: rate %.3f (base %.3f)", temper, r, g.name, rate, base)
				}
				extra := 1.5 // 鑽洞、衝刺等招式取代回合；放線讓魚游遠、張力恢復偶爾多花 1 回合
				if temper == "heavy" {
					extra = 3
				}
				if turns > baseTurns+extra {
					t.Errorf("%s/%s/%s: turns %.2f (base %.2f)", temper, r, g.name, turns, baseTurns)
				}
			}
		}
	}
}

func TestTempersStillStopScripts(t *testing.T) {
	policies := map[string]Policy{"reel_only": ReelOnlyAction, "alternate": AlternateAction, "naive": NaiveAction}
	for _, temper := range Tempers {
		habit := &Habit{Rng: seeded("script-" + temper), Moves: DefaultMoves()}
		for name, p := range policies {
			if rate, _ := rateWith(noFate(), "rare", bestRod, bestLine, p, temper+name, trials(500), FightOpts{Temper: temper}, habit); rate != 0 {
				t.Errorf("%s/%s: %v", temper, name, rate)
			}
		}
	}
}

func TestTemperPullsAndDodges(t *testing.T) {
	rng := seeded("temper-pulls")
	for range 200 {
		school := NewFightWith(noFate(), "common", 3, bestLine, seeded("x"), FightOpts{Temper: "school"})
		plain := NewFightWith(noFate(), "common", 3, bestLine, seeded("x"), FightOpts{})
		heavy := NewFightWith(noFate(), "common", 3, bestLine, seeded("x"), FightOpts{Temper: "heavy"})
		roll := NewFightWith(noFate(), "epic", 3, bestLine, seeded("y"), FightOpts{Temper: "roll"})
		if school.Need != max(1, plain.Need-1) || heavy.Need != plain.Need+2 || len(roll.DodgeAt) != min(roll.Need, ForcedDodges["epic"]+2) {
			t.Fatalf("school %d plain %d heavy %d roll %v/%d", school.Need, plain.Need, heavy.Need, roll.DodgeAt, roll.Need)
		}
		_ = rng()
	}
}

// moveFight 建立一場一定會出某個招式的拉扯（沒有竄動）。
func moveFight(temper string) (State, *Habit) {
	s := NewFightWith(noFate(), "common", 3, bestLine, seeded("m"), FightOpts{Temper: temper})
	s.DodgeAt, s.Dodge, s.Need, s.Intent = []int{}, nil, 6, "calm"
	return s, &Habit{Rng: func() float64 { return 0 }, Moves: MoveConfig{Pct: map[string]int{temper: 100}, Max: 1}}
}

func TestMoveBurrowOnlyWaitCounts(t *testing.T) {
	s, h := moveFight("burrow")
	s, _ = mustStepWith(t, s, "wait", h) // 這一回合結束後出招
	if s.Move != MoveBurrow || s.MoveLeft != BurrowTurns || s.MoveHint() == "" {
		t.Fatalf("%+v", s)
	}
	before := s.Progress
	reel, _ := mustStepWith(t, s, "reel", h)
	if reel.Progress != before || reel.Tension <= s.Tension {
		t.Fatalf("reel during burrow: %+v", reel)
	}
	s, _ = mustStepWith(t, s, "wait", h)
	s, _ = mustStepWith(t, s, "wait", h)
	if s.Progress != before+2 || s.Move != "" || s.Moves != 1 {
		t.Fatalf("after burrow: %+v", s)
	}
}

func TestMoveJumpNeedsRelease(t *testing.T) {
	s, h := moveFight("jump")
	s, _ = mustStepWith(t, s, "wait", h)
	if s.Move != MoveJump {
		t.Fatalf("%+v", s)
	}
	if _, result := mustStepWith(t, s, "reel", h); result != "slipped" {
		t.Fatal(result)
	}
	next, result := mustStepWith(t, s, "release", h)
	if result != "" || next.Progress != s.Progress+1 || next.Move != "" {
		t.Fatalf("%s %+v", result, next)
	}
}

func TestMoveDashAndInk(t *testing.T) {
	s, h := moveFight("dash")
	s, _ = mustStepWith(t, s, "wait", h)
	if s.Move != MoveDash || s.Intent != "surge" || s.MoveLeft < DashTurns[0] || s.MoveLeft > DashTurns[1] {
		t.Fatalf("%+v", s)
	}
	next, _ := mustStepWith(t, s, "release", h)
	if next.Progress != s.Progress+1 {
		t.Fatalf("%+v", next)
	}
	ink, hi := moveFight("ink")
	ink, _ = mustStepWith(t, ink, "wait", hi)
	if !ink.Inked || ink.Move != "" {
		t.Fatalf("%+v", ink)
	}
	if after, _ := mustStepWith(t, ink, "wait", hi); after.Inked {
		t.Fatal("ink lasts one turn")
	}
}

func TestCoilNeedsTwoPressesSameSide(t *testing.T) {
	s := NewFightWith(noFate(), "common", 3, bestLine, seeded("c"), FightOpts{Temper: "coil"})
	left := "left"
	s.Need, s.Progress, s.DodgeAt, s.Dodge = 5, 0, []int{0}, &left
	s, _ = mustStepWith(t, s, "left", nil)
	if !s.CoilTwice || s.DodgeDir() != "left" || s.Progress != 1 || s.MoveHint() != MoveText[MoveCoil] {
		t.Fatalf("%+v", s)
	}
	miss, _ := mustStepWith(t, s, "wait", nil)
	plain := s
	plain.CoilTwice = false
	plainMiss, _ := mustStepWith(t, plain, "wait", nil)
	if miss.Tension <= plainMiss.Tension {
		t.Fatalf("second coil miss should hurt more: %v vs %v", miss.Tension, plainMiss.Tension)
	}
	s, _ = mustStepWith(t, s, "left", nil)
	if s.CoilTwice || s.Progress != 2 {
		t.Fatalf("%+v", s)
	}
}

func TestNibbleTimesStayInsideWait(t *testing.T) {
	rng := seeded("nibbles")
	counts := map[string]map[int]bool{}
	for range 2000 {
		for bite := range BiteNibbles {
			wait := 5 + 20*rng()
			times := NibbleTimes(bite, wait, rng)
			if counts[bite] == nil {
				counts[bite] = map[int]bool{}
			}
			counts[bite][len(times)] = true
			for i, x := range times {
				if x <= 0 || x > wait-1.5 || (i > 0 && x-times[i-1] < NibbleGapSeconds) {
					t.Fatalf("%s wait %.1f: %v", bite, wait, times)
				}
				if bite == "wary" && x > 0.6*wait {
					t.Fatalf("wary late nibble %v/%v", x, wait)
				}
			}
		}
	}
	if len(counts["strike"]) != 1 || !counts["strike"][0] || !counts["nibble"][3] || !counts["wary"][4] || !counts["drag"][1] {
		t.Fatal(counts)
	}
	if NibbleTimes("nibble", 2, rng) != nil {
		t.Fatal("too short to nibble")
	}
}

func TestGiantWeight(t *testing.T) {
	for _, r := range []float64{0, 0.5, 0.999} {
		w := GiantWeight(10_000, 120, 150, func() float64 { return r })
		if w < 12_000 || w > 15_000 {
			t.Fatal(w)
		}
	}
}

func mustStepWith(t *testing.T, s State, action string, h *Habit) (State, string) {
	t.Helper()
	next, result, err := StepWith(s, action, commonDiff(), bestRod, func() float64 { return 0.99 }, h)
	if err != nil {
		t.Fatal(err)
	}
	return next, result
}
