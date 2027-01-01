package bot

// 子面板第三部分（第 5 階段第 7 批）：tests/test_discord_fishing.py 全部、tests/test_fishing_guard.py 的
// test_panel_shows_check_and_fixed_fight_buttons，以及 tests/test_world_boss.py 的 test_panel_fish_multi_select_donates_all。

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	wb "farmgm/internal/game/worldboss"
	"farmgm/internal/services"
)

var bambooRod = fishing.Effects{"reel_power": 10, "control_pct": 0}

// allIn Python ALL_IN：基礎成功率 100%、反應時間 15 秒。
func (e *botEnv) allIn() {
	e.t.Helper()
	s := fishing.DefaultSettings()
	s.BaseSuccessPct, s.ReactionSeconds = 100, 15
	data, _ := json.Marshal(s)
	raw, err := featurecfg.Decode(data)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.admin.UpdateFishingSettings(e.ctx, "test", raw); err != nil {
		e.t.Fatal(err)
	}
}

// fisher Python fisher：金幣 50,000、農場 Lv10；測試不等真實時間（關閉自動更新）。
func (e *botEnv) fisher(user, name string) *player {
	e.t.Helper()
	p := e.makePlayer(user, guildA, name)
	p.panel.fishTimersEnabled = false
	gold, level := 50_000, 10
	must[services.FarmValues](e.t)(e.admin.SetFarmValues(e.ctx, "test", p.panel.playerID, &gold, &level))
	return p
}

// fishShop 打開釣具商店的魚餌頁，或魚竿、魚線頁。
func (p *player) fishShop(bait bool) {
	p.e.t.Helper()
	p.goPage("fish_shop")
	title, button := "釣具商店｜魚竿、魚線", "魚竿、魚線"
	if bait {
		title, button = "釣具商店｜魚餌", "魚餌"
	}
	if !strings.Contains(p.Text, title) {
		p.click(button)
	}
	contains(p.e.t, p.Text, title)
}

func (p *player) buyGear(code string, quantity int) {
	p.e.t.Helper()
	p.fishShop(strings.HasSuffix(code, "_bait") || strings.HasPrefix(code, "lure_"))
	p.choose("選擇要買的", "fish:"+code)
	if quantity == 0 {
		p.click("確認購買")
	} else {
		p.click(fmt.Sprintf("買 %d", quantity))
	}
	notContains(p.e.t, p.Text, "❌", "無法完成")
}

func (p *player) readyToFish() {
	p.buyGear("bamboo_rod", 0)
	p.buyGear("basic_line", 0)
	p.buyGear("worm_bait", 10)
}

func (e *botEnv) fishState(pid int64) services.FishingView {
	e.t.Helper()
	v := must[*services.FishingView](e.t)(e.admin.FishingState(e.ctx, pid))
	if v == nil {
		e.t.Fatal("沒有釣魚狀態")
	}
	return *v
}

// fightUntilDone 依畫面的 💬 提示操作，直到釣魚結束。
func (e *botEnv) fightUntilDone(p *player) services.FishingView {
	e.t.Helper()
	for range 200 {
		v := e.fishState(p.panel.playerID)
		if v.Phase != "fighting" {
			return v
		}
		action := fishing.SmartAction(v.PolicyState(), fishing.Difficulty{}, bambooRod)
		if action == "reel" && len(v.FinishOptions) > 0 { // 最後 1 下：收線按鈕換成收尾（第 7 批），用一定上岸的抄網／魚鉤叉
			p.click(fishing.FinishNames[v.FinishOptions[0]])
		} else {
			p.click(fishing.ActionNames[action])
		}
		e.clock.Advance(1)
	}
	e.t.Fatal("沒有結束")
	return services.FishingView{}
}

// landByService 直接以服務釣起一條魚（Python 測試中的 start → hook → smart_action 迴圈）；無故脫鉤（隨機）時重釣。
func (e *botEnv) landByService(pid int64) services.FishingView {
	e.t.Helper()
	var v services.FishingView
	for range 5 {
		v = must[services.FishingView](e.t)(e.admin.StartFishing(e.ctx, pid))
		e.clock.Set(v.BiteAt)
		v = must[services.FishingView](e.t)(e.admin.HookFish(e.ctx, pid, v.ID))
		for v.Phase == "fighting" {
			v = must[services.FishingView](e.t)(e.admin.FishingAction(e.ctx, pid, v.ID,
				fishing.SmartAction(v.PolicyState(), fishing.Difficulty{}, bambooRod), v.Turn))
		}
		if v.Status != "slipped" {
			break
		}
	}
	if v.Status != "landed" {
		e.t.Fatal(v.Status)
	}
	return v
}

