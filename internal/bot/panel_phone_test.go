package bot

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/services"
)

// richPlayer 高等級、東西很齊全的玩家：各頁的按鈕最多。
func (e *botEnv) richPlayer() *player {
	e.t.Helper()
	p := e.makePlayer(alice, guildA, "玩家")
	pid, level, gold := p.panel.playerID, 45, 80_000_000
	if _, err := e.admin.SetFarmValues(e.ctx, "test", pid, &gold, &level); err != nil {
		e.t.Fatal(err)
	}
	for range 28 {
		if _, err := e.admin.UpgradeFarm(e.ctx, pid); err != nil {
			break
		}
	}
	ok := func(_ services.ActionResult, err error) {
		e.t.Helper()
		if err != nil {
			e.t.Fatal(err)
		}
	}
	for _, b := range []string{"barn", "mill", "bakery", "jam_workshop", "dairy"} {
		ok(e.admin.Build(e.ctx, pid, b))
	}
	for _, it := range []string{"auto_waterer", "auto_planter", "auto_seller", "auto_fisher", "thief_glove", "rare_shovel"} {
		ok(e.admin.Buy(e.ctx, pid, it, 1))
	}
	for _, pet := range []string{"cat", "dog", "rabbit", "bird", "hedgehog"} {
		ok(e.admin.BuyPet(e.ctx, pid, pet))
	}
	ok(e.admin.BuyAnimals(e.ctx, pid, "chicken", 2))
	ok(e.admin.BuildSeedLab(e.ctx, pid))
	ok(e.admin.BuildPond(e.ctx, pid))
	for _, c := range []string{"seed_wheat", "seed_carrot", "seed_tomato", "wheat", "carrot", "wood", "stone", "resin", "herb", "crystal",
		"earthworm", "fertilizer", "fake_coin"} {
		e.setInventory(pid, c, 25)
	}
	ok(e.admin.IdentifySeeds(e.ctx, pid, "carrot", 4))
	ok(e.admin.IdentifySeeds(e.ctx, pid, "wheat", 4))
	return p
}

// enabledItems 畫面上能按的東西：按鈕的 emoji，加上收合選單（layout.go）的選項 emoji。文字可能換成短標籤，所以比對 emoji。
func enabledItems(p *Panel) []string {
	var out []string
	for _, b := range p.View.Buttons() {
		if !b.Disabled {
			out = append(out, b.Emoji)
		}
	}
	for _, s := range p.View.Selects() {
		if p.foldHolder != "" && s.Placeholder == p.foldHolder {
			for _, o := range s.Options {
				out = append(out, o.Emoji)
			}
		}
	}
	slices.Sort(out)
	return out
}

// 每一頁在窄螢幕上：每列的估計寬度放得下、不超過 5 列，而且沒有任何能按的按鈕不見。
func TestPhoneButtonsFitEveryPage(t *testing.T) {
	e := setup(t)
	p := e.richPlayer()
	var pages []string
	for name := range p.panel.pages {
		if name != "welcome" && name != "fish_game" {
			pages = append(pages, name)
		}
	}
	slices.Sort(pages)
	for _, page := range pages {
		e.cmds.PhoneButtons = false
		p.goPage(page)
		wide := enabledItems(p.panel)
		e.cmds.PhoneButtons = true
		p.goPage(page)
		phone := enabledItems(p.panel)
		if !slices.Equal(wide, phone) {
			t.Errorf("%s 能按的按鈕不一樣：\n原本 %v\n手機 %v", page, wide, phone)
		}
		rows := p.panel.View.Rows()
		if len(rows) > ui.MaxRows {
			t.Errorf("%s 有 %d 列", page, len(rows))
		}
		for _, row := range rows {
			if isSelectRow(row) {
				if len(row) != 1 {
					t.Errorf("%s 選單要獨佔一列", page)
				}
				continue
			}
			width := 0
			var labels []string
			for _, it := range row {
				b := it.(*ui.Button)
				width += buttonWidth(b)
				labels = append(labels, b.Emoji+b.Label)
			}
			if len(row) > 1 && width > phoneRow+40 {
				t.Errorf("%s 這一列太寬（%d）：%v", page, width, labels)
			}
		}
	}
}

