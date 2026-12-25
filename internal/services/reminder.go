package services

// 提醒私訊（Go 版新增，2026-12-04，Migration 0052；判斷規則見 game/reminder）。
//   - 玩家在面板自己開啟（預設關閉），記下 Discord 使用者、伺服器、頻道與語言。
//   - Bot 的 reminderLoop 每分鐘呼叫 ClaimDueReminders：只取 next_check_at 已到的農場（部分索引），每批 BatchSize 座，
//     用 5 條 SQL 一起查狀態，判斷後用 1 條 SQL 整批寫回「下次檢查時間」與「已提醒」標記，再把要送的私訊交給送信工人。
//     FOR UPDATE SKIP LOCKED：部署時新舊 Bot 短暫同時執行，也不會拿到同一座農場。
//   - 先標記再送：送信暫時失敗時用 ReminderFailed 退回標記；對方關閉私訊（Discord 50007）時自動關閉提醒。

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"farmgm/i18n"
	"farmgm/internal/db"
	"farmgm/internal/game/beehive"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/grouporder"
	"farmgm/internal/game/mushroom"
	"farmgm/internal/game/npcorder"
	racing "farmgm/internal/game/race"
	"farmgm/internal/game/reminder"
)

// ReminderView 提醒設定頁。
type ReminderView struct {
	Exists         bool
	Enabled        bool
	Kinds          []string
	QuietStart     *int
	QuietEnd       *int
	PausedUntil    *time.Time
	DisabledReason string // dm_closed = 對方關閉私訊；dm_failed = 連續送信失敗
	ConfigEnabled  bool   // 管理網站有沒有開放
}

// ReminderWho 開啟提醒時記下的 Discord 資訊（由 Bot 從互動取得）。
type ReminderWho struct {
	DiscordUserID, GuildID, ChannelID, Lang string
}

// ReminderChange 設定頁的一個操作（只設定其中一項）。
type ReminderChange struct {
	Enable     *bool
	ToggleKind string
	AddKind    string  // 開啟提醒並勾選這一項（功能頁上的「提醒我」按鈕，2026-12-25）
	Quiet      *[2]int // 台灣時間 [開始, 結束) 的小時
	QuietOff   bool
	Resume     bool // 取消暫停
}

type reminderRow struct {
	FarmID         int64             `db:"farm_id"`
	DiscordUserID  string            `db:"discord_user_id"`
	GuildID        *string           `db:"guild_id"`
	ChannelID      *string           `db:"channel_id"`
	DMChannelID    *string           `db:"dm_channel_id"`
	Lang           string            `db:"lang"`
	Kinds          string            `db:"kinds"`
	QuietStart     *int              `db:"quiet_start"`
	QuietEnd       *int              `db:"quiet_end"`
	Enabled        bool              `db:"enabled"`
	PausedUntil    *time.Time        `db:"paused_until"`
	LastDMAt       *time.Time        `db:"last_dm_at"`
	DMDay          *time.Time        `db:"dm_day"`
	DMCount        int               `db:"dm_count"`
	Sent           map[string]string `db:"sent"`
	FailCount      int               `db:"fail_count"`
	DisabledReason *string           `db:"disabled_reason"`
}

const reminderCols = `farm_id, discord_user_id, guild_id, channel_id, dm_channel_id, lang, kinds, quiet_start, quiet_end, enabled,
	paused_until, last_dm_at, dm_day, dm_count, sent, fail_count, disabled_reason`

func (r *reminderRow) view() ReminderView {
	return ReminderView{Exists: true, Enabled: r.Enabled, Kinds: reminder.ParseKinds(r.Kinds), QuietStart: r.QuietStart,
		QuietEnd: r.QuietEnd, PausedUntil: r.PausedUntil, DisabledReason: deref(r.DisabledReason), ConfigEnabled: reminder.Current().Enabled}
}

// Reminder 自己的提醒設定（還沒開啟過時 Exists = false，Kinds 是預設勾選）。
func (s *GameService) Reminder(ctx context.Context, playerID int64) (ReminderView, error) {
	return inTx(ctx, s, func(t *db.Tx) (ReminderView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return ReminderView{}, err
		}
		r, err := db.QueryStruct[reminderRow](ctx, t, "SELECT "+reminderCols+" FROM farm_reminders WHERE farm_id = $1", farm.ID)
		if err != nil {
			return ReminderView{}, err
		}
		if r == nil {
			start, end := reminder.DefaultQuietStart, reminder.DefaultQuietEnd
			return ReminderView{Kinds: reminder.DefaultKinds, QuietStart: &start, QuietEnd: &end, ConfigEnabled: reminder.Current().Enabled}, nil
		}
		return r.view(), nil
	})
}

