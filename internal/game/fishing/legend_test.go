package fishing

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

func legendRng(seed uint64) RNG { return rand.New(rand.NewPCG(seed, 7)).Float64 }

// 30 種幻想魚：三種釣法各 10 種、每種都有自己的線索、線索不會寫出釣法；平均售價照設計。
func TestLegendFish(t *testing.T) {
	byMethod, sum, count := map[string]int{}, map[string]int{}, map[string]int{}
	seen, rng := map[string]bool{}, legendRng(9)
	const rolls = 4_000
	for _, f := range InitialFish {
		if f.Spot != SpotLegend {
			continue
		}
		m := HomeMethod(f.Layer)
		byMethod[m]++
		clue := ShadowClue(f.Code, f.Layer)
		if _, own := ShadowClues[f.Code]; !own || seen[clue] {
			t.Errorf("%s 沒有自己的線索：%q", f.Code, clue)
		}
		seen[clue] = true
		if f.Predator != (m == MethodLure) {
			t.Error(f.Code, f.Predator)
		}
		for range rolls { // 依重量分布算（輕的魚比較多），不是最低價和最高價的中間
			sum[f.Rarity] += FishPrice(f.MinPrice, f.MaxPrice, f.MinWeightG, f.MaxWeightG, RollWeight(f.MinWeightG, f.MaxWeightG, rng))
			count[f.Rarity]++
		}
	}
	for _, m := range Methods {
		if byMethod[m] != 10 {
			t.Error(m, byMethod[m])
		}
	}
	for r, want := range map[string]int{"common": 4_100, "rare": 7_000, "epic": 13_600, "legendary": 88_000} {
		if avg := sum[r] / count[r]; avg < want*99/100 || avg > want*101/100 {
			t.Errorf("%s 平均 %d，設計是 %d", r, avg, want)
		}
	}
	if ShadowClue("new_fish", "bottom") == "" {
		t.Error("管理員新增的魚要有通用線索")
	}
}

func rightTease(s State) string { return TeaseActions[s.TeaseCue/teaseCuesPer] }

func TestTease(t *testing.T) {
	if len(TeaseCues) != len(TeaseActions)*teaseCuesPer {
		t.Fatal(len(TeaseCues))
	}
	rng := legendRng(1)
	slip := 5
	start := State{SlipTurn: &slip, Need: 9, MaxTension: 100}
	start.StartTease("legendary", rng)
	if !start.Teasing() || start.Tease != 3 || *start.SlipTurn != 8 || slip != 5 || start.TeaseText() == "" {
		t.Fatal(start)
	}
	// 全對：咬得很深，不會脫鉤；每次的描述都換一句
	s, lost, err := start, false, error(nil)
	for s.Teasing() {
		cue := s.TeaseText()
		if s, lost, err = TeaseStep(s, rightTease(s), rng); err != nil || lost {
			t.Fatal(s, lost, err)
		}
		if s.TeaseText() == cue {
			t.Fatal("連續兩次同一句", cue)
		}
	}
	if !s.Deep || s.SlipTurn != nil || s.TeaseGood != 3 || s.Turn != 3 {
		t.Fatal(s)
	}
	if _, _, err := TeaseStep(s, TeaseStill, rng); err == nil {
		t.Fatal("引完就不能再引")
	}
	if _, _, err := TeaseStep(start, "reel", rng); err == nil {
		t.Fatal("引魚時不能收線")
	}
	// 全錯：魚影跑掉；對一次：照樣上鉤，但沒有加成
	wrong := func(s State) string { return TeaseActions[(s.TeaseCue/teaseCuesPer+1)%3] }
	bad := State{SlipTurn: &slip}
	bad.StartTease("common", rng)
	if bad.Tease != 2 {
		t.Fatal(bad.Tease)
	}
	half, lost, _ := TeaseStep(bad, rightTease(bad), rng)
	if half, lost, _ = TeaseStep(half, wrong(half), rng); lost || half.Deep || half.SlipTurn == nil || half.Teasing() {
		t.Fatal(half, lost)
	}
	bad, _, _ = TeaseStep(bad, wrong(bad), rng)
	if _, lost, _ = TeaseStep(bad, wrong(bad), rng); !lost {
		t.Fatal("全錯要跑掉")
	}
}

// 換層取代一部分的竄動：要按對動作；一般的魚不能用換層的動作。
func TestShift(t *testing.T) {
	settings := DefaultSettings()
	for _, rarity := range Rarities {
		s := NewFightWith(settings, rarity, 3, nil, legendRng(3), FightOpts{ExtraPulls: 5, ExtraDodges: 1, Shifts: ShiftCount[rarity]})
		if len(s.ShiftAt) != ShiftCount[rarity] {
			t.Fatal(rarity, s.ShiftAt, s.DodgeAt)
		}
		for _, at := range s.ShiftAt {
			if !slices.Contains(s.DodgeAt, at) {
				t.Fatal("換層要在竄動的進度裡", s.ShiftAt, s.DodgeAt)
			}
		}
	}
	rng := legendRng(5)
	s := State{Need: 6, Progress: 2, MaxTension: 200, Tension: 40, DodgeAt: []int{2}, ShiftAt: []int{2}, Intent: "calm"}
	s.nextDodge(rng)
	if !s.Shifting() || s.ShiftText() == "" {
		t.Fatal(s)
	}
	dir := s.DodgeDir()
	bad := ShiftActions[(slices.Index(ShiftActions, dir)+1)%3]
	miss, _, err := StepWith(s, bad, settings.Difficulty["epic"], nil, rng, nil)
	if err != nil || miss.Progress != 2 || miss.Mistakes != 1 || !miss.Shifting() {
		t.Fatal(miss, err)
	}
	hit, _, err := StepWith(s, dir, settings.Difficulty["epic"], nil, rng, nil)
	if err != nil || hit.Progress != 3 || hit.Shifting() || hit.Mistakes != 0 {
		t.Fatal(hit, err)
	}
	if _, _, err := StepWith(hit, dir, settings.Difficulty["epic"], nil, rng, nil); err == nil {
		t.Fatal("沒有換層時不能用換層的動作")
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
		"引魚中": {Need: 9, MaxTension: 100, Skills: 1, Tease: 2},
	} {
		if bad.CanSkill() {
			t.Error(name)
		}
		if _, _, err := StepWith(bad, ActionSkill, diff, nil, legendRng(1), nil); err == nil {
			t.Error(name, "要被擋下")
		}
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

// 其他釣點的拉扯不受換層影響：同樣的亂數，結果一樣。
func TestShiftsKeepOldFights(t *testing.T) {
	settings := DefaultSettings()
	for seed := range uint64(20) {
		a := NewFightWith(settings, "epic", 4, nil, legendRng(seed), FightOpts{ExtraDodges: 1})
		if len(a.ShiftAt) != 0 || a.Shifting() || a.Skills != 0 || a.Tease != 0 {
			t.Fatal(a)
		}
	}
}
