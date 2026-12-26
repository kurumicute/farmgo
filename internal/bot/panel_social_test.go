package bot

// 對應 Python tests/test_discord_panel.py 的偷菜、排行榜、群組轉移、山洞、機器、錯誤畫面與 test_every_page_renders
// （第 5 階段第 6 批）。

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/internal/services"
)

const carol = "900000000000000003"

// allPages Python PAGES（test_every_page_renders）。
var allPages = []string{"main", "plots", "backpack", "discard", "shop", "prices", "genetics", "sell", "animals", "craft", "build",
	"cave", "cave_area", "cave_log", "machines", "defense", "steal",
	"board", "rewards", "quests", "history", "group", "log", "help",
	"fishing", "fish_shop", "fish_basket", "fish_codex", "fish_rank", "boat", "autofisher",
	"progress", "codex", "achievements", "titles", "shop_special", "pets", "ruins", "aid"}

func TestEveryPageRenders(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	for _, page := range allPages {
		p.goPage(page)
		if strings.Contains(p.Text, "無法顯示") {
			t.Fatal(page, p.Text)
		}
		items := p.panel.View.Items()
		if len(items) == 0 || len(items) > 25 {
			t.Fatal(page, len(items))
		}
		for _, it := range items {
			if it.ItemRow() > 4 {
				t.Fatal(page, it.ItemRow())
			}
		}
	}
}

func (e *botEnv) waterWheat(p *player) {
	e.t.Helper()
	p.goPage("plots")
	p.choose("選擇作物", "wheat")
	p.click("全部澆水")
}

func TestStealFromPanelOnlySameGuild(t *testing.T) {
	e := setup(t)
	a := e.makePlayer(alice, guildA, "Alice")
	b := e.makePlayer(bob, guildA, "Bob")
	e.waterWheat(b)
	e.clock.Advance(61)
	a.goPage("steal")
	targets := a.options("選擇要偷的作物")
	if len(targets) == 0 {
		t.Fatal("沒有可偷的作物")
	}
	for _, x := range targets {
		if !strings.HasPrefix(x, fmt64(b.panel.playerID)+"|") {
			t.Fatal(targets)
		}
	}
	// 2026-11-29 同一位玩家、同一種作物合併成一行／一個選項（原本 4 格小麥列 4 次）
	contains(t, a.Text, "🥷 **Bob的農場**　小麥 ×4 格｜每次最多偷 ×1")
	if len(targets) != 1 || strings.Count(a.Text, "Bob") != 1 {
		t.Fatal(targets, a.Text)
	}
	a.choose("選擇要偷的作物", targets[0])
	notContains(t, a.Text, "無法完成")
	other := e.open(alice, guildB, "Alice") // 在 Bob 不在的伺服器：看不到 Bob 的作物
	other.goPage("steal")
	if got := other.options("選擇要偷的作物"); len(got) != 0 {
		t.Fatal(got)
	}
	e.checkLedger()
}

func TestStealByChoosingPlayerAndPlot(t *testing.T) {
	e := setup(t)
	a := e.makePlayer(alice, guildA, "Alice")
	b := e.makePlayer(bob, guildA, "Bob")
	e.makePlayer(carol, guildB, "Carol") // 不同伺服器：不會出現在選單
	e.waterWheat(b)
	e.clock.Advance(61)
	a.goPage("steal")
	if got := a.options("選擇玩家"); !slices.Equal(got, []string{fmt64(b.panel.playerID)}) {
		t.Fatal(got)
	}
	opened := a.choose("選擇玩家", fmt64(b.panel.playerID))
	contains(t, a.Text, "偷菜｜Bob的農場", "👤 **Bob**", "有 **4** 格可以偷", "可偷 ×1")
	if names := attachmentNames(lastEdit(t, opened)); !slices.Equal(names, []string{FarmImage}) { // 顯示對方的農田圖
		t.Fatal(names)
	}
	if got := a.options("選擇要偷哪一格"); !slices.Equal(got, []string{"1|1", "2|1", "3|1", "4|1"}) { // 小麥每次 1 個
		t.Fatal(got)
	}
	a.choose("選擇要偷哪一格", "3|1")
	contains(t, a.Text, "偷走", "偷菜｜Bob的農場", "今天已經偷過 Bob的農場 的田了") // 偷完留在對方的農田畫面
	if got := a.options("選擇要偷哪一格"); len(got) != 0 {
		t.Fatal(got)
	}
	a.click("換一位玩家")
	first := a.panel.View.Selects()[0].Options
	if !strings.HasPrefix(first[0].Description, "今天已偷過或試滿") {
		t.Fatal(first[0].Description)
	}
	e.checkLedger()
}

