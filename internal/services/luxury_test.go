package services

// 對應 Python tests/test_luxury_items.py：自動播種機、自動販售機、倉庫擴大卷，以及免澆水／大風颳走活動。

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/repositories/farmstats"
	"farmgm/internal/repositories/repotest"
)

func (e *env) rich() int64 {
	pid := e.player()
	e.setGoldRecorded(pid, 5_000_000)
	return pid
}

// invariant 全服金幣 = 交易紀錄加總，且排行統計與交易紀錄一致。
func (e *env) invariant() {
	e.t.Helper()
	if !e.goldMatchesTransactions() {
		e.t.Fatal("金幣與交易紀錄不一致")
	}
	repotest.Tx(e.t, e.d, func(ctx context.Context, tx *db.Tx) error {
		r, err := farmstats.Check(ctx, tx, 20)
		if err == nil && r.FarmStatsMismatches != 0 {
			e.t.Fatalf("%+v", r)
		}
		return err
	})
}

// event 建立一個進行中的單次活動（Python admin.create_event）。
// createEvent Python event(admin, clock, **effects)：一次性活動，從一小時前到一天後。
func (e *env) createEvent(name string, effects map[string]any) (map[string]any, error) {
	now := e.clock.Now()
	raw := map[string]any{"name": name, "schedule_type": "once", "starts_at": now.Add(-time.Hour), "ends_at": now.Add(24 * time.Hour)}
	for k, v := range effects {
		raw[k] = v
	}
	return e.a.CreateEvent(e.ctx, "root", raw)
}

func (e *env) event(name string, freeWater, harvestLoss int) map[string]any {
	e.t.Helper()
	view, err := e.createEvent(name, map[string]any{"free_water": freeWater, "harvest_loss": harvestLoss})
	if err != nil {
		e.t.Fatal(err)
	}
	return view
}

func (e *env) plotCodes(pid int64) (empty int, planted []string) {
	for _, p := range e.status(pid).Plots {
		if p.State == rules.PlotEmpty {
			empty++
		} else {
			planted = append(planted, *p.CropCode)
		}
	}
	slices.Sort(planted)
	return
}

// ageEmptyPlots 把空地的 updated_at 改成很久以前：自動播種機要空地空滿 1 小時才種（2026-12-19），
// 測試時鐘從 2026-01-01 開始，但 updated_at 是資料庫的真實時間，所以直接改。
func (e *env) ageEmptyPlots(pid int64) {
	e.exec("UPDATE farm_plots SET updated_at = '2025-01-01' WHERE crop_type_id IS NULL AND farm_id = (SELECT id FROM farms WHERE player_id = $1)", pid)
}

