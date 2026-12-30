package boat

import (
	"math/rand/v2"
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
)

var legendNow = time.Date(2026, 12, 28, 10, 0, 0, 0, clock.TaipeiTZ)

// 去傳說海域：漁船 Lv.6、農場 Lv.16 才能當船長；船員 Lv.13；最多 4 人。
func TestLegendAccess(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	sea := fishing.SpotLegend
	if MaxLevel != 6 || Price(6) != 3_000_000 || FarmLevel(6) != 16 || CaptainFarmLevel(sea) != 16 || CrewFarmLevel(sea) != 13 ||
		MaxCrew(sea) != 4 || MaxCrew(fishing.SpotAbyss) != Current().Party.MaxCrew || TripFee(sea) != 30_000 {
		t.Fatal(MaxLevel, Price(6), FarmLevel(6), CaptainFarmLevel(sea), CrewFarmLevel(sea), MaxCrew(sea), TripFee(sea))
	}
	if code, qty := Material(6); code != "star_keel" || qty != 25 {
		t.Fatal(code, qty)
	}
	for _, c := range []struct {
		name          string
		st            State
		level, ticket int
		captain, ok   bool
	}{
		{"自己的船", State{Level: 6}, 16, 0, true, true},
		{"等級不夠的船長", State{Level: 6}, 15, 0, true, false},
		{"船員 Lv.13", State{}, 13, 0, false, true},
		{"船員 Lv.12", State{}, 12, 0, false, false},
		{"有券但農場 Lv.15", State{}, 15, 1, true, false},
	} {
		if err := c.st.CrewError(sea, c.level, "deep_sea_bait", 30_000, legendNow, c.captain, c.ticket); (err == nil) != c.ok {
			t.Error(c.name, err)
		}
	}
	if level, used, err := (State{Level: 5}).CaptainShip(sea, 1, legendNow); err != nil || !used || level != 6 {
		t.Fatal("有出航券就能當船長", level, used, err)
	}
	if _, _, err := (State{Level: 5}).CaptainShip(sea, 0, legendNow); err == nil {
		t.Fatal("Lv.5 漁船沒有券不能開")
	}
	if err := (State{Level: 6}).DepartError(sea, "deep_sea_bait", 99_999, legendNow); err == nil {
		t.Fatal("只能組隊去")
	}
}

// 每人每天 1 次：出航券、海圖都不能多去一次；隔天（台灣時間）重置。外海不受影響。
func TestLegendOncePerDay(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	s := State{Level: 6}
	s.Depart(fishing.SpotLegend, false, legendNow)
	if !s.LegendVisited(legendNow) || s.TripsLeft(legendNow) != Current().TripsPerDay-1 {
		t.Fatal("要算進每天的出航次數", s)
	}
	later := legendNow.Add(6 * time.Hour)
	if err := s.CrewError(fishing.SpotLegend, 16, "deep_sea_bait", 99_999, later, true, 5); err == nil {
		t.Fatal("有券也不能去第 2 次")
	}
	if err := s.CrewError(fishing.SpotLegend, 16, "deep_sea_bait", 99_999, later, false, 0); err == nil {
		t.Fatal("當船員也不能去第 2 次")
	}
	if err := s.CrewError(fishing.SpotAbyss, 16, "deep_sea_bait", 99_999, later, true, 0); err != nil {
		t.Fatal("還是可以去深海", err)
	}
	if next := legendNow.Add(15 * time.Hour); s.LegendVisited(next) {
		t.Fatal("隔天重置")
	}
}

// 星海龍骨：保底、每天上限、換日；只有深海和傳說海域會掉，已經是最高級的船不會掉。
func TestDropKeel(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	c := Current().Legend
	never := func() float64 { return 0.9999 }
	s := State{Level: 5}
	got := 0
	for range c.KeelPity * 3 {
		if s.DropKeel(fishing.SpotAbyss, legendNow, never) {
			got++
		}
	}
	if got != c.KeelPerDay || s.KeelLeft(legendNow) != 0 || s.KeelMiss != 0 {
		t.Fatal("保底掉落、每天上限", got, s.KeelMiss)
	}
	if tomorrow := legendNow.Add(24 * time.Hour); s.KeelLeft(tomorrow) != c.KeelPerDay ||
		!s.DropKeel(fishing.SpotLegend, tomorrow, func() float64 { return 0 }) || s.KeelLeft(tomorrow) != c.KeelPerDay-1 {
		t.Fatal("隔天重新計算")
	}
	for _, spot := range []int{fishing.SpotCreek, fishing.SpotCoast, fishing.SpotOffshore} {
		if (&State{Level: 5}).DropKeel(spot, legendNow, func() float64 { return 0 }) {
			t.Fatal("只有深海、傳說海域", spot)
		}
	}
	if (&State{Level: 6}).DropKeel(fishing.SpotAbyss, legendNow, func() float64 { return 0 }) {
		t.Fatal("已經有星海方舟")
	}
}

