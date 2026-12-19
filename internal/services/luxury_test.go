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

func TestAutoPlanterFillsEmptyPlotsFromBackpack(t *testing.T) {
	e := setup(t)
	pid := e.rich()
	e.ok(e.s.BuySeeds(e.ctx, pid, "carrot", 2))
	e.ok(e.s.BuySeeds(e.ctx, pid, "wheat", 1))
	if r := e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoPlanter, 1)); !strings.Contains(r.Message, "自動播種機種下 3 格") {
		t.Fatal(r.Message)
	}
	if _, planted := e.plotCodes(pid); !slices.Equal(planted, []string{"carrot", "carrot", "wheat"}) || // 只會用背包裡的種子
		len(must[Backpack](t)(e.s.GetBackpack(e.ctx, pid)).Seeds) != 0 {
		t.Fatal(planted)
	}
	// 收成後立即補種；沒有種子時說明原因，空地保留
	e.ok(e.s.WaterCrop(e.ctx, pid, 1))
	e.clock.Advance(700)
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1)); !strings.Contains(r.Message, "沒有種子可以種") {
		t.Fatal(r.Message)
	}
	e.ok(e.s.BuySeeds(e.ctx, pid, "tomato", 5)) // 買種子也會觸發，把 2 格空地種滿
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
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1)); !strings.Contains(r.Message, "大風颳走 1 個") || !strings.Contains(r.Message, "獲得 2 個") {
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