// TestAutoPlanterFillsEmptyPlotsFromBackpack 自動播種機從背包隨機挑種子種空地；2026-12-19 起空地要空滿 1 小時才種，
// 到時間的空地由背景結算（SettleAutoPlanters）補種，操作時也會順便種。
func TestAutoPlanterFillsEmptyPlotsFromBackpack(t *testing.T) {
	e := setup(t)
	pid := e.rich()
	e.ok(e.s.BuySeeds(e.ctx, pid, "carrot", 2))
	e.ok(e.s.BuySeeds(e.ctx, pid, "wheat", 1))
	if r := e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoPlanter, 1)); !strings.Contains(r.Message, "空滿 1 小時後會自動種下") {
		t.Fatal(r.Message) // 剛建立的農田還沒空滿 1 小時
	}
	if n := must[int](t)(e.s.SettleAutoPlanters(e.ctx)); n != 0 {
		t.Fatal(n)
	}
	e.ageEmptyPlots(pid)
	if n := must[int](t)(e.s.SettleAutoPlanters(e.ctx)); n != 3 {
		t.Fatal(n)
	}
	if _, planted := e.plotCodes(pid); !slices.Equal(planted, []string{"carrot", "carrot", "wheat"}) || // 只會用背包裡的種子
		len(must[Backpack](t)(e.s.GetBackpack(e.ctx, pid)).Seeds) != 0 {
		t.Fatal(planted)
	}
	// 種子不夠時剩下的空地改成「剛檢查過」，一小時內背景結算不再挑這座農場
	if n := e.text("SELECT count(*) FROM farm_plots WHERE crop_type_id IS NULL AND updated_at > '2025-01-02' AND farm_id = (SELECT id FROM farms WHERE player_id = $1)", pid); n != "1" {
		t.Fatal(n)
	}
	// 收成後剛空出來的地先不種
	e.ok(e.s.WaterCrop(e.ctx, pid, 1))
	e.clock.Advance(700)
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1)); !strings.Contains(r.Message, "2 格空地空滿 1 小時後會自動種下") {
		t.Fatal(r.Message)
	}
	e.ageEmptyPlots(pid)
	if n := must[int](t)(e.s.SettleAutoPlanters(e.ctx)); n != 0 { // 沒有種子：不挑這座農場
		t.Fatal(n)
	}
	e.ok(e.s.BuySeeds(e.ctx, pid, "tomato", 5)) // 買種子也會觸發，把 2 格空滿 1 小時的空地種滿
	seeds := 0
	for _, x := range must[Backpack](t)(e.s.GetBackpack(e.ctx, pid)).Seeds {
		seeds += x.Quantity
	}
	if empty, _ := e.plotCodes(pid); empty != 0 || seeds != 3 {
		t.Fatal(empty, seeds)
	}
	e.ok(e.s.SetToolEnabled(e.ctx, pid, "auto_planter", false))
	e.invariant()
}

func TestAutoSellerSellsHarvestWithoutUsingWarehouse(t *testing.T) {
	e := setup(t)
	pid := e.rich()
	e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoSeller, 1))
	gold := e.gold(pid)
	e.grow(pid, 1, "carrot")
	e.clock.Advance(180)
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1)); !strings.Contains(r.Message, "自動販售機賣出（單價 25），金幣 +75") {
		t.Fatal(r.Message)
	}
	if e.gold(pid) != gold-20+75 || len(must[Backpack](t)(e.s.GetBackpack(e.ctx, pid)).Produce) != 0 ||
		e.scalar(`SELECT count(*) FROM game_transactions WHERE event_type = 'sell' AND description LIKE '自動販售機：%' AND unit_price = 25`) != 1 {
		t.Fatal("自動販售結果不對")
	}
	e.invariant()
}

func TestAutoSellerIgnoresFullWarehouse(t *testing.T) {
	e := setup(t)
	pid := e.rich()
	e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoSeller, 1))
	e.grow(pid, 1, "wheat")
	e.give(pid, "seed_carrot", balance.InitialWarehouseCapacity) // 倉庫全滿（Python admin.set_inventory）
	e.clock.Advance(60)
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1)); !strings.Contains(r.Message, "自動販售機賣出") {
		t.Fatal(r.Message)
	}
}

func TestWarehouseExpansionPricesAndCap(t *testing.T) {
	e := setup(t)
	pid := e.rich()
	var paid []int
	for range 5 {
		before := e.gold(pid)
		e.ok(e.s.ExpandWarehouse(e.ctx, pid))
		paid = append(paid, before-e.gold(pid))
	}
	if !slices.Equal(paid, []int{4_000, 20_000, 50_000, 100_000, 200_000}) || e.status(pid).WarehouseCapacity != 300 {
		t.Fatal(paid)
	}
	// 2026-11-19 後段：300 格以後 400,000 起每次 ×1.6，最多 600 格
	e.setGoldRecorded(pid, 100_000_000)
	paid = nil
	for e.status(pid).WarehouseCapacity < 600 {
		before := e.gold(pid)
		e.ok(e.s.ExpandWarehouse(e.ctx, pid))
		paid = append(paid, before-e.gold(pid))
	}
	if !slices.Equal(paid, []int{400_000, 640_000, 1_024_000, 1_638_400, 2_621_400, 4_194_300}) {
		t.Fatal(paid)
	}
	_, err := e.s.ExpandWarehouse(e.ctx, pid)
	wantMsg(t, err, gameerr.Validation, "最大容量")
	e.invariant()
}

