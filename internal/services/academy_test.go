package services

// 農業學院、商隊貿易（2026-12-11，Migration 0056）。前半不需要資料庫；後半沒有測試資料庫時 Skip。

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/db/models"
	"farmgm/internal/game/academy"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/caravan"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/seedlab"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/game/weather"
)

// ---------- 不需要資料庫 ----------

func TestPickLine(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return now.Add(time.Duration(h) * time.Hour) }
	o := func(id int64, line, end int) models.CraftOrder {
		return models.CraftOrder{ID: id, Line: line, ReadyAt: at(end)}
	}
	for _, c := range []struct {
		name   string
		active []models.CraftOrder
		lines  int
		line   int
		start  time.Time
		after  int64
	}{
		{"空的", nil, 2, 1, now, 0},
		{"一條線排在最後", []models.CraftOrder{o(1, 1, 2), o(2, 1, 5)}, 1, 1, at(5), 2},
		{"第二條線空著", []models.CraftOrder{o(1, 1, 2)}, 2, 2, now, 0},
		{"選比較早空的線", []models.CraftOrder{o(1, 1, 6), o(2, 2, 3)}, 2, 2, at(3), 2},
		{"一樣早選第一條", []models.CraftOrder{o(1, 1, 3), o(2, 2, 3)}, 2, 1, at(3), 1},
	} {
		line, start, after := pickLine(c.active, c.lines, now)
		var id int64
		if after != nil {
			id = after.ID
		}
		if line != c.line || !start.Equal(c.start) || id != c.after {
			t.Errorf("%s：第 %d 條線 %v 排在 #%d 之後", c.name, line, start, id)
		}
	}
}

func TestAcademyHelpers(t *testing.T) {
	farm := &models.Farm{}
	if academyEvent(farm) != nil {
		t.Error("沒有研究時不加虛擬活動")
	}
	types := map[string]models.AnimalType{"cow": {Code: "cow", FeedCost: 100, CycleSeconds: 1_000}}
	if academyAnimals(farm, types)["cow"].FeedCost != 100 {
		t.Error("沒有研究時動物不變")
	}
	base := fishing.Effects{"rare_bp": 10}
	if got := academyFishEffects(base, perksOf(farm)); got["rare_bp"] != 10 {
		t.Error(got)
	}

	farm.AcademyPlant, farm.AcademyRanch, farm.AcademyFish = 20, 20, 10
	ev := academyEvent(farm)
	if ev == nil || ev.QualityBonusBP != 100 || ev.MutationBonusBP != 100 || ev.SellPricePct != 100 {
		t.Errorf("%+v", ev)
	}
	if got := academyAnimals(farm, types)["cow"]; got.FeedCost != 90 || got.CycleSeconds != 900 || types["cow"].FeedCost != 100 {
		t.Errorf("省飼料、健康牧群 -10%%，而且不能改到共用的目錄：%+v %+v", got, types["cow"])
	}
	if got := academyFishEffects(base, perksOf(farm)); got["rare_bp"] != 210 || got["epic_bp"] != 80 || base["rare_bp"] != 10 {
		t.Errorf("釣魚 Lv.10 稀有 +2%%：%v（原本的 %v）", got, base)
	}
	if got := biteEffects(fishing.Effects{"bite_speed_pct": 20}, perksOf(farm)); got["bite_speed_pct"] != 30 {
		t.Error(got)
	}

	s := &GameService{AcademyRng: func() float64 { t.Fatal("機率是 0 時不能擲骰"); return 0 }}
	if s.academyHit(0) {
		t.Error("0% 不會中")
	}
	note := AcademyNote(i18n.Default, []HarvestDetail{{Found: "herb"}, {}, {Found: "crystal"}, {Found: "herb"}})
	if !strings.Contains(note, "藥草 ×2") || !strings.Contains(note, "水晶 ×1") || strings.Contains(note, "樹脂") {
		t.Error(note)
	}
	if en := AcademyNote("en", []HarvestDetail{{Found: "resin"}}); !strings.Contains(en, "Field Finds") || !strings.Contains(en, "Resin") {
		t.Error(en)
	}
	if AcademyNote(i18n.Default, []HarvestDetail{{}, {}}) != "" {
		t.Error("沒撿到東西就不寫")
	}
}

