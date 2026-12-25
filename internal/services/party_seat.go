package services

// 🏝️ 在不在船上（Go 版新增，2026-12-25 玩家反映：等出發時面板重置，回來後不知道自己沒上船，開了道具才發現）。
//
//   - 出發時留在岸上的人、招募逾時或船長解散的隊員，隊員資料都留著（active = false、ends_at 是 NULL、left_at 是發生的時間），
//     partyMissedFor 之內在總覽、釣魚中心、出航頁、漁船頁說明「你沒有在船上」和原因。
//   - 再上一艘船、自己出航、或看過說明後還是要用道具，就不再提示（seen_at）。自己按「離開」的不提示。
//   - 留在岸上的人不算隊員：人數、魚艙、結算都用 aboardSQL 排除。

import (
	"context"
	"fmt"
	"time"

	"farmgm/i18n"
	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/gameerr"
)

// partyMissedFor 沒上船的說明保留多久。
const partyMissedFor = 2 * time.Hour

// aboardSQL 隊員資料 m 是不是真的在這艘船上（招募中，或出發時有上船）。
const aboardSQL = "(m.active OR m.ends_at IS NOT NULL)"

// PartySeat 的狀態。
const (
	SeatWaiting   = "waiting"   // 在船上等出發
	SeatSailing   = "sailing"   // 組隊出航中（或回來了，等隊友）
	SeatNotReady  = "not_ready" // 沒上船：出發時還沒按「準備好了」
	SeatUnfit     = "unfit"     // 沒上船：準備好了，但出發時條件不符
	SeatExpired   = "expired"   // 沒上船：招募時間到了
	SeatDisbanded = "disbanded" // 沒上船：船長解散（或船長的人機確認沒過）
)

// PartySeat 這座農場現在在不在船上。
type PartySeat struct {
	State     string
	Spot      int
	IsCaptain bool
	Ready     bool
	At        time.Time // 等出發：幾點解散；出航中：自己幾點回航；沒上船：幾點發生的
}

// Aboard 現在在船上（等出發，或還沒回航）。
func (s *PartySeat) Aboard(now time.Time) bool {
	return s != nil && (s.State == SeatWaiting || s.State == SeatSailing && now.Before(s.At))
}

// Missed 沒有上船。
func (s *PartySeat) Missed() bool {
	return s != nil && s.State != SeatWaiting && s.State != SeatSailing
}

// partySeat 讀出這座農場在不在船上；沒有隊伍、也沒有要說明的事時回傳 nil。
func partySeat(ctx context.Context, t *db.Tx, farmID int64, now time.Time) (*PartySeat, error) {
	type row struct {
		Status    string     `db:"status"`
		Spot      int        `db:"spot"`
		IsCaptain bool       `db:"is_captain"`
		Ready     bool       `db:"ready"`
		Active    bool       `db:"active"`
		EndsAt    *time.Time `db:"ends_at"`
		LeftAt    *time.Time `db:"left_at"`
		ExpiresAt time.Time  `db:"expires_at"`
	}
	r, err := db.QueryStruct[row](ctx, t, `SELECT p.status, p.spot, p.captain_farm_id = m.farm_id AS is_captain, m.ready, m.active, m.ends_at, m.left_at,
			p.expires_at
		FROM fishing_party_members m JOIN fishing_parties p ON p.id = m.party_id
		WHERE m.farm_id = $1 AND (m.active OR (m.ends_at IS NULL AND m.seen_at IS NULL AND m.left_at > $2))
		ORDER BY m.active DESC, m.party_id DESC LIMIT 1`, farmID, now.Add(-partyMissedFor))
	if err != nil || r == nil {
		return nil, err
	}
	s := &PartySeat{Spot: r.Spot, IsCaptain: r.IsCaptain, Ready: r.Ready, At: r.ExpiresAt}
	switch {
	case r.Active && r.Status == partyRecruiting && now.Before(r.ExpiresAt):
		s.State = SeatWaiting
	case r.Active && r.Status == partyRecruiting: // 時間到了，背景還沒解散
		s.State = SeatExpired
	case r.EndsAt != nil:
		s.State, s.At = SeatSailing, *r.EndsAt
		if r.LeftAt != nil { // 提早下船
			s.At = *r.LeftAt
		}
	case r.LeftAt == nil: // 沒有上船時間也沒有離開時間：不會走到這裡
		return nil, nil
	default:
		s.At = *r.LeftAt
		switch {
		case r.Status == partySailing || r.Status == partySettled:
			if s.State = SeatNotReady; r.Ready {
				s.State = SeatUnfit
			}
		case s.At.Before(r.ExpiresAt):
			s.State = SeatDisbanded
		default:
			s.State = SeatExpired
		}
	}
	return s, nil
}

