package services

// 提醒私訊（Go 版新增，2026-12-04）：開啟設定、認領到期的提醒、同一件事只提醒一次、送信失敗退回、對方關閉私訊、暫停。

import (
	"strings"
	"testing"
	"time"

	"farmgm/internal/game/gameerr"
)

func TestReminderClaim(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	a := e.farmer("阿明", g)
	who := ReminderWho{DiscordUserID: "u1", GuildID: "g1", ChannelID: "c1", Lang: "zh-TW"}
	_, err := e.s.UpdateReminder(e.ctx, a, ReminderWho{}, ReminderChange{QuietOff: true})
	wantMsg(t, err, gameerr.Validation, "Discord")
	if v := must[ReminderView](t)(e.s.Reminder(e.ctx, a)); v.Exists || v.Enabled || len(v.Kinds) != 3 {
		t.Fatalf("還沒開啟：%+v", v)
	}
	on := true
	e.ok(e.s.UpdateReminder(e.ctx, a, who, ReminderChange{QuietOff: true})) // 測試不受時鐘落在安靜時段影響
	e.ok(e.s.UpdateReminder(e.ctx, a, who, ReminderChange{Enable: &on}))
	e.ok(e.s.UpdateReminder(e.ctx, a, who, ReminderChange{ToggleKind: "lab"}))
	if v := must[ReminderView](t)(e.s.Reminder(e.ctx, a)); !v.Enabled || len(v.Kinds) != 4 || v.QuietStart != nil {
		t.Fatalf("%+v", v)
	}
	if _, n := must2(t)(e.s.ClaimDueReminders(e.ctx, 500)); n != 1 {
		t.Fatal("剛開啟會檢查一次", n)
	}
	e.grow(a, 1, "strawberry")
	e.clock.Advance(3 * day) // 推進時鐘，再把成熟時間改成 40 分鐘前（熟了超過 30 分鐘、還沒乾枯）
	e.exec("UPDATE farm_plots SET ready_at = $1 WHERE crop_type_id IS NOT NULL", e.clock.Now().Add(-40*time.Minute))
	e.exec("UPDATE farm_reminders SET next_check_at = $1", e.clock.Now())
	jobs, n := must2(t)(e.s.ClaimDueReminders(e.ctx, 500))
	if n != 1 || len(jobs) != 1 || !strings.Contains(strings.Join(jobs[0].Lines, "\n"), "成熟") || jobs[0].GuildID != "g1" {
		t.Fatalf("%d %+v", n, jobs)
	}
	// 同一件事只提醒一次
	e.exec("UPDATE farm_reminders SET next_check_at = $1", e.clock.Now())
	if jobs2, _ := must2(t)(e.s.ClaimDueReminders(e.ctx, 500)); len(jobs2) != 0 {
		t.Fatal("已提醒過", jobs2)
	}
	// 暫時失敗：退回標記，稍後重試
	must[bool](t)(true, e.s.ReminderFailed(e.ctx, jobs[0], false))
	e.clock.Advance(120)
	jobs, _ = must2(t)(e.s.ClaimDueReminders(e.ctx, 500))
	if len(jobs) != 1 || jobs[0].FailCount != 1 {
		t.Fatal("退回後再送一次", jobs)
	}
	must[bool](t)(true, e.s.ReminderDelivered(e.ctx, jobs[0].FarmID, "dm1"))
	if e.scalar("SELECT fail_count FROM farm_reminders") != 0 {
		t.Fatal("送出後清除失敗次數")
	}
	// 對方關閉私訊：自動關閉，面板說明
	must[bool](t)(true, e.s.ReminderFailed(e.ctx, jobs[0], true))
	if v := must[ReminderView](t)(e.s.Reminder(e.ctx, a)); v.Enabled || v.DisabledReason != "dm_closed" {
		t.Fatalf("%+v", v)
	}
	// 重新開啟、私訊裡的暫停
	e.ok(e.s.UpdateReminder(e.ctx, a, who, ReminderChange{Enable: &on}))
	until := must[time.Time](t)(e.s.PauseRemindersByDiscord(e.ctx, "u1"))
	if v := must[ReminderView](t)(e.s.Reminder(e.ctx, a)); v.PausedUntil == nil || !v.PausedUntil.Equal(until) || v.DisabledReason != "" {
		t.Fatalf("%+v", v)
	}
	_, err = e.s.PauseRemindersByDiscord(e.ctx, "nobody")
	wantMsg(t, err, gameerr.NotFound, "找不到")
}

func must2(t *testing.T) func([]ReminderJob, int, error) ([]ReminderJob, int) {
	return func(j []ReminderJob, n int, err error) ([]ReminderJob, int) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return j, n
	}
}

