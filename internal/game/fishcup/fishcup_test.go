package fishcup

import (
	"slices"
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
)

func at(y int, m time.Month, d, h int) time.Time {
	return time.Date(y, m, d, h, 0, 0, 0, clock.TaipeiTZ)
}

func TestWeek(t *testing.T) {
	sat := at(2026, 12, 5, 0) // 2026-12-05 是週六
	for _, c := range []struct {
		now     time.Time
		start   time.Time
		running bool
	}{
		{at(2026, 12, 5, 0), sat, true},
		{at(2026, 12, 6, 23), sat, true},
		{at(2026, 12, 7, 0), sat, false}, // 週一 00:00 結束
		{at(2026, 12, 11, 23), sat, false},
		{at(2026, 12, 12, 1), sat.AddDate(0, 0, 7), true},
	} {
		if got := WeekStart(c.now); !got.Equal(c.start) || Running(c.now) != c.running {
			t.Fatal(c.now, got, Running(c.now))
		}
	}
	if WeekKey(sat) != "2026-12-05" {
		t.Fatal(WeekKey(sat))
	}
	if !NextStart(at(2026, 12, 8, 9)).Equal(at(2026, 12, 12, 0)) || !NextStart(at(2026, 12, 6, 9)).Equal(sat) {
		t.Fatal("NextStart")
	}
	if !LastFinished(at(2026, 12, 8, 9)).Equal(sat) || !LastFinished(at(2026, 12, 6, 9)).Equal(sat.AddDate(0, 0, -7)) {
		t.Fatal("LastFinished")
	}
}

func TestPick(t *testing.T) {
	h := func(v int) *int { return &v }
	list := []Fish{
		{Code: "tilapia", Rarity: "common"},
		{Code: "sea_bass", Rarity: "rare"},
		{Code: "salmon", Rarity: "epic"},                                    // 史詩不算
		{Code: "eel", Rarity: "rare", HourStart: h(18), HourEnd: h(6)},      // 有時段限制
		{Code: "bait_fish", Rarity: "common", RequiredBaits: []string{"x"}}, // 要指定魚餌
		{Code: "pond_smelt", Rarity: "common", Seasons: []string{"winter"}},
	}
	// 2026-12-12（週六）是春季最後一天，週日換成夏季：只有冬季的魚不算；11-21 的週末整個在冬季
	week := at(2026, 12, 12, 0)
	for range 3 {
		if got := Pick(list, week); got != "tilapia" && got != "sea_bass" {
			t.Fatal(got)
		}
	}
	if a, b := Pick(list, week), Pick(slices.Clone(list), week); a != b {
		t.Fatal("同一週要選到同一種魚")
	}
	if Eligible(list[5], week) || !Eligible(list[5], at(2026, 11, 21, 0)) {
		t.Fatal("跨季的週末要兩個季節都有")
	}
	if Pick(list[2:4], week) != "" {
		t.Fatal("沒有符合的魚")
	}
}

// 2027-01-02 那一場起全伺服器一起比（2026-12-27 使用者要求）；12/26 那一場照各伺服器結算。
func TestGlobalFromNextCup(t *testing.T) {
	last := GlobalStart.AddDate(0, 0, -7)
	if Global(last) || !Global(GlobalStart) || !Global(GlobalStart.AddDate(0, 0, 7)) || WeekStart(GlobalStart) != GlobalStart {
		t.Fatal("從 2027-01-02（週六）那一場起")
	}
	if end := last.Add(Duration - time.Second); !Running(end) || Global(WeekStart(end)) || !Global(NextStart(end.Add(time.Hour))) {
		t.Fatal("這一場照舊，下一場才生效")
	}
}

func TestRankAndPrize(t *testing.T) {
	base := at(2026, 12, 5, 10)
	got := Rank([]Entry{{1, 500, base}, {2, 900, base.Add(time.Minute)}, {3, 900, base}, {4, 900, base}})
	if got[0].FarmID != 3 || got[1].FarmID != 4 || got[2].FarmID != 2 || got[3].FarmID != 1 {
		t.Fatal(got)
	}
	c, err := parse(defaults())
	if err != nil {
		t.Fatal(err)
	}
	if c.Prize(1, 3) != 50_000 || c.Prize(3, 3) != 10_000 || c.Prize(4, 10) != 0 || c.Prize(1, 2) != 0 {
		t.Fatal("獎金")
	}
	if c.MaxPayout(10) != 90_000+1_000 || c.MaxPayout(2) != 200 {
		t.Fatal(c.MaxPayout(10))
	}
	if _, err := ValidateConfig(featurecfg.Value{"prize_1": 100, "prize_2": 200}); err == nil {
		t.Fatal("獎金要遞減")
	}
	// 🎫 出航券（2026-12-27 使用者要求）：冠軍傳說海域 ×1（2026-12-28）＋深海 ×2、亞軍外海 ×2、季軍外海 ×1
	want := map[int][]Item{1: {{boat.ItemTicketLegend, 1}, {boat.ItemTicketAbyss, 2}}, 2: {{boat.ItemTicketOffshore, 2}}, 3: {{boat.ItemTicketOffshore, 1}}, 4: nil}
	for rank, w := range want {
		if got := c.Tickets(rank, 3); !slices.Equal(got, w) {
			t.Fatal(rank, got)
		}
		if got := c.Tickets(rank, 2); got != nil {
			t.Fatal("人數不夠不發", rank, got)
		}
	}
	// 加出航券之前存的設定：沒有的欄位用預設值；存成 0 就不發
	old, err := ValidateConfig(featurecfg.Value{"enabled": 1, "prize_1": 5_000, "prize_2": 3_000, "prize_3": 1_000})
	if err != nil || old["abyss_1"] != 2 || old["offshore_2"] != 2 || old["legend_1"] != 1 || old["prize_1"] != 5_000 {
		t.Fatal(old, err)
	}
	old["abyss_1"], old["legend_1"] = 0, 0
	if c, err = parse(old); err != nil || c.Tickets(1, 3) != nil {
		t.Fatal(c.Tickets(1, 3), err)
	}
}

func TestWeekSpotRotation(t *testing.T) {
	sat := func(m, d int) time.Time { return time.Date(2026, time.Month(m), d, 0, 0, 0, 0, clock.TaipeiTZ) }
	if WeekSpot(sat(12, 19)) != fishing.SpotCreek { // 開始輪流前都是小溪
		t.Fatal("before")
	}
	want := []int{fishing.SpotCreek, fishing.SpotCoast, fishing.SpotCreek, fishing.SpotOffshore, fishing.SpotCreek, fishing.SpotCoast}
	for i, w := range want {
		week := RotationStart.AddDate(0, 0, 7*i)
		if got := WeekSpot(week); got != w {
			t.Fatalf("第 %d 週 %d", i, got)
		}
		if WeekSpot(WeekStart(week.Add(30*time.Hour))) != w {
			t.Fatal("週日")
		}
	}
	if SpotMultiplier(fishing.SpotCreek) != 1 || SpotMultiplier(fishing.SpotCoast) != 2 || SpotMultiplier(fishing.SpotOffshore) != 4 {
		t.Fatal("multiplier")
	}
}