func TestLeaderboardSwitches(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "Alice")
	p.goPage("board")
	contains(t, p.Text, "Alice", "🥇")
	p.choose("範圍", "groups")
	contains(t, p.Text, "群組總排行")
	p.choose("期間", "week")
	contains(t, p.Text, "本週")
	p.choose("範圍", "group")
	contains(t, p.Text, "本伺服器排行")
	if p.selectMenu("期間") != nil {
		t.Fatal("本伺服器排行不應有期間選單")
	}
	p.click("排名獎勵")
	contains(t, p.Text, "🎁 進行中的排名獎勵", "🏅 我最近獲得的排名獎勵", "尚未獲得")
}

func TestQuestsAndCompetitionPages(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	p.goPage("quests")
	contains(t, p.Text, "📋 目前沒有任務。", "⚔️ 目前沒有進行中的競賽。")
	p.click("已結算的競賽")
	contains(t, p.Text, "目前沒有已結算的競賽。")
	p.goPage("competition") // 沒有選擇競賽
	contains(t, p.Text, "無法顯示", "請先在任務競賽頁選擇一個競賽。")
}

func TestGroupTransferFromPanel(t *testing.T) {
	e := setup(t)
	e.makePlayer(alice, guildA, "玩家")
	p := e.open(alice, guildB, "玩家")
	p.goPage("group")
	contains(t, p.Text, "可以轉移到這裡")
	p.click("把農場轉移到這個伺服器")
	contains(t, p.Text, "再按一次「確認轉移」")
	p.click("確認轉移")
	contains(t, p.Text, "轉移到", "你的農場屬於這個伺服器")
	notContains(t, p.Text, "無法完成")
	back := e.open(alice, guildA, "玩家")
	back.goPage("group")
	contains(t, back.Text, "轉移冷卻中")
	if !back.button("把農場轉移到這個伺服器").Disabled {
		t.Fatal("冷卻中應停用")
	}
}

func TestErrorScreenHidesPageAndReturnsWithSelection(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	e.setGold(p.panel.playerID, 50_000)
	p.goPage("craft")
	contains(t, p.Text, "還沒有任何加工設施")
	if len(p.options("開始加工")) != 0 {
		t.Fatal(p.options("開始加工"))
	}
	p.goPage("build")
	p.choose("選擇要建造的設施", "mill")
	p.goPage("craft")
	if len(p.options("開始加工")) != 0 { // 沒有小麥：做不出來的配方不列出
		t.Fatal(p.options("開始加工"))
	}
	contains(t, p.Text, "2 個原料不足") // 麵粉、幸運香包（2026-11-18 磨坊新增配方）
	pid := p.panel.playerID
	e.setInventory(pid, "wheat", 3)
	p.goPage("craft")
	p.choose("開始加工", "flour")
	contains(t, p.Text, "最多可做 **1** 份")
	e.setInventory(pid, "wheat", 0) // 選好之後小麥不見了
	p.modal("自訂數量", "1")            // 沒有小麥：失敗
	if !strings.HasPrefix(p.Text, "⚠️ 無法完成") || strings.Contains(strings.SplitN(p.Text, "\n", 2)[0], "加工") {
		t.Fatal(p.Text)
	}
	notContains(t, p.Text, "workshop", "(") // 不顯示 CMD 指令提示
	if got := p.labels(); !slices.Equal(got, []string{"返回"}) || len(p.panel.View.Items()) != 1 {
		t.Fatal(got)
	}
	e.setInventory(pid, "wheat", 3) // 補回原料，回到加工頁時麵粉會出現在選單
	p.click("返回")
	contains(t, p.Text, "🏭 ✦ 加工 ✦", "已選擇") // 回到加工頁，保留剛才選的麵粉
	if got := p.defaults(optLabel); !slices.Equal(got, []string{"麵粉"}) {
		t.Fatal(got)
	}
}

// fixedExplore 每份獎勵都是木材 ×2（Python admin._explore_rng = lambda: 0.0）。
func fixedExplore(e *botEnv) {
	e.withOptions(services.Options{ExploreRng: func() float64 { return 0 }})
}

