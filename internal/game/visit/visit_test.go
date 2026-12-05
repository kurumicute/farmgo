package visit

import (
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/featurecfg"
)

func TestCanLike(t *testing.T) {
	c, err := parse(defaults())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, clock.TaipeiTZ)
	for _, x := range []struct {
		level int
		age   time.Duration
		want  string
	}{
		{5, 72 * time.Hour, ""},
		{4, 72 * time.Hour, "level"},
		{5, 71 * time.Hour, "days"},
	} {
		if got := c.CanLike(x.level, now.Add(-x.age), now); got != x.want {
			t.Fatal(x, got)
		}
	}
	c.Enabled = false
	if c.CanLike(10, now.AddDate(-1, 0, 0), now) != "disabled" {
		t.Fatal("關閉")
	}
}

func TestDayAndWeek(t *testing.T) {
	late := time.Date(2026, 12, 6, 16, 30, 0, 0, time.UTC) // 台灣 12-07（週一）00:30
	if Day(late) != "2026-12-07" {
		t.Fatal(Day(late))
	}
	if !WeekStart(late).Equal(time.Date(2026, 12, 7, 0, 0, 0, 0, clock.TaipeiTZ)) {
		t.Fatal(WeekStart(late))
	}
	if !ValidKind("pretty") || ValidKind("hate") {
		t.Fatal("ValidKind")
	}
	if _, err := ValidateConfig(featurecfg.Value{"likes_per_day": 0}); err == nil {
		t.Fatal("每天至少 1 次")
	}
}
