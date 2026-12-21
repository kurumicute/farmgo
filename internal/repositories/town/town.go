// Package town 群組小鎮的資料存取（Go 版新增，2026-11-29，Migration 0050）：建築（town_buildings）、捐款（town_donations）、
// 每週自動捐款（town_autopay）、建築收益（town_gains）、建設點（farm_town_points）、繁榮榜（town_prosperity_weeks）、
// 動態（town_logs），以及所有建築共用的維護基金（town_funds，Migration 0059；town_buildings.upkeep_fund 不再使用）。
//
// 日期參數（week）是台灣日期（台灣 00:00 的 time.Time）；讀回的 DATE 也轉成台灣日期。
package town

import (
	"context"
	"time"

	"farmgm/internal/db"
	townrules "farmgm/internal/game/town"
)

const buildingCols = "group_id, code, level, active_until, stall_from, upgrade_progress, upgrade_target, " +
	"target_until, base_sales, base_week, paused_at"

type buildingRow struct {
	GroupID         int64      `db:"group_id"`
	Code            string     `db:"code"`
	Level           int        `db:"level"`
	ActiveUntil     *time.Time `db:"active_until"`
	StallFrom       *time.Time `db:"stall_from"`
	UpgradeProgress int        `db:"upgrade_progress"`
	UpgradeTarget   *int       `db:"upgrade_target"`
	TargetUntil     *time.Time `db:"target_until"`
	BaseSales       int        `db:"base_sales"`
	BaseWeek        *time.Time `db:"base_week"`
	PausedAt        *time.Time `db:"paused_at"`
}

func (r buildingRow) building() *townrules.Building {
	b := &townrules.Building{GroupID: r.GroupID, Code: r.Code, Level: r.Level, ActiveUntil: r.ActiveUntil, StallFrom: r.StallFrom,
		Progress: r.UpgradeProgress, TargetUntil: r.TargetUntil, BaseSales: r.BaseSales,
		BaseWeek: db.TaipeiDatePtr(r.BaseWeek), PausedAt: r.PausedAt}
	if r.UpgradeTarget != nil {
		b.Target = *r.UpgradeTarget
	}
	return b
}

// List 群組所有已建立的建築列（依代碼）；forUpdate 時鎖定。
func List(ctx context.Context, t *db.Tx, groupID int64, forUpdate bool) (map[string]*townrules.Building, error) {
	sql := "SELECT " + buildingCols + " FROM town_buildings WHERE group_id = $1 ORDER BY code"
	if forUpdate {
		sql += " FOR UPDATE"
	}
	rows, err := db.QueryStructs[buildingRow](ctx, t, sql, groupID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*townrules.Building, len(rows))
	for _, r := range rows {
		out[r.Code] = r.building()
	}
	return out, nil
}

// Lock 取得並鎖定一棟建築（沒有時先建立 Lv.0 的列；並行建立只會成功一筆）。
func Lock(ctx context.Context, t *db.Tx, groupID int64, code string, now time.Time) (*townrules.Building, error) {
	if _, err := t.Exec(ctx, `INSERT INTO town_buildings (group_id, code, updated_at) VALUES ($1, $2, $3)
		ON CONFLICT (group_id, code) DO NOTHING`, groupID, code, now); err != nil {
		return nil, err
	}
	r, err := db.QueryStruct[buildingRow](ctx, t, "SELECT "+buildingCols+" FROM town_buildings WHERE group_id = $1 AND code = $2 FOR UPDATE",
		groupID, code)
	if err != nil || r == nil {
		return nil, err
	}
	return r.building(), nil
}

func dateParam(d *time.Time) *time.Time {
	if d == nil {
		return nil
	}
	v := db.DateParam(*d)
	return &v
}