func TestWarehouseExpansionNeedsGold(t *testing.T) {
	e := setup(t)
	pid := e.player()
	_, err := e.s.ExpandWarehouse(e.ctx, pid)
	wantKind(t, err, gameerr.InsufficientGold)
	if e.status(pid).WarehouseCapacity != 50 {
		t.Fatal("容量被改")
	}
}

func TestFreeWaterEventStartsGrowingOnPlant(t *testing.T) {
	e := setup(t)
	pid := e.player()
	if view := e.event("測試活動", 1, 0); !strings.Contains(view["effects_text"].(string), "免澆水") {
		t.Fatal(view)
	}
	e.ok(e.s.BuySeeds(e.ctx, pid, "wheat", 1))
	if r := e.ok(e.s.PlantCrop(e.ctx, pid, 1, "wheat")); !strings.Contains(r.Message, "已自動澆水") {
		t.Fatal(r.Message)
	}
	if p := e.plot(pid, 1); p.State != rules.PlotGrowing || *p.CropCode != "wheat" {
		t.Fatalf("%+v", p)
	}
}

func TestWindEventBlowsAwayButKeepsOne(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.event("測試活動", 0, 1)
	e.grow(pid, 1, "carrot")
	e.grow(pid, 2, "carrot")
	e.clock.Advance(180)
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1)); !strings.Contains(r.Message, "活動損失 1 個") || !strings.Contains(r.Message, "獲得 2 個") {
		t.Fatal(r.Message)
	}
	e.event("超強風", 0, 10)
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 2)); !strings.Contains(r.Message, "獲得 1 個") { // 至少保留 1 個
		t.Fatal(r.Message)
	}
	e.invariant()
}

func TestEarthwormLastsThreeDays(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.ok(e.s.Buy(e.ctx, pid, "蚯蚓", 1))
	if r := e.ok(e.s.UseItem(e.ctx, pid, "earthworm", nil)); !strings.Contains(r.Message, "剩餘 3 天") {
		t.Fatal(r.Message)
	}
}

func TestNewEventFieldsValidated(t *testing.T) {
	e := setup(t)
	_, err := e.createEvent("測試活動", map[string]any{"harvest_loss": 11})
	wantKind(t, err, gameerr.Validation)
	_, err = e.createEvent("測試活動", map[string]any{"free_water": 2})
	wantKind(t, err, gameerr.Validation)
	for k, high := range map[string]int{"craft_cut_pct": 50, "lab_time_pct": 50, "fish_luck_bp": 1000} { // Migration 0069
		_, err = e.createEvent("測試活動", map[string]any{k: high + 1})
		wantKind(t, err, gameerr.Validation)
		v, err := e.createEvent("測試活動", map[string]any{k: high})
		if err != nil || v[k] != high {
			t.Fatal(k, v, err)
		}
	}
}

