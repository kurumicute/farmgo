package services

// 增益總表（2026-12-25）：每一行的合計要和遊戲實際套用的一樣，來源加起來要等於合計。

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/beehive"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/pond"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/game/town"
	"farmgm/internal/game/weather"

	petrules "farmgm/internal/game/pets"
)

var buffNumber = regexp.MustCompile(`[+-]?\d+(\.\d+)?`)

// buffNumbers 文字裡的所有數字。
func buffNumbers(t *testing.T, text string) []float64 {
	t.Helper()
	var out []float64
	for _, m := range buffNumber.FindAllString(text, -1) {
		n, err := strconv.ParseFloat(m, 64)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

func buffLines(v BuffSummary) map[string]BuffLine {
	out := map[string]BuffLine{}
	for _, g := range v.Groups {
		for _, l := range g.Lines {
			out[g.Code+"/"+l.Label] = l
		}
	}
	return out
}

func buffDump(v BuffSummary) string {
	var sb strings.Builder
	for _, g := range v.Groups {
		fmt.Fprintf(&sb, "%s %s\n", g.Emoji, g.Name)
		for _, l := range g.Lines {
			fmt.Fprintf(&sb, "  %s %s", l.Label, l.Total)
			for _, s := range l.Sources {
				fmt.Fprintf(&sb, "｜%s %s", s.Name, s.Value)
			}
			fmt.Fprintf(&sb, "（%s）\n", l.Note)
		}
	}
	return sb.String()
}

// buffed 每一種來源都打開的農場（大鍋菜一次只能有一種，由 dish 指定）。
func (e *env) buffed(dish string) int64 {
	e.t.Helper()
	pid := e.scholar()
	e.academyAt(pid, 30, 30, 30, 30)
	e.exec("UPDATE farms SET academy_breed = 30, greenhouse_level = 3")
	must[FishingOverview](e.t)(e.f.FishingOverview(e.ctx, pid)) // 給新手釣具
	for _, code := range petrules.PetOrder {
		e.exec("INSERT INTO farm_pets (farm_id, pet_code, level, bought_at) SELECT id, $1, 4, now() FROM farms", code)
	}
	for _, code := range append([]string{balance.EffectEarthworm, dish}, balance.BoostOrder...) {
		e.exec("INSERT INTO farm_effects (farm_id, effect_code, multiplier, started_at, expires_at) SELECT id, $1, 1, $2, $3 FROM farms",
			code, e.clock.Now(), e.clock.Now().Add(8*time.Hour))
	}
	for _, d := range town.Defs {
		e.exec("INSERT INTO town_buildings (group_id, code, level, active_until) SELECT home_group_id, $1, 3, '2099-01-01' FROM farms", d.Code)
	}
	for i, code := range []string{"mill", "bakery"} {
		e.exec("INSERT INTO farm_buildings (farm_id, building_code, slot, level, built_at) SELECT id, $1, 1, $2, now() FROM farms", code, i+1)
	}
	tool := func(code string, settings map[string]any) {
		e.exec("DELETE FROM farm_tools WHERE tool_code = $1", code)
		e.exec("INSERT INTO farm_tools (farm_id, tool_code, enabled, acquired_at, settings) SELECT id, $1, true, now(), $2 FROM farms", code, settings)
	}
	soon := e.clock.Now().Add(20 * time.Minute)
	tool(boat.ToolCode, map[string]any{"level": 5, "spot": fishing.SpotCoast, "powder_left": 3, "lamp_until": soon, "ice_until": soon,
		"trident_left": 2, "dolphin_left": 2, "school_left": 2, "dealer_until": soon})
	tool(pond.ToolCode, map[string]any{"level": 3})
	tool(beehive.ToolCode, map[string]any{"plot": 10, "level": 2})
	// 兩個活動同時開，加上一個只限南瓜的
	for i, extra := range [][]any{nil, nil, {"crop_code", "pumpkin"}} {
		must[map[string]any](e.t)(e.a.CreateEvent(e.ctx, "root", e.onceEvent(fmt.Sprintf("活動%d", i+1), append([]any{
			"sell_price_pct", 120, "grow_reduction_pct", 15, "quality_bonus_bp", 300, "mutation_bonus_bp", 200, "harvest_bonus_pct", 20,
			"craft_cut_pct", 10, "lab_time_pct", 10, "fish_luck_bp", 90}, extra...)...)))
	}
	return pid
}

func TestBuffSummary(t *testing.T) {
	e := setup(t)
	pid := e.buffed(stewpot.EffectGarden)
	weather.Fixed = weather.Rainy // 雨天：灑水器、自動澆水、釣魚稀有度都有
	v := must[BuffSummary](t)(e.f.BuffSummary(e.ctx, pid))
	t.Log("\n" + buffDump(v))
	lines := buffLines(v)
	line := func(key string) BuffLine {
		t.Helper()
		l, ok := lines[key]
		if !ok {
			t.Fatalf("沒有「%s」", key)
		}
		return l
	}

	// 來源加起來等於合計（相乘、有上限的另外檢查）
	for _, key := range []string{"plant/收成數量（種下時）", "plant/收成數量（種下時）（只限南瓜）", "plant/品質機率", "plant/突變機率", "plant/作物售價",
		"plant/作物售價（只限南瓜）", "cellar/稀有菇機率", "fish/稀有度", "fish/魚的售價", "lab/不同品種雜交的成功率", "lab/育苗得到 2 顆以上的機率",
		"lab/育苗得到 3 顆以上的機率", "lab/育苗得到 4 顆的機率"} {
		l := line(key)
		left := map[string]float64{}
		add := func(text string, sign float64) {
			for _, part := range strings.Split(text, "、") { // 稀有度一行有好幾種，依名稱分開加
				name, _, _ := strings.Cut(part, "+")
				left[name] += sign * buffNumbers(t, part)[0]
			}
		}
		add(l.Total, 1)
		for _, s := range l.Sources {
			add(s.Value, -1)
		}
		for name, n := range left {
			if math.Abs(n) > 0.02 { // 活動的史詩、傳說加成會捨去小數
				t.Errorf("%s：合計 %s 和來源 %+v 的「%s」差 %v", key, l.Total, l.Sources, name, n)
			}
		}
	}

	// 生長時間：和種植選單實際算出來的一樣（南瓜多一個只限南瓜的活動）
	times := must[map[string]int](t)(e.s.GrowTimes(e.ctx, pid))
	for key, crop := range map[string]string{"plant/生長時間": "watermelon", "plant/生長時間（只限南瓜）": "pumpkin"} {
		base := e.scalar("SELECT grow_seconds FROM crop_types WHERE code = $1", crop)
		want := 100 - float64(times[crop])*100/float64(base)
		if got := -buffNumbers(t, line(key).Total)[0]; math.Abs(got-want) > 0.1+100/float64(base) { // 秒數捨去小數
			t.Errorf("%s：總表 -%.1f%%，實際 -%.1f%%", key, got, want)
		}
	}
	// 售價：真的賣一次（單價捨去小數）
	price := e.scalar("SELECT sell_price FROM crop_types WHERE code = 'watermelon'")
	e.give(pid, "watermelon", 1)
	got := e.ok(e.s.SellCrop(e.ctx, pid, "watermelon", 1, "normal", "none")).GoldDelta
	if want := price * (100 + int(buffNumbers(t, line("plant/作物售價").Total)[0])) / 100; math.Abs(float64(got-want)) > 1 {
		t.Errorf("賣西瓜拿到 %d，照總表算是 %d", got, want)
	}
	// 加工：磨坊、麵包坊等級不同，寫成範圍
	recipes := map[string]RecipeView{}
	for _, r := range must[[]RecipeView](t)(e.r.Recipes(e.ctx, &pid)) {
		recipes[r.Code] = r
	}
	cuts := buffNumbers(t, strings.ReplaceAll(line("craft/加工時間").Total, "～", " "))
	for i, code := range []string{"flour", "bread"} {
		want := 100 - float64(recipes[code].Seconds)*100/float64(balance.Recipes[code].Seconds)
		if len(cuts) != 2 || math.Abs(-cuts[i]-want) > 0.5 {
			t.Errorf("%s 縮短 %.1f%%，總表寫 %v", code, want, cuts)
		}
	}
	// 只看單一格子的蜂箱不加進合計，但要列出來
	if l := line("plant/第 10 格蜂箱的周圍 8 格"); !strings.Contains(l.Total, "突變") {
		t.Errorf("%+v", l)
	}
	if l := line("fish/上鉤等待"); buffNumbers(t, l.Total)[0] < -80 || len(l.Sources) < 4 {
		t.Errorf("%+v", l)
	}
	// 限時的來源寫出結束時間
	for _, s := range line("plant/突變機率").Sources {
		if s.Name == "幸運香包" && s.Until == nil {
			t.Error("幸運香包沒有結束時間")
		}
	}

	// 其他大鍋菜、暴風天
	for effect, key := range map[string]string{stewpot.EffectForest: "explore/每趟多帶回的獎勵", stewpot.EffectStew: "craft/加工時間", stewpot.EffectSeafood: "fish/上鉤等待"} {
		e.exec("UPDATE farm_effects SET effect_code = $1 WHERE effect_code LIKE 'pot_%'", effect)
		d, _ := stewpot.DishByEffect(effect)
		if s := fmt.Sprint(buffLines(must[BuffSummary](t)(e.f.BuffSummary(e.ctx, pid)))[key]); !strings.Contains(s, d.Name) {
			t.Errorf("%s 沒有寫%s：%s", key, d.Name, s)
		}
	}
	weather.Fixed = weather.Storm
	loss := func() BuffLine {
		return buffLines(must[BuffSummary](t)(e.f.BuffSummary(e.ctx, pid)))["plant/⚠️ 每格收成損失"]
	}
	if l := loss(); l.Total != "沒有損失" || len(l.Sources) != 2 {
		t.Errorf("雨衣稻草人擋下暴風：%+v", l)
	}
	e.exec("DELETE FROM farm_effects WHERE effect_code = $1", balance.ItemStormGuard)
	if l := loss(); l.Total != "-1 個" {
		t.Errorf("%+v", l)
	}

	// 英文版不留中文（活動名稱是管理員取的，不翻譯）
	e.exec("UPDATE game_events SET name = 'Event'")
	for _, w := range []string{weather.Rainy, weather.Storm} {
		weather.Fixed = w
		text := buffDump(must[BuffSummary](t)(e.f.BuffSummary(i18n.WithLang(e.ctx, "en"), pid)))
		text = strings.NewReplacer("（", "", "）", "", "｜", "").Replace(text)
		if m := regexp.MustCompile(`[\x{3000}-\x{9fff}\x{ff00}-\x{ffef}]+`).FindAllString(text, -1); m != nil || strings.Contains(text, "%!") {
			t.Errorf("英文版還有中文 %q\n%s", m, text)
		}
	}
}

// 新玩家：什麼都沒有時每一類都在，只列出真的有的。
func TestBuffSummaryNewFarm(t *testing.T) {
	e := setup(t)
	v := must[BuffSummary](t)(e.f.BuffSummary(e.ctx, e.player()))
	if len(v.Groups) != 7 {
		t.Fatalf("%+v", v)
	}
	for _, g := range v.Groups {
		if g.Name == "" || len(g.Lines) > 1 {
			t.Errorf("%+v", g)
		}
	}
	t.Log("\n" + buffDump(v))
}
