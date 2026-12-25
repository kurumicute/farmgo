package bot

// 丟棄背包裡的東西（2026-12-25）：勾選、只看一類、改數量、每種留幾個、按兩次確認；英文畫面不留中文。

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"farmgm/internal/services"
)

func TestDiscardPage(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.exec("DELETE FROM inventory_items")
	p.goPage("backpack")
	if !p.button("丟棄物品").Disabled {
		t.Fatal("背包是空的時候不能按")
	}
	give := map[string]int{"seed_wheat": 30, "wheat": 10, "stone": 50, "wood": 8, "fertilizer": 3}
	for code, n := range give {
		e.setInventory(pid, code, n)
	}
	have := func(code string) int64 {
		n, _ := e.scalar("SELECT coalesce(sum(quantity), 0)::bigint FROM inventory_items i JOIN farms f ON f.id = i.farm_id WHERE f.player_id = $1 AND item_code = $2", pid, code).(int64)
		return n
	}
	stone, wood, wheat, seed := "stone|normal|none", "wood|normal|none", "wheat|normal|none", "seed_wheat|normal|none"

	p.goPage("backpack")
	p.click("丟棄物品")
	contains(t, p.Text, "✦ 丟棄物品 ✦", "不能復原", "勾選要丟棄的東西")
	if !p.button("丟棄 0 種").Disabled {
		t.Fatal("還沒勾選不能丟")
	}
	if got := p.options("勾選要丟棄的東西"); len(got) != 5 || got[0] != seed {
		t.Fatal(got)
	}

	// 只看一類；其他分類勾的保留
	p.chooseMany("勾選要丟棄的東西", []string{wheat})
	contains(t, p.Text, "準備丟棄 1 種、共 10 個", "可以換錢")
	p.choose("只看一類", services.DiscardMaterials)
	if got := p.options("勾選要丟棄的東西"); !slices.Equal(got, []string{wood, stone}) {
		t.Fatal(got)
	}
	p.chooseMany("勾選要丟棄的東西", []string{stone})
	contains(t, p.Text, "準備丟棄 2 種、共 60 個")
	p.choose("只看一類", "all")
	p.chooseMany("勾選要丟棄的東西", []string{stone})
	contains(t, p.Text, "準備丟棄 1 種、共 50 個")
	if strings.Contains(p.Text, "可以換錢") {
		t.Fatal("石塊不能賣")
	}

	// 改數量，按兩次才丟
	p.modal("改數量", "20")
	contains(t, p.Text, "×**20**（留下 30）", "準備丟棄 1 種、共 20 個")
	p.click("丟棄 1 種")
	contains(t, p.Text, "再按一次「確認丟棄」")
	if have("stone") != 50 {
		t.Fatal("第一次按不能丟")
	}
	// 確認前改了勾選：要重新確認
	p.chooseMany("勾選要丟棄的東西", []string{stone, wood})
	if slices.ContainsFunc(p.labels(), func(l string) bool { return strings.Contains(l, "確認丟棄") }) {
		t.Fatal("改了勾選要重新確認")
	}
	p.chooseMany("勾選要丟棄的東西", []string{stone})
	p.click("丟棄 1 種")
	p.click("確認丟棄 1 種")
	contains(t, p.Text, "已丟棄 1 種、共 20 個", "石塊 ×20", "勾選要丟棄的東西")
	if have("stone") != 30 || have("wood") != 8 {
		t.Fatal(have("stone"), have("wood"))
	}

	// 每種留 10 個：不到的取消勾選。之後數量變多也只丟畫面上寫的
	p.chooseMany("勾選要丟棄的東西", []string{stone, wood, seed})
	p.modal("每種留幾個", "10")
	contains(t, p.Text, "有 1 種沒有超過 10 個", "準備丟棄 2 種、共 40 個")
	p.click("丟棄 2 種")
	e.setInventory(pid, "stone", 100)
	p.click("確認丟棄 2 種")
	contains(t, p.Text, "已丟棄 2 種、共 40 個")
	if have("stone") != 80 || have("seed_wheat") != 10 || have("wood") != 8 {
		t.Fatal(have("stone"), have("seed_wheat"), have("wood"))
	}

	// 清除勾選、離開再進來都不留著
	p.chooseMany("勾選要丟棄的東西", []string{wood})
	p.click("清除勾選")
	if strings.Contains(p.Text, "準備丟棄") {
		t.Fatal(p.Text)
	}
	p.chooseMany("勾選要丟棄的東西", []string{wood})
	p.click("回背包")
	p.click("丟棄物品")
	if strings.Contains(p.Text, "準備丟棄") {
		t.Fatal("重新進來要清空勾選")
	}
	e.checkLedger()
}