func (e *botEnv) setLevel(pid int64, level int) {
	e.t.Helper()
	must[services.FarmValues](e.t)(e.admin.SetFarmValues(e.ctx, "root", pid, nil, &level))
}

func TestCaveEntryAreasAndExplore(t *testing.T) {
	e := setup(t)
	fixedExplore(e)
	p := e.makePlayer(alice, guildA, "玩家")
	if !slices.Contains(p.options("更多功能"), "cave") { // 山洞收進總覽的「更多功能」選單
		t.Fatal(p.options("更多功能"))
	}
	for _, area := range []string{"青青草原", "古老森林", "神秘礦坑"} { // 主選單不直接顯示探索區域
		if slices.Contains(p.labels(), area) {
			t.Fatal(p.labels())
		}
	}
	p.choose("更多功能", "cave")
	contains(t, p.Text, "山洞冒險", "青青草原（Lv.1）", "一次只能去一個地方", "🔒 農場 Lv.5 解鎖", "🔒 農場 Lv.10 解鎖", "🕒 8 小時")
	// 可以出發的區域是一鍵出發的按鈕（2026-11-16），未解鎖的區域按鈕進入詳情
	for _, l := range []string{"出發：青青草原", "古老森林", "神秘礦坑", "探索紀錄", "回總覽"} {
		if !slices.Contains(p.labels(), l) {
			t.Fatal(l, p.labels())
		}
	}
	p.click("古老森林")
	contains(t, p.Text, "古老森林")
	if !p.button("尚未解鎖").Disabled {
		t.Fatal("未解鎖應停用")
	}
	p.click("回山洞")
	p.choose("查看區域詳情", "grassland") // 區域詳情改從選單進入
	contains(t, p.Text, "✅ 可以出發", "琥珀瓜種子")
	started := p.click("出發探險")
	contains(t, p.Text, "出發前往青青草原", "🧭 探險中")
	if slices.Contains(p.labels(), "領取探險獎勵") {
		t.Fatal(p.labels())
	}
	if names := attachmentNames(lastEdit(t, started)); !slices.Equal(names, []string{FarmImage}) { // 探險中顯示所在區域的圖
		t.Fatal(names)
	}
	p.click("青青草原")
	if !p.button("探險中").Disabled {
		t.Fatal("探險中應停用")
	}
	// 直接再呼叫一次出發（模擬重送的互動）會被擋下，也不會先發獎
	it := p.interaction()
	p.panel.act(e.ctx, it, func(ctx context.Context) (string, error) { return p.panel.explore(ctx, "grassland") }, actOpts{})
	p.goPage("backpack")
	notContains(t, p.Text, "木材")
	e.clock.Advance(8 * 3600)
	p.goPage("cave")
	contains(t, p.Text, "探險回來了")
	claimed := p.click("領取探險獎勵")
	if names := attachmentNames(lastEdit(t, claimed)); !slices.Equal(names, []string{FarmImage}) {
		t.Fatal(names)
	}
	contains(t, p.Text, "從青青草原探險回來了", "探索結果", "木材", "×**6**")
	p.click("回山洞")
	contains(t, p.Text, "✅ 可以出發")
	if slices.Contains(p.labels(), "領取探險獎勵") {
		t.Fatal(p.labels())
	}
	p.goPage("backpack")
	contains(t, p.Text, "木材 ×**6**")
	p.goPage("cave_log")
	contains(t, p.Text, "青青草原", "木材 ×6")
	p.click("回山洞")
	p.click("回總覽")
	contains(t, p.Text, "農田")
	if !slices.Contains(p.options("更多功能"), "cave") { // 山洞收進總覽的「更多功能」選單
		t.Fatal(p.options("更多功能"))
	}
}

func TestCaveOtherAreaBlockedWhileExploring(t *testing.T) {
	e := setup(t)
	fixedExplore(e)
	p := e.makePlayer(alice, guildA, "玩家")
	e.setLevel(p.panel.playerID, 5)
	p.goPage("cave")
	p.click("出發：青青草原") // 可以出發的區域按一下就出發
	p.click("古老森林")
	contains(t, p.Text, "正在青青草原探險")
	if !p.button("正在其他區域探險").Disabled {
		t.Fatal("應停用")
	}
	e.clock.Advance(8 * 3600)
	p.click("回山洞")
	p.click("青青草原")
	p.click("領取探險獎勵") // 區域頁也可以直接領取
	contains(t, p.Text, "探索結果")
	p.click("回山洞")
	p.click("出發：古老森林")
	contains(t, p.Text, "出發前往古老森林", "探險 16 小時")
}

