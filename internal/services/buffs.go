package services

// 增益總表（使用者要求，2026-12-25）：把一座農場目前生效的加成依種類加總，寫出合計與來源，從農業學院頁打開。
// 只讀資料。合計一律呼叫遊戲實際計算用的函式（growBoosts.reductions、eventrules.BonusOf、fishEffects、labBreeder、craftCut…），
// 不在這裡另外算一次，免得總表和實際數值對不上。只看單一格子或單一顆種子的加成（蜂箱、特殊種子的基因）另外註明，不加進合計。
//
// 新增加成時要在這裡補一個來源；TestBuffSummary 會檢查每一行的來源加起來等於合計。

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/academy"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/beehive"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/freshness"
	"farmgm/internal/game/genetics"
	"farmgm/internal/game/mushroom"
	"farmgm/internal/game/pond"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/game/town"
	"farmgm/internal/game/treasure"
	"farmgm/internal/game/upgrades"
	"farmgm/internal/game/weather"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/crops"
	fishrepo "farmgm/internal/repositories/fishing"
	"farmgm/internal/repositories/items"
	"farmgm/internal/repositories/pets"
	"farmgm/internal/repositories/ranch"

	eventrules "farmgm/internal/game/events"
	petrules "farmgm/internal/game/pets"
)

// BuffSource 一項加成的來源。
type BuffSource struct {
	Name, Value string
	Until       *time.Time // 道具、大鍋菜的結束時間（nil = 永久，或跟著天氣、活動結束）
}

// BuffLine 一種加成：Total 是遊戲實際套用的合計。
type BuffLine struct {
	Label, Total string
	Sources      []BuffSource
	Note         string // 適用範圍、上限
}

// BuffGroup 一類加成。
type BuffGroup struct {
	Code, Emoji, Name string
	Lines             []BuffLine
}

// BuffSummary 增益總表；Groups 固定列出所有種類，沒有加成的 Lines 是空的。
type BuffSummary struct{ Groups []BuffGroup }

// buffBoard 組合總表時共用的資料。
type buffBoard struct {
	ctx    context.Context
	t      *db.Tx
	farm   *models.Farm
	perks  academy.Perks
	now    time.Time
	until  map[string]*time.Time // 生效中的限時效果（farm_effects）→ 結束時間
	active []*eventrules.Event
	lines  []BuffLine
}

func (b *buffBoard) s(zh string) string                  { return txt(b.ctx, zh) }
func (b *buffBoard) f(format string, args ...any) string { return txf(b.ctx, format, args...) }
func (b *buffBoard) src(name, value string) BuffSource {
	return BuffSource{Name: b.s(name), Value: value}
}
func (b *buffBoard) add(label, total string, l BuffLine) {
	l.Label, l.Total = label, total
	b.lines = append(b.lines, l)
}
func (b *buffBoard) academy(value string) []BuffSource {
	return []BuffSource{b.src("農業學院", value)}
}
func (b *buffBoard) item(code, value string) BuffSource {
	return BuffSource{b.s(balance.BoostName(code)), value, b.until[code]}
}
func (b *buffBoard) stew(effect, value string) BuffSource {
	d, _ := stewpot.DishByEffect(effect)
	return BuffSource{b.s(d.Name), value, b.until[effect]}
}

// perk 只有農業學院提供的加成：沒有學會時不列出。
func (b *buffBoard) perk(on bool, label, total, note string) {
	if on {
		b.add(b.s(label), total, BuffLine{Sources: b.academy(total), Note: note})
	}
}

// pet 寵物的來源；寵物零食生效時另外註明。
func (b *buffBoard) pet(code, value string) BuffSource {
	name := petrules.Pets[code].Name
	if until := b.until[balance.ItemPetTreat]; until != nil {
		return BuffSource{b.f("%s（寵物零食加強中）", b.s(name)), value, until}
	}
	return b.src(name, value)
}

func plusPct(n int) string { return fmt.Sprintf("+%d%%", n) }
func plusBP(n int) string  { return "+" + bpPctText(n) + "%" }

// minusPct 縮短 n%；負數表示反而變慢。
func minusPct(n int) string {
	if n < 0 {
		return plusPct(-n)
	}
	return fmt.Sprintf("-%d%%", n)
}

// cutText 原本 buffBase 秒的工作剩下 left 秒，縮短了幾 %（最多一位小數）。
func cutText(left int) string {
	return "-" + strconv.FormatFloat(cutPct(left), 'f', -1, 64) + "%"
}

func cutPct(left int) float64 { return numfmt.RoundN(float64(buffBase-left)*100/buffBase, 1) }

// buffBase 用來換算百分比的假想工作秒數（夠大，不會碰到最短時間，也不會因為捨去差太多）。
const buffBase = 1_000_000