// 超過 25 種時分頁，其他頁的勾選保留；最多 25 種。英文畫面不留中文。
func TestDiscardPagesAndEnglish(t *testing.T) {
	bp := services.Backpack{Used: 5, Capacity: 100, MaterialUsed: 5, MaterialCapacity: 100}
	line := func(code, name, quality, mutation string, n, price int) services.BackpackLine {
		return services.BackpackLine{Code: code, Name: name, Quality: quality, Mutation: mutation, Quantity: n, Price: price}
	}
	bp.Seeds = []services.BackpackLine{line("wheat", "小麥種子", "normal", "none", 5, 10)}
	bp.Goods = []services.BackpackLine{line("bread", "麵包", "good", "none", 2, 200)}
	bp.Consumables = []services.BackpackLine{line("fertilizer", "化肥", "normal", "none", 2, 100)}
	bp.Materials = []services.BackpackLine{line("stone", "石塊", "normal", "none", 2, 0), line("fake_coin", "假幣", "normal", "none", 2, 100)}
	bp.Prizes = []services.PrizeView{{ID: 7, ItemCode: "wheat", CropCode: "wheat", Quality: "rare", Mutation: "none", Multiplier: 5, Quantity: 3,
		Name: "小麥" + services.GeneticsLabel("rare", "none"), UnitPrice: 90}}
	for _, q := range []string{"normal", "good", "rare", "legendary"} {
		for _, m := range []string{"none", "giant", "golden", "fast", "crystal"} {
			bp.Produce = append(bp.Produce, line("wheat", "小麥", q, m, 3, 20))
		}
	}
	all := bp.DiscardStacks()
	for _, lang := range []string{"zh", "en"} {
		p := offlinePanel(lang)
		emb, err := p.buildDiscard(context.Background(), bp)
		if err != nil {
			t.Fatal(err)
		}
		checkEnglish(t, lang, "還沒勾選", pageText(t, p, emb))
		first := p.View.Selects()[0]
		if len(all) != 26 || len(first.Options) != 25 {
			t.Fatal(len(all), len(first.Options))
		}

		p = offlinePanel(lang)
		for _, x := range all[:25] {
			p.discard.picks = append(p.discard.picks, x.Key)
		}
		p.discard.qty = map[string]int{all[0].Key: 1, "gone|normal|none": 3}
		p.discard.page = 1
		if emb, err = p.buildDiscard(context.Background(), bp); err != nil {
			t.Fatal(err)
		}
		text := pageText(t, p, emb)
		checkEnglish(t, lang, "勾選 25 種", text)
		if len(p.discard.picks) != 25 || len(p.discard.qty) != 1 {
			t.Fatal("翻頁保留勾選，不在勾選裡的數量拿掉", len(p.discard.picks), p.discard.qty)
		}
		want := fmt.Sprintf("準備丟棄 %d 種", 25)
		if lang == "en" {
			want = "25 types"
		}
		if !strings.Contains(text, want) {
			t.Errorf("%s：\n%s", lang, text)
		}
		t.Logf("%s：%d 字\n%s", lang, len([]rune(emb.Description)), text)
	}
}
