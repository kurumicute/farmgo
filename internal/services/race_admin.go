package services

// 動物競賽的管理功能（2026-12-10 使用者要求：管理網站有專屬分頁，像世界 Boss 一樣自己決定什麼時候比）。
//   - RaceMeets：最近的期別（監控，唯讀）。
//   - CreateRaceMeet：排一期（開放報名、報名截止、停止下注、開跑時間、直播節奏、距離）。
//   - UpdateRaceMeet：改時間（報名中可以改全部；已分組、還沒停止下注時只能改停止下注、開跑與直播節奏）。
//   - CancelRaceMeet：取消（還沒產生劇本前都可以）：退回報名費與下注、裝備次數還原、報名費放進基金的部分收回。
//   - ReplanRaceMeets：自動排程的規則改過後，還沒開放報名的自動期別照新規則重排時間。
//   - SetRaceFund：調整保底基金餘額。
// 鎖的順序和玩家操作相同：race_meets → race_heats → farms（依 ID 由小到大）→ farm_racers → race_fund。

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/game/gameerr"
	racing "farmgm/internal/game/race"
	"farmgm/internal/game/rules"
	"farmgm/internal/repositories/farms"
)

// RaceMeetAdmin 管理網站的一期。
type RaceMeetAdmin struct {
	ID             int64     `json:"id"`
	Status         string    `json:"status"`
	StartsAt       time.Time `json:"starts_at"`
	EntryCloseAt   time.Time `json:"entry_close_at"`
	BetCloseAt     time.Time `json:"bet_close_at"`
	RaceAt         time.Time `json:"race_at"`
	EndsAt         time.Time `json:"ends_at"`
	HeatGapMinutes int       `json:"heat_gap_minutes"`
	TickSeconds    int       `json:"tick_seconds"`
	Distance       string    `json:"distance"` // 空字串 = 報名截止時隨機
	Weather        string    `json:"weather"`
	Entrants       int       `json:"entrants"`
	Heats          int       `json:"heats"`
	Bettors        int       `json:"bettors"`
	BetTotal       int64     `json:"bet_total"`
	Phase          string    `json:"phase"` // 可以修改時是 new／entry／betting，其他是空字串
	Cancelable     bool      `json:"cancelable"`
	CanceledBy     string    `json:"canceled_by"` // 管理員取消時的帳號
	Manual         bool      `json:"manual"`      // 管理員排的或改過時間的（重排不會動）；false = 自動排程排的
	CreatedAt      time.Time `json:"created_at"`
}

// RaceMeetInput 排期或修改時間（時間都是絕對時間）。
type RaceMeetInput struct {
	StartsAt       *time.Time // nil = 現在
	EntryCloseAt   time.Time
	BetCloseAt     time.Time
	RaceAt         time.Time
	HeatGapMinutes int
	TickSeconds    int
	Distance       string // ""、short、mid、long
	Reason         string
}

type raceMeetAdminRow struct {
	meetRow
	Entrants   int    `db:"entrants"`
	Heats      int    `db:"heats"`
	Scripted   bool   `db:"scripted"`
	Bettors    int    `db:"bettors"`
	BetTotal   int64  `db:"bet_total"`
	CanceledBy string `db:"canceled_by"`
	Manual     bool   `db:"manual"`
}

