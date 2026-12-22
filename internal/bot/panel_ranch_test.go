package bot

// 對應 Python tests/test_discord_panel.py 的動物、加工、賭場頁測試與 tests/test_pets.py 的 test_panel_adopt_and_upgrade
// （第 5 階段第 5 批）；防守頁（巡查、防守紀錄、守護範圍）另外補上面板測試（Python 只有 CMD 的測試）。

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/bot/ui/uitest"
	"farmgm/internal/game/rules"
	"farmgm/internal/services"
)

// withOptions 換成指定亂數來源的服務（時鐘沿用測試時鐘）。
func (e *botEnv) withOptions(opt services.Options) {
	opt.Clock = e.clock
	e.admin = services.NewAdminService(e.d, opt)
	reg := ui.NewRegistry()
	reg.DirectReply = -1
	e.cmds = NewCommands(e.admin, NewRunner(2), reg)
	e.cmds.AutoCheckin = false
	e.cmds.PhoneButtons = false
	e.cmds.onPanel = func(p *Panel) { e.last = p }
}

// submitModal 送出 opener（點按鈕或選選單）開啟的輸入框。
func (p *player) submitModal(opener *uitest.Interaction, value string) *uitest.Interaction {
	p.e.t.Helper()
	var m *ui.Modal
	for _, en := range opener.Entries() {
		if en.Kind == "modal" {
			m = en.Modal
		}
	}
	if m == nil {
		p.e.t.Fatalf("沒有開啟輸入框：%v", opener.Kinds())
	}
	it := p.interaction()
	p.e.cmds.Registry.DispatchModal(p.e.ctx, it, m.CustomID(), []string{value})
	return p.update(it)
}

func (e *botEnv) setGold(pid int64, gold int) {
	e.t.Helper()
	must[services.FarmValues](e.t)(e.admin.SetFarmValues(e.ctx, "root", pid, &gold, nil))
}

func notContains(t *testing.T, text string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(text, u) {
			t.Fatalf("不應出現 %q：%s", u, text)
		}
	}
}

func TestAnimalsAndCraftPages(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	e.setGold(p.panel.playerID, 50_000)
	p.goPage("animals")
	p.click("建造畜舍")
	contains(t, p.Text, "建造")
	notContains(t, p.Text, "無法完成")
	p.choose("購買動物", "chicken")
	p.click("買 2")
	notContains(t, p.Text, "無法完成")
	p.click("全部餵食")
	contains(t, p.Text, "餵食", "生產中")
	p.choose("放生動物", "2")
	contains(t, p.Text, "確定要放生", "餵食不會退還")
	p.click("確認放生 #2")
	contains(t, p.Text, "已放生")
	if slices.Contains(p.options("放生動物"), "2") {
		t.Fatal(p.options("放生動物"))
	}
	p.goPage("craft")
	p.goPage("build")
	p.choose("選擇要建造的設施", "mill")
	p.goPage("craft")
	contains(t, p.Text, "💤 閒置：磨坊")
	notContains(t, p.Text, "無法完成")
}

func TestCollectAllAnimals(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	e.setGold(p.panel.playerID, 50_000)
	p.goPage("animals")
	if !p.button("收集全部").Disabled {
		t.Fatal("沒有可收集的產品時應停用")
	}
	p.click("建造畜舍")
	p.choose("購買動物", "chicken")
	p.click("買 2")
	p.click("全部餵食")
	e.clock.Advance(7 * 24 * 3600)
	p.goPage("animals")
	contains(t, p.Text, "✅ 可收集")
	p.click("收集全部")
	contains(t, p.Text, "收集 2 隻動物的產品。", "待餵食")
	notContains(t, p.Text, "未完成")
	e.checkLedger()
}

