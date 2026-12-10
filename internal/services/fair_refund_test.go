package services

import "testing"

// 品評會停辦（2026-12-10）：還沒結算的報名由背景結算退回報名費與作品；已結算、已退費的不動，也不會重複退。
func TestRefundActiveFairs(t *testing.T) {
	e := setup(t)
	g1, g2 := e.group("主群組"), e.group("第二群組")
	a, b, c := e.farmer("阿明", g1), e.farmer("小美", g1), e.farmer("阿德", g2)
	for _, pid := range []int64{a, b, c} {
		e.setGoldRecorded(pid, 1_000)
	}
	entry := func(gid, pid int64, week, code, status string) {
		e.exec(`INSERT INTO fair_entries (group_id, week_start, player_id, farm_id, category, item_code, item_name,
			quality, mutation, base_value, judge_score, votes, fee, reward, status)
			SELECT $1, $2::date, $3, f.id, 'crop', $4, $4, 'normal', 'none', 10, 10, 0, 200, 0, $5
			FROM farms f WHERE f.player_id = $3`, gid, week, pid, code, status)
	}
	entry(g1, a, "2026-12-07", "wheat", "active")
	entry(g1, b, "2026-12-07", "corn", "active")
	entry(g2, c, "2026-12-07", "wheat", "active")
	entry(g1, a, "2026-11-30", "wheat", "settled")
	entry(g1, b, "2026-11-23", "wheat", "refunded")

	if n, err := e.s.RefundActiveFairs(e.ctx); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	for _, pid := range []int64{a, b, c} {
		if gold := e.gold(pid); gold != 1_200 {
			t.Fatalf("player %d gold = %d，應退回報名費 200", pid, gold)
		}
	}
	if e.qty(a, "wheat") != 1 || e.qty(b, "corn") != 1 || e.qty(c, "wheat") != 1 {
		t.Fatal("作品沒有退回", e.qty(a, "wheat"), e.qty(b, "corn"), e.qty(c, "wheat"))
	}
	if n := e.scalar("SELECT count(*)::int FROM fair_entries WHERE status = 'active'"); n != 0 {
		t.Fatal(n)
	}
	if n := e.scalar("SELECT count(*)::int FROM fair_entries WHERE status = 'settled'"); n != 1 {
		t.Fatal("已結算的不能改", n)
	}
	if n := e.scalar("SELECT count(*)::int FROM game_transactions WHERE event_type = 'fair_reward'"); n != 3 {
		t.Fatal(n)
	}
	if n, err := e.s.RefundActiveFairs(e.ctx); err != nil || n != 0 {
		t.Fatal("不能重複退費", n, err)
	}
	e.invariant()
}