func TestCaravanQuote(t *testing.T) {
	prices := map[string]int{"bread": 1_000, "wheat": 10, balance.ItemLuckySachet: 500}
	cargo := []CaravanCargo{{"bread", 20}, {"wheat", 100}}
	q := caravanQuote(caravan.Snow, cargo, 2, prices, []string{"bread"})
	// 麵包是本週需求：20 × 1,000 × 1.5 + 1,000 = 31,000；路費 10%、護衛 2 級 10%；抽獎 1 + 31,000／15,000
	if q.Pieces != 120 || q.Value != 31_000 || q.Toll != 3_100 || q.Guard != 3_100 || q.Cost() != 6_200 || q.Draws != 3 {
		t.Fatalf("%+v", q)
	}
	if !caravanLoadable("wheat", prices) || caravanLoadable(balance.ItemLuckySachet, prices) || caravanLoadable("wood", prices) {
		t.Error("作物可以載；商隊的獎勵、沒有市價的素材不能載")
	}
	v := CaravanView{Slots: 2, Trips: []CaravanTrip{{Slot: 1}}}
	if v.FreeSlot() != 2 {
		t.Error(v.FreeSlot())
	}
}

// 每個註冊過的規則都要列進 FeatureKeys，否則管理網站「新功能設定」載入失敗（2026-12-10 動物競賽漏過一次）。
func TestFeatureKeysComplete(t *testing.T) {
	for _, key := range featurecfg.Keys() {
		if !slices.Contains(FeatureKeys, key) {
			t.Errorf("FeatureKeys 漏了 %s", key)
		}
	}
	for _, key := range []string{academy.ConfigKey, caravan.ConfigKey, stewpot.ConfigKey} { // 預設值送回去驗證後不變
		if v, err := featurecfg.Validate(key, featurecfg.Defaults(key)); err != nil || !reflect.DeepEqual(v, featurecfg.Defaults(key)) {
			t.Errorf("%s：%v %v", key, v, err)
		}
	}
	// 漁船：沒改過設定時，組隊出航與魚艙的欄位（2026-12-22）網站也要看得到、改得了
	v := featurecfg.Defaults(boat.ConfigKey)
	if got, err := featurecfg.Validate(boat.ConfigKey, v); err != nil || !reflect.DeepEqual(got, v) {
		t.Error(err)
	}
	for key, want := range map[string]string{"party_max_crew": "6", "party_recruit_minutes": "20", "party_share_pct": "10", "party_share_low_pct": "1", "hold_base": "200",
		"hold_step": "50", "hold_prices": "[50000 100000 200000 400000 800000 1000000]"} {
		if fmt.Sprint(v[key]) != want {
			t.Errorf("%s：%v", key, v[key])
		}
	}
}

// ---------- 需要資料庫 ----------

// scholar 等級、金幣、空間都足夠的農場；特效預設都不觸發。
func (e *env) scholar() int64 {
	e.t.Helper()
	old := weather.Fixed
	weather.Fixed = weather.Cloudy
	e.t.Cleanup(func() { weather.Fixed = old })
	pid := e.player()
	e.exec("UPDATE farms SET level = 20, gold = 100000000, warehouse_capacity = 100000 WHERE player_id = $1", pid)
	e.s.AcademyRng = func() float64 { return 0.999 }
	return pid
}

func (e *env) academyAt(pid int64, plant, ranchLv, craft, fish int) {
	e.t.Helper()
	e.exec("UPDATE farms SET academy_plant = $2, academy_ranch = $3, academy_craft = $4, academy_fish = $5 WHERE player_id = $1",
		pid, plant, ranchLv, craft, fish)
}