// 釣魚中心：次要頁面收進「更多」選單，選了會換頁；「開始釣魚」保留完整文字。電腦版（總覽完整版）維持原本的按鈕。
func TestPhoneFoldMenuOpensPages(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	e.cmds.PhoneButtons = true
	p.goPage("fishing")
	contains(t, p.Text, "🎲 總品質機率：⚪", "🔵", "🟣", "🟡")
	if first := p.panel.View.Rows()[0]; first[0].(*ui.Button).Label != "開始釣魚" || len(first) > 3 {
		t.Fatal(p.labels())
	}
	menu := p.selectMenu("更多：漁船")
	if menu == nil {
		t.Fatal(p.labels())
	}
	i := slices.IndexFunc(menu.Options, func(o ui.SelectOption) bool { return o.Label == "魚類圖鑑" })
	if i < 0 {
		t.Fatal(menu.Options)
	}
	p.choose("更多：漁船", menu.Options[i].Value)
	if p.panel.Page != "fish_codex" {
		t.Fatal(p.panel.Page)
	}
	e.cmds.setMainFull(p.panel.ownerID, true)
	p.goPage("fishing")
	if p.selectMenu("更多：漁船") != nil || !slices.Contains(p.labels(), "魚類圖鑑") {
		t.Fatal("完整版（電腦）不收合", p.labels())
	}
}

// 擴建要按兩次：第一次從選單選，確認按鈕（紅色）留在畫面上。
func TestPhoneConfirmStaysVisible(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	level, gold, pid := 45, 1_000_000, p.panel.playerID
	if _, err := e.admin.SetFarmValues(e.ctx, "test", pid, &gold, &level); err != nil {
		t.Fatal(err)
	}
	if _, err := e.admin.BuildSeedLab(e.ctx, pid); err != nil { // 有特殊種子時多兩列選單，按鈕才會放不下
		t.Fatal(err)
	}
	for _, c := range []string{"wheat", "carrot"} {
		e.setInventory(pid, "seed_"+c, 5)
		if _, err := e.admin.IdentifySeeds(e.ctx, pid, c, 2); err != nil {
			t.Fatal(err)
		}
	}
	e.cmds.PhoneButtons = true
	p.goPage("plots")
	menu := p.selectMenu("更多：實驗室")
	if menu == nil {
		t.Fatal(p.labels())
	}
	i := slices.IndexFunc(menu.Options, func(o ui.SelectOption) bool { return strings.HasPrefix(o.Label, "擴建") })
	if i < 0 {
		t.Fatal(menu.Options)
	}
	p.choose("更多：實驗室", menu.Options[i].Value)
	p.click("確認擴建")
	contains(t, p.Text, "農田（5 格）")
}

func testButtons(labels ...string) []ui.Item {
	var out []ui.Item
	for _, l := range labels {
		out = append(out, &ui.Button{Label: l, OnClick: func(context.Context, ui.Interaction) error { return nil }})
	}
	return out
}

// 排列規則：各列自己拆 → 相鄰的按鈕列接起來 → 選單放上面、按鈕放下面 → 放不下回傳 nil。
func TestArrangeRows(t *testing.T) {
	sel := func() []ui.Item { return []ui.Item{&ui.Select{}} }
	shape := func(rows [][]ui.Item) string {
		var out []string
		for _, r := range rows {
			if isSelectRow(r) {
				out = append(out, "S")
			} else {
				out = append(out, fmt.Sprint(len(r)))
			}
		}
		return strings.Join(out, " ")
	}
	four := []string{"開始釣魚", "我的魚簍", "魚類圖鑑", "釣具商店", "委託任務"} // 每顆 88
	for _, c := range []struct {
		rows [][]ui.Item
		want string
	}{
		{[][]ui.Item{testButtons(four...), sel()}, "3 2 S"},
		{[][]ui.Item{testButtons(four...), testButtons(four...), sel()}, "3 2 3 2 S"},
		{[][]ui.Item{testButtons(four...), testButtons(four[:4]...), sel(), sel()}, "3 3 3 S S"},
		{[][]ui.Item{sel(), testButtons(four[:2]...), sel(), sel(), testButtons(four[:4]...)}, "S S S 3 3"},
		{[][]ui.Item{sel(), sel(), sel(), sel(), testButtons(four...)}, ""},
	} {
		if got := shape(arrange(c.rows, phoneRow)); got != c.want {
			t.Fatalf("排成 %q，應該是 %q", got, c.want)
		}
	}
}

