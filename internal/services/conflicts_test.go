package services

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/boat"
	eventrules "farmgm/internal/game/events"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/mushroom"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/game/town"
	"farmgm/internal/game/weather"

	petrules "farmgm/internal/game/pets"
)

// 道具與機器互相衝突的地方（2026-12-22）：每個測試對應一個修正。

// 自動販售機 × 自動加工機：配方用得到的原料先留著，留夠了才照賣；加工機停用或作物設成「不保留」時全部賣掉。
func TestAutoSellerLeavesProcessorIngredients(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	e.setGoldRecorded(pid, 5_000_000)
	e.ok(e.r.Build(e.ctx, pid, "磨坊"))
	e.ownMachine(pid, "auto_processor")
	e.ok(e.s.BuyItem(e.ctx, pid, balance.ToolAutoSeller, 1))
	harvest := func(quality, mutation string) string {
		e.t.Helper()
		e.grow(pid, 1, "wheat")
		e.clock.Advance(3600)
		e.exec("UPDATE farm_plots SET quality = $1, mutation = $2 WHERE plot_number = 1", quality, mutation)
		return e.ok(e.s.HarvestCrop(e.ctx, pid, 1)).Message
	}
	sold := func(m string) bool { return strings.Contains(m, "自動販售機賣出") }
	if m := harvest("normal", "none"); !sold(m) {
		t.Fatal("沒有設定配方：照賣", m)
	}
	e.ok(e.x.SetProcessorRecipe(e.ctx, pid, "麵粉"))
	if m := harvest("normal", "none"); sold(m) || !strings.Contains(m, "🏭 留 2 個給自動加工機") || e.bpQty(pid, "wheat") != 2 {
		t.Fatal("原料要留下來", m)
	}
	v := must[AutoSellerView](t)(e.s.AutoSeller(e.ctx, pid))
	full := balance.Recipes["flour"].Inputs["wheat"] * balance.CraftMaxQuantity
	if len(v.Processor) != 1 || v.Processor[0].Max != full {
		t.Fatalf("%+v，應該留到 %d 個", v.Processor, full)
	}
	if m := harvest("rare", "none"); !sold(m) {
		t.Fatal("加工機用不到的品質：照賣", m)
	}
	if m := harvest("normal", "golden"); !sold(m) {
		t.Fatal("黃金作物不能加工：照賣", m)
	}
	e.give(pid, "wheat", full)
	if m := harvest("normal", "none"); !sold(m) {
		t.Fatal("已經留夠了：照賣", m)
	}
	e.exec("DELETE FROM inventory_items WHERE item_code = 'wheat'")
	e.ok(e.s.SetAutoSellerKeep(e.ctx, pid, "wheat", []string{KeepNone}))
	if m := harvest("normal", "none"); !sold(m) {
		t.Fatal("玩家指定不保留：照賣", m)
	}
	e.ok(e.s.SetAutoSellerKeep(e.ctx, pid, "wheat", []string{KeepInherit}))
	e.ok(e.x.SetMachineEnabled(e.ctx, pid, "auto_processor", false))
	if m := harvest("normal", "none"); !sold(m) {
		t.Fatal("加工機停用：照賣", m)
	}
}