func TestAcademyResearch(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	fail := func(want string) func(ActionResult, error) {
		return func(r ActionResult, err error) { t.Helper(); e.raceFailed(r, err, want) }
	}
	fail("沒有這條")(e.s.StartResearch(e.ctx, pid, "gold = 0", 1))
	fail("重新整理")(e.s.StartResearch(e.ctx, pid, academy.Plant, 2))
	g := e.gold(pid)
	e.ok(e.s.StartResearch(e.ctx, pid, academy.Plant, 1))
	if e.gold(pid) != g-1_250 {
		t.Fatal("第 1 級 1,250")
	}
	fail("使用中")(e.s.StartResearch(e.ctx, pid, academy.Ranch, 1))
	fail("還沒完成")(e.s.ClaimResearch(e.ctx, pid))
	// 沙漏：剩餘時間減半
	e.give(pid, balance.ItemHourglass, 1)
	e.ok(e.s.UseHourglass(e.ctx, pid, "academy"))
	e.clock.Advance(30 * 60)
	e.ok(e.s.ClaimResearch(e.ctx, pid))
	fail("沒有研究")(e.s.ClaimResearch(e.ctx, pid))

	// 第 5 級要素材：缺素材時金幣也不扣
	e.academyAt(pid, 4, 0, 0, 0)
	g = e.gold(pid)
	fail("缺少")(e.s.StartResearch(e.ctx, pid, academy.Plant, 5))
	if e.gold(pid) != g {
		t.Fatal("失敗不扣錢")
	}
	for _, m := range academy.Current().Needs(academy.Plant, 5) {
		e.give(pid, m.Code, m.Qty)
	}
	e.ok(e.s.StartResearch(e.ctx, pid, academy.Plant, 5))
	for _, m := range academy.Current().Needs(academy.Plant, 5) {
		if n := e.scalar("SELECT coalesce(sum(quantity), 0)::int FROM inventory_items WHERE item_code = $1", m.Code); n != 0 {
			t.Fatalf("%s 要扣掉，剩 %d", m.Code, n)
		}
	}
	v := must[AcademyView](t)(e.s.Academy(e.ctx, pid))
	if v.Job == nil || v.Job.Target != 5 || v.Job.Ready {
		t.Fatalf("%+v", v.Job)
	}
	e.clock.Advance(5 * 3600)
	if td := must[TodoSummary](t)(e.s.TodoSummary(e.ctx, pid)); !td.AcademyReady {
		t.Fatal("待辦要提示研究完成")
	}
	if r := e.ok(e.s.ClaimResearch(e.ctx, pid)); !strings.Contains(r.Message, "產地信譽") {
		t.Fatal(r.Message)
	}

	// 最後一條升到 30：給稱號
	e.academyAt(pid, 30, 30, 29, 30)
	for _, m := range academy.Current().Needs(academy.Craft, 30) {
		e.give(pid, m.Code, m.Qty)
	}
	e.ok(e.s.StartResearch(e.ctx, pid, academy.Craft, 30))
	e.clock.Advance(24 * 3600)
	e.ok(e.s.ClaimResearch(e.ctx, pid))
	if n := e.scalar("SELECT count(*)::int FROM farm_titles WHERE title = $1", academy.DoctorTitle); n != 1 {
		t.Fatal("四條滿級要給稱號")
	}
	fail("最高等級")(e.s.StartResearch(e.ctx, pid, academy.Craft, 31))
}

func TestHarvestFeast(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	e.academyAt(pid, 29, 0, 0, 0)
	if _, err := e.s.HarvestFeast(e.ctx, pid); !gameerr.Is(err, gameerr.Validation) {
		t.Fatal(err)
	}
	e.academyAt(pid, 30, 0, 0, 0)
	if _, err := e.s.HarvestFeast(e.ctx, pid); err == nil || !strings.Contains(err.Error(), "沒有成熟") {
		t.Fatal(err)
	}
	e.grow(pid, 1, "wheat")
	e.grow(pid, 2, "wheat")
	e.clock.Advance(3 * 3600)
	per := e.scalar("SELECT sum(remaining_quantity)::int FROM farm_plots WHERE crop_type_id IS NOT NULL")
	// 放不下：整筆取消，不算用掉
	e.exec("UPDATE farms SET warehouse_capacity = $2 WHERE player_id = $1", pid, per)
	if _, err := e.s.HarvestFeast(e.ctx, pid); !gameerr.Is(err, gameerr.WarehouseFull) {
		t.Fatal(err)
	}
	if n := e.scalar("SELECT count(*)::int FROM farm_plots WHERE crop_type_id IS NOT NULL"); n != 2 {
		t.Fatalf("取消後作物要留著：%d 格", n)
	}
	e.exec("UPDATE farms SET warehouse_capacity = 100000 WHERE player_id = $1", pid)
	if r := e.ok(e.s.HarvestFeast(e.ctx, pid)); r.Quantity != per*2 {
		t.Fatalf("數量要加倍：%d，原本 %d", r.Quantity, per)
	}
	e.grow(pid, 1, "wheat")
	e.clock.Advance(3 * 3600)
	if _, err := e.s.HarvestFeast(e.ctx, pid); err == nil || !strings.Contains(err.Error(), "冷卻") {
		t.Fatal(err)
	}
}