// 英文通常比中文長：翻譯後的 Embed 仍要在 Discord 的上限內，不然整頁會送不出去（2026-12-22）。
func TestLocalizeEmbedKeepsLimits(t *testing.T) {
	long := func(string) string { return strings.Repeat("word ", 2000) }
	e := &ui.Embed{Title: "標題", Description: "說明", Footer: "頁尾", Fields: []ui.Field{{Name: "欄位", Value: "內容"}}}
	localizeEmbed(long, e)
	n := utf8.RuneCountInString
	if n(e.Title) > 256 || n(e.Description) > 4096 || n(e.Footer) > 2048 || n(e.Fields[0].Name) > 256 || n(e.Fields[0].Value) > 1024 {
		t.Fatal(n(e.Title), n(e.Description), n(e.Footer), n(e.Fields[0].Name), n(e.Fields[0].Value))
	}
}

// 魚簍、魚塘裡有魚時（兩個選單加上確認出售、翻頁）在窄螢幕上也排得下，不會有一列擠滿長標籤（2026-12-29）。
func TestPhoneFishPagesWithFish(t *testing.T) {
	e := setup(t)
	p := e.richPlayer()
	pid := p.panel.playerID
	var prices []int
	for i := range 30 {
		prices = append(prices, 1000+i)
	}
	e.addFish(pid, "common", prices...)
	if _, err := e.admin.PutFishInPond(e.ctx, pid, e.addFish(pid, "rare", 3000, 3100)); err != nil {
		t.Fatal(err)
	}
	e.cmds.PhoneButtons = true
	check := func(name string, want ...string) {
		t.Helper()
		rows := p.panel.View.Rows()
		if len(rows) > ui.MaxRows {
			t.Fatal(name, len(rows))
		}
		for _, row := range rows {
			width := 0
			for _, it := range row {
				if b, ok := it.(*ui.Button); ok {
					width += buttonWidth(b)
				}
			}
			if width > 380 {
				t.Errorf("%s 這一列太寬（%d）：%v", name, width, p.labels())
			}
		}
		for _, w := range want {
			p.button(w)
		}
	}
	p.goPage("fish_basket")
	check("魚簍", "全部出售", "上一頁", "魚塘", "升級魚簍")
	p.chooseMany("依稀有度一次賣", []string{"common"})
	check("魚簍勾選", "確認出售 30 隻", "取消", "上一頁", "魚塘")
	p.goPage("pond")
	check("魚塘", "魚簍上一頁", "魚簍下一頁", "補滿飼料", "開始釣魚", "我的魚簍")
	p.chooseMany("選魚塘裡的魚出售", p.options("選魚塘裡的魚出售"))
	check("魚塘勾選", "確認出售 2 隻", "取消", "我的魚簍")
	// 魚塘的魚也超過一頁：兩種翻頁同時出現（2027-01-01）
	e.exec(`UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{level}', '3')::json WHERE tool_code = 'fish_pond'`)
	if _, err := e.admin.PutFishInPond(e.ctx, pid, e.addFish(pid, "common", make([]int, 14)...)); err != nil {
		t.Fatal(err)
	}
	p.goPage("pond")
	check("魚塘兩種翻頁", "魚簍上一頁", "魚簍下一頁", "魚塘下一頁", "補滿飼料", "開始釣魚", "回釣魚中心")
	p.click("魚塘下一頁")
	contains(t, p.Text, "魚塘裡的魚（16/18，第 2/2 頁）")
	p.chooseMany("選魚塘裡的魚出售", p.options("選魚塘裡的魚出售"))
	check("魚塘兩種翻頁＋勾選", "確認出售 1 隻", "取消", "我的魚簍")
}