func TestFishShopHasTwoTabsAndGearAffectsOverview(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "玩家")
	p.goPage("shop")
	p.button("種子") // 商店分類合成一排：種子／道具／工具與倉庫／釣具商店／特賣與升級
	p.button("釣具商店")
	contains(t, p.Text, "種子") // 原本的商品仍在
	p.click("釣具商店")
	contains(t, p.Text, "竹製魚竿", "傳說魚竿")
	for _, line := range strings.Split(p.Text, "\n") { // Lv.10：只有 Lv.12 的深海魚竿、鐵板假餌還鎖著（2026-12-21 第 7 批）
		if strings.Contains(line, "🔒") && !strings.Contains(line, "12") {
			t.Fatalf("Lv.10 不應鎖住：%s\n%s", line, p.Text)
		}
	}
	p.readyToFish()
	p.goPage("fishing")
	contains(t, p.Text, "竹製魚竿", "普通魚線", "**10** 個", "準備釣魚")
	p.fishShop(true)
	contains(t, p.Text, "蚯蚓")
	p.click("種子")
	contains(t, p.Text, "農場商店", "種子")
}

func TestMainMenuHasFishingEntry(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "玩家")
	p.goPage("main")
	p.choose("更多功能", "fishing")
	contains(t, p.Text, "釣魚中心", "尚未裝備")
}

func TestFullFishingFlowSellAndShare(t *testing.T) {
	e := setup(t)
	e.allIn()
	p := e.fisher(alice, "玩家")
	pid := p.panel.playerID
	p.readyToFish()
	p.goPage("fishing")
	p.click("開始釣魚")
	contains(t, p.Text, "你已經拋出魚竿", "水面很平靜", "沉下去")
	if p.button("拉竿").Disabled { // 第 6 批：等上鉤時也能拉竿（拉太早會嚇跑魚）
		t.Fatal("等魚上鉤時拉竿可以按")
	}
	v := e.fishState(pid)
	e.clock.Set(v.BiteAt)
	e.clock.Advance(0.5)
	p.goPage("fish_game")
	contains(t, p.Text, "魚上鉤了")
	if p.button("拉竿").Disabled {
		t.Fatal("拉竿應可按")
	}
	p.click("拉竿")
	contains(t, p.Text, "正在與魚搏鬥", "級的魚", "🪢") // 面板精簡（2026-12-21）：拿掉魚的體力、回合數；2026-12-24 拿掉距離
	notContains(t, p.Text, "魚的體力", "回合", "📏")
	// 收竿放棄要按第二次（2026-12-24）：第一次只換成「確定放棄」，做別的操作就取消
	p.click("收竿放棄")
	contains(t, p.Text, "正在與魚搏鬥", "再按一次")
	if s := e.fishState(pid).Status; s != "fighting" {
		t.Fatal("按一次不能放棄", s)
	}
	p.button("確定放棄")
	p.goPage("fish_game")
	p.button("收竿放棄")
	reel := "收線"
	if v := e.fishState(pid); len(v.FinishOptions) > 0 { // 只要拉 1 下的魚：一開始就是收尾按鈕（第 7 批）
		reel = fishing.FinishNames[v.FinishOptions[0]]
	}
	for _, l := range []string{reel, "直接拉起", "放線", "等待"}[:4] {
		if l == "直接拉起" && reel == "收線" {
			continue
		}
		p.button(l)
	}
	result := e.fightUntilDone(p)
	if result.Status != "landed" {
		t.Fatal(result.Status)
	}
	contains(t, p.Text, "釣到了", "⚖️", "💰")
	// 結算畫面：剩餘魚餌與魚簍容量（這隻魚已算進魚簍）
	o := must[services.FishingOverview](t)(e.admin.FishingOverview(e.ctx, pid))
	if o.Basket != 1 {
		t.Fatal(o.Basket)
	}
	contains(t, p.Text, fmt.Sprintf("剩 **%d**", o.BaitQuantity), fmt.Sprintf("🧺 魚簍 **1 / %d**", o.BasketCapacity))
	// 分享到頻道：公開訊息，魚不會消失
	share := p.click("分享到頻道")
	var card *uiEntryText
	for _, en := range share.Entries() {
		if en.Kind == "followup" {
			if en.Message.Ephemeral {
				t.Fatal("分享應是公開訊息")
			}
			card = &uiEntryText{en.Text()}
		}
	}
	if card == nil {
		t.Fatal("沒有分享訊息")
	}
	contains(t, card.text, result.Fish.Name, "價值")
	if strings.Contains(card.text, "捕獲玩家") {
		t.Fatal("玩家名稱已在標題，內文不該重複")
	}
	contains(t, p.Text, "已分享到這個頻道")
	// 冷卻中再分享：只提示，不會再發公開訊息
	again := p.click("分享到頻道")
	for _, en := range again.Entries() {
		if en.Kind == "followup" && !en.Message.Ephemeral {
			t.Fatal("冷卻中不應再發公開訊息")
		}
	}
	contains(t, p.Text, "剛剛才分享過")
	// 魚簍：單獨出售需要確認
	p.goPage("fish_basket")
	contains(t, p.Text, result.Fish.Name, "1 / 20")
	p.choose("選魚", fmt.Sprint(result.Fish.ID))
	p.click("出售")
	contains(t, p.Text, "再按一次")
	p.button("確認出售")
	gold := e.gold(pid)
	p.click("確認出售")
	if g := e.gold(pid); g != gold+result.Fish.Price {
		t.Fatal(g, gold)
	}
	contains(t, p.Text, "0 / 20")
	e.checkLedger()
}

