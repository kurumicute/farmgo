package boat

// 🎲 遭遇的規則（2026-12-28）：哪裡會遇到、不連續重複、描述和答案對得上、設定驗證。

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
)

func anyEncounter(string) bool { return true }

func TestEncounterRates(t *testing.T) {
	c := Current().Events
	rng := rand.New(rand.NewPCG(1, 2)).Float64
	const n = 200_000
	for _, tt := range []struct{ spot, bp int }{{fishing.SpotCreek, c.EncounterBP[0]}, {fishing.SpotCoast, c.EncounterBP[1]},
		{fishing.SpotOffshore, c.EncounterBP[2]}, {fishing.SpotAbyss, c.EncounterBP[2]}, {fishing.SpotLegend, c.EncounterBP[3]}} {
		var st State
		got, last := 0, ""
		seen := map[string]int{}
		for i := range n {
			e := st.RollEncounter(tt.spot, int64(i), anyEncounter, rng)
			if e == nil {
				continue
			}
			if e.Code == last {
				t.Fatal("連續兩次一樣", e.Code)
			}
			if !EncounterAt(e.Code, tt.spot) || (e.Code == EnGate) != (e.Pot > 0) || (e.Code == EnDare || e.Code == EnGhost) != (e.Stake > 0) {
				t.Fatalf("釣點 %d 不該遇到 %+v", tt.spot, e)
			}
			if st.Encounter != e || st.LastEncounter != e.Code || e.Session != int64(i) {
				t.Fatalf("%+v", st)
			}
			got, last = got+1, e.Code
			seen[e.Code]++
		}
		if p, want := float64(got)/n, float64(tt.bp)/10_000; math.Abs(p-want) > 0.003 {
			t.Errorf("釣點 %d：%.4f，應該是 %.4f", tt.spot, p, want)
		}
		if want := []int{4, 8, 8, 8, 9}[tt.spot]; len(seen) != want {
			t.Errorf("釣點 %d 遇到 %v", tt.spot, seen)
		}
	}
}

func TestEncounterCannotMeet(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4)).Float64
	var st State
	for i := range 50_000 {
		if e := st.RollEncounter(fishing.SpotCreek, int64(i), func(code string) bool { return code == EnOtter }, rng); e != nil && e.Code != EnOtter {
			t.Fatal(e.Code)
		}
	}
	if st.LastEncounter != EnOtter {
		t.Fatal("一直沒遇到水獺")
	}
	st = State{}
	for i := range 50_000 {
		if e := st.RollEncounter(fishing.SpotCoast, int64(i), func(string) bool { return false }, rng); e != nil {
			t.Fatal("都不能遇到時不該出現", e.Code)
		}
	}
}

// 描述和正確答案要對得上：每種手勢都有自己的描述，起霧時有魚的描述在正確的那一邊。
func TestEncounterCluesMatchAnswer(t *testing.T) {
	hands := map[string]string{"rock": "paper", "scissors": "rock", "paper": "scissors"}
	cues := map[string]bool{}
	for hand, beat := range hands {
		for i := range octopusCues[hand] {
			e := Encounter{Code: EnOctopus, Answer: beat, Cue: i}
			if e.OctopusHand() != hand || OctopusName[hand] == "" || !e.Has(beat) || !e.Has(hand) {
				t.Fatal(hand, beat, e.OctopusHand())
			}
			if cue := e.OctopusCue(); cue == "" || cues[cue] {
				t.Fatal("描述空白或重複", cue)
			} else {
				cues[cue] = true
			}
		}
	}
	for i := range fogGood {
		for j := range fogBad {
			left, right := Encounter{Code: EnFog, Answer: "left", Cue: i, Cue2: j}.FogCues()
			if left != fogGood[i] || right != fogBad[j] {
				t.Fatal(left, right)
			}
			if left, right = (Encounter{Code: EnFog, Answer: "right", Cue: i, Cue2: j}).FogCues(); left != fogBad[j] || right != fogGood[i] {
				t.Fatal(left, right)
			}
		}
	}
	// 擲出來的答案都是有效的選項
	rng := rand.New(rand.NewPCG(5, 6)).Float64
	var st State
	answers := map[string]int{}
	for i := range 200_000 {
		if e := st.RollEncounter(fishing.SpotCoast, int64(i), anyEncounter, rng); e != nil {
			switch e.Code {
			case EnOctopus, EnFog:
				if !e.Has(e.Answer) {
					t.Fatalf("%+v", e)
				}
				answers[e.Code+e.Answer]++
			case EnDare:
				if g := Current().Events.EncounterGold; e.Stake < g[2]*DareStakePct/100 || e.Stake > g[3]*DareStakePct/100 || e.Prize() != e.Stake*DarePrizeMul {
					t.Fatalf("%+v", e)
				}
			}
		}
	}
	if len(answers) != 5 {
		t.Fatal(answers)
	}
}

