package bot

// 結算畫面的下一步（2026-12-30）：特殊事件醒目、略過要按兩次、直接用船上道具、海岸的釣法按鈕、我開放的花粉。

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/services"
)

// coastFisher 有 Lv.1 漁船、停在海岸的玩家。
func (e *botEnv) coastFisher() *player {
	e.t.Helper()
	p := e.fisher(alice, "玩家")
	p.readyToFish()
	e.setLevel(p.panel.playerID, 12)
	e.setGold(p.panel.playerID, 500_000)
	e.exec(`INSERT INTO farm_tools (farm_id, tool_code, enabled, acquired_at, settings) SELECT id, $2, true, now(), $3 FROM farms WHERE player_id = $1
		ON CONFLICT (farm_id, tool_code) DO UPDATE SET settings = excluded.settings`, p.panel.playerID, boat.ToolCode, map[string]any{"level": 1, "spot": fishing.SpotCoast})
	return p
}

func TestCoastHubAndItems(t *testing.T) {
	e := setup(t)
	p := e.coastFisher()
	pid := p.panel.playerID
	e.setInventory(pid, boat.ItemPowder, 3)
	p.goPage("fishing")
	contains(t, p.Text, "🧭 魚群動向", "跟對釣法 🔵 +5% 🟣 +3%")
	if labels := p.labels(); !slices.Contains(labels, "浮釣") || !slices.Contains(labels, "底釣") || !slices.Contains(labels, "路亞") || slices.Contains(labels, "開始釣魚") {
		t.Fatal(labels)
	}
	// 直接用道具，留在釣魚中心
	p.choose("使用道具、更換裝備", useItemPrefix+boat.ItemPowder)
	contains(t, p.Text, "✅", "🍤 剩")
	if p.panel.Page != "fishing" {
		t.Fatal(p.panel.Page)
	}
	// 沒有假餌：說明去哪裡買
	p.click("路亞")
	contains(t, p.Text, "路亞要用假餌")
	p.goPage("fishing")
	p.click("底釣")
	contains(t, p.Text, "你已經拋出魚竿")
	p.click("收竿放棄")
	p.click("確定放棄")
	contains(t, p.Text, "🧭 魚群動向", "你收起魚竿", "🍤 剩")
	if slices.Contains(p.labels(), "再釣一次") {
		t.Fatal(p.labels())
	}
	// 結算畫面也能用；結果和道具狀態一起更新，還是同一條魚的畫面
	left := e.scalar("SELECT (settings->>'powder_left')::int8 FROM farm_tools WHERE tool_code = $1", boat.ToolCode).(int64)
	p.choose("使用道具", useItemPrefix+boat.ItemPowder)
	contains(t, p.Text, "你收起魚竿", "✅")
	if now := e.scalar("SELECT (settings->>'powder_left')::int8 FROM farm_tools WHERE tool_code = $1", boat.ToolCode).(int64); now <= left {
		t.Fatal(left, now)
	}
	if o := p.options("使用道具"); len(o) != 1 || !strings.Contains(p.selectMenu("使用道具").Options[0].Label, "剩 1") {
		t.Fatal(o)
	}
	// 回小溪：換回「開始釣魚」和釣點選單
	p.goPage("fishing")
	p.click("去小溪")
	p.button("開始釣魚")
	if len(p.options("切換釣點")) == 0 {
		t.Fatal(p.labels())
	}
}

// 有遭遇時：標題換成特殊事件；第一次按釣法按鈕只提醒、不拋竿，第二次才拋竿。
func TestSkipEventNeedsSecondClick(t *testing.T) {
	e := setup(t)
	p := e.coastFisher()
	v := e.landByService(p.panel.playerID)
	e.exec(`UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{encounter}', jsonb_build_object('code', 'octopus', 'answer', 'paper', 'session', $1::bigint))::json
		WHERE tool_code = $2`, v.ID, boat.ToolCode)
	p.goPage("fish_game")
	contains(t, p.Text, "❗ 特殊事件：🐙 章魚猜拳", "### 🎲 🐙 章魚猜拳", "釣到了", "先選一個做法")
	if strings.LastIndex(p.Text, "🧭 魚群動向") > strings.LastIndex(p.Text, "章魚猜拳") {
		t.Fatal("有事件要選時，事件要貼近按鈕", p.Text)
	}
	if b := p.button("底釣"); b.Style != ui.Secondary {
		t.Fatal("還沒選時拋竿按鈕是灰色", b.Style)
	}
	p.click("底釣")
	contains(t, p.Text, "有特殊事件還沒選", "釣到了", "章魚猜拳")
	if s := e.fishState(p.panel.playerID); s.ID != v.ID || p.button("底釣").Style != ui.Success {
		t.Fatal("第一次按不能拋竿", s.ID, v.ID)
	}
	p.button("出布")
	p.click("底釣")
	contains(t, p.Text, "你已經拋出魚竿")
	if s := e.fishState(p.panel.playerID); s.ID == v.ID {
		t.Fatal("第二次要拋竿")
	}
}