func TestShadowRarity(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	rng := rand.New(rand.NewPCG(1, 2)).Float64
	roll := ShadowRoll{HasLegend: true}
	count := map[string]int{}
	s := State{TripSpot: fishing.SpotLegend, TripStart: legendNow}
	const n = 60_000
	for range n {
		count[s.RollShadowRarity(roll, legendNow, rng)]++
	}
	for r, bp := range map[string]float64{"common": 4_500, "rare": 3_500, "epic": 1_650, "legendary": 350} {
		if got := float64(count[r]) / n * 10_000; got < bp*0.93 || got > bp*1.07 {
			t.Errorf("%s %.0f，設定 %.0f", r, got, bp)
		}
	}
	// 共鳴滿：至少史詩，用掉共鳴；幸運浮標、海鷗、魚群都留著
	s.Resonance, s.LuckyFloat, s.GullNext, s.SchoolLeft = Current().Legend.Combo, true, true, 5
	if r := s.RollShadowRarity(roll, legendNow, rng); (r != "epic" && r != "legendary") || s.Resonance != 0 || !s.LuckyFloat || !s.GullNext || s.SchoolLeft != 5 {
		t.Fatal(r, s)
	}
	// 幸運浮標：至少史詩；海鷗、魚群留著
	if r := s.RollShadowRarity(roll, legendNow, rng); (r != "epic" && r != "legendary") || s.LuckyFloat || !s.GullNext || s.SchoolLeft != 5 {
		t.Fatal(r, s)
	}
	// 海鷗：至少稀有；魚群照扣
	if r := s.RollShadowRarity(roll, legendNow, func() float64 { return 0.99 }); r == "common" || s.GullNext || s.SchoolLeft != 4 {
		t.Fatal(r, s)
	}
	// 放棄：一定是普通魚，什麼都不會用掉；大漁汛沒有普通魚影
	s.Resonance, s.LuckyFloat = Current().Legend.Combo, true
	if r := s.RollShadowRarity(ShadowRoll{HasLegend: true, GaveUp: true}, legendNow, rng); r != "common" || !s.ComboFull() || !s.LuckyFloat || s.SchoolLeft != 4 {
		t.Fatal(r, s)
	}
	s.Resonance, s.LuckyFloat, s.GullNext = 0, false, true
	for range 200 {
		if r := s.RollShadowRarity(ShadowRoll{HasLegend: true, BigTide: true}, legendNow, rng); r == "common" || s.SchoolLeft != 4 || !s.GullNext {
			t.Fatal(r, s)
		}
	}
}

// 深海的魚群動向：跟對才有加成；不在深海時沒有。
func TestSchoolBonus(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	s := State{Level: 5}
	s.Depart(fishing.SpotAbyss, false, legendNow)
	if m, until := s.School(legendNow.Add(6 * time.Minute)); m == "" || !until.Equal(legendNow.Add(10*time.Minute)) {
		t.Fatal(m, until)
	}
	// 回航後是海岸的魚群動向：依台灣時間每 10 分鐘換一次；小溪沒有
	back := legendNow.Add(5 * time.Hour)
	if m, until := s.School(back); m == "" || until.Minute()%10 != 0 || until.Sub(back) > 10*time.Minute || !until.After(back) {
		t.Fatal(m, until)
	}
	s.Spot = fishing.SpotCreek
	if m, _ := s.School(back); m != "" {
		t.Fatal("小溪沒有魚群動向", m)
	}
	c := Current().Legend
	if fx := SchoolEffects(fishing.SpotAbyss, fishing.Effects{"rare_bp": 100}, true); fx["rare_bp"] != 100+c.MatchRareBP || fx["epic_bp"] != c.MatchEpicBP {
		t.Fatal(fx)
	}
	if fx := SchoolEffects(fishing.SpotAbyss, fishing.Effects{"rare_bp": 100}, false); fx["rare_bp"] != 100 || fx["epic_bp"] != 0 {
		t.Fatal(fx)
	}
	if SchoolBitePct(fishing.SpotAbyss, true) != 10 || SchoolBitePct(fishing.SpotAbyss, false) != -20 {
		t.Fatal(SchoolBitePct(fishing.SpotAbyss, true), SchoolBitePct(fishing.SpotAbyss, false))
	}
}