// 自動收割機 × 豐收祭：開了「留給豐收祭」就不搶先收走成熟的作物；乾枯的還是會收；發動後恢復收成。
func TestHarvesterHoldsCropsForFeast(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	e.ownMachine(pid, "auto_harvester")
	e.setFarm(pid, "level", 20)
	_, err := e.s.SetFeastHold(e.ctx, pid, true)
	wantMsg(t, err, gameerr.Validation, "才能發動豐收祭")
	e.academyAt(pid, 30, 0, 0, 0)
	e.ok(e.s.SetFeastHold(e.ctx, pid, true))
	if !must[AcademyView](t)(e.s.Academy(e.ctx, pid)).FeastHold {
		t.Fatal("學院畫面要顯示已保留")
	}
	e.grow(pid, 1, "wheat")
	e.clock.Advance(3 * 3600)
	if note := e.run(pid); note != "" || e.status(pid).Plots[0].State != rules.PlotReady {
		t.Fatal("成熟的作物要留在田裡", note)
	}
	e.clock.Advance(balance.WitherSeconds)
	if note := e.run(pid); !strings.Contains(note, "收成 1 格") {
		t.Fatal("放到乾枯的要收", note)
	}
	e.grow(pid, 1, "wheat")
	e.clock.Advance(3 * 3600)
	e.ok(e.s.HarvestFeast(e.ctx, pid))
	e.grow(pid, 1, "wheat")
	e.clock.Advance(3 * 3600)
	if note := e.run(pid); !strings.Contains(note, "收成 1 格") {
		t.Fatal("豐收祭冷卻中：照常自動收成", note)
	}
	e.clock.Advance(float64(30 * 24 * 3600))
	e.ok(e.s.SetFeastHold(e.ctx, pid, false))
	e.grow(pid, 1, "wheat")
	e.clock.Advance(3 * 3600)
	if note := e.run(pid); !strings.Contains(note, "收成 1 格") {
		t.Fatal("關掉之後照常收成", note)
	}
}

// 自動加工機自動領取 ×「時間管理」：機器先領走也會拿到當天的沙漏，一天只有一次。
func TestAutoCollectGivesDailyHourglass(t *testing.T) {
	e := setup(t)
	pid := e.scholar()
	e.ok(e.r.Build(e.ctx, pid, "磨坊"))
	e.ownMachine(pid, "auto_processor")
	e.setFarm(pid, "level", 20)
	e.academyAt(pid, 0, 0, 25, 0)
	e.give(pid, "wheat", 6)
	for i := range 2 {
		e.ok(e.r.StartCraft(e.ctx, pid, "flour", 1))
		e.clock.Advance(3600)
		if note := e.run(pid); !strings.Contains(note, "領取 1 張訂單") {
			t.Fatal(note)
		}
		if got, want := e.qty(pid, balance.ItemHourglass), perksOf(&models.Farm{AcademyCraft: 25}).GlassPerDay; got != want {
			t.Fatalf("第 %d 次領取後沙漏 %d 個，應該是 %d", i+1, got, want)
		}
	}
}

// 自動收割機 × 地下菇房：同一次自動處理先把農田收空，菇床照剛收走的作物長菇；種了新的就看新的。
func TestCellarRemembersHarvestedCrops(t *testing.T) {
	e := setup(t)
	pid := e.rancher()
	e.ownMachine(pid, "auto_harvester")
	e.cellar(pid)
	e.grow(pid, 1, "strawberry")
	e.clock.Advance(mushroom.GrowSeconds)
	before := e.cellar(pid)
	if before.Remembered || before.Planted != 1 {
		t.Fatalf("%+v", before)
	}
	if note := e.run(pid); !strings.Contains(note, "收成 1 格") {
		t.Fatal(note)
	}
	after := e.cellar(pid)
	if !after.Remembered || len(before.Nutrients) != 1 || !reflect.DeepEqual(after.Nutrients, before.Nutrients) {
		t.Fatalf("養分要照剛收走的草莓：%+v → %+v", before.Nutrients, after.Nutrients)
	}
	e.ok(e.r.HarvestMushrooms(e.ctx, pid))
	if e.bpQty(pid, "enoki")+e.bpQty(pid, "glowcap") == 0 {
		t.Fatal("要長出草莓對應的菇")
	}
	e.grow(pid, 1, "wheat")
	if e.cellar(pid).Remembered {
		t.Fatal("農田有作物時照現在種的")
	}
}

