package race

import (
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"farmgm/internal/clock"
	"farmgm/internal/game/featurecfg"
)

func cfg(t *testing.T) *Config {
	t.Helper()
	c, err := parse(defaults())
	if err != nil {
		t.Fatalf("預設值不合法：%v", err)
	}
	return c
}

func TestDefaultsValid(t *testing.T) {
	c := cfg(t)
	if !c.Enabled || c.CycleDays != 3 || c.EntryFee != 3000 || c.HeatMin != 5 || c.BroadcastChannelID != "" {
		t.Fatalf("預設值不對：%+v", c)
	}
	out, err := ValidateConfig(defaults())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parse(out); err != nil {
		t.Fatalf("正規化後再解析失敗：%v", err)
	}
	featurecfg.Reset()
	if Current().RacerPrice != 20_000 {
		t.Fatal("Current 沒有用預設值")
	}
}

func TestValidateRejects(t *testing.T) {
	bad := []featurecfg.Value{
		{"broadcast_channel_id": "abc"},
		{"broadcast_channel_id": "12345"},
		{"official_invite_url": "http://discord.gg/x"},
		{"official_invite_url": "https://evil.example/discord.gg/x"},
		{"official_invite_url": "https://discord.gg/<script>"},
		{"heat_min": 8, "heat_max": 6},
		{"min_mult_1": 110, "min_mult_2": 120},
		{"heat_gap_minutes": 3, "tick_seconds": 10},
		{"cycle_days": 1, "entry_close_hours": 20, "race_hour": 21, "bet_close_minutes": 60},
	}
	for _, patch := range bad {
		raw := defaults()
		for k, v := range patch {
			raw[k] = v
		}
		if _, err := ValidateConfig(raw); err == nil {
			t.Errorf("應該拒絕 %v", patch)
		}
	}
	ok := defaults()
	ok["broadcast_channel_id"] = "123456789012345678"
	ok["official_invite_url"] = "https://discord.gg/abcDEF"
	if _, err := ValidateConfig(ok); err != nil {
		t.Fatalf("合法的頻道與連結被拒絕：%v", err)
	}
}

func TestTimes(t *testing.T) {
	c := cfg(t)
	start := time.Date(2026, 12, 10, 0, 0, 0, 0, clock.TaipeiTZ)
	m := c.Times(start)
	if !(m.Start.Before(m.EntryClose) && m.EntryClose.Before(m.BetClose) && m.BetClose.Before(m.RaceAt) && m.RaceAt.Before(m.End)) {
		t.Fatalf("時間順序不對：%+v", m)
	}
	if m.EntryClose.Hour() != 12 || m.RaceAt.Day() != 12 || m.RaceAt.Hour() != 21 || m.End.Day() != 13 {
		t.Fatalf("時間點不對：%+v", m)
	}
	// 停辦 10 天後，從 now 所在的那一期接著辦（3 天一期）
	next := c.NextStart(m.End, m.End.Add(10*24*time.Hour+time.Hour))
	if !next.Equal(m.End.Add(9 * 24 * time.Hour)) {
		t.Fatalf("NextStart = %v", next)
	}
	if got := c.NextStart(time.Time{}, start.Add(5*time.Hour)); !got.Equal(start) {
		t.Fatalf("第一期 = %v", got)
	}
	s := HeatStart(m.RaceAt, 2, m.HeatGap)
	if FrameAt(s, m.Tick, s.Add(-61*time.Second)) != FrameNone || FrameAt(s, m.Tick, s.Add(-time.Second)) != FrameIntro ||
		FrameAt(s, m.Tick, s.Add(25*time.Second)) != 2 || FrameAt(s, m.Tick, RevealAt(s, m.Tick)) != FrameResult {
		t.Fatal("FrameAt 不對")
	}
	if RevealAt(s, m.Tick).Add(30 * time.Second).After(HeatStart(m.RaceAt, 3, m.HeatGap).Add(-IntroSeconds * time.Second)) {
		t.Fatal("下一組入場前，上一組應該已經公布")
	}
}

