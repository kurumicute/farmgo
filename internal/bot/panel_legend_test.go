package bot

// 🌠 傳說海域與深海釣法選擇的面板（2026-12-28）：拋竿前、引魚、換層、絕招、出航頁、圖鑑；繁中與英文都能顯示。

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/services"
)

// shots 測試畫面：一般與傳說海域的隊伍資訊。
func legendCrew(now time.Time) *services.CrewView {
	ends := now.Add(20 * time.Minute)
	return &services.CrewView{Spot: fishing.SpotLegend, EndsAt: &ends, Hold: 8, Capacity: 200, Ship: boat.LevelLegend,
		Members: []services.CrewMember{{Name: "Ming", Captain: true, State: services.CrewIdle}}}
}

func legendAim() *services.AimView {
	a := &services.AimView{Spot: fishing.SpotLegend, Rarity: "legendary", Size: fishing.ShadowSizes["legendary"],
		Clue: fishing.ShadowClue("sky_whale", "top"), Resonance: 3, Combo: 5}
	for _, m := range fishing.Methods {
		a.Choices = append(a.Choices, services.AimChoice{Method: m, Label: fishing.MethodLabel(m, fishing.SpotLegend)})
	}
	return a
}

func abyssAim(now time.Time, school string) *services.AimView {
	a := &services.AimView{Spot: fishing.SpotAbyss, School: fishing.SchoolText[school], SchoolUntil: now.Add(3 * time.Minute)}
	for _, m := range fishing.Methods {
		a.Choices = append(a.Choices, services.AimChoice{Method: m, Label: fishing.MethodLabel(m, fishing.SpotAbyss)})
	}
	return a
}

// 按鈕的文字（不含 emoji）。
func buttonLabels(p *Panel) string {
	var out []string
	for _, b := range p.View.Buttons() {
		out = append(out, b.Label)
	}
	return strings.Join(out, "|")
}