// Save 寫回建築的可變欄位。
func Save(ctx context.Context, t *db.Tx, b *townrules.Building, now time.Time) error {
	var target *int
	if b.Target > 0 {
		target = &b.Target
	}
	_, err := t.Exec(ctx, `UPDATE town_buildings SET level = $3, active_until = $4, stall_from = $5,
		upgrade_progress = $6, upgrade_target = $7, target_until = $8, base_sales = $9, base_week = $10, updated_at = $11,
		paused_at = $12
		WHERE group_id = $1 AND code = $2`, b.GroupID, b.Code, b.Level, b.ActiveUntil, b.StallFrom, b.Progress,
		target, b.TargetUntil, b.BaseSales, dateParam(b.BaseWeek), now, b.PausedAt)
	return err
}

// ---------- 投票暫停（2026-12-19，Migration 0061） ----------

// Vote 一張還有效的票。
type Vote struct {
	Code     string    `db:"code"`
	PlayerID int64     `db:"player_id"`
	Name     string    `db:"name"`
	Action   string    `db:"action"`
	At       time.Time `db:"created_at"`
}

// Votes 群組裡 since 之後投的票（依建築、時間排序）。投票人的主群組換掉之後，票就不算。
func Votes(ctx context.Context, t *db.Tx, groupID int64, since time.Time) ([]Vote, error) {
	return db.QueryStructs[Vote](ctx, t, `SELECT v.code, v.player_id, coalesce(f.name, p.display_name) AS name, v.action, v.created_at
		FROM town_votes v JOIN players p ON p.id = v.player_id JOIN farms f ON f.player_id = v.player_id
		WHERE v.group_id = $1 AND v.created_at > $2 AND f.home_group_id = $1
		ORDER BY v.code, v.created_at, v.player_id`, groupID, since)
}

// SetVote 投票（同一棟建築每人一票，重投會覆蓋用途與時間）。
func SetVote(ctx context.Context, t *db.Tx, groupID int64, code string, playerID int64, action string, now time.Time) error {
	_, err := t.Exec(ctx, `INSERT INTO town_votes (group_id, code, player_id, action, created_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (group_id, code, player_id) DO UPDATE SET action = EXCLUDED.action, created_at = EXCLUDED.created_at`,
		groupID, code, playerID, action, now)
	return err
}

// DeleteVote 收回自己對這棟建築的票。
func DeleteVote(ctx context.Context, t *db.Tx, groupID int64, code string, playerID int64) error {
	_, err := t.Exec(ctx, "DELETE FROM town_votes WHERE group_id = $1 AND code = $2 AND player_id = $3", groupID, code, playerID)
	return err
}

// ClearVotes 投票通過後清空這棟建築的票。
func ClearVotes(ctx context.Context, t *db.Tx, groupID int64, code string) error {
	_, err := t.Exec(ctx, "DELETE FROM town_votes WHERE group_id = $1 AND code = $2", groupID, code)
	return err
}

// Members 小鎮成員數：主群組是這個群組的農場。
func Members(ctx context.Context, t *db.Tx, groupID int64) (int, error) {
	n, _, err := db.QueryValue[int](ctx, t, "SELECT count(*)::int FROM farms WHERE home_group_id = $1", groupID)
	return n, err
}

// ---------- 共用維護基金 ----------

// Fund 群組的共用維護基金（沒有紀錄時 0）。
func Fund(ctx context.Context, t *db.Tx, groupID int64) (int, error) {
	v, _, err := db.QueryValue[int](ctx, t, "SELECT fund FROM town_funds WHERE group_id = $1", groupID)
	return v, err
}

// LockFund 取得並鎖定群組的共用維護基金（沒有時先建立）。鎖定順序：農場 → 基金 → 建築列。
func LockFund(ctx context.Context, t *db.Tx, groupID int64, now time.Time) (int, error) {
	if _, err := t.Exec(ctx, `INSERT INTO town_funds (group_id, updated_at) VALUES ($1, $2)
		ON CONFLICT (group_id) DO NOTHING`, groupID, now); err != nil {
		return 0, err
	}
	v, _, err := db.QueryValue[int](ctx, t, "SELECT fund FROM town_funds WHERE group_id = $1 FOR UPDATE", groupID)
	return v, err
}

// SaveFund 寫回共用維護基金（要先 LockFund）。
func SaveFund(ctx context.Context, t *db.Tx, groupID int64, fund int, now time.Time) error {
	_, err := t.Exec(ctx, "UPDATE town_funds SET fund = $2, updated_at = $3 WHERE group_id = $1", groupID, fund, now)
	return err
}