type uiEntryText struct{ text string }

func TestFishMultiSelectAndSellAllNeedConfirmation(t *testing.T) {
	e := setup(t)
	e.allIn()
	p := e.fisher(alice, "玩家")
	pid := p.panel.playerID
	p.readyToFish()
	for range 3 {
		e.landByService(pid)
	}
	basket := must[services.FishBasket](t)(e.admin.FishBasket(e.ctx, pid)).Fish
	if len(basket) != 3 {
		t.Fatal(len(basket))
	}
	p.goPage("fish_basket")
	p.chooseMany("選魚", []string{fmt.Sprint(basket[0].ID), fmt.Sprint(basket[1].ID)})
	contains(t, p.Text, "確認出售")
	if !slices.ContainsFunc(p.labels(), func(l string) bool { return strings.HasPrefix(l, "確認出售 2 隻") }) {
		t.Fatal(p.labels())
	}
	p.click("確認出售 2 隻")
	if n := len(must[services.FishBasket](t)(e.admin.FishBasket(e.ctx, pid)).Fish); n != 1 {
		t.Fatal(n)
	}
	p.click("全部出售")
	contains(t, p.Text, "再按一次")
	p.click("確認全部出售")
	if n := len(must[services.FishBasket](t)(e.admin.FishBasket(e.ctx, pid)).Fish); n != 0 {
		t.Fatal(n)
	}
	e.checkLedger()
}

func TestMissedBiteShowsFailure(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "玩家")
	p.readyToFish()
	p.goPage("fishing")
	p.click("開始釣魚")
	v := e.fishState(p.panel.playerID)
	e.clock.Set(v.ReactDeadline)
	e.clock.Advance(10)
	p.goPage("fish_game")
	contains(t, p.Text, "沒有及時拉竿", "🪱", "剩", "魚簍") // 沒釣到也顯示剩餘資源
	p.button("再釣一次")
	p.click("釣具商店") // 2026-11-19：結算畫面可以直接去釣具商店
	contains(t, p.Text, "釣具商店")
}

func TestFishDoubleClickDoesNotRepeatAction(t *testing.T) {
	e := setup(t)
	e.allIn()
	p := e.fisher(alice, "玩家")
	pid := p.panel.playerID
	p.readyToFish()
	v := must[services.FishingView](t)(e.admin.StartFishing(e.ctx, pid))
	e.clock.Set(v.BiteAt)
	p.goPage("fish_game")
	p.click("拉竿")
	oldWait := p.button("等待")
	p.click("等待")
	if s := e.fishState(pid); s.Turn != 1 {
		t.Fatal(s.Turn)
	}
	// 舊畫面上的同一個按鈕再按一次：Go 重繪後舊的 custom_id 已失效，不會執行；
	// 另外直接以舊回合呼叫一次（Python 的情況：回呼仍在），服務層回傳 stale，畫面提示已處理過
	it := p.interaction()
	e.cmds.Registry.DispatchComponent(e.ctx, it, oldWait.CustomID(), nil)
	if err := oldWait.OnClick(e.ctx, it); err != nil {
		t.Fatal(err)
	}
	p.update(it)
	if s := e.fishState(pid); s.Turn != 1 {
		t.Fatal(s.Turn)
	}
	contains(t, p.Text, "已經處理過了")
}

func TestOtherPlayerCannotUseMyFishingPanel(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "玩家")
	p.goPage("fishing")
	intruder := &player{e: e, user: bob, guild: guildA, name: "壞人", panel: p.panel}
	if p.panel.interactionCheck(e.ctx, intruder.interaction()) {
		t.Fatal("別人不能操作")
	}
}

func TestFishingPagesRenderWithinComponentLimits(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "玩家")
	for _, page := range []string{"fishing", "fish_shop", "fish_basket", "fish_codex", "fish_rank"} {
		p.goPage(page)
		notContains(t, p.Text, "無法顯示")
		width := map[int]int{}
		for _, it := range p.panel.View.Items() {
			if it.ItemRow() > 4 {
				t.Fatal(page, it.ItemRow())
			}
			if _, ok := it.(*ui.Select); ok {
				width[it.ItemRow()] += 5
			} else {
				width[it.ItemRow()]++
			}
		}
		for row, w := range width {
			if w > 5 {
				t.Fatal(page, row, w)
			}
		}
	}
}

