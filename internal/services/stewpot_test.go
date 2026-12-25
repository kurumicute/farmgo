package services

// 大鍋菜（2026-12-22，Migration 0066）：掌廚開鍋、每人上限、煮好、盛一碗、加湯、換群組、四種增益。

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/stewpot"
)

func (e *env) stew(pid int64) StewView {
	e.t.Helper()
	return must[StewView](e.t)(e.r.StewPot(e.ctx, pid))
}

// fillStew 讓 pid 把這一格放滿（測試用：每次給剛好夠的麵粉／雞蛋／小麥）。
func (e *env) fillStew(pid int64, slot string) ActionResult {
	e.t.Helper()
	switch slot {
	case stewpot.Veg:
		e.give(pid, "wheat", 500)
		return e.ok(e.r.PutStew(e.ctx, pid, stewpot.Garden, slot, "wheat", 500))
	case stewpot.Wild:
		e.give(pid, "egg", 200)
		return e.ok(e.r.PutStew(e.ctx, pid, stewpot.Garden, slot, "egg", 200))
	case stewpot.Staple:
		e.give(pid, "flour", 200)
		return e.ok(e.r.PutStew(e.ctx, pid, stewpot.Garden, slot, "flour", 200))
	}
	for range 8 {
		e.addFish(pid, "loach", "common", 100, 300)
	}
	return e.ok(e.r.PutStew(e.ctx, pid, stewpot.Garden, slot, "loach", 8))
}