const raceMeetAdminSQL = `SELECT m.id, m.starts_at, m.ends_at, m.entry_close_at, m.bet_close_at, m.race_at, m.heat_gap_seconds,
	m.tick_seconds, m.status, m.distance, m.weather, m.created_at,
	(SELECT count(*)::int FROM race_entries e WHERE e.meet_id = m.id AND e.farm_id IS NOT NULL) AS entrants,
	(SELECT count(*)::int FROM race_heats h WHERE h.meet_id = m.id) AS heats,
	EXISTS (SELECT 1 FROM race_heats h WHERE h.meet_id = m.id AND h.script IS NOT NULL) AS scripted,
	(SELECT count(DISTINCT b.farm_id)::int FROM race_bets b WHERE b.meet_id = m.id) AS bettors,
	(SELECT COALESCE(sum(b.amount), 0)::bigint FROM race_bets b WHERE b.meet_id = m.id) AS bet_total,
	COALESCE((SELECT a.actor FROM admin_actions a WHERE a.action = 'cancel_race_meet' AND a.target_type = 'race_meet'
		AND a.target_id = m.id ORDER BY a.id DESC LIMIT 1), '') AS canceled_by,
	EXISTS (SELECT 1 FROM admin_actions a WHERE a.action IN ('create_race_meet', 'update_race_meet') AND a.target_type = 'race_meet'
		AND a.target_id = m.id) AS manual
	FROM race_meets m`

// racePhase 這一期現在可以怎麼改（"" = 不能改）。
func racePhase(m *meetRow, scripted bool, now time.Time) string {
	switch {
	case m.Status == "entry" && now.Before(m.StartsAt):
		return racing.PhaseNew
	case m.Status == "entry":
		return racing.PhaseEntry
	case m.Status == "betting" && !scripted && now.Before(m.BetCloseAt):
		return racing.PhaseBetting
	}
	return ""
}

func (r raceMeetAdminRow) view(now time.Time) RaceMeetAdmin {
	v := RaceMeetAdmin{ID: r.ID, Status: r.Status, StartsAt: r.StartsAt, EntryCloseAt: r.EntryCloseAt, BetCloseAt: r.BetCloseAt,
		RaceAt: r.RaceAt, EndsAt: r.EndsAt, HeatGapMinutes: r.HeatGapSeconds / 60, TickSeconds: r.TickSeconds,
		Entrants: r.Entrants, Heats: r.Heats, Bettors: r.Bettors, BetTotal: r.BetTotal, CanceledBy: r.CanceledBy, Manual: r.Manual, CreatedAt: r.CreatedAt}
	if r.Distance != nil {
		v.Distance = *r.Distance
	}
	if r.Weather != nil {
		v.Weather = *r.Weather
	}
	v.Phase = racePhase(&r.meetRow, r.Scripted, now)
	v.Cancelable = r.Status == "entry" || (r.Status == "betting" && !r.Scripted)
	return v
}

func raceMeetAdmin(ctx context.Context, t *db.Tx, id int64, now time.Time) (RaceMeetAdmin, error) {
	r, err := db.QueryStruct[raceMeetAdminRow](ctx, t, raceMeetAdminSQL+" WHERE m.id = $1", id)
	if err != nil {
		return RaceMeetAdmin{}, err
	}
	if r == nil {
		return RaceMeetAdmin{}, gameerr.NotFoundf("找不到第 %d 期。", id)
	}
	return r.view(now), nil
}

// RaceMeets 最近的期別（還沒開始與進行中的在前面，其餘依開始時間由新到舊，最多 limit 期）。
func (m *MonitorService) RaceMeets(ctx context.Context, limit int) ([]RaceMeetAdmin, error) {
	now := m.Now()
	return readOnlyValue(ctx, m, func(t *db.Tx) ([]RaceMeetAdmin, error) {
		rows, err := db.QueryStructs[raceMeetAdminRow](ctx, t, raceMeetAdminSQL+`
			ORDER BY (m.status IN ('entry', 'betting', 'racing')) DESC, m.starts_at DESC LIMIT $1`, limit)
		out := make([]RaceMeetAdmin, 0, len(rows))
		for _, r := range rows {
			out = append(out, r.view(now))
		}
		return out, err
	})
}

func validRaceDistance(d string) bool {
	_, ok := racing.Distances[d]
	return d == "" || ok
}

