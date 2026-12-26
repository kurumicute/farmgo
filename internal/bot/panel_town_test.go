package bot

import (
	"slices"
	"strings"
	"testing"
	"unicode"
)

// 群組小鎮（2026-11-29）：從「更多功能」進入；Lv.2 以上才能捐；捐款要先輸入金額再確認；繁榮榜與建設點商店。
func TestTownPanel(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.setGold(pid, 500_000)
	p.goPage("main")
	if !slices.Contains(p.options("更多功能"), "town") {
		t.Fatal(p.options("更多功能"))
	}
	p.choose("更多功能", "town")
	contains(t, p.Text, "✦ 群組小鎮 ✦", "🟫 空地", "🔨 ▱", "🔒 農場 Lv.2 以上才能捐款")
	if len(p.panel.files) == 0 {
		t.Fatal("小鎮頁要有圖片")
	}
	e.exec("UPDATE farms SET level = 5 WHERE player_id = $1", pid)
	p.goPage("town")
	p.modal("捐款升級", "8,000")
	contains(t, p.Text, "確認捐款", "**8,000** 金幣")
	p.click("確認捐 8,000 金")
	contains(t, p.Text, "市集蓋好了", "超過的 3,000 金幣沒有扣", "✅ 運轉中", "作物售價 +3%")
	if !strings.Contains(p.Footer, "今天已捐 5,000") {
		t.Fatal(p.Footer)
	}
	// 維護基金與自動捐款
	p.modal("捐維護基金", "1000") // 最低維護費 300（2026-12-21 維護費倍率 40%），基金最多存 2 次（600），超過的不扣
	p.click("確認捐 1,000 金")
	contains(t, p.Text, "維護基金 600", "超過的 400")
	p.modal("自動捐款", "2000")
	contains(t, p.Text, "你的自動捐款：每週最多 2,000")
	// 換建築
	p.choose("選擇建築", "windmill")
	contains(t, p.Text, "風車 Lv.0")
	// 繁榮榜
	p.click("繁榮榜")
	contains(t, p.Text, "✦ 小鎮繁榮榜 ✦", "👈 你的群組", "捐款 5,600 金")
	p.click("回群組小鎮")
	p.click("建設點商店")
	contains(t, p.Text, "✦ 建設點商店 ✦", "化肥", "每週限量", "保險扣", "🔒 要先有漁船", "這週還能換 4／4", "榮譽鎮長")
	// 限定商品（2026-12-26）：碎片選方位、名牌每人 1 次；沒有漁船時選單裡沒有船上道具
	e.exec("UPDATE farm_town_points SET bonus_points = 60")
	p.goPage("town_shop")
	if got := p.options("限量道具"); !slices.Equal(got, []string{"map_piece", "town_citizen", "小鎮功臣", "榮譽鎮長"}) {
		t.Fatal(got)
	}
	p.choose("限量道具", "map_piece")
	p.click("換東方碎片")
	contains(t, p.Text, "1 片東方碎片", "這週還能換 3／4")
	p.choose("限量道具", "town_citizen")
	p.click("換「小鎮居民」")
	contains(t, p.Text, "換到名牌「小鎮居民」", "✅ 已擁有")
	if slices.Contains(p.options("限量道具"), "town_citizen") {
		t.Fatal("換過的名牌不能再出現在選單")
	}
	p.choose("要換的道具", "fertilizer")
	p.click("換 1 份")
	contains(t, p.Text, "個化肥")
	// 捐獻紀錄：新的在前，可以只看自己的
	p.click("回群組小鎮")
	p.click("捐獻紀錄")
	contains(t, p.Text, "✦ 小鎮捐獻紀錄 ✦", "市集", "維護基金", "**600** 金", "群組所有人的捐款")
	if !strings.Contains(p.Footer, "共 2 筆") {
		t.Fatal(p.Footer)
	}
	p.click("只看我的")
	contains(t, p.Text, "只看你自己的捐款")
	e.checkLedger()
}

// 英文介面：小鎮、繁榮榜、建設點商店與捐款結果都沒有中文（玩家與群組名稱除外）。
func TestTownPanelEnglish(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.setGold(pid, 500_000)
	e.exec("UPDATE farms SET level = 5 WHERE player_id = $1", pid)
	p.choose("更多功能", langToggle)
	noChinese := func(text string) {
		t.Helper()
		for _, name := range []string{"阿明", "測試伺服器"} {
			text = strings.ReplaceAll(text, name, "")
		}
		for _, r := range text {
			if unicode.Is(unicode.Han, r) {
				t.Fatal("英文介面還有中文：" + text)
			}
		}
	}
	p.goPage("town")
	noChinese(p.Text + p.Footer)
	p.modal("Donate to Upgrade", "8000")
	p.click("8,000")
	contains(t, p.Text, "Donated 5,000 Gold to the Market", "Market is built", "Crop sell price +3%")
	noChinese(p.Text + p.Footer + strings.Join(p.labels(), " "))
	p.goPage("town_board")
	contains(t, p.Text, "Town Prosperity Board", "Your group")
	noChinese(p.Text)
	p.goPage("town_shop")
	contains(t, p.Text, "Build Point Shop", "Fertilizer", "Weekly Limited", "Safety Clip", "Honorary Mayor")
	noChinese(p.Text)
	e.exec("UPDATE farm_town_points SET bonus_points = 200")
	p.goPage("town_shop")
	for _, code := range []string{"map_piece", "town_citizen", "小鎮功臣"} {
		p.choose("limited item", code)
		noChinese(strings.Join(p.labels(), " "))
		p.click(map[string]string{"map_piece": "North", "town_citizen": "Town Citizen", "小鎮功臣": "Town Benefactor"}[code])
		contains(t, p.Text, "Redeemed")
		noChinese(p.Text + p.Footer)
	}
	p.goPage("town_records")
	contains(t, p.Text, "Town Donation Log", "Market", "upgrade fund")
	noChinese(p.Text + p.Footer + strings.Join(p.labels(), " "))
}