func TestStewPotSoloServer(t *testing.T) {
	e := setup(t)
	pid := e.player()
	v := e.stew(pid)
	if !v.Cooking || !v.Locked || v.PotID != 0 || len(v.Slots) != 4 || v.Slots[0].Target != 200 || v.SlotLimit != 4 {
		t.Fatalf("%+v", v)
	}
	_, err := e.r.PutStew(e.ctx, pid, stewpot.Garden, stewpot.Veg, "wheat", 1)
	wantMsg(t, err, gameerr.Validation, "農場 Lv.2 以上")
	e.farmLevel(pid, 5, 0)
	e.give(pid, "wheat", 5)
	_, err = e.r.PutStew(e.ctx, pid, "", stewpot.Veg, "wheat", 1)
	wantMsg(t, err, gameerr.Validation, "先選要煮什麼菜")
	_, err = e.r.PutStew(e.ctx, pid, stewpot.Garden, stewpot.Sea, "wheat", 1)
	wantKind(t, err, gameerr.InsufficientItems)
	_, err = e.r.PutStew(e.ctx, pid, stewpot.Garden, "nope", "wheat", 1)
	wantKind(t, err, gameerr.NotFound)
	_, err = e.r.PutStew(e.ctx, pid, stewpot.Garden, stewpot.Veg, "wheat", 0)
	wantKind(t, err, gameerr.Validation)
	if n := e.scalar("SELECT count(*) FROM group_pots"); n != 0 {
		t.Fatal("失敗時不留空鍋", n)
	}
	// 黃金作物不能放
	e.exec("UPDATE inventory_items SET mutation = 'golden' WHERE item_code = 'wheat'")
	_, err = e.r.PutStew(e.ctx, pid, stewpot.Garden, stewpot.Veg, "wheat", 1)
	wantKind(t, err, gameerr.InsufficientItems)
	// 史詩、傳說魚、羊毛、香包都不在清單
	e.addFish(pid, "loach", "epic", 100, 500)
	for _, c := range []string{"wool", "lucky_sachet", "pet_treat"} {
		e.give(pid, c, 5)
	}
	for _, s := range e.stew(pid).Slots {
		if len(s.Foods) != 0 {
			t.Fatalf("%s 不該有 %+v", s.Name, s.Foods)
		}
	}
	// 一個人可以把 4 格都放滿；多的留在身上
	r := e.fillStew(pid, stewpot.Veg)
	if !strings.Contains(r.Message, "掌廚") || !strings.Contains(r.Message, "放到滿就好") || !strings.Contains(r.Message, "夠盛一碗") {
		t.Fatal(r.Message)
	}
	if left := e.qty(pid, "wheat"); left == 0 {
		t.Fatal("多的要留著")
	}
	_, err = e.r.PutStew(e.ctx, pid, "", stewpot.Veg, "wheat", 1)
	wantMsg(t, err, gameerr.Validation, "已經滿了")
	e.fillStew(pid, stewpot.Wild)
	e.fillStew(pid, stewpot.Staple)
	r = e.fillStew(pid, stewpot.Sea)
	if !strings.Contains(r.Message, "煮好了") {
		t.Fatal(r.Message)
	}
	v = e.stew(pid)
	if v.Cooking || v.Done == nil || !v.Done.Bowl || v.Done.Dish.Code != stewpot.Garden || v.NextPotAt.IsZero() || len(v.Done.Cooks) != 1 {
		t.Fatalf("%+v", v)
	}
	if td := must[TodoSummary](t)(e.s.TodoSummary(e.ctx, pid)); !td.StewBowl || td.StewBuff != nil {
		t.Fatalf("%+v", td)
	}
	_, err = e.r.PutStew(e.ctx, pid, stewpot.Garden, stewpot.Veg, "wheat", 1)
	wantMsg(t, err, gameerr.Validation, "今天的大鍋菜已經煮好了")
	// 一鍋只有一碗
	r = e.ok(e.r.EatStew(e.ctx, pid, v.Done.ID))
	if !strings.Contains(r.Message, "8 小時") {
		t.Fatal(r.Message)
	}
	_, err = e.r.EatStew(e.ctx, pid, v.Done.ID)
	wantMsg(t, err, gameerr.Validation, "已經吃過了")
	if td := must[TodoSummary](t)(e.s.TodoSummary(e.ctx, pid)); td.StewBowl || td.StewBuff == nil || td.StewBuff.Code != stewpot.Garden {
		t.Fatalf("%+v", td)
	}
	// 交易紀錄沒有金幣變動；隔天可以開下一鍋
	if n := e.scalar("SELECT count(*) FROM game_transactions WHERE event_type = 'use_item' AND gold_delta <> 0"); n != 0 {
		t.Fatal(n)
	}
	e.clock.Advance(24 * 3600)
	if v = e.stew(pid); !v.Cooking || v.PotID != 0 || v.Done != nil || v.Buff != nil {
		t.Fatalf("%+v", v)
	}
}

// 份量看價值（2026-12-25）：品質越好每個算越多，先放品質低的；豐收作物也收。
func TestStewPotCountsQuality(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.farmLevel(pid, 5, 0)
	put := func(code, quality, mutation string, n int) {
		e.exec(`INSERT INTO inventory_items (farm_id, item_code, quality, mutation, quantity)
			SELECT id, $2, $3, $4, $5 FROM farms WHERE player_id = $1`, pid, code, quality, mutation, n)
	}
	put("wheat", "legendary", "none", 2)
	put("wheat", "good", "none", 1)
	put("wheat", "normal", "bountiful", 1)
	put("wheat", "normal", "golden", 5)
	put("flour", "rare", "none", 1)
	put("flour", "normal", "none", 1)
	food := func(slot int) StewFood { t.Helper(); return e.stew(pid).Slots[slot].Foods[0] }
	wheat, flour := food(0), food(2)
	p, q := wheat.Prices[0], flour.Prices[0]
	if want := []int{p, p * 120 / 100, p * 2, p * 2}; !slices.Equal(wheat.Prices, want) || wheat.Have != 4 {
		t.Fatalf("%+v", wheat)
	}
	if want := []int{q, q * 150 / 100}; !slices.Equal(flour.Prices, want) {
		t.Fatalf("%+v", flour)
	}
	e.ok(e.r.PutStew(e.ctx, pid, stewpot.Garden, stewpot.Veg, "wheat", 3)) // 豐收、優良、1 個傳說
	if v := e.stew(pid); v.Slots[0].Amount != wheat.Value(3) || v.Slots[0].Mine != wheat.Value(3) {
		t.Fatalf("%+v", v.Slots[0])
	}
	if n := e.scalar("SELECT quantity FROM inventory_items WHERE item_code = 'wheat' AND quality = 'legendary'"); n != 1 {
		t.Fatal(n)
	}
	if n := e.scalar("SELECT quantity FROM inventory_items WHERE item_code = 'wheat' AND mutation = 'golden'"); n != 5 {
		t.Fatal("黃金作物不收", n)
	}
}