// raceOverlap 檢查 [start, end) 和其他還沒結束的期別有沒有重疊（同一時間只能有一期）。
func raceOverlap(ctx context.Context, t *db.Tx, exclude int64, start, end time.Time) error {
	other, ok, err := db.QueryValue[int64](ctx, t, `SELECT id FROM race_meets WHERE id <> $1
		AND status IN ('entry', 'betting', 'racing') AND starts_at < $3 AND ends_at > $2 ORDER BY starts_at LIMIT 1`,
		exclude, start, end)
	if err != nil {
		return err
	}
	if ok {
		return gameerr.Validationf("和第 %d 期的時間重疊：同一時間只能有一期（可以先修改或取消那一期）。", other)
	}
	return nil
}

func raceManualTimes(in RaceMeetInput, start time.Time) racing.ManualTimes {
	return racing.ManualTimes{Start: start, EntryClose: in.EntryCloseAt, BetClose: in.BetCloseAt, RaceAt: in.RaceAt,
		HeatGapMinutes: in.HeatGapMinutes, TickSeconds: in.TickSeconds}
}

// CreateRaceMeet 排一期。
func (a *AdminService) CreateRaceMeet(ctx context.Context, actor string, in RaceMeetInput) (RaceMeetAdmin, error) {
	reason, err := adminReason(in.Reason)
	if err != nil {
		return RaceMeetAdmin{}, err
	}
	if !validRaceDistance(in.Distance) {
		return RaceMeetAdmin{}, gameerr.Validationf("距離要是隨機、短距離、中距離或長距離。")
	}
	return inTx(ctx, a.GameService, func(t *db.Tx) (RaceMeetAdmin, error) {
		now := a.now()
		start := now
		if in.StartsAt != nil && in.StartsAt.After(now) {
			start = *in.StartsAt
		}
		mt := raceManualTimes(in, start)
		if err := mt.Validate(now, racing.PhaseNew); err != nil {
			return RaceMeetAdmin{}, err
		}
		if err := raceOverlap(ctx, t, 0, mt.Start, mt.End()); err != nil {
			return RaceMeetAdmin{}, err
		}
		id, _, err := db.QueryValue[int64](ctx, t, `INSERT INTO race_meets (starts_at, ends_at, entry_close_at, bet_close_at, race_at,
			heat_gap_seconds, tick_seconds, distance, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''), $9) RETURNING id`,
			mt.Start, mt.End(), mt.EntryClose, mt.BetClose, mt.RaceAt, mt.HeatGapMinutes*60, mt.TickSeconds, in.Distance, now)
		if err != nil {
			return RaceMeetAdmin{}, err
		}
		v, err := raceMeetAdmin(ctx, t, id, now)
		if err != nil {
			return v, err
		}
		if err := a.audit(ctx, t, actor, "create_race_meet", "race_meet", &id, withReason(map[string]any{"after": v}, reason)); err != nil {
			return v, err
		}
		v.Manual = true
		return v, nil
	})
}

