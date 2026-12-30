package bot

// 🎲 遭遇（2026-12-28；規則在 game/boat/encounters.go）：釣到魚的結算畫面偶爾出現一個小事件，玩家選一個做法。
// 按鈕放在最下面，「再釣一次」的位置不變：連續釣魚時不會誤按到選項。沒選就按「再釣一次」會先提醒一次（pages_fishnext.go，2026-12-30）。

import (
	"context"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/boat"
	"farmgm/internal/services"
)

// encounterText 遭遇的說明，或剛選完的結果；沒有時是空字串。
func (p *Panel) encounterText(v services.FishingView) string {
	en := v.Encounter
	if v.EncounterText != "" {
		text := "\n🎲 **" + v.EncounterText + "**"
		if en != nil && en.Hint != "" { // 🗿 石門：開了一道，還可以繼續選
			text += "\n💡 " + en.Hint
		}
		return text
	}
	if en == nil {
		return ""
	}
	text := "\n### 🎲 " + en.Label + "\n" + en.Text
	if en.Hint != "" {
		text += "\n💡 " + en.Hint
	}
	return text + "\n" + p.s("👇 先選一個做法")
}

// encounterButtons 遭遇的選項。選完留在結算畫面，只換掉遭遇那幾行和會變的數字。
func (p *Panel) encounterButtons(v services.FishingView, row int) {
	if v.Encounter == nil {
		return
	}
	session := v.Encounter.Session
	for _, c := range v.Encounter.Choices {
		p.button(p.s(c.Name), func(ctx context.Context, it ui.Interaction) error {
			p.fishCall(ctx, it, "answer_encounter", func(ctx context.Context) (services.FishingView, error) {
				got, err := p.svc().AnswerEncounter(ctx, p.playerID, session, c.Code)
				if err != nil {
					return got, err
				}
				next := v // 連竿、撿到的材料等說明只有釣到那一刻才有，沿用原本的畫面
				next.Encounter, next.EncounterText = got.Encounter, got.EncounterText
				if got.Fish != nil { // 🪞 星光之鏡會改魚價
					next.Fish = got.Fish
				}
				next.BaitLeft, next.Aim, next.Quests = got.BaitLeft, got.Aim, got.Quests
				next.Effects, next.Usable = got.Effects, got.Usable
				return next, nil
			})
			return nil
		}, btn{emoji: c.Emoji, style: ui.Primary, row: row})
	}
}

// dareLine 🧓 接受了老漁夫的挑戰：等上鉤、拉扯時提醒目標。
func (p *Panel) dareLine(v services.FishingView) string {
	if v.Dare <= 0 {
		return ""
	}
	return "\n" + p.f("🧓 挑戰中：釣出 ⭐⭐⭐ 得 %s 金幣（別按錯、張力別超過 %d%%）", money(v.Dare), boat.Current().Star3Tense)
}