// NPC 新訂單提醒（2026-12-05 使用者反映 NPC 換新單不會提醒）：補單時間到了、有空位才提醒，同一批只提醒一次。
func TestReminderNpcOrders(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	a := e.farmer("阿明", g)
	who := ReminderWho{DiscordUserID: "u1", GuildID: "g1", ChannelID: "c1", Lang: "zh-TW"}
	on := true
	e.ok(e.s.UpdateReminder(e.ctx, a, who, ReminderChange{QuietOff: true}))
	e.ok(e.s.UpdateReminder(e.ctx, a, who, ReminderChange{Enable: &on}))
	for _, k := range []string{"ready", "wither", "explore", "orders"} { // 只留 NPC 新訂單
		e.ok(e.s.UpdateReminder(e.ctx, a, who, ReminderChange{ToggleKind: k}))
	}
	if v := must[ReminderView](t)(e.s.Reminder(e.ctx, a)); len(v.Kinds) != 1 || v.Kinds[0] != "orders" {
		t.Fatalf("%+v", v)
	}
	e.s.TreasureRng = func() float64 { return 0.99 }
	v := must[NpcOrdersView](t)(e.r.NpcOrders(e.ctx, a)) // 打開訂單頁：補滿 3 張，4 小時後再補
	e.ok(e.r.RerollNpcOrder(e.ctx, a, v.Orders[0].ID))
	claim := func() []ReminderJob {
		e.exec("UPDATE farm_reminders SET next_check_at = $1, last_dm_at = NULL", e.clock.Now())
		jobs, _ := must2(t)(e.s.ClaimDueReminders(e.ctx, 500))
		return jobs
	}
	if jobs := claim(); len(jobs) != 0 {
		t.Fatal("剛補滿，還沒有新訂單", jobs)
	}
	e.clock.Advance(7 * 3600) // 補單時間到了，訂單最多 6 小時也都過期了
	jobs := claim()
	if len(jobs) != 1 || !strings.Contains(strings.Join(jobs[0].Lines, "\n"), "NPC 訂單") {
		t.Fatal("新訂單上門", jobs)
	}
	must[bool](t)(true, e.s.ReminderDelivered(e.ctx, jobs[0].FarmID, "dm1"))
	if jobs := claim(); len(jobs) != 0 {
		t.Fatal("同一批只提醒一次", jobs)
	}
}

// 世界 Boss 開始提醒（2026-12-06 使用者要求）：全服與自己群組的活動開始時提醒，其他群組的不提醒，同一場只提醒一次。
func TestReminderWorldBoss(t *testing.T) {
	e := setup(t)
	g, other := e.group("主群組"), e.group("別的群組")
	a := e.farmer("阿明", g)
	who := ReminderWho{DiscordUserID: "u1", GuildID: "g1", ChannelID: "c1", Lang: "zh-TW"}
	on := true
	e.ok(e.s.UpdateReminder(e.ctx, a, who, ReminderChange{QuietOff: true}))
	e.ok(e.s.UpdateReminder(e.ctx, a, who, ReminderChange{Enable: &on}))
	for _, k := range []string{"ready", "wither", "explore", "boss"} { // 只留世界 Boss
		e.ok(e.s.UpdateReminder(e.ctx, a, who, ReminderChange{ToggleKind: k}))
	}
	claim := func() []ReminderJob {
		e.exec("UPDATE farm_reminders SET next_check_at = $1, last_dm_at = NULL", e.clock.Now())
		jobs, _ := must2(t)(e.s.ClaimDueReminders(e.ctx, 500))
		return jobs
	}
	e.boss(other, bossOpt{}) // 別的群組：看不到
	e.boss(g, bossOpt{startIn: 3600})
	if jobs := claim(); len(jobs) != 0 {
		t.Fatal("自己群組的還沒開始、別的群組不提醒", jobs)
	}
	e.clock.Advance(3600)
	jobs := claim()
	if len(jobs) != 1 || !strings.Contains(strings.Join(jobs[0].Lines, "\n"), "世界 Boss") {
		t.Fatal("開始了", jobs)
	}
	must[bool](t)(true, e.s.ReminderDelivered(e.ctx, jobs[0].FarmID, "dm1"))
	if jobs := claim(); len(jobs) != 0 {
		t.Fatal("同一場只提醒一次", jobs)
	}
	e.clock.Advance(60)
	e.boss(g, bossOpt{global: true})
	if jobs := claim(); len(jobs) != 1 {
		t.Fatal("全服活動開始", jobs)
	}
}