// eventName 來源名稱：天氣、群組小鎮、學院用固定的寫法，其他（限時活動、委託與合作訂單增益）用活動名稱。
func (b *buffBoard) eventName(e *eventrules.Event) string {
	switch e.CreatedBy {
	case "weather":
		return b.f("今天%s", b.s(weather.Today(b.now).Name))
	case "academy":
		return b.s("農業學院")
	case "town":
		for _, d := range town.Defs {
			if d.EventID == e.ID {
				return b.f("群組小鎮・%s Lv.%d", b.s(d.Name), e.TownLevel)
			}
		}
	}
	return b.s(e.Name)
}

// events 生效中的活動裡，對 effect 有貢獻的來源（cropID 為 nil：不含只限某種作物的活動）與未套用上限的總和。
func (b *buffBoard) events(list []*eventrules.Event, effect string, cropID *int64, format func(int) string) (out []BuffSource, sum int) {
	for _, e := range list {
		if n := e.EffectValue(effect) - eventrules.Effects[effect].Neutral; n > 0 && eventrules.AppliesToCrop(e, cropID) {
			out = append(out, BuffSource{Name: b.eventName(e), Value: format(n)})
			sum += n
		}
	}
	return out, sum
}

// capNote 碰到合計上限時的說明。
func (b *buffBoard) capNote(sum, limit int, format func(int) string) string {
	if sum <= limit {
		return ""
	}
	return b.f("活動類合計上限 %s，超過的不算", format(limit))
}

// perCrop 種植的一種加成：所有作物共用的一行，加上「只限某種作物」的活動各一行。
func (b *buffBoard) perCrop(effect, label string, line func(cropID *int64) (total string, l BuffLine)) error {
	if total, l := line(nil); len(l.Sources) > 0 {
		b.add(b.s(label), total, l)
	}
	seen := map[int64]bool{}
	for _, e := range b.active {
		if e.CropTypeID == nil || seen[*e.CropTypeID] || e.EffectValue(effect) <= eventrules.Effects[effect].Neutral {
			continue
		}
		seen[*e.CropTypeID] = true
		crop, err := crops.Get(b.ctx, b.t, *e.CropTypeID)
		if err != nil {
			return err
		}
		if crop != nil {
			total, l := line(e.CropTypeID)
			b.add(b.f("%s（只限%s）", b.s(label), cropNameCtx(b.ctx, crop)), total, l)
		}
	}
	return nil
}

// BuffSummary 這座農場目前的增益總表。
func (f *FishingService) BuffSummary(ctx context.Context, playerID int64) (BuffSummary, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (BuffSummary, error) {
		var out BuffSummary
		farm, err := f.farmOf(ctx, t, playerID)
		if err != nil {
			return out, err
		}
		b := &buffBoard{ctx: ctx, t: t, farm: farm, perks: perksOf(farm), now: now, until: map[string]*time.Time{}}
		err = t.Bulk(ctx, func() error { // 同一個設定、活動、效果只查一次
			if err := f.primeBuffs(b); err != nil {
				return err
			}
			for _, g := range []struct {
				code, emoji, name string
				build             func(*buffBoard) error
			}{
				{"plant", "🌾", "種植", f.plantBuffs},
				{"ranch", "🐄", "畜牧", f.ranchBuffs},
				{"craft", "🏭", "加工", f.craftBuffs},
				{"cellar", "🍄", "地下菇房", f.cellarBuffs},
				{"fish", "🎣", "釣魚", f.fishBuffs},
				{"lab", "🧪", "種子實驗室", f.labBuffs},
				{"explore", "⛰️", "山洞探險", f.exploreBuffs},
			} {
				b.lines = nil
				if err := g.build(b); err != nil {
					return err
				}
				out.Groups = append(out.Groups, BuffGroup{Code: g.code, Emoji: g.emoji, Name: b.s(g.name), Lines: b.lines})
			}
			return nil
		})
		return out, err
	})
}

// primeBuffs 一次讀出限時效果與寵物等級，放進 Bulk 快取：之後的 boostActive、petPct 不用逐項查詢。
func (f *FishingService) primeBuffs(b *buffBoard) error {
	effects, err := items.ListEffects(b.ctx, b.t, b.farm.ID)
	if err != nil {
		return err
	}
	for _, e := range effects {
		if !b.now.Before(e.StartedAt) && b.now.Before(e.ExpiresAt) {
			until := e.ExpiresAt
			b.until[e.EffectCode] = &until
		}
	}
	for _, code := range slices.Concat(balance.BoostOrder, stewpot.Effects, []string{balance.EffectEarthworm}) {
		if _, err := db.Memo(b.t, effectKey{b.farm.ID, code}, func() (bool, error) { return b.until[code] != nil, nil }); err != nil {
			return err
		}
	}
	levels, err := pets.Levels(b.ctx, b.t, b.farm.ID)
	if err != nil {
		return err
	}
	for _, code := range petrules.PetOrder {
		if _, err := db.Memo(b.t, petKey{b.farm.ID, code}, func() (*int, error) {
			if lv, ok := levels[code]; ok {
				return &lv, nil
			}
			return nil, nil
		}); err != nil {
			return err
		}
	}
	b.active, err = f.activeEvents(b.ctx, b.t, b.farm)
	return err
}