func TestFishCodexAndRankPages(t *testing.T) {
	e := setup(t)
	e.allIn()
	p := e.fisher(alice, "玩家")
	pid := p.panel.playerID
	p.readyToFish()
	v := must[services.FishingView](t)(e.admin.StartFishing(e.ctx, pid))
	e.clock.Set(v.BiteAt)
	must[services.FishingView](t)(e.admin.HookFish(e.ctx, pid, v.ID))
	p.goPage("fish_game")
	result := e.fightUntilDone(p)
	p.goPage("fish_codex")
	contains(t, p.Text, "已發現 **1 /", result.Fish.Name, "❓")
	p.goPage("fish_rank")
	contains(t, p.Text, "本伺服器", "玩家")
	p.click("看全部玩家")
	contains(t, p.Text, "全部玩家")
}

func TestAutoRefreshDoesNotRepeatForSamePastDeadline(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "玩家")
	panel := p.panel
	panel.fishTimersEnabled, panel.Page = true, "fish_game"
	past := time.Now().Add(-10 * time.Second)
	panel.fishDue = &fishDue{past, 0}
	panel.scheduleFishTimer(p.interaction())
	first := panel.fishTimer
	if first == nil {
		t.Fatal("第一次應排定自動更新")
	}
	first.Stop() // 測試不真的更新畫面
	panel.fishTimer = nil
	panel.fishDue = &fishDue{past, 0}
	panel.scheduleFishTimer(p.interaction())
	if panel.fishTimer != nil {
		t.Fatal("同一個過去的期限不應再排定")
	}
}

