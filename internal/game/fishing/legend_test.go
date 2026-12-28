package fishing

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

func legendRng(seed uint64) RNG { return rand.New(rand.NewPCG(seed, 7)).Float64 }

// 30 種幻想魚：三種釣法各 10 種，而且每種釣法、每個稀有度都有魚；平均售價照設計。
func TestLegendFish(t *testing.T) {
	byMethod, sum, count := map[string]int{}, map[string]int{}, map[string]int{}
	seen, rng := map[string]bool{}, legendRng(9) // 釣法＋稀有度
	const rolls = 4_000
	for _, f := range InitialFish {
		if f.Spot != SpotLegend {
			continue
		}
		m := HomeMethod(f.Layer)
		byMethod[m]++
		seen[m+f.Rarity] = true
		if f.Predator != (m == MethodLure) {
			t.Error(f.Code, f.Predator)
		}
		for range rolls { // 依重量分布算（輕的魚比較多），不是最低價和最高價的中間
			sum[f.Rarity] += FishPrice(f.MinPrice, f.MaxPrice, f.MinWeightG, f.MaxWeightG, RollWeight(f.MinWeightG, f.MaxWeightG, rng))
			count[f.Rarity]++
		}
	}
	for _, m := range Methods {
		if byMethod[m] != 10 || BetNames[m] == "" || MethodLabel(m, SpotLegend) != BetNames[m] {
			t.Error(m, byMethod[m], BetNames[m])
		}
		for _, r := range Rarities {
			if !seen[m+r] {
				t.Errorf("%s 沒有 %s 的魚", m, r)
			}
		}
	}
	for r, want := range map[string]int{"common": 2_460, "rare": 4_200, "epic": 8_160, "legendary": 52_800} {
		if avg := sum[r] / count[r]; avg < want*99/100 || avg > want*101/100 {
			t.Errorf("%s 平均 %d，設計是 %d", r, avg, want)
		}
	}
}

func TestSkills(t *testing.T) {
	diff := DefaultSettings().Difficulty["epic"]
	base := State{Need: 9, Progress: 2, MaxTension: 100, Tension: 80, Intent: "calm", DodgeAt: []int{}, Skills: 1, ReelStreak: 3}
	use := func(method string) State {
		s := base
		s.Method = method
		next, res, err := StepWith(s, ActionSkill, diff, nil, func() float64 { return 0.999 }, nil)
		if err != nil || res != "" || next.Skills != 0 {
			t.Fatal(method, next, res, err)
		}
		return next
	}
	if s := use(MethodFloat); s.Progress != 3 || s.Tension > 60 || s.Turn != 1 {
		t.Error("順浪：張力回到最低，再收 1 下", s)
	}
	if s := use(MethodLure); s.Progress != 4 {
		t.Error("連抽：1 次算 2 下", s)
	}
	s := use(MethodBottom)
	if s.Turn != 1 || s.Progress != 2 || s.CalmLeft != AnchorTurns || s.Tension != base.Tension {
		t.Error("定錨", s)
	}
	for i := range AnchorTurns + 1 { // 這回合＋接下來 2 回合都很平靜
		if s.Intent != "calm" {
			t.Error("第", i, "回合要平靜", s.Intent)
		}
		s, _, _ = StepWith(s, "wait", Difficulty{StrongPct: 100}, nil, func() float64 { return 0 }, nil)
	}
	if s.Intent == "calm" {
		t.Error("定錨結束後恢復")
	}
	left := "left"
	for name, bad := range map[string]State{
		"沒有絕招": {Need: 9, MaxTension: 100}, "竄動中": {Need: 9, MaxTension: 100, Skills: 1, Dodge: &left},
		"出招中": {Need: 9, MaxTension: 100, Skills: 1, Move: MoveDash}, "最後 1 下": {Need: 9, Progress: 8, MaxTension: 100, Skills: 1},
	} {
		if bad.CanSkill() {
			t.Error(name)
		}
		if _, _, err := StepWith(bad, ActionSkill, diff, nil, legendRng(1), nil); err == nil {
			t.Error(name, "要被擋下")
		}
	}
}

