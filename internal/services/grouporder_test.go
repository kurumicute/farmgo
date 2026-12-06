package services

// 群組合作訂單（2026-12-06，Migration 0053）：產生、只有成員能看、多人交貨、交齊後各自領獎、冷卻後下一張、逾時。

import (
	"strings"
	"testing"
	"time"

	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/grouporder"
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
	r := e.ok(e.r.DeliverGroupOrder(e.ctx, g, a, v.ID, l0.Code))
	if r.GoldDelta != grouporder.Pay(l0.Price, l0.Qty-1) || e.qty(a, l0.Code) != 0 {
		t.Fatal(r.Message, r.GoldDelta)
	}
	e.setInv(b, l0.Code, "normal", "none", 5)
	r = e.ok(e.r.DeliverGroupOrder(e.ctx, g, b, v.ID, l0.Code))
	if r.GoldDelta != grouporder.Pay(l0.Price, 1) || !strings.Contains(r.Message, "只差 1 個") || e.qty(b, l0.Code) != 4 {
		t.Fatal(r.Message)
	}
	_, err = e.r.DeliverGroupOrder(e.ctx, g, b, v.ID, l0.Code)
	wantMsg(t, err, gameerr.Validation, "已經交齊")
	_, err = e.r.DeliverGroupOrder(e.ctx, g, c, v.ID, l0.Code)
	wantKind(t, err, gameerr.NotGroupMember)
	_, err = e.r.ClaimGroupOrders(e.ctx, g, a)
	wantMsg(t, err, gameerr.Validation, "沒有可以領")

	// 小美把其他的交齊
	for _, l := range v.Lines[1:] {
		e.setInv(b, l.Code, "normal", "none", l.Qty)
		r = e.ok(e.r.DeliverGroupOrder(e.ctx, g, b, v.ID, l.Code))
	}
	if !strings.Contains(r.Message, "交齊了") {
		t.Fatal(r.Message)
	}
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
	_, err = e.r.DeliverGroupOrder(e.ctx, g, a, next.ID, next.Lines[0].Code)
	wantMsg(t, err, gameerr.Validation, "已經結束")
	if v := view(a); v.Status != "expired" || v.ID != next.ID {
		t.Fatalf("%+v", v)
	}
	e.invariant()
}