// UpdateRaceMeet 修改一期的時間。
func (a *AdminService) UpdateRaceMeet(ctx context.Context, actor string, id int64, in RaceMeetInput) (RaceMeetAdmin, error) {
	reason, err := adminReason(in.Reason)
	if err != nil {
		return RaceMeetAdmin{}, err
	}
	if !validRaceDistance(in.Distance) {
		return RaceMeetAdmin{}, gameerr.Validationf("距離要是隨機、短距離、中距離或長距離。")
	}
	return inTx(ctx, a.GameService, func(t *db.Tx) (RaceMeetAdmin, error) {
		now := a.now()
		m, err := db.QueryStruct[meetRow](ctx, t, "SELECT "+meetCols+" FROM race_meets WHERE id = $1 FOR UPDATE", id)
		if err != nil {
			return RaceMeetAdmin{}, err
		}
		if m == nil {
			return RaceMeetAdmin{}, gameerr.NotFoundf("找不到第 %d 期。", id)
		}
		scripted, _, err := db.QueryValue[bool](ctx, t,
			"SELECT EXISTS (SELECT 1 FROM race_heats WHERE meet_id = $1 AND script IS NOT NULL)", id)
		if err != nil {
			return RaceMeetAdmin{}, err
		}
		phase := racePhase(m, scripted, now)
		if phase == "" {
			return RaceMeetAdmin{}, gameerr.Validationf("第 %d 期已經停止下注或結束，不能再修改時間。", id)
		}
		before, err := raceMeetAdmin(ctx, t, id, now)
		if err != nil {
			return before, err
		}
		start := m.StartsAt
		if phase == racing.PhaseNew {
			start = now
			if in.StartsAt != nil && in.StartsAt.After(now) {
				start = *in.StartsAt
			}
		}
		if phase == racing.PhaseBetting { // 已分組：報名截止與距離已經定了
			in.EntryCloseAt = m.EntryCloseAt
			if m.Distance != nil {
				in.Distance = *m.Distance
			}
		}
		mt := raceManualTimes(in, start)
		if err := mt.Validate(now, phase); err != nil {
			return RaceMeetAdmin{}, err
		}
		if err := raceOverlap(ctx, t, id, mt.Start, mt.End()); err != nil {
			return RaceMeetAdmin{}, err
		}
		if _, err := t.Exec(ctx, `UPDATE race_meets SET starts_at = $2, ends_at = $3, entry_close_at = $4, bet_close_at = $5,
			race_at = $6, heat_gap_seconds = $7, tick_seconds = $8, distance = NULLIF($9, '') WHERE id = $1`,
			id, mt.Start, mt.End(), mt.EntryClose, mt.BetClose, mt.RaceAt, mt.HeatGapMinutes*60, mt.TickSeconds, in.Distance); err != nil {
			return RaceMeetAdmin{}, err
		}
		if phase == racing.PhaseBetting { // 各組的開跑與公布時間跟著改
			tick := time.Duration(mt.TickSeconds) * time.Second
			gap := time.Duration(mt.HeatGapMinutes) * time.Minute
			heats, err := db.QueryValues[int](ctx, t, "SELECT heat_no FROM race_heats WHERE meet_id = $1 ORDER BY heat_no FOR UPDATE", id)
			if err != nil {
				return RaceMeetAdmin{}, err
			}
			for _, no := range heats {
				st := racing.HeatStart(mt.RaceAt, no, gap)
				if _, err := t.Exec(ctx, "UPDATE race_heats SET start_at = $3, reveal_at = $4 WHERE meet_id = $1 AND heat_no = $2",
					id, no, st, racing.RevealAt(st, tick)); err != nil {
					return RaceMeetAdmin{}, err
				}
			}
		}
		after, err := raceMeetAdmin(ctx, t, id, now)
		if err != nil {
			return after, err
		}
		if err := a.audit(ctx, t, actor, "update_race_meet", "race_meet", &id,
			withReason(map[string]any{"before": before, "after": after}, reason)); err != nil {
			return after, err
		}
		after.Manual = true // 改過時間的期別重排時不動
		return after, nil
	})
}

type raceCancelEntry struct {
	RacerID  int64           `db:"racer_id"`
	FarmID   int64           `db:"farm_id"`
	Fee      int             `db:"fee"`
	Snapshot *racing.Entrant `db:"snapshot"`
}

type raceCancelBet struct {
	FarmID int64 `db:"farm_id"`
	Amount int64 `db:"amount"`
}

