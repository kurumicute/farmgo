package services

// 自動販售機的販售項目（2026-11-15）。

import (
	"strings"
	"testing"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/gameerr"
)

func TestAutoSellerItems(t *testing.T) {
	e := setup(t)
	pid := e.rich()
	_, err := e.s.SetAutoSellerItems(e.ctx, pid, []string{"carrot"})
	wantKind(t, err, gameerr.NotFound)
	if v := must[AutoSellerView](t)(e.s.AutoSeller(e.ctx, pid)); v.Owned {
		t.Fatalf("%+v", v)
	}
	e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoSeller, 1))
	v := must[AutoSellerView](t)(e.s.AutoSeller(e.ctx, pid))
	if !v.Owned || !v.All || len(v.Options) < 3 || v.Options[len(v.Options)-1].Code != AutoSellFish ||
		v.Options[len(v.Options)-2].Code != AutoSellHybrid {
		t.Fatalf("%+v", v)
	}
	for _, o := range v.Options {
		if !o.Selected || o.Code == "golden_grain" {
			t.Fatalf("預設全選、雜交作物不個別列出：%+v", o)
		}
	}
	if v.Options[len(v.Options)-3].Code != "sugar_beet" { // 可以加工的雜交作物單獨一項（2026-12-26）
		t.Fatalf("%+v", v.Options)
	}
	_, err = e.s.SetAutoSellerItems(e.ctx, pid, []string{"ufo"})
	wantMsg(t, err, gameerr.Validation, "至少勾選一項")

	// 只賣胡蘿蔔：小麥收成放進倉庫
	r := e.ok(e.s.SetAutoSellerItems(e.ctx, pid, []string{"carrot", "ufo"}))
	if !strings.Contains(r.Message, "只賣：胡蘿蔔") {
		t.Fatal(r.Message)
	}
	v = must[AutoSellerView](t)(e.s.AutoSeller(e.ctx, pid))
	if v.All {
		t.Fatalf("%+v", v)
	}
	for _, o := range v.Options {
		if o.Selected != (o.Code == "carrot") {
			t.Fatalf("%+v", o)
		}
	}
	e.grow(pid, 1, "carrot")
	e.grow(pid, 2, "wheat")
	e.clock.Advance(180)
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1)); !strings.Contains(r.Message, "自動販售機賣出") {
		t.Fatal(r.Message)
	}
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 2)); strings.Contains(r.Message, "自動販售機") {
		t.Fatal(r.Message)
	}
	if bp := must[Backpack](t)(e.s.GetBackpack(e.ctx, pid)); len(bp.Produce) != 1 || bp.Produce[0].Code != "wheat" {
		t.Fatalf("%+v", bp.Produce)
	}
	// 全部勾選：改回沒有限制
	var all []string
	for _, o := range v.Options {
		all = append(all, o.Code)
	}
	if r := e.ok(e.s.SetAutoSellerItems(e.ctx, pid, all)); !strings.Contains(r.Message, "全部都賣") {
		t.Fatal(r.Message)
	}
	if v := must[AutoSellerView](t)(e.s.AutoSeller(e.ctx, pid)); !v.All {
		t.Fatalf("%+v", v)
	}
	e.invariant()
}

// 沒勾選魚時，自動釣魚機的魚放進魚簍。
func TestAutoSellerWithoutFish(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.s.AutoFishRng = func() float64 { return 0.3 }
	e.autoBait(pid, 1000)
	e.setGoldRecorded(pid, 300_000)
	e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoFisher, 1))
	e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoSeller, 1))
	e.ok(e.s.SetAutoSellerItems(e.ctx, pid, []string{"wheat"}))
	e.clock.Advance((10 * time.Minute).Seconds())
	if st := e.autoFish(pid); st.Caught != 2 || st.Sold != 0 || st.AutoSell || e.basketCount(pid) != 2 {
		t.Fatalf("%+v", st)
	}
	// 改成勾選魚：先結算到現在，之後釣到的直接賣
	e.clock.Advance((5 * time.Minute).Seconds())
	r := e.ok(e.s.SetAutoSellerItems(e.ctx, pid, []string{"wheat", AutoSellFish}))
	if !strings.Contains(r.Message, "放進魚簍") && e.basketCount(pid) != 3 {
		t.Fatal(r.Message, e.basketCount(pid))
	}
	e.clock.Advance((5 * time.Minute).Seconds())
	if st := e.autoFish(pid); st.Sold != 1 || e.basketCount(pid) != 3 {
		t.Fatalf("%+v %d", st, e.basketCount(pid))
	}
	e.invariant()
}