func TestCaveDoubleClickStartsOnce(t *testing.T) {
	e := setup(t)
	fixedExplore(e)
	p := e.makePlayer(alice, guildA, "玩家")
	p.goPage("cave")
	b := p.button("出發：青青草原")
	// 同一個按鈕連點兩次：第一次完成後畫面已重繪，舊的 custom_id 失效，第二次不會執行
	first, second := p.interaction(), p.interaction()
	if !e.cmds.Registry.DispatchComponent(e.ctx, first, b.CustomID(), nil) {
		t.Fatal("第一次點擊沒有執行")
	}
	e.cmds.Registry.DispatchComponent(e.ctx, second, b.CustomID(), nil)
	if n := e.scalar("SELECT count(*) FROM exploration_logs"); n != int64(1) {
		t.Fatal(n)
	}
}

func TestCavePlayersAreIndependent(t *testing.T) {
	e := setup(t)
	fixedExplore(e)
	a := e.makePlayer(alice, guildA, "玩家")
	b := e.makePlayer(bob, guildA, "小明")
	a.goPage("cave")
	a.click("出發：青青草原")
	b.goPage("cave")
	contains(t, b.Text, "✅ 可以出發") // Alice 的探險不影響 Bob
}

func TestMachinesPageBuildAutoRanch(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	e.setLevel(pid, 3)
	for item, n := range map[string]int{"wood": 10, "stone": 10, "copper_ore": 5, "gear": 2} {
		e.setInventory(pid, item, n)
	}
	p.goPage("craft")
	p.click("機器")
	contains(t, p.Text, "自動牧場機", "❌齒輪 2/3", "🧺 材料不足", "自動菇房機", "🔒 農場 Lv.12 解鎖")
	if strings.Contains(p.Text, "種子製造機") || strings.Contains(p.Text, "稀有作物培育器") { // 2026-11-29 移除
		t.Fatal(p.Text)
	}
	if slices.Contains(p.options("製作機器"), "auto_ranch") { // 做不出來的機器不放進選單
		t.Fatal(p.options("製作機器"))
	}
	e.setInventory(pid, "gear", 3)
	p.goPage("machines")
	p.choose("製作機器", "auto_ranch")
	contains(t, p.Text, "自動牧場機製作完成", "✅ 啟用中")
	p.click("停用自動牧場機")
	contains(t, p.Text, "自動牧場機已停用", "⏸️ 已停用")
	p.goPage("plots")
	if slices.Contains(p.labels(), "種子製造") { // 農田頁沒有種子製造的入口了
		t.Fatal(p.labels())
	}
	e.checkLedger()
}

func TestMachinesPageCellarSawdustToggle(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	e.setLevel(pid, 12)
	for item, n := range map[string]int{"wood": 20, "herb": 15, "crystal": 5, "ancient_core": 1} {
		e.setInventory(pid, item, n)
	}
	p.goPage("machines")
	if slices.Contains(p.labels(), "自動菇房機：改成不使用木屑") { // 還沒有機器時沒有設定按鈕
		t.Fatal(p.labels())
	}
	p.choose("製作機器", "auto_cellar")
	contains(t, p.Text, "自動菇房機製作完成", "木屑：收成後自動補滿")
	p.click("自動菇房機：改成不使用木屑")
	contains(t, p.Text, "自動菇房機改成只收成", "木屑：不使用（只收成）")
	p.click("自動菇房機：改成自動補木屑")
	contains(t, p.Text, "木屑：收成後自動補滿")
}