// CancelRaceMeet 取消一期（還沒產生劇本前）：退回報名費與下注。reason 必填。
func (a *AdminService) CancelRaceMeet(ctx context.Context, actor string, id int64, reason string) (RaceMeetAdmin, error) {
	reason, err := adminReason(reason)
	if err != nil {
		return RaceMeetAdmin{}, err
	}
	if reason == "" {
		return RaceMeetAdmin{}, gameerr.Validationf("請填寫取消原因。")
	}
	c := racing.Current()
	return inTx(ctx, a.GameService, func(t *db.Tx) (RaceMeetAdmin, error) {
		now := a.now()
		m, err := db.QueryStruct[meetRow](ctx, t, "SELECT "+meetCols+" FROM race_meets WHERE id = $1 FOR UPDATE", id)
		if err != nil {
			return RaceMeetAdmin{}, err
		}
		if m == nil {
			return RaceMeetAdmin{}, gameerr.NotFoundf("找不到第 %d 期。", id)
		}
		if _, err := t.Exec(ctx, "SELECT id FROM race_heats WHERE meet_id = $1 ORDER BY id FOR UPDATE", id); err != nil {
			return RaceMeetAdmin{}, err
		}
		scripted, _, err := db.QueryValue[bool](ctx, t,
			"SELECT EXISTS (SELECT 1 FROM race_heats WHERE meet_id = $1 AND script IS NOT NULL)", id)
		if err != nil {
			return RaceMeetAdmin{}, err
		}
		if !(m.Status == "entry" || (m.Status == "betting" && !scripted)) {
			return RaceMeetAdmin{}, gameerr.Validationf("第 %d 期已經停止下注、開跑或結束，不能取消。", id)
		}
		before, err := raceMeetAdmin(ctx, t, id, now)
		if err != nil {
			return before, err
		}
		entries, err := db.QueryStructs[raceCancelEntry](ctx, t,
			"SELECT racer_id, farm_id, fee, snapshot FROM race_entries WHERE meet_id = $1 AND farm_id IS NOT NULL ORDER BY racer_id", id) // NPC 選手沒有報名費可以退
		if err != nil {
			return before, err
		}
		bets, err := db.QueryStructs[raceCancelBet](ctx, t, "SELECT farm_id, amount FROM race_bets WHERE meet_id = $1 ORDER BY id", id)
		if err != nil {
			return before, err
		}
		fee := map[int64]int64{}
		bet := map[int64]int64{}
		fees := int64(0)
		for _, e := range entries {
			fee[e.FarmID] += int64(e.Fee)
			fees += int64(e.Fee)
		}
		for _, b := range bets {
			bet[b.FarmID] += b.Amount
		}
		ids := make([]int64, 0, len(fee)+len(bet))
		for f := range fee {
			ids = append(ids, f)
		}
		for f := range bet {
			ids = append(ids, f)
		}
		slices.Sort(ids)
		refunded := int64(0)
		for _, fid := range slices.Compact(ids) {
			f, err := farms.GetByID(ctx, t, fid, true)
			if err != nil {
				return before, err
			}
			total := fee[fid] + bet[fid]
			if f == nil || total <= 0 {
				continue
			}
			f.Gold += int(total)
			if err := a.saveFarm(ctx, t, f, db.C("gold", f.Gold)); err != nil {
				return before, err
			}
			desc := fmt.Sprintf("第 %d 期動物競賽取消：退回", id)
			if fee[fid] > 0 {
				desc += fmt.Sprintf("報名費 %d", fee[fid])
			}
			if bet[fid] > 0 {
				if fee[fid] > 0 {
					desc += "、"
				}
				desc += fmt.Sprintf("下注 %d", bet[fid])
			}
			if err := a.record(ctx, t, f, rules.EvRaceEntryRefund, truncRunes(desc+fmt.Sprintf("，金幣 +%d", total), 200),
				rec{GoldDelta: int(total), SetContext: true}); err != nil {
				return before, err
			}
			refunded += total
		}
		if m.Status == "betting" {
			// 分組時用掉的裝備次數還原（快照記的是穿之前剩幾場）
			racerIDs := make([]int64, 0, len(entries))
			for _, e := range entries {
				racerIDs = append(racerIDs, e.RacerID)
			}
			racers, err := db.QueryStructs[racerRow](ctx, t, "SELECT * FROM farm_racers WHERE id = ANY($1) ORDER BY id FOR UPDATE", racerIDs)
			if err != nil {
				return before, err
			}
			used := map[int64]map[string]int{}
			for _, e := range entries {
				if e.Snapshot != nil {
					used[e.RacerID] = e.Snapshot.Gear
				}
			}
			for _, r := range racers {
				if len(used[r.ID]) == 0 {
					continue
				}
				gear := map[string]int{}
				for code, left := range r.Gear {
					gear[code] = left
				}
				for code := range used[r.ID] {
					gear[code]++
				}
				raw, err := json.Marshal(gear)
				if err != nil {
					return before, err
				}
				if _, err := t.Exec(ctx, "UPDATE farm_racers SET gear = $2::json WHERE id = $1", r.ID, string(raw)); err != nil {
					return before, err
				}
			}
			// 報名費在分組時有一部分放進保底基金、其餘銷毀；退費後從基金收回那一部分（不足時從 0 算起），銷毀統計扣回
			share := fees * int64(c.EntryFundPct) / 100
			fund, err := lockRaceFund(ctx, t)
			if err != nil {
				return before, err
			}
			take := min(share, fund.Balance)
			if _, err := t.Exec(ctx, `UPDATE race_fund SET balance = balance - $1, burned_total = GREATEST(0, burned_total - $2) WHERE id = 1`,
				take, fees-take); err != nil {
				return before, err
			}
			// 刪除分組（下注紀錄跟著刪除，報名的分組欄位清空）；退費已經寫進交易紀錄
			if _, err := t.Exec(ctx, "DELETE FROM race_heats WHERE meet_id = $1", id); err != nil {
				return before, err
			}
			if _, err := t.Exec(ctx, "DELETE FROM race_entries WHERE meet_id = $1 AND farm_id IS NULL", id); err != nil { // NPC 選手
				return before, err
			}
			if _, err := t.Exec(ctx, `UPDATE race_entries SET lane = NULL, snapshot = NULL, win_bp = NULL, top3_bp = NULL, bet_total = 0
				WHERE meet_id = $1`, id); err != nil {
				return before, err
			}
		}
		// 報名中取消：報名截止改成現在（日報在今天說明取消）
		if _, err := t.Exec(ctx, `UPDATE race_meets SET status = 'canceled',
			entry_close_at = CASE WHEN status = 'entry' AND starts_at < $2 AND entry_close_at > $2 THEN $2 ELSE entry_close_at END
			WHERE id = $1`, id, now); err != nil {
			return before, err
		}
		if err := a.audit(ctx, t, actor, "cancel_race_meet", "race_meet", &id,
			withReason(map[string]any{"before": before, "refunded": refunded}, reason)); err != nil {
			return before, err
		}
		return raceMeetAdmin(ctx, t, id, now)
	})
}