// 新欄位存檔再讀回來要一樣；舊的設定快照（5 級、沒有傳說海域的欄位）會補上預設值。
func TestLegendSaveAndOldConfig(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	s := State{Level: 6, SeaBait: "dragon_bait", KeelMiss: 3, KeelDay: "2026-12-28", KeelToday: 1, Resonance: 2, ShadowSession: 9,
		LegendDay: "2026-12-28", Shadow: &Shadow{Rarity: "legendary"}, Mastery: map[string]int{fishing.MethodLure: 4}}
	back := Parse(s.Encode())
	if back.Shadow == nil || *back.Shadow != *s.Shadow || back.Mastery[fishing.MethodLure] != 4 || back.Resonance != 2 || back.ShadowSession != 9 ||
		back.LegendDay != s.LegendDay || back.SeaBait != s.SeaBait || back.KeelMiss != 3 || back.KeelToday != 1 {
		t.Fatalf("%+v", back)
	}
	old := featurecfg.Value{"prices": []any{8_000, 25_000, 120_000, 450_000, 1_500_000}, "farm_levels": []any{8, 10, 12, 13, 14}}
	v, err := featurecfg.Validate(ConfigKey, old)
	if err != nil {
		t.Fatal(err)
	}
	c, err := parse(v)
	if err != nil || c.Prices[5] != 3_000_000 || c.Prices[0] != 8_000 || c.FarmLevels[5] != 16 || c.Legend.Fee != 30_000 {
		t.Fatal(c.Prices, c.FarmLevels, c.Legend, err)
	}
	if LegendBaitError(1, 1) != nil || LegendBaitError(0, 9) == nil || LegendBaitError(9, 0) == nil {
		t.Fatal("兩種餌都要帶")
	}
}

// TestLegendPaceLikeAbyss 傳說海域要拉的下數和深海一樣（2026-12-28 使用者要求釣魚時間和深海差不多）。
func TestLegendPaceLikeAbyss(t *testing.T) {
	legend, legendDodges := ExtraPulls(fishing.SpotLegend)
	abyss, abyssDodges := ExtraPulls(fishing.SpotAbyss)
	if legend != abyss || legendDodges != abyssDodges {
		t.Errorf("傳說海域多拉 %d 下、竄動 %d，深海 %d 下、竄動 %d", legend, legendDodges, abyss, abyssDodges)
	}
}

// TestLegendBets 三種釣法的星光：隨波輕漂魚價不變；平均起來差不多，有起伏的稍微划算（不能讓某一種變成唯一的選擇）。
func TestLegendBets(t *testing.T) {
	if !BetOf(fishing.MethodFloat).Sure() {
		t.Error("浮釣的魚價要固定不變", BetOf(fishing.MethodFloat))
	}
	for _, m := range []string{fishing.MethodBottom, fishing.MethodLure} {
		b := BetOf(m)
		if avg := (b.Pct*b.Win + (100-b.Pct)*b.Lose) / 100; b.Sure() || avg < 100 || avg > 110 {
			t.Errorf("%s 平均 %d%%：%+v", m, avg, b)
		}
		if won, pct := b.Roll(func() float64 { return 0 }); !won || pct != b.Win {
			t.Error(m, won, pct)
		}
		if won, pct := b.Roll(func() float64 { return 0.999 }); won || pct != b.Lose {
			t.Error(m, won, pct)
		}
	}
	if b := BetOf("unknown"); !b.Sure() {
		t.Error("不認得的釣法魚價不變", b)
	}
	for _, bad := range []featurecfg.Value{{"legend_bet_pct": []int{100, 101, 20}}, {"legend_bet_win": []int{100, 160}}, {"legend_bet_lose": []int{0, 50, 30}}} {
		cfg := featurecfg.Defaults(ConfigKey)
		for k, v := range bad {
			cfg[k] = v
		}
		if _, err := ValidateConfig(cfg); err == nil {
			t.Error("要擋下", bad)
		}
	}
}