// 保留條件（2026-11-22）：小麥只保留可以加工的，其他品質、突變的賣掉；作物自己的條件蓋過「所有作物」的。
func TestAutoSellerKeep(t *testing.T) {
	e := setup(t)
	pid := e.rich()
	e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoSeller, 1))
	_, err := e.s.SetAutoSellerKeep(e.ctx, pid, "ufo", []string{KeepCraftable})
	wantMsg(t, err, gameerr.Validation, "沒有這個作物")
	// 魚只能依稀有度保留：作物的條件不算數
	if r := e.ok(e.s.SetAutoSellerKeep(e.ctx, pid, AutoSellFish, []string{KeepCraftable})); !strings.Contains(r.Message, "不保留") {
		t.Fatal(r.Message)
	}
	e.ok(e.s.SetAutoSellerKeep(e.ctx, pid, AutoSellFish, []string{KeepNone}))

	r := e.ok(e.s.SetAutoSellerKeep(e.ctx, pid, "wheat", []string{KeepCraftable, "bogus"}))
	if !strings.Contains(r.Message, "小麥收成時保留：可以加工的（普通品質）") {
		t.Fatal(r.Message)
	}
	harvest := func(plot int, crop, quality, mutation string) string {
		e.t.Helper()
		e.grow(pid, plot, crop)
		e.clock.Advance(3600)
		e.exec("UPDATE farm_plots SET quality = $1, mutation = $2 WHERE plot_number = $3", quality, mutation, plot)
		return e.ok(e.s.HarvestCrop(e.ctx, pid, plot)).Message
	}
	if m := harvest(1, "wheat", "normal", "giant"); strings.Contains(m, "自動販售機") { // 巨型也能加工：保留
		t.Fatal(m)
	}
	if m := harvest(1, "wheat", "rare", "none"); !strings.Contains(m, "自動販售機賣出") {
		t.Fatal(m)
	}
	if m := harvest(1, "wheat", "normal", "golden"); !strings.Contains(m, "自動販售機賣出") {
		t.Fatal(m)
	}
	// 所有作物：保留傳說品質；胡蘿蔔沒有自己的條件，跟著所有作物
	e.ok(e.s.SetAutoSellerKeep(e.ctx, pid, AutoSellKeepAll, []string{"q:legendary"}))
	if m := harvest(1, "carrot", "legendary", "none"); strings.Contains(m, "自動販售機") {
		t.Fatal(m)
	}
	if m := harvest(1, "carrot", "normal", "none"); !strings.Contains(m, "自動販售機賣出") {
		t.Fatal(m)
	}
	// 小麥改成不保留：自己的空條件蓋過所有作物的（傳說也賣）
	if r := e.ok(e.s.SetAutoSellerKeep(e.ctx, pid, "wheat", []string{KeepNone})); !strings.Contains(r.Message, "不保留") {
		t.Fatal(r.Message)
	}
	if m := harvest(1, "wheat", "legendary", "none"); !strings.Contains(m, "自動販售機賣出") {
		t.Fatal(m)
	}
	v := must[AutoSellerView](t)(e.s.AutoSeller(e.ctx, pid))
	if c, ok := v.Keep["wheat"]; !ok || len(c) != 0 || len(v.Keep[AutoSellKeepAll]) != 1 {
		t.Fatalf("%+v", v.Keep)
	}
	// 跟著所有作物：刪除小麥自己的條件
	if r := e.ok(e.s.SetAutoSellerKeep(e.ctx, pid, "wheat", []string{KeepInherit})); !strings.Contains(r.Message, "改用「所有作物」") {
		t.Fatal(r.Message)
	}
	if m := harvest(1, "wheat", "legendary", "none"); strings.Contains(m, "自動販售機") {
		t.Fatal(m)
	}
	e.ok(e.s.SetAutoSellerKeep(e.ctx, pid, AutoSellKeepAll, []string{KeepNone}))
	if v := must[AutoSellerView](t)(e.s.AutoSeller(e.ctx, pid)); len(v.Keep) != 0 {
		t.Fatalf("%+v", v.Keep)
	}
	e.invariant()
}

// 突變優先（2026-12-26 使用者反映：勾了品質之後，有品質的黃金、變種作物也被留下來）：
// 不能加工的突變只看有沒有勾那種突變；沒有突變、或和一般作物同價的突變才看品質。
func TestAutoSellerKeepMutationFirst(t *testing.T) {
	quality := []string{KeepCraftable, "q:good", "q:rare", "q:legendary"}
	for _, c := range []struct {
		conds             []string
		quality, mutation string
		keep              bool
	}{
		{quality, "good", "none", true},
		{quality, "normal", "none", true},
		{quality, "good", "giant", true}, // 巨型、快速生長、水晶照樣能加工：看品質
		{quality, "rare", "fast", true},
		{quality, "legendary", "crystal", true},
		{quality, "good", "variant", false}, // 不能加工的突變：沒勾就賣，品質不算
		{quality, "rare", "golden", false},
		{quality, "legendary", "glow", false},
		{quality, "legendary", "bountiful", false},
		{quality, "normal", "golden", false},
		{[]string{"q:rare", "m:golden"}, "rare", "golden", true}, // 勾了這種突變：不管品質都留
		{[]string{"q:rare", "m:golden"}, "normal", "golden", true},
		{[]string{"q:rare", "m:golden"}, "rare", "variant", false},
		{[]string{"m:giant"}, "good", "giant", true},
		{[]string{"m:giant"}, "good", "none", false},
		{[]string{KeepCraftable}, "good", "giant", false},
		{[]string{KeepCraftable}, "", "", true},
		{nil, "legendary", "variant", false},
	} {
		if got := keepMatches(c.conds, c.quality, c.mutation); got != c.keep {
			t.Errorf("%v：%s／%s 保留 = %v，應該是 %v", c.conds, c.quality, c.mutation, got, c.keep)
		}
	}
	if got := strings.Join(KeepSellMutations(), "、"); got != "黃金作物、珍稀變種、夜光作物、豐收作物" {
		t.Fatal(got)
	}
}