// 2026-12-25 新增的活動效果：加工時間、種子實驗室研究時間、釣魚稀有度（自動釣魚機看每條魚釣到的時間）。
func TestEventCraftLabAndFishEffects(t *testing.T) {
	e := setup(t)
	pid := e.labOwner("阿明", e.group("主群組"))
	e.s.LabRng = func() float64 { return 0.1 }
	e.exec("INSERT INTO farm_buildings (farm_id, building_code, slot, built_at) SELECT id, 'mill', 1, now() FROM farms")
	e.give(pid, "wheat", 100)
	wheat := e.identify(pid, "wheat")
	craft := func() int {
		e.ok(e.r.StartCraft(e.ctx, pid, "flour", 1))
		n := e.scalar("SELECT extract(epoch FROM ready_at - started_at)::int FROM craft_orders ORDER BY id DESC LIMIT 1")
		e.exec("DELETE FROM craft_orders")
		return n
	}
	clone := func() int {
		e.ok(e.s.StartClone(e.ctx, pid, wheat.ID, 4, false))
		v := e.lab(pid)
		n := int(v.Jobs[0].ReadyAt.Sub(e.clock.Now()).Seconds())
		e.exec("DELETE FROM lab_jobs")
		e.exec("UPDATE lab_seeds SET status = 'stored'")
		return n
	}
	craft0, clone0, odds0 := craft(), clone(), e.ok2fish(pid)
	if _, err := e.createEvent("新活動", map[string]any{"craft_cut_pct": 25, "lab_time_pct": 25, "fish_luck_bp": 400}); err != nil {
		t.Fatal(err)
	}
	if n := craft(); n != craft0*75/100 {
		t.Fatal("加工時間", craft0, n)
	}
	for _, x := range must[[]RecipeView](t)(e.r.Recipes(e.ctx, &pid)) {
		if x.Code == "flour" && x.Seconds != craft0*75/100 {
			t.Fatal("加工頁顯示縮短後的時間", x.Seconds)
		}
	}
	if n := clone(); n != clone0*75/100 {
		t.Fatal("研究時間", clone0, n)
	}
	odds := e.ok2fish(pid)
	if d := odds["rare"] - odds0["rare"]; d < 3.9 || d > 4.1 || odds["common"] >= odds0["common"] || odds["legendary"] <= odds0["legendary"] {
		t.Fatalf("before=%v after=%v", odds0, odds)
	}
	if ov := must[FishingOverview](t)(e.f.FishingOverview(e.ctx, pid)); ov.LuckEvent != "新活動" {
		t.Fatal(ov.LuckEvent)
	}
}