// RaceFundAdmin 保底基金。
type RaceFundAdmin struct {
	Balance     int64 `json:"balance"`
	BurnedTotal int64 `json:"burned_total"`
}

// SetRaceFund 把保底基金設成 balance（不能超過設定的上限）。
func (a *AdminService) SetRaceFund(ctx context.Context, actor string, balance int64, reason string) (RaceFundAdmin, error) {
	reason, err := adminReason(reason)
	if err != nil {
		return RaceFundAdmin{}, err
	}
	c := racing.Current()
	if balance < 0 || balance > int64(c.FundCap) {
		return RaceFundAdmin{}, gameerr.Validationf("保底基金要在 0～%d（設定的上限）之間。", c.FundCap)
	}
	return inTx(ctx, a.GameService, func(t *db.Tx) (RaceFundAdmin, error) {
		f, err := lockRaceFund(ctx, t)
		if err != nil {
			return RaceFundAdmin{}, err
		}
		if _, err := t.Exec(ctx, "UPDATE race_fund SET balance = $1 WHERE id = 1", balance); err != nil {
			return RaceFundAdmin{}, err
		}
		if err := a.audit(ctx, t, actor, "set_race_fund", "race_fund", nil,
			withReason(map[string]any{"before": f.Balance, "after": balance}, reason)); err != nil {
			return RaceFundAdmin{}, err
		}
		return RaceFundAdmin{Balance: balance, BurnedTotal: f.Burned}, nil
	})
}