func TestStewPotTeam(t *testing.T) {
	e := setup(t)
	g, other := e.group("主群組"), e.group("別的群組")
	var ids []int64
	for i := range 5 {
		ids = append(ids, e.farmer(fmt.Sprint("玩家", i), g))
	}
	e.exec("UPDATE farms SET level = 5, warehouse_capacity = 5000")
	v := e.stew(ids[0])
	if v.SlotLimit != 1 || v.Slots[0].Target != 500 {
		t.Fatalf("%+v", v)
	}
	// 4 人以上每人只能放 1 種格子
	e.give(ids[0], "wheat", 1)
	e.give(ids[0], "egg", 1)
	e.ok(e.r.PutStew(e.ctx, ids[0], stewpot.Seafood, stewpot.Veg, "wheat", 1))
	_, err := e.r.PutStew(e.ctx, ids[0], "", stewpot.Wild, "egg", 1)
	wantMsg(t, err, gameerr.Validation, "每人最多放 1 種")
	// 菜色由掌廚決定，後來的人不能改
	e.fillStew(ids[1], stewpot.Wild)
	if v = e.stew(ids[1]); v.Dish.Code != stewpot.Seafood || v.CookCount != 2 || v.Mine != 500 || v.Chef == "" {
		t.Fatalf("%+v", v)
	}
	// 每人上限 800：目標改成 5,000 時最多放 800
	e.exec("UPDATE group_pots SET slot_target = 5000")
	e.give(ids[2], "flour", 200)
	e.ok(e.r.PutStew(e.ctx, ids[2], "", stewpot.Staple, "flour", 200))
	if v = e.stew(ids[2]); v.Mine != 800 || v.Slots[2].Room != 0 {
		t.Fatalf("%+v", v)
	}
	_, err = e.r.PutStew(e.ctx, ids[2], "", stewpot.Staple, "flour", 1)
	wantMsg(t, err, gameerr.Validation, "放滿 800 金")
	// 開鍋滿 3 天就放寬
	e.clock.Advance(72 * 3600)
	e.ok(e.r.PutStew(e.ctx, ids[0], "", stewpot.Wild, "egg", 1))
	e.exec("UPDATE group_pots SET slot_target = 800, wild = 800, veg = 800")
	e.fillStew(ids[3], stewpot.Sea)
	pot := e.stew(ids[3]).Done
	if pot == nil || !pot.Bowl {
		t.Fatalf("%+v", pot)
	}
	// 放不夠 150 的人、沒放的人要加湯；新手只要 50
	if x := e.stew(ids[4]).Done; x.Bowl || x.SoupNeed != 150 {
		t.Fatalf("%+v", x)
	}
	_, err = e.r.EatStew(e.ctx, ids[4], pot.ID)
	wantMsg(t, err, gameerr.Validation, "才能盛一碗")
	e.exec("UPDATE farms SET level = 4 WHERE player_id = $1", ids[4])
	e.give(ids[4], "shiitake", 5)
	r := e.ok(e.r.SoupStew(e.ctx, ids[4], pot.ID, "shiitake"))
	if e.qty(ids[4], "shiitake") != 4 || !strings.Contains(r.Message, "可以盛一碗") {
		t.Fatal(r.Message)
	}
	_, err = e.r.SoupStew(e.ctx, ids[4], pot.ID, "shiitake")
	wantMsg(t, err, gameerr.Validation, "不用再加湯")
	// 加湯放不夠時可以分次補
	e.give(ids[0], "flour", 1)
	if r = e.ok(e.r.SoupStew(e.ctx, ids[0], pot.ID, "flour")); !strings.Contains(r.Message, "還差") {
		t.Fatal(r.Message)
	}
	// 別的群組的人不能吃；換過去的人也吃不到舊群組的
	c := e.farmer("路人", other)
	e.farmLevel(c, 5, 0)
	_, err = e.r.EatStew(e.ctx, c, pot.ID)
	wantMsg(t, err, gameerr.Validation, "收走了")
	_, err = e.r.SoupStew(e.ctx, c, pot.ID, "flour")
	wantMsg(t, err, gameerr.Validation, "收走了")
	e.exec("UPDATE farms SET home_group_id = $2, last_group_transfer_at = $3 WHERE player_id = $1", ids[3], other, e.clock.Now())
	_, err = e.r.EatStew(e.ctx, ids[3], pot.ID)
	wantMsg(t, err, gameerr.Validation, "收走了")
	// 同一天最多 1 碗（換群組也一樣）
	e.ok(e.r.EatStew(e.ctx, ids[4], pot.ID))
	e.exec(`INSERT INTO group_pots (group_id, dish, status, players, slot_target, done_at) VALUES ($1, 'stew', 'done', 2, 400, $2)`, other, e.clock.Now())
	e.exec("INSERT INTO group_pot_contribs (pot_id, player_id, veg, bowl) SELECT max(id), $1, 400, true FROM group_pots", ids[4])
	e.exec("UPDATE farms SET home_group_id = $2, last_group_transfer_at = $3 WHERE player_id = $1", ids[4], other, e.clock.Now())
	_, err = e.r.EatStew(e.ctx, ids[4], int64(e.scalar("SELECT max(id)::int FROM group_pots")))
	wantMsg(t, err, gameerr.Validation, "今天已經吃過")
	// 24 小時後收走
	e.clock.Advance(24 * 3600)
	_, err = e.r.EatStew(e.ctx, ids[2], pot.ID)
	wantMsg(t, err, gameerr.Validation, "收走了")
}