func TestAcademyCraft(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	e.ok(e.r.Build(e.ctx, pid, "磨坊"))
	e.give(pid, "wheat", 300)
	e.academyAt(pid, 0, 0, 30, 0)
	for range 3 {
		e.ok(e.r.StartCraft(e.ctx, pid, "flour", 1))
	}
	ws := must[WorkshopStatus](t)(e.r.WorkshopStatus(e.ctx, pid))
	if ws.Busy["mill"] == nil || ws.Second["mill"] == nil || ws.Queued["mill"] != 1 || ws.QueueMax != balance.CraftQueueMax+3 {
		t.Fatalf("兩條線同時加工、1 張排隊：%+v", ws)
	}
	// 取消第一條線的訂單：只有同一條線的往前遞補
	before := e.scalar("SELECT extract(epoch FROM ready_at)::bigint FROM craft_orders WHERE line = 2")
	e.ok(e.r.CancelCraft(e.ctx, pid, ws.Busy["mill"].OrderID))
	if after := e.scalar("SELECT extract(epoch FROM ready_at)::bigint FROM craft_orders WHERE line = 2"); after != before {
		t.Fatal("第二條線的時間不能變")
	}
	e.clock.Advance(24 * 3600)
	e.s.AcademyRng = func() float64 { return 0 } // 全部觸發：多 1 份、退原料、每日沙漏
	wheat := e.qty(pid, "wheat")
	r := e.ok(e.r.CollectCraft(e.ctx, pid, ws.Second["mill"].OrderID))
	if r.Quantity != 2*ws.Second["mill"].OutputQuantity || e.qty(pid, "wheat") != wheat+1 || len(r.Extra) != 3 {
		t.Fatalf("%+v", r)
	}
}

func TestAcademyRanch(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	e.ok(e.r.Build(e.ctx, pid, "畜舍"))
	e.academyAt(pid, 0, 30, 0, 0)
	if st := must[AnimalStatus](t)(e.r.AnimalStatus(e.ctx, pid)); st.Capacity != 8 {
		t.Fatalf("黃金畜舍每座 8 隻：%d", st.Capacity)
	}
}