func TestCraftButtonsFollowIngredientsAndQueue(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	e.setGold(pid, 50_000)
	p.goPage("build")
	p.choose("選擇要建造的設施", "mill")
	e.setInventory(pid, "wheat", 21) // 夠做 7 份
	p.goPage("craft")
	p.choose("開始加工", "flour")
	contains(t, p.Text, "最多可做 **7** 份")
	var made []string
	for _, l := range p.labels() {
		if strings.HasPrefix(l, "做 ") {
			made = append(made, l)
		}
	}
	if !slices.Equal(made, []string{"做 1", "做 5", "做 7"}) {
		t.Fatal(made)
	}
	p.click("做 7")
	contains(t, p.Text, "✅", "7 份麵粉")
	notContains(t, p.Text, "排在")
	e.setInventory(pid, "wheat", 6)
	p.goPage("craft") // 原料用完時選單不列麵粉，補了原料後重新打開
	p.choose("開始加工", "flour")
	p.click("做 2")
	contains(t, p.Text, "排在訂單 #1 之後", "⏳ 排隊 1 張")
}

func TestCraftCollectFinishedOrders(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	e.setGold(pid, 50_000)
	p.goPage("build")
	p.choose("選擇要建造的設施", "mill")
	e.setInventory(pid, "wheat", 3)
	p.goPage("craft")
	p.choose("開始加工", "flour")
	contains(t, p.Text, "最多可做 **1** 份")
	p.click("做 1")
	if !p.button("領取完成品（0）").Disabled {
		t.Fatal("沒有完成品時應停用")
	}
	if len(p.options("開始加工")) != 0 { // 小麥用完：麵粉不再列在選單
		t.Fatal(p.options("開始加工"))
	}
	contains(t, p.Text, "目前的原料一份都做不了")
	e.clock.Advance(24 * 3600)
	p.goPage("craft")
	p.click("領取完成品（1）")
	contains(t, p.Text, "✅", "麵粉")
	notContains(t, p.Text, "無法完成")
	e.checkLedger()
}

func TestPanelAdoptAndUpgradePet(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	e.setGold(pid, 100_000)
	p.goPage("animals")
	p.click("寵物")
	contains(t, p.Text, "🐾", "領養", "Lv0 就有 5%", "小麥每格 2 個：10% 機率 +1")
	p.click("領養狗狗")
	contains(t, p.Text, "再按一次")
	p.click("確認領養狗狗")
	contains(t, p.Text, "領養了狗狗")
	if len(p.panel.files) == 0 { // 寵物頁附上有寵物的農場圖
		t.Fatal("寵物頁沒有圖片")
	}
	p.click("升級 Lv1狗狗")
	p.click("確認升級 Lv1狗狗")
	contains(t, p.Text, "Lv1", "10%")
	st := must[services.FarmStatus](t)(e.admin.GetFarmStatus(e.ctx, pid))
	if len(st.Pets) != 1 || st.Pets["dog"] != 1 {
		t.Fatal(st.Pets)
	}
	e.checkLedger()
}

func TestDefensePageShopPatrolAndLog(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	e.setGold(pid, 50_000)
	p.goPage("defense")
	contains(t, p.Text, "還沒有防守設施。", "稻草人", "🔦 巡查券")
	if strings.Contains(p.Text, "狗狗") { // 2026-11-23 起狗狗改成縮短探險時間，防守頁不再列出
		t.Fatal(p.Text)
	}
	if !p.button("巡查（消耗 1 張，持有 0）").Disabled {
		t.Fatal("沒有巡查券時應停用")
	}
	p.choose("購買防守設施或巡查券", "patrol_ticket")
	if p.button("巡查（消耗 1 張，持有 1）").Disabled {
		t.Fatal("買了巡查券就可以巡查")
	}
	p.choose("購買防守設施或巡查券", "scarecrow")
	contains(t, p.Text, "稻草人 #1", "守護第 1–3 格", "`#1–3` **25%**", "`#4` **0%**")
	p.choose("購買防守設施或巡查券", "guard_dog") // 警戒犬每座農場只能 1 隻：買了就不再列出
	if opts := p.options("購買防守設施或巡查券"); slices.Contains(opts, "guard_dog") || !slices.Contains(opts, "scarecrow") {
		t.Fatal(opts)
	}

	// 調整守護範圍：選設施後填起始農田編號
	p.submitModal(p.choose("調整稻草人／圍欄的守護範圍", "scarecrow|1"), "2")
	contains(t, p.Text, "第 2–4 格")

	// 防守紀錄與巡查以私密訊息回覆；巡查消耗 1 張後重繪面板
	it := p.click("被阻止的偷菜紀錄")
	contains(t, followupText(t, it), "目前沒有被阻止的偷菜紀錄。")
	it = p.click("巡查（消耗 1 張，持有 1）")
	contains(t, followupText(t, it), "🔦 巡查報告", "已消耗 1 張巡查券", "近期沒有任何偷菜嘗試。")
	if !p.button("巡查（消耗 1 張，持有 0）").Disabled {
		t.Fatal("巡查券用完了")
	}
	e.checkLedger()
}