// 自動釣魚機 × 手動裝備的魚餌：可以指定機器專用的魚餌；裝假餌時會說明為什麼停。
func TestAutoFisherOwnBait(t *testing.T) {
	e := setup(t)
	pid := e.machine(20, 5_000_000)
	e.setFarm(pid, "level", 30)
	e.ok(e.f.BuyFishingGear(e.ctx, pid, "lure_minnow", 1))
	e.ok(e.f.EquipFishingGear(e.ctx, pid, "lure_minnow"))
	e.clock.Advance((10 * time.Minute).Seconds())
	if st := e.autoFish(pid); st.Caught != 0 || !st.NoBait || !st.LureOnly {
		t.Fatalf("裝假餌：%+v", st)
	}
	_, err := e.s.SetAutoFishBait(e.ctx, pid, "lure_minnow")
	wantMsg(t, err, gameerr.Validation, "假餌只能自己用路亞釣")
	_, err = e.s.SetAutoFishBait(e.ctx, pid, "deep_sea_bait")
	wantKind(t, err, gameerr.Validation) // 沒有持有
	_, err = e.s.SetAutoFishBait(e.ctx, pid, "bamboo_rod")
	wantKind(t, err, gameerr.Validation) // 不是魚餌
	e.ok(e.s.SetAutoFishBait(e.ctx, pid, "worm_bait"))
	if st := e.autoFish(pid); st.Caught != 0 || st.NoBait || st.LureOnly {
		t.Fatalf("停住的時間不補算：%+v", st)
	}
	worms := e.gearQty(pid, "worm_bait")
	e.clock.Advance((10 * time.Minute).Seconds())
	if st := e.autoFish(pid); st.Caught != 2 || st.BaitUsed != 2 {
		t.Fatalf("%+v", st)
	}
	if e.gearQty(pid, "worm_bait") != worms-2 || e.gearQty(pid, "lure_minnow") != 1 {
		t.Fatal("只能用掉指定的魚餌")
	}
	v := must[AutoFisherView](t)(e.s.AutoFisher(e.ctx, pid))
	if len(v.Baits) != 1 || v.Baits[0].Code != "worm_bait" || !v.Baits[0].Current {
		t.Fatalf("%+v", v.Baits)
	}
	e.ok(e.s.SetAutoFishBait(e.ctx, pid, ""))
	e.clock.Advance((10 * time.Minute).Seconds())
	if st := e.autoFish(pid); st.Caught != 0 || !st.LureOnly {
		t.Fatalf("改回跟著裝備：%+v", st)
	}
	e.invariant()
}

// 大浪 × 假餌：假餌平常不會用掉，最多沖走 1 個。
func TestWaveTakesOneLure(t *testing.T) {
	e := setup(t)
	pid := e.coastSailor()
	e.ok(e.f.BuyFishingGear(e.ctx, pid, "lure_minnow", 8))
	e.ok(e.f.EquipFishingGear(e.ctx, pid, "lure_minnow"))
	e.ok(e.f.SetFishingMethod(e.ctx, pid, fishing.MethodLure))
	e.onlyEvent(boat.EvWave)
	left := e.gearQty(pid, "lure_minnow")
	if r := e.coastCatch(pid); !strings.Contains(r.Event, "沖走 1 個") {
		t.Fatal(r.Event)
	}
	if got := e.gearQty(pid, "lure_minnow"); got != left-1 {
		t.Fatalf("假餌 %d → %d", left, got)
	}
}

// 大漁汛 × 海鷗指路：大漁汛本來就沒有普通魚，海鷗指路留到之後的竿。
func TestTideKeepsGull(t *testing.T) {
	e := setup(t)
	e.onlyEvent(boat.EvGull)
	pid := e.coastSailor()
	e.academyAt(pid, 0, 0, 0, 30)
	e.f.AcademyRng = func() float64 { return 0.999 }
	e.coastCatch(pid)
	e.onlyEvent("")
	e.ok(e.s.StartTide(e.ctx, pid))
	e.coastCatch(pid)
	if !e.boatState(pid).GullNext {
		t.Fatal("大漁汛期間不能用掉海鷗指路")
	}
	if odds := e.fov(pid).Chances; len(odds) == 0 || odds["common"] > 0 {
		t.Fatalf("大漁汛期間機率表的普通魚要是 0：%+v", odds)
	}
	e.clock.Advance(3600) // 大漁汛結束：海鷗指路用在這一竿
	if r := e.coastCatch(pid); r.Fish.Rarity == "common" || e.boatState(pid).GullNext {
		t.Fatalf("海鷗指路：至少稀有 %+v", r.Fish)
	}
}

