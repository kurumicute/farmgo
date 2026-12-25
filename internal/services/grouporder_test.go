package services

// 群組合作訂單（2026-12-06，Migration 0053）：產生、只有成員能看、多人交貨、交齊後各自領獎、冷卻後下一張、逾時。

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"farmgm/internal/db"
	eventrules "farmgm/internal/game/events"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/grouporder"
	"farmgm/internal/game/questboard"
	"farmgm/internal/game/reminder"
)

func TestGroupOrder(t *testing.T) {
	e := setup(t)
	g, other := e.group("主群組"), e.group("別的群組")
	a, b := e.farmer("阿明", g), e.farmer("小美", g)
	c := e.farmer("路人", other)
	e.s.TreasureRng = func() float64 { return 0 }
	e.exec("UPDATE farms SET warehouse_capacity = 5000") // 訂單數量很多
	view := func(pid int64) GroupOrderView { return must[GroupOrderView](t)(e.r.GroupOrder(e.ctx, g, pid)) }

	_, err := e.r.GroupOrder(e.ctx, g, c)
	wantKind(t, err, gameerr.NotGroupMember)
	v := view(a)
	if v.ID == 0 || v.Status != "open" || len(v.Lines) != grouporder.Lines || v.Members != 2 || v.Client.Name == "" {
		t.Fatalf("%+v", v)
	}
	if again := view(b); again.ID != v.ID {
		t.Fatal("同時只有一張", again.ID, v.ID)
	}
	if n := e.scalar("SELECT count(*) FROM group_orders"); n != 1 {
		t.Fatal(n)
	}

	// 阿明交第一種，差 1 個；小美交 5 個只會交 1 個
	l0 := v.Lines[0]
	e.setInv(a, l0.Code, "normal", "none", l0.Qty-1)
	// 指定數量（2026-12-19）：先交 2 個，剩下的再交完；負數不行
	_, err = e.r.DeliverGroupOrder(e.ctx, g, a, v.ID, l0.Code, -1)
	wantMsg(t, err, gameerr.Validation, "數量必須大於 0")
	if l0.Qty < 4 {
		t.Fatal("訂單數量太少", l0.Qty)
	}
	r := e.ok(e.r.DeliverGroupOrder(e.ctx, g, a, v.ID, l0.Code, 2))
	if r.GoldDelta != grouporder.Pay(l0.Price, 200) || e.qty(a, l0.Code) != l0.Qty-3 || strings.Contains(r.Message, "已經交齊") {
		t.Fatal(r.Message, r.GoldDelta)
	}
	r = e.ok(e.r.DeliverGroupOrder(e.ctx, g, a, v.ID, l0.Code, 0))
	if r.GoldDelta != grouporder.Pay(l0.Price, (l0.Qty-3)*100) || e.qty(a, l0.Code) != 0 {
		t.Fatal(r.Message, r.GoldDelta)
	}
	e.setInv(b, l0.Code, "normal", "none", 5)
	r = e.ok(e.r.DeliverGroupOrder(e.ctx, g, b, v.ID, l0.Code, 0))
	if r.GoldDelta != grouporder.Pay(l0.Price, 100) || !strings.Contains(r.Message, "已經交齊") || e.qty(b, l0.Code) != 4 {
		t.Fatal(r.Message)
	}
	_, err = e.r.DeliverGroupOrder(e.ctx, g, b, v.ID, l0.Code, 0)
	wantMsg(t, err, gameerr.Validation, "已經交齊")
	_, err = e.r.DeliverGroupOrder(e.ctx, g, c, v.ID, l0.Code, 0)
	wantKind(t, err, gameerr.NotGroupMember)
	_, err = e.r.ClaimGroupOrders(e.ctx, g, a)
	wantMsg(t, err, gameerr.Validation, "沒有可以領")

	// 小美把其他的交齊
	for _, l := range v.Lines[1:] {
		e.setInv(b, l.Code, "normal", "none", l.Qty)
		r = e.ok(e.r.DeliverGroupOrder(e.ctx, g, b, v.ID, l.Code, 0))
	}
	if !strings.Contains(r.Message, "交齊了") || !strings.Contains(r.Message, "全伺服器獲得增益") {
		t.Fatal(r.Message)
	}
	// 交齊後群組 12 小時有 2 種增益（2026-12-17；2026-12-25 起 2 種）：頁面、總覽與生效中的活動都看得到
	tiers := grouporder.BuffTiers(v.ID)
	for _, tier := range tiers {
		if !strings.Contains(r.Message, questboard.Buffs[tier].Text) {
			t.Fatal(r.Message)
		}
	}
	if got := view(a); len(tiers) != 2 || !slices.Equal(got.BuffTiers, tiers) || !got.BuffUntil.Equal(got.Now.Add(grouporder.BuffHours*time.Hour)) {
		t.Fatalf("%+v", got)
	}
	if todo := must[TodoSummary](t)(e.s.TodoSummary(e.ctx, a)); !slices.Equal(todo.OrderBuffs, tiers) {
		t.Fatalf("%+v", todo.OrderBuffs)
	}
	if todo := must[TodoSummary](t)(e.s.TodoSummary(e.ctx, c)); len(todo.OrderBuffs) != 0 {
		t.Fatal("別的群組沒有增益", todo.OrderBuffs)
	}
	active := func(pid int64) []*eventrules.Event {
		return must[[]*eventrules.Event](t)(inTx(e.ctx, e.s, func(tx *db.Tx) ([]*eventrules.Event, error) {
			farm, err := e.s.farmOf(e.ctx, tx, pid)
			if err != nil {
				return nil, err
			}
			return e.s.activeEvents(e.ctx, tx, farm)
		}))
	}
	bonus := func(pid int64) map[string]int { // 每種增益目前的合計
		evs := active(pid)
		return map[string]int{"easy": eventrules.BonusOf(evs, "grow_reduction_pct", nil).Value,
			"normal": eventrules.BonusOf(evs, "sell_price_pct", nil).Value, "hard": eventrules.BonusOf(evs, "mutation_bonus_bp", nil).Value}
	}
	unit := map[string]int{"easy": 5, "normal": 5, "hard": 50}
	want := map[string]int{"easy": 0, "normal": 0, "hard": 0}
	for _, tier := range tiers {
		want[tier] = unit[tier]
	}
	if got := bonus(a); !maps.Equal(got, want) {
		t.Fatal(got, want)
	}
	// 委託板完成同一種時疊加（2026-12-25），總覽兩邊都列
	tier := tiers[0]
	if _, err := e.s.EnsureWeeklyQuestBoards(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.exec("UPDATE quests SET status = 'completed', completed_at = $1 WHERE group_id = $2 AND created_by = $3",
		e.clock.Now(), g, questboard.CreatorPrefix+tier)
	want[tier] = 2 * unit[tier]
	if got := bonus(a); !maps.Equal(got, want) {
		t.Fatal("和委託的同一種疊加", got, want)
	}
	if todo := must[TodoSummary](t)(e.s.TodoSummary(e.ctx, a)); !slices.Equal(todo.OrderBuffs, tiers) || len(todo.BoardBuffs) != 1 {
		t.Fatalf("%+v %+v", todo.BoardBuffs, todo.OrderBuffs)
	}
	// 12 小時內又交齊一張：同一種合作訂單增益只算一次，不會一直往上疊
	e.exec(`INSERT INTO group_orders (group_id, client, items, status, created_at, expires_at, ended_at)
		SELECT group_id, client, items, 'done', created_at, expires_at, ended_at - interval '1 hour' FROM group_orders, generate_series(1, 6)`)
	for got, k := bonus(a), 0; k < len(questboard.Tiers); k++ {
		most := unit[questboard.Tiers[k]]
		if questboard.Tiers[k] == tier {
			most *= 2
		}
		if got[questboard.Tiers[k]] > most {
			t.Fatal("合作訂單的同一種增益不重複", got)
		}
	}
	e.exec("DELETE FROM group_orders WHERE id <> $1", v.ID)
	e.exec("UPDATE quests SET status = 'active', completed_at = NULL")
	v = view(a)
	if v.Status != "done" || v.Contributors != 2 || v.MyValue != l0.Price*(l0.Qty-1) || v.Top[0].PlayerID != b ||
		v.NextAt == nil || !v.NextAt.Equal(v.Now.Add(grouporder.CooldownHours*time.Hour)) || v.Claimable != grouporder.Bonus(v.MyValue) {
		t.Fatalf("%+v", v)
	}
	r = e.ok(e.r.ClaimGroupOrders(e.ctx, g, a))
	if r.GoldDelta != grouporder.Bonus(l0.Price*(l0.Qty-1)) {
		t.Fatal(r.Message)
	}
	_, err = e.r.ClaimGroupOrders(e.ctx, g, a)
	wantMsg(t, err, gameerr.Validation, "沒有可以領")

	// 冷卻中不產生；過了冷卻才有下一張
	e.clock.Advance(3600)
	if v := view(a); v.Status != "done" {
		t.Fatal("冷卻中", v.Status)
	}
	e.clock.Advance(grouporder.CooldownHours * 3600)
	next := view(a)
	if next.Status != "open" || next.ID == v.ID || next.Claimable != 0 {
		t.Fatalf("%+v", next)
	}
	// 小美還能領上一張
	if view(b).Claimable == 0 {
		t.Fatal("小美還沒領")
	}
	e.ok(e.r.ClaimGroupOrders(e.ctx, g, b))

	// 逾時
	e.clock.Advance(grouporder.DurationHours * 3600)
	e.setInv(a, next.Lines[0].Code, "normal", "none", 1)
	_, err = e.r.DeliverGroupOrder(e.ctx, g, a, next.ID, next.Lines[0].Code, 0)
	wantMsg(t, err, gameerr.Validation, "已經結束")
	if v := view(a); v.Status != "expired" || v.ID != next.ID {
		t.Fatalf("%+v", v)
	}
	e.invariant()
}

// TestOrdersAcceptMutations 巨型、快速生長、水晶、豐收作物都能交（單價和普通的相同）；黃金、夜光、珍稀變種不收（2026-12-25）。
func TestOrdersAcceptMutations(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	a := e.farmer("阿明", g)
	e.s.TreasureRng = func() float64 { return 0 }
	e.exec("UPDATE farms SET warehouse_capacity = 5000")
	v := must[GroupOrderView](t)(e.r.GroupOrder(e.ctx, g, a))
	l0 := v.Lines[0]
	put := func(mutation string, n int) { // 管理員方法不收實驗室突變，直接寫資料庫
		e.exec(`INSERT INTO inventory_items (farm_id, item_code, quality, mutation, quantity)
			SELECT id, $2, 'normal', $3, $4 FROM farms WHERE player_id = $1`, a, l0.Code, mutation, n)
	}
	put("golden", 3)
	put("glow", 3)
	_, err := e.r.DeliverGroupOrder(e.ctx, g, a, v.ID, l0.Code, 0)
	wantKind(t, err, gameerr.InsufficientItems)
	for _, m := range []string{"giant", "fast", "crystal", "bountiful"} {
		put(m, 1)
	}
	if v = must[GroupOrderView](t)(e.r.GroupOrder(e.ctx, g, a)); v.Lines[0].Have != 4 || v.Lines[0].HaveValue != 4*l0.Price {
		t.Fatalf("%+v", v.Lines[0])
	}
	if r := e.ok(e.r.DeliverGroupOrder(e.ctx, g, a, v.ID, l0.Code, 0)); r.GoldDelta != grouporder.Pay(l0.Price, 400) {
		t.Fatal(r.Message, r.GoldDelta)
	}
	for m, want := range map[string]int{"golden": 3, "glow": 3, "giant": 0, "fast": 0, "crystal": 0, "bountiful": 0} { // 不收的原封不動
		if n := e.scalar(`SELECT coalesce(sum(i.quantity), 0)::int FROM inventory_items i JOIN farms f ON f.id = i.farm_id
			WHERE f.player_id = $1 AND i.item_code = $2 AND i.mutation = $3`, a, l0.Code, m); n != want {
			t.Fatal(m, n, want)
		}
	}
}

// TestGroupOrderQualityCrops 有品質的作物也能交合作訂單（2026-12-19 確認）：先交普通品質，不夠才交優良以上；
// 條件、報酬、貢獻都看價值（2026-12-23）：優良算 1.2 個普通品質，需要的個數比較少。
func TestGroupOrderQualityCrops(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	a := e.farmer("阿明", g)
	e.s.TreasureRng = func() float64 { return 0 }
	e.exec("UPDATE farms SET warehouse_capacity = 5000")
	v := must[GroupOrderView](t)(e.r.GroupOrder(e.ctx, g, a))
	l0 := v.Lines[0]
	e.setInv(a, l0.Code, "normal", "none", 1)
	e.setInv(a, l0.Code, "legendary", "none", 1)
	e.setInv(a, l0.Code, "good", "none", l0.Qty)
	if v = must[GroupOrderView](t)(e.r.GroupOrder(e.ctx, g, a)); v.Lines[0].Have != l0.Qty+2 {
		t.Fatal("持有數量要含有品質的", v.Lines[0].Have)
	}
	r := e.ok(e.r.DeliverGroupOrder(e.ctx, g, a, v.ID, l0.Code, 0))
	need := (l0.Qty*100 - 100 + 119) / 120 // 普通 1 個之後還要幾個優良
	if r.GoldDelta != grouporder.Pay(l0.Price, 100+need*120) || need >= l0.Qty-1 {
		t.Fatal(r.Message, r.GoldDelta)
	}
	left := func(q string) int {
		return e.scalar(`SELECT coalesce(sum(i.quantity), 0)::int FROM inventory_items i JOIN farms f ON f.id = i.farm_id
			WHERE f.player_id = $1 AND i.item_code = $2 AND i.quality = $3`, a, l0.Code, q)
	}
	// 先扣普通 1 個、再扣優良 need 個；傳說不動
	if left("normal") != 0 || left("good") != l0.Qty-need || left("legendary") != 1 {
		t.Fatal(left("normal"), left("good"), left("legendary"))
	}
}

// 份量只算近 7 天有玩的成員（2026-12-25）；期限 48 小時；快到期還沒交齊時私訊提醒。
func TestGroupOrderActiveMembersAndReminder(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	a := e.farmer("阿明", g)
	for i := range 9 {
		pid := e.farmer("離開"+strconv.Itoa(i), g)
		if i >= 3 {
			e.exec("UPDATE farms SET updated_at = '2025-01-01' WHERE player_id = $1", pid)
		}
	}
	e.s.TreasureRng = func() float64 { return 0 }
	view := func() GroupOrderView { return must[GroupOrderView](t)(e.r.GroupOrder(e.ctx, g, a)) }
	v := view()
	if v.Members != 4 || v.Reminding || !v.Expires.Equal(e.clock.Now().Add(48*time.Hour)) {
		t.Fatalf("%+v", v)
	}
	need := 0
	for _, l := range v.Lines {
		need += l.Need
	}
	if low, high := 4*grouporder.ValuePerMember, 5*grouporder.ValuePerMember; need < low || need > high {
		t.Fatal("份量要照 4 個有玩的人算", need)
	}
	// 按「快到期提醒我」：第一次使用提醒時只勾選這一項
	who := ReminderWho{DiscordUserID: "1", GuildID: "2", ChannelID: "3", Lang: "zh-TW"}
	r := e.ok(e.s.UpdateReminder(e.ctx, a, who, ReminderChange{AddKind: reminder.KindCoop}))
	if !strings.Contains(r.Message, "合作訂單快到期") || !view().Reminding {
		t.Fatal(r.Message)
	}
	if rv := must[ReminderView](t)(e.s.Reminder(e.ctx, a)); !rv.Enabled || !slices.Equal(rv.Kinds, []string{reminder.KindCoop}) {
		t.Fatalf("%+v", rv)
	}
	_, err := e.s.UpdateReminder(e.ctx, a, who, ReminderChange{AddKind: "nope"})
	wantKind(t, err, gameerr.Validation)
	e.exec("UPDATE farm_reminders SET quiet_start = NULL, quiet_end = NULL")
	due := func() []ReminderJob {
		e.exec("UPDATE farm_reminders SET next_check_at = '2025-01-01'")
		jobs, _, err := e.s.ClaimDueReminders(e.ctx, 100)
		if err != nil {
			t.Fatal(err)
		}
		return jobs
	}
	e.clock.Advance(41 * 3600)
	if jobs := due(); len(jobs) != 0 {
		t.Fatalf("還有 7 小時，不提醒：%+v", jobs)
	}
	e.clock.Advance(2 * 3600)
	if jobs := due(); len(jobs) != 1 || !strings.Contains(jobs[0].Lines[0], "還沒交齊") {
		t.Fatalf("%+v", jobs)
	}
	if jobs := due(); len(jobs) != 0 {
		t.Fatal("同一張只提醒一次")
	}
	// 之後再勾選別的項目：保留原本的
	e.ok(e.s.UpdateReminder(e.ctx, a, who, ReminderChange{AddKind: reminder.KindBoss}))
	if rv := must[ReminderView](t)(e.s.Reminder(e.ctx, a)); len(rv.Kinds) != 2 {
		t.Fatalf("%+v", rv)
	}
	// 交齊的訂單不提醒
	e.exec("UPDATE group_orders SET status = 'done', ended_at = $1", e.clock.Now())
	e.exec("UPDATE farm_reminders SET sent = '{}'::json")
	if jobs := due(); len(jobs) != 0 {
		t.Fatalf("%+v", jobs)
	}
}