// ---------- 種植 ----------

func (f *FishingService) plantBuffs(b *buffBoard) error {
	g, err := f.growBoostsOf(b.ctx, b.t, b.farm, b.now)
	if err != nil {
		return err
	}
	mill, _ := town.Find(town.Windmill)
	windmill := slices.DeleteFunc(slices.Clone(b.active), func(e *eventrules.Event) bool { return e.ID != mill.EventID })
	if err := b.perCrop("grow_reduction_pct", "生長時間", func(id *int64) (string, BuffLine) {
		permanent, temp := g.reductions(id, 0)
		var l BuffLine
		if g.greenhouse > 0 {
			l.Sources = append(l.Sources, BuffSource{Name: b.f("溫室 Lv.%d", b.farm.GreenhouseLevel), Value: minusPct(g.greenhouse)})
		}
		town, _ := b.events(windmill, "grow_reduction_pct", id, minusPct)
		rest, _ := b.events(withoutEvent(b.active, mill.EventID), "grow_reduction_pct", id, minusPct)
		l.Sources = append(append(l.Sources, town...), rest...)
		if g.sprinkler > 0 {
			l.Sources = append(l.Sources, b.item(balance.ItemSprinkler, minusPct(g.sprinkler)))
		}
		if g.earthworm {
			l.Sources = append(l.Sources, BuffSource{b.s("蚯蚓"), "×" + strconv.FormatFloat(balance.EarthwormGrowMultiplier, 'g', -1, 64), b.until[balance.EffectEarthworm]})
		}
		l.Note = b.f("永久 -%d%%（最多 -%d%%）、限時 -%d%%（最多 -%d%%），兩組相乘；特殊種子的生長基因也算永久",
			permanent, balance.MaxPermanentGrowPct, temp, balance.EventMaxGrowReductionPct)
		return cutText(genetics.GrowSeconds(buffBase, "none", g.earthworm, g.settings, permanent, temp)), l
	}); err != nil {
		return err
	}
	if err := b.perCrop("harvest_bonus_pct", "收成數量（種下時）", func(id *int64) (string, BuffLine) {
		event := eventrules.BonusOf(b.active, "harvest_bonus_pct", id).Value
		list, sum := b.events(b.active, "harvest_bonus_pct", id, plusPct)
		mine := academyHarvestPct(b.perks, event)
		if b.perks.HarvestPct > 0 {
			list = append(list, b.academy(plusPct(b.perks.HarvestPct))...)
		}
		return plusPct(event + mine), BuffLine{Sources: list, Note: b.capNote(sum+b.perks.HarvestPct, balance.EventMaxHarvestBonusPct, plusPct)}
	}); err != nil {
		return err
	}
	cat, err := f.petPct(b.ctx, b.t, b.farm.ID, petrules.Cat)
	if err != nil {
		return err
	}
	if cat > 0 {
		b.add(b.s("收成數量（收成時）"), plusPct(cat), BuffLine{Sources: []BuffSource{b.pet(petrules.Cat, plusPct(cat))}, Note: b.s("乘在種下時決定的數量上")})
	}
	garden, err := f.stewActiveBuff(b.ctx, b.t, b.farm.ID, stewpot.EffectGarden, b.now)
	if err != nil {
		return err
	}
	if garden > 0 {
		b.add(b.s("每格多收 1 個的機率"), plusPct(garden), BuffLine{Sources: []BuffSource{b.stew(stewpot.EffectGarden, plusPct(garden))}})
	}

	level := genetics.LevelBonusBP(g.settings, b.farm.Level)
	if err := b.perCrop("quality_bonus_bp", "品質機率", func(id *int64) (string, BuffLine) {
		event := eventrules.BonusOf(b.active, "quality_bonus_bp", id).Value
		list, sum := b.events(b.active, "quality_bonus_bp", id, plusBP)
		if level > 0 {
			list = append([]BuffSource{{Name: b.f("農場 Lv.%d", b.farm.Level), Value: plusBP(level)}}, list...)
		}
		return plusBP(min(g.settings.QualityBP["normal"], level+event)), BuffLine{Sources: list, Note: b.capNote(sum, balance.EventMaxQualityBonusBP, plusBP)}
	}); err != nil {
		return err
	}
	hedgehog, err := f.petPct(b.ctx, b.t, b.farm.ID, petrules.Hedgehog)
	if err != nil {
		return err
	}
	if hedgehog > 0 {
		l := BuffLine{Sources: []BuffSource{b.pet(petrules.Hedgehog, plusPct(hedgehog))}}
		if c := freshness.Current(); c.Enabled {
			l.Note = b.f("成熟 %d 分鐘內手動收成另有 %d%% 機率，分開判定", c.WindowMinutes, c.UpgradePct)
		}
		b.add(b.s("收成時品質升一級的機率"), plusPct(hedgehog), l)
	}
	sachet := 0
	if b.until[balance.ItemLuckySachet] != nil {
		sachet = balance.SachetMutationBP
	}
	if err := b.perCrop("mutation_bonus_bp", "突變機率", func(id *int64) (string, BuffLine) {
		event := eventrules.BonusOf(b.active, "mutation_bonus_bp", id).Value
		list, sum := b.events(b.active, "mutation_bonus_bp", id, plusBP)
		if sachet > 0 {
			list = append(list, b.item(balance.ItemLuckySachet, plusBP(sachet)))
		}
		return plusBP(event + sachet), BuffLine{Sources: list, Note: b.capNote(sum, balance.EventMaxMutationBonusBP, plusBP)}
	}); err != nil {
		return err
	}
	hives, err := f.hiveOf(b.ctx, b.t, b.farm)
	if err != nil {
		return err
	}
	for _, h := range hives { // 只有周圍 8 格有，不加進上面的合計
		value := b.f("突變 +%s%%、收成 +%d%%", bpPctText(beehive.MutationBP(h.Level)), beehive.YieldPct(h.Level))
		b.add(b.f("第 %d 格蜂箱的周圍 8 格", h.Plot), value, BuffLine{Sources: []BuffSource{{Name: b.f("蜂箱 Lv.%d", h.Level), Value: value}},
			Note: b.s("只有周圍 8 格有，沒有算進上面的合計")})
	}
	if err := b.perCrop("sell_price_pct", "作物售價", func(id *int64) (string, BuffLine) {
		list, sum := b.events(b.active, "sell_price_pct", id, plusPct)
		return plusPct(eventrules.BonusOf(b.active, "sell_price_pct", id).Value), BuffLine{Sources: list, Note: b.capNote(sum, balance.EventMaxSellBonusPct, plusPct)}
	}); err != nil {
		return err
	}
	b.perk(b.perks.OrderPct > 0, "NPC 訂單的金幣", plusPct(b.perks.OrderPct), "")
	b.perk(b.perks.FindPct > 0, "每格撿到山洞素材的機率", plusPct(b.perks.FindPct), "")
	if err := b.perCrop("free_water", "種下後自動澆水", func(id *int64) (string, BuffLine) {
		list, _ := b.events(b.active, "free_water", id, func(int) string { return b.s("免澆水") })
		return b.s("免澆水"), BuffLine{Sources: list}
	}); err != nil {
		return err
	}
	// 暴風、蟲害：雨衣稻草人只擋暴風
	lose := func(n int) string { return b.f("-%d 個", n) }
	return b.perCrop("harvest_loss", "⚠️ 每格收成損失", func(id *int64) (string, BuffLine) {
		list, _ := b.events(b.active, "harvest_loss", id, lose)
		loss, storm := eventrules.BonusOf(b.active, "harvest_loss", id).Value, weatherLoss(b.active)
		l := BuffLine{Sources: list}
		if storm > 0 {
			l.Note = b.f("守護這格的防守設施每種可以擋下暴風 %d 個", weather.StormDefenseBlock)
			if b.until[balance.ItemStormGuard] != nil {
				loss, l.Note = max(0, loss-storm), ""
				l.Sources = append(l.Sources, b.item(balance.ItemStormGuard, b.s("擋下暴風")))
			}
		}
		if loss == 0 {
			return b.s("沒有損失"), l
		}
		return lose(loss), l
	})
}

