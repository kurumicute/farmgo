package services

// 監控：動物競賽（Go 版新增，2026-12-10）。給監控網站「動物競賽」分頁顯示目前這一期的狀態。
// 不讀劇本、不回傳名次以外的公布前資訊：直播中的組別只顯示「直播中」，公布後才有派彩與銷毀的數字。
// 不回傳玩家或選手名稱。

import (
	"context"
	"time"

	"farmgm/internal/db"
	racing "farmgm/internal/game/race"
)

// RaceHeatStats 一組的狀態。
type RaceHeatStats struct {
	HeatNo    int       `json:"heat_no"`
	Entrants  int       `json:"entrants"`
	Pool      int64     `json:"pool"`
	FundQuota int64     `json:"fund_quota"`
	StartAt   time.Time `json:"start_at"`
	RevealAt  time.Time `json:"reveal_at"`
	Phase     string    `json:"phase"` // waiting（等待開跑）、live（直播中）、judging（等待結算）、settled（已公布）
	Broadcast string    `json:"broadcast"`
	Winners   int       `json:"winners"`
	Paid      int64     `json:"paid"`
	Burned    int64     `json:"burned"`
	FromFund  int64     `json:"from_fund"`
	ToFund    int64     `json:"to_fund"`
}

// RaceStats 動物競賽目前的狀態。
type RaceStats struct {
	MeetID       int64           `json:"meet_id"`
	Status       string          `json:"status"`
	StartsAt     *time.Time      `json:"starts_at"`
	EntryCloseAt *time.Time      `json:"entry_close_at"`
	BetCloseAt   *time.Time      `json:"bet_close_at"`
	RaceAt       *time.Time      `json:"race_at"`
	Distance     string          `json:"distance"`
	Weather      string          `json:"weather"`
	Entrants     int             `json:"entrants"`
	Bettors      int             `json:"bettors"`
	Heats        []RaceHeatStats `json:"heats"`
	Fund         int64           `json:"fund"`
	BurnedTotal  int64           `json:"burned_total"`
	Racers       int             `json:"racers"` // 現役選手
	Channel      bool            `json:"broadcast_channel_set"`
	Enabled      bool            `json:"enabled"`       // 2026-12-10：專屬分頁顯示
	AutoSchedule bool            `json:"auto_schedule"` //
	ServerTime   time.Time       `json:"server_time"`
}

type raceHeatStatRow struct {
	HeatNo    int          `db:"heat_no"`
	Entrants  int          `db:"entrants"`
	Pool      int64        `db:"pool_total"`
	FundQuota int64        `db:"fund_quota"`
	StartAt   time.Time    `db:"start_at"`
	RevealAt  time.Time    `db:"reveal_at"`
	Message   bool         `db:"has_message"`
	Done      bool         `db:"done"`
	Settled   bool         `db:"settled"`
	Results   *heatResults `db:"results"`
}

// RaceStats 動物競賽統計（唯讀）。
func (m *MonitorService) RaceStats(ctx context.Context) (*RaceStats, error) {
	now := m.Now()
	return readOnlyValue(ctx, m, func(t *db.Tx) (*RaceStats, error) {
		c := racing.Current()
		s := &RaceStats{ServerTime: now, Channel: c.BroadcastChannelID != "", Enabled: c.Enabled, AutoSchedule: c.AutoSchedule}
		if err := t.QueryRow(ctx, "SELECT balance, burned_total FROM race_fund WHERE id = 1").Scan(&s.Fund, &s.BurnedTotal); err != nil {
			return nil, err
		}
		if err := t.QueryRow(ctx, "SELECT count(*)::int FROM farm_racers WHERE retired_at IS NULL AND farm_id IS NOT NULL").Scan(&s.Racers); err != nil {
			return nil, err
		}
		mt, err := db.QueryStruct[meetRow](ctx, t, "SELECT "+meetCols+" FROM race_meets WHERE starts_at <= $1 ORDER BY starts_at DESC LIMIT 1", now)
		if err != nil || mt == nil {
			return s, err
		}
		s.MeetID, s.Status = mt.ID, mt.Status
		s.StartsAt, s.EntryCloseAt, s.BetCloseAt, s.RaceAt = &mt.StartsAt, &mt.EntryCloseAt, &mt.BetCloseAt, &mt.RaceAt
		if mt.Distance != nil {
			s.Distance = *mt.Distance
		}
		if mt.Weather != nil {
			s.Weather = *mt.Weather
		}
		if err := t.QueryRow(ctx, `SELECT (SELECT count(*)::int FROM race_entries WHERE meet_id = $1),
			(SELECT count(DISTINCT farm_id)::int FROM race_bets WHERE meet_id = $1)`, mt.ID).Scan(&s.Entrants, &s.Bettors); err != nil {
			return nil, err
		}
		rows, err := db.QueryStructs[raceHeatStatRow](ctx, t, `SELECT h.heat_no,
			(SELECT count(*)::int FROM race_entries e WHERE e.heat_id = h.id) AS entrants,
			h.pool_total, h.fund_quota, h.start_at, h.reveal_at,
			(h.broadcast_message_id IS NOT NULL AND h.broadcast_message_id NOT LIKE 'pending:%') AS has_message,
			h.broadcast_done_at IS NOT NULL AS done, h.settled_at IS NOT NULL AS settled,
			CASE WHEN h.settled_at IS NOT NULL THEN h.results END AS results
			FROM race_heats h WHERE h.meet_id = $1 ORDER BY h.heat_no`, mt.ID)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			h := RaceHeatStats{HeatNo: r.HeatNo, Entrants: r.Entrants, Pool: r.Pool, FundQuota: r.FundQuota,
				StartAt: r.StartAt, RevealAt: r.RevealAt}
			switch {
			case r.Settled:
				h.Phase = "settled"
			case now.Before(r.StartAt.Add(-racing.IntroSeconds * time.Second)):
				h.Phase = "waiting"
			case now.Before(r.RevealAt):
				h.Phase = "live"
			default:
				h.Phase = "judging"
			}
			switch {
			case !s.Channel:
				h.Broadcast = "no_channel"
			case r.Done:
				h.Broadcast = "done"
			case r.Message:
				h.Broadcast = "posted"
			default:
				h.Broadcast = "not_posted"
			}
			if r.Results != nil {
				h.Winners, h.Paid, h.Burned, h.FromFund, h.ToFund = r.Results.Winners, r.Results.Paid, r.Results.Burned,
					r.Results.FromFund, r.Results.ToFund
			}
			s.Heats = append(s.Heats, h)
		}
		return s, nil
	})
}