func TestLegendFishScreens(t *testing.T) {
	now := time.Now()
	last := "👍 有效！牠更想咬了。"
	price := 90_000
	fish := &services.FishView{ID: 7, Name: "天空鯨", Emoji: "🐋", Rarity: "legendary", RarityName: "傳說", RarityEmoji: "🟡", WeightText: "300 kg", Price: price}
	base := services.FishingView{ID: 1, Status: "fighting", Phase: "fighting", Spot: fishing.SpotLegend, Rarity: "legendary", Method: fishing.MethodFloat,
		Tension: 40, MaxTension: 160, Need: 14, Progress: 4, PullsLeft: 10, EscapeDistance: 100, Distance: 30, IntentText: fishing.IntentText["calm"], Crew: legendCrew(now)}
	tease := base
	tease.Phase, tease.Tease, tease.TeaseDone, tease.TeaseGood, tease.TeaseText, tease.LastText = services.PhaseTease, 3, 1, 1, fishing.TeaseCues[6], &last
	shift := base
	shift.Shift, shift.Dodge, shift.DodgeText, shift.SkillsLeft = true, services.PhaseShift, fishing.ShiftCues[fishing.ShiftRise][0], 2
	skill := base
	skill.SkillsLeft, skill.SkillReady = 2, true
	landed := services.FishingView{ID: 1, Status: "landed", Phase: "ended", Ended: true, Spot: fishing.SpotLegend, Fish: fish, Rarity: "legendary", Crew: legendCrew(now), Aim: legendAim()}
	lost := landed
	lost.Status, lost.StatusName, lost.Fish = "escaped", "魚逃走了", nil
	soloAbyss := landed
	soloAbyss.Spot, soloAbyss.Crew, soloAbyss.Aim, soloAbyss.Tourist = fishing.SpotAbyss, nil, abyssAim(now, fishing.MethodLure), 1234
	soloAbyss.BasketCapacity = 100
	tests := []struct {
		name string
		view services.FishingView
		want []string // 內文
		have []string // 按鈕
		not  []string
	}{
		{"拋竿前", services.FishingView{Phase: services.PhaseAim, Spot: fishing.SpotLegend, Aim: legendAim(), Crew: legendCrew(now)},
			[]string{"🌠 傳說海域", "🔮 共鳴 ●●●○○", "👁️ 魚影 🟡 **巨大**：船邊多了一座島的影子", "選錯只會釣到普通魚"},
			[]string{"浮釣", "底釣", "路亞", "魚艙", "航海船商", "回釣魚中心", "說明"}, []string{"再釣一次", "開始釣魚"}},
		{"深海拋竿前", services.FishingView{Phase: services.PhaseAim, Spot: fishing.SpotAbyss, Aim: abyssAim(now, fishing.MethodBottom)},
			[]string{"🌀 深海", "🧭 魚群動向：**沉在海底**", "跟對"}, []string{"懸浮釣", "底釣", "路亞", "我的魚簍"}, []string{"再釣一次"}},
		{"引魚", tease, []string{"把魚引過來", "引魚 **2 / 3**　❤️🤍🤍", "有效！", "💬 **牠轉過身，好像要走了**"},
			[]string{"抖浮標", "穩住", "順浪漂", "收竿放棄", "說明"}, []string{"收線", "提竿"}},
		{"換層", shift, []string{"🌀 牠換地方了！**線越來越鬆", "✨ 順浪：張力回到最低"}, []string{"提竿", "沉竿", "抽竿", "順浪 ×2"}, []string{"收線", "左壓", "等待"}},
		{"絕招", skill, []string{"✨ 順浪：張力回到最低", "魚很平靜"}, []string{"收線", "順浪 ×2", "收竿放棄"}, []string{"提竿"}},
		{"釣到", landed, []string{"天空鯨", "👁️ 魚影 🟡"}, []string{"浮釣", "底釣", "路亞", "分享到頻道", "魚艙"}, []string{"再釣一次", "放進魚塘"}},
		{"跑掉", lost, []string{"魚逃走了", "👁️ 魚影 🟡"}, []string{"浮釣", "底釣", "路亞", "說明"}, []string{"再釣一次"}},
		{"深海釣到", soloAbyss, []string{"🧭 魚群動向：**正在追獵物**"}, []string{"懸浮釣", "放進魚塘", "賣給觀光客"}, []string{"再釣一次"}},
	}
	for _, lang := range []string{i18n.Default, "en"} {
		for _, tt := range tests {
			p := offlinePanel(lang)
			e, err := p.buildFishGame(context.Background(), tt.view)
			if err != nil {
				t.Fatal(tt.name, err)
			}
			text := pageText(t, p, e)
			checkEnglish(t, lang, tt.name, text)
			if lang != i18n.Default {
				continue
			}
			contains(t, text, tt.want...)
			labels := buttonLabels(p)
			for _, w := range tt.have {
				if !strings.Contains(labels, w) {
					t.Errorf("%s：少了按鈕 %s（%s）", tt.name, w, labels)
				}
			}
			for _, w := range tt.not {
				if strings.Contains(labels, w) {
					t.Errorf("%s：不該有按鈕 %s（%s）", tt.name, w, labels)
				}
			}
		}
	}
	// 魚影、魚群動向是最後一行，貼近按鈕
	p := offlinePanel(i18n.Default)
	e, _ := p.buildFishGame(context.Background(), landed)
	if lines := strings.Split(e.Description, "\n"); !strings.Contains(lines[len(lines)-1], "👁️ 魚影") {
		t.Fatal("魚影要放在最後一行", e.Description)
	}
	// 深海的魚群換地方時自動更新
	p = offlinePanel(i18n.Default)
	if _, err := p.buildFishGame(context.Background(), soloAbyss); err != nil || p.fishDue == nil || !p.fishDue.at.Equal(soloAbyss.Aim.SchoolUntil) || p.fishEnded == nil {
		t.Fatal("深海要在換地方的時間自動更新", p.fishDue, err)
	}
	// 選錯釣法不顯示絕招；絕招不能用時停用
	p = offlinePanel(i18n.Default)
	if _, err := p.buildFishGame(context.Background(), base); err != nil || strings.Contains(buttonLabels(p), "順浪") {
		t.Fatal("沒有絕招時不顯示", buttonLabels(p), err)
	}
	p = offlinePanel(i18n.Default)
	_, _ = p.buildFishGame(context.Background(), shift)
	for _, b := range p.View.Buttons() {
		if strings.HasPrefix(b.Label, "順浪") && !b.Disabled {
			t.Fatal("換層時不能用絕招")
		}
	}
}