// 一鍵裝貨（2026-12-25）：本週需求優先、其餘價值高的在前、不超過載貨量，拿掉多載也不會多抽一次獎的貨物。
func TestCaravanAutoLoad(t *testing.T) {
	v := CaravanView{Capacity: 40, Demand: map[string][]string{caravan.Oasis: {"jam"}},
		Goods: []CaravanGood{{Code: "cake", Have: 10, Price: 900}, {Code: "jam", Have: 5, Price: 200}, {Code: "wheat", Have: 100, Price: 10}}}
	// 果醬 5×200×1.5 = 1,500、蛋糕 10×900 = 9,000 → 10,500（抽 3 次）；再載小麥不會多抽，拿掉；蛋糕少 1 個就剩 9,600（抽 2 次），留著
	got := v.AutoLoad(caravan.Oasis)
	if len(got) != 2 || got[0] != (CaravanCargo{"jam", 5}) || got[1] != (CaravanCargo{"cake", 10}) {
		t.Fatalf("%+v", got)
	}
	v.Capacity = 8 // 載貨量不夠：果醬 5、蛋糕 3 → 4,200（抽 1 次），只留到出發門檻 1,000 → 果醬 4 個 1,200
	if got = v.AutoLoad(caravan.Oasis); len(got) != 1 || got[0] != (CaravanCargo{"jam", 4}) {
		t.Fatalf("%+v", got)
	}
	v.Goods = v.Goods[2:] // 不夠出發門檻時全部載上，由畫面說明還差多少
	v.Goods[0].Have = 3
	if got = v.AutoLoad(caravan.Oasis); len(got) != 1 || got[0].Qty != 3 {
		t.Fatalf("%+v", got)
	}
	v.Goods = nil
	if got = v.AutoLoad(caravan.Oasis); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestCaravanTrip(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	e.give(pid, "bread", 40)
	e.r.CaravanRng = func() float64 { return 0.999 } // 沒有遇到盜賊
	v := must[CaravanView](t)(e.r.Caravan(e.ctx, pid))
	if v.Last != nil {
		t.Fatalf("還沒出發過：%+v", v.Last)
	}
	cargo := []CaravanCargo{{"bread", 20}}
	q := v.Quote(caravan.Oasis, cargo, 1)
	depart := func(cargo []CaravanCargo, guard int, most int64) (ActionResult, error) {
		return e.r.DepartCaravan(e.ctx, pid, caravan.Oasis, cargo, guard, most)
	}
	for want, c := range map[string]struct {
		cargo []CaravanCargo
		guard int
		most  int64
	}{
		"還沒有選擇": {nil, 0, 1e9}, "護衛等級": {cargo, 4, 1e9}, "數量不正確": {[]CaravanCargo{{"bread", -5}}, 0, 1e9},
		"最多載": {[]CaravanCargo{{"bread", 21}}, 0, 1e9}, "不能當": {[]CaravanCargo{{"wood", 1}}, 0, 1e9}, "市價剛剛變動": {cargo, 1, q.Cost() - 1},
	} {
		r, err := depart(c.cargo, c.guard, c.most)
		e.raceFailed(r, err, want)
	}
	if e.qty(pid, "bread") != 40 {
		t.Fatal("失敗不扣貨物")
	}
	g := e.gold(pid)
	e.ok(depart(cargo, 1, q.Cost()))
	if e.gold(pid) != g-int(q.Cost()) || e.qty(pid, "bread") != 20 {
		t.Fatal("出發要扣路費、護衛費與貨物")
	}
	if last := must[CaravanView](t)(e.r.Caravan(e.ctx, pid)).Last; last == nil || last.Route != caravan.Oasis || last.Guard != 1 || len(last.Cargo) != 1 || last.Cargo[0] != cargo[0] {
		t.Fatalf("重複上次：%+v", last)
	}
	r, err := depart(cargo, 1, 1e9)
	e.raceFailed(r, err, "還沒回來")
	id := int64(e.scalar("SELECT id::int FROM farm_caravans"))
	out, err := e.f.ClaimCaravan(e.ctx, pid, id)
	e.raceFailed(out.ActionResult, err, "還沒回來")
	other := e.farmer("別人", e.group("別的群組"))
	e.clock.Advance(12 * 3600)
	out, err = e.f.ClaimCaravan(e.ctx, other, id)
	e.raceFailed(out.ActionResult, err, "找不到") // 不能領別人的商隊
	if td := must[TodoSummary](t)(e.s.TodoSummary(e.ctx, pid)); td.CaravanReady != 1 {
		t.Fatal(td.CaravanReady)
	}
	out, err = e.f.ClaimCaravan(e.ctx, pid, id)
	if err != nil || out.Robbed || out.Route != caravan.Oasis || out.Quantity < 1 {
		t.Fatalf("%+v %v", out, err)
	}
	out, err = e.f.ClaimCaravan(e.ctx, pid, id)
	e.raceFailed(out.ActionResult, err, "已經領取")

	g = e.gold(pid)
	e.ok(e.r.UpgradeWagon(e.ctx, pid, 1))
	r, err = e.r.UpgradeWagon(e.ctx, pid, 1) // 舊畫面重複按
	e.raceFailed(r, err, "重新整理")
	e.ok(e.r.BuyCaravanSlot(e.ctx, pid))
	r, err = e.r.BuyCaravanSlot(e.ctx, pid)
	e.raceFailed(r, err, "已經有 2 支")
	if e.gold(pid) != g-20_000-500_000 {
		t.Fatal("馬車 20,000、第 2 支商隊 500,000")
	}
}

// 魚餌、藏寶圖碎片不佔倉庫，放進釣具與藏寶圖。
func TestCaravanSpecialRewards(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	e.exec(`INSERT INTO farm_caravans (farm_id, slot, route, cargo, cargo_value, guard_level, cost, depart_at, return_at, result)
		SELECT id, 1, 'port', '[]'::json, 0, 0, 0, $2, $3, $4::json FROM farms WHERE player_id = $1`,
		pid, e.clock.Now().Add(-time.Hour), e.clock.Now(), `{"robbed":true,"loss_pct":40,"planned":5,"draws":3,"items":[{"code":"dragon_bait","qty":6},{"code":"fragment","qty":2}]}`)
	out, err := e.f.ClaimCaravan(e.ctx, pid, int64(e.scalar("SELECT id::int FROM farm_caravans")))
	if err != nil || !out.Robbed || !strings.Contains(out.Message, "盜賊") {
		t.Fatalf("%+v %v", out, err)
	}
	if n := e.scalar("SELECT coalesce(sum(quantity), 0)::int FROM farm_fishing_gear WHERE gear_code = 'dragon_bait'"); n != 6 {
		t.Fatalf("龍涎香餌 %d", n)
	}
}

// 大漁汛期間不會釣到普通魚；雙魚上鉤多一條 auto 魚（不進比賽與釣魚排行）；省餌退回魚餌。
func TestAcademyFishing(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	e.equipStarter(pid, 30)
	e.setFishingSettings(successPct(100))
	r, err := e.s.StartTide(e.ctx, pid)
	e.raceFailed(r, err, "Lv.30")
	e.academyAt(pid, 0, 0, 0, 30)
	e.ok(e.s.StartTide(e.ctx, pid))
	r, err = e.s.StartTide(e.ctx, pid)
	e.raceFailed(r, err, "正在進行中")
	e.f.AcademyRng = func() float64 { return 0 } // 省餌、雙魚上鉤都觸發
	bait := func() int {
		return e.scalar("SELECT coalesce(sum(quantity), 0)::int FROM farm_fishing_gear WHERE gear_code = 'worm_bait'")
	}
	for i := range 5 {
		e.fisher(uint64(i + 1))
		before := bait()
		v := e.castAndHook(pid)
		if bait() != before {
			t.Fatalf("省餌：%d → %d", before, bait())
		}
		if v = e.fight(pid, v); v.Status == "landed" && v.Fish.Rarity == "common" {
			t.Fatalf("大漁汛期間釣到普通魚 %+v", v.Fish)
		}
	}
	manual := e.scalar("SELECT count(*)::int FROM farm_fish WHERE NOT auto")
	if twins := e.scalar("SELECT count(*)::int FROM farm_fish WHERE auto AND session_id IS NULL"); manual == 0 || twins != manual {
		t.Fatalf("釣到 %d 條，雙魚 %d 條", manual, twins)
	}
	e.clock.Advance(3600)
	r, err = e.s.StartTide(e.ctx, pid)
	e.raceFailed(r, err, "冷卻")
}

// 自動加工機填滿兩條生產線；自動收割機收成不加倍，但一樣有田間拾寶。
func TestAcademyMachines(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	e.ok(e.r.Build(e.ctx, pid, "磨坊"))
	e.ownMachine(pid, "auto_processor")
	e.ok(e.x.SetProcessorRecipe(e.ctx, pid, "麵粉"))
	e.give(pid, "wheat", 3*balance.CraftMaxQuantity*2)
	e.academyAt(pid, 0, 0, 30, 0)
	e.run(pid)
	if n := e.scalar("SELECT count(DISTINCT line)::int FROM craft_orders WHERE status <> 'collected'"); n != 2 {
		t.Fatalf("兩條線都要開單：%d", n)
	}
	if note := e.run(pid); note != "" {
		t.Fatal("兩條線都在忙，不再開單", note)
	}

	e.academyAt(pid, 30, 0, 0, 0)
	e.x.AcademyRng = func() float64 { return 0 }
	e.ownMachine(pid, "auto_harvester")
	e.grow(pid, 1, "wheat")
	e.clock.Advance(3 * 3600)
	per := e.scalar("SELECT remaining_quantity FROM farm_plots WHERE crop_type_id IS NOT NULL")
	wheat := e.qty(pid, "wheat")
	e.run(pid)
	if got := e.qty(pid, "wheat") - wheat; got != per {
		t.Fatalf("自動收割不加倍：收了 %d，應該是 %d", got, per)
	}
	if n := e.bpQty(pid, "resin"); n != 1 {
		t.Fatalf("自動收割也有田間拾寶：樹脂 %d", n)
	}
}

// 種植的三個特效（2026-12-25 換掉只有手動收成才有的）：特殊種子也有田間拾寶、素材背包滿了不影響收成；
// 作物售價 +5%；NPC 訂單金幣 +20%，頁面顯示的和實際拿到的一樣。
func TestAcademyPlantPerks(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	price := func() int { return e.ok(e.s.SellCrop(e.ctx, pid, "watermelon", 1, "normal", "none")).GoldDelta }
	e.give(pid, "watermelon", 2) // 單價取整數，太便宜的作物看不出 5%
	e.academyAt(pid, 24, 0, 0, 0)
	base := price()
	e.academyAt(pid, 25, 0, 0, 0)
	if got := price(); got <= base || got > base*105/100+1 {
		t.Fatalf("售價 +5%%：%d → %d", base, got)
	}

	// 手動收成：一般種子與特殊種子都會撿到；這格的明細寫出素材
	e.s.AcademyRng = func() float64 { return 0 }
	e.grow(pid, 1, "wheat")
	e.clock.Advance(3 * 3600)
	r := e.ok(e.s.HarvestAll(e.ctx, pid))
	if e.bpQty(pid, "resin") != 1 || !strings.Contains(r.Message, "田間拾寶") {
		t.Fatal(e.bpQty(pid, "resin"), r.Message)
	}
	// 素材背包滿了：照常收成，只是沒有撿到
	e.grow(pid, 1, "wheat") // 買種子也要背包空間，所以先種
	e.give(pid, "wood", 1_000_000)
	e.clock.Advance(3 * 3600)
	if r := e.ok(e.s.HarvestAll(e.ctx, pid)); e.bpQty(pid, "resin") != 1 || strings.Contains(r.Message, "田間拾寶") {
		t.Fatal(e.bpQty(pid, "resin"), r.Message)
	}

	// NPC 訂單
	e.exec("DELETE FROM inventory_items WHERE item_code = 'wood'")
	e.academyAt(pid, 4, 0, 0, 0)
	before := must[NpcOrdersView](t)(e.r.NpcOrders(e.ctx, pid))
	e.academyAt(pid, 5, 0, 0, 0)
	after := must[NpcOrdersView](t)(e.r.NpcOrders(e.ctx, pid))
	o := after.Orders[0]
	if after.RewardPct != 20 || o.Reward != before.Orders[0].Reward*120/100 {
		t.Fatalf("%d → %d", before.Orders[0].Reward, o.Reward)
	}
	for _, l := range o.Items {
		e.give(pid, l.Code, l.Qty)
	}
	if got := e.ok(e.r.DeliverNpcOrder(e.ctx, pid, o.ID)); got.GoldDelta != o.Reward {
		t.Fatalf("拿到 %d，頁面寫 %d", got.GoldDelta, o.Reward)
	}
}

func TestAcademyCaravanReminders(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	on := true
	who := ReminderWho{DiscordUserID: "u1", GuildID: "g1", ChannelID: "c1", Lang: "zh-TW"}
	for _, ch := range []ReminderChange{{QuietOff: true}, {Enable: &on}, {ToggleKind: "academy"}, {ToggleKind: "caravan"}} {
		e.ok(e.s.UpdateReminder(e.ctx, pid, who, ch))
	}
	e.ok(e.s.StartResearch(e.ctx, pid, academy.Plant, 1))
	e.give(pid, "bread", 20)
	e.ok(e.r.DepartCaravan(e.ctx, pid, caravan.Oasis, []CaravanCargo{{"bread", 20}}, 0, 1e9))
	e.exec("UPDATE farm_reminders SET next_check_at = $1", e.clock.Now())
	if jobs, _ := must2(t)(e.s.ClaimDueReminders(e.ctx, 500)); len(jobs) != 0 {
		t.Fatal("都還沒完成", jobs)
	}
	e.clock.Advance(12 * 3600)
	e.exec("UPDATE farm_reminders SET next_check_at = $1", e.clock.Now())
	jobs, _ := must2(t)(e.s.ClaimDueReminders(e.ctx, 500))
	if len(jobs) != 1 {
		t.Fatal(jobs)
	}
	if text := strings.Join(jobs[0].Lines, "\n"); !strings.Contains(text, "🎓") || !strings.Contains(text, "🐫") {
		t.Fatal(text)
	}
}

// TestAcademyBreeder 植物育種家（2026-12-18，Migration 0057）：要先建造種子實驗室；Lv.30 研究槽 +1，育苗費、時間打折。
func TestAcademyBreeder(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	_, err := e.s.StartResearch(e.ctx, pid, academy.Breed, 1)
	wantMsg(t, err, gameerr.Validation, "要先建造種子實驗室")
	if v := must[AcademyView](t)(e.s.Academy(e.ctx, pid)); v.LabBuilt {
		t.Fatal("還沒有實驗室")
	}
	e.ok(e.s.BuildSeedLab(e.ctx, pid))
	e.ok(e.s.StartResearch(e.ctx, pid, academy.Breed, 1))
	e.clock.Advance(3600)
	e.ok(e.s.ClaimResearch(e.ctx, pid))
	if lv := e.scalar("SELECT academy_breed::int FROM farms WHERE player_id = $1", pid); lv != 1 {
		t.Fatal("植物育種家 Lv.1", lv)
	}

	base := e.lab(pid)
	e.exec("UPDATE farms SET academy_breed = 30 WHERE player_id = $1", pid)
	e.s.LabRng = func() float64 { return 0.1 }
	wheat := e.identify(pid, "wheat")
	v := e.lab(pid)
	if v.Slots != base.Slots+1 || v.Breed.Slots != 1 || v.Breed.TimePct != 30 {
		t.Fatalf("研究槽 %d → %d，%+v", base.Slots, v.Slots, v.Breed)
	}
	price, qty := e.scalar("SELECT sell_price FROM crop_types WHERE code = 'wheat'"), e.scalar("SELECT harvest_quantity FROM crop_types WHERE code = 'wheat'")
	full := seedlab.CloneFee(wheat.Genes, price, qty)
	if want := (full*70 + 99) / 100; wheat.CloneFee != want || want >= full {
		t.Fatal("育苗費 -30%", wheat.CloneFee, want, full)
	}
	gold := e.gold(pid)
	e.ok(e.s.StartClone(e.ctx, pid, wheat.ID, 1, false))
	if e.gold(pid) != gold-wheat.CloneFee {
		t.Fatal("扣打折後的育苗費")
	}
	// 研究 Lv.1 只有 1 個槽，Lv.30 的育種大師再 +1：可以同時育苗第二顆
	corn := e.identify(pid, "corn")
	e.ok(e.s.StartClone(e.ctx, pid, corn.ID, 1, false))
	if td := must[TodoSummary](t)(e.s.TodoSummary(e.ctx, pid)); td.LabFreeSlots != 0 {
		t.Fatal("兩個槽都在用", td.LabFreeSlots)
	}
	// 測試的小麥育苗 3 分鐘 × 70% = 2 分 6 秒
	e.clock.Advance(125)
	_, err = e.s.CollectLab(e.ctx, pid)
	wantMsg(t, err, gameerr.Validation, "還沒完成")
	e.clock.Advance(1)
	e.ok(e.s.CollectLab(e.ctx, pid))
}
