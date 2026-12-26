package services

// 加成疊滿的檢查（使用者要求，2026-12-25）：所有會縮短時間的加成同時開到最大，時間也不能像 2026-12-23 那樣掉到 1 分鐘左右
// （當時生長加速全部相加超過 100%，48 小時的作物 1 分鐘就成熟）。
//
// 新增活動效果、大鍋菜、學院、增益道具或其他會縮短時間的東西時：
//   1. 新的加成要和其他組「相乘」，或是有上限；不要直接加進沒有上限的總和。
//   2. 在這裡把它加進去。TestStackedBonusesClassified 會列出還沒分類的新效果。

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"farmgm/internal/db/models"
	"farmgm/internal/game/academy"
	"farmgm/internal/game/aid"
	"farmgm/internal/game/autofish"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/events"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/seedlab"
	"farmgm/internal/game/specialshop"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/game/town"
	"farmgm/internal/game/upgrades"

	petrules "farmgm/internal/game/pets"
)

const (
	// 全部開到程式允許的上限時，最多變成原本的幾分之一。生長最快：兩組各 -75% 相乘（16 倍），再乘蚯蚓、化肥、拔草，約 24.6 倍。
	stackedMaxSpeedup = 25
	// 原本 2 小時以上的工作，疊滿後至少要這麼久。
	stackedMin = 4 * time.Minute
)

func checkStacked(t *testing.T, what string, base, got time.Duration) {
	t.Helper()
	if got <= 0 || got*stackedMaxSpeedup < base {
		t.Errorf("%s：原本 %v，加成疊滿只剩 %v，超過 %d 倍", what, base, got, stackedMaxSpeedup)
	}
	if base >= 2*time.Hour && got < stackedMin {
		t.Errorf("%s：原本 %v，加成疊滿只剩 %v（至少要 %v）", what, base, got, stackedMin)
	}
	t.Logf("%s：%v → %v（%.1f 倍）", what, base, got.Round(time.Second), float64(base)/float64(max(got, 1)))
}

func secs(n int) time.Duration { return time.Duration(n) * time.Second }

// maxActive 3 個同時進行、每種效果都開到單一活動上限的限時活動（加總後會碰到合計上限）。
func maxActive() []*events.Event {
	var out []*events.Event
	for i := range 3 {
		out = append(out, &events.Event{ID: int64(100 + i), Enabled: true, SellPricePct: 100,
			GrowReductionPct: balance.EventGrowReductionPctRange.High, CraftCutPct: balance.EventCraftCutPctRange.High,
			StudyCutPct: balance.EventLabTimePctRange.High})
	}
	return out
}

// maxEvent 上面的活動加總後的值；沒有碰到合計上限代表測試沒有真的疊滿。
func maxEvent(t *testing.T, effect string) int {
	t.Helper()
	v := events.BonusOf(maxActive(), effect, nil).Value
	if limit := events.Effects[effect].Cap; v != limit || v == 0 {
		t.Fatalf("%s 沒有疊到上限：%d／%d", effect, v, limit)
	}
	return v
}

func TestStackedBonusesGrowth(t *testing.T) {
	mill, _ := town.Find(town.Windmill)
	g := growBoosts{earthworm: true, settings: balance.DefaultGenetics(), greenhouse: specialshop.GreenhousePct(99), sprinkler: 10,
		active: append(maxActive(), mill.Event(town.MaxLevel))}
	gene := seedlab.GrowthReductionPct(seedlab.GeneMax)
	maxEvent(t, "grow_reduction_pct")
	for _, hours := range []int{1, 2, 4, 8, 12, 24, 48} {
		base := hours * 3600
		n, _ := g.seconds(&models.CropType{ID: 1, GrowSeconds: base}, "none", gene)
		// 澆水後還可以用一次化肥、別人幫忙拔草一次（剩餘時間再各乘一次）
		checkStacked(t, "作物生長", secs(base), time.Duration(float64(secs(n))*balance.FertilizerTimeFactor*aid.WeedTimeFactor))
	}
	// 快速生長突變先扣固定的 2 小時再乘加速（基本 2 小時以下的作物本來就是 1 分鐘，使用者決定）
	for _, hours := range []int{8, 24, 48} {
		n, _ := g.seconds(&models.CropType{ID: 1, GrowSeconds: hours * 3600}, "fast", gene)
		if secs(n) < 10*time.Minute {
			t.Errorf("快速生長的 %d 小時作物疊滿只剩 %v", hours, secs(n))
		}
	}
}