// 新增的文字都有英文：30 種線索、引魚反應、換層描述、各種訊息與稱號。
func TestLegendTextTranslated(t *testing.T) {
	var texts []string
	for _, m := range []map[string]string{fishing.ShadowClues, fishing.ShadowSizes, fishing.SkillNames, fishing.SkillHints, fishing.SkillResult,
		fishing.ShiftNames, fishing.SchoolText, fishing.MethodHints} {
		for _, s := range m {
			texts = append(texts, s)
		}
	}
	for _, layer := range []string{"top", "mid", "bottom"} {
		texts = append(texts, fishing.ShadowClue("", layer), fishing.MethodLabel(fishing.HomeMethod(layer), fishing.SpotAbyss))
	}
	for _, cues := range fishing.ShiftCues {
		texts = append(texts, cues...)
	}
	texts = append(texts, fishing.TeaseCues...)
	for _, names := range fishing.TeaseNames {
		for _, s := range names {
			texts = append(texts, s)
		}
	}
	for _, f := range fishing.InitialFish {
		if f.Spot == fishing.SpotLegend {
			texts = append(texts, f.Name, f.Desc)
		}
	}
	texts = append(texts, "🌠 今天已經去過傳說海域了（每天 1 次，台灣時間 00:00 重置），還是可以去外海、深海。", "🌠 傳說海域的魚習慣不了魚塘，只能賣掉。",
		"🌟 裝上幸運浮標：魚影變大了，現在是史詩！", "🎯 選對了！魚影靠過來了", "💨 選錯釣法，魚影跑掉了，只有小魚上鉤", "🎯 咬得很深！不會脫鉤，品相 +1 ⭐",
		"🔮 共鳴滿 5 格：下一個魚影至少是史詩！", "🎖️ 🎈 浮釣 熟練度 100 次！到「🏆 成就」領稱號",
		"出航到🌠 傳說海域要漁船 🌠 星海方舟（目前：🌀 深海探測）。", "⚠️ 沒跟上魚的位置，魚線被猛扯了一下！",
		boat.ItemLabel(boat.ItemTicketLegend), boat.Label(boat.LevelLegend))
	// 執行時先翻樣板再代入（txf）
	texts = append(texts, i18n.Sprintf("en", "%s 撿到 1 個（%d / %d，今天還能撿 %d 個）", i18n.Text("en", "🌠 星海龍骨"), 12, 25, 1))
	for _, s := range texts {
		p := offlinePanel("en")
		checkEnglish(t, "en", s, pageText(t, p, &ui.Embed{Description: s}))
	}
}

// 圖鑑：沒釣過只有線索；釣到過寫出釣法。30 種全部釣到，英文也放得下一頁（Discord 4,000 字）。
func TestLegendCodexPage(t *testing.T) {
	var all, some services.FishCodex
	var last string
	for i, f := range fishing.InitialFish {
		if f.Spot != fishing.SpotLegend {
			continue
		}
		best := f.MaxWeightG
		x := services.FishCodexEntry{FishTypeView: services.FishTypeView{Code: f.Code, Name: f.Name, Emoji: f.Emoji, Rarity: f.Rarity, Spot: f.Spot,
			Layer: f.Layer, Temper: f.Temper, MinPrice: f.MinPrice, MaxPrice: f.MaxPrice}}
		some.Entries = append(some.Entries, x)
		x.Caught, x.Count, x.BestWeight = true, 100+i, &best
		all.Entries = append(all.Entries, x)
		if f.Rarity == "legendary" {
			last = f.Name
		}
	}
	if len(all.Entries) != 30 {
		t.Fatal(len(all.Entries))
	}
	for _, lang := range []string{i18n.Default, "en"} {
		for name, d := range map[string]services.FishCodex{"全部釣到": all, "都沒釣過": some} {
			p := offlinePanel(lang)
			p.codexSpot = fishing.SpotLegend
			e, err := p.buildFishCodex(context.Background(), d)
			if err != nil {
				t.Fatal(err)
			}
			checkEnglish(t, lang, "圖鑑 "+name, pageText(t, p, e))
			if n := len([]rune(e.Description)); n >= 3_990 {
				t.Errorf("%s %s：太長會被截斷（%d 字）", lang, name, n)
			}
			if got := strings.Contains(e.Description, i18n.Text(lang, last)); got != (name == "全部釣到") {
				t.Errorf("%s %s：%s 有沒有顯示 = %v", lang, name, last, got)
			}
			if !strings.Contains(e.Description, "👁️ "+i18n.Text(lang, fishing.ShadowClues["leviathan"])) {
				t.Errorf("%s %s：少了線索", lang, name)
			}
			if lang == i18n.Default && strings.Contains(e.Description, "🎣 路亞｜") != (name == "全部釣到") {
				t.Errorf("%s：沒釣過的不能寫出釣法", name)
			}
		}
	}
}

