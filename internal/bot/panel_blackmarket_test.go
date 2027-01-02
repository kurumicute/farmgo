package bot

import (
	"slices"
	"strings"
	"testing"
	"unicode"

	"farmgm/internal/game/blackmarket"
	"farmgm/internal/game/exploration"
)

// 黑市商人（2027-01-02）：從山洞頁、背包頁進入；選商品後按鈕顯示價格；買滿的商品、買過的名牌不再出現在選單。
func TestBlackMarketPanel(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	p.goPage("cave")
	p.click("黑市商人")
	contains(t, p.Text, "✦ 黑市商人 ✦", "只收假幣", "藏寶圖碎片", "這週還能買 2／2", "琥珀瓜種子", "黑市大亨", "每人 1 次", "賄賂嚮導")
	if p.Footer != "🪙 你有 0 個假幣" {
		t.Fatal(p.Footer)
	}
	p.choose("要買的商品", "map_piece")
	if !p.button("買北方碎片").Disabled {
		t.Fatal("假幣不夠要停用")
	}
	e.setInventory(pid, exploration.FakeCoin, 60)
	p.goPage("backpack")
	p.click("黑市商人")
	p.choose("要買的商品", "map_piece")
	p.click("買東方碎片")
	contains(t, p.Text, "買到 1 片東方碎片", "這週還能買 1／2")
	p.click("買西方碎片")
	contains(t, p.Text, "✅ 這週買滿了")
	if slices.Contains(p.options("要買的商品"), "map_piece") {
		t.Fatal(p.options("要買的商品"))
	}
	p.choose("要買的商品", exploration.AmberSeed)
	p.click("買 3 個（🪙 6）")
	contains(t, p.Text, "買到 3 個琥珀瓜種子")
	p.choose("要買的商品", blackmarket.BadgeCode)
	p.click("買「黑市熟客」")
	contains(t, p.Text, "買到名牌「黑市熟客」", "✅ 已擁有")
	if p.Footer != "🪙 你有 6 個假幣" {
		t.Fatal(p.Footer)
	}
	p.click("回山洞")
	contains(t, p.Text, "✦ 山洞冒險 ✦")
	e.checkLedger()
}

// 賄賂嚮導是出發前的切換按鈕：出發時才扣假幣，只算那一趟；假幣不夠時按鈕停用，探險中不顯示。
func TestGuideToggle(t *testing.T) {
	e := setup(t)
	fixedExplore(e)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	coins := func() any {
		return e.scalar("SELECT coalesce(sum(quantity), 0) FROM inventory_items WHERE item_code = 'fake_coin'")
	}
	p.goPage("cave")
	if !p.button("賄賂嚮導").Disabled {
		t.Fatal("假幣不夠要停用")
	}
	e.setInventory(pid, exploration.FakeCoin, 7)
	p.goPage("cave")
	contains(t, p.Text, "出發前可以花 3 個假幣賄賂嚮導", "你有 7 個")
	p.click("賄賂嚮導")
	contains(t, p.Text, "出發時會賄賂嚮導")
	p.click("賄賂嚮導：開") // 再按一次取消
	notContains(t, p.Text, "出發時會賄賂嚮導")
	if coins() != int64(7) {
		t.Fatal("還沒出發不能扣假幣")
	}
	p.click("賄賂嚮導")
	p.click("出發：青青草原")
	contains(t, p.Text, "出發前往青青草原", "賄賂嚮導：假幣 -3，多抽 1 份")
	if coins() != int64(4) || slices.ContainsFunc(p.labels(), func(s string) bool { return strings.Contains(s, "賄賂嚮導") }) {
		t.Fatal(coins(), p.labels())
	}
	e.clock.Advance(8 * 3600)
	p.goPage("cave")
	p.click("領取探險獎勵")
	contains(t, p.Text, "木材", "×**8**") // 亂數 0：每份 2 個，3 份＋嚮導 1 份
	p.click("回山洞")
	p.click("出發：青青草原") // 下一趟不會自動再賄賂
	if coins() != int64(4) {
		t.Fatal(coins())
	}
	e.clock.Advance(8 * 3600)
	p.goPage("cave")
	p.click("領取探險獎勵")
	// 區域頁也有同一個按鈕
	p.goPage("cave_area")
	p.click("賄賂嚮導")
	p.click("出發探險")
	contains(t, p.Text, "賄賂嚮導：假幣 -3")
	if coins() != int64(1) {
		t.Fatal(coins())
	}
}

func TestBlackMarketPanelEnglish(t *testing.T) {
	e := setup(t)
	fixedExplore(e)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.setInventory(pid, exploration.FakeCoin, 400)
	p.choose("更多功能", langToggle)
	noChinese := func() {
		t.Helper()
		text := p.Text + p.Footer + strings.Join(p.labels(), " ")
		for _, name := range []string{"阿明", "測試伺服器"} {
			text = strings.ReplaceAll(text, name, "")
		}
		if i := strings.IndexFunc(text, func(r rune) bool { return unicode.Is(unicode.Han, r) }); i >= 0 {
			t.Fatal("英文介面還有中文：" + text)
		}
	}
	p.goPage("black_market")
	contains(t, p.Text, "Shady Merchant", "Old Coins", "Shady Regular")
	noChinese()
	for _, step := range [][2]string{{"map_piece", "North"}, {exploration.MoonSeed, "×3"}, {blackmarket.WeekMaterial(e.clock.Now()), "×1"},
		{blackmarket.BadgeCode, "Shady Regular"}, {blackmarket.Title, "Shady Tycoon"}} {
		p.choose("something to buy", step[0])
		noChinese()
		p.click(step[1])
		contains(t, p.Text, "Spent")
		noChinese()
	}
	p.goPage("cave")
	p.click("Tip the guide")
	contains(t, p.Text, "tip the guide when you set out")
	p.goPage("cave_area")
	contains(t, p.Text, "tip the guide when you set out")
}