// AllFunds 所有群組的共用維護基金（管理網站用）。
func AllFunds(ctx context.Context, t *db.Tx) (map[int64]int, error) {
	rows, err := t.Query(ctx, "SELECT group_id, fund FROM town_funds")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var g int64
		var f int
		if err := rows.Scan(&g, &f); err != nil {
			return nil, err
		}
		out[g] = f
	}
	return out, rows.Err()
}

// Due 需要背景結算的建築：運轉剩不到 renewBefore（含停工中）或升級目標的鎖定已到期。
func Due(ctx context.Context, t *db.Tx, now time.Time, renewBefore time.Duration) ([][2]any, error) {
	rows, err := t.Query(ctx, `SELECT group_id, code FROM town_buildings
		WHERE (level > 0 AND paused_at IS NULL AND (active_until IS NULL OR active_until < $1))
		   OR (upgrade_target IS NOT NULL AND target_until <= $2)
		ORDER BY group_id, code`, now.Add(renewBefore), now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][2]any
	for rows.Next() {
		var g int64
		var c string
		if err := rows.Scan(&g, &c); err != nil {
			return nil, err
		}
		out = append(out, [2]any{g, c})
	}
	return out, rows.Err()
}

// Sales 群組（主群組成員）的作物銷售額（farm_daily_stats）：
// 回傳 week 之前 7 天與 28 天兩個區間（week 是台灣日期，通常是這週一）。
func Sales(ctx context.Context, t *db.Tx, groupID int64, week time.Time) (last7, last28 int, err error) {
	err = t.QueryRow(ctx, `SELECT coalesce(sum(d.crop_sales_income) FILTER (WHERE d.day >= $3), 0)::bigint,
		coalesce(sum(d.crop_sales_income), 0)::bigint FROM farm_daily_stats d
		JOIN farms f ON f.id = d.farm_id WHERE f.home_group_id = $1 AND d.day >= $2 AND d.day < $4`,
		groupID, db.DateParam(week.AddDate(0, 0, -28)), db.DateParam(week.AddDate(0, 0, -7)), db.DateParam(week)).Scan(&last7, &last28)
	return last7, last28, err
}

// MemberIncome 建造費基準 B（2026-12-21）：主群組是這個群組的農場在 day（台灣日期，通常是昨天）的平均淨賺金幣
// （farm_daily_stats.net_gold；沒有紀錄或負的算 0），無條件捨去。沒有成員時 0。
func MemberIncome(ctx context.Context, t *db.Tx, groupID int64, day time.Time) (int, error) {
	v, _, err := db.QueryValue[int](ctx, t, `SELECT coalesce(floor(avg(greatest(coalesce(d.net_gold, 0), 0))), 0)::bigint
		FROM farms f LEFT JOIN farm_daily_stats d ON d.farm_id = f.id AND d.day = $2 WHERE f.home_group_id = $1`,
		groupID, db.DateParam(day))
	return v, err
}

// AllMemberIncome 所有群組的建造費基準 B（MemberIncome，管理網站列表用）：群組 → B。
func AllMemberIncome(ctx context.Context, t *db.Tx, day time.Time) (map[int64]int, error) {
	rows, err := t.Query(ctx, `SELECT f.home_group_id, coalesce(floor(avg(greatest(coalesce(d.net_gold, 0), 0))), 0)::bigint
		FROM farms f LEFT JOIN farm_daily_stats d ON d.farm_id = f.id AND d.day = $1
		WHERE f.home_group_id IS NOT NULL GROUP BY f.home_group_id`, db.DateParam(day))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var gid int64
		var v int
		if err := rows.Scan(&gid, &v); err != nil {
			return nil, err
		}
		out[gid] = v
	}
	return out, rows.Err()
}

// ---------- 動態 ----------

