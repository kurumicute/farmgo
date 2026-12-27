package services

import (
	"slices"
	"strings"
	"testing"

	"farmgm/internal/game/balance"
	"farmgm/internal/game/gameerr"
)

// TestRareShovel 只要珍稀鏟（2026-12-27）：選要留下的品質、特殊變種，其他的一次剷掉；成熟的不剷、乾枯的都剷，不退種子。
func TestRareShovel(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.setGoldRecorded(pid, 200_000)
	e.exec(`INSERT INTO farm_plots (farm_id, plot_number) SELECT id, n FROM farms, generate_series(1, 9) n WHERE player_id = $1
		ON CONFLICT DO NOTHING`, pid)
	if _, err := e.s.UseRareShovel(e.ctx, pid); err == nil || !strings.Contains(err.Error(), "你還沒有只要珍稀鏟") {
		t.Fatal(err)
	}
	if v := must[RareShovelView](t)(e.s.RareShovel(e.ctx, pid)); v.Owned {
		t.Fatal(v)
	}
	r := e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolRareShovel, 1))
	if r.GoldDelta != -100_000 || !strings.Contains(r.Message, "剷除作物") {
		t.Fatal(r)
	}
	_, err := e.s.BuyItem(e.ctx, pid, balance.ToolRareShovel, 1)
	wantMsg(t, err, gameerr.AlreadyExists, "已經永久持有只要珍稀鏟")
	e.ok(e.s.BuySeeds(e.ctx, pid, "wheat", 9))
	e.ok(e.s.PlantAll(e.ctx, pid, "wheat"))
	seeds := func() string {
		return e.text(`SELECT coalesce(sum(quantity), 0) FROM inventory_items WHERE item_code = 'seed_wheat'
			AND farm_id = (SELECT id FROM farms WHERE player_id = $1)`, pid)
	}
	left := seeds()
	now := e.clock.Now()
	// 1 普通、2 優良、3 稀有、4 傳說、5 普通＋巨型、6 普通＋珍稀變種、7 普通（生長中）、8 普通（成熟）、9 傳說（乾枯）
	set := func(n int, quality, mutation string) {
		e.exec(`UPDATE farm_plots SET quality = $3, mutation = $4 WHERE plot_number = $2
			AND farm_id = (SELECT id FROM farms WHERE player_id = $1)`, pid, n, quality, mutation)
	}
	reset := func() {
		for n, x := range [][2]string{{"normal", "none"}, {"good", "none"}, {"rare", "none"}, {"legendary", "none"}, {"normal", "giant"},
			{"normal", "variant"}, {"normal", "none"}, {"normal", "none"}, {"legendary", "none"}} {
			set(n+1, x[0], x[1])
		}
	}
	reset()
	water := func(n int, watered, ready string) {
		e.exec(`UPDATE farm_plots SET planted_at = $3::timestamptz + $4::interval, watered_at = $3::timestamptz + $4::interval, ready_at = $3::timestamptz + $5::interval
			WHERE plot_number = $2 AND farm_id = (SELECT id FROM farms WHERE player_id = $1)`, pid, n, now, watered, ready)
	}
	water(7, "-1 hour", "1 hour")
	water(8, "-2 hours", "-1 hour")
	water(9, "-60 days", "-50 days")

	// 預設：除了優良品質，其他品質與特殊變種都留下
	v := must[RareShovelView](t)(e.s.RareShovel(e.ctx, pid))
	if !v.Owned || !slices.Equal(v.Uproot, []int{1, 2, 7, 9}) || v.Kept != 4 || v.Ready != 1 || v.Lab != 0 {
		t.Fatalf("%+v", v)
	}
	if o := v.Options; len(o) != 3+7+1 || o[0].Code != "q:good" || o[0].Selected || !o[1].Selected || !o[len(o)-1].Selected {
		t.Fatalf("%+v", o)
	}
	// 至少選一項；看不懂的代碼不算
	_, err = e.s.SetRareShovelKeep(e.ctx, pid, []string{"q:normal", "x"})
	wantMsg(t, err, gameerr.Validation, "至少要選一種")
	// 只要傳說和珍稀變種
	if r := e.ok(e.s.SetRareShovelKeep(e.ctx, pid, []string{"m:variant", "q:legendary"})); !strings.Contains(r.Message, "會留下：傳說品質、珍稀變種") {
		t.Fatal(r.Message)
	}
	if v = must[RareShovelView](t)(e.s.RareShovel(e.ctx, pid)); !slices.Equal(v.Uproot, []int{1, 2, 3, 5, 7, 9}) || v.Kept != 2 {
		t.Fatalf("%+v", v)
	}
	if r := e.ok(e.s.UseRareShovel(e.ctx, pid)); r.Quantity != 6 || !strings.Contains(r.Message, "一次剷掉 6 格（小麥×6）") {
		t.Fatal(r)
	}
	if empty, planted := e.plotCodes(pid); empty != 6 || len(planted) != 3 {
		t.Fatal(empty, planted)
	}
	if after := seeds(); after != left {
		t.Fatal("不退種子", left, after)
	}
	if n := e.scalar("SELECT count(*) FROM game_transactions WHERE event_type = 'clear' AND description LIKE '剷除第%'"); n != 6 {
		t.Fatal(n)
	}
	_, err = e.s.UseRareShovel(e.ctx, pid)
	wantMsg(t, err, gameerr.Validation, "現在沒有要剷掉的作物")
	e.invariant()
}

// TestRareShovelLabSeeds 用特殊種子種的作物預設留下；不勾時才剷掉，種子標記為用掉了。
func TestRareShovelLabSeeds(t *testing.T) {
	e := setup(t)
	pid := e.labOwner("阿明", e.group("主群組"))
	e.setGoldRecorded(pid, 200_000)
	e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolRareShovel, 1))
	seed := e.putSeed(pid, "wheat", pid, false)
	e.ok(e.s.PlantLabSeeds(e.ctx, pid, []int64{seed}))
	e.exec("UPDATE farm_plots SET quality = 'normal', mutation = 'none' WHERE crop_type_id IS NOT NULL")
	if v := must[RareShovelView](t)(e.s.RareShovel(e.ctx, pid)); len(v.Uproot) != 0 || v.Kept != 1 {
		t.Fatalf("%+v", v)
	}
	e.ok(e.s.SetRareShovelKeep(e.ctx, pid, []string{"q:legendary"}))
	if v := must[RareShovelView](t)(e.s.RareShovel(e.ctx, pid)); len(v.Uproot) != 1 || v.Lab != 1 {
		t.Fatalf("%+v", v)
	}
	e.ok(e.s.UseRareShovel(e.ctx, pid))
	if st := e.text("SELECT status FROM lab_seeds WHERE id = $1", seed); st != "used" {
		t.Fatal(st)
	}
}