// ---------- 畜牧、加工、菇房 ----------

func (f *FishingService) ranchBuffs(b *buffBoard) error {
	p, note := b.perks, ""
	if !p.RanchMachine {
		note = b.s("只有手動收集有，自動牧場機還沒有")
	}
	b.perk(p.CyclePct > 0, "動物生產時間", cutText(p.CycleSeconds(buffBase)), "")
	b.perk(p.RanchPct > 0, "產品多 1 份的機率", plusPct(p.RanchPct), note)
	b.perk(p.ManurePct > 0, "多得 1 個化肥的機率", plusPct(p.ManurePct), note)
	b.perk(p.TreatPct > 0, "多得 1 個寵物零食的機率", plusPct(p.TreatPct), note)
	b.perk(p.FeedPct > 0, "餵食費用", minusPct(p.FeedPct), "")
	b.perk(p.BarnSlots > balance.BarnSlots, "每座畜舍多養", b.f("+%d 隻", p.BarnSlots-balance.BarnSlots), "")
	return nil
}

func (f *FishingService) craftBuffs(b *buffBoard) error {
	list, err := ranch.ListBuildings(b.ctx, b.t, b.farm.ID)
	if err != nil {
		return err
	}
	stew, err := f.stewActiveBuff(b.ctx, b.t, b.farm.ID, stewpot.EffectStew, b.now)
	if err != nil {
		return err
	}
	event, err := f.eventEffect(b.ctx, b.t, "craft_cut_pct", b.now)
	if err != nil {
		return err
	}
	levels := map[string]int{}
	for _, x := range list {
		if x.BuildingCode != "barn" {
			levels[x.BuildingCode] = max(levels[x.BuildingCode], x.Level)
		}
	}
	// 每種設施的等級不同，合計寫成範圍
	var l BuffLine
	low, high := buffBase, 0 // 剩下的秒數
	for _, code := range balance.BuildingOrder {
		lv, built := levels[code]
		if !built {
			continue
		}
		left := craftCut(upgrades.CraftSeconds(buffBase, lv), stew, event.Value)
		low, high = min(low, left), max(high, left)
		if pct := upgrades.BuildingCutPct(lv); pct > 0 {
			l.Sources = append(l.Sources, BuffSource{Name: fmt.Sprintf("%s Lv.%d", b.s(balance.BuildingOf(code).Name), lv), Value: minusPct(pct)})
		}
	}
	if stew > 0 {
		l.Sources = append(l.Sources, b.stew(stewpot.EffectStew, minusPct(stew)))
	}
	events, sum := b.events(b.globals(), "craft_cut_pct", nil, minusPct)
	l.Sources = append(l.Sources, events...)
	if len(levels) > 0 && len(l.Sources) > 0 {
		total := cutText(low)
		if low != high {
			sep := "～"
			if !isZh(b.ctx) {
				sep = " to "
			}
			total = cutText(high) + sep + cutText(low)
		}
		if l.Note = b.capNote(sum, balance.EventMaxCraftCutPct, minusPct); l.Note == "" {
			l.Note = b.s("設施等級、大鍋菜、活動相乘")
		}
		b.add(b.s("加工時間"), total, l)
	}
	p, note := b.perks, ""
	if !p.CraftMachine {
		note = b.s("只有手動領取有，自動加工機還沒有")
	}
	b.perk(p.CraftPct > 0, "成品多 1 份的機率", plusPct(p.CraftPct), note)
	if p.FullRolls > 0 {
		b.perk(true, "滿份訂單多判定「多 1 份」", b.f("+%d 次", p.FullRolls), "")
	}
	b.perk(p.RefundPct > 0, "退回 1 個原料的機率", plusPct(p.RefundPct), note)
	b.perk(p.QueueMax > balance.CraftQueueMax, "每種設施的排隊上限", b.f("+%d 張", p.QueueMax-balance.CraftQueueMax), "")
	b.perk(p.Lines > 1, "每種設施的生產線", b.f("+%d 條", p.Lines-1), "")
	b.perk(p.GlassPerDay > 0, "每天第一次領取送加速沙漏", b.f("+%d 個", p.GlassPerDay), "")
	return nil
}