func TestAutoFishUsesEventAtCatchTime(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.autoBait(pid, 1000)
	e.setGoldRecorded(pid, 200_000)
	e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoFisher, 1))
	start := e.clock.Now()
	// 活動只在 20～40 分鐘之間：這段時間釣到的才有加成
	if _, err := e.a.CreateEvent(e.ctx, "root", map[string]any{"name": "魚群", "schedule_type": "once", "fish_luck_bp": 1000,
		"starts_at": start.Add(20 * time.Minute), "ends_at": start.Add(40 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	// 稀有度的亂數固定在「沒有活動是普通、有活動是稀有以上」的位置
	odds := e.ok2fish(pid)
	roll := odds["common"]/100 - 0.05
	e.s.AutoFishRng = func() float64 { return roll }
	e.clock.Advance((60 * time.Minute).Seconds())
	if st := e.autoFish(pid); st.Caught < 8 {
		t.Fatalf("%+v", st)
	}
	q := "SELECT count(*)::int FROM farm_fish WHERE auto AND rarity <> 'common' AND caught_at "
	in := e.scalar(q+">= $1 AND caught_at < $2", start.Add(20*time.Minute), start.Add(40*time.Minute))
	out := e.scalar(q+"< $1", start.Add(20*time.Minute)) + e.scalar(q+">= $1", start.Add(40*time.Minute))
	if in == 0 || out != 0 {
		t.Fatal("活動期間內、外的稀有魚", in, out)
	}
}

// TestAutoPlanterLabSeeds 自動播種機-改（2026-12-19）：先隨機種種子庫可以種的特殊種子（開放借花粉的不種），
// 不夠的格子再用背包的一般種子；一般的自動播種機不動種子庫。兩台都啟用時以「改」為準，停用「改」後回到一般播種機。
func TestAutoPlanterLabSeeds(t *testing.T) {
	e := setup(t)
	pid := e.labOwner("阿明", e.group("主群組"))
	e.s.LabRng = func() float64 { return 0.9 }
	a, b, locked := e.putSeed(pid, "wheat", pid, false), e.putSeed(pid, "wheat", pid, false), e.putSeed(pid, "wheat", pid, false)
	e.exec("UPDATE lab_seeds SET pollen_open = true WHERE id = $1", locked)
	if plots := len(e.status(pid).Plots); plots < 4 {
		t.Fatal(plots)
	}
	if it := balance.Items[balance.ToolAutoPlanterPlus]; it.Price != 5_000_000 || !slices.Contains(balance.LuxuryTools, balance.ToolAutoPlanterPlus) {
		t.Fatal(it)
	}
	e.setGoldRecorded(pid, 10_000_000)
	e.ok(e.s.BuySeeds(e.ctx, pid, "carrot", 1))
	e.ageEmptyPlots(pid)
	// 升級品：沒有自動播種機時不能買，背包也不列出
	_, err := e.s.BuyItem(e.ctx, pid, balance.ToolAutoPlanterPlus, 1)
	wantMsg(t, err, gameerr.Validation, "要先有自動播種機")
	hasPlus := func() bool {
		for _, x := range must[Backpack](t)(e.s.GetBackpack(e.ctx, pid)).Tools {
			if x.Code == balance.ToolAutoPlanterPlus {
				return true
			}
		}
		return false
	}
	if hasPlus() {
		t.Fatal("沒有自動播種機時背包不應列出自動播種機-改")
	}
	// 一般的自動播種機：只種一般種子
	if r := e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoPlanter, 1)); !strings.Contains(r.Message, "自動播種機種下 1 格") {
		t.Fatal(r.Message)
	}
	stored := "SELECT count(*) FROM lab_seeds WHERE farm_id = (SELECT id FROM farms WHERE player_id = $1) AND status = 'stored'"
	if n := e.text(stored, pid); n != "3" {
		t.Fatal(n)
	}
	if !hasPlus() {
		t.Fatal("有自動播種機後背包要列出自動播種機-改")
	}
	// 買下「改」（一般的也還啟用著，以「改」為準）：立即種下 2 顆特殊種子；背包沒有一般種子，其餘空地保留
	if r := e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoPlanterPlus, 1)); !strings.Contains(r.Message, "自動播種機種下 2 格（🧪特殊小麥×2）") {
		t.Fatal(r.Message)
	}
	// 之後買種子觸發：特殊種子沒有了（剩下的開放借花粉），用一般種子
	if r := e.ok(e.s.BuySeeds(e.ctx, pid, "carrot", 1)); !strings.Contains(r.Message, "胡蘿蔔×1") {
		t.Fatal(r.Message)
	}
	for id, want := range map[int64]string{a: "planted", b: "planted", locked: "stored"} {
		if st := e.text("SELECT status FROM lab_seeds WHERE id = $1", id); st != want {
			t.Fatal(id, st, want)
		}
	}
	e.ok(e.s.SetToolEnabled(e.ctx, pid, "auto_planter_plus", false))
	e.invariant()
}