// 大漁汛 × 魚群經過：沒有普通魚可以換掉時，魚群只會擠掉史詩、傳說，次數留到之後；機率表也不算（2026-12-28）。
func TestTideKeepsSchool(t *testing.T) {
	e := setup(t)
	e.onlyEvent(boat.EvSchool)
	pid := e.coastSailor()
	e.academyAt(pid, 0, 0, 0, 30)
	e.f.AcademyRng = func() float64 { return 0.999 }
	e.ok(e.s.StartTide(e.ctx, pid))
	before := e.fov(pid).Chances
	e.coastCatch(pid)
	e.onlyEvent("")
	left := e.boatState(pid).SchoolLeft
	if left != boat.Current().Events.SchoolCasts {
		t.Fatal("要先碰到魚群經過", left)
	}
	if after := e.fov(pid).Chances; !reflect.DeepEqual(after, before) || after["legendary"] <= 0 {
		t.Fatalf("大漁汛期間機率不能因為魚群變低：%v → %v", before, after)
	}
	e.coastCatch(pid)
	if got := e.boatState(pid).SchoolLeft; got != left {
		t.Fatalf("大漁汛期間不能用掉魚群經過：%d → %d", left, got)
	}
	e.clock.Advance(3600) // 大漁汛結束：照常使用
	e.coastCatch(pid)
	if got := e.boatState(pid).SchoolLeft; got != left-1 {
		t.Fatalf("大漁汛結束後要用掉 1 竿：%d → %d", left, got)
	}
}

// 寵物零食 × 自動釣魚機：看每條魚釣到的時間，不是結算的時間（2026-12-28）。
// 亂數固定在「只有零食生效時才會是稀有魚」的位置，所以稀有度就看得出那條魚有沒有加成。
func TestAutoFisherPetTreatByCatchTime(t *testing.T) {
	e := setup(t)
	pid := e.machine(1_000, 5_000_000)
	e.exec("UPDATE farms SET fish_basket_level = 3 WHERE player_id = $1", pid) // 80 格
	e.ok(e.r.BuyPet(e.ctx, pid, petrules.Bird))
	e.give(pid, balance.ItemPetTreat, 2)
	common := func(pct int) int { // 這個加成下普通魚佔的萬分比
		n := boat.RarityBP(fishing.SpotCreek, fishing.DefaultSettings().RarityBP)["common"]
		for _, bp := range petrules.BirdFishBP(pct) {
			n -= bp
		}
		return n
	}
	base := petrules.BasePct(petrules.Bird)
	low, high := common(balance.PetTreatBoost(base)), common(base)
	if low >= high {
		t.Fatal("測試用的加成太小", low, high)
	}
	e.s.AutoFishRng = func() float64 { return float64(low+high) / 2 / 10_000 }
	count := func(where string, args ...any) int {
		return e.scalar("SELECT count(*)::int FROM farm_fish WHERE auto AND "+where, args...)
	}
	e.clock.Advance((10 * time.Minute).Seconds())
	r := e.ok(e.s.UseBoost(e.ctx, pid, balance.ItemPetTreat))
	if count("rarity = 'common'") != 2 || count("true") != 2 || !strings.Contains(r.Message, "自動釣魚機釣到 2 條魚") {
		t.Fatal("使用前累積的魚先結算，沒有加成", count("rarity = 'common'"), count("true"), r.Message)
	}
	start := e.clock.Now()
	end := start.Add(6 * time.Hour)
	e.clock.Advance(7 * 3600) // 過期 1 小時後才來看
	e.autoFish(pid)
	inside, outside := count("caught_at > $1 AND caught_at < $2", start, end), count("caught_at >= $1", end) // 剛好在 start 的那條是使用前結算的
	if inside == 0 || outside == 0 {
		t.Fatal("生效期間、過期後都要有魚", inside, outside)
	}
	if n := count("caught_at > $1 AND caught_at < $2 AND rarity <> 'common'", start, end); n != inside {
		t.Fatalf("生效期間的 %d 條都要有加成，只有 %d 條", inside, n)
	}
	if n := count("caught_at >= $1 AND rarity = 'common'", end); n != outside {
		t.Fatalf("過期後的 %d 條都不能有加成，只有 %d 條沒有", outside, n)
	}
	// 過期後再用一次會蓋掉上一次的時間：同樣先結算
	e.exec("DELETE FROM farm_fish") // 清空魚簍，滿了不會再釣
	e.clock.Advance((10 * time.Minute).Seconds())
	e.ok(e.s.UseBoost(e.ctx, pid, balance.ItemPetTreat))
	if n := count("true"); n != 2 {
		t.Fatal("重新開始前要先結算", n)
	}
	e.invariant()
}