// 觀光客也算要選的事件；直接生效的隨機事件只放大文字，不擋拋竿。中英文與手機版都放得下。
func TestEventScreens(t *testing.T) {
	now := time.Now()
	ended := now
	fish := &services.FishView{ID: 7, Name: "天空鯨", Emoji: "🐟", Rarity: "rare", RarityName: "稀有", RarityEmoji: "🔵", WeightText: "3 kg", Price: 900}
	for _, lang := range []string{i18n.Default, "en"} {
		for _, phone := range []bool{false, true} {
			aim := abyssAim(now, fishing.MethodFloat)
			aim.Spot = fishing.SpotCoast
			f := *fish
			f.Name, f.RarityName = i18n.Text(lang, f.Name), i18n.Text(lang, f.RarityName)
			items := []services.BoatItemView{{Code: boat.ItemPowder, Label: boat.ItemLabel(boat.ItemPowder), Have: 3, Usable: true}}
			base := services.FishingView{ID: 1, Status: "landed", Phase: "ended", Ended: true, EndedAt: &ended, Spot: fishing.SpotCoast, Fish: &f, Rarity: "rare",
				BasketCapacity: 100, Aim: aim, Usable: items, Effects: services.BoatItemsState{PowderLeft: 5}}
			tourist, direct := base, base
			tourist.Event, tourist.Tourist = i18n.Text(lang, boat.EventLabel(boat.EvTourist)), 1_350
			direct.Event = i18n.Text(lang, boat.EventLabel(boat.EvChest))
			for name, v := range map[string]services.FishingView{"平常": base, "觀光客": tourist, "寶箱": direct} {
				p := offlinePanel(lang)
				p.cmds.PhoneButtons = phone
				e, err := p.buildFishGame(context.Background(), v)
				if err != nil {
					t.Fatal(err)
				}
				text := pageText(t, p, e)
				checkEnglish(t, lang, name, text)
				p.placeBackButtons()
				p.fitRows()
				if rows := p.View.Rows(); len(rows) > ui.MaxRows {
					t.Errorf("%s 手機 %v：%d 列", name, phone, len(rows))
				}
				pending := name == "觀光客"
				if got := e.Color == EventOrange; got != pending {
					t.Error(name, "顏色", got)
				}
				if lang != i18n.Default {
					continue
				}
				if got := strings.Contains(e.Title, "❗ 特殊事件"); got != pending {
					t.Error(name, e.Title)
				}
				if got := strings.Contains(e.Description, "### ⚡ 特殊事件"); got != (name != "平常") {
					t.Error(name, e.Description)
				}
				if got := strings.Contains(text, "使用 誘魚粉（剩 3）"); got == pending {
					t.Error(name, "道具選單", got)
				}
				if p.fishDue == nil {
					t.Error(name, "魚群換地方時要自動更新")
				}
			}
		}
	}
	// 結算很久以後才換地方：不再自動更新
	p := offlinePanel(i18n.Default)
	old := now.Add(-time.Hour)
	if p.aimDue(abyssAim(now, fishing.MethodFloat), &old); p.fishDue != nil {
		t.Fatal("放太久的畫面不用一直更新")
	}
}

// 我開放的花粉：列出開放中的種子，選了就關閉；沒有空的研究槽也進得去。
func TestMyPollenPage(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.setLevel(pid, 5)
	e.setGold(pid, 100_000)
	p.goPage("lab")
	p.click("建造實驗室")
	p.click("確認建造")
	e.setInventory(pid, "seed_wheat", 3)
	if _, err := e.admin.IdentifySeeds(e.ctx, pid, "wheat", 3); err != nil {
		t.Fatal(err)
	}
	p.goPage("lab")
	p.click("借花粉")
	p.click("我開放的花粉（0）")
	contains(t, p.Text, "目前沒有開放任何種子", "開放中（0／")
	lab := must[services.SeedLabView](t)(e.admin.SeedLab(e.ctx, pid))
	for i, fee := range []int{0, 30} {
		if _, err := e.admin.SetPollen(e.ctx, pid, lab.Seeds[i].ID, true, fee); err != nil {
			t.Fatal(err)
		}
	}
	p.goPage("lab_seeds")
	p.click("我開放的花粉（2）")
	contains(t, p.Text, "開放中（2／", "免費", "謝禮 30")
	opts := p.options("選擇要關閉的種子")
	if len(opts) != 2 {
		t.Fatal(opts)
	}
	p.choose("選擇要關閉的種子", opts[0])
	contains(t, p.Text, "開放中（1／")
	if n := e.scalar("SELECT count(*) FROM lab_seeds WHERE pollen_open").(int64); n != 1 || p.panel.Page != "lab_pollen_mine" {
		t.Fatal(n, p.panel.Page)
	}
	data := must[services.SeedLabView](t)(e.admin.SeedLab(i18n.WithLang(e.ctx, "en"), pid))
	en := offlinePanel("en")
	em, err := en.buildMyPollen(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	checkEnglish(t, "en", "我開放的花粉", pageText(t, en, em))
}
