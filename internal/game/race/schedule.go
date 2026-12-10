package race

import (
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/gameerr"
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
// 上一期是管理員排的（結束時間不是台灣 00:00）時，從結束後的下一個台灣 00:00 開始（2026-12-10）。
func (c *Config) NextStart(prevEnd, now time.Time) time.Time {
	if prevEnd.IsZero() {
		return TaipeiMidnight(now)
	}
	cycle := time.Duration(c.CycleDays) * 24 * time.Hour
	start := prevEnd
	if mid := TaipeiMidnight(start); !mid.Equal(start) {
		start = mid.AddDate(0, 0, 1)
	}
	if behind := now.Sub(start); behind >= cycle {
		start = start.Add(behind / cycle * cycle)
	}
	return start
}

// TaipeiMidnight t 當天的台灣時間 00:00。
func TaipeiMidnight(t time.Time) time.Time {
	local := t.In(clock.TaipeiTZ)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, clock.TaipeiTZ)
}

// ---------- 管理員排的期別（2026-12-10 使用者要求：像世界 Boss 一樣自己決定什麼時候比）----------

// 管理員排期的限制。
const (
	ManualMinBetWindow = 10 * time.Minute    // 報名截止到停止下注至少多久
	ManualMaxAhead     = 60 * 24 * time.Hour // 最多排到多久以後
	ManualEndAfterRace = 3 * time.Hour       // 開跑後多久算這一期結束（只影響自動排程什麼時候接下一期）
)

// ManualTimes 管理員指定的時間點（皆為絕對時間）。
type ManualTimes struct {
	Start, EntryClose, BetClose, RaceAt time.Time
	HeatGapMinutes, TickSeconds         int
}

// 管理員修改一期時，這一期所在的階段。
const (
	PhaseNew     = "new"     // 新排的，或還沒開放報名：全部時間都可以改
	PhaseEntry   = "entry"   // 報名中：開放報名的時間不能改
	PhaseBetting = "betting" // 已分組、還沒停止下注：只能改停止下注、開跑時間與直播節奏
)

// Validate 檢查管理員排的時間；now 是現在時間。
func (m ManualTimes) Validate(now time.Time, phase string) error {
	switch {
	case phase == PhaseNew && m.Start.Before(now.Add(-time.Minute)):
		return gameerr.Validationf("開放報名的時間不能早於現在。")
	case !m.EntryClose.After(m.Start):
		return gameerr.Validationf("報名截止要在開放報名之後。")
	case phase != PhaseBetting && !m.EntryClose.After(now):
		return gameerr.Validationf("報名截止要在現在之後。")
	case phase == PhaseBetting && !m.BetClose.After(now):
		return gameerr.Validationf("停止下注要在現在之後。")
	case m.BetClose.Sub(m.EntryClose) < ManualMinBetWindow:
		return gameerr.Validationf("停止下注要在報名截止至少 %d 分鐘之後（讓大家有時間下注）。", int(ManualMinBetWindow/time.Minute))
	case m.RaceAt.Before(m.BetClose):
		return gameerr.Validationf("開跑時間不能早於停止下注。")
	case m.RaceAt.Sub(now) > ManualMaxAhead:
		return gameerr.Validationf("最多只能排到 %d 天以後。", int(ManualMaxAhead/(24*time.Hour)))
	case m.HeatGapMinutes < 3 || m.HeatGapMinutes > 60:
		return gameerr.Validationf("各組間隔要在 3～60 分鐘之間。")
	case m.TickSeconds < 5 || m.TickSeconds > 30:
		return gameerr.Validationf("直播每回合秒數要在 5～30 之間。")
	case m.HeatGapMinutes*60 < IntroSeconds+RevealTicks*m.TickSeconds+30:
		return gameerr.Validationf("各組間隔太短：每組直播需要約 %d 秒（入場 %d 秒＋%d 回合 × %d 秒），間隔至少要再多 30 秒。",
			IntroSeconds+RevealTicks*m.TickSeconds, IntroSeconds, RevealTicks, m.TickSeconds)
	}
	return nil
}

// End 這一期的結束時間：開跑後 ManualEndAfterRace。
func (m ManualTimes) End() time.Time { return m.RaceAt.Add(ManualEndAfterRace) }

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

// NextAuto 自動排程接在 prevEnd 之後的下一期（2026-12-10：可以預先排好幾期）。
// 算出來的這一期已經來不及報名（設定改過或停機太久）時，改排再下一期。
func (c *Config) NextAuto(prevEnd, now time.Time) MeetTimes {
	start := c.NextStart(prevEnd, now)
	m := c.Times(start)
	for !now.Before(m.EntryClose) {
		start = start.Add(time.Duration(c.CycleDays) * 24 * time.Hour)
		m = c.Times(start)
	}
	return m
}