func TestWinProbsFloor(t *testing.T) {
	c := cfg(t)
	for n := 2; n <= LaneLimit; n++ {
		s := make([]float64, n)
		s[0] = 1e6 // 一隻超強
		for i := 1; i < n; i++ {
			s[i] = 1
		}
		p := c.WinProbs(s)
		sum := 0.0
		for _, v := range p {
			sum += v
			if v < c.Floor(n)-1e-12 {
				t.Fatalf("n=%d 勝率 %v 低於保底 %v", n, v, c.Floor(n))
			}
		}
		if math.Abs(sum-1) > 1e-9 {
			t.Fatalf("n=%d 合計 %v", n, sum)
		}
	}
	if math.Abs(c.Floor(5)-0.1) > 1e-12 || math.Abs(c.Floor(8)-0.0625) > 1e-12 {
		t.Fatalf("保底勝率：5 隻 %v、8 隻 %v", c.Floor(5), c.Floor(8))
	}
}

func TestTop3ProbsMatchesDraw(t *testing.T) {
	c := cfg(t)
	p := c.WinProbs([]float64{90, 70, 50, 40, 30, 20})
	exact := Top3Probs(p)
	sum := 0.0
	for _, v := range exact {
		sum += v
	}
	if math.Abs(sum-3) > 1e-9 {
		t.Fatalf("前三名機率合計 %v", sum)
	}
	rng := rand.New(rand.NewPCG(1, 2))
	count := make([]int, len(p))
	wins := make([]int, len(p))
	const trials = 200_000
	for range trials {
		o := DrawOrder(p, rng.Float64)
		wins[o[0]]++
		for _, i := range o[:3] {
			count[i]++
		}
	}
	for i := range p {
		if got := float64(count[i]) / trials; math.Abs(got-exact[i]) > 0.01 {
			t.Errorf("第 %d 隻前三名：模擬 %.4f、計算 %.4f", i, got, exact[i])
		}
		if got := float64(wins[i]) / trials; math.Abs(got-p[i]) > 0.01 {
			t.Errorf("第 %d 隻勝率：模擬 %.4f、計算 %.4f", i, got, p[i])
		}
	}
}

func TestHeatSizes(t *testing.T) {
	c := cfg(t)
	if c.HeatSizes(4) != nil {
		t.Fatal("4 隻應該取消")
	}
	for n := 5; n <= 300; n++ {
		sizes := c.HeatSizes(n)
		sum := 0
		for _, s := range sizes {
			sum += s
			if s < c.HeatMin || s > LaneLimit {
				t.Fatalf("n=%d 分組 %v", n, sizes)
			}
		}
		if sum != n {
			t.Fatalf("n=%d 合計 %d", n, sum)
		}
	}
	if got := c.HeatSizes(16); len(got) != 2 || got[0] != 8 {
		t.Fatalf("16 隻 = %v", got)
	}
}

func TestSettleExample(t *testing.T) {
	c := cfg(t)
	// 設計文件的例子：共 50,000，第 1 名押 10,000（A）、第 2 名押 20,000（B）、第 3 名押 2,000（C）
	bets := []Bet{{1, 10_000}, {2, 20_000}, {3, 2_000}, {4, 18_000}}
	s := c.Settle(bets, map[int]int{1: 1, 2: 2, 3: 3, 4: 4})
	if s.Payouts[0] != 15_875 || s.Payouts[1] != 26_833 || s.Payouts[2] != 2_291 || s.Payouts[3] != 0 {
		t.Fatalf("派彩 %v", s.Payouts)
	}
	checkConserve(t, bets, s)
}