// TestPhonePondRows 魚塘頁在窄螢幕上的各種組合（魚塘與魚簍各有幾頁、有沒有極品、正在確認出售）每列都不會太寬，
// 而且魚簍超過一頁、沒有在確認出售時一定有翻頁按鈕（2027-01-01）。
func TestPhonePondRows(t *testing.T) {
	now := time.Date(2027, 1, 1, 4, 0, 0, 0, time.UTC)
	fish := func(i int) services.FishView {
		return services.FishView{ID: int64(i + 1), Name: "泥鰍", Emoji: "🐟", Rarity: "common", RarityName: "普通", RarityEmoji: "⚪", WeightText: "10 g", Price: 10}
	}
	for _, pondFish := range []int{0, 2, 20, 33, 40} {
		for _, basket := range []int{0, 3, 30, 100} {
			for _, premiums := range []int{0, 2} {
				for _, picking := range []bool{false, true} {
					if picking && pondFish == 0 {
						continue
					}
					v := services.PondView{Now: now, FarmLevel: 30, Unlocked: true, Gold: 9_000_000, Level: 6, MaxLevel: 7, Capacity: 40, EpicLimit: 10,
						RareLimit: 2, FeedCap: 160, FeedPrice: 5, NextPrice: 1_600_000, Premiums: premiums, PremiumSum: premiums * 100_000}
					for i := range pondFish {
						v.Fish = append(v.Fish, services.PondFishView{ID: int64(i + 1), Name: "泥鰍", Emoji: "🐟", RarityEmoji: "⚪", RarityName: "普通", WeightText: "10 g", MaxText: "20 g", Price: 10})
					}
					for i := range basket {
						v.Candidates = append(v.Candidates, services.PondCandidate{BasketFish: services.BasketFish{FishView: fish(1000 + i)}})
					}
					p := offlinePanel(i18n.Default)
					p.cmds.PhoneButtons = true
					if picking {
						for i := range min(pondFish, 15) {
							p.pondSellIDs = append(p.pondSellIDs, int64(i+1))
						}
					}
					if _, err := p.buildPond(context.Background(), v); err != nil {
						t.Fatal(err)
					}
					p.placeBackButtons()
					p.fitRows()
					name := fmt.Sprintf("魚塘 %d、魚簍 %d、極品 %d、確認出售 %v", pondFish, basket, premiums, picking)
					rows := p.View.Rows()
					if len(rows) > ui.MaxRows {
						t.Error(name, len(rows))
					}
					var labels []string
					for _, row := range rows {
						width := 0
						for _, it := range row {
							if b, ok := it.(*ui.Button); ok {
								width += buttonWidth(b)
								labels = append(labels, b.Label)
							}
						}
						limit := 380
						if pondFish > pondPageSize && pondFish < 40 && basket <= ui.MaxOptions && !picking {
							limit = 440 // 只有魚塘翻頁時和以前一樣
						}
						if width > limit {
							t.Errorf("%s：這一列太寬（%d）：%v", name, width, p.View.Buttons())
						}
					}
					if want := basket > ui.MaxOptions && pondFish < 40 && !picking; slices.Contains(labels, "魚簍下一頁") != want || slices.Contains(labels, "魚簍上一頁") != want {
						t.Errorf("%s：%v", name, labels)
					}
					if s, ok := rows[0][0].(*ui.Select); !ok || s.Row != 0 || !strings.Contains(s.Placeholder, "🐟") {
						t.Errorf("%s：放魚選單要在最上面", name)
					}
				}
			}
		}
	}
}
