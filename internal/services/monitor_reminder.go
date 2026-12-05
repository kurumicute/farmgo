package services

// 監控：提醒私訊統計（Go 版新增，2026-12-04）。一次聚合 farm_reminders，給監控網站「新功能設定」的提醒卡顯示。

import (
	"context"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/game/reminder"
)

// ReminderStats 提醒私訊目前的狀態。
type ReminderStats struct {
	Total      int       `json:"total"`      // 曾經開啟過的玩家
	Enabled    int       `json:"enabled"`    // 開啟中
	Paused     int       `json:"paused"`     // 開啟中、但玩家按了暫停
	DMClosed   int       `json:"dm_closed"`  // 對方關閉私訊而自動關閉
	DMFailed   int       `json:"dm_failed"`  // 連續送信失敗太多次而自動關閉
	Failing    int       `json:"failing"`    // 開啟中、最近送信失敗（等待重試）
	Due        int       `json:"due"`        // 開啟中、已經到了檢查時間還沒處理（持續很多表示 Bot 跟不上）
	SentToday  int       `json:"sent_today"` // 今天（台灣日期）送出的私訊則數
	SentWeek   int       `json:"sent_week"`  // 最近 7 天有收到私訊的玩家
	ServerTime time.Time `json:"server_time"`
}

// ReminderStats 提醒私訊統計（唯讀）。
func (m *MonitorService) ReminderStats(ctx context.Context) (*ReminderStats, error) {
	now := m.Now()
	return readOnlyValue(ctx, m, func(t *db.Tx) (*ReminderStats, error) {
		s := &ReminderStats{ServerTime: now}
		err := t.QueryRow(ctx, `SELECT count(*),
				count(*) FILTER (WHERE enabled),
				count(*) FILTER (WHERE enabled AND paused_until > $1),
				count(*) FILTER (WHERE NOT enabled AND disabled_reason = 'dm_closed'),
				count(*) FILTER (WHERE NOT enabled AND disabled_reason = 'dm_failed'),
				count(*) FILTER (WHERE enabled AND fail_count > 0),
				count(*) FILTER (WHERE enabled AND next_check_at <= $1),
				coalesce(sum(dm_count) FILTER (WHERE dm_day = $2::date), 0),
				count(*) FILTER (WHERE last_dm_at > $3)
			FROM farm_reminders`, now, reminder.Day(now), now.Add(-7*24*time.Hour)).
			Scan(&s.Total, &s.Enabled, &s.Paused, &s.DMClosed, &s.DMFailed, &s.Failing, &s.Due, &s.SentToday, &s.SentWeek)
		return s, err
	})
}
