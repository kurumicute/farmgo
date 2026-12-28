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

// 幸運浮標那一竿不會用掉魚群經過；大漁汛用 KeepSchool 把次數還回去，集魚燈的加成照算（2026-12-28）。
func TestSchoolKept(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, clock.TaipeiTZ)
	s := State{LuckyFloat: true, SchoolLeft: 2, LampUntil: now.Add(time.Hour)}
	if c := s.Cast(fishing.SpotCoast, now); !c.Float || c.School || c.RareBP != 0 || s.SchoolLeft != 2 {
		t.Fatalf("第 1 竿只用幸運浮標：%+v 剩 %d", c, s.SchoolLeft)
	}
	c := s.Cast(fishing.SpotCoast, now)
	if !c.School || c.RareBP != Current().Events.SchoolRareBP || s.SchoolLeft != 1 {
		t.Fatalf("第 2 竿用魚群經過：%+v 剩 %d", c, s.SchoolLeft)
	}
	s.KeepSchool(&c)
	if c.School || c.RareBP != 0 || c.EpicBP != Current().LampEpicBP || s.SchoolLeft != 2 {
		t.Fatalf("留到之後：%+v 剩 %d", c, s.SchoolLeft)
	}
	if s.KeepSchool(&c); s.SchoolLeft != 2 {
		t.Fatal("沒有用到時不能多還", s.SchoolLeft)
	}
}

// 海豚帶路期間誘魚粉照常有效，但不扣次數（2026-12-28）。
func TestDolphinKeepsPowder(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, clock.TaipeiTZ)
	s := State{PowderLeft: 3, DolphinLeft: 1}
	if c := s.Cast(fishing.SpotCoast, now); !c.Powder || !c.Dolphin || c.BitePct != Current().PowderPct+Current().Events.DolphinPct || s.PowderLeft != 3 || s.DolphinLeft != 0 {
		t.Fatalf("第 1 竿：%+v %+v", c, s)
	}
	if c := s.Cast(fishing.SpotCoast, now); !c.Powder || c.Dolphin || s.PowderLeft != 2 {
		t.Fatalf("第 2 竿：%+v %+v", c, s)
	}
}