func TestAutoRefreshUpdatesFishGameWhenBiteArrives(t *testing.T) {
	// Go 版：計時器到期時經 Registry.RunFor 重繪釣魚畫面（真實時間，期限設在 50 毫秒後）
	e := setup(t)
	e.allIn()
	p := e.fisher(alice, "玩家")
	p.readyToFish()
	p.goPage("fishing")
	p.click("開始釣魚")
	panel := p.panel
	panel.fishTimersEnabled = true
	done := make(chan struct{})
	it := p.interaction()
	e.cmds.Registry.RunFor(e.ctx, it, panel.View, func(ctx context.Context) error {
		panel.fishDue = &fishDue{time.Now().Add(50 * time.Millisecond), 0}
		panel.scheduleFishTimer(it)
		return nil
	})
	go func() {
		for range 200 {
			time.Sleep(10 * time.Millisecond)
			n := 0
			for _, en := range it.Entries() {
				if en.Kind == "edit" {
					n++
				}
			}
			if n > 0 {
				close(done)
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("沒有自動更新")
	}
	e.cmds.Registry.RunFor(e.ctx, p.interaction(), panel.View, func(context.Context) error {
		panel.cancelFishTimer()
		return nil
	})
}

func TestPanelShowsCheckAndFixedFightButtons(t *testing.T) {
	e := setup(t)
	old := fishing.GuardEnabled
	fishing.GuardEnabled = true // Python test_fishing_guard.py 的 fixture 開啟防腳本
	t.Cleanup(func() { fishing.GuardEnabled = old })
	p := e.makePlayer(alice, guildA, "玩家")
	p.panel.fishTimersEnabled = false
	pid := p.panel.playerID
	e.allIn()
	e.setGold(pid, 10_000)
	for _, g := range []struct {
		code string
		q    int
	}{{"bamboo_rod", 1}, {"basic_line", 1}, {"worm_bait", 30}} {
		must[services.ActionResult](t)(e.admin.BuyFishingGear(e.ctx, pid, g.code, g.q))
	}
	// 拉扯畫面：五個操作的位置固定，不會交換
	for range 12 {
		v := must[services.FishingView](t)(e.admin.StartFishing(e.ctx, pid))
		e.clock.Set(v.BiteAt)
		e.clock.Advance(1)
		must[services.FishingView](t)(e.admin.HookFish(e.ctx, pid, v.ID))
		p.goPage("fish_game")
		if got := p.labels()[:5]; !slices.Equal(got, []string{"收線", "放線", "等待", "左壓", "右壓"}) {
			t.Fatal(got)
		}
		must[services.FishingView](t)(e.admin.GiveUpFishing(e.ctx, pid, v.ID))
	}
	// 人機確認畫面：題目與 emoji 按鈕；按對就拋竿
	e.exec("UPDATE fishing_guards SET casts_since_check = check_after")
	p.goPage("fishing")
	p.click("開始釣魚")
	contains(t, p.Text, "人機確認")
	answer, _ := e.scalar("SELECT challenge->>'answer' FROM fishing_guards").(string)
	creature := fishing.GuardCreatures[answer]
	contains(t, p.Text, creature.Name)
	var target *ui.Button
	for _, b := range p.panel.View.Buttons() {
		if b.Emoji == creature.Emoji {
			target = b
		}
	}
	if target == nil {
		t.Fatal("找不到答案按鈕")
	}
	it := p.interaction()
	e.cmds.Registry.DispatchComponent(e.ctx, it, target.CustomID(), nil)
	p.update(it)
	contains(t, p.Text, "你已經拋出魚竿")
}

func TestPanelBossFishMultiSelectDonatesAll(t *testing.T) {
	// 漁獲用勾選：勾選的魚種全部捐出，一次確認；連點確認只捐一次，取消不扣。
	e := setup(t)
	e.allIn()
	p := e.makePlayer(alice, guildA, "玩家")
	p.panel.fishTimersEnabled = false
	pid := p.panel.playerID
	e.setGold(pid, 5000)
	for _, g := range []struct {
		code string
		q    int
	}{{"bamboo_rod", 1}, {"basic_line", 1}, {"worm_bait", 5}} {
		must[services.ActionResult](t)(e.admin.BuyFishingGear(e.ctx, pid, g.code, g.q))
	}
	var caught []services.FishingView
	for range 4 {
		caught = append(caught, e.landByService(pid))
	}
	gid := e.groupOf(guildA)
	eid := e.makeBoss(gid, false)
	p.choose("更多功能", "boss")
	p.click("進入深淵魔龍")
	p.click("捐獻物資")
	p.choose("捐獻類別", "fish")
	contains(t, p.Text, "勾選要捐的魚種")
	values := p.options("勾選要全部捐出的魚種")
	if len(values) == 0 {
		t.Fatal("沒有魚種")
	}
	p.chooseMany("勾選要全部捐出的魚種", values) // 全部勾選
	contains(t, p.Text, "確認捐獻以下", "共 4 隻")
	p.click("取消")
	contains(t, p.Text, "沒有扣除任何物品")
	if n := e.scalar("SELECT count(*) FROM farm_fish WHERE donated_at IS NOT NULL"); n != int64(0) {
		t.Fatal(n)
	}
	p.choose("捐獻類別", "fish")
	p.chooseMany("勾選要全部捐出的魚種", values)
	confirm := p.button("確認捐獻")
	first, second := p.interaction(), p.interaction()
	e.cmds.Registry.DispatchComponent(e.ctx, first, confirm.CustomID(), nil)
	e.cmds.Registry.DispatchComponent(e.ctx, second, confirm.CustomID(), nil) // 舊畫面上的同一個按鈕再按一次
	p.update(first)
	expected := 0
	for _, c := range caught { // 2026-12-21 釣魚深化：原價 ÷（10 × 釣點係數 × 1.3）
		q := func(col string) int {
			return int(e.scalar("SELECT "+col+"::bigint FROM fish_types WHERE code = $1", c.Fish.Code).(int64))
		}
		base := fishing.FishPrice(q("min_price"), q("max_price"), q("min_weight_g"), q("max_weight_g"), c.Fish.WeightG)
		expected += wb.FishPoints(base, 10, q("spot"))
	}
	if n := e.scalar("SELECT count(*) FROM farm_fish WHERE donated_at IS NOT NULL"); n != int64(4) {
		t.Fatal(n)
	}
	if n := e.scalar("SELECT count(*) FROM world_boss_contributions"); n != int64(len(values)) {
		t.Fatal(n)
	}
	if v := must[*services.BossView](t)(e.admin.BossCurrent(e.ctx, &gid, pid, &eid)); v.Me.Points != expected {
		t.Fatal(v.Me.Points, expected)
	}
	if opts := must[[]services.BossDonationOption](t)(e.admin.BossDonationOptions(e.ctx, &gid, pid, eid, "fish")); len(opts) != 0 {
		t.Fatal(opts)
	}
}

// 收竿放棄按兩次才會放棄（2026-12-24）。
func TestGiveUpNeedsSecondClick(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "玩家")
	pid := p.panel.playerID
	p.readyToFish()
	p.goPage("fishing")
	p.click("開始釣魚")
	p.click("收竿放棄")
	contains(t, p.Text, "你已經拋出魚竿", "再按一次")
	p.click("確定放棄")
	contains(t, p.Text, "你收起魚竿")
	if s := e.fishState(pid).Status; s != "abandoned" {
		t.Fatal(s)
	}
	// 釣魚中心可以關掉確認：按一次就放棄；再打開又要按兩次
	p.goPage("fishing")
	p.click("放棄要確認：開")
	contains(t, p.Text, "按一次就放棄")
	p.button("放棄要確認：關")
	p.click("開始釣魚")
	p.click("收竿放棄")
	contains(t, p.Text, "你收起魚竿")
	notContains(t, p.Text, "再按一次")
	if s := e.fishState(pid).Status; s != "abandoned" {
		t.Fatal(s)
	}
	p.goPage("fishing")
	p.click("放棄要確認：關")
	contains(t, p.Text, "按兩次確認")
	p.click("開始釣魚")
	p.click("收竿放棄")
	contains(t, p.Text, "你已經拋出魚竿", "再按一次")
	if s := e.fishState(pid).Status; s != "casting" {
		t.Fatal(s)
	}
}

// 2026-12-26 使用者要求：魚餌和魚竿、魚線分開買。還沒有釣具時先看魚竿、魚線，都有了就先看魚餌；換頁時取消選取的商品。
func TestFishShopSplitsBaitAndGear(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "玩家")
	kinds := func() string {
		e.t.Helper()
		var out []string
		s := p.selectMenu("選擇要買的")
		if s == nil {
			t.Fatal(p.labels())
		}
		for _, o := range s.Options {
			if kind, _, _ := strings.Cut(o.Description, "｜"); !slices.Contains(out, kind) {
				out = append(out, kind)
			}
		}
		return strings.Join(out, "、")
	}
	p.goPage("fish_shop") // 新手：先買魚竿、魚線
	contains(t, p.Text, "釣具商店｜魚竿、魚線", "竹製魚竿", "普通魚線")
	if got := kinds(); got != "魚竿、魚線" {
		t.Fatal(got)
	}
	p.choose("選擇要買的魚竿、魚線", "fish:bamboo_rod")
	p.click("魚餌") // 換頁：取消選取
	contains(t, p.Text, "釣具商店｜魚餌")
	notContains(t, p.Text, "已選擇", "竹製魚竿")
	if got := kinds(); got != "魚餌" {
		t.Fatal(got)
	}
	p.buyGear("bamboo_rod", 0)
	p.buyGear("basic_line", 0)
	p.goPage("fish_shop") // 魚竿、魚線都有了：直接看魚餌
	contains(t, p.Text, "釣具商店｜魚餌")
	p.choose("選擇要買的魚餌", "fish:worm_bait")
	p.click("買 10")
	contains(t, p.Text, "釣具商店｜魚餌", "已選擇") // 買完留在同一頁、保留選取，可以接著買
	// 手機上選了商品之後，兩頁都排得下，換頁按鈕還在
	e.cmds.PhoneButtons = true
	defer func() { e.cmds.PhoneButtons = false }()
	for _, bait := range []bool{true, false} {
		p.fishShop(bait)
		code := "fish:legendary_rod"
		if bait {
			code = "fish:worm_bait"
		}
		if s := p.selectMenu("選擇要買的"); !slices.ContainsFunc(s.Options, func(o ui.SelectOption) bool { return o.Value == code }) {
			code = s.Options[0].Value
		}
		p.choose("選擇要買的", code)
		if n := len(p.panel.View.Rows()); n > ui.MaxRows {
			t.Fatal(n, p.labels())
		}
		if !slices.ContainsFunc(p.panel.View.Buttons(), func(b *ui.Button) bool {
			return b.Emoji == fishing.GearKindEmoji["rod"] && bait || b.Emoji == fishing.GearKindEmoji["bait"] && !bait
		}) {
			t.Fatal("換頁按鈕不見了", p.labels())
		}
	}
}