func TestMachinesPageProcessorSettings(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	pid := p.panel.playerID
	e.setLevel(pid, 12)
	for item, n := range map[string]int{"stone": 15, "copper_ore": 15, "iron_ore": 10, "machine_core": 1} {
		e.setInventory(pid, item, n)
	}
	p.goPage("machines")
	p.choose("製作機器", "auto_processor")
	contains(t, p.Text, "加工項目：不自動開單", "📦 自動領取")
	p.choose("自動加工機要做什麼", "flour")
	contains(t, p.Text, "還沒建造磨坊")
	p.click("自動加工機：改成不自動領取")
	contains(t, p.Text, "加工項目：麵粉", "📦 不自動領取")
	p.click("自動加工機：改成自動領取")
	contains(t, p.Text, "📦 自動領取", "📉 賠錢也照做")
	p.click("自動加工機：改成賠錢時暫停") // 2026-12-22
	contains(t, p.Text, "📉 賠錢時暫停", "加工項目：麵粉", "📦 自動領取")
	p.click("自動加工機：改成賠錢也照做")
	contains(t, p.Text, "📉 賠錢也照做")
	contains(t, p.Text, "⭐ 只用普通品質")
	p.click("自動加工機：改成各品質都做") // 2026-12-23
	contains(t, p.Text, "⭐ 各品質都做", "加工項目：麵粉")
}

func TestLogPageListsRecentTransactions(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	p.goPage("shop")
	p.choose("選擇要買的商品", "seed:wheat")
	p.click("買 1")
	p.goPage("log")
	contains(t, p.Text, "🧾 ✦ 最近的操作紀錄 ✦", "`-")

	// 超過一頁（10 筆）時分頁，可以往回翻（2026-11-14：原本只顯示 15 筆，一下就被洗掉）
	for i := 0; i < 11; i++ {
		p.goPage("shop")
		p.choose("選擇要買的商品", "seed:wheat")
		p.click("買 1")
	}
	p.goPage("main")
	p.choose("更多功能", "board") // 2026-12-22 紀錄併進排行榜頁
	p.click("紀錄")
	p.button("上一頁（1/2）") // 翻頁按鈕標示目前頁數
	p.click("下一頁")
	p.button("上一頁（2/2）")
	p.goPage("main")
	p.choose("更多功能", "board")
	p.click("紀錄") // 重新進來時回到第 1 頁
	p.button("上一頁（1/2）")
}

// 2026-12-22「更多功能」依使用量排列，較少用的入口併進相關頁面：每個併走的頁面都要能從選單的入口再按一次就到。
func TestMoreMenuMergedPagesReachable(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	level, gold := 20, 1_000_000
	if _, err := e.admin.SetFarmValues(e.ctx, "test", p.panel.playerID, &gold, &level); err != nil {
		t.Fatal(err)
	}
	p.goPage("main")
	if got := p.options("更多功能"); !slices.Equal(got[:3], []string{"cave", "craft", "fishing"}) || len(got) != 19 { // 2026-12-22 +庭院擺設（從農田頁搬過來）；2026-12-23 +作物價格（從販售頁放回來）
		t.Fatal(got)
	}
	for _, c := range [][3]string{{"orders", "藏寶圖", "treasure"}, {"orders", "群組合作訂單", "group_order"}, {"steal", "防守", "defense"},
		{"aid", "參觀農場", "visit"}, {"quests", "群組", "group"}, {"boss", "動物競賽", "race"}, {"board", "紀錄", "log"}} {
		p.goPage("main")
		p.choose("更多功能", c[0])
		p.click(c[1])
		if p.panel.Page != c[2] || strings.Contains(p.Text, "無法顯示") {
			t.Fatalf("%v → %s\n%s", c, p.panel.Page, p.Text)
		}
	}
	p.goPage("main")
	p.click("販售")
	p.click("作物價格")
	if p.panel.Page != "prices" {
		t.Fatal(p.panel.Page)
	}
	// 完整版（電腦）：最近用過的不到 3 個時，用最多人用的補滿
	e.cmds.setMainFull(p.panel.ownerID, true)
	p.panel.recentPages = []string{"town"}
	p.goPage("main")
	for _, label := range []string{"群組小鎮", "山洞", "加工"} {
		if !slices.Contains(p.labels(), label) {
			t.Fatal(label, p.labels())
		}
	}
}

func fmt64(n int64) string { return fmt.Sprint(n) }

// 2026-11-19：總覽待辦區顯示探險隊回來的時間，回來後提示領取並有「前往」按鈕。
func TestOverviewTodoShowsExpedition(t *testing.T) {
	e := setup(t)
	fixedExplore(e)
	p := e.makePlayer(alice, guildA, "玩家")
	p.goPage("main")
	notContains(t, p.Text, "探險隊")
	p.choose("更多功能", "cave")
	p.click("出發：青青草原")
	p.goPage("main")
	contains(t, p.Text, "⛰️ 探險隊（青青草原）回來 <t:")
	e.clock.Advance((9 * time.Hour).Seconds())
	p.goPage("main")
	contains(t, p.Text, "探險隊從青青草原回來了，可以領取獎勵")
	p.click("領探險獎勵")
	contains(t, p.Text, "領取探險獎勵")
}

