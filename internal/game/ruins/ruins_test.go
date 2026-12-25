package ruins

import (
	"reflect"
	"testing"
	"time"
	"unicode/utf8"

	"farmgm/internal/game/exploration"
)

func TestRulesProgressAndRemaining(t *testing.T) {
	if Completed != 3 || StageInfo(3) != nil {
		t.Fatal("completed")
	}
	if Percent(0, 5, nil) != 0 || Percent(3, 5, nil) != 100 {
		t.Fatal("percent")
	}
	if !reflect.DeepEqual(Remaining(0, 5, map[string]int{"stone": 100}), map[string]int{"stone": 50, "wood": 150}) {
		t.Fatal(Remaining(0, 5, map[string]int{"stone": 100}))
	}
	if Percent(1, 5, nil) != 33 || StageDone(0, 5, map[string]int{"stone": 150}) {
		t.Fatal("percent 1")
	}
	if !StageDone(0, 5, map[string]int{"stone": 150, "wood": 999}) {
		t.Fatal("stage done")
	}
	if utf8.RuneCountInString(Title) > 20 {
		t.Fatal("title")
	}
	for _, st := range Stages {
		for m := range st.Materials {
			if _, ok := exploration.Materials[m]; !ok || m == exploration.FakeCoin {
				t.Fatal(m)
			}
		}
		if len(st.MaterialOrder) != len(st.Materials) {
			t.Fatal("order")
		}
	}
}

func utc(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, time.UTC)
}

func TestGuardianRules(t *testing.T) {
	done := utc(2026, 1, 1, 0, 0) // 台灣週四
	if !WeekStart(done).Equal(Date(2025, 12, 29)) || !FirstGuardianWeek(done).Equal(Date(2026, 1, 5)) {
		t.Fatal(WeekStart(done), FirstGuardianWeek(done))
	}
	if GuardianActive(&done, utc(2026, 1, 4, 15, 59)) { // 台灣週日 23:59
		t.Fatal("active too early")
	}
	if !GuardianActive(&done, utc(2026, 1, 4, 16, 0)) {
		t.Fatal("not active")
	}
	if GuardianActive(nil, utc(2026, 2, 1, 0, 0)) {
		t.Fatal("nil completed")
	}
	got := WeeksToSettle(done, nil, utc(2026, 1, 12, 0, 0))
	if len(got) != 1 || !got[0].Equal(Date(2026, 1, 5)) {
		t.Fatal(got)
	}
	settled := Date(2026, 1, 5)
	got = WeeksToSettle(done, &settled, utc(2026, 1, 19, 0, 0))
	if len(got) != 1 || !got[0].Equal(Date(2026, 1, 12)) {
		t.Fatal(got)
	}
	// 資料庫 DATE 讀回時可能是 UTC 00:00，結果應相同
	settledUTC := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	got = WeeksToSettle(done, &settledUTC, utc(2026, 1, 19, 0, 0))
	if len(got) != 1 || !got[0].Equal(Date(2026, 1, 12)) {
		t.Fatal(got)
	}
	if GuardianHP(1) != 4000 || GuardianHP(10_000) != GuardianHPMax || GuardianHPMax != 40000 {
		t.Fatal("hp")
	}
	if d, ok := MaterialDamage("stone"); !ok || d != 3 {
		t.Fatal("stone")
	}
	if d, ok := MaterialDamage("machine_core"); !ok || d != 80 {
		t.Fatal("machine_core")
	}
	if _, ok := MaterialDamage(exploration.FakeCoin); ok {
		t.Fatal("fake coin")
	}
	if _, ok := MaterialDamage("wheat"); ok {
		t.Fatal("wheat")
	}
	if !WeekEnd(Date(2026, 1, 5)).Equal(Date(2026, 1, 12)) {
		t.Fatal("week end")
	}
}

// 需要的數量依有玩的人數縮放；同稀有度多捐的可以折抵（2026-12-25）。
func TestNeedsScaleAndOffset(t *testing.T) {
	for people, want := range map[int]int{0: 60, 1: 60, 2: 60, 3: 90, 4: 120, 5: 150, 40: 150} {
		if n := Needs(0, people); n["stone"] != want || n["wood"] != want {
			t.Fatal(people, n)
		}
	}
	if n := Needs(2, 2); n["gear"] != 8 || n["crystal"] != 5 || n["ancient_core"] != 2 || n["machine_core"] != 2 { // 無條件進位
		t.Fatal(n)
	}
	if len(Needs(3, 5)) != 0 {
		t.Fatal("修好了就不需要")
	}
	// 正式環境的例子：4 人、木材 150、石塊 75 → 需要各 120，多的 30 個木材抵 15 個石塊
	p := map[string]int{"wood": 150, "stone": 75}
	if f := Filled(0, 4, p); f["wood"] != 120 || f["stone"] != 90 {
		t.Fatal(f)
	}
	if r := Remaining(0, 4, p); !reflect.DeepEqual(r, map[string]int{"stone": 30}) {
		t.Fatal(r)
	}
	if room := OffsetRoom(0, 4, p, "wood"); room != 60 { // 再捐 60 個木材就抵完
		t.Fatal(room)
	}
	p["wood"] += 59
	if StageDone(0, 4, p) {
		t.Fatal("還差 1 個")
	}
	p["wood"]++
	if !StageDone(0, 4, p) || OffsetRoom(0, 4, p, "wood") != 0 {
		t.Fatal(Remaining(0, 4, p))
	}
	// 不同稀有度不能折抵：銅礦、樹脂（普通）抵不了鐵礦（稀有）；齒輪抵不了核心
	if r := Remaining(1, 5, map[string]int{"copper_ore": 999, "resin": 80}); !reflect.DeepEqual(r, map[string]int{"iron_ore": 50}) {
		t.Fatal(r)
	}
	if r := Remaining(2, 5, map[string]int{"gear": 999, "ancient_core": 9}); len(r) != 0 { // 齒輪抵水晶、古木核心抵機械核心
		t.Fatal(r)
	}
	if r := Remaining(2, 5, map[string]int{"gear": 999, "crystal": 12}); r["ancient_core"] != 3 || r["machine_core"] != 3 {
		t.Fatal(r)
	}
	if OffsetRoom(0, 5, nil, "gear") != 0 {
		t.Fatal("不是這個階段的素材")
	}
	// 折抵不會讓進度超過 100，也不會重複計算
	if pct := Percent(0, 5, map[string]int{"wood": 9999}); pct != 33 {
		t.Fatal(pct)
	}
}