// globals 限時活動（不含天氣、群組、學院）：加工、研究、釣魚的活動效果只看這些（同 eventEffect）。
func (b *buffBoard) globals() []*eventrules.Event {
	return slices.DeleteFunc(slices.Clone(b.active), func(e *eventrules.Event) bool { return e.ID <= 0 })
}

func (f *FishingService) cellarBuffs(b *buffBoard) error {
	if b.farm.Level < mushroom.Unlock() {
		return nil
	}
	tool, err := cellarTool(b.ctx, b.t, b.farm.ID, false)
	if err != nil {
		return err
	}
	planted, _, err := cellarCrops(b.ctx, b.t, b.farm.ID, toolSettings(tool))
	if err != nil {
		return err
	}
	sachet, drizzle, spore, err := f.cellarRareBonus(b.ctx, b.t, b.farm.ID, planted, b.now)
	if err != nil {
		return err
	}
	rabbit, err := f.petPct(b.ctx, b.t, b.farm.ID, petrules.Rabbit)
	if err != nil {
		return err
	}
	if rabbit > 0 {
		b.add(b.s("每床收成數量"), plusPct(rabbit), BuffLine{Sources: []BuffSource{b.pet(petrules.Rabbit, plusPct(rabbit))}})
	}
	if weather.HasLuck(b.now, weather.LuckDrizzle) {
		n := b.f("+%d 朵", weather.DrizzleExtraYield)
		b.add(b.s("每床多收"), n, BuffLine{Sources: []BuffSource{b.src("連綿細雨", n)}})
	}
	var l BuffLine
	if sachet > 0 {
		l.Sources = append(l.Sources, b.item(balance.ItemLuckySachet, plusPct(sachet)))
	}
	if drizzle > 0 {
		l.Sources = append(l.Sources, b.src("連綿細雨", plusPct(drizzle)))
	}
	if spore > 0 {
		l.Sources = append(l.Sources, b.src("農田上的菌絲作物", plusPct(spore)))
	}
	if len(l.Sources) > 0 {
		l.Note = b.s("木屑的加成另外算")
		b.add(b.s("稀有菇機率"), plusPct(sachet+drizzle+spore), l)
	}
	return nil
}

// ---------- 釣魚 ----------