// AddLogs 寫入動態。
func AddLogs(ctx context.Context, t *db.Tx, groupID int64, logs []townrules.Log) error {
	for _, l := range logs {
		if _, err := t.Exec(ctx, "INSERT INTO town_logs (group_id, code, kind, level, created_at) VALUES ($1, $2, $3, $4, $5)",
			groupID, l.Code, l.Kind, l.Level, l.At); err != nil {
			return err
		}
	}
	return nil
}

// LogRow 一筆動態。
type LogRow struct {
	Code      string    `db:"code"`
	Kind      string    `db:"kind"`
	Level     int       `db:"level"`
	CreatedAt time.Time `db:"created_at"`
}

// Logs 群組在 [from, to) 的動態（新的在前，最多 limit 筆）。
func Logs(ctx context.Context, t *db.Tx, groupID int64, from, to time.Time, limit int) ([]LogRow, error) {
	return db.QueryStructs[LogRow](ctx, t, `SELECT code, kind, level, created_at FROM town_logs
		WHERE group_id = $1 AND created_at >= $2 AND created_at < $3 ORDER BY created_at DESC, id DESC LIMIT $4`,
		groupID, from, to, limit)
}

// ---------- 捐款與建設點 ----------

// AddDonation 記錄一筆捐款，並累計建設點的捐款總額。
func AddDonation(ctx context.Context, t *db.Tx, groupID int64, code string, farmID int64, kind string, amount int, auto bool, now time.Time) error {
	if _, err := t.Exec(ctx, `INSERT INTO town_donations (group_id, code, farm_id, kind, amount, auto, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, groupID, code, farmID, kind, amount, auto, now); err != nil {
		return err
	}
	_, err := t.Exec(ctx, `INSERT INTO farm_town_points (farm_id, donated_total) VALUES ($1, $2)
		ON CONFLICT (farm_id) DO UPDATE SET donated_total = farm_town_points.donated_total + EXCLUDED.donated_total`, farmID, amount)
	return err
}

// ManualDonated 這座農場在 [from, to) 手動捐了多少（每日上限只算手動捐款）。
func ManualDonated(ctx context.Context, t *db.Tx, farmID int64, from, to time.Time) (int, error) {
	v, _, err := db.QueryValue[int](ctx, t, `SELECT coalesce(sum(amount), 0)::bigint FROM town_donations
		WHERE farm_id = $1 AND NOT auto AND created_at >= $2 AND created_at < $3`, farmID, from, to)
	return v, err
}

// AutoDonated 這座農場從 since 起自動捐了多少（每週自動捐款的額度；含 2026-12-19 以前捐給各建築的）。
func AutoDonated(ctx context.Context, t *db.Tx, farmID int64, since time.Time) (int, error) {
	v, _, err := db.QueryValue[int](ctx, t, `SELECT coalesce(sum(amount), 0)::bigint FROM town_donations
		WHERE farm_id = $1 AND auto AND created_at >= $2`, farmID, since)
	return v, err
}

// Donor 一位玩家的捐款合計。
type Donor struct {
	FarmID int64  `db:"farm_id"`
	Name   string `db:"name"`
	Badge  string `db:"badge"`
	Amount int    `db:"amount"`
}

// Donors 群組在 [from, to) 每位玩家的捐款合計（多到少；limit 0 = 全部）。
func Donors(ctx context.Context, t *db.Tx, groupID int64, from, to time.Time, limit int) ([]Donor, error) {
	sql := `SELECT d.farm_id, f.name, coalesce(f.badge, '') AS badge, sum(d.amount)::bigint AS amount FROM town_donations d
		JOIN farms f ON f.id = d.farm_id WHERE d.group_id = $1 AND d.created_at >= $2 AND d.created_at < $3
		GROUP BY d.farm_id, f.name, f.badge ORDER BY amount DESC, d.farm_id`
	args := []any{groupID, from, to}
	if limit > 0 {
		sql += " LIMIT $4"
		args = append(args, limit)
	}
	return db.QueryStructs[Donor](ctx, t, sql, args...)
}

// PointsRow 建設點。
type PointsRow struct {
	DonatedTotal int `db:"donated_total"`
	BonusPoints  int `db:"bonus_points"`
	SpentPoints  int `db:"spent_points"`
}

// Points 這座農場的建設點（沒有紀錄時全部 0）；forUpdate 時鎖定（兌換用）。
func Points(ctx context.Context, t *db.Tx, farmID int64, forUpdate bool) (PointsRow, error) {
	sql := "SELECT donated_total, bonus_points, spent_points FROM farm_town_points WHERE farm_id = $1"
	if forUpdate {
		sql += " FOR UPDATE"
	}
	r, err := db.QueryStruct[PointsRow](ctx, t, sql, farmID)
	if err != nil || r == nil {
		return PointsRow{}, err
	}
	return *r, nil
}

// SpendPoints 扣掉兌換的建設點。
func SpendPoints(ctx context.Context, t *db.Tx, farmID int64, n int) error {
	_, err := t.Exec(ctx, "UPDATE farm_town_points SET spent_points = spent_points + $2 WHERE farm_id = $1", farmID, n)
	return err
}

// AddBonus 加碼建設點（繁榮榜）。
func AddBonus(ctx context.Context, t *db.Tx, farmID int64, n int) error {
	_, err := t.Exec(ctx, `INSERT INTO farm_town_points (farm_id, bonus_points) VALUES ($1, $2)
		ON CONFLICT (farm_id) DO UPDATE SET bonus_points = farm_town_points.bonus_points + EXCLUDED.bonus_points`, farmID, n)
	return err
}

// ---------- 每週自動捐款 ----------

// Autopay 一筆自動捐款設定。
type Autopay struct {
	FarmID    int64  `db:"farm_id"`
	Code      string `db:"code"`
	WeeklyMax int    `db:"weekly_max"`
}

// SetAutopay 設定每週自動捐進共用維護基金的上限（weeklyMax ≤ 0 時取消；每座農場一筆，code = fund）。
func SetAutopay(ctx context.Context, t *db.Tx, farmID, groupID int64, weeklyMax int, now time.Time) error {
	if weeklyMax <= 0 {
		_, err := t.Exec(ctx, "DELETE FROM town_autopay WHERE farm_id = $1", farmID)
		return err
	}
	_, err := t.Exec(ctx, `INSERT INTO town_autopay (farm_id, code, group_id, weekly_max, created_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (farm_id, code) DO UPDATE SET weekly_max = EXCLUDED.weekly_max, group_id = EXCLUDED.group_id`,
		farmID, townrules.FundCode, groupID, weeklyMax, now)
	return err
}

// AutopayOf 這座農場的每週自動捐款上限（0 = 沒有設定）。
func AutopayOf(ctx context.Context, t *db.Tx, farmID int64) (int, error) {
	v, _, err := db.QueryValue[int](ctx, t, "SELECT coalesce(sum(weekly_max), 0)::bigint FROM town_autopay WHERE farm_id = $1", farmID)
	return v, err
}

// AutopayFor 群組的自動捐款設定（依 farm_id 由小到大，鎖定農場時照這個順序）。
func AutopayFor(ctx context.Context, t *db.Tx, groupID int64) ([]Autopay, error) {
	return db.QueryStructs[Autopay](ctx, t, `SELECT farm_id, code, weekly_max FROM town_autopay
		WHERE group_id = $1 ORDER BY farm_id`, groupID)
}

// ---------- 建築收益 ----------

// AddGainSQL 累計建築收益的 SQL（參數：group_id, code, farm_id, week, gold, seconds）；一鍵操作延後寫入時也用這條。
const AddGainSQL = `INSERT INTO town_gains (group_id, code, farm_id, week, gold, seconds) VALUES ($1, $2, $3, $4, $5, $6)
	ON CONFLICT (group_id, code, farm_id, week) DO UPDATE SET gold = town_gains.gold + EXCLUDED.gold,
	seconds = town_gains.seconds + EXCLUDED.seconds`

// AddGain 累計建築帶來的收益（市集多賺的金幣、風車省下的生長秒數）。
func AddGain(ctx context.Context, t *db.Tx, groupID int64, code string, farmID int64, week time.Time, gold, seconds int) error {
	_, err := t.Exec(ctx, AddGainSQL, groupID, code, farmID, db.DateParam(week), gold, seconds)
	return err
}

// Gain 一棟建築一週的收益。
type Gain struct {
	Code    string    `db:"code"`
	Week    time.Time `db:"-"`
	RawWeek time.Time `db:"week"`
	Gold    int       `db:"gold"`
	Seconds int       `db:"seconds"`
	Mine    bool      `db:"mine"`
}

// Gains 群組在 weeks 這幾週的收益：每棟建築、每週一列群組合計，另外一列是 farmID 自己的（Mine = true）。
func Gains(ctx context.Context, t *db.Tx, groupID, farmID int64, weeks ...time.Time) ([]Gain, error) {
	params := make([]time.Time, len(weeks))
	for i, w := range weeks {
		params[i] = db.DateParam(w)
	}
	rows, err := db.QueryStructs[Gain](ctx, t, `SELECT code, week, sum(gold)::bigint AS gold, sum(seconds)::bigint AS seconds, false AS mine
		FROM town_gains WHERE group_id = $1 AND week = ANY($3) GROUP BY code, week
		UNION ALL
		SELECT code, week, gold, seconds, true AS mine FROM town_gains WHERE group_id = $1 AND farm_id = $2 AND week = ANY($3)`,
		groupID, farmID, params)
	for i := range rows {
		rows[i].Week = db.TaipeiDate(rows[i].RawWeek)
	}
	return rows, err
}

// ---------- 繁榮榜 ----------

// GroupTotal 一個群組一週的捐款合計。
type GroupTotal struct {
	GroupID int64  `db:"group_id"`
	Name    string `db:"name"`
	Donated int    `db:"donated"`
	Levels  int    `db:"levels"` // 繁榮度：所有建築的等級總和
}

// WeekTotals [from, to) 各群組的捐款合計（多到少，同分時先達到的排前面；只列有捐款的群組）。
func WeekTotals(ctx context.Context, t *db.Tx, from, to time.Time) ([]GroupTotal, error) {
	return db.QueryStructs[GroupTotal](ctx, t, `SELECT d.group_id, g.name, sum(d.amount)::bigint AS donated,
		coalesce((SELECT sum(level) FROM town_buildings b WHERE b.group_id = d.group_id), 0)::int AS levels
		FROM town_donations d JOIN groups g ON g.id = d.group_id
		WHERE d.created_at >= $1 AND d.created_at < $2
		GROUP BY d.group_id, g.name ORDER BY donated DESC, max(d.created_at), d.group_id`, from, to)
}

// Settled 這一週的繁榮榜是否已經結算過。
func Settled(ctx context.Context, t *db.Tx, week time.Time) (bool, error) {
	_, found, err := db.QueryValue[int](ctx, t, "SELECT 1 FROM town_prosperity_weeks WHERE week = $1 LIMIT 1", db.DateParam(week))
	return found, err
}

// SaveRanks 寫入一週的繁榮榜結果。
func SaveRanks(ctx context.Context, t *db.Tx, week time.Time, totals []GroupTotal) error {
	for i, g := range totals {
		if _, err := t.Exec(ctx, `INSERT INTO town_prosperity_weeks (week, group_id, donated, rank) VALUES ($1, $2, $3, $4)
			ON CONFLICT (week, group_id) DO NOTHING`, db.DateParam(week), g.GroupID, g.Donated, i+1); err != nil {
			return err
		}
	}
	return nil
}

// RankOf 群組在某一週的繁榮榜名次（沒有上榜時 0）。
func RankOf(ctx context.Context, t *db.Tx, groupID int64, week time.Time) (int, error) {
	v, _, err := db.QueryValue[int](ctx, t, "SELECT rank::int FROM town_prosperity_weeks WHERE week = $1 AND group_id = $2",
		db.DateParam(week), groupID)
	return v, err
}

// Ranks 某一週的前 limit 名。
func Ranks(ctx context.Context, t *db.Tx, week time.Time, limit int) ([]GroupTotal, error) {
	return db.QueryStructs[GroupTotal](ctx, t, `SELECT w.group_id, g.name, w.donated,
		coalesce((SELECT sum(level) FROM town_buildings b WHERE b.group_id = w.group_id), 0)::int AS levels
		FROM town_prosperity_weeks w JOIN groups g ON g.id = w.group_id WHERE w.week = $1 ORDER BY w.rank LIMIT $2`,
		db.DateParam(week), limit)
}

// ---------- 捐獻紀錄與管理網站 ----------

// Record 一筆捐款紀錄（含捐款人的農場名稱與名牌）。
type Record struct {
	FarmID    int64     `db:"farm_id"`
	Name      string    `db:"name"`
	Badge     string    `db:"badge"`
	Code      string    `db:"code"`
	Kind      string    `db:"kind"`
	Amount    int       `db:"amount"`
	Auto      bool      `db:"auto"`
	CreatedAt time.Time `db:"created_at"`
	Total     int       `db:"total"` // 符合條件的總筆數（分頁用）
}

// Records 群組的捐款紀錄（新的在前）；farmID 不為 0 時只列這座農場的。
func Records(ctx context.Context, t *db.Tx, groupID, farmID int64, limit, offset int) ([]Record, int, error) {
	rows, err := db.QueryStructs[Record](ctx, t, `SELECT d.farm_id, f.name, coalesce(f.badge, '') AS badge, d.code, d.kind,
		d.amount, d.auto, d.created_at, (count(*) OVER ())::int AS total FROM town_donations d JOIN farms f ON f.id = d.farm_id
		WHERE d.group_id = $1 AND ($2 = 0 OR d.farm_id = $2) ORDER BY d.created_at DESC, d.id DESC LIMIT $3 OFFSET $4`,
		groupID, farmID, limit, offset)
	if err != nil || len(rows) > 0 {
		total := 0
		if len(rows) > 0 {
			total = rows[0].Total
		}
		return rows, total, err
	}
	if offset == 0 { // 沒有任何紀錄
		return rows, 0, nil
	}
	n, _, err := db.QueryValue[int](ctx, t, "SELECT count(*)::int FROM town_donations WHERE group_id = $1 AND ($2 = 0 OR farm_id = $2)",
		groupID, farmID)
	return rows, n, err
}

// AllBuildings 所有群組的建築列（依群組、代碼排序）與群組名稱。
func AllBuildings(ctx context.Context, t *db.Tx) ([]*townrules.Building, map[int64]string, error) {
	rows, err := db.QueryStructs[buildingRow](ctx, t, "SELECT "+buildingCols+" FROM town_buildings ORDER BY group_id, code")
	if err != nil {
		return nil, nil, err
	}
	out := make([]*townrules.Building, len(rows))
	ids := make([]int64, 0, len(rows))
	for i, r := range rows {
		out[i] = r.building()
		ids = append(ids, r.GroupID)
	}
	names := map[int64]string{}
	nameRows, err := t.Query(ctx, "SELECT id, name FROM groups WHERE id = ANY($1)", ids)
	if err != nil {
		return nil, nil, err
	}
	defer nameRows.Close()
	for nameRows.Next() {
		var id int64
		var name string
		if err := nameRows.Scan(&id, &name); err != nil {
			return nil, nil, err
		}
		names[id] = name
	}
	return out, names, nameRows.Err()
}

// AutopayRow 一筆自動捐款設定（含農場名稱）。
type AutopayRow struct {
	FarmID    int64  `db:"farm_id"`
	FarmName  string `db:"farm_name"`
	Code      string `db:"code"`
	WeeklyMax int    `db:"weekly_max"`
}

// AutopayNamed 群組所有的自動捐款設定（管理網站用）。
func AutopayNamed(ctx context.Context, t *db.Tx, groupID int64) ([]AutopayRow, error) {
	return db.QueryStructs[AutopayRow](ctx, t, `SELECT a.farm_id, f.name AS farm_name, a.code, a.weekly_max FROM town_autopay a
		JOIN farms f ON f.id = a.farm_id WHERE a.group_id = $1 ORDER BY a.code, a.weekly_max DESC, a.farm_id`, groupID)
}