// remindingKind 有沒有開啟某一項提醒私訊（功能頁上的「提醒我」按鈕用）。
func remindingKind(ctx context.Context, t *db.Tx, farmID int64, kind string) (bool, error) {
	on, _, err := db.QueryValue[bool](ctx, t, "SELECT enabled AND $2 = ANY(string_to_array(kinds, ',')) FROM farm_reminders WHERE farm_id = $1", farmID, kind)
	return on, err
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// UpdateReminder 修改提醒設定；第一次開啟時建立（預設項目與安靜時段）。每次都更新 Discord 使用者、伺服器、頻道與語言。
func (s *GameService) UpdateReminder(ctx context.Context, playerID int64, who ReminderWho, ch ReminderChange) (ActionResult, error) {
	if who.DiscordUserID == "" {
		return ActionResult{}, gameerr.Validationf("提醒私訊只能在 Discord 使用。")
	}
	now := s.now()
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if !reminder.Current().Enabled && ch.Enable != nil && *ch.Enable {
			return ActionResult{}, gameerr.Validationf("提醒私訊目前暫停開放。")
		}
		lang := who.Lang
		if lang == "" {
			lang = i18n.Default
		}
		// 第一次：建立一列（預設關閉、預設項目與安靜時段）；之後鎖定這一列再修改
		created, err := t.Exec(ctx, `INSERT INTO farm_reminders (farm_id, discord_user_id, guild_id, channel_id, lang, kinds,
				quiet_start, quiet_end, enabled, next_check_at, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, false, $9, $9, $9) ON CONFLICT (farm_id) DO NOTHING`,
			farm.ID, who.DiscordUserID, nilIfEmpty(who.GuildID), nilIfEmpty(who.ChannelID), lang,
			strings.Join(reminder.DefaultKinds, ","), reminder.DefaultQuietStart, reminder.DefaultQuietEnd, now)
		if err != nil {
			return ActionResult{}, err
		}
		r, err := db.QueryStruct[reminderRow](ctx, t, "SELECT "+reminderCols+" FROM farm_reminders WHERE farm_id = $1 FOR UPDATE", farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		v := r.view()
		var msg string
		fresh := ch.Enable != nil && *ch.Enable // 重新開啟
		switch {
		case ch.Enable != nil:
			v.Enabled = *ch.Enable
			msg = txt(ctx, "🔕 已關閉提醒私訊。")
			if v.Enabled {
				msg = txt(ctx, "🔔 已開啟提醒私訊！有事時 Bot 會私訊你（請確認沒有關閉這個伺服器成員的私訊）。")
			}
		case ch.ToggleKind != "":
			if !strings.Contains(","+strings.Join(reminder.Kinds, ",")+",", ","+ch.ToggleKind+",") {
				return ActionResult{}, gameerr.Validationf("不支援的提醒項目。")
			}
			on := true
			for i, k := range v.Kinds {
				if k == ch.ToggleKind {
					v.Kinds, on = append(v.Kinds[:i:i], v.Kinds[i+1:]...), false
					break
				}
			}
			if on {
				v.Kinds = append(v.Kinds, ch.ToggleKind)
			}
			name := reminder.KindEmoji[ch.ToggleKind] + " " + txt(ctx, reminder.KindNames[ch.ToggleKind])
			msg = txf(ctx, "已取消提醒：%s", name)
			if on {
				msg = txf(ctx, "已勾選提醒：%s", name)
			}
		case ch.AddKind != "":
			if !slices.Contains(reminder.Kinds, ch.AddKind) {
				return ActionResult{}, gameerr.Validationf("不支援的提醒項目。")
			}
			if !reminder.Current().Enabled {
				return ActionResult{}, gameerr.Validationf("提醒私訊目前暫停開放。")
			}
			if created.RowsAffected() > 0 { // 第一次使用提醒：只提醒他按的這一項，不順便開預設項目
				v.Kinds = nil
			}
			if !slices.Contains(v.Kinds, ch.AddKind) {
				v.Kinds = append(v.Kinds, ch.AddKind)
			}
			v.Enabled, fresh = true, true
			msg = txf(ctx, "🔔 之後「%s」會私訊提醒你（其他提醒項目在總覽「更多功能」的「提醒設定」）。", reminder.KindEmoji[ch.AddKind]+" "+txt(ctx, reminder.KindNames[ch.AddKind]))
		case ch.Quiet != nil:
			a, b := ch.Quiet[0], ch.Quiet[1]
			if a < 0 || a > 23 || b < 0 || b > 23 || a == b {
				return ActionResult{}, gameerr.Validationf("安靜時段要是 0～23 點，而且開始和結束不能相同。")
			}
			v.QuietStart, v.QuietEnd = &a, &b
			msg = txf(ctx, "🌙 安靜時段改成 %02d:00～%02d:00（台灣時間），這段時間不會私訊你。", a, b)
		case ch.QuietOff:
			v.QuietStart, v.QuietEnd = nil, nil
			msg = txt(ctx, "🌙 已取消安靜時段：任何時間都可能收到提醒。")
		case ch.Resume:
			v.PausedUntil = nil
			msg = txt(ctx, "🔔 已取消暫停。")
		default:
			return ActionResult{}, gameerr.Validationf("沒有要修改的設定。")
		}
		// 開啟中的設定有變動時立刻重新檢查；重新開啟時清掉自動關閉的原因與失敗次數
		reason, fails := r.DisabledReason, r.FailCount
		if fresh {
			reason, fails = nil, 0
		}
		if _, err := db.UpdateWhere(ctx, t, "farm_reminders", []db.Col{
			db.C("discord_user_id", who.DiscordUserID), db.C("guild_id", nilIfEmpty(who.GuildID)),
			db.C("channel_id", nilIfEmpty(who.ChannelID)), db.C("lang", lang), db.C("kinds", reminder.JoinKinds(v.Kinds)),
			db.C("quiet_start", v.QuietStart), db.C("quiet_end", v.QuietEnd), db.C("enabled", v.Enabled),
			db.C("paused_until", v.PausedUntil), db.C("disabled_reason", reason), db.C("fail_count", fails),
			db.C("next_check_at", now), db.C("updated_at", now),
		}, "farm_id", farm.ID); err != nil {
			return ActionResult{}, err
		}
		return result(msg, farm.Gold, 0, "", 0), nil
	})
}