// 🌀 換層：三種跟法都算 1 下、好處不同；換層時不能按別的；不會無故脫鉤；快拉完時不換，抽竿不會跳過收尾。
func TestShift(t *testing.T) {
	diff := DefaultSettings().Difficulty["epic"]
	base := State{Need: 9, Progress: 2, MaxTension: 100, Tension: 80, Intent: "surge", DodgeAt: []int{}, Shift: 3, LastShift: 3, Skills: 1, ReelStreak: 2}
	turn := 1
	base.SlipTurn = &turn
	luck := func(r float64) RNG { return func() float64 { return r } }
	for _, tt := range []struct {
		action string
		rng    float64
		want   State
		text   string
	}{
		{ShiftRise, 0.99, State{Progress: 3, Tension: StartTension, CalmLeft: ShiftCalmTurns - 1}, ShiftResult[ShiftRise]},
		{ShiftSink, 0.1, State{Progress: 3, Tension: 80, Gift: ShiftStars}, ShiftResult[ShiftSink]},
		{ShiftSink, 0.9, State{Progress: 3, Tension: 80}, ShiftMiss[ShiftSink]},
		{ShiftTwitch, 0.1, State{Progress: 8, Tension: 80}, ShiftResult[ShiftTwitch]},
		{ShiftTwitch, 0.9, State{Progress: 3, Tension: 90}, ShiftMiss[ShiftTwitch]},
	} {
		s, res, err := StepWith(base, tt.action, diff, nil, luck(tt.rng), nil)
		if err != nil || res != "" || s.Shift != 0 || s.Progress != tt.want.Progress || s.Tension != tt.want.Tension || s.Gift != tt.want.Gift ||
			s.CalmLeft != tt.want.CalmLeft || s.Mistakes != 0 || *s.SlipTurn != 2 || s.Last.Text != tt.text {
			t.Errorf("%s %+v %s %v", tt.action, s, res, err)
		}
	}
	tense := base
	tense.Tension = 97 // 快斷線時抽竿也不會斷
	if s, res, _ := StepWith(tense, ShiftTwitch, diff, nil, luck(0.9), nil); res != "" || s.Tension != 97 {
		t.Error("換層不會斷線", s, res)
	}
	for _, action := range []string{"reel", "wait", "left", ActionSkill} {
		if _, _, err := StepWith(base, action, diff, nil, legendRng(1), nil); err == nil {
			t.Error("換層時不能按", action)
		}
	}
	calm := base
	calm.Shift = 0
	if _, _, err := StepWith(calm, ShiftRise, diff, nil, legendRng(1), nil); err == nil {
		t.Error("沒有換層時不能按提竿")
	}
	if base.CanSkill() || CanFinish(State{Need: 9, Progress: 8, Shift: 1}) || !calm.CanSkill() {
		t.Error("換層時不能用絕招、不能收尾")
	}
	if s := (State{Gift: 1}); s.FinalStars(1) != 2 || s.FinalStars(3) != 3 {
		t.Error("沉竿的品相加成，最多 3 顆")
	}
	// 整場拉完：每種稀有度換層的次數照設定、同一條魚不會連續兩次一樣、最後 1 下一定留給收尾
	rng, scenes := legendRng(5), map[int]bool{}
	for _, rarity := range Rarities {
		for range 300 {
			s := NewFightWith(DefaultSettings(), rarity, 3, nil, rng, FightOpts{ExtraPulls: 2, Shifts: ShiftCount[rarity], NoSlip: true})
			n, last := 0, 0
			for range 200 {
				action := "reel"
				switch {
				case s.Shift > 0:
					if s.Shift == last || s.Dodge != nil || s.Move != "" || PullsLeft(s) < shiftKeep || s.ShiftText() == "" {
						t.Fatalf("%+v", s)
					}
					n, last, scenes[s.Shift] = n+1, s.Shift, true
					action = ShiftActions[int(rng()*3)]
				case s.Dodge != nil:
					action = *s.Dodge
				case s.Tension > 40:
					action = "release"
				}
				next, res, err := StepWith(s, action, DefaultSettings().Difficulty[rarity], nil, rng, nil)
				if err != nil {
					t.Fatal(err)
				}
				if res == "landed" && contains(ShiftActions, action) {
					t.Fatal("換層不能直接上岸，要留 1 下收尾", s)
				}
				if s = next; res != "" {
					break
				}
			}
			if n > ShiftCount[rarity] || rarity != "legendary" && n != ShiftCount[rarity] || rarity == "legendary" && n == 0 {
				t.Fatalf("%s 換層 %d 次", rarity, n)
			}
		}
	}
	if len(scenes) != len(ShiftScenes) {
		t.Error("每個地方都要遇得到", scenes)
	}
}

// 魚群動向：只看出發時間，整趟都換得到、不會連續兩次相同。
func TestSchoolAt(t *testing.T) {
	seen := map[string]bool{}
	for trip := range 50 {
		start := time.Date(2026, 12, 28, 10, trip, 0, 0, time.UTC)
		prev := ""
		for n := range 6 {
			at := start.Add(time.Duration(n)*5*time.Minute + time.Minute)
			m, until := SchoolAt(start, at, 5*time.Minute)
			if m == prev || !slices.Contains(Methods, m) || !until.Equal(start.Add(time.Duration(n+1)*5*time.Minute)) {
				t.Fatal(trip, n, m, prev, until)
			}
			if again, _ := SchoolAt(start, at.Add(3*time.Minute), 5*time.Minute); again != m {
				t.Fatal("同一段時間要一樣")
			}
			prev, seen[m] = m, true
		}
	}
	if len(seen) != 3 {
		t.Fatal(seen)
	}
}