// followupText 最後一則私密 followup 的內容（文字或 Embed）。
func followupText(t *testing.T, it *uitest.Interaction) string {
	t.Helper()
	text := ""
	for _, en := range it.Entries() {
		if en.Kind == "followup" {
			if !en.Message.Ephemeral {
				t.Fatal("報告應是私密訊息")
			}
			text = en.Text()
		}
	}
	if text == "" {
		t.Fatal("沒有 followup")
	}
	return text
}

// 總覽：動物待餵食時直接餵（不用先換到動物頁）；兩種以上可以收時「一鍵收齊」也包含長好的菇床（2026-12-22）。
func TestOverviewFeedAndCollectEverything(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	e.setGold(pid, 50_000)
	e.exec("UPDATE farms SET level = 20")
	p.goPage("cellar") // 建立菇床
	p.goPage("animals")
	p.click("建造畜舍")
	p.choose("購買動物", "chicken")
	p.click("買 2")
	p.goPage("main")
	p.click("全部餵食（40 金）")
	contains(t, p.Text+p.Footer, "餵食")
	if slices.ContainsFunc(p.labels(), func(l string) bool { return strings.Contains(l, "全部餵食") }) {
		t.Fatal("沒有待餵食的動物時不顯示餵食按鈕", p.labels())
	}
	e.clock.Advance(7 * 24 * 3600)
	p.goPage("main")
	p.click("一鍵收齊")
	contains(t, p.Text+p.Footer, "收集 2 隻動物的產品。", "收成 4 個菇床")
	e.checkLedger()
}

// 背包滿了：收集全部要說明原因，不能顯示「✅ 收集 0 隻」；待收集的動物選了放生時直接說要先收集（2026-12-22）。
func TestCollectAllWithFullBackpack(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	e.setGold(pid, 50_000)
	p.goPage("animals")
	p.click("建造畜舍")
	p.choose("購買動物", "chicken")
	p.click("買 2")
	p.click("全部餵食")
	e.clock.Advance(7 * 24 * 3600)
	e.setInventory(pid, "wheat", 50)
	p.goPage("animals")
	p.click("收集全部")
	contains(t, p.Text, "沒有收到任何產品", "背包空間不足")
	notContains(t, p.Text, "收集 0 隻")
	p.goPage("animals")
	p.choose("放生動物", "1")
	contains(t, p.Text, "先收集再放生")
	if slices.ContainsFunc(p.labels(), func(l string) bool { return strings.Contains(l, "確認放生") }) {
		t.Fatal(p.labels())
	}
	e.checkLedger()
}

