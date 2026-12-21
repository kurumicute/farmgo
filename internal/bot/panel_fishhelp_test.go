package bot

// ❓ 釣魚說明（2026-12-21 釣魚深化：面板精簡）：從釣魚中心、拉扯畫面都能打開；每個主題都要有英文。

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"farmgm/i18n"
	"farmgm/internal/services"
)

func TestFishHelpPage(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "玩家")
	p.readyToFish()
	p.goPage("fishing")
	for _, gone := range []string{"出現機率", "基礎成功率", "你的紀錄"} { // 搬到「❓ 說明 → 📊 我的紀錄」
		if strings.Contains(p.Text, gone) {
			t.Fatalf("釣魚中心還有 %q", gone)
		}
	}
	p.click("說明")
	contains(t, p.Text, "❓ 釣魚說明", "📊 我的紀錄", "出現機率", "基礎成功率", "釣魚 0 次")
	p.choose("看其他主題", "2")
	contains(t, p.Text, "🎣 拉扯", "連續收線")
	p.click("回釣魚中心")
	contains(t, p.Text, "🎣 釣魚中心")
	// 拉扯中打開說明：可以直接回到釣竿旁
	p.click("開始釣魚")
	v := e.fishState(p.panel.playerID)
	e.clock.Set(v.BiteAt)
	p.goPage("fish_game")
	p.click("拉竿")
	p.click("說明")
	p.click("回到釣竿旁")
	contains(t, p.Text, "正在與魚搏鬥")
}

func TestFishHelpTranslated(t *testing.T) {
	for _, lang := range []string{i18n.Default, "en"} {
		ctx := i18n.WithLang(context.Background(), lang)
		for topic := range fishHelpTopics {
			p := offlinePanel(lang)
			p.fishHelpTopic = strconv.Itoa(topic)
			em, err := p.buildFishHelp(ctx, services.FishingOverview{Active: true, BaseSuccessPct: 88, Chances: map[string]float64{"common": 60}})
			if err != nil {
				t.Fatal(err)
			}
			checkEnglish(t, lang, fishHelpTopics[topic], pageText(t, p, em))
		}
	}
}