// clearMissed 不用再說明「沒上船」了（農場已鎖定）。
func clearMissed(ctx context.Context, t *db.Tx, farmID int64, now time.Time) error {
	_, err := t.Exec(ctx, `UPDATE fishing_party_members SET seen_at = $2 WHERE farm_id = $1 AND NOT active AND ends_at IS NULL AND seen_at IS NULL`,
		farmID, now)
	return err
}

// missedNote 沒上船的說明（在船上、沒有隊伍時是 ""）。
func missedNote(ctx context.Context, s *PartySeat) string {
	if !s.Missed() {
		return ""
	}
	at := fmt.Sprintf("<t:%d:t>", s.At.Unix())
	switch s.State {
	case SeatNotReady:
		return txf(ctx, "🏝️ **你沒有在船上**：隊伍 %s 出發時你還沒按「準備好了」，留在岸上（沒有扣出航費）", at)
	case SeatUnfit:
		return txf(ctx, "🏝️ **你沒有在船上**：隊伍 %s 出發時你的魚餌、金幣或今天的次數不夠，留在岸上（沒有扣出航費）", at)
	case SeatDisbanded:
		return txf(ctx, "🏝️ **你沒有在船上**：船長 %s 解散了隊伍（沒有扣出航費）", at)
	}
	return txf(ctx, "🏝️ **你沒有在船上**：招募時間到了還沒出發，隊伍 %s 解散了（沒有扣出航費）", at)
}

// PartyStatus 面板重新開啟時用：在不在船上，以及沒上船的說明。
func (f *FishingService) PartyStatus(ctx context.Context, playerID int64) (*PartySeat, string, error) {
	type out struct {
		seat *PartySeat
		note string
	}
	v, err := inTx(ctx, f.GameService, func(t *db.Tx) (out, error) {
		farm, err := f.farmOf(ctx, t, playerID)
		if err != nil {
			return out{}, err
		}
		s, err := partySeat(ctx, t, farm.ID, f.now())
		return out{s, missedNote(ctx, s)}, err
	})
	return v.seat, v.note, err
}

// boatItemAsk 用船上道具前先確認：不在船上、或現在出發會被留在岸上時回傳要問的話；可以直接用時是 ""（農場已鎖定）。
func boatItemAsk(ctx context.Context, t *db.Tx, farm *models.Farm, st boat.State, s *PartySeat, now time.Time) (string, error) {
	switch {
	case s.Missed() && !st.OnTrip(now):
		return missedNote(ctx, s) + "\n" + txt(ctx, "⚠️ 道具還沒用掉。現在用只對海岸有效，還是要用就按「還是要用」。"), nil
	case s == nil || s.State != SeatWaiting || s.IsCaptain:
		return "", nil
	case !s.Ready:
		return txt(ctx, "⚠️ 道具還沒用掉：你還沒按「準備好了」，船長出發時你會留在岸上。先去準備，還是要用就按「還是要用」。"), nil
	}
	why, err := crewBlocked(ctx, t, farm, st, s.Spot, now)
	if err != nil || why == "" {
		return "", err
	}
	return txf(ctx, "⚠️ 道具還沒用掉：現在出發你會留在岸上，因為%s", why), nil
}

// crewBlocked 船員現在上不了船的原因（可以上船時是 ""）。
func crewBlocked(ctx context.Context, t *db.Tx, farm *models.Farm, st boat.State, spot int, now time.Time) (string, error) {
	err := crewCheck(ctx, t, farm, st, spot, now, false)
	if ge, known := gameerr.As(err); known {
		return ge.Localized(i18n.LangOf(ctx)), nil
	}
	return "", err
}
