package boat

import (
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
)

// NextTripAt（提醒私訊用）：冷卻結束；當天次數用完時延到隔天 00:00。
func TestNextTripAt(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	if !(State{}).NextTripAt().IsZero() {
		t.Fatal("沒出航過")
	}
	start := time.Date(2026, 12, 21, 10, 0, 0, 0, clock.TaipeiTZ)
	s := State{Level: 3}
	s.Depart(fishing.SpotOffshore, false, start)
	if !s.NextTripAt().Equal(start.Add(4 * time.Hour)) {
		t.Fatal(s.NextTripAt())
	}
	s.TripsToday = Current().TripsPerDay
	if want := time.Date(2026, 12, 22, 0, 0, 0, 0, clock.TaipeiTZ); !s.NextTripAt().Equal(want) {
		t.Fatal("次數用完：隔天", s.NextTripAt())
	}
}

// 幸運浮標已經保證史詩：海鷗指路留到下一竿，不會同一竿一起用掉（2026-12-22）。
func TestFloatKeepsGull(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, clock.TaipeiTZ)
	s := State{LuckyFloat: true, GullNext: true}
	if c := s.Cast(fishing.SpotCoast, now); !c.Float || c.Gull || !s.GullNext {
		t.Fatalf("第 1 竿只用幸運浮標：%+v", c)
	}
	if c := s.Cast(fishing.SpotCoast, now); c.Float || !c.Gull || s.GullNext {
		t.Fatalf("第 2 竿用海鷗指路：%+v", c)
	}
}