// 相鄰的土地作物、品質、突變、狀態相同時合成一行；不同、不連號或跨到第二塊農田時分開。
func TestPlotLinesMergeSameRuns(t *testing.T) {
	wheat, ready := "wheat", time.Unix(1_800_000_000, 0)
	plot := func(n int, crop *string) services.PlotInfo {
		if crop == nil {
			return services.PlotInfo{PlotNumber: n, State: rules.PlotEmpty}
		}
		return services.PlotInfo{PlotNumber: n, State: rules.PlotGrowing, CropCode: crop, CropName: crop, ReadyAt: &ready}
	}
	var plots []services.PlotInfo
	for n := 1; n <= 18; n++ {
		plots = append(plots, plot(n, &wheat))
	}
	plots[4] = plot(5, nil)
	got := plotLines(i18n.Default, plots, true)
	want := []string{"`#1–4`", "`# 5`", "`#6–16`", "第二塊農田", "`#17–18`"}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i, w := range want {
		if !strings.Contains(got[i], w) {
			t.Fatalf("第 %d 行要有 %s：%s", i+1, w, got[i])
		}
	}
}

// 2026-12-22 玩家反映：同品質的田只有一部分合成「1–3」「5–7」。成熟時間、數量、施肥不一樣也要合併，寫成範圍；品質或突變不同才分開。
func TestPlotLinesMergeSameQuality(t *testing.T) {
	wheat, base := "wheat", time.Unix(1_800_000_000, 0)
	plot := func(n int, state rules.PlotState, quality, mutation string, minutes, left int) services.PlotInfo {
		at := base.Add(time.Duration(minutes) * time.Minute)
		return services.PlotInfo{PlotNumber: n, State: state, CropCode: &wheat, CropName: &wheat, Quality: &quality, Mutation: &mutation,
			ReadyAt: &at, RemainingQuantity: &left}
	}
	grow, ready := rules.PlotGrowing, rules.PlotReady
	plots := []services.PlotInfo{
		plot(1, grow, "excellent", "none", 9, 0), plot(2, grow, "excellent", "none", 5, 0), plot(3, grow, "excellent", "none", 7, 0),
		plot(4, grow, "normal", "none", 5, 0),
		plot(5, grow, "normal", "golden", 5, 0), plot(6, grow, "normal", "golden", 5, 0),
		plot(7, ready, "excellent", "none", 0, 4), plot(8, ready, "excellent", "none", -3, 2), plot(9, ready, "excellent", "none", 0, 5),
	}
	plots[1].Fertilized = true
	got := plotLines(i18n.Default, plots, true)
	stamp := func(minutes int) string {
		return fmt.Sprintf("<t:%d:R>", base.Add(time.Duration(minutes)*time.Minute).Unix())
	}
	wither := rules.WitherTime(base.Add(-3 * time.Minute))
	want := [][]string{
		{"`#1–3`", "成熟 " + stamp(5) + "～" + stamp(9), "🧪×1"},
		{"`# 4`", "成熟 " + stamp(5)},
		{"`#5–6`", "成熟 " + stamp(5)},
		{"`#7–9`", "每格可收成 ×2～5", ts(&wither)},
	}
	if len(got) != len(want) {
		t.Fatal(strings.Join(got, "\n"))
	}
	for i, parts := range want {
		contains(t, got[i], parts...)
	}
	if strings.Contains(got[2], "～") {
		t.Fatal("時間相同時不寫範圍：", got[2])
	}
}

// 加工頁把最划算的配方排在最前面，選單也寫出賺賠（2026-12-22）。
func TestCraftListsBestProfitFirst(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	e.setGold(pid, 50_000)
	p.goPage("build")
	p.choose("選擇要建造的設施", "mill")
	p.choose("選擇要建造的設施", "jam_workshop")
	for _, c := range []string{"wheat", "strawberry", "tomato", "grape"} {
		e.setInventory(pid, c, 6)
	}
	p.goPage("craft")
	list := must[[]services.RecipeView](t)(e.admin.Recipes(e.ctx, &pid))
	gain := map[string]int{}
	for _, r := range list {
		gain[r.Code], _ = craftGain(r)
	}
	order := p.options("開始加工")
	if len(order) < 4 || !slices.IsSortedFunc(order, func(a, b string) int { return gain[b] - gain[a] }) {
		t.Fatal(order, gain)
	}
	for _, o := range p.selectMenu("開始加工").Options {
		if !strings.Contains(o.Description, "%") {
			t.Fatal("選單要寫賺賠：", o.Description)
		}
	}
}