// PauseRemindersByDiscord 私訊裡的「暫停」按鈕（私訊沒有伺服器，依 Discord 使用者找農場）；回傳暫停到何時。
func (s *GameService) PauseRemindersByDiscord(ctx context.Context, discordUserID string) (time.Time, error) {
	now := s.now()
	until := now.Add(reminder.PauseHours * time.Hour)
	_, err := inTx(ctx, s, func(t *db.Tx) (bool, error) {
		tag, err := t.Exec(ctx, `UPDATE farm_reminders SET paused_until = $2, next_check_at = $2, updated_at = $3
			WHERE discord_user_id = $1 AND enabled`, discordUserID, until, now)
		if err == nil && tag.RowsAffected() == 0 {
			return false, gameerr.NotFoundf("找不到開啟中的提醒。")
		}
		return true, err
	})
	return until, err
}

// ---------- 背景：認領到期的提醒 ----------

// ReminderJob 一則要送出的私訊。Prev* 是標記前的狀態，送信暫時失敗時用來退回。
type ReminderJob struct {
	FarmID        int64
	DiscordUserID string
	DMChannelID   string
	GuildID       string
	ChannelID     string
	Lang          string
	Lines         []string // 已依玩家的語言翻譯好的事件說明
	FailCount     int

	prevSent  map[string]string
	prevLast  *time.Time
	prevDay   *time.Time
	prevCount int
}

type farmTime struct {
	FarmID int64     `db:"farm_id"`
	At     time.Time `db:"at"`
}

func groupTimes(ctx context.Context, t *db.Tx, sql string, args ...any) (map[int64][]time.Time, error) {
	rows, err := db.QueryStructs[farmTime](ctx, t, sql, args...)
	out := map[int64][]time.Time{}
	for _, r := range rows {
		out[r.FarmID] = append(out[r.FarmID], r.At)
	}
	return out, err
}