// TestAutoPlanterPlusSettings 自動播種機-改的設定（2026-12-19）：只種勾選的作物（特殊種子和一般種子都一樣），
// 鎖定的特殊種子不會被種；解除鎖定後照常種。
func TestAutoPlanterPlusSettings(t *testing.T) {
	e := setup(t)
	pid := e.labOwner("阿明", e.group("主群組"))
	e.s.LabRng = func() float64 { return 0.9 }
	w1, w2, cr := e.putSeed(pid, "wheat", pid, false), e.putSeed(pid, "wheat", pid, false), e.putSeed(pid, "carrot", pid, false)
	e.setGoldRecorded(pid, 10_000_000)
	if v := must[AutoPlanterView](t)(e.s.AutoPlanter(e.ctx, pid)); v.Owned {
		t.Fatal(v)
	}
	// 先用一般播種機把農田種滿，買「改」時才不會馬上種掉特殊種子
	e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoPlanter, 1))
	plots := len(e.status(pid).Plots)
	e.ageEmptyPlots(pid)
	e.ok(e.s.BuySeeds(e.ctx, pid, "carrot", plots))
	if empty, _ := e.plotCodes(pid); empty != 0 {
		t.Fatal(empty)
	}
	e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoPlanterPlus, 1))

	_, err := e.s.SetAutoPlanterCrops(e.ctx, pid, nil, nil)
	wantMsg(t, err, gameerr.Validation, "至少勾選一種作物")
	if r := e.ok(e.s.SetAutoPlanterCrops(e.ctx, pid, []string{"wheat"}, nil)); !strings.Contains(r.Message, "只種：小麥") {
		t.Fatal(r.Message)
	}
	// 畫面只列出胡蘿蔔時（別頁的小麥）小麥照原本的設定（2026-12-29）；兩種都不種時擋下來
	_, err = e.s.SetAutoPlanterCrops(e.ctx, pid, nil, []string{"wheat"})
	wantMsg(t, err, gameerr.Validation, "至少勾選一種作物")
	if r := e.ok(e.s.SetAutoPlanterCrops(e.ctx, pid, nil, []string{"carrot"})); !strings.Contains(r.Message, "只種：小麥") {
		t.Fatal(r.Message)
	}
	_, err = e.s.SetAutoPlanterSeedLock(e.ctx, pid, []int64{999_999}, true)
	wantMsg(t, err, gameerr.NotFound, "種子庫裡沒有這顆種子")
	if r := e.ok(e.s.SetAutoPlanterSeedLock(e.ctx, pid, []int64{w2}, true)); !strings.Contains(r.Message, "目前共鎖定 1 顆") {
		t.Fatal(r.Message)
	}
	v := must[AutoPlanterView](t)(e.s.AutoPlanter(e.ctx, pid))
	if !v.Owned || v.All || len(v.Locked) != 1 || v.Locked[0].ID != w2 {
		t.Fatalf("%+v", v)
	}
	picked := map[string]bool{}
	for _, o := range v.Options {
		picked[o.Code] = o.Selected
	}
	if len(picked) != 2 || !picked["wheat"] || picked["carrot"] {
		t.Fatal(picked)
	}
	for _, s := range must[SeedLabView](t)(e.s.SeedLab(e.ctx, pid)).Seeds {
		if s.PlanterKept != (s.ID == w2) {
			t.Fatalf("%+v", s)
		}
	}

	// 收成空出 1 格：只能種 w1（w2 鎖定、胡蘿蔔沒勾）
	e.ok(e.s.WaterCrop(e.ctx, pid, 1))
	e.ok(e.s.WaterCrop(e.ctx, pid, 2))
	e.clock.Advance(700)
	e.ok(e.s.HarvestCrop(e.ctx, pid, 1))
	e.ageEmptyPlots(pid)
	if n := must[int](t)(e.s.SettleAutoPlanters(e.ctx)); n != 1 {
		t.Fatal(n)
	}
	// 再空出 1 格：沒有可以種的特殊種子；背包的胡蘿蔔種子也不種
	e.ok(e.s.BuySeeds(e.ctx, pid, "carrot", 1))
	e.ok(e.s.HarvestCrop(e.ctx, pid, 2))
	e.ageEmptyPlots(pid)
	if n := must[int](t)(e.s.SettleAutoPlanters(e.ctx)); n != 0 {
		t.Fatal(n)
	}
	for id, want := range map[int64]string{w1: "planted", w2: "stored", cr: "stored"} {
		if st := e.text("SELECT status FROM lab_seeds WHERE id = $1", id); st != want {
			t.Fatal(id, st, want)
		}
	}
	// 解除鎖定後照常種
	e.ok(e.s.SetAutoPlanterSeedLock(e.ctx, pid, []int64{w2}, false))
	e.ageEmptyPlots(pid) // 上面背景結算沒種成時把空地改成「剛檢查過」
	if r := e.ok(e.s.BuySeeds(e.ctx, pid, "wheat", 1)); !strings.Contains(r.Message, "🧪特殊小麥×1") {
		t.Fatal(r.Message)
	}
	if st := e.text("SELECT status FROM lab_seeds WHERE id = $1", w2); st != "planted" {
		t.Fatal(st)
	}
	e.invariant()
}