// 2026-11-19：加工頁的「📋 售價表」列出所有加工品（含還沒建造的設施）。
func TestCraftPriceTable(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	p.goPage("craft")
	p.click("售價表")
	contains(t, p.Text, "加工品售價表", "磨坊", "乳品工坊", "🔒 未建造", "起司", "草莓蛋糕", "綜合果醬", "本期市場消息", "售價每 3 天變一次") // 售價浮動，📈／📉 不固定
	p.click("回加工")
	contains(t, p.Text, "設施狀態")
}

// 領過的任務獎勵不再列在領取選單（2026-11-21 使用者回報：領完沒有消失）。
func TestClaimedQuestLeavesClaimMenu(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "玩家")
	gid := e.scalar("SELECT home_group_id FROM farms WHERE player_id = $1", p.panel.playerID).(int64)
	now := e.clock.Now()
	if _, err := e.admin.CreateQuest(e.ctx, "admin", services.NewQuest{GroupID: gid, Name: "收成任務", QuestType: "harvest", Target: 1,
		RewardMode: "fixed", RewardType: "gold", RewardAmount: 100, StartsAt: now.Add(-time.Minute), EndsAt: now.Add(24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	e.waterWheat(p)
	e.clock.Advance(61)
	p.goPage("plots")
	p.click("全部收成")
	p.goPage("quests")
	contains(t, p.Text, "有 1 個任務獎勵可以領")
	opts := p.options("領取任務獎勵")
	if len(opts) != 1 {
		t.Fatal(opts)
	}
	p.choose("領取任務獎勵", opts[0])
	contains(t, p.Text, "已領取任務")
	p.goPage("quests")
	contains(t, p.Text, "✅ 已領取：100 金幣")
	notContains(t, p.Text, "任務獎勵可以領")
	if got := p.options("領取任務獎勵"); len(got) != 0 {
		t.Fatal(got)
	}
}

// 2026-12-26 使用者反映：農場改名後，有些地方還是顯示舊名字（註冊時的玩家名稱）。改名後給別人看的名字都要是新的農場名稱。
func TestRenamedFarmShowsNewNameEverywhere(t *testing.T) {
	e := setup(t)
	a := e.makePlayer(alice, guildA, "Alice")
	b := e.makePlayer(bob, guildA, "舊名字")
	if _, err := e.admin.RenameFarm(e.ctx, b.panel.playerID, "星空牧場"); err != nil {
		t.Fatal(err)
	}
	b.goPage("main")
	contains(t, b.Text, "🌾 ✦ 星空牧場 ✦")
	notContains(t, b.Text, "舊名字")
	b.goPage("group")
	contains(t, b.Text, "**星空牧場** Lv")
	notContains(t, b.Text, "舊名字")

	e.waterWheat(b)
	e.clock.Advance(61)
	a.goPage("steal")
	contains(t, a.Text, "🥷 **星空牧場**　小麥")
	notContains(t, a.Text, "舊名字")
	if o := a.selectMenu("選擇玩家").Options[0]; o.Label != "星空牧場" || !strings.Contains(o.Description, "👤 舊名字") { // 說明附玩家名稱，方便認人
		t.Fatalf("%+v", o)
	}
	a.choose("選擇玩家", fmt64(b.panel.playerID))
	contains(t, a.Text, "偷菜｜星空牧場", "👤 **舊名字**")
	a.choose("選擇要偷哪一格", "1|1")
	contains(t, a.Text, "成功從 星空牧場 的第 1 格偷走")
	if n := e.scalar("SELECT count(*) FROM game_transactions WHERE description LIKE '%舊名字%' AND event_type IN ('steal', 'stolen', 'steal_blocked')"); n != int64(0) {
		t.Fatal(n)
	}

	a.goPage("aid")
	if o := a.selectMenu("選擇要送禮或幫忙的玩家").Options[0]; o.Label != "星空牧場" {
		t.Fatalf("%+v", o)
	}
}