// addFish 直接放幾隻魚進魚簍，回傳 ID（依放入順序）。
func (e *botEnv) addFish(pid int64, rarity string, prices ...int) []int64 {
	e.t.Helper()
	var ids []int64
	for _, price := range prices {
		ids = append(ids, e.scalar(`INSERT INTO farm_fish (farm_id, fish_code, rarity, weight_g, price, caught_at)
			SELECT id, 'loach', $2, 10, $3, now() FROM farms WHERE player_id = $1 RETURNING id`, pid, rarity, price).(int64))
	}
	return ids
}

// TestFishSellByRarity 魚簍依稀有度一次賣（2026-12-29）：可複選、跨頁、要按確認，沒勾到的稀有度留著。
func TestFishSellByRarity(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "玩家")
	pid := p.panel.playerID
	epics := e.addFish(pid, "epic", 900, 800)
	rares := e.addFish(pid, "rare", 300, 200, 100)
	var prices []int
	for i := range 30 { // 超過一頁（25 隻）
		prices = append(prices, 10+i)
	}
	e.addFish(pid, "common", prices...)
	left := func() map[string]int {
		out := map[string]int{}
		for _, f := range must[services.FishBasket](t)(e.admin.FishBasket(e.ctx, pid)).Fish {
			out[f.Rarity]++
		}
		return out
	}
	p.goPage("fish_basket")
	if got := p.options("依稀有度一次賣"); !slices.Equal(got, []string{"common", "rare", "epic"}) { // 沒有傳說魚就不列
		t.Fatal(got)
	}
	if o := p.selectMenu("依稀有度一次賣").Options[1]; o.Label != "所有稀有魚（3 隻）" || o.Description != "共 600 金" {
		t.Fatalf("%+v", o)
	}
	p.button("全部出售")

	// 勾普通、稀有：還沒賣，列出數量、總價和剩下幾隻；這時沒有「全部出售」，避免按錯
	p.chooseMany("依稀有度一次賣", []string{"common", "rare"})
	total := 600
	for _, x := range prices {
		total += x
	}
	contains(t, p.Text, "確認出售", "共 **33** 隻，**1,335** 金幣", "賣完魚簍剩 2 隻", "還有 23 隻比較便宜的")
	if total != 1335 || left()["common"] != 30 {
		t.Fatal(total, left())
	}
	if labels := strings.Join(p.labels(), ","); strings.Contains(labels, "全部出售") {
		t.Fatal(labels)
	}
	picked := func() (out []string) {
		for _, o := range p.selectMenu("依稀有度一次賣").Options {
			if o.Default {
				out = append(out, o.Value)
			}
		}
		return out
	}
	if got := picked(); !slices.Equal(got, []string{"common", "rare"}) {
		t.Fatal(got)
	}

	// 翻頁保留勾選；在第 1 頁把一隻稀有魚取消，第 2 頁的勾選不受影響
	p.click("下一頁")
	contains(t, p.Text, "共 **33** 隻")
	p.click("上一頁")
	var keep []string
	for _, o := range p.selectMenu("選魚").Options {
		if o.Default && o.Value != fmt.Sprint(rares[0]) {
			keep = append(keep, o.Value)
		}
	}
	p.chooseMany("選魚", keep)
	contains(t, p.Text, "共 **32** 隻，**1,035** 金幣")
	if got := picked(); !slices.Equal(got, []string{"common"}) {
		t.Fatal(got)
	}

	gold := e.gold(pid)
	p.click("確認出售 32 隻")
	if got := left(); got["common"] != 0 || got["rare"] != 1 || got["epic"] != 2 {
		t.Fatal(got)
	}
	if g := e.gold(pid); g != gold+1035 {
		t.Fatal(g, gold)
	}

	// 全部取消勾選就回到原本的畫面；沒有勾選時選 1 隻照舊打開那隻魚
	p.chooseMany("依稀有度一次賣", []string{"epic"})
	contains(t, p.Text, "共 **2** 隻")
	if !p.selectMenu("依稀有度一次賣").AllowNone {
		t.Fatal("勾選後要能全部取消")
	}
	p.chooseMany("依稀有度一次賣", nil)
	notContains(t, p.Text, "確認出售")
	p.button("全部出售")
	p.choose("選魚", fmt.Sprint(epics[0]))
	if p.panel.Page != "fish_detail" {
		t.Fatal(p.panel.Page)
	}
	if got := left(); got["epic"] != 2 {
		t.Fatal(got)
	}
	e.checkLedger()
}

