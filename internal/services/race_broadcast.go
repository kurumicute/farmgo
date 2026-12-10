package services

// 農場賽跑的官方頻道直播：Bot 每 2 秒呼叫 ClaimRaceFrames，拿到「這一刻該播的畫面」後發文或編輯同一則訊息。
//   - 認領用 FOR UPDATE SKIP LOCKED，並在同一筆交易先記下播到第幾個畫面；新發的訊息先記 "pending:<秒>"，
//     部署時新舊 Bot 短暫同時執行也不會各發一則（pending 超過 PendingTimeout 視為上一個 Bot 已經中斷）。
//   - 劇本只在這裡讀，而且只產生目前時間的那一個畫面；公布畫面要等背景工作結算完（settled_at）才會出現。
//   - 公布後超過 StaleAfter 還沒播完的組別（例如 Bot 停機、頻道之後才設定）直接標記結束，不補發舊的比賽。

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"farmgm/internal/db"
	racing "farmgm/internal/game/race"
)

const (
	racePendingTimeout = time.Minute
	raceStaleAfter     = 15 * time.Minute
	raceClaimLimit     = 5
)

// RaceFrameJob 一個要播出的畫面。Target = "頻道 ID:訊息 ID"（空字串 = 發一則新訊息）。
type RaceFrameJob struct {
	HeatID int64
	Target string
	Frame  int
	Final  bool
	Screen racing.Screen
}

type broadcastHeat struct {
	ID          int64          `db:"id"`
	MeetID      int64          `db:"meet_id"`
	HeatNo      int            `db:"heat_no"`
	StartAt     time.Time      `db:"start_at"`
	RevealAt    time.Time      `db:"reveal_at"`
	PoolTotal   int64          `db:"pool_total"`
	Script      *racing.Script `db:"script"`
	Results     *heatResults   `db:"results"`
	MessageID   *string        `db:"broadcast_message_id"`
	Frame       *int           `db:"broadcast_frame"`
	SettledAt   *time.Time     `db:"settled_at"`
	TickSeconds int            `db:"tick_seconds"`
}

// ClaimRaceFrames 認領現在該播出的畫面（每組最多一個）。
func (s *GameService) ClaimRaceFrames(ctx context.Context) ([]RaceFrameJob, error) {
	return inTx(ctx, s, func(t *db.Tx) ([]RaceFrameJob, error) {
		now := s.now()
		heats, err := db.QueryStructs[broadcastHeat](ctx, t, `SELECT h.id, h.meet_id, h.heat_no, h.start_at, h.reveal_at, h.pool_total,
			h.script, h.results, h.broadcast_message_id, h.broadcast_frame, h.settled_at, m.tick_seconds
			FROM race_heats h JOIN race_meets m ON m.id = h.meet_id
			WHERE h.broadcast_done_at IS NULL AND h.script IS NOT NULL AND h.start_at <= $1
			ORDER BY h.start_at, h.id LIMIT $2 FOR UPDATE OF h SKIP LOCKED`,
			now.Add(racing.IntroSeconds*time.Second), raceClaimLimit)
		if err != nil {
			return nil, err
		}
		var jobs []RaceFrameJob
		for _, h := range heats {
			if now.After(h.RevealAt.Add(raceStaleAfter)) {
				if _, err := t.Exec(ctx, "UPDATE race_heats SET broadcast_done_at = $2 WHERE id = $1", h.ID, now); err != nil {
					return nil, err
				}
				continue
			}
			tick := time.Duration(h.TickSeconds) * time.Second
			frame := racing.FrameAt(h.StartAt, tick, now)
			if frame == racing.FrameNone {
				continue
			}
			if frame == racing.FrameResult && (h.SettledAt == nil || h.Results == nil) {
				frame = racing.FrameJudge // 背景工作還沒結算：先停在判定畫面
			}
			target := ""
			if h.MessageID != nil {
				if at, ok := strings.CutPrefix(*h.MessageID, "pending:"); ok {
					sec, _ := strconv.ParseInt(at, 10, 64)
					if now.Sub(time.Unix(sec, 0)) < racePendingTimeout {
						continue // 另一個 Bot 正在發這一則
					}
				} else {
					target = *h.MessageID
				}
			}
			if target != "" && h.Frame != nil && frame <= *h.Frame {
				continue
			}
			info := racing.HeatInfo{MeetID: h.MeetID, HeatNo: h.HeatNo, TickSeconds: h.TickSeconds, PoolTotal: h.PoolTotal}
			job := RaceFrameJob{HeatID: h.ID, Target: target, Frame: frame, Final: frame == racing.FrameResult}
			if job.Final {
				job.Screen = h.Script.RenderResult(info, racing.ResultInfo{Winners: h.Results.Winners, Paid: h.Results.Paid,
					Burned: h.Results.Burned})
			} else {
				job.Screen = h.Script.Render(info, frame)
			}
			msg := h.MessageID
			if target == "" {
				p := fmt.Sprintf("pending:%d", now.Unix())
				msg = &p
			}
			if _, err := t.Exec(ctx, "UPDATE race_heats SET broadcast_message_id = $2, broadcast_frame = $3 WHERE id = $1",
				h.ID, msg, frame); err != nil {
				return nil, err
			}
			jobs = append(jobs, job)
		}
		return jobs, nil
	})
}

// RaceFrameSent 畫面播出成功：記下訊息（新發的時候）；公布畫面播完後這一組的直播結束。
func (s *GameService) RaceFrameSent(ctx context.Context, job RaceFrameJob, target string) error {
	_, err := inTx(ctx, s, func(t *db.Tx) (bool, error) {
		_, err := t.Exec(ctx, `UPDATE race_heats SET broadcast_message_id = $2,
			broadcast_done_at = CASE WHEN $3 THEN $4::timestamptz ELSE broadcast_done_at END WHERE id = $1`,
			job.HeatID, target, job.Final, s.now())
		return true, err
	})
	return err
}

// RaceFrameFailed 畫面播出失敗：新訊息發不出去或原本的訊息不見了（gone）時，下一輪重新發一則；
// 公布畫面編輯失敗時退回判定畫面，下一輪再試。其他回合的編輯失敗就跳過，等下一回合。
func (s *GameService) RaceFrameFailed(ctx context.Context, job RaceFrameJob, gone bool) error {
	_, err := inTx(ctx, s, func(t *db.Tx) (bool, error) {
		var err error
		switch {
		case job.Target == "" || gone:
			_, err = t.Exec(ctx, "UPDATE race_heats SET broadcast_message_id = NULL, broadcast_frame = NULL WHERE id = $1", job.HeatID)
		case job.Final:
			_, err = t.Exec(ctx, "UPDATE race_heats SET broadcast_frame = $2 WHERE id = $1", job.HeatID, racing.FrameJudge)
		}
		return true, err
	})
	return err
}