func TestEncounterContent(t *testing.T) {
	if len(encounters) != len(EncounterOrder) {
		t.Fatal(len(encounters))
	}
	for _, code := range EncounterOrder {
		choices := Encounter{Code: code}.Choices()
		if EncounterLabel(code) == "" || EncounterText(code) == "" || len(choices) < 2 || len(choices) > 4 {
			t.Fatal(code)
		}
		for i, c := range choices {
			if c.Code == "" || c.Emoji == "" || c.Name == "" ||
				slices.ContainsFunc(choices[:i], func(o EncounterChoice) bool { return o.Code == c.Code || o.Name == c.Name }) {
				t.Fatal(code, c)
			}
		}
	}
	if EncounterLabel("nope") != "" || (Encounter{Code: "nope"}).Has("left") {
		t.Fatal("不認得的遭遇")
	}
}

// 🌠 傳說海域：每一種都可以選穩的或拚的；越刺激的選項平均稍微划算，但不會差太多；沒有隨機事件。
func TestLegendEncounterOdds(t *testing.T) {
	for _, code := range EncounterOrder {
		if (code == EnOctopus || code == EnFog) && EncounterAt(code, fishing.SpotLegend) {
			t.Error("傳說海域不用動腦", code)
		}
	}
	rng := rand.New(rand.NewPCG(21, 22)).Float64
	for range 100_000 {
		if ev := (State{}).RollEvent(fishing.SpotLegend, rng); ev != "" {
			t.Fatal("傳說海域沒有隨機事件", ev)
		}
	}
	wood, silver, star := float64(ChestWoodPct), float64(ChestSilverOdds*ChestSilverPct)/100, float64(ChestStarOdds*ChestStarPct)/100
	if !(wood < silver && silver < star && star < wood*1.3) {
		t.Error("寶箱", wood, silver, star)
	}
	if ev := float64(GateOdds*GateGrowPct) / 10_000; ev <= 1 || ev > 1.15 {
		t.Error("石門每一道平均", ev)
	}
	if ev := float64(GhostPrizePct) / 300; ev <= 1 || ev > 1.3 {
		t.Error("貝殼平均", ev)
	}
	if ev := float64(MirrorOdds*MirrorBright+(100-MirrorOdds)*MirrorDim) / 10_000; ev <= 1 || ev > 1.2 {
		t.Error("鏡子平均", ev)
	}
	// 石門：每開一道金幣變多，舊按鈕（上一道門的代碼）不能再按
	e := Encounter{Code: EnGate, Pot: 1_000}
	if !e.Has("go0") || !e.OpenDoor(func() float64 { return 0 }) || e.Pot != 1_700 || e.Door != 1 || e.Has("go0") || !e.Has("take1") || e.OpenDoor(func() float64 { return 0.99 }) {
		t.Fatalf("%+v", e)
	}
	// 魚影
	for _, tt := range [][3]string{{"common", "rare", "common"}, {"rare", "rare", "common"}, {"epic", "epic", "rare"}, {"legendary", "legendary", "epic"}} {
		if ShadowUp(tt[0], "rare") != tt[1] || ShadowDown(tt[0]) != tt[2] {
			t.Error(tt)
		}
	}
}

func TestEncounterGoldRange(t *testing.T) {
	g := Current().Events.EncounterGold
	for _, tt := range []struct{ spot, at int }{{fishing.SpotCreek, 0}, {fishing.SpotCoast, 2}, {fishing.SpotOffshore, 4}, {fishing.SpotAbyss, 6}, {fishing.SpotLegend, 6}} {
		if lo := EncounterGold(tt.spot, 100, func() float64 { return 0 }); lo != g[tt.at] {
			t.Error(tt.spot, lo)
		}
		if hi := EncounterGold(tt.spot, 100, func() float64 { return 0.999999 }); hi != g[tt.at+1] {
			t.Error(tt.spot, hi)
		}
	}
}

func TestEncounterConfig(t *testing.T) {
	c, err := parse(featurecfg.Value{}) // 舊設定沒有這幾項：用預設值補上
	if err != nil || len(c.Events.EncounterWeights) != len(EncounterOrder) {
		t.Fatal(err, c.Events.EncounterWeights)
	}
	for name, bad := range map[string]featurecfg.Value{
		"權重數量":   {"encounter_weights": []int{1, 2, 3}},
		"最少比最多大": {"encounter_gold": []int{300, 100, 600, 1_800, 3_000, 8_000, 6_000, 14_000}},
		"機率超過":   {"encounter_bp": []int{400, 500, 600, 10_001}},
	} {
		if _, err := parse(bad); err == nil {
			t.Error(name)
		}
	}
	off, err := parse(featurecfg.Value{"encounter_bp": []int{0, 0, 0, 0}, "encounter_weights": make([]int, len(EncounterOrder))})
	if err != nil || off.Events.EncounterBP[2] != 0 {
		t.Fatal("要能關掉", err)
	}
}

func TestEndEncounter(t *testing.T) {
	st := State{Encounter: &Encounter{Code: EnFog}, LastEncounter: EnFog, Dare: 900}
	if st.EndEncounter() != 900 || st.Encounter != nil || st.Dare != 0 || st.LastEncounter != EnFog {
		t.Fatalf("%+v", st)
	}
	if st.EndEncounter() != 0 {
		t.Fatal("獎金只算一次")
	}
}