// TestPondStartsFishing 魚塘可以直接拋下一竿（2026-12-29）；還在釣就回到那一竿。
func TestPondStartsFishing(t *testing.T) {
	e := setup(t)
	e.allIn()
	p := e.fisher(alice, "玩家")
	pid := p.panel.playerID
	p.readyToFish()
	if _, err := e.admin.BuildPond(e.ctx, pid); err != nil {
		t.Fatal(err)
	}
	p.goPage("pond")
	p.click("開始釣魚")
	v := e.fishState(pid)
	if p.panel.Page != "fish_game" || v.Phase != "waiting" {
		t.Fatal(p.panel.Page, v.Phase)
	}
	p.goPage("pond")
	p.click("開始釣魚")
	if again := e.fishState(pid); p.panel.Page != "fish_game" || again.ID != v.ID {
		t.Fatal("要回到同一竿", p.panel.Page, again.ID, v.ID)
	}
	notContains(t, p.Text, "❌", "已經在釣魚")
	// 正在確認出售魚塘的魚時不放「開始釣魚」
	id := e.addFish(pid, "rare", 100)[0]
	if _, err := e.admin.PutFishInPond(e.ctx, pid, []int64{id}); err != nil {
		t.Fatal(err)
	}
	p.goPage("pond")
	p.chooseMany("選魚塘裡的魚出售", []string{fmt.Sprint(id)})
	if labels := strings.Join(p.labels(), ","); strings.Contains(labels, "開始釣魚") {
		t.Fatal(labels)
	}
	p.click("取消")
	p.button("開始釣魚")
}