// 同時放最後一格：不會超過目標、後到的人食材不扣，也不會同一天開第二鍋。
func TestStewPotConcurrentPut(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	var ids []int64
	for i := range 6 {
		ids = append(ids, e.farmer(fmt.Sprint("玩家", i), g))
	}
	e.exec("UPDATE farms SET level = 5, warehouse_capacity = 5000")
	for _, id := range ids {
		e.give(id, "flour", 100) // 4,500 金，單獨就超過一格
	}
	var wg sync.WaitGroup
	oks := make([]bool, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.r.PutStew(e.ctx, id, stewpot.Stew, stewpot.Staple, "flour", 100)
			oks[i] = err == nil
		}()
	}
	wg.Wait()
	n := 0
	for i, id := range ids {
		if oks[i] {
			n++
		} else if e.qty(id, "flour") != 100 {
			t.Fatal("沒放成功的人食材要留著")
		}
	}
	if pots, amount := e.scalar("SELECT count(*) FROM group_pots"), e.scalar("SELECT sum(staple) FROM group_pots"); n != 1 || pots != 1 || amount != 600 {
		t.Fatal(n, pots, amount)
	}
	if s := e.scalar("SELECT sum(staple) FROM group_pot_contribs"); s != 600 {
		t.Fatal(s)
	}
}