// ReplanRaceMeets 依目前的自動排程規則，重排還沒開放報名、也沒有被管理員排過或改過的期別（依期數順序接在其他期別之後）。
// 回傳重排了幾期。
func (a *AdminService) ReplanRaceMeets(ctx context.Context, actor, reasonText string) (int, error) {
	reason, err := adminReason(reasonText)
	if err != nil {
		return 0, err
	}
	c := racing.Current()
	return inTx(ctx, a.GameService, func(t *db.Tx) (int, error) {
		now := a.now()
		ids, err := db.QueryValues[int64](ctx, t, `SELECT m.id FROM race_meets m WHERE m.status = 'entry' AND m.starts_at > $1
			AND NOT EXISTS (SELECT 1 FROM admin_actions a WHERE a.action IN ('create_race_meet', 'update_race_meet')
				AND a.target_type = 'race_meet' AND a.target_id = m.id)
			ORDER BY m.id FOR UPDATE`, now)
		if err != nil || len(ids) == 0 {
			return 0, err
		}
		prevEnd, _, err := db.QueryValue[time.Time](ctx, t,
			"SELECT COALESCE(max(ends_at), 'epoch') FROM race_meets WHERE NOT (id = ANY($1))", ids)
		if err != nil {
			return 0, err
		}
		if prevEnd.Unix() <= 0 {
			prevEnd = time.Time{}
		}
		before, err := db.QueryStructs[raceMeetAdminRow](ctx, t, raceMeetAdminSQL+" WHERE m.id = ANY($1) ORDER BY m.id", ids)
		if err != nil {
			return 0, err
		}
		// 開始時間先移到很久以前的暫存值，避免依序更新時撞到 starts_at 的唯一約束
		if _, err := t.Exec(ctx, `UPDATE race_meets SET starts_at = 'epoch'::timestamptz + id * interval '1 second'
			WHERE id = ANY($1)`, ids); err != nil {
			return 0, err
		}
		changes := make([]map[string]any, 0, len(ids))
		for i, id := range ids {
			m := c.NextAuto(prevEnd, now)
			// 只和不重排的期別比（重排的期別依序接在一起，彼此不會重疊）
			other, ok, err := db.QueryValue[int64](ctx, t, `SELECT id FROM race_meets WHERE NOT (id = ANY($1))
				AND status IN ('entry', 'betting', 'racing') AND starts_at < $3 AND ends_at > $2 ORDER BY starts_at LIMIT 1`,
				ids, m.Start, m.End)
			if err != nil {
				return 0, err
			}
			if ok {
				return 0, gameerr.Validationf("第 %d 期照新規則重排後會和第 %d 期的時間重疊：請先修改或取消第 %d 期。", id, other, other)
			}
			if _, err := t.Exec(ctx, `UPDATE race_meets SET starts_at = $2, ends_at = $3, entry_close_at = $4, bet_close_at = $5,
				race_at = $6, heat_gap_seconds = $7, tick_seconds = $8 WHERE id = $1`,
				id, m.Start, m.End, m.EntryClose, m.BetClose, m.RaceAt, int(m.HeatGap/time.Second), int(m.Tick/time.Second)); err != nil {
				return 0, err
			}
			changes = append(changes, map[string]any{"id": id, "before": before[i].view(now), "after_starts_at": m.Start,
				"after_race_at": m.RaceAt})
			prevEnd = m.End
		}
		if err := a.audit(ctx, t, actor, "replan_race_meets", "race_meet", nil,
			withReason(map[string]any{"meets": changes}, reason)); err != nil {
			return 0, err
		}
		return len(ids), nil
	})
}