func checkConserve(t *testing.T, bets []Bet, s Settlement) {
	t.Helper()
	var paid int64
	for _, p := range s.Payouts {
		paid += p
	}
	if s.Total+s.FromFund != paid+s.Burned+s.ToFund || s.Burned < 0 || s.ToFund < 0 || s.FromFund < 0 {
		t.Fatalf("金幣不守恆：%+v paid=%d", s, paid)
	}
}

func TestSettleRandomGuarantee(t *testing.T) {
	c := cfg(t)
	rng := rand.New(rand.NewPCG(7, 9))
	for trial := range 3000 {
		n := 5 + rng.IntN(4)
		quota := int64(rng.IntN(200_000))
		totals := make([]int64, n)
		var bets []Bet
		for range rng.IntN(40) {
			lane := 1 + rng.IntN(n)
			want := int64(c.BetMin + rng.IntN(100_000))
			x := c.MaxBet(totals, lane-1, quota, want)
			if x < int64(c.BetMin) {
				continue
			}
			bets = append(bets, Bet{lane, x})
			totals[lane-1] += x
			if !c.Feasible(totals, quota) {
				t.Fatalf("MaxBet 回傳的金額不可行")
			}
		}
		order := rng.Perm(n)
		rankOf := map[int]int{}
		for r, i := range order {
			rankOf[i+1] = r + 1
		}
		s := c.Settle(bets, rankOf)
		checkConserve(t, bets, s)
		if s.FromFund > quota {
			t.Fatalf("trial %d：從基金拿 %d 超過額度 %d", trial, s.FromFund, quota)
		}
		for i, b := range bets {
			if r := rankOf[b.Lane]; r <= 3 && s.Payouts[i] <= b.Amount {
				t.Fatalf("押中第 %d 名卻沒賺：押 %d 拿回 %d", r, b.Amount, s.Payouts[i])
			} else if r > 3 && s.Payouts[i] != 0 {
				t.Fatal("沒押中卻有派彩")
			}
		}
	}
}

func TestSettleNobodyHit(t *testing.T) {
	c := cfg(t)
	bets := []Bet{{4, 1000}, {5, 333}}
	s := c.Settle(bets, map[int]int{1: 1, 2: 2, 3: 3, 4: 4, 5: 5})
	checkConserve(t, bets, s)
	if s.ToFund < 1199 || s.FromFund != 0 {
		t.Fatalf("沒有人押中：%+v", s)
	}
}

func TestMaxBet(t *testing.T) {
	c := cfg(t)
	totals := []int64{0, 0, 0, 0, 0}
	// 只有一隻被押：1.3A ≤ 0.9A + R → A ≤ R ÷ 0.4
	if got := c.MaxBet(totals, 0, 4000, 1_000_000); got != 10_000 {
		t.Fatalf("MaxBet = %d", got)
	}
	if got := c.MaxBet(totals, 0, 0, 1_000_000); got != 0 {
		t.Fatalf("沒有基金時第一筆押注 = %d", got)
	}
	// 各隻平均被押時可以押很多（例子：53,750 ≤ 75,000）
	if !c.Feasible([]int64{20_000, 15_000, 10_000, 3_000, 2_000}, 30_000) {
		t.Fatal("設計文件的例子應該可行")
	}
}

func TestTrainAndCondition(t *testing.T) {
	c := cfg(t)
	if c.TrainFee(0, 1) != 250 || c.TrainFee(0, 4) != 500 || c.TrainFee(0, 5) != 1000 {
		t.Fatalf("訓練費 %d %d %d", c.TrainFee(0, 1), c.TrainFee(0, 4), c.TrainFee(0, 5))
	}
	if c.TrainFee(100, 1) <= c.TrainFee(99, 1) {
		t.Fatal("能力越高訓練費越貴")
	}
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, clock.TaipeiTZ)
	if c.ConditionNow(80, at, at.Add(47*time.Hour)) != 70 || c.ConditionNow(15, at, at.Add(72*time.Hour)) != 0 {
		t.Fatal("狀態下降不對")
	}
	if c.LegacyBonus(10) != 15 {
		t.Fatal("傳承加成上限")
	}
	p := c.RollPotential(func() float64 { return 0.999 }, 15)
	if p.Speed != 115 {
		t.Fatalf("潛力 %v", p)
	}
	for _, name := range []string{"", "   ", "一二三四五六七八九十一二三", "a\nb", "x‮y"} {
		if _, err := ValidName(name); err == nil {
			t.Errorf("名字 %q 應該不合法", name)
		}
	}
	if got, err := ValidName("  疾風 "); err != nil || got != "疾風" {
		t.Fatalf("ValidName = %q %v", got, err)
	}
}

