package race

import (
	"time"

	"farmgm/internal/clock"
)

// MeetTimes 一期的各個時間點（建立時依當時的設定算好存進資料庫，之後改設定只影響下一期）。
type MeetTimes struct {
	Start, EntryClose, BetClose, RaceAt, End time.Time
	HeatGap, Tick                            time.Duration
}

// Times start 開始的這一期的時間點。
func (c *Config) Times(start time.Time) MeetTimes {
	day := 24 * time.Hour
	raceAt := start.Add(time.Duration(c.CycleDays-1)*day + time.Duration(c.RaceHour)*time.Hour)
	return MeetTimes{
		Start:      start,
		EntryClose: start.Add(time.Duration(c.EntryCloseHours) * time.Hour),
		BetClose:   raceAt.Add(-time.Duration(c.BetCloseMinutes) * time.Minute),
		RaceAt:     raceAt,
		End:        start.Add(time.Duration(c.CycleDays) * day),
		HeatGap:    time.Duration(c.HeatGapMinutes) * time.Minute,
		Tick:       time.Duration(c.TickSeconds) * time.Second,
	}
}

// NextStart 上一期在 prevEnd 結束後，下一期的開始時間：接著上一期；如果中間停辦了好幾期，跳到 now 所在的那一期。
// 沒有上一期（prevEnd 是零值）時，從 now 當天的台灣時間 00:00 開始。
func (c *Config) NextStart(prevEnd, now time.Time) time.Time {
	if prevEnd.IsZero() {
		local := now.In(clock.TaipeiTZ)
		return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, clock.TaipeiTZ)
	}
	cycle := time.Duration(c.CycleDays) * 24 * time.Hour
	start := prevEnd
	if behind := now.Sub(start); behind >= cycle {
		start = start.Add(behind / cycle * cycle)
	}
	return start
}

// HeatStart 第 heat 組（1 起算）出閘的時間。
func HeatStart(raceAt time.Time, heat int, gap time.Duration) time.Time {
	return raceAt.Add(time.Duration(heat-1) * gap)
}

// RevealAt 出閘後經過衝線、判定，公布名次的時間。
func RevealAt(start time.Time, tick time.Duration) time.Time { return start.Add(RevealTicks * tick) }

// Frame 直播的畫面：FrameIntro 入場、0～Ticks 回合（0 = 出閘、Ticks = 衝線）、FrameJudge 判定、FrameResult 公布。
const (
	FrameNone   = -2 // 還不到入場時間
	FrameIntro  = -1
	FrameJudge  = Ticks + 1
	FrameResult = Ticks + 2
)

// FrameAt now 這一刻應該顯示的直播畫面。
func FrameAt(start time.Time, tick time.Duration, now time.Time) int {
	if now.Before(start.Add(-IntroSeconds * time.Second)) {
		return FrameNone
	}
	if now.Before(start) {
		return FrameIntro
	}
	return min(int(now.Sub(start)/tick), FrameResult)
}