// 糖蜜甜菜單獨設定（2026-12-26 使用者要求）：拆開之前存的設定（只有「雜交作物」）行為不變，之後兩邊各改各的。
func TestAutoSellerSugarBeetOnItsOwn(t *testing.T) {
	e := setup(t)
	pid := e.rich()
	e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoSeller, 1))
	store := func(settings string) {
		e.t.Helper()
		e.exec("UPDATE farm_tools SET settings = $1::json WHERE tool_code = 'auto_seller'", settings)
	}
	sells := func(code, quality string) bool {
		e.t.Helper()
		farmID := e.farmID(pid)
		return must[bool](t)(inTx(e.ctx, e.s, func(tx *db.Tx) (bool, error) {
			return e.s.autoSellsLot(e.ctx, tx, farmID, autoSellKey(code), quality, "none")
		}))
	}
	check := func(step, code, quality string, want bool) {
		e.t.Helper()
		if got := sells(code, quality); got != want {
			t.Fatalf("%s：%s（%s）自動賣出 = %v", step, code, quality, got)
		}
	}
	// 舊設定：勾了雜交作物 → 糖蜜甜菜也賣；雜交作物的保留條件也套用
	store(`{"sell_only":["hybrid","fish"],"keep":{"*":["q:good"],"hybrid":["q:rare"]}}`)
	check("舊設定", "sugar_beet", "normal", true)
	check("舊設定", "sugar_beet", "good", true)
	check("舊設定", "sugar_beet", "rare", false)
	store(`{"sell_only":["wheat"]}`)
	check("舊設定沒勾雜交", "sugar_beet", "normal", false)
	// 只留糖蜜甜菜，其他雜交照賣
	store(`{"sell_only":["hybrid","fish"]}`)
	e.ok(e.s.SetAutoSellerItems(e.ctx, pid, []string{AutoSellHybrid, AutoSellFish}))
	check("取消糖蜜甜菜", "sugar_beet", "normal", false)
	check("取消糖蜜甜菜", "golden_grain", "normal", true)
	for _, o := range must[AutoSellerView](t)(e.s.AutoSeller(e.ctx, pid)).Options {
		if o.Selected != (o.Code == AutoSellHybrid || o.Code == AutoSellFish) {
			t.Fatalf("%+v", o)
		}
	}
	// 保留條件也分開：只留可以加工的糖蜜甜菜，其他雜交全部賣
	e.ok(e.s.SetAutoSellerItems(e.ctx, pid, []string{"sugar_beet", AutoSellHybrid}))
	e.ok(e.s.SetAutoSellerKeep(e.ctx, pid, AutoSellHybrid, []string{KeepNone}))
	r := e.ok(e.s.SetAutoSellerKeep(e.ctx, pid, "sugar_beet", []string{KeepCraftable}))
	if !strings.Contains(r.Message, "糖蜜甜菜收成時保留：可以加工的") {
		t.Fatal(r.Message)
	}
	check("分開保留", "sugar_beet", "normal", false)
	check("分開保留", "sugar_beet", "rare", true)
	check("分開保留", "golden_grain", "normal", true)
	// 全部勾選、清掉條件：不留任何設定
	var all []string
	for _, o := range must[AutoSellerView](t)(e.s.AutoSeller(e.ctx, pid)).Options {
		all = append(all, o.Code)
	}
	e.ok(e.s.SetAutoSellerItems(e.ctx, pid, all))
	e.ok(e.s.SetAutoSellerKeep(e.ctx, pid, AutoSellHybrid, []string{KeepInherit}))
	e.ok(e.s.SetAutoSellerKeep(e.ctx, pid, "sugar_beet", []string{KeepInherit}))
	if v := must[AutoSellerView](t)(e.s.AutoSeller(e.ctx, pid)); !v.All || len(v.Keep) != 0 {
		t.Fatalf("%+v", v)
	}
	if n := e.scalar("SELECT count(*)::int FROM farm_tools WHERE tool_code = 'auto_seller' AND coalesce(settings::text, 'null') = 'null'"); n != 1 {
		t.Fatal("清掉所有條件之後不該留下設定")
	}
}