// ClaimDueReminders 認領一批到期的提醒（最多 limit 座農場）：判斷、整批寫回標記與下次檢查時間，回傳要送的私訊與檢查的農場數。
func (s *GameService) ClaimDueReminders(ctx context.Context, limit int) ([]ReminderJob, int, error) {
	now := s.now()
	cfg := reminder.Current()
	type out struct {
		jobs    []ReminderJob
		checked int
	}
	res, err := inTx(ctx, s, func(t *db.Tx) (out, error) {
		rows, err := db.QueryStructs[reminderRow](ctx, t, "SELECT "+reminderCols+` FROM farm_reminders
			WHERE enabled AND next_check_at <= $1 ORDER BY next_check_at LIMIT $2 FOR UPDATE SKIP LOCKED`, now, limit)
		if err != nil || len(rows) == 0 {
			return out{}, err
		}
		ids := make([]int64, len(rows))
		for i, r := range rows {
			ids[i] = r.FarmID
		}
		ready, err := groupTimes(ctx, t, `SELECT farm_id, ready_at AS at FROM farm_plots
			WHERE farm_id = ANY($1) AND crop_type_id IS NOT NULL AND ready_at IS NOT NULL`, ids)
		if err != nil {
			return out{}, err
		}
		explore, err := groupTimes(ctx, t, `SELECT farm_id, next_available_at AS at FROM exploration_logs
			WHERE farm_id = ANY($1) AND claimed_at IS NULL`, ids)
		if err != nil {
			return out{}, err
		}
		lab, err := groupTimes(ctx, t, `SELECT farm_id, ready_at AS at FROM lab_jobs WHERE farm_id = ANY($1) AND collected_at IS NULL`, ids)
		if err != nil {
			return out{}, err
		}
		seen, err := groupTimes(ctx, t, `SELECT farm_id, last_seen_at AS at FROM farm_feedback WHERE farm_id = ANY($1) AND last_seen_at IS NOT NULL`, ids)
		if err != nil {
			return out{}, err
		}
		mush, honey, orders, boats, coast, err := toolTimes(ctx, t, ids, now)
		if err != nil {
			return out{}, err
		}
		study, err := groupTimes(ctx, t, `SELECT farm_id, ready_at AS at FROM academy_research WHERE farm_id = ANY($1)`, ids)
		if err != nil {
			return out{}, err
		}
		trips, err := groupTimes(ctx, t, `SELECT farm_id, return_at AS at FROM farm_caravans WHERE farm_id = ANY($1) AND claimed_at IS NULL`, ids)
		if err != nil {
			return out{}, err
		}
		// 玩家市集（2026-12-18）：賣場還沒看過的成交、收購單收到還沒領取的（2026-12-25）
		sales, err := groupTimes(ctx, t, `SELECT tr.seller_farm_id AS farm_id, tr.created_at AS at FROM market_trades tr
			JOIN market_shops sh ON sh.farm_id = tr.seller_farm_id
			WHERE tr.seller_farm_id = ANY($1) AND tr.listing_id IS NOT NULL AND tr.created_at > COALESCE(sh.sales_seen_at, sh.created_at)
			UNION ALL SELECT buyer_farm_id, created_at FROM market_trades WHERE buyer_farm_id = ANY($1) AND pending_qty > 0`, ids)
		if err != nil {
			return out{}, err
		}
		// 世界 Boss（2026-12-06）：全服活動與農場主人所在群組的活動，還沒結束、沒暫停、還沒打倒（開始時間可能還沒到）
		boss, err := groupTimes(ctx, t, `SELECT f.id AS farm_id, e.starts_at AS at FROM farms f
			JOIN world_boss_events e ON e.status = 'active' AND e.defeated_at IS NULL AND e.ends_at > $2
				AND (e.group_id IS NULL OR EXISTS (SELECT 1 FROM group_members m WHERE m.group_id = e.group_id AND m.player_id = f.player_id))
			WHERE f.id = ANY($1)`, ids, now)
		if err != nil {
			return out{}, err
		}
		// 動物競賽（2026-12-10）：有報名或下注、還沒公布的組別，開跑前 5 分鐘提醒
		race, err := groupTimes(ctx, t, `SELECT x.farm_id, h.start_at - make_interval(secs => $3) AS at
			FROM race_heats h JOIN (
				SELECT heat_id, farm_id FROM race_entries WHERE farm_id = ANY($1) AND heat_id IS NOT NULL
				UNION SELECT heat_id, farm_id FROM race_bets WHERE farm_id = ANY($1)) x ON x.heat_id = h.id
			WHERE h.reveal_at > $2 AND h.settled_at IS NULL`, ids, now, reminder.RaceNotice.Seconds())
		if err != nil {
			return out{}, err
		}
		// 群組合作訂單（2026-12-25）：主群組進行中的訂單，到期前 NoticeHours 小時還沒交齊就提醒
		coop, err := groupTimes(ctx, t, `SELECT f.id AS farm_id, o.expires_at - make_interval(hours => $3) AS at
			FROM farms f JOIN group_orders o ON o.group_id = f.home_group_id AND o.status = 'open' AND o.expires_at > $2
			WHERE f.id = ANY($1)`, ids, now, grouporder.NoticeHours)
		if err != nil {
			return out{}, err
		}
		var (
			uID    []int64
			uNext  []time.Time
			uSent  []string
			uDay   []string
			uCount []int
			uSend  []bool
			jobs   []ReminderJob
		)
		for _, r := range rows {
			st := reminder.State{FarmID: r.FarmID, Kinds: reminder.ParseKinds(r.Kinds), QuietStart: r.QuietStart, QuietEnd: r.QuietEnd,
				PausedUntil: r.PausedUntil, LastDM: r.LastDMAt, DMCount: r.DMCount, Sent: r.Sent}
			if r.DMDay != nil {
				st.DMDay = r.DMDay.UTC().Format("2006-01-02") // DATE 讀回是 UTC 00:00
			}
			if st.Sent == nil {
				st.Sent = map[string]string{}
			}
			snap := reminder.Snapshot{ReadyAt: ready[r.FarmID], LabAt: lab[r.FarmID], MushAt: mush[r.FarmID], HoneyAt: honey[r.FarmID],
				OrdersAt: orders[r.FarmID], BossAt: boss[r.FarmID], RaceAt: race[r.FarmID], BoatAt: boats[r.FarmID], Coast: coast[r.FarmID],
				AcademyAt: study[r.FarmID], CaravanAt: trips[r.FarmID], MarketAt: sales[r.FarmID], CoopAt: coop[r.FarmID]}
			if e := explore[r.FarmID]; len(e) > 0 {
				snap.ExploreAt = &e[0]
			}
			if v := seen[r.FarmID]; len(v) > 0 {
				snap.LastSeen = &v[0]
			}
			d := reminder.Decide(cfg, st, snap, now)
			raw, err := json.Marshal(d.Sent)
			if err != nil {
				return out{}, err
			}
			uID, uNext, uSent, uDay, uCount, uSend = append(uID, r.FarmID), append(uNext, d.Next), append(uSent, string(raw)),
				append(uDay, d.DMDay), append(uCount, d.DMCount), append(uSend, len(d.Send) > 0)
			if len(d.Send) == 0 {
				continue
			}
			job := ReminderJob{FarmID: r.FarmID, DiscordUserID: r.DiscordUserID, DMChannelID: deref(r.DMChannelID),
				GuildID: deref(r.GuildID), ChannelID: deref(r.ChannelID), Lang: r.Lang, FailCount: r.FailCount,
				prevSent: r.Sent, prevLast: r.LastDMAt, prevDay: r.DMDay, prevCount: r.DMCount}
			for _, e := range d.Send {
				line := reminder.Text(r.Lang, e)
				if e.Kind == reminder.KindRace {
					line += raceReminderTail(r.Lang)
				}
				job.Lines = append(job.Lines, line)
			}
			jobs = append(jobs, job)
		}
		if _, err := t.Exec(ctx, `UPDATE farm_reminders r SET next_check_at = u.next, sent = u.sent::json,
				dm_day = NULLIF(u.day, '')::date, dm_count = u.cnt,
				last_dm_at = CASE WHEN u.send THEN $7 ELSE r.last_dm_at END, updated_at = $7
			FROM unnest($1::bigint[], $2::timestamptz[], $3::text[], $4::text[], $5::int[], $6::bool[]) AS u(id, next, sent, day, cnt, send)
			WHERE r.farm_id = u.id`, uID, uNext, uSent, uDay, uCount, uSend, now); err != nil {
			return out{}, err
		}
		return out{jobs, len(rows)}, nil
	})
	return res.jobs, res.checked, err
}