// 誘魚粉 × 海鮮鍋：上鉤加速已經到上限時，大鍋菜頁要提醒吃了不會更快（2026-12-28）。
func TestSeafoodStewWarnsAtBiteCap(t *testing.T) {
	e := setup(t)
	pid := e.coastSailor()
	e.exec(`INSERT INTO group_pots (group_id, dish, status, players, slot_target, done_at) SELECT home_group_id, $2, 'done', 1, 400, $3 FROM farms WHERE player_id = $1`,
		pid, stewpot.Seafood, e.clock.Now())
	e.exec("INSERT INTO group_pot_contribs (pot_id, player_id, veg, bowl) SELECT max(id), $1, 400, true FROM group_pots", pid)
	bait := func(pct int) {
		e.exec(`UPDATE fishing_gear SET effects = jsonb_set(effects::jsonb, '{bite_speed_pct}', to_jsonb($1::int))::json WHERE code = 'worm_bait'`, pct)
	}
	t.Cleanup(func() { bait(0) })
	bait(40)
	if v := e.stew(pid); v.Done == nil || v.Done.BiteCap != 0 {
		t.Fatalf("還沒到上限：%+v", v.Done)
	}
	e.give(pid, boat.ItemPowder, 1)
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemPowder, false))
	if v := e.stew(pid); v.Done.BiteCap != maxBiteSpeedPct {
		t.Fatalf("魚餌 40＋誘魚粉 40：%+v", v.Done)
	}
	if got := e.boatState(pid).PowderLeft; got != boat.Current().PowderCasts {
		t.Fatal("看頁面不能扣次數", got)
	}
}

// 灑水器 × 限時生長活動：和真的晴天一樣算進活動加成的上限。
func TestSprinklerSharesEventCap(t *testing.T) {
	g := growBoosts{sprinkler: weather.Kinds[weather.Sunny].GrowReductionPct}
	crop := &models.CropType{GrowSeconds: 10_000}
	one, _ := g.seconds(crop, "none", 0)
	if want := crop.GrowSeconds * (100 - g.sprinkler) / 100; one != want {
		t.Fatalf("只有灑水器：%d，應該是 %d", one, want)
	}
	g.sprinkler = balance.EventMaxGrowReductionPct + 30
	capped, _ := g.seconds(crop, "none", 0)
	if want := crop.GrowSeconds * (100 - balance.EventMaxGrowReductionPct) / 100; capped != want {
		t.Fatalf("超過上限：%d，應該是 %d", capped, want)
	}
}