func sampleInput(n int) *ScriptInput {
	in := &ScriptInput{Distance: DistMid, Weather: "rainy", Season: "winter", Rainbow: true, Night: true}
	for i := range n {
		in.Entrants = append(in.Entrants, Entrant{
			Name: strings.Repeat("名", NameMaxRunes), Owner: "某某農場的名字很長很長很長很長", Kind: KindOrder[i%3],
			Style: StyleOrder[i%3], Stats: Stats{40 + i*7, 50 + i*3, 60 - i*4}, Condition: 30 + i*10,
			Gear: map[string]int{GearShoe: 1, GearBell: i % 2, GearVest: 1}, Pet: true, Beehive: i == 1, Scarecrow: true,
		})
		in.WinBP = append(in.WinBP, 10000/n)
		in.Top3BP = append(in.Top3BP, 30000/n)
		in.BetTotals = append(in.BetTotals, int64(i*1000))
	}
	return in
}

func TestScript(t *testing.T) {
	c := cfg(t)
	rng := rand.New(rand.NewPCG(3, 4))
	codes := map[string]int{}
	for trial := range 500 {
		n := 5 + trial%(c.HeatMax-4)
		in := sampleInput(n)
		for i, d := range DistanceOrder {
			if trial%3 == i {
				in.Distance = d
			}
		}
		order := rng.Perm(n)
		s := GenerateScript(in, order, uint64(trial), rng.Float64)
		if len(s.Margins) != n-1 || len(s.Pos) != Ticks+1 {
			t.Fatalf("劇本長度不對")
		}
		if len(s.Events) < 5 || len(s.Events) > 12 {
			t.Errorf("事件數 %d", len(s.Events))
		}
		seen := map[string]bool{}
		for _, ev := range s.Events {
			if EventByCode(ev.Code) == nil || seen[ev.Code] {
				t.Fatalf("事件 %q 不存在或重複", ev.Code)
			}
			seen[ev.Code] = true
			codes[ev.Code]++
		}
		for i := range n {
			for tk := 1; tk <= Ticks; tk++ {
				if s.Pos[tk][i] < s.Pos[tk-1][i] {
					t.Fatalf("位置倒退")
				}
			}
			if s.Pos[Ticks-1][i] >= s.Meters || s.Pos[Ticks][i] != s.Meters {
				t.Fatalf("衝線前就到終點，或衝線時沒到終點")
			}
		}
		h := HeatInfo{MeetID: 12, HeatNo: 1, TickSeconds: 10, PoolTotal: 50_000}
		for f := FrameIntro; f <= FrameJudge; f++ {
			sc := s.Render(h, f)
			if utf8.RuneCountInString(sc.Desc) > 4096 || utf8.RuneCountInString(sc.Title) > 256 || strings.Contains(sc.Desc, "%!") {
				t.Fatalf("畫面 %d 太長或格式錯誤：%s", f, sc.Desc)
			}
			if f >= Ticks && strings.Contains(sc.Desc, "▲") {
				t.Fatal("衝線後不能透露名次")
			}
		}
		res := s.RenderResult(h, ResultInfo{Winners: 3, Paid: 12345, Burned: 678})
		if !strings.Contains(res.Desc, "🥇 "+s.label(order[0])) || strings.Contains(res.Desc, "%!") {
			t.Fatalf("公布畫面不對：%s", res.Desc)
		}
		if res.Image != "podium" || len(res.Podium) != 3 {
			t.Fatalf("頒獎圖要有前三名：%+v", res.Podium)
		}
		for p, spot := range res.Podium {
			if l := s.Lanes[order[p]]; spot.Kind != l.Kind || spot.Owner != l.Owner {
				t.Fatalf("頒獎圖第 %d 名：%+v，應該是 %+v", p+1, spot, l)
			}
		}
		for f := FrameIntro; f <= FrameJudge; f++ {
			if sc := s.Render(h, f); sc.Image != "" || sc.Podium != nil {
				t.Fatal("公布前沒有圖、也不透露前三名")
			}
		}
	}
	if len(codes) < 35 {
		t.Errorf("500 場只出現 %d 種事件", len(codes))
	}
}