// rarityText 稀有度加成，例如「稀有 +5%、史詩 +2%、傳說 +0.5%」；沒有加成時是空字串。
func (b *buffBoard) rarityText(fx fishing.Effects) string {
	out := ""
	for _, r := range fishing.Rarities {
		if bp := fx[r+"_bp"]; bp > 0 {
			if out != "" {
				out += b.s("、")
			}
			out += b.s(fishing.RarityNames[r]) + " " + plusBP(bp)
		}
	}
	return out
}

func (f *FishingService) fishBuffs(b *buffBoard) error {
	ctx, t, now := b.ctx, b.t, b.now
	equipped, err := fishrepo.EquippedGear(ctx, t, b.farm.ID)
	if err != nil {
		return err
	}
	bait := equipped["bait"].Gear // 沒有裝魚餌時是空的（Effects 換成在這個釣點的加成，見下）
	tool, err := settingsTool(ctx, t, b.farm.ID, boat.ToolCode, false)
	if err != nil {
		return err
	}
	bst := boat.Parse(toolSettings(tool))
	spot, ship, c := bst.SpotAt(now), bst.ShipLevelNow(now), boat.Current()
	if bait.Effects, err = baitAtSpot(ctx, t, bait, spot); err != nil {
		return err
	}
	sea, tide := boat.IsSea(spot), ""
	if spot == fishing.SpotCoast {
		tide, _ = fishing.TideAt(now)
	}
	next := bst // 用副本試算下一竿的道具，不會扣掉次數
	cast := castItems(&next, spot, b.perks, now)
	big, err := f.tideCovers(ctx, t, b.farm, now)
	if err != nil {
		return err
	}
	if big { // 大漁汛期間不用魚群經過（同拋竿）
		next.KeepSchool(&cast)
	}
	if spot == fishing.SpotLegend && bst.SchoolLeft > 0 && !big { // 傳說海域：抽下一個魚影時才用掉
		cast.School, cast.RareBP, cast.EpicBP = true, cast.RareBP+c.Events.SchoolRareBP, cast.EpicBP+c.Events.SchoolEpicBP
	}
	method := castMethod(bst, ship, bait.Code)
	matched, schoolBite := schoolMatched(bst, method, now) // 🌀 深海的魚群動向
	here := b.f("現在的釣點：%s", b.s(fishing.SpotNames[spot]))

	// 稀有度：和拋竿時同一串計算
	base, err := f.fishEffects(ctx, t, b.farm.ID, now, bait.Effects)
	if err != nil {
		return err
	}
	bird, err := f.petPct(ctx, t, b.farm.ID, petrules.Bird)
	if err != nil {
		return err
	}
	show := func(fx fishing.Effects) string { // 海上的傳說加成改加到史詩
		if sea {
			fx = boat.SeaEffects(fx)
		}
		return b.rarityText(fx)
	}
	var l BuffLine
	add := func(s BuffSource, fx fishing.Effects) {
		if s.Value = show(fx); s.Value != "" {
			l.Sources = append(l.Sources, s)
		}
	}
	add(b.src(bait.Name, ""), bait.Effects)
	add(BuffSource{Name: b.f("今天%s", b.s(weather.Today(now).Name))}, weather.Today(now).FishEffects(nil))
	luck, _ := b.events(b.globals(), "fish_luck_bp", nil, func(n int) string { return show(withEventLuck(nil, n)) })
	l.Sources = append(l.Sources, luck...)
	add(b.pet(petrules.Bird, ""), withBird(nil, bird))
	add(b.src("農業學院", ""), academyFishEffects(nil, b.perks))
	add(b.src("漲潮", ""), risingEffects(nil, tide))
	if cast.Lamp {
		until := bst.LampUntil
		add(BuffSource{Name: b.s("集魚燈"), Until: &until}, fishing.Effects{"epic_bp": c.LampEpicBP, "legendary_bp": c.LampLegendBP})
	}
	if cast.School {
		add(BuffSource{Name: b.f("🐟 魚群經過（剩 %d 竿）", bst.SchoolLeft)}, fishing.Effects{"rare_bp": c.Events.SchoolRareBP, "epic_bp": c.Events.SchoolEpicBP})
	}
	if matched {
		add(b.src("跟對魚群", ""), boat.SchoolEffects(spot, nil, true))
	}
	if len(l.Sources) > 0 {
		l.Note = here
		if sea {
			l.Note += b.s("；海上的傳說魚機率固定，傳說的加成改加到史詩")
		}
		l.Note += b.s("；自動釣魚機只算天氣、活動、小鳥和它自己的魚餌")
		b.add(b.s("稀有度"), show(boat.SchoolEffects(spot, cast.Effects(risingEffects(academyFishEffects(base, b.perks), tide)), matched)), l)
	}

	// 上鉤等待
	stew, err := f.stewActiveBuff(ctx, t, b.farm.ID, stewpot.EffectSeafood, now)
	if err != nil {
		return err
	}
	l = BuffLine{Note: here}
	wait := func(s BuffSource, pct int) {
		if pct != 0 {
			s.Value = minusPct(pct)
			l.Sources = append(l.Sources, s)
		}
	}
	speed := boat.BiteSpeedPct(ship, spot)
	habit := methodBiteSpeed(c.Habits.Method, method, tide)
	wait(b.src(bait.Name, ""), bait.Effects["bite_speed_pct"])
	wait(b.src("農業學院", ""), b.perks.BitePct)
	wait(b.src("漁船", ""), speed)
	wait(b.src(fishing.MethodLabel(method, spot), ""), methodBiteSpeed(c.Habits.Method, method, ""))
	if matched {
		wait(b.src("跟對魚群", ""), schoolBite)
	} else {
		wait(b.src("沒跟對魚群", ""), schoolBite)
	}
	wait(b.src("退潮", ""), habit-methodBiteSpeed(c.Habits.Method, method, ""))
	if cast.Powder {
		wait(BuffSource{Name: b.f("%s（剩 %d 竿）", b.s("誘魚粉"), bst.PowderLeft)}, c.PowderPct)
	}
	if cast.Dolphin {
		wait(BuffSource{Name: b.f("🐬 海豚帶路（剩 %d 竿）", bst.DolphinLeft)}, c.Events.DolphinPct)
	}
	if cast.Jelly {
		wait(BuffSource{Name: b.f("🪼 水母群（剩 %d 竿）", bst.JellyLeft)}, -c.Events.JellyPct)
	}
	if stew > 0 {
		wait(b.stew(stewpot.EffectSeafood, ""), stew)
	}
	if len(l.Sources) > 0 {
		total := castBiteEffects(bait.Effects, b.perks, speed, cast.BitePct, habit+schoolBite, stew)["bite_speed_pct"]
		if total == maxBiteSpeedPct {
			l.Note = b.f("已經到上限 -%d%%，超過的不算", maxBiteSpeedPct)
		}
		b.add(b.s("上鉤等待"), minusPct(total), l)
	}

	// 售價（小溪沒有）：這裡用目前的連竿，下一條釣到時再多算 1 竿
	if spot != fishing.SpotCreek {
		streak, err := castStreak(ctx, t, b.farm.ID, bst, spot, now)
		if err != nil {
			return err
		}
		l = BuffLine{}
		price := func(s BuffSource, pct int) {
			if pct > 0 {
				s.Value = plusPct(pct)
				l.Sources = append(l.Sources, s)
			}
		}
		price(BuffSource{Name: b.f("連竿 %d", streak)}, boat.StreakBonusPct(streak))
		if ship >= boat.LevelColdStore {
			price(b.src("冷藏艙", ""), c.ColdPct)
		}
		if cast.Ice {
			until := bst.IceUntil
			price(BuffSource{Name: b.s("冰鮮箱"), Until: &until}, c.IcePct)
		}
		if cast.Dealer {
			until := bst.DealerUntil
			price(BuffSource{Name: b.s("🧑‍🍳 漁市大盤商"), Until: &until}, c.Events.DealerPct)
		}
		if len(l.Sources) > 0 {
			l.Note = b.f("%s；品相 ⭐⭐ 再 +%d%%、⭐⭐⭐ 再 +%d%%", here, boat.StarPct(2), boat.StarPct(3))
			b.add(b.s("魚的售價"), plusPct(boat.Bonus(ship, spot, streak, 1)+cast.IcePct), l)
		}
	}
	p, manual := b.perks, b.s("只有手動釣魚有")
	b.perk(p.TwinPct > 0, "多得 1 條一樣的魚的機率", plusPct(p.TwinPct), manual)
	if cast.Trident {
		b.add(b.s("三叉鉤多 1 條的機率"), plusPct(c.TridentPct), BuffLine{Sources: []BuffSource{{Name: b.f("%s（剩 %d 竿）", b.s("三叉鉤"), bst.TridentLeft), Value: plusPct(c.TridentPct)}}})
	}
	b.perk(p.Angler, "脫鉤機率", fmt.Sprintf("%d%%", p.SlipPct), manual)
	if cast.Master { // 已經是釣魚大師時不會用到（castItems）
		b.add(b.s("脫鉤機率"), fmt.Sprintf("%d%%", c.MasterSlipPct), BuffLine{Note: manual, Sources: []BuffSource{
			{Name: b.f("%s（剩 %d 竿）", b.s("釣魚師傅支援"), bst.MasterLeft), Value: fmt.Sprintf("%d%%", c.MasterSlipPct)}}})
	}
	b.perk(p.BaitPct > 0, "不消耗魚餌的機率", plusPct(p.BaitPct), manual)
	b.perk(p.FragmentBP > 0, "釣到藏寶圖碎片的機率", plusBP(p.FragmentBP), manual)
	b.perk(p.BasketPlus > 0, "魚簍容量", fmt.Sprintf("+%d", p.BasketPlus), "")

	// 魚塘：等級加成 × 今天的天氣
	if tool, err = settingsTool(ctx, t, b.farm.ID, pond.ToolCode, false); err != nil {
		return err
	}
	if st := pond.Parse(toolSettings(tool)); st.Built() {
		grow, sky := pond.GrowBonusPct(st.Effective()), pond.WeatherPct(now)-100
		l = BuffLine{}
		if grow > 0 {
			l.Sources = append(l.Sources, BuffSource{Name: b.f("魚塘 Lv.%d", st.Level), Value: plusPct(grow)})
		}
		if sky != 0 {
			l.Sources = append(l.Sources, BuffSource{Name: b.f("今天%s", b.s(weather.Today(now).Name)), Value: fmt.Sprintf("%+d%%", sky)})
		}
		if len(l.Sources) > 0 {
			b.add(b.s("魚塘的成長速度"), fmt.Sprintf("%+d%%", (100+grow)*(100+sky)/100-100), l)
		}
	}
	return nil
}