// TestPondPutPaged 魚簍超過 25 隻時，魚塘頁有「魚簍上一頁／下一頁」按鈕，每一隻都選得到；魚塘滿了、名額滿了、
// 魚簍空的時候放魚選單留在原位並說明原因（2027-01-01 玩家反映）。
func TestPondPutPaged(t *testing.T) {
	e := setup(t)
	e.allIn()
	p := e.fisher(alice, "玩家")
	pid := p.panel.playerID
	if _, err := e.admin.BuildPond(e.ctx, pid); err != nil { // Lv.1：10 隻，史詩魚 2 隻
		t.Fatal(err)
	}
	const menu = "從魚簍放魚進魚塘"
	labels := func() string { return strings.Join(p.labels(), ",") }
	disabled := func(why string) {
		t.Helper()
		s := p.selectMenu(why)
		if s == nil || !s.Disabled || s.Row != 0 || len(s.Options) != 1 {
			t.Fatalf("%s：%+v", why, s)
		}
		notContains(t, labels(), "魚簍下一頁")
	}
	p.goPage("pond")
	disabled("魚簍是空的")

	var prices []int
	for i := range 25 {
		prices = append(prices, 10+i)
	}
	all := e.addFish(pid, "common", prices...)
	p.goPage("pond")
	if got := p.options(menu); len(got) != 25 { // 剛好 25 隻一頁放得下，不用翻頁
		t.Fatal(got)
	}
	notContains(t, labels(), "魚簍下一頁")
	p.button("重新整理")
	p.button("釣具商店")
	all = append(all, e.addFish(pid, "common", append(prices, 1, 2, 3, 4, 5)...)...)

	p.goPage("pond")
	seen := map[string]bool{}
	for page := 1; page <= 3; page++ { // 55 隻 = 25＋25＋5
		got := p.options(menu)
		if holder := p.selectMenu(menu).Placeholder; !strings.Contains(holder, fmt.Sprintf("還有 10 個位子，第 %d/3 頁", page)) || len(got) > ui.MaxOptions {
			t.Fatal(holder, len(got))
		}
		for _, v := range got {
			seen[v] = true
		}
		if page < 3 {
			p.click("魚簍下一頁")
		}
	}
	if len(seen) != len(all) {
		t.Fatal("每一隻都要選得到", len(seen), len(all))
	}
	inPond := func() int { return len(must[services.PondView](t)(e.admin.Pond(e.ctx, pid)).Fish) }
	last := p.options(menu) // 最後一頁的魚放得進去
	p.chooseMany(menu, last)
	if inPond() != 5 || slices.Contains(p.options(menu), last[0]) {
		t.Fatal(inPond(), p.Text)
	}
	p.goPage("pond")
	before := p.selectMenu(menu).Placeholder
	p.click("魚簍上一頁")
	p.click("魚簍下一頁")
	if after := p.selectMenu(menu).Placeholder; after != before {
		t.Fatal(before, after)
	}

	// 魚塘滿了：選單還在、停用，並說明要怎麼做
	p.chooseMany(menu, p.options(menu)[:5])
	p.goPage("pond")
	disabled("魚塘滿了（10/10）")
	contains(t, p.Text, "🚫 魚塘滿了（10/10）：先賣掉魚塘裡的魚，或升級魚塘")
	p.button("重新整理")

	// 史詩魚名額滿了：排在最後並標 🔒，能放的魚在前面
	e.exec("UPDATE farm_fish SET sold_at = now(), sold_price = 0 WHERE pond_weight_g IS NOT NULL OR price > 12")
	if _, err := e.admin.PutFishInPond(e.ctx, pid, e.addFish(pid, "epic", 500, 500)); err != nil {
		t.Fatal(err)
	}
	epic := e.addFish(pid, "epic", 900)[0]
	p.goPage("pond")
	opts := p.selectMenu(menu).Options
	if o := opts[len(opts)-1]; o.Value != fmt.Sprint(epic) || o.Emoji != "🔒" || !strings.Contains(o.Description, "史詩魚名額滿了（2/2）") || opts[0].Emoji == "🔒" {
		t.Fatalf("%+v", opts)
	}

	// 魚簍裡只有不能放的魚（Lv.1 不能放傳說魚）
	e.exec("UPDATE farm_fish SET sold_at = now(), sold_price = 0 WHERE pond_weight_g IS NULL AND sold_at IS NULL")
	e.addFish(pid, "legendary", 9000)
	p.goPage("pond")
	disabled("魚簍裡的魚都不能放進這個魚塘")
}

// TestPondPutTranslated 放魚選單的各種狀態：英文介面不留中文。
func TestPondPutTranslated(t *testing.T) {
	fish := func(n int, quota string) (out []services.PondCandidate) {
		for i := range n {
			out = append(out, services.PondCandidate{BasketFish: services.BasketFish{FishView: services.FishView{ID: int64(i + 1), Name: "泥鰍", Emoji: "🐟",
				Rarity: "common", RarityName: "普通", RarityEmoji: "⚪", WeightText: "10 g", Price: 10}}, Quota: quota})
		}
		return out
	}
	base := services.PondView{Now: time.Date(2027, 1, 1, 4, 0, 0, 0, time.UTC), FarmLevel: 20, Unlocked: true, Gold: 1000, Level: 6, MaxLevel: 7,
		Capacity: 34, EpicLimit: 8, EpicCount: 8, RareLimit: 2, RareCount: 2, FeedCap: 136, FeedPrice: 5, FeedHours: -1, NextPrice: 1_600_000}
	paged, full, top, none := base, base, base, base
	paged.Candidates = append(fish(30, ""), append(fish(3, "rare"), fish(3, "epic")...)...)
	full.Candidates, full.Capacity = fish(3, ""), 0
	top.Candidates, top.Capacity, top.Level = fish(3, ""), 0, 7
	none.Candidates = []services.PondCandidate{{BasketFish: fish(1, "")[0].BasketFish, Reason: "不能放"}}
	for _, lang := range []string{i18n.Default, "en"} {
		for i, v := range []services.PondView{base, paged, full, top, none} {
			for page := range 2 {
				p := offlinePanel(lang)
				p.pondPutPage = page
				em, err := p.buildPond(context.Background(), v)
				if err != nil {
					t.Fatal(err)
				}
				checkEnglish(t, lang, fmt.Sprint("魚塘放魚 ", i, page), pageText(t, p, em))
			}
		}
	}
}