// 出航頁：傳說海域的出航費、出航券、今天去過沒有；開團、選釣法拋竿、回到釣魚中心都接得起來。
func TestLegendSailFlow(t *testing.T) {
	e := setup(t)
	a := e.sailorOf(alice, "阿明")
	level := 16
	must[services.FarmValues](t)(e.admin.SetFarmValues(e.ctx, "test", a.panel.playerID, nil, &level))
	a.goPage("sail")
	contains(t, a.Text, "傳說海域 30,000", "🌠 傳說海域：今天還沒去", "不到 40 個")
	if !a.button("組隊・傳說海域").Disabled {
		t.Fatal("沒有星海方舟和出航券不能開船")
	}
	e.setInventory(a.panel.playerID, boat.ItemTicketLegend, 1)
	a.goPage("sail")
	contains(t, a.Text, "傳說海域 **1**")
	if !a.button("組隊・傳說海域").Disabled {
		t.Fatal("還沒有鐵板假餌不能開船")
	}
	a.buyGear("lure_jig", 5)
	a.goPage("sail")
	a.click("組隊・傳說海域")
	contains(t, a.Text, "🌠 傳說海域（1/4 人）", "每人出航費 30,000", "會用掉 1 張🎫 出航券（傳說海域）")
	card := a.panel.partyCard(must[services.SailView](t)(a.panel.svc().SailPage(e.ctx, a.panel.playerID)).Room)
	contains(t, card.Embed.Description, "1/4 人", "農場 Lv.13 以上", "🪝 鐵板假餌和 🦑 深海誘餌", "每人每天 1 次")
	a.click("出發")
	contains(t, a.Text, "👁️ 魚影", "🔮 共鳴 ○○○○○", "看線索選釣法")
	a.goPage("sail")
	a.click("開始釣魚")
	contains(t, a.Text, "看線索選釣法")
	a.goPage("fishing")
	contains(t, a.Text, "👁️ 魚影")
	if labels := buttonLabels(a.panel); strings.Contains(labels, "開始釣魚") {
		t.Fatal("傳說海域不顯示「開始釣魚」", labels)
	}
	a.click("路亞")
	contains(t, a.Text, "你已經拋出魚竿", "鐵板假餌", "路亞沒有試探")
	v := e.fishState(a.panel.playerID)
	e.clock.Set(v.BiteAt)
	a.goPage("fish_game")
	a.click("拉竿")
	switch v = e.fishState(a.panel.playerID); v.Phase { // 看魚影是不是正在追獵物
	case services.PhaseTease:
		contains(t, a.Text, "把魚引過來")
		a.click("停住")
		contains(t, a.Text, "引魚 **2 / ")
	case "fighting":
		contains(t, a.Text, "選錯釣法")
	default:
		t.Fatal(v.Phase, a.Text)
	}
	a.click("收竿放棄")
	contains(t, a.Text, "下一個魚影一定是普通魚")
	a.click("確定放棄")
	contains(t, a.Text, fmt.Sprintf("👁️ 魚影 ⚪ **%s**", fishing.ShadowSizes["common"]))
	a.click("底釣")
	contains(t, a.Text, "你已經拋出魚竿", "深海誘餌")
	// 說明直接打開這個主題
	a.goPage("fish_help")
	a.choose("看其他主題", legendTopic)
	contains(t, a.Text, "🌠 深海與傳說海域", "魚群每 5 分鐘換地方", "最多 4 人")
}