// ---------- 種子實驗室、探險 ----------

func (f *FishingService) labBuffs(b *buffBoard) error {
	total, townLab, err := f.labBreeder(b.ctx, b.t, b.farm) // 學院＋群組小鎮＋限時活動
	if err != nil {
		return err
	}
	mine := b.perks.Breed
	lab := eventrules.Event{}
	for _, e := range b.active {
		if d, _ := town.Find(town.SeedLab); e.ID == d.EventID {
			lab = *e
		}
	}
	line := func(label, sum string, academyN, townN int, format func(int) string, extra []BuffSource, note string) {
		var l BuffLine
		if academyN > 0 {
			l.Sources = b.academy(format(academyN))
		}
		if townN > 0 {
			l.Sources = append(l.Sources, BuffSource{Name: b.f("群組小鎮・%s Lv.%d", b.s("種子實驗室"), townLab), Value: format(townN)})
		}
		if l.Sources = append(l.Sources, extra...); len(l.Sources) > 0 {
			l.Note = note
			b.add(b.s(label), sum, l)
		}
	}
	study, _ := b.events(b.globals(), "lab_time_pct", nil, minusPct)
	note := ""
	if len(study) > 0 {
		note = b.s("學院與小鎮相加後，再和活動相乘")
	}
	line("研究時間", minusPct(total.TimePct), mine.TimePct, lab.LabTimePct, minusPct, study, note)
	line("育苗費", minusPct(total.FeePct), mine.FeePct, 0, minusPct, nil, "")
	line("不同品種雜交的成功率", plusBP(total.CrossBP), mine.CrossBP, lab.LabCrossBP, plusBP, nil, "")
	line("育苗得到 2 顆以上的機率", plusBP(total.CloneBP+total.TwoBP), mine.CloneBP, lab.LabCloneBP, plusBP, nil, "")
	line("育苗得到 3 顆以上的機率", plusBP(total.CloneBP+total.ThreeBP), mine.CloneBP, lab.LabThreeBP, plusBP, nil, "")
	line("育苗得到 4 顆的機率", plusBP(total.FourBP), 0, lab.LabFourBP, plusBP, nil, "")
	line("突變研究的成功率", plusBP(total.MutateBP), mine.MutateBP, 0, plusBP, nil, b.s("育苗複製突變的機率也有"))
	line("收成取回特殊種子的機率", plusBP(total.InheritBP), mine.InheritBP, 0, plusBP, nil, "")
	b.perk(total.Slots > 0, "研究槽", b.f("+%d 個", total.Slots), "")
	return nil
}

