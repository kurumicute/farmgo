package bot

// 增益總表頁（2026-12-25）：從學院頁打開，預設只看合計，選一類再看來源。

import (
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/pets"
	"farmgm/internal/game/pond"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/game/town"
	"farmgm/internal/game/weather"
	"farmgm/internal/services"
)

func TestBuffsPage(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID

	// 新玩家：沒有加成的種類寫在最後一行，不放進選單
	p.goPage("academy")
	p.click("增益總表")
	contains(t, p.Text, "增益總表", "還沒有加成")
	if s := p.selectMenu("選擇要看的種類"); s == nil || len(s.Options) > 3 {
		t.Fatalf("%+v", s)
	}

	// 所有來源都打開
	e.exec(`UPDATE farms SET level = 20, greenhouse_level = 3, academy_plant = 30, academy_ranch = 30, academy_craft = 30,
		academy_fish = 30, academy_breed = 30 WHERE player_id = $1`, pid)
	for _, code := range pets.PetOrder {
		e.exec("INSERT INTO farm_pets (farm_id, pet_code, level, bought_at) SELECT id, $2, 4, now() FROM farms WHERE player_id = $1", pid, code)
	}
	now := e.clock.Now()
	for _, code := range append([]string{balance.EffectEarthworm, stewpot.EffectSeafood}, balance.BoostOrder...) {
		e.exec("INSERT INTO farm_effects (farm_id, effect_code, multiplier, started_at, expires_at) SELECT id, $2, 1, $3, $4 FROM farms WHERE player_id = $1",
			pid, code, now, now.Add(8*time.Hour))
	}
	for _, d := range town.Defs {
		e.exec("INSERT INTO town_buildings (group_id, code, level, active_until) SELECT home_group_id, $2, 3, '2099-01-01' FROM farms WHERE player_id = $1", pid, d.Code)
	}
	for i, code := range []string{"mill", "bakery", "jam_workshop", "dairy"} {
		e.exec("INSERT INTO farm_buildings (farm_id, building_code, slot, level, built_at) SELECT id, $2, 1, $3, now() FROM farms WHERE player_id = $1", pid, code, min(3, i+1))
	}
	soon := now.Add(20 * time.Minute)
	for code, settings := range map[string]map[string]any{
		boat.ToolCode: {"level": 5, "spot": fishing.SpotCoast, "powder_left": 3, "lamp_until": soon, "ice_until": soon, "trident_left": 2,
			"dolphin_left": 2, "jelly_left": 2, "school_left": 2, "dealer_until": soon},
		pond.ToolCode: {"level": 3},
	} {
		e.exec("INSERT INTO farm_tools (farm_id, tool_code, enabled, acquired_at, settings) SELECT id, $2, true, now(), $3 FROM farms WHERE player_id = $1", pid, code, settings)
	}
	weather.Fixed = weather.Rainy
	t.Cleanup(func() { weather.Fixed = weather.Cloudy })

	p.goPage("buffs")
	contains(t, p.Text, "生長時間", "作物售價", "+12%", "加工時間", "稀有度", "研究時間", "探險時間")
	notContains(t, p.Text, "還沒有加成", "群組小鎮") // 來源要選了種類才顯示
	p.choose("選擇要看的種類", "plant")
	contains(t, p.Text, "溫室 Lv.3", "群組小鎮・市集 Lv.3 +7%", "農業學院 +5%", "幸運香包", "兩組相乘")
	notContains(t, p.Text, "加工時間")
	p.choose("選擇要看的種類", "all")
	contains(t, p.Text, "加工時間")
	p.click("回學院")
	contains(t, p.Text, "農業學院")
	if !slices.Contains(p.labels(), "增益總表") {
		t.Fatal(p.labels())
	}

	// 全部開滿時，中英文的每一頁都放得下、英文不留中文
	for _, lang := range []string{i18n.Default, "en"} {
		v := must[services.BuffSummary](t)(e.admin.BuffSummary(i18n.WithLang(e.ctx, lang), pid))
		for _, g := range append([]services.BuffGroup{{Code: "all"}}, v.Groups...) {
			q := offlinePanel(lang)
			q.buffGroup = g.Code
			embed, err := q.buildBuffs(e.ctx, v)
			if err != nil {
				t.Fatal(err)
			}
			checkEnglish(t, lang, g.Code, strings.ReplaceAll(pageText(t, q, embed), "阿明", ""))
			n := len([]rune(embed.Description))
			t.Log(lang, g.Code, n, "字")
			if n > 3_800 {
				t.Errorf("%s／%s：%d 個字，快放不下了", lang, g.Code, n)
			}
			if g.Code == "all" || g.Code == "plant" {
				t.Log(embed.Description)
			}
		}
	}
}