// 永久加速（溫室＋生長基因＋風車）和活動類加速相乘（2026-12-23：原本相加到 100%，48 小時的作物 1 分鐘就成熟）。
func TestGrowBoostsMultiply(t *testing.T) {
	mill, _ := town.Find(town.Windmill)
	crop := &models.CropType{GrowSeconds: 172_800}
	event := func(id int64, pct int) *eventrules.Event {
		return &eventrules.Event{ID: id, SellPricePct: 100, GrowReductionPct: pct}
	}
	for _, c := range []struct {
		name                    string
		green, gene, wind, temp int
		want                    int
	}{
		{"只有永久：照樣相加", 25, 24, 17, 0, 172_800 * 34 / 100},
		{"平常全滿", 25, 24, 17, 15, 172_800 * 34 * 85 / 10_000},
		{"及時雨全滿", 25, 24, 17, 35, 172_800 * 34 * 65 / 10_000},
		{"兩組都到上限", 60, 24, 17, 90, 172_800 * 25 * 25 / 10_000},
	} {
		g := growBoosts{greenhouse: c.green, active: []*eventrules.Event{event(mill.EventID, c.wind), event(3, c.temp)}}
		if got, _ := g.seconds(crop, "none", c.gene); got != c.want {
			t.Errorf("%s：%d，應該是 %d", c.name, got, c.want)
		}
	}
	// 已經疊滿活動時，溫室再升一級仍然更快
	g := growBoosts{greenhouse: 20, sprinkler: 35, active: []*eventrules.Event{event(mill.EventID, 17)}}
	before, _ := g.seconds(crop, "none", 24)
	g.greenhouse = 25
	if after, _ := g.seconds(crop, "none", 24); after >= before {
		t.Errorf("升級溫室沒有變快：%d → %d", before, after)
	}
}

// 雨衣稻草人、灑水器：用之前先說明今天適不適合用。
func TestBoostTipsFollowWeather(t *testing.T) {
	e := setup(t)
	old := weather.Fixed
	defer func() { weather.Fixed = old }()
	for _, c := range []struct{ today, guard, sprinkler string }{
		{weather.Storm, "今天有暴風", "現在用正好"},
		{weather.Sunny, "都沒有暴風", "先留著"},
		{weather.Cloudy, "都沒有暴風", "現在用正好"},
	} {
		weather.Fixed = c.today
		if g := boostTip(e.ctx, balance.ItemStormGuard, e.clock.Now()); !strings.Contains(g, c.guard) {
			t.Errorf("%s 雨衣稻草人：%s", c.today, g)
		}
		if g := boostTip(e.ctx, balance.ItemSprinkler, e.clock.Now()); !strings.Contains(g, c.sprinkler) {
			t.Errorf("%s 灑水器：%s", c.today, g)
		}
	}
}

// 雨衣稻草人擋下暴風時，訊息要說是雨衣稻草人擋的，不是防守設施。
func TestStormMessageNamesGuard(t *testing.T) {
	e := setup(t)
	old := weather.Fixed
	defer func() { weather.Fixed = old }()
	weather.Fixed = weather.Cloudy
	pid := e.player()
	e.give(pid, balance.ItemStormGuard, 1)
	e.grow(pid, 1, "carrot")
	e.clock.Advance(3 * 3600)
	weather.Fixed = weather.Storm
	e.ok(e.s.UseBoost(e.ctx, pid, balance.ItemStormGuard))
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1)); !strings.Contains(r.Message, "雨衣稻草人擋下暴風") {
		t.Fatal(r.Message)
	}
}

// 菇床上顯示的稀有菇機率＝收成實際使用的機率（木屑＋香包＋細雨＋菌絲作物，最多 100%）。
func TestCellarRareTextIncludesBonus(t *testing.T) {
	e := setup(t)
	pid := e.rancher()
	e.setFarm(pid, "level", 10)
	e.cellar(pid)
	e.give(pid, balance.ItemLuckySachet, 1)
	plain := e.cellar(pid)
	e.ok(e.s.UseBoost(e.ctx, pid, balance.ItemLuckySachet))
	v := e.cellar(pid)
	if v.SachetPct == 0 || v.RareBonus() != v.SachetPct+v.DrizzlePct+v.SporePct || v.Beds[0].RareText == plain.Beds[0].RareText {
		t.Fatalf("%+v → %+v", plain.Beds[0], v.Beds[0])
	}
	if got := mushroom.RareChanceText(mushroom.MaxSawdust, 500); !strings.Contains(got, "100") {
		t.Fatal("最多 100%", got)
	}
}