func (f *FishingService) exploreBuffs(b *buffBoard) error {
	dog, err := f.petPct(b.ctx, b.t, b.farm.ID, petrules.Dog)
	if err != nil {
		return err
	}
	if dog > 0 {
		total := cutText(petrules.ExploreSeconds(buffBase, dog))
		b.add(b.s("探險時間"), total, BuffLine{Sources: []BuffSource{b.pet(petrules.Dog, minusPct(dog))},
			Note: b.f("最多 -%d%%，古代遺跡除外", petrules.DogExploreMaxPct)})
	}
	rolls, err := f.stewActiveBuff(b.ctx, b.t, b.farm.ID, stewpot.EffectForest, b.now)
	if err != nil {
		return err
	}
	if rolls > 0 {
		n := b.f("+%d 份", rolls)
		b.add(b.s("每趟多帶回的獎勵"), n, BuffLine{Sources: []BuffSource{b.stew(stewpot.EffectForest, n)}})
	}
	if weather.HasLuck(b.now, weather.LuckRainbow) {
		n := fmt.Sprintf("×%d", treasure.RainbowMult)
		b.add(b.s("藏寶圖碎片掉率"), n, BuffLine{Sources: []BuffSource{b.src("彩虹日", n)}, Note: b.s("探險、釣魚、偷菜、NPC 訂單都算")})
	}
	return nil
}
