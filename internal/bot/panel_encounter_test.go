package bot

// 🎲 遭遇（2026-12-28）：結算畫面的選項按鈕、選完留在同一個畫面、和「再釣一次」分開、每個釣點都放得下。

import (
	"context"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/services"
)

// rows 每一列的按鈕文字。
func buttonRows(p *Panel) map[int][]string {
	out := map[int][]string{}
	for _, it := range p.View.Items() {
		if b, ok := it.(*ui.Button); ok {
			out[b.Row] = append(out[b.Row], b.Label)
		}
	}
	return out
}

func TestEncounterScreens(t *testing.T) {
	now := time.Now()
	fish := &services.FishView{ID: 7, Name: "天空鯨", Emoji: "🐟", Rarity: "rare", RarityName: "稀有", RarityEmoji: "🔵", WeightText: "3 kg", Price: 900}
	base := services.FishingView{ID: 1, Status: "landed", Phase: "ended", Ended: true, Spot: fishing.SpotCoast, Fish: fish, Rarity: "rare", BasketCapacity: 100}
	abyss, legend := base, base
	abyss.Spot, abyss.Aim = fishing.SpotAbyss, abyssAim(now, fishing.MethodLure)
	legend.Spot, legend.Aim, legend.Crew = fishing.SpotLegend, legendAim(), legendCrew(now)
	for _, lang := range []string{i18n.Default, "en"} {
		for name, view := range map[string]services.FishingView{"海岸": base, "深海": abyss, "傳說海域": legend} {
			for _, code := range boat.EncounterOrder {
				v, f := view, *fish
				f.Name = i18n.Text(lang, f.Name)
				v.Fish = &f
				choices := boat.Encounter{Code: code, Seed: 5}.Choices()
				v.Encounter = &services.EncounterView{Session: 1, Label: i18n.Text(lang, boat.EncounterLabel(code)),
					Text: i18n.Text(lang, boat.EncounterText(code)), Choices: choices}
				p := offlinePanel(lang)
				e, err := p.buildFishGame(context.Background(), v)
				if err != nil {
					t.Fatal(name, code, err)
				}
				p.placeBackButtons()
				text := pageText(t, p, e)
				checkEnglish(t, lang, name+code, text)
				rows := buttonRows(p)
				at := -1
				for row, labels := range rows {
					if len(labels) > ui.MaxRowItems || row > 4 {
						t.Fatal(name, code, "放不下", rows)
					}
					if strings.Join(labels, "|") == i18nJoin(lang, choices) {
						at = row
					}
				}
				if at < 2 { // 選項自己一列，不和「再釣一次」、釣法按鈕擠在一起
					t.Fatal(name, code, rows)
				}
				if lang == i18n.Default && code == boat.EnFog {
					t.Log(name, rows)
				}
			}
		}
	}
}

func i18nJoin(lang string, choices []boat.EncounterChoice) string {
	var out []string
	for _, c := range choices {
		out = append(out, i18n.Text(lang, c.Name))
	}
	return strings.Join(out, "|")
}

// 挑戰中的提示：等上鉤、拉扯都看得到；沒釣到時說賭金沒了。
func TestDareScreens(t *testing.T) {
	now := time.Now()
	last := "魚逃走了"
	for _, lang := range []string{i18n.Default, "en"} {
		for want, v := range map[string]services.FishingView{
			"挑戰中": {ID: 1, Status: "casting", Phase: "waiting", Spot: fishing.SpotCoast, Dare: 1500, BiteAt: now.Add(time.Minute), ReactDeadline: now.Add(2 * time.Minute)},
			"張力別超過 80%": {ID: 1, Status: "fighting", Phase: "fighting", Spot: fishing.SpotCoast, Rarity: "rare", Tension: 40, MaxTension: 100, Need: 4, PullsLeft: 4,
				EscapeDistance: 100, Distance: 30, IntentText: fishing.IntentText["calm"], Dare: 1500},
			"老漁夫收下賭金": {ID: 1, Status: "escaped", StatusName: "魚逃走了", Phase: "ended", Ended: true, Spot: fishing.SpotCoast, Rarity: "rare", LastText: &last, Dare: 1500},
		} {
			p := offlinePanel(lang)
			e, err := p.buildFishGame(context.Background(), v)
			if err != nil {
				t.Fatal(want, err)
			}
			text := pageText(t, p, e)
			if lang == i18n.Default {
				contains(t, text, want)
			} else if v.Status != "escaped" { // 結算的標題由服務層翻譯
				checkEnglish(t, lang, want, text)
			}
		}
	}
}

// 真的釣一條、選一個做法：留在結算畫面，選項消失、結果出現；重複按舊按鈕沒有作用。
func TestEncounterAnswerFlow(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "玩家")
	p.readyToFish()
	v := e.landByService(p.panel.playerID)
	e.exec(`UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{encounter}', jsonb_build_object('code', 'octopus', 'answer', 'paper', 'session', $1::bigint))::json
		WHERE tool_code = $2`, v.ID, boat.ToolCode)
	p.goPage("fish_game")
	contains(t, p.Text, "🎲 **🐙 章魚猜拳**", "縮成一團")
	p.click("出布")
	contains(t, p.Text, "你贏了！牠吐出", "釣到了")
	if strings.Contains(buttonLabels(p.panel), "出石頭") || !strings.Contains(buttonLabels(p.panel), "再釣一次") {
		t.Fatal(buttonLabels(p.panel))
	}
}