// serve 直接給一碗指定的菜並吃掉。
func (e *env) serve(pid int64, dish string) {
	e.t.Helper()
	e.exec(`INSERT INTO group_pots (group_id, dish, status, players, slot_target, done_at) SELECT home_group_id, $2, 'done', 1, 400, $3 FROM farms WHERE player_id = $1`,
		pid, dish, e.clock.Now())
	id := int64(e.scalar("SELECT max(id)::int FROM group_pots"))
	e.exec("INSERT INTO group_pot_contribs (pot_id, player_id, veg, bowl) VALUES ($1, $2, 400, true)", id, pid)
	e.exec("UPDATE group_pot_contribs SET eaten_at = eaten_at - interval '2 days' WHERE player_id = $1", pid)
	e.ok(e.r.EatStew(e.ctx, pid, id))
}

func TestStewBuffs(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.farmLevel(pid, 5, 100_000)
	// 🥗 田園鍋：中了多收 1 個
	e.grow(pid, 1, "wheat")
	e.grow(pid, 2, "wheat")
	e.clock.Advance(3 * 3600)
	e.serve(pid, stewpot.Garden)
	e.s.PetRng = func() float64 { return 0.05 }
	r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1))
	e.s.PetRng = func() float64 { return 0.5 }
	r2 := e.ok(e.s.HarvestCrop(e.ctx, pid, 2))
	if !strings.Contains(r.Message, "田園鍋 +1") || strings.Contains(r2.Message, "田園鍋") {
		t.Fatal(r.Message, r2.Message)
	}
	// 吃新的取代舊的：同時只有一種
	e.serve(pid, stewpot.Forest)
	if n := e.scalar("SELECT count(*) FROM farm_effects WHERE effect_code LIKE 'pot_%'"); n != 1 {
		t.Fatal(n)
	}
	// 🥘 山珍鍋：探險多抽 1 份
	trip := must[ExploreOutcome](t)(e.x.Explore(e.ctx, pid, "grassland"))
	if trip.Trip.StewRolls != 1 {
		t.Fatalf("%+v", trip.Trip)
	}
	// 🍛 奶油燉菜：加工時間 -20%
	e.exec("INSERT INTO farm_buildings (farm_id, building_code, slot, built_at) SELECT id, 'mill', 1, now() FROM farms")
	e.give(pid, "wheat", 100)
	seconds := func() int {
		e.ok(e.r.StartCraft(e.ctx, pid, "flour", 1))
		n := e.scalar("SELECT extract(epoch FROM ready_at - started_at)::int FROM craft_orders ORDER BY id DESC LIMIT 1")
		e.exec("DELETE FROM craft_orders")
		return n
	}
	before := seconds()
	e.serve(pid, stewpot.Stew)
	if after := seconds(); after != before*80/100 {
		t.Fatal(before, after)
	}
	rows := must[[]RecipeView](t)(e.r.Recipes(e.ctx, &pid))
	for _, x := range rows {
		if x.Code == "flour" && x.Seconds != before*80/100 {
			t.Fatal("加工頁顯示縮短後的時間", x.Seconds)
		}
	}
	// 🍲 海鮮鍋：上鉤等待 -15%
	wait := func() time.Duration {
		e.f.FishingRng = func() float64 { return 0.5 }
		v := must[FishingView](t)(e.f.StartFishing(e.ctx, pid))
		var ms int
		ms = e.scalar("SELECT (extract(epoch FROM bite_at - started_at) * 1000)::int FROM fishing_sessions WHERE id = $1", v.ID)
		must[FishingView](t)(e.f.GiveUpFishing(e.ctx, pid, v.ID))
		return time.Duration(ms) * time.Millisecond
	}
	old := fishing.GuardEnabled
	fishing.GuardEnabled = false
	t.Cleanup(func() { fishing.GuardEnabled = old })
	e.equipStarter(pid, 5)
	slow := wait()
	e.serve(pid, stewpot.Seafood)
	if fast := wait(); fast >= slow {
		t.Fatal(slow, fast)
	}
	// 8 小時後失效
	e.clock.Advance(8 * 3600)
	if v := e.stew(pid); v.Buff != nil {
		t.Fatalf("%+v", v.Buff)
	}
	if again := wait(); again != slow {
		t.Fatal("到期後恢復", slow, again)
	}
}