func TestEventsTable(t *testing.T) {
	if len(Events) != 54 {
		t.Fatalf("一般事件應該有 54 個（另有衝線與公布 3 個），目前 %d", len(Events))
	}
	for i, e := range Events {
		if e.No != i+1 || e.From > e.To || e.To >= Ticks || e.Code == "" {
			t.Fatalf("事件 %d 設定不對：%+v", i+1, e)
		}
		if e.All == strings.Contains(e.Text, "%[1]s") {
			t.Fatalf("事件 %s：全體事件不能有主角，個別事件一定要有主角", e.Code)
		}
		if e.Other != strings.Contains(e.Text, "%[2]s") {
			t.Fatalf("事件 %s 的另一隻設定與文字不一致", e.Code)
		}
	}
}

func TestStrength(t *testing.T) {
	c := cfg(t)
	e := Entrant{Kind: KindDuck, Style: StyleCloser, Stats: Stats{50, 50, 50}, Condition: 50}
	base := c.Strength(e, DistMid, "cloudy")
	if math.Abs(base-51) > 1e-9 {
		t.Fatalf("基本實力 %v", base)
	}
	if c.Strength(e, DistMid, "rainy") <= base || c.Strength(e, DistLong, "cloudy") <= c.Strength(Entrant{Kind: KindDuck,
		Style: StyleLeader, Stats: e.Stats, Condition: 50}, DistLong, "cloudy") {
		t.Fatal("天氣或跑法加成沒有作用")
	}
	e.Gear = map[string]int{GearShoe: 3}
	if c.Strength(e, DistMid, "cloudy") <= base {
		t.Fatal("裝備沒有作用")
	}
}

// 2026-12-10：原本寫死的數值改成設定，預設值和原本相同；舊快照（沒有新 key）照預設值。
func TestConfigTunables(t *testing.T) {
	old, err := parse(featurecfg.Value{"enabled": 1})
	if err != nil {
		t.Fatal(err)
	}
	if !old.AutoSchedule || old.PotentialMin != 60 || old.PotentialMax != 100 || old.PotentialLimit != 150 ||
		old.TrainGainMin != 1 || old.TrainGainMax != 3 || old.Tickets != [3]int{3, 2, 1} || old.NewCondition != 50 {
		t.Fatalf("舊快照的預設值：%+v", old)
	}
	if old.ConditionFactor(0) != 0.8 || math.Abs(old.ConditionFactor(100)-1.2) > 1e-9 ||
		old.KindBonus(KindDuck, DistMid, "rainy") != 1.1 || old.KindBonus(KindPony, DistMid, "rainy") != 1 {
		t.Fatal("係數和原本相同")
	}
	if f, pct := old.KindTrait(KindPig); f != "長距離 +%d%%" || pct != 5 {
		t.Fatal(f, pct)
	}
	c, err := parse(featurecfg.Value{"auto_schedule": 0, "potential_min": 80, "potential_max": 80, "potential_limit": 90,
		"train_gain_min": 5, "train_gain_max": 5, "duck_rainy_pct": 30})
	if err != nil {
		t.Fatal(err)
	}
	if c.AutoSchedule || c.RollPotential(rand.Float64, 50) != (Stats{90, 90, 90}) || c.TrainGain(rand.Float64) != 5 ||
		c.KindBonus(KindDuck, DistMid, "rainy") != 1.3 {
		t.Fatalf("自訂數值：%+v", c)
	}
	for _, bad := range []featurecfg.Value{
		{"potential_min": 120, "potential_max": 100},
		{"potential_max": 160, "potential_limit": 150},
		{"train_gain_min": 4, "train_gain_max": 3},
		{"auto_schedule": 2},
	} {
		if _, err := ValidateConfig(bad); err == nil {
			t.Errorf("應該不合法：%v", bad)
		}
	}
}

