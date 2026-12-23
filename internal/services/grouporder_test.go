package services

// 群組合作訂單（2026-12-06，Migration 0053）：產生、只有成員能看、多人交貨、交齊後各自領獎、冷卻後下一張、逾時。

import (
	"strings"
	"testing"
	"time"

	"farmgm/internal/db"
	eventrules "farmgm/internal/game/events"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/grouporder"
	"farmgm/internal/game/questboard"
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
	// 交齊後群組 12 小時有一個委託增益（2026-12-17）：頁面、總覽與生效中的活動都看得到
	tier := grouporder.BuffTier(v.ID)
	if got := view(a); got.BuffTier != tier || !got.BuffUntil.Equal(got.Now.Add(grouporder.BuffHours*time.Hour)) {
		t.Fatalf("%+v", got)
	}
	if todo := must[TodoSummary](t)(e.s.TodoSummary(e.ctx, a)); len(todo.OrderBuffs) != 1 || todo.OrderBuffs[0] != tier {
		t.Fatalf("%+v", todo.OrderBuffs)
	}
	if todo := must[TodoSummary](t)(e.s.TodoSummary(e.ctx, c)); len(todo.OrderBuffs) != 0 {
		t.Fatal("別的群組沒有增益", todo.OrderBuffs)
	}
	buffs := func(pid int64) []int64 {
		evs := must[[]*eventrules.Event](t)(inTx(e.ctx, e.s, func(tx *db.Tx) ([]*eventrules.Event, error) {
			farm, err := e.s.farmOf(e.ctx, tx, pid)
			if err != nil {
				return nil, err
			}
			return e.s.activeEvents(e.ctx, tx, farm)
		}))
		var ids []int64
		for _, ev := range evs {
			if ev.ID <= -2 && ev.ID >= -4 {
				ids = append(ids, ev.ID)
			}
		}
		return ids
	}
	if ids := buffs(a); len(ids) != 1 || ids[0] != questboard.Buffs[tier].EventID {
		t.Fatal(ids)
	}
	// 委託板完成同一種時不重複疊加，總覽也只列在委託增益
	if _, err := e.s.EnsureWeeklyQuestBoards(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.exec("UPDATE quests SET status = 'completed', completed_at = $1 WHERE group_id = $2 AND created_by = $3",
		e.clock.Now(), g, questboard.CreatorPrefix+tier)
	if ids := buffs(a); len(ids) != 1 {
		t.Fatal("同一種增益只算一次", ids)
	}
	if todo := must[TodoSummary](t)(e.s.TodoSummary(e.ctx, a)); len(todo.OrderBuffs) != 0 || len(todo.BoardBuffs) != 1 {
		t.Fatalf("%+v %+v", todo.BoardBuffs, todo.OrderBuffs)
	}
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