func TestStackedBonusesLab(t *testing.T) {
	perks := academy.Current().Perks(academy.Levels{Plant: academy.MaxLevel, Ranch: academy.MaxLevel, Craft: academy.MaxLevel,
		Fish: academy.MaxLevel, Breed: academy.MaxLevel})
	b := perks.Breed
	if b.TimePct == 0 || town.SeedLabTimePct(town.MaxLevel) == 0 {
		t.Fatal("學院或小鎮的加成是 0，沒有真的疊滿")
	}
	b.TimePct = labTimePct(b.TimePct+town.SeedLabTimePct(town.MaxLevel), maxEvent(t, "lab_time_pct"))
	jobs := map[string]time.Duration{"突變研究": seedlab.MutateDuration(),
		"同品種培育（加藥草）": seedlab.CrossPlan{Mother: "wheat", Father: "wheat", Herb: true}.Duration(),
		"育苗 1 次":     seedlab.CloneDuration(20*60, 1), "育苗 30 次": seedlab.CloneDuration(20*60, 30)}
	for _, h := range seedlab.Hybrids {
		jobs["雜交 "+h.Code] = seedlab.CrossPlan{Mother: h.A, Father: h.B, Herb: true}.Duration()
	}
	for name, d := range jobs {
		checkStacked(t, name, d, b.Time(d))
		if b.Time(d)*5 < d {
			t.Errorf("%s 超過 5 倍：%v → %v", name, d, b.Time(d))
		}
	}
	// 相乘：學院 30%＋小鎮 20% 是 50%，再碰上 25% 的活動是 62%，不是 75%；怎麼疊都不超過 80%
	for _, c := range [][3]int{{50, 25, 62}, {0, 25, 25}, {30, 0, 30}, {80, 50, 80}, {200, 200, 80}, {0, 0, 0}} {
		if got := labTimePct(c[0], c[1]); got != c[2] {
			t.Errorf("labTimePct(%d, %d) = %d，應為 %d", c[0], c[1], got, c[2])
		}
	}
}

func TestStackedBonusesOthers(t *testing.T) {
	event := maxEvent(t, "craft_cut_pct")
	for _, code := range balance.RecipeOrder {
		rc := balance.Recipes[code]
		got := craftCut(upgrades.CraftSeconds(rc.Seconds, 99), stewpot.Current().CraftCutPct, event)
		checkStacked(t, "加工 "+rc.Name, secs(rc.Seconds), secs(got))
	}
	perks := academy.Current().Perks(academy.Levels{Plant: academy.MaxLevel, Ranch: academy.MaxLevel, Craft: academy.MaxLevel,
		Fish: academy.MaxLevel, Breed: academy.MaxLevel})
	for _, a := range balance.InitialAnimals {
		checkStacked(t, "動物 "+a.Name, secs(a.CycleSeconds), secs(perks.CycleSeconds(a.CycleSeconds)))
	}
	level := 99
	dog := petrules.BonusPct(petrules.Dog, &level) * 2 // 寵物零食 ×1.5，這裡抓寬一點
	for _, h := range []int{2, 8, 16} {
		checkStacked(t, "探險", secs(h*3600), secs(petrules.ExploreSeconds(h*3600, dog)))
	}
	for spot, base := range map[int]time.Duration{fishing.SpotCreek: autofish.SpotInterval(fishing.SpotCreek, 0),
		fishing.SpotCoast: autofish.SpotInterval(fishing.SpotCoast, 0), fishing.SpotOffshore: autofish.SpotInterval(fishing.SpotOffshore, 0)} {
		fast := autofish.SpotInterval(spot, autofish.MaxSpeedLevel)
		checkStacked(t, "釣魚機", base, fast)
		if fast < 3*time.Minute {
			t.Errorf("釣魚機在釣點 %d 滿級 %v 一條，太快了", spot, fast)
		}
	}
	if got := withBiteSpeed(fishing.Effects{"bite_speed_pct": 80}, 200)["bite_speed_pct"]; got != 80 {
		t.Errorf("上鉤等待縮短合計 %d%%，上限應該是 80%%", got)
	}
}

// 有新的效果時一定要先分類：會縮短時間的加進上面的檢查，其他的加進這裡的清單。
func TestStackedBonusesClassified(t *testing.T) {
	check := func(what string, have []string, timed, other []string) {
		t.Helper()
		for _, code := range have {
			if !slices.Contains(timed, code) && !slices.Contains(other, code) {
				t.Errorf("%s有新的效果「%s」：先確認它會不會縮短時間。會的話加進 stacked_bonus_test.go 的檢查（要相乘或有上限），再列進清單", what, code)
			}
		}
	}
	check("限時活動", events.EffectOrder, []string{"grow_reduction_pct", "craft_cut_pct", "lab_time_pct"},
		[]string{"sell_price_pct", "quality_bonus_bp", "mutation_bonus_bp", "harvest_bonus_pct", "free_water", "harvest_loss", "fish_luck_bp"})
	check("大鍋菜", stewpot.Effects, []string{stewpot.EffectStew, stewpot.EffectSeafood}, []string{stewpot.EffectGarden, stewpot.EffectForest})
	check("增益道具", balance.BoostOrder, []string{balance.ItemSprinkler},
		[]string{balance.ItemStormGuard, balance.ItemLuckySachet, balance.ItemPetTreat})
	fields := func(v any) (out []string) {
		for _, f := range reflect.VisibleFields(reflect.TypeOf(v)) {
			out = append(out, f.Name)
		}
		return out
	}
	check("農業學院", fields(academy.Perks{}), []string{"CyclePct", "BitePct", "Breed"},
		[]string{"HarvestPct", "OrderPct", "QualityBP", "FindPct", "MutationBP", "SellPct", "Feast", "RanchPct", "ManurePct",
			"RanchMachine", "FeedPct", "TreatPct", "BarnSlots", "CraftPct", "RefundPct", "CraftMachine", "FullRolls", "QueueMax",
			"GlassPerDay", "Lines", "FishBP", "BaitPct", "FragmentBP", "BasketPlus", "TwinPct", "Tide", "Angler", "SlipPct"})
	check("植物育種家", fields(academy.Breeder{}), []string{"TimePct"},
		[]string{"InheritBP", "FeePct", "CrossBP", "CloneBP", "TwoBP", "ThreeBP", "FourBP", "MutateBP", "Slots"})
}