func TestManualTimes(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, clock.TaipeiTZ)
	h := func(n float64) time.Time { return now.Add(time.Duration(n * float64(time.Hour))) }
	ok := ManualTimes{Start: now, EntryClose: h(1), BetClose: h(2), RaceAt: h(2), HeatGapMinutes: 5, TickSeconds: 10}
	if err := ok.Validate(now, PhaseNew); err != nil {
		t.Fatal(err)
	}
	if !ok.End().Equal(h(5)) {
		t.Fatal(ok.End())
	}
	cases := map[string]ManualTimes{
		"開放報名的時間不能早於現在": {Start: h(-1), EntryClose: h(1), BetClose: h(2), RaceAt: h(2), HeatGapMinutes: 5, TickSeconds: 10},
		"報名截止要在開放報名之後":  {Start: h(1), EntryClose: h(1), BetClose: h(2), RaceAt: h(2), HeatGapMinutes: 5, TickSeconds: 10},
		"開跑時間不能早於停止下注":  {Start: now, EntryClose: h(1), BetClose: h(2), RaceAt: h(1.5), HeatGapMinutes: 5, TickSeconds: 10},
		"最多只能排到":        {Start: now, EntryClose: h(1), BetClose: h(2), RaceAt: h(24 * 61), HeatGapMinutes: 5, TickSeconds: 10},
	}
	for want, m := range cases {
		if err := m.Validate(now, PhaseNew); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("想要「%s」，得到 %v", want, err)
		}
	}
	// 下注中：報名截止已經過了沒關係，停止下注要在現在之後
	betting := ManualTimes{Start: h(-10), EntryClose: h(-1), BetClose: h(1), RaceAt: h(1), HeatGapMinutes: 5, TickSeconds: 10}
	if err := betting.Validate(now, PhaseBetting); err != nil {
		t.Fatal(err)
	}
	betting.BetClose = h(-0.5)
	if err := betting.Validate(now, PhaseBetting); err == nil {
		t.Fatal("停止下注已經過了")
	}
	// 自動排程接在管理員排的一期之後：從下一個台灣 00:00 開始
	c := cfg(t)
	if got := c.NextStart(h(3), h(4)); !got.Equal(time.Date(2026, 12, 11, 0, 0, 0, 0, clock.TaipeiTZ)) {
		t.Fatal(got)
	}
}

func TestPrize(t *testing.T) {
	c := cfg(t)
	for _, tc := range []struct{ n, p1, p2, p3 int }{
		{5, 30_000, 20_000, 10_000}, {6, 44_000, 28_000, 14_000}, {8, 72_000, 44_000, 22_000}, {10, 100_000, 60_000, 30_000},
		{11, 114_000, 68_000, 34_000},
	} {
		if c.Prize(1, tc.n) != tc.p1 || c.Prize(2, tc.n) != tc.p2 || c.Prize(3, tc.n) != tc.p3 || c.Prize(4, tc.n) != 0 {
			t.Fatalf("%d 隻：%d %d %d", tc.n, c.Prize(1, tc.n), c.Prize(2, tc.n), c.Prize(3, tc.n))
		}
	}
}