// ReminderDelivered 私訊送出：記下私訊頻道（下次不用再建立），清除失敗次數。
func (s *GameService) ReminderDelivered(ctx context.Context, farmID int64, dmChannelID string) error {
	_, err := inTx(ctx, s, func(t *db.Tx) (bool, error) {
		_, err := t.Exec(ctx, `UPDATE farm_reminders SET dm_channel_id = $2, fail_count = 0 WHERE farm_id = $1`, farmID, nilIfEmpty(dmChannelID))
		return true, err
	})
	return err
}

// ReminderMaxFails 連續送信失敗幾次後自動關閉。
const ReminderMaxFails = 10

// ReminderFailed 私訊沒送出。closed = 對方關閉私訊（Discord 50007）：自動關閉提醒；
// 否則退回「已提醒」標記與每日計數，依失敗次數延後重試（連續失敗 ReminderMaxFails 次後自動關閉）。
func (s *GameService) ReminderFailed(ctx context.Context, job ReminderJob, closed bool) error {
	now := s.now()
	_, err := inTx(ctx, s, func(t *db.Tx) (bool, error) {
		if closed {
			_, err := t.Exec(ctx, `UPDATE farm_reminders SET enabled = false, disabled_reason = 'dm_closed', dm_channel_id = NULL,
				updated_at = $2 WHERE farm_id = $1`, job.FarmID, now)
			return true, err
		}
		raw, err := json.Marshal(job.prevSent)
		if err != nil {
			return false, err
		}
		fails := job.FailCount + 1
		backoff := time.Duration(min(fails*fails, 60)) * time.Minute // 1、4、9…最多 60 分鐘
		_, err = t.Exec(ctx, `UPDATE farm_reminders SET sent = $2::json, last_dm_at = $3, dm_day = $4, dm_count = $5,
				fail_count = $6, next_check_at = $7, enabled = $8,
				disabled_reason = CASE WHEN $8 THEN disabled_reason ELSE 'dm_failed' END, updated_at = $9
			WHERE farm_id = $1`, job.FarmID, string(raw), job.prevLast, job.prevDay, job.prevCount, fails, now.Add(backoff),
			fails < ReminderMaxFails, now)
		return true, err
	})
	return err
}

type toolRow struct {
	FarmID   int64          `db:"farm_id"`
	Code     string         `db:"tool_code"`
	Settings map[string]any `db:"settings"`
}

// toolTimes 菇床長好的時間、蜂箱存滿的時間與 NPC 新訂單的時間（狀態都在 farm_tools 的 JSON，一條 SQL 一起讀）。
func toolTimes(ctx context.Context, t *db.Tx, ids []int64, now time.Time) (mush map[int64][]time.Time, honey, orders, boats map[int64]*time.Time,
	coast map[int64]bool, err error) {
	rows, err := db.QueryStructs[toolRow](ctx, t, `SELECT farm_id, tool_code, settings FROM farm_tools
		WHERE farm_id = ANY($1) AND tool_code IN ($2, $3, $4, $5) ORDER BY id`, ids, mushroom.ToolCode, beehive.ToolCode, npcorder.ToolCode,
		boat.ToolCode)
	mush, honey, orders, boats = map[int64][]time.Time{}, map[int64]*time.Time{}, map[int64]*time.Time{}, map[int64]*time.Time{}
	coast = map[int64]bool{}
	for _, r := range rows { // 同一種有多列時以最後一列為準（同 cellarTool、settingsTool）
		switch r.Code {
		case mushroom.ToolCode:
			beds, _ := mushroom.ParseBeds(r.Settings, now)
			times := make([]time.Time, len(beds))
			for i, b := range beds {
				times[i] = b.ReadyAt()
			}
			mush[r.FarmID] = times
		case beehive.ToolCode:
			honey[r.FarmID] = beehive.ParseAll(r.Settings).FullAt() // 多個蜂箱時是最早存滿的那個（2026-12-06）
		case npcorder.ToolCode:
			at := npcorder.Parse(r.Settings).NewOrdersAt()
			orders[r.FarmID] = &at
		case boat.ToolCode: // 2026-12-21 釣魚深化：出航過才提醒
			st := boat.Parse(r.Settings)
			if at := st.NextTripAt(); !at.IsZero() {
				boats[r.FarmID] = &at
			}
			coast[r.FarmID] = st.Level >= boat.LevelCoast // 🌊 漲潮提醒（第 7 批）
		}
	}
	return mush, honey, orders, boats, coast, err
}

// raceReminderTail 賽跑提醒的第二行：有設定直播頻道時說在官方群組直播（有邀請連結就附上），沒有時說結束後在面板公布。
func raceReminderTail(lang string) string {
	c := racing.Current()
	if c.BroadcastChannelID == "" {
		return "\n" + i18n.Text(lang, "比賽結束後在「🏇 動物競賽」公布名次與派彩。")
	}
	tail := "\n" + i18n.Text(lang, "比賽在官方群組的頻道直播，結束後在「🏇 動物競賽」公布名次與派彩。")
	if c.OfficialInviteURL != "" {
		tail += "\n🔗 " + c.OfficialInviteURL
	}
	return tail
}
