package bot

// 子面板：釣魚（對應 Python fishing_panel.py 的 FishingPages）：釣魚中心、釣魚過程、魚簍、魚的詳細資料、圖鑑、
// 排行榜與釣具商店。
//
//   - 不使用圖片，全部以 Emoji、文字與數值呈現。
//   - 釣魚過程的狀態存在資料庫（fishing_sessions），面板只負責顯示；Bot 重啟後重新開啟面板即可繼續。
//   - 等魚上鉤、拉竿反應與拉扯操作的時間到時，面板會自動更新（scheduleFishTimer）；伺服器端另外依時間判定逾時。
//     自動更新經 Registry.RunFor 執行，與玩家的點擊依序處理。
//   - 拉扯操作附上畫面上的回合數，重複點擊不會重複執行；分享沿用「分享農場」的方式（在目前頻道發送公開訊息）。

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishcup"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/numfmt"
	fishrepo "farmgm/internal/repositories/fishing"
	"farmgm/internal/services"
)

const (
	Sea        = 0x3498DB
	basketPage = 25
	// timerSlack 上鉤時間到後多等一點再更新
	timerSlack = 400 * time.Millisecond
	// deadlineSlack 期限（拉竿、拉扯操作）到期時，伺服器另有網路延遲寬限，要等寬限過後再更新才會看到結果
	deadlineSlack = time.Duration((fishing.ReactionGraceSeconds + 0.5) * float64(time.Second))
)

var (
	rarityColor = map[string]int{"common": 0xBDC3C7, "rare": 0x3498DB, "epic": 0x9B59B6, "legendary": 0xF1C40F}
	celebrate   = map[string]string{
		"common": "🎣 收穫不錯！", "rare": "✨ 釣到稀有魚了！", "epic": "🔥 太厲害了，是史詩魚！", "legendary": "🎉 恭喜獲得傳說魚！",
	}
	fightButtons = []struct {
		action, emoji string
		style         ui.Style
	}{{"reel", "🎣", ui.Primary}, {"release", "↩️", ui.Secondary}, {"wait", "⏳", ui.Secondary}, {"left", "⬅️", ui.Secondary}, {"right", "➡️", ui.Secondary}}
)

// fishDue 自動更新的時間點與額外等待（Python fish_due）。
type fishDue struct {
	at    time.Time
	slack time.Duration
}

func rarityTag(r string) string { return fishing.RarityEmoji[r] + " " + fishing.RarityNames[r] }

// num 拉扯數值（Python 狀態都是整數，Go 以 float64 保存）：整數不帶小數點。
func num(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }

// ---------- 共用 ----------

// fishCall 執行釣魚操作，結果直接顯示在釣魚畫面，不再重複查詢資料庫。
func (p *Panel) fishCall(ctx context.Context, it ui.Interaction, name string, work func(ctx context.Context) (services.FishingView, error)) {
	var view services.FishingView
	var err error
	_ = p.cmds.Runner.Do(ctx, func(ctx context.Context) error {
		view, err = Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, name, work)
		return nil
	})
	if err != nil {
		logUnexpected(err, "釣魚操作失敗", "player", p.playerID)
		p.showError(ctx, it, cleanMessage(p.msg(err)))
		return
	}
	if view.Phase == services.PhaseParty { // 組隊出航：準備好了、或船已經解散
		p.goTo(ctx, it, "sail", view.Note)
		return
	}
	notice := ""
	if view.Stale {
		notice = p.s("⚠️ 剛才那一下已經處理過了，請依最新畫面操作。")
	}
	p.fishCache = &view
	p.Page, p.picker, p.confirm = "fish_game", nil, ""
	if view.AskGiveUp {
		p.confirm = giveUpKey(view)
		notice = p.s("⚠️ 再按一次「🛑 確定放棄」才會收竿：魚會跑掉、魚餌不會退還，連竿也會歸零。（不想確認：到釣魚中心關掉「放棄要確認」）")
		if view.Spot == fishing.SpotLegend && view.Phase == "fighting" {
			notice += "\n" + p.s("🌠 上鉤後放棄，下一個魚影一定是普通魚。")
		}
	}
	p.refresh(ctx, it, notice, nil, p.s("重繪"), time.Time{})
}

// scheduleFishTimer 釣魚畫面在上鉤、反應期限或拉扯逾時的時間點自動更新（同一面板只保留一個計時器）。
// 每次畫面送出後呼叫（Python refresh 中的 _schedule_fish_timer）；不在釣魚畫面時只取消舊的計時器。
func (p *Panel) scheduleFishTimer(it ui.Interaction) {
	p.cancelFishTimer()
	if p.Page == "sail" && p.crewSignal != "" && p.fishTimersEnabled { // 組隊出航：等出發時自動更新
		p.scheduleCrewPoll(it)
		return
	}
	if p.Page != "fish_game" || p.fishDue == nil || !p.fishTimersEnabled {
		return
	}
	due := *p.fishDue
	p.fishDue = nil
	delay := time.Until(due.at) + due.slack
	if delay <= 0 && due.at.Equal(p.fishLastDue) {
		return // 同一個期限已經自動更新過一次：不再重複（玩家可以手動操作）
	}
	p.fishLastDue = due.at
	view := p.View
	p.fishTimer = time.AfterFunc(max(0, delay), func() {
		p.cmds.Registry.RunFor(context.Background(), it, view, func(ctx context.Context) error {
			if p.Page == "fish_game" && !view.Stopped() {
				p.reloadAim(ctx)                             // 結算畫面只更新魚群動向（2026-12-28）
				p.refresh(ctx, it, "", nil, "", time.Time{}) // 自動更新不算玩家操作的延遲
			}
			return nil
		})
	})
}

func (p *Panel) cancelFishTimer() {
	if p.fishTimer != nil {
		p.fishTimer.Stop()
		p.fishTimer = nil
	}
}

// ======================================================================
// 釣魚中心
// ======================================================================

type fishingData struct {
	o    services.FishingOverview
	shop services.FishingShop
}

func (p *Panel) loadFishing(ctx context.Context) (any, error) {
	o, err := p.svc().FishingOverview(ctx, p.playerID)
	if err != nil {
		return nil, err
	}
	shop, err := p.svc().FishingShop(ctx, p.playerID)
	return fishingData{o, shop}, err
}

func gearText(g *services.GearView) string {
	if g == nil {
		return "❌ 尚未裝備"
	}
	return g.Emoji + " " + g.Name
}

func (p *Panel) buildFishing(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(fishingData)
	o := d.o
	bait := p.s("❌ 尚未裝備")
	if o.Bait != nil {
		bait = p.f("%s **%d** 個", p.s(o.Bait.Name), o.BaitQuantity)
	}
	method := ""
	if o.MethodLabel != "" && o.CoastUnlocked && o.Aim == nil { // 有漁船才能選釣法（第 9 批）
		method = p.s("｜") + p.s(o.MethodLabel)
	}
	var status string
	switch {
	case o.Active:
		status = p.s("🎣 釣魚中！按「繼續釣魚」回到釣竿旁")
	case o.Rod == nil || o.Line == nil || o.Bait == nil:
		status = p.s("🛒 先到「釣具商店」買魚竿、魚線和魚餌")
	case o.BaitQuantity <= 0 && o.OnTrip:
		status = p.s("🪱 魚餌用完了，跟「航海船商」補充")
	case o.BaitQuantity <= 0:
		status = p.s("🪱 魚餌用完了，到「釣具商店」補充")
	case o.OnTrip && o.Crew != nil && o.Crew.Full(): // 組隊出航：魚進魚艙，不看魚簍
		status = p.s("📦 魚艙滿了，這趟不能再拋竿")
	case o.Basket >= o.BasketCapacity && (o.Crew == nil || !o.OnTrip):
		status = p.s("🧺 魚簍滿了，先賣掉一些魚")
	default:
		status = p.s("準備釣魚")
	}
	// 面板精簡（2026-12-21 釣魚深化）：季節、基礎成功率、個人紀錄搬到「❓ 說明 → 📊 我的紀錄」；
	// 自動釣魚機只在有狀況時顯示一行（平常的狀態在「🤖 釣魚機」頁）。
	// 各稀有度的總機率（含魚餌、裝備、寵物、道具、潮汐…所有加成）2026-12-22 依玩家要求放回這裡
	quests := p.questHints(o.Quests)
	if quests != "" { // 分隔線和第一個委託分成兩行（2026-12-27）
		quests = "\n" + strings.TrimSuffix(quests, "\n")
	}
	e := &ui.Embed{Title: p.s("🎣 釣魚中心"), Color: Sea, Description: autoFishNote(o.AutoFish) + p.spotLine(o) + p.f(
		"%s｜%s%s｜🪱 %s\n🧺 魚簍：**%d / %d**%s\n🎲 總品質機率：%s\n%s\n🌊 目前狀態：**%s**",
		p.s(gearText(o.Rod)), p.s(gearText(o.Line)), method, bait, o.Basket, o.BasketCapacity, autoFishAlert(o.AutoFish), p.chanceText(o),
		// 週末釣魚大賽（2026-12-04）：放在分隔線上方，目前狀態仍是最後一行
		p.luckLine(o.LuckEvent)+p.cupLine(o.Cup)+Line+quests+p.tripLine(o)+p.itemsLine(o.Items), status)}
	// 目前狀態（下一步要做什麼）放在最後一行，緊貼按鈕；拉扯規則在搏鬥畫面第 1 回合顯示
	more := 0 // 委託、圖鑑放哪一列
	if o.Active {
		p.button(p.s("繼續釣魚"), func(ctx context.Context, it ui.Interaction) error {
			p.fishCache = nil
			p.goTo(ctx, it, "fish_game", "")
			return nil
		}, btn{emoji: "🎣", style: ui.Success, row: 0})
	} else if o.Aim != nil { // 海岸以上：選釣法就拋竿，切換釣法的選單用不到，那一列放委託、圖鑑（2026-12-28；2026-12-30 起海岸、外海也是）
		more = 3
		e.Description += "\n" + p.aimLines(o.Aim)
		p.aimButtons(o.Aim, services.FishingView{}, 0, o.Crew != nil && o.Crew.Full())
		if !o.OnTrip { // 海岸：3 顆釣法按鈕取代了釣法選單，回小溪改成按鈕（2026-12-30）
			p.button(p.s("去小溪"), func(ctx context.Context, it ui.Interaction) error {
				p.setSpot(ctx, it, fishing.SpotCreek)
				return nil
			}, btn{emoji: "🏞️", row: more, fold: 2})
		}
	} else {
		p.button(p.s("開始釣魚"), func(ctx context.Context, it ui.Interaction) error {
			p.fishCall(ctx, it, "start_fishing", func(ctx context.Context) (services.FishingView, error) {
				return p.svc().StartFishing(ctx, p.playerID)
			})
			return nil
		}, btn{emoji: "🎣", style: ui.Success, row: 0})
	}
	// 元件列（2026-12-21 修正：原本第 0 列放了 6 個按鈕、週末大賽時第 1 列也滿，擠到後面的列，
	// 有可以更換的裝備時「切換釣點、釣法」選單會因為放不下被略過）：
	// 第 0 列開始釣魚與常用頁面（5 個）、第 1 列商店與其他頁面（5 個）、第 2 列更換裝備、第 3 列切換釣點與釣法、
	// 第 4 列出航（2026-12-22 併成 1 個，單人、組隊在「⛵ 出航」頁選）、釣魚大賽、說明。
	p.nav(p.s("我的魚簍"), "fish_basket", btn{emoji: "🎒", row: 0})
	// 窄螢幕：次要頁面收進「更多」選單（layout.go；1 最先收）。可以領獎的委託最後才收
	p.foldHolder = p.s("📂 更多：漁船、委託、圖鑑、魚塘、釣魚機…")
	p.nav(p.s("漁船"), "boat", btn{emoji: "🚤", row: 0, fold: 1}) // 2026-12-21
	questStyle, questFold := ui.Secondary, 1                   // 📜 漁會委託（第 8 批）：有可以領的時候變綠色
	if o.QuestsClaimable > 0 {
		questStyle, questFold = ui.Success, 4
	}
	questLabel := p.f("委託 %d/%d", o.QuestsDone, o.QuestsTotal)
	if o.QuestsTotal == 0 { // 還沒有漁船：只有教學委託（第 9 批）
		questLabel = p.s("教學委託")
	}
	p.nav(questLabel, "fish_quests", btn{emoji: "📜", row: more, style: questStyle, fold: questFold})
	p.nav(p.s("魚類圖鑑"), "fish_codex", btn{emoji: "📖", row: more, fold: 1})
	p.merchantNav(o.OnTrip, btn{row: 1, fold: 3})              // 釣具商店；出航中是 🧭 航海船商（2026-12-26）
	p.nav(p.s("魚塘"), "pond", btn{emoji: "🐟", row: 1, fold: 1}) // 2026-11-24
	// 🤖 釣魚機頁（2026-12-21）：組件、釣點、加速（原本在這裡的「釣魚機加速」搬進去）
	p.nav(p.s("釣魚機"), "autofisher", btn{emoji: "🤖", row: 1, fold: 1})
	p.nav(p.s("釣魚排行榜"), "fish_rank", btn{emoji: "🏆", row: 1, fold: 1})
	p.nav(p.s("回總覽"), "main", btn{emoji: "🏠", row: 1})
	p.equipSelect(d.shop.Items, o.Usable, 2)
	if o.Aim == nil {
		p.spotSelect(o, 3) // 2026-12-21：小溪的釣法、前往海岸
	}
	p.sailButton(o, 4)
	if o.Cup != nil {
		p.nav(p.s("釣魚大賽"), "fish_cup", btn{emoji: "🏅", row: 4, fold: 1})
	}
	p.nav(p.s("說明"), "fish_help", btn{emoji: "❓", row: 4, fold: 1}) // 規則與個人紀錄（2026-12-21 面板精簡）
	p.giveUpConfirmButton(o.GiveUpConfirm, 4)
	return e, nil
}

// chanceText 下一竿各稀有度的實際機率（⚪ 普通、🔵 稀有、🟣 史詩、🟡 傳說），所有加成都算進去了。
func (p *Panel) chanceText(o services.FishingOverview) string {
	parts := make([]string, len(fishing.Rarities))
	for i, r := range fishing.Rarities {
		parts[i] = fmt.Sprintf("%s%.1f%%", fishing.RarityEmoji[r], o.Chances[r])
	}
	return strings.Join(parts, p.s("　"))
}

// equipSelect 更換裝備；有可以用的船上道具時放在同一個選單的最前面（2026-12-30：元件列已經用滿）。
func (p *Panel) equipSelect(items []services.GearView, usable []services.BoatItemView, row int) {
	options := p.itemOptions(usable)
	placeholder := p.s("🔧 更換裝備…")
	if len(options) > 0 {
		placeholder = p.s("🧰 使用道具、更換裝備…")
	}
	for _, i := range items {
		if !i.Owned || i.Equipped {
			continue
		}
		label := p.f("裝備%s：%s", p.s(i.KindName), p.s(i.Name))
		if i.Kind == "bait" {
			label += p.f("（%d 個）", i.Quantity)
		}
		options = append(options, option{label, i.Code, p.s(i.EffectsText), i.Emoji})
	}
	p.selectMenu(placeholder, options, func(ctx context.Context, it ui.Interaction, code string) error {
		if item, ok := strings.CutPrefix(code, useItemPrefix); ok {
			p.useItemHere(ctx, it, item, nil)
			return nil
		}
		p.act(ctx, it, p.call("equip_fishing_gear", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().EquipFishingGear(ctx, p.playerID, code)
		}), actOpts{})
		return nil
	}, row, "")
}

// ======================================================================
// 釣魚過程
// ======================================================================

func (p *Panel) loadFishGame(ctx context.Context) (any, error) {
	if p.fishCache != nil {
		v := *p.fishCache
		p.fishCache = nil
		return v, nil
	}
	v, err := p.svc().FishingState(ctx, p.playerID)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, gameerr.Validationf("還沒有開始釣魚，請到「🎣 釣魚中心」按「開始釣魚」。")
	}
	return *v, nil
}

func (p *Panel) buildFishGame(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.FishingView)
	p.fishDue, p.fishEnded = nil, nil
	switch v.Phase {
	case services.PhaseAim:
		return p.buildAim(v), nil
	case "check":
		return p.buildCheck(v), nil
	case "check_failed":
		return p.buildCheckFailed(v), nil
	case "waiting":
		return p.buildWaiting(v), nil
	case "bite":
		return p.buildBite(v), nil
	case "fighting":
		return p.buildFight(v), nil
	}
	return p.buildFishResult(v), nil
}

// buildCheck 人機確認：題目只寫中文名稱，按鈕只有 emoji、順序隨機，答案只在伺服器端比對。
func (p *Panel) buildCheck(v services.FishingView) *ui.Embed {
	note := ""
	if v.Note != "" {
		note = v.Note + "\n\n"
	}
	e := &ui.Embed{Title: p.s("🤖 釣魚人機確認"), Color: Gold, Description: p.f(
		"%s請按下 **%s**\n\n%s\n⏰ %s前作答，答對就會直接拋竿。\n⚠️ 答錯會暫停釣魚一段時間（不會扣金幣、魚或魚餌）。", note, v.Target, Line, ts(v.ExpiresAt))}
	for _, o := range v.Options {
		code := o.Code
		p.button("", func(ctx context.Context, it ui.Interaction) error {
			p.fishCall(ctx, it, "answer_fishing_check", func(ctx context.Context) (services.FishingView, error) {
				return p.svc().AnswerFishingCheck(ctx, p.playerID, code)
			})
			return nil
		}, btn{emoji: o.Emoji, row: 0})
	}
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: 1})
	return e
}

func (p *Panel) buildCheckFailed(v services.FishingView) *ui.Embed {
	e := &ui.Embed{Title: p.s("🚫 人機確認沒有通過"), Color: Red, Description: p.f(
		"釣魚暫停 **%d** 分鐘，%s可以再拋竿。\n\n%s\n金幣、魚和魚餌都沒有被扣。農場的其他功能照常可以使用。", v.Minutes, ts(v.LockedUntil), Line)}
	if v.Note != "" { // 組隊出航：答錯會離開隊伍
		e.Description += "\n" + v.Note
	}
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: 0})
	p.nav(p.s("回總覽"), "main", btn{emoji: "🏠", row: 0})
	return e
}

// giveUpKey 收竿放棄等確認的狀態：畫面換階段（例如魚上鉤）就要重新按。
func giveUpKey(v services.FishingView) string {
	return fmt.Sprintf("give_up_fishing:%d:%s", v.ID, v.Phase)
}

// giveUpConfirmButton 釣魚中心的開關：收竿放棄要不要按兩次確認（2026-12-24 使用者要求）。
func (p *Panel) giveUpConfirmButton(on bool, row int) {
	label, emoji := p.s("放棄要確認：關"), "⏸️"
	if on {
		label, emoji = p.s("放棄要確認：開"), "✅"
	}
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("set_give_up_confirm", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().SetGiveUpConfirm(ctx, p.playerID, !on)
		}), actOpts{noProgress: true})
		return nil
	}, btn{emoji: emoji, row: row, fold: 1})
}

// giveUpButton 收竿放棄：預設要按第二次才會真的放棄（2026-12-24 使用者要求，容易誤按；釣魚中心可以關掉確認）。
// 第一次只把按鈕換成「確定放棄」，畫面、計時器與拉竿按鈕照常；做了其他操作（fishCall）或換頁就取消。
func (p *Panel) giveUpButton(v services.FishingView, row int) {
	id := v.ID
	if p.confirm != giveUpKey(v) {
		p.button(p.s("收竿放棄"), func(ctx context.Context, it ui.Interaction) error {
			p.fishCall(ctx, it, "ask_give_up_fishing", func(ctx context.Context) (services.FishingView, error) {
				return p.svc().AskGiveUpFishing(ctx, p.playerID, id)
			})
			return nil
		}, btn{emoji: "🛑", row: row, style: ui.Danger})
		return
	}
	p.button(p.s("確定放棄"), func(ctx context.Context, it ui.Interaction) error {
		p.fishCall(ctx, it, "give_up_fishing", func(ctx context.Context) (services.FishingView, error) {
			return p.svc().GiveUpFishing(ctx, p.playerID, id)
		})
		return nil
	}, btn{emoji: "🛑", row: row, style: ui.Danger})
}

func (p *Panel) buildWaiting(v services.FishingView) *ui.Embed {
	p.fishDue = &fishDue{v.BiteAt, timerSlack}
	if v.NextChange != nil { // 🎐 浮標試探（第 6 批）：在下一次試探時更新畫面
		p.fishDue = &fishDue{*v.NextChange, timerSlack}
	}
	water := p.s("🌊 水面很平靜……")
	if v.NibbleText != "" {
		water = "**" + p.s(v.NibbleText) + "**"
	}
	scared := ""
	if v.Scares > 0 && v.LastText != nil {
		scared = "\n" + p.s(*v.LastText)
	}
	hint := p.s("👀 浮標「沉下去」才是真的咬住，這時按「🎣 拉竿」；浮標只是動一下就拉會嚇跑魚")
	switch v.Method { // 第 7 批：底釣看竿尖、路亞沒有試探
	case fishing.MethodBottom:
		hint = p.s("👀 竿尖「被拉彎」才是真的咬住，這時按「🎣 拉竿」；竿尖只是抖一下就拉會嚇跑魚")
	case fishing.MethodLure:
		hint = p.s("👀 路亞沒有試探：「✋ 手上一沉」就快按「🎣 拉竿」，太早拉會嚇跑魚")
	}
	e := &ui.Embed{Title: p.s("🎣 你已經拋出魚竿！"), Color: Sea, Description: p.crewBlock(v.Crew) + p.f(
		"%s%s\n\n%s\n🎋 %s　🪢 %s　🪱 %s\n%s", water, scared, Line, pyStr(v.Rod), pyStr(v.Line), pyStr(v.Bait), hint)}
	if v.Academy != "" { // 學院：惜餌、大漁汛（2026-12-11）
		e.Description += "\n" + v.Academy
	}
	if v.Trip != "" { // 剛出航：出航費、暴風（2026-12-21）
		e.Description += "\n" + v.Trip
	}
	if v.Matched && v.Spot != fishing.SpotLegend { // 🧭 跟對魚群（2026-12-30）
		e.Description += "\n" + p.s("🧭 跟上魚群了：稀有、史詩比較多，拉扯時可以用絕招")
	}
	if v.Items != "" { // 這一竿用到的船上道具（第 3 批）
		e.Description += "\n" + v.Items
	}
	e.Description += p.dareLine(v)
	id := v.ID
	p.button(p.s("拉竿"), func(ctx context.Context, it ui.Interaction) error { // 拉太早會嚇跑魚（第 6 批）
		p.fishCall(ctx, it, "hook_fish", func(ctx context.Context) (services.FishingView, error) {
			return p.svc().HookFish(ctx, p.playerID, id)
		})
		return nil
	}, btn{emoji: "🎣", row: 0})
	p.giveUpButton(v, 0)
	return e
}

// pyStr 裝備名稱；沒有裝備時顯示「未裝備」（Python 版會顯示 "None"）。
func pyStr(s *string) string {
	if s == nil {
		return "未裝備"
	}
	return *s
}

func (p *Panel) buildBite(v services.FishingView) *ui.Embed {
	p.fishDue = &fishDue{v.ReactDeadline, deadlineSlack}
	id := v.ID
	e := &ui.Embed{Title: p.s("‼️ 魚上鉤了！"), Color: Red, Description: p.crewBlock(v.Crew) + p.f("⚡ **快點拉竿！**\n\n⏰ %s之前按下「🎣 拉竿」\n\n%s", tsv(v.ReactDeadline), Line)}
	if v.BiteText != "" { // 🔻 浮標沉下去／🐢 慢慢被拖走（第 6 批）
		e.Description = "**" + p.s(v.BiteText) + "**\n" + e.Description
	}
	p.button(p.s("拉竿"), func(ctx context.Context, it ui.Interaction) error {
		p.fishCall(ctx, it, "hook_fish", func(ctx context.Context) (services.FishingView, error) {
			return p.svc().HookFish(ctx, p.playerID, id)
		})
		return nil
	}, btn{emoji: "🎣", row: 0, style: ui.Success})
	p.giveUpButton(v, 0)
	return e
}

func (p *Panel) buildFight(v services.FishingView) *ui.Embed {
	tensionWarn := ""
	if v.Tension >= v.MaxTension*0.75 {
		tensionWarn = " ⚠️"
	}
	hint := p.f("🎣 收線張力 +%d", v.NextReelTension)
	if v.ReelStreak != 0 {
		hint = p.f("🔥 連續收線 ×%s，下一次收線張力 **+%d**", num(v.ReelStreak), v.NextReelTension)
	}
	hints := []string{hint}
	if v.Shift != "" { // 換層時沒有收線可以按
		hints = nil
	}
	if v.Need != 0 {
		hints = append([]string{p.f("🎯 還要成功拉 **%d** 下（%s%s）", v.PullsLeft, strings.Repeat("🟢", v.Progress),
			strings.Repeat("⚪", max(0, v.PullsLeft)))}, hints...)
	}
	if v.Distance >= float64(v.EscapeDistance)*0.8 { // 距離平常不顯示（2026-12-24 使用者要求），真的快逃走才提醒
		hints = append(hints, p.s("⚠️ 魚快游遠逃走了，別再放線，先拉回來"))
	}
	if line := p.dareLine(v); line != "" { // 🧓 老漁夫的挑戰（2026-12-28）
		hints = append([]string{strings.TrimSpace(line)}, hints...)
	}
	prompt := fmt.Sprintf("💬 **%s**", v.IntentText)
	if v.SkillsLeft > 0 && v.Shift == "" { // ✨ 絕招（2026-12-28）
		hints = append(hints, p.f("✨ %s：%s", p.s(fishing.SkillNames[v.Method]), p.s(fishing.SkillHints[v.Method])))
	}
	if v.Dodge != "" {
		// 魚竄向一邊時只能壓同方向：魚的狀態照樣顯示，但拿掉「⭐ 按收線」這類建議，避免和竄動提示互相矛盾（2026-11-16）
		state, _, _ := strings.Cut(v.IntentText, "⭐")
		prompt = p.f("💬 **%s**\n💬 %s（先處理竄動）", v.DodgeText, strings.TrimSpace(state))
	}
	switch { // 魚的個性招式（第 6 批）：招式提示取代魚的動作提示，放在最下面貼近按鈕
	case v.MoveText != "" && v.Dodge != "":
		prompt = fmt.Sprintf("💬 **%s**\n💬 **%s**", v.DodgeText, v.MoveText)
	case v.MoveText != "":
		prompt = fmt.Sprintf("💬 **%s**", v.MoveText)
	}
	if v.Shift != "" { // 🌀 換層（傳說海域）
		prompt = p.shiftPrompt(v.Shift)
	}
	if v.Giant {
		prompt = fishing.GiantText + "\n" + prompt
	}
	if len(v.FinishOptions) > 0 { // 🥅 最後 1 下怎麼收尾（第 7 批）
		prompt += "\n" + p.s(finishHint(v.FinishOptions))
	}
	last := ""
	if v.LastText != nil && *v.LastText != "" {
		last = fmt.Sprintf("📝 %s\n", *v.LastText)
	}
	// 面板精簡（2026-12-21 釣魚深化）：拿掉魚的體力（跟「還要拉幾下」重複）、回合數、「沒有時間限制」與第 1 回合的規則 footer；
	// 規則在「❓ 說明 → 🎣 拉扯」。魚的意圖放在最後，緊貼操作按鈕。
	e := &ui.Embed{Title: p.s("🎣 正在與魚搏鬥！"), Color: rarityColor[v.Rarity], Description: p.crewBlock(v.Crew) + p.f(
		"🐟 **%s**級的魚\n🪢 %s **%s / %s**%s\n%s\n%s%s\n%s",
		rarityTag(v.Rarity),
		fbar(v.Tension, v.MaxTension), num(v.Tension), num(v.MaxTension), tensionWarn, Line,
		last, strings.Join(hints, "\n"), prompt)}
	for _, action := range v.FinishOptions { // 收尾按鈕取代收線（第 7 批）
		p.fightButton(v, action, p.s(fishing.FinishNames[action]), btn{emoji: fishing.FinishEmoji[action], row: 1, style: ui.Success})
	}
	if v.Shift != "" {
		p.shiftButtons(v, 0)
	}
	for _, b := range fightButtons {
		if v.Shift != "" || b.action == "reel" && len(v.FinishOptions) > 0 {
			continue
		}
		p.fightButton(v, b.action, fishing.ActionNames[b.action], btn{emoji: b.emoji, row: 0, style: b.style})
	}
	p.skillButton(v, 1)
	p.giveUpButton(v, 1)
	if v.Spot == fishing.SpotLegend {
		p.legendHelp(v.Spot, 1)
	} else {
		p.nav(p.s("說明"), "fish_help", btn{emoji: "❓", row: 1})
	}
	return e
}

// finishHint 最後 1 下的收尾說明。
func finishHint(options []string) string {
	if slices.Contains(options, fishing.FinishNet) {
		return "🥅 最後 1 下！⭐「🥅 抄網」一定撈得起來、品相 +1；「💪 直接拉起」連竿 +2，但重的魚可能掉"
	}
	return "🪝 最後 1 下！⭐ 大魚用「🪝 魚鉤叉」一定拉得上來（品相 −1）；「💪 直接拉起」連竿 +2，但 30% 會掉"
}

// fbar Python _bar（寬度 10）：數值為 float。
func fbar(value, total float64) string {
	filled := 0
	if total > 0 {
		filled = min(10, max(0, numfmt.Round(10*value/total)))
	}
	return strings.Repeat("▰", filled) + strings.Repeat("▱", 10-filled)
}

func (p *Panel) buildFishResult(v services.FishingView) *ui.Embed {
	again := func(ctx context.Context, it ui.Interaction) error {
		p.fishCall(ctx, it, "start_fishing", func(ctx context.Context) (services.FishingView, error) {
			return p.svc().StartFishing(ctx, p.playerID)
		})
		return nil
	}
	// 海岸以上：「再釣一次」換成 3 顆釣法按鈕，其他按鈕往下移一列（2026-12-28；2026-12-30 起海岸、外海也是）
	row, pending := 0, eventPending(v)
	cast := func() {
		p.button(p.s("再釣一次"), p.castGuard(v, again), btn{emoji: "🎣", style: p.castStyle(v), row: 0})
	}
	if v.Aim != nil {
		row, p.fishEnded = 1, &v
		p.aimDue(v.Aim, v.EndedAt)
		cast = func() { p.aimButtons(v.Aim, v, 0, v.Crew != nil && v.Crew.Full()) }
	}
	var e *ui.Embed
	if fish := v.Fish; v.Status == "landed" && fish != nil {
		record := ""
		if v.Record != nil && v.Record.Species {
			record = p.s("🏆 個人紀錄：你釣過最重的") + p.s(fish.Name) + p.s("！\n")
			if v.Record.Overall {
				record = p.s("🏆 個人紀錄：你釣過最重的魚！\n")
			}
		}
		// 面板精簡（2026-12-21 釣魚深化）：稀有度、重量、價值併成一行；剩餘魚餌與魚簍放在最下面一行
		e = &ui.Embed{Title: p.f("🎉 釣到了 %s %s！", fish.Emoji, p.s(fish.Name)), Color: rarityColor[fish.Rarity], Description: p.f(
			"%s **%s**　⚖️ **%s**　💰 **%s** 金幣\n%s",
			fish.RarityEmoji, p.s(fish.RarityName), fish.WeightText, money(fish.Price), record)}
		if pending { // ❗ 有特殊事件要選：換標題和顏色，釣到什麼改寫在第一行（2026-12-30）
			e.Description = "**" + e.Title + "**\n" + e.Description
			e.Title, e.Color = p.eventTitle(v), EventOrange
		}
		if fish.Rarity == "legendary" || fish.Rarity == "epic" {
			e.Description += p.s(celebrate[fish.Rarity]) + "\n"
		}
		e.Description = strings.TrimSuffix(e.Description, "\n")
		if v.Fragment != "" { // 藏寶圖碎片（2026-11-20）
			e.Description += "\n" + v.Fragment
		}
		if v.CupNote != "" { // 週末釣魚大賽（2026-12-04）
			e.Description += "\n" + v.CupNote
		}
		if v.Academy != "" { // 學院：雙魚上鉤（2026-12-11）
			e.Description += "\n" + v.Academy
		}
		if v.Boat != "" { // 海岸以上：連竿、品相、撿到的造船材料（2026-12-21）
			e.Description += "\n" + v.Boat
		}
		id := fish.ID
		p.fishSelected = &id
		cast()
		p.button(p.s("分享到頻道"), func(ctx context.Context, it ui.Interaction) error {
			p.shareFish(ctx, it, id, false)
			return nil
		}, btn{emoji: "📢", row: row, disabled: p.groupID == nil, fold: 1})
		// 魚塘（2026-11-24）：剛釣到的魚直接放進去（2026-12-21 魚塘 Lv.6 起傳說魚也能放；不能放時由服務層說明原因）
		if v.Crew == nil { // 組隊出航的魚在魚艙裡，結算前不能動
			p.button(p.s("放進魚塘"), func(ctx context.Context, it ui.Interaction) error {
				p.act(ctx, it, p.call("put_fish_in_pond", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().PutFishInPond(ctx, p.playerID, []int64{id})
				}), actOpts{page: "pond"})
				return nil
			}, btn{emoji: "🐟", row: row + 1, fold: 2})
		}
		if v.Tourist > 0 { // 🛥️ 觀光客買魚（隨機事件，2026-12-21）
			p.button(p.f("賣給觀光客（%s 金）", money(v.Tourist)), func(ctx context.Context, it ui.Interaction) error {
				p.act(ctx, it, p.call("sell_to_tourist", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().SellToTourist(ctx, p.playerID)
				}), actOpts{page: "fishing"})
				return nil
			}, btn{emoji: "💰", style: ui.Success, row: row + 1})
		}
	} else {
		e = &ui.Embed{Title: "😢 " + v.StatusName, Color: Grey, Description: p.f(
			"%s\n這次的對手是 **%s** 級的魚。💡 拉扯技巧在「❓ 說明」",
			deref(v.LastText), rarityTag(v.Rarity))}
		if v.Dare > 0 { // 🧓 老漁夫的挑戰（2026-12-28）
			e.Description += "\n" + p.s("🧓 挑戰失敗，老漁夫收下押金")
		}
		cast()
		if v.Aim != nil {
			p.legendHelp(v.Spot, 1)
		} else {
			p.nav(p.s("說明"), "fish_help", btn{emoji: "❓", row: 1})
		}
	}
	if v.Crew != nil {
		e.Description = p.crewBlock(v.Crew) + e.Description
		p.nav(p.s("魚艙"), "party_hold", btn{emoji: "📦", row: row})
	} else {
		p.nav(p.s("我的魚簍"), "fish_basket", btn{emoji: "🎒", row: row})
	}
	p.merchantNav(boat.IsSea(v.Spot), btn{row: row}) // 2026-11-19：結算後直接補魚餌、換裝備
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: row})
	quests := p.questHints(v.Quests)
	if pending { // 先看事件：委託進度等選完再顯示
		quests = ""
	}
	// 委託、剩餘資源、開著的道具放在最下面，貼近「再釣一次」；特殊事件再往下
	e.Description += "\n" + Line + "\n" + quests + suppliesText(v) + p.itemsLine(v.Effects)
	event, aim := p.eventLines(v)+p.encounterText(v), "" // ⚡ 隨機事件、🎲 遭遇（2026-12-28；2026-12-30 改成大字）
	if v.Aim != nil {                                    // 下一竿要看的魚影、魚群動向
		aim = "\n" + p.aimLines(v.Aim)
	}
	if pending { // 最後一行貼近按鈕：有事件要選時放事件，平常放魚影、魚群動向
		e.Description += aim + event
	} else {
		e.Description += event + aim
		p.itemSelect(v, row+3)
	}
	p.encounterButtons(v, row+2)
	return e
}

// suppliesText 結算畫面最下面一行：剩餘魚餌與魚簍；用完或滿了就多一行提醒，不用等到拋竿才知道。
func suppliesText(v services.FishingView) string {
	bait := "🪱 ❌ 尚未裝備魚餌"
	if v.BaitLeft != nil {
		bait = fmt.Sprintf("🪱 %s 剩 **%d**", v.BaitLeft.Name, v.BaitLeft.Quantity)
	}
	lines := []string{fmt.Sprintf("%s　🧺 魚簍 **%d / %d**", bait, v.Basket, v.BasketCapacity)}
	if v.Crew != nil { // 組隊出航：魚艙的格數已經在最上面
		lines[0] = bait
	}
	if v.BaitLeft != nil && v.BaitLeft.Quantity <= 0 {
		if boat.IsSea(v.Spot) {
			lines = append(lines, "⚠️ 魚餌用完了，要先跟航海船商補充。")
		} else {
			lines = append(lines, "⚠️ 魚餌用完了，要先到釣具商店補充。")
		}
	}
	if v.Crew != nil && v.Crew.Full() {
		lines = append(lines, "⚠️ 魚艙滿了，這趟不能再拋竿；回航後就會結算。")
	}
	if v.Crew == nil && v.Basket >= v.BasketCapacity {
		lines = append(lines, "⚠️ 魚簍滿了，要先賣掉一些魚才能再釣。")
	}
	return strings.Join(lines, "\n")
}

// ======================================================================
// 魚簍、魚的詳細資料與販售
// ======================================================================

func (p *Panel) loadFishBasket(ctx context.Context) (any, error) {
	return p.svc().FishBasket(ctx, p.playerID)
}

func (p *Panel) sellFish(ids []int64) func(ctx context.Context) (string, error) {
	return p.call("sell_fish", func(ctx context.Context) (services.ActionResult, error) {
		return p.svc().SellFish(ctx, p.playerID, ids)
	})
}

// sellPreview 確認出售時最多列出幾隻魚。
const sellPreview = 10

// pickFishToSell 勾選要賣的魚（還沒賣，按「確認出售」才賣）；空清單 = 取消。
func (p *Panel) pickFishToSell(ctx context.Context, it ui.Interaction, ids []int64) {
	notice := ""
	if len(ids) > 0 {
		notice = p.s("👇 確認要賣的魚，再按「確認出售」。")
	}
	if len(ids) > fishing.SellMaxPerAction {
		ids = ids[:fishing.SellMaxPerAction]
		notice = p.f("⚠️ 一次最多賣 %d 隻，超過的沒有勾選。", fishing.SellMaxPerAction)
	}
	p.fishSellIDs, p.confirm = ids, ""
	p.refresh(ctx, it, notice, nil, p.s("重繪"), time.Time{})
}

// raritySellSelect 依稀有度一次賣（可複選，2026-12-29 玩家要求）：想留史詩魚放魚塘時，勾普通、稀有就好，不用一隻一隻選。
// 勾好後和選多隻魚一樣要按「確認出售」；勾選當下的魚才賣，之後自動釣魚機釣到的不會一起賣掉。
func (p *Panel) raritySellSelect(fish []services.BasketFish, row int) {
	sel := &ui.Select{Placeholder: p.s("💰 依稀有度一次賣（可複選）…"), Row: row, MinValues: 1, AllowNone: len(p.fishSellIDs) > 0,
		OnSelectMany: func(ctx context.Context, it ui.Interaction, values []string) error {
			var ids []int64
			for _, f := range fish {
				if slices.Contains(values, f.Rarity) {
					ids = append(ids, f.ID)
				}
			}
			p.pickFishToSell(ctx, it, ids)
			return nil
		}}
	for _, r := range fishing.Rarities {
		n, value, all := 0, 0, true
		for _, f := range fish {
			if f.Rarity == r {
				n, value, all = n+1, value+f.Price, all && slices.Contains(p.fishSellIDs, f.ID)
			}
		}
		if n > 0 {
			sel.Options = append(sel.Options, ui.SelectOption{Label: p.f("所有%s魚（%d 隻）", p.s(fishing.RarityNames[r]), n), Value: r,
				Description: p.f("共 %s 金", money(value)), Emoji: fishing.RarityEmoji[r], Default: all})
		}
	}
	sel.MaxValues = len(sel.Options)
	p.add(sel)
}

func (p *Panel) buildFishBasket(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(services.FishBasket)
	fish := d.Fish
	// 已經賣掉、放進魚塘的魚不再算勾選
	p.fishSellIDs = slices.DeleteFunc(p.fishSellIDs, func(id int64) bool {
		return !slices.ContainsFunc(fish, func(f services.BasketFish) bool { return f.ID == id })
	})
	picking := len(p.fishSellIDs) > 0
	pages := pageCount(len(fish), basketPage)
	p.fishPage = min(p.fishPage, pages-1)
	shown := fish[min(len(fish), p.fishPage*basketPage):min(len(fish), (p.fishPage+1)*basketPage)]
	lines := make([]string, len(shown))
	for i, f := range shown {
		lines[i] = fishLine(f, p.fishPage*basketPage+i+1)
	}
	list := p.s("魚簍空空的，去釣魚吧！🎣")
	if len(lines) > 0 {
		list = strings.Join(lines, "\n")
	}
	e := &ui.Embed{Title: p.s("🎒 我的魚簍"), Color: Sea, Description: runes(autoFishNote(d.AutoFish)+p.f("🧺 **%d / %d** 隻　💰 全部價值 **%s** 金　💳 金幣 **%s**%s\n%s\n%s",
		len(fish), d.Capacity, money(d.TotalValue), money(d.Gold), autoFishLine(d.AutoFish), Line, list), 4000)}
	if pages > 1 {
		e.Footer = p.f("第 %d / %d 頁　🏆 = 該魚種的個人最重紀錄", p.fishPage+1, pages)
	} else {
		e.Footer = p.s("🏆 = 該魚種的個人最重紀錄")
	}
	// 2026-11-16 原本有「選一隻魚」與「勾選多隻魚」兩個內容相同的選單，合併成一個：
	// 選 1 隻 → 打開這隻魚（查看、出售、分享）；選多隻 → 一起出售，按「確認出售」才賣。
	// 已經有勾選時（2026-12-29）：這一頁以這次選的為準，別頁的勾選留著，可以把想留下的取消掉。
	if len(shown) > 0 {
		multi := &ui.Select{Placeholder: p.s("🐟 選魚：1 隻可查看／分享，多隻一起出售…"), Row: 0, MinValues: 1, MaxValues: len(shown), AllowNone: picking,
			OnSelectMany: func(ctx context.Context, it ui.Interaction, values []string) error {
				var ids []int64
				for _, v := range values {
					id, err := strconv.ParseInt(v, 10, 64)
					if err != nil {
						return gameerr.Validationf("找不到這個項目。")
					}
					ids = append(ids, id)
				}
				if len(ids) == 1 && !picking {
					p.fishSelected = &ids[0]
					p.goTo(ctx, it, "fish_detail", "")
					return nil
				}
				for _, id := range p.fishSellIDs {
					if !slices.ContainsFunc(shown, func(f services.BasketFish) bool { return f.ID == id }) {
						ids = append(ids, id)
					}
				}
				p.pickFishToSell(ctx, it, ids)
				return nil
			}}
		for _, f := range shown {
			multi.Options = append(multi.Options, ui.SelectOption{Label: runes(p.s(f.Name)+" "+f.WeightText, 100), Value: fmt.Sprint(f.ID),
				Description: runes(p.f("%s｜💰 %s 金", p.s(f.RarityName), money(f.Price)), 100), Emoji: f.RarityEmoji,
				Default: slices.Contains(p.fishSellIDs, f.ID)})
		}
		p.add(multi)
		p.raritySellSelect(fish, 1)
	}
	if picking {
		var chosen []services.BasketFish
		total := 0
		for _, f := range fish {
			if slices.Contains(p.fishSellIDs, f.ID) {
				chosen = append(chosen, f)
				total += f.Price
			}
		}
		chosenLines := make([]string, 0, sellPreview+1)
		for _, f := range chosen[:min(len(chosen), sellPreview)] { // 魚簍由貴到便宜排，先列最貴的，才看得到有沒有勾錯
			chosenLines = append(chosenLines, fishLine(f, 0))
		}
		if more := len(chosen) - sellPreview; more > 0 {
			chosenLines = append(chosenLines, p.f("…還有 %d 隻比較便宜的", more))
		}
		e.AddField(p.s("⚠️ 確認出售"), runes(strings.Join(chosenLines, "\n"), 900)+p.f("\n共 **%d** 隻，**%s** 金幣", len(chosen), money(total))+
			p.f("（賣完魚簍剩 %d 隻）", len(fish)-len(chosen)), false)
		p.button(p.f("確認出售 %d 隻（%s 金）", len(chosen), money(total)), func(ctx context.Context, it ui.Interaction) error {
			ids := p.fishSellIDs
			p.fishSellIDs = nil
			p.act(ctx, it, p.sellFish(ids), actOpts{})
			return nil
		}, btn{emoji: "✅", row: 2, style: ui.Danger, short: p.f("確認出售 %d 隻", len(chosen))})
		p.button(p.s("取消"), func(ctx context.Context, it ui.Interaction) error {
			p.fishSellIDs = nil
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}, btn{emoji: "✖️", row: 2})
	}
	if !picking { // 正在確認出售勾選的魚時不放「全部出售」，避免按錯把想留的也賣掉
		confirming := p.confirm == "fish_sell_all"
		label, style := p.s("全部出售"), ui.Success
		if confirming {
			label, style = p.s("確認全部出售"), ui.Danger
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if p.confirm != "fish_sell_all" {
				p.confirm = "fish_sell_all"
				p.refresh(ctx, it, p.f("⚠️ 確定要把魚簍裡全部 %d 隻魚賣掉嗎（共 %s 金幣）？再按一次「確認全部出售」。", len(fish), money(d.TotalValue)),
					nil, p.s("重繪"), time.Time{})
				return nil
			}
			p.act(ctx, it, p.sellFish(nil), actOpts{})
			return nil
		}, btn{emoji: "💰", row: 3, disabled: len(fish) == 0, style: style})
		p.button(p.s("展示最珍貴的魚"), func(ctx context.Context, it ui.Interaction) error {
			p.shareFish(ctx, it, fish[0].ID, true)
			return nil
		}, btn{emoji: "🏆", row: 3, disabled: len(fish) == 0 || p.groupID == nil})
	}
	if pages > 1 {
		turn := func(step int) ui.Handler {
			return func(ctx context.Context, it ui.Interaction) error {
				p.fishPage = ((p.fishPage+step)%pages + pages) % pages // 勾選跨頁保留，下面的「確認出售」會列出來
				p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
				return nil
			}
		}
		p.button(p.s("上一頁"), turn(-1), btn{emoji: "◀️", row: 3})
		p.button(p.s("下一頁"), turn(1), btn{emoji: "▶️", row: 3})
	}
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: 4})
	p.nav(p.s("回總覽"), "main", btn{emoji: "🏠", row: 4})
	p.nav(p.s("魚塘"), "pond", btn{emoji: "🐟", row: 4}) // 2026-11-24
	// 魚簍升級（2026-11-15）：價格高，按兩次確認
	if d.NextCapacity > 0 {
		label, style, short := p.f("升級魚簍（%d 格，%s 金）", d.NextCapacity, money(d.NextPrice)), ui.Primary, p.s("升級魚簍")
		if p.confirm == "fish_basket_upgrade" {
			label, style, short = p.s("確認升級魚簍"), ui.Danger, ""
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if p.confirm != "fish_basket_upgrade" {
				p.confirm = "fish_basket_upgrade"
				p.refresh(ctx, it, p.f("⚠️ 魚簍升級到 %d 格需要 %s 金幣，再按一次「確認升級魚簍」。", d.NextCapacity, money(d.NextPrice)),
					nil, p.s("重繪"), time.Time{})
				return nil
			}
			p.act(ctx, it, p.call("upgrade_fish_basket", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().UpgradeFishBasket(ctx, p.playerID)
			}), actOpts{})
			return nil
		}, btn{emoji: "🧺", row: 4, style: style, disabled: d.Gold < d.NextPrice, short: short})
	} else {
		p.button(p.s("魚簍已是最大"), func(context.Context, ui.Interaction) error { return nil }, btn{emoji: "🧺", row: 4, disabled: true})
	}
	return e, nil
}

// autoFishLine 釣魚中心、魚簍的自動釣魚機狀態（沒有時為 ""，前面自帶換行）。
func autoFishLine(a services.AutoFishStatus) string {
	if !a.Owned {
		return ""
	}
	var state string
	switch {
	case !a.Enabled:
		state = "已停用（到背包的工具啟用）"
	case a.LureOnly: // 2026-12-22：原本寫成「假餌用完了」
		state = "⏸️ 你裝的是假餌，釣魚機不能用（到「🤖 釣魚機」選牠要用的魚餌）"
	case a.NoBait && a.BaitName == "":
		state = "⏸️ 沒有裝備魚餌，暫停中（到釣具商店買魚餌並裝備就會繼續）"
	case a.NoBait:
		state = fmt.Sprintf("⏸️ %s用完了，暫停中（補充魚餌就會繼續）", a.BaitName)
	case a.Paused:
		state = "⏸️ 魚簍滿了，暫停中（賣掉一些魚或升級魚簍就會繼續）"
	case a.NextAt != nil:
		state = "運作中，下一條 " + tsv(*a.NextAt)
		if a.AutoSell {
			state += "（自動販售機直接賣掉）"
		}
	}
	switch {
	case !a.Enabled || a.NoBait:
	case a.NeedSeaBait: // 2026-12-21：釣魚機在外海
		state = "⏸️ 外海要裝 🦑 深海誘餌以上，暫停中（換魚餌就會繼續）"
	case a.NoFuel:
		state = fmt.Sprintf("⏸️ 金幣不夠付油錢（每條 %s），暫停中", numfmt.Comma(a.Fuel))
	}
	line := fmt.Sprintf("\n🤖 自動釣魚機（每 %d 分鐘 1 條）：%s", int(a.Interval/time.Minute), state)
	if a.Spot != 0 { // 釣魚機在海上：釣點、售價、油錢
		line = fmt.Sprintf("\n🤖 自動釣魚機（%s，每 %d 分鐘 1 條，售價 %d%%）：%s", a.SpotLabel, int(a.Interval/time.Minute), a.PricePct, state)
		if a.Fuel > 0 {
			line += fmt.Sprintf("\n🛢️ 每條油錢 %s 金幣", numfmt.Comma(a.Fuel))
		}
	}
	if a.Enabled && a.BaitLeft > 0 {
		line += fmt.Sprintf("\n🪱 %s還能釣 **%d** 條", a.BaitName, a.BaitLeft)
		if a.BaitLeft < 10 {
			line += "，快用完了，記得補充"
		}
	}
	return line
}

// autoFishAlert 釣魚中心只在自動釣魚機有狀況時（暫停、魚餌快用完）顯示一行；平常的狀態在「🤖 釣魚機」頁。
func autoFishAlert(a services.AutoFishStatus) string {
	if !a.Owned || !a.Enabled {
		return ""
	}
	if a.NoBait || a.Paused || a.NeedSeaBait || a.NoFuel || (a.BaitLeft > 0 && a.BaitLeft < 10) {
		return autoFishLine(a)
	}
	return ""
}

// autoFishNote 這次打開時自動釣魚機補算的結果（沒有時為 ""，後面自帶空行）。
func autoFishNote(a services.AutoFishStatus) string {
	if n := a.Note(); n != "" {
		return n + "\n\n"
	}
	return ""
}

func (p *Panel) loadFishDetail(ctx context.Context) (any, error) {
	if p.fishSelected == nil {
		return nil, gameerr.Validationf("請先在魚簍選一隻魚。")
	}
	basket, err := p.svc().FishBasket(ctx, p.playerID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(basket.Fish, func(f services.BasketFish) bool { return f.ID == *p.fishSelected })
	if i < 0 {
		return nil, gameerr.Validationf("這隻魚已經不在魚簍裡了（可能已經賣掉）。")
	}
	return basket.Fish[i], nil
}

func (p *Panel) buildFishDetail(_ context.Context, data any) (*ui.Embed, error) {
	f := data.(services.BasketFish)
	record := ""
	if f.Record {
		record = p.s("🏆 這是你釣過最重的") + p.s(f.Name) + p.s("！\n")
	}
	e := &ui.Embed{Title: f.Emoji + " " + p.s(f.Name), Color: rarityColor[f.Rarity], Description: p.f(
		"%s\n%s 稀有度：**%s**\n⚖️ 重量：**%s**\n💰 價值：**%s** 金幣\n🕒 釣到時間：%s\n%s%s",
		Line, f.RarityEmoji, p.s(f.RarityName), f.WeightText, money(f.Price), tsv(f.CaughtAt, "f"), record, Line)}
	id := f.ID
	confirming := p.confirm == "fish_sell_one"
	p.button(p.s("分享到頻道"), func(ctx context.Context, it ui.Interaction) error {
		p.shareFish(ctx, it, id, false)
		return nil
	}, btn{emoji: "📢", row: 0, style: ui.Primary, disabled: p.groupID == nil})
	label, style := p.f("出售（%s 金）", money(f.Price)), ui.Success
	if confirming {
		label, style = p.s("確認出售"), ui.Danger
	}
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		if p.confirm != "fish_sell_one" {
			p.confirm = "fish_sell_one"
			p.refresh(ctx, it, p.f("⚠️ 確定要賣掉這隻%s（%s 金幣）嗎？再按一次「確認出售」。", p.s(f.Name), money(f.Price)), nil, p.s("重繪"), time.Time{})
			return nil
		}
		p.act(ctx, it, p.sellFish([]int64{id}), actOpts{page: "fish_basket"})
		return nil
	}, btn{emoji: "💰", row: 0, style: style})
	p.nav(p.s("回魚簍"), "fish_basket", btn{emoji: "↩️", row: 0})
	return e, nil
}

// shareFish 分享（沿用分享農場：在目前頻道發送公開訊息）。
func (p *Panel) shareFish(ctx context.Context, it ui.Interaction, fishID int64, showcase bool) {
	if p.shareWait(ctx, it) {
		return
	}
	p.deferFirst(ctx, it)
	var card services.SharedFish
	err := p.cmds.Runner.Do(ctx, func(ctx context.Context) error {
		var err error
		card, err = Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "share_fish", func(ctx context.Context) (services.SharedFish, error) {
			return p.svc().ShareFish(ctx, p.playerID, fishID)
		})
		return err
	})
	if err != nil {
		p.lastShareAt = time.Time{}
		logUnexpected(err, "分享魚類失敗", "player", p.playerID)
		p.showError(ctx, it, p.msg(err))
		return
	}
	title := p.f("🎣 %s 釣到了一隻%s魚！", card.PlayerName, p.s(card.RarityName))
	if showcase {
		title = p.f("🏆 %s 展示最珍貴的收藏！", card.PlayerName)
	}
	record := ""
	if card.Record.Species {
		record = p.s("🏆 個人紀錄：目前最大捕獲重量\n")
	}
	e := &ui.Embed{Title: title, Color: rarityColor[card.Rarity], Description: p.f(
		"%s\n%s 魚類：**%s**\n%s 稀有度：**%s**\n⚖️ 重量：**%s**\n💰 價值：**%s** 金幣\n%s%s\n%s", // 玩家名稱已在標題，內文不再重複
		Line, card.Emoji, p.s(card.Name), card.RarityEmoji, p.s(card.RarityName), card.WeightText, money(card.Price), record, Line, celebrate[card.Rarity])}
	notice := p.s("📢 已分享到這個頻道！（分享不會消耗魚）")
	if _, err := it.Followup(ctx, ui.Message{Embed: e}); err != nil {
		slog.Warn("分享魚類失敗", "type", fmt.Sprintf("%T", err))
		p.lastShareAt = time.Time{}
		notice = p.s("⚠️ 訊息沒有送出（Bot 可能沒有這個頻道的發言權限）。")
	}
	p.refresh(ctx, it, notice, nil, p.s("重繪"), time.Time{})
}

// ======================================================================
// 圖鑑與排行榜
// ======================================================================

func (p *Panel) loadFishCodex(ctx context.Context) (any, error) {
	return p.svc().FishCodex(ctx, p.playerID)
}

// codexHabits 釣到過的魚：完整習性（個性、水層、潮汐）。
func (p *Panel) codexHabits(x services.FishCodexEntry) string {
	if x.Spot == fishing.SpotLegend { // 🌠 用哪種釣法釣得到（2026-12-28）
		return p.f("%s｜%s %s", p.s(fishing.BetNames[fishing.HomeMethod(x.Layer)]), fishing.TemperEmoji[x.Temper], p.s(fishing.TemperNames[x.Temper]))
	}
	out := p.f("%s %s・%s", fishing.TemperEmoji[x.Temper], p.s(fishing.TemperNames[x.Temper]), p.s(fishing.LayerNames[x.Layer]))
	if x.Predator {
		out += p.s("・掠食")
	}
	if x.Tide != "" {
		out += "・" + p.s(fishing.TideLabel(x.Tide))
	}
	return out
}

// codexHint 還沒釣到的魚的線索（設計第 21 節）：同一釣點釣到 10 條後顯示個性，30 條後多顯示好用的釣法和潮汐。
func (p *Panel) codexHint(x services.FishCodexEntry, spotCaught int) string {
	if x.Spot == fishing.SpotLegend { // 🌠 用哪種釣法釣得到
		return "｜" + p.s(fishing.BetNames[fishing.HomeMethod(x.Layer)])
	}
	var hints []string
	if spotCaught >= 10 {
		hints = append(hints, fishing.TemperEmoji[x.Temper]+" "+p.s(fishing.TemperNames[x.Temper]))
	}
	if spotCaught >= 30 {
		switch {
		case x.Predator:
			hints = append(hints, p.s("🎣 路亞容易"))
		case x.Layer == "bottom":
			hints = append(hints, p.s("⚓ 底釣容易"))
		case x.Layer == fishing.FloatLayer(x.Spot):
			easy := "🎈 浮釣容易"
			if x.Spot == fishing.SpotAbyss {
				easy = "🎈 懸浮釣容易"
			}
			hints = append(hints, p.s(easy))
		}
		if x.Tide != "" {
			hints = append(hints, p.s(fishing.TideLabel(x.Tide)))
		}
	}
	if len(hints) == 0 {
		return ""
	}
	return "｜" + strings.Join(hints, "｜")
}

func (p *Panel) buildFishCodex(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(services.FishCodex)
	spot := p.codexSpot
	spotCaught, spotFound, spotTotal := 0, 0, 0
	for _, x := range d.Entries {
		if x.Spot == spot {
			spotCaught += x.Count
			spotTotal++
			if x.Caught {
				spotFound++
			}
		}
	}
	var blocks []string
	for _, r := range fishing.Rarities {
		var rows []services.FishCodexEntry
		var prices []fishing.PriceRow
		for _, x := range d.Entries {
			if x.Rarity == r && x.Spot == spot {
				rows = append(rows, x)
				prices = append(prices, fishing.PriceRow{Rarity: x.Rarity, MinPrice: x.MinPrice, MaxPrice: x.MaxPrice})
			}
		}
		if len(rows) == 0 {
			continue
		}
		var lines []string
		unknown := 0 // 沒釣過、也還沒有任何提示的魚合成一行（2026-12-22）
		for _, x := range rows {
			hint := p.codexHint(x, spotCaught)
			if !x.Caught && hint == "" && len(x.BaitNames) == 0 && x.LimitText == "" {
				unknown++
				continue
			}
			line := p.f("❓ ？？？　💰 %d–%d", x.MinPrice, x.MaxPrice) + hint
			if x.Caught {
				best := 0
				if x.BestWeight != nil {
					best = *x.BestWeight
				}
				line = p.f("%s **%s** ×%d　最重 %s　💰 %d–%d", x.Emoji, p.s(x.Name), x.Count, fishing.WeightText(best), x.MinPrice, x.MaxPrice) +
					"\n　" + p.codexHabits(x)
				if x.Spot == fishing.SpotLegend { // 線索比較長：價格看上面的稀有度，30 種才放得下一頁
					line = fmt.Sprintf("%s **%s** ×%d　", x.Emoji, p.s(x.Name), x.Count) + p.f("🏋️ 最重 %s", fishing.WeightText(best)) + "\n　" + p.codexHabits(x)
				}
			}
			if len(x.BaitNames) > 0 {
				line += p.s("　🔒 需要") + strings.Join(x.BaitNames, p.s("或"))
			}
			if x.LimitText != "" {
				line += p.s("　") + x.LimitText
			}
			lines = append(lines, line)
		}
		if unknown > 0 {
			lines = append(lines, p.f("❓ 還有 **%d** 種沒釣過", unknown))
		}
		lo, hi, _ := fishing.PriceSpan(prices, r)
		blocks = append(blocks, p.f("**%s**（%s–%s 金）\n%s", rarityTag(r), money(lo), money(hi), strings.Join(lines, "\n")))
	}
	hint := p.f("在%s釣到 10 條後，❓ 會多顯示個性；30 條後再多顯示好用的釣法和潮汐（目前 %d 條）", p.s(fishing.SpotLabel(spot)), spotCaught)
	if spot == fishing.SpotLegend {
		hint = p.s("🌌 每種魚後面寫的是用哪種釣法遇得到，三種都試試才能收集完")
	}
	e := &ui.Embed{Title: p.s("📖 魚類圖鑑"), Color: Sea, Description: runes(p.f("已發現 **%d / %d** 種（%s **%d / %d**）\n%s\n%s\n%s\n%s",
		d.Discovered, d.Total, p.s(fishing.SpotLabel(spot)), spotFound, spotTotal, Line, strings.Join(blocks, "\n\n"), Line, hint), 4000),
		Footer: p.s("釣到一次就會登記；賣掉的魚也算。❓ 是還沒釣過的魚。🔒 要裝備指定的魚餌才釣得到；季節每 14 天輪替（冬→春→夏→秋），時段是台灣時間。")}
	var spots []option
	for _, s := range []int{fishing.SpotCreek, fishing.SpotCoast, fishing.SpotOffshore, fishing.SpotAbyss, fishing.SpotLegend} {
		if s != spot {
			spots = append(spots, option{p.s(fishing.SpotLabel(s)), strconv.Itoa(s), "", ""})
		}
	}
	p.selectMenu(p.f("📍 %s｜看其他釣點的魚…", p.s(fishing.SpotLabel(spot))), spots, func(ctx context.Context, it ui.Interaction, v string) error {
		s, err := strconv.Atoi(v)
		if err != nil {
			return err
		}
		p.codexSpot = s
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, 1, "")
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: 0})
	p.nav(p.s("回總覽"), "main", btn{emoji: "🏠", row: 0})
	return e, nil
}

type fishRankData struct {
	board  fishrepo.Leaderboard
	global bool
	spot   int
}

func (p *Panel) loadFishRank(ctx context.Context) (any, error) {
	scope := p.groupID
	if p.fishRankGlobal {
		scope = nil
	}
	spot := -1
	if p.fishRankSpot != nil {
		spot = *p.fishRankSpot
	}
	b, spot, err := p.svc().SpotLeaderboard(ctx, p.playerID, scope, spot)
	return fishRankData{b, scope == nil, spot}, err
}

func (p *Panel) buildFishRank(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(fishRankData)
	medal := func(i int) string { return medalOr(i, fmt.Sprintf("`%2d`", i)) }
	catches := make([]string, len(d.board.Catches))
	for i, x := range d.board.Catches {
		catches[i] = p.f("%s **%s**　🐟 %d 隻　🟡 %d", medal(i+1), escapeMD(x.PlayerName), x.Count, x.Legendary)
	}
	best := make([]string, len(d.board.Best))
	for i, x := range d.board.Best {
		best[i] = p.f("%s **%s**　%s%s %s %s　💰 %d", medal(i+1), escapeMD(x.PlayerName), fishing.RarityEmoji[x.Rarity], x.Emoji, x.FishName,
			fishing.WeightText(x.WeightG), x.Price)
	}
	orNone := func(lines []string) string {
		if len(lines) == 0 {
			return p.s("還沒有人釣到魚")
		}
		return strings.Join(lines, "\n")
	}
	scope := p.s("本伺服器")
	if d.global {
		scope = p.s("全部玩家")
	}
	e := &ui.Embed{Title: p.f("🏆 釣魚排行榜（%s）", scope) + "｜" + p.s(fishing.SpotLabel(d.spot)), Color: Gold, Description: runes(
		p.s("**🐟 捕獲數**\n")+orNone(catches)+p.f("\n\n%s\n**💎 最有價值的一隻魚**\n", Line)+orNone(best), 4000),
		Footer: p.s("各釣點分開排名，只算手動釣到的魚。")}
	// 2026-12-21 釣魚深化：依釣點分頁（預設打開目前所在的釣點）
	var spots []option
	for spot := fishing.SpotCreek; spot <= fishing.SpotLegend; spot++ {
		if spot != d.spot {
			spots = append(spots, option{p.s(fishing.SpotLabel(spot)), strconv.Itoa(spot), "", ""})
		}
	}
	p.selectMenu(p.f("📍 %s｜看其他釣點的排行…", p.s(fishing.SpotLabel(d.spot))), spots, func(ctx context.Context, it ui.Interaction, v string) error {
		spot, err := strconv.Atoi(v)
		if err != nil {
			return err
		}
		p.fishRankSpot = &spot
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, 1, "")
	if p.groupID != nil {
		label := p.s("看全部玩家")
		if d.global {
			label = p.s("看本伺服器")
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			p.fishRankGlobal = !p.fishRankGlobal
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}, btn{emoji: "🔁", row: 0})
	}
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: 0})
	p.nav(p.s("回總覽"), "main", btn{emoji: "🏠", row: 0})
	return e, nil
}

// ======================================================================
// 釣具商店（商店的第二個分頁）
// ======================================================================

func (p *Panel) loadFishShop(ctx context.Context) (any, error) {
	return p.svc().FishingShop(ctx, p.playerID)
}

// 釣具商店的兩頁（2026-12-26 使用者要求魚餌和釣具分開買）：魚餌常常要補，魚竿、魚線買一次就好，放在同一張選單裡很難找。
const (
	fishShopBait = "bait"
	fishShopGear = "gear"
)

// fishShopPage 現在看哪一頁；沒有選過時，魚竿和魚線都有了就看魚餌，還沒有就先看魚竿、魚線。
func (p *Panel) fishShopPage(items []services.GearView) string {
	if p.fishShopTab != "" {
		return p.fishShopTab
	}
	for _, kind := range []string{"rod", "line"} {
		if !slices.ContainsFunc(items, func(i services.GearView) bool { return i.Kind == kind && i.Owned }) {
			return fishShopGear
		}
	}
	return fishShopBait
}

// fishShopSwitch 換到另一頁的按鈕。
func (p *Panel) fishShopSwitch(tab string, row int) {
	to, label, o := fishShopBait, p.s("魚餌"), btn{emoji: fishing.GearKindEmoji["bait"], style: ui.Primary, row: row}
	if tab == fishShopBait {
		to, label, o.emoji, o.short = fishShopGear, p.s("魚竿、魚線"), fishing.GearKindEmoji["rod"], p.s("竿線")
	}
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		p.fishShopTab, p.picker, p.confirm = to, nil, ""
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, o)
}

func (p *Panel) buildFishShop(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(services.FishingShop)
	tab := p.fishShopPage(d.Items)
	d.Items = slices.DeleteFunc(slices.Clone(d.Items), func(i services.GearView) bool { return (i.Kind == "bait") != (tab == fishShopBait) })
	selected := ""
	if p.picker != nil {
		selected = p.picker.Key
	}
	blocks, locked := map[string][]string{}, map[string][]string{} // 2026-12-22 精簡：還沒解鎖的同一類合成一行
	for _, i := range d.Items {
		if !i.Active && !i.Owned {
			continue
		}
		if !i.Unlocked && !i.Owned {
			locked[i.Kind] = append(locked[i.Kind], p.f("%s Lv.%d", p.s(i.Name), i.RequiredLevel))
			continue
		}
		var state string
		equipped := ""
		if i.Equipped {
			equipped = p.s("　🟢 裝備中")
		}
		switch {
		case !i.Unlocked:
			state = p.f("🔒 農場 Lv.%d 解鎖", i.RequiredLevel)
		case i.Kind == "bait":
			state = p.f("🎒 持有 **%d**", i.Quantity) + equipped
		case i.Owned:
			state = p.s("✅ 已擁有") + equipped
		default:
			state = p.f("💰 **%s** 金", money(d.Sea.Cost(i.Price)))
		}
		if i.Kind == "bait" && i.Unlocked {
			state = p.f("💰 **%s** 金　", seaPrice(d.Sea, i.Price)) + state
		}
		stock := ""
		if i.Stock != nil {
			stock = p.f("　📦 庫存 %d", *i.Stock)
		}
		mark := ""
		if "fish:"+i.Code == selected {
			mark = "▶ "
		}
		blocks[i.Kind] = append(blocks[i.Kind], p.f("%s%s **%s**　%s%s\n　%s", mark, i.Emoji, p.s(i.Name), state, stock, p.s(i.EffectsText)))
	}
	var parts []string
	for _, kind := range fishing.GearKinds {
		if len(locked[kind]) > 0 {
			blocks[kind] = append(blocks[kind], p.s("🔒 農場升級後解鎖：")+strings.Join(locked[kind], p.s("、")))
		}
		if len(blocks[kind]) > 0 {
			parts = append(parts, fmt.Sprintf("**%s %s**\n", fishing.GearKindEmoji[kind], fishing.GearKindNames[kind])+strings.Join(blocks[kind], "\n"))
		}
	}
	gold := p.f("💰 你的金幣：**%s**", money(d.Gold))
	if note := p.merchantLine(d.Sea); note != "" { // 🧭 出航中：航海船商（2026-12-26）
		gold = note + "\n" + gold
	}
	parts = append(parts, gold)
	title, placeholder := p.s("🎣 ✦ 釣具商店｜魚竿、魚線 ✦"), p.s("🎋 選擇要買的魚竿、魚線…")
	if tab == fishShopBait {
		title, placeholder = p.s("🎣 ✦ 釣具商店｜魚餌 ✦"), p.s("🪱 選擇要買的魚餌…")
	}
	switch {
	case d.Sea.AtSea() && tab == fishShopBait:
		title = p.s("🧭 ✦ 航海船商｜魚餌 ✦")
	case d.Sea.AtSea():
		title = p.s("🧭 ✦ 航海船商｜魚竿、魚線 ✦")
	}
	e := &ui.Embed{Title: title, Color: Sea, Description: runes(strings.Join(parts, "\n\n"), 4000)}
	// makePicker 依目前資料建立選取的商品（2026-11-16：保留選取的商品每次重繪都重建，金幣不足、可買數量才會跟著購買後的金幣更新）
	makePicker := func(key string) (*Picker, error) {
		var pk *Picker
		code := strings.TrimPrefix(key, "fish:")
		idx := slices.IndexFunc(d.Items, func(g services.GearView) bool { return g.Code == code })
		if idx < 0 {
			return nil, gameerr.NotFoundf("找不到這個商品。")
		}
		i := d.Items[idx]
		buy := func(ctx context.Context, q int) (string, error) {
			r, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "buy_fishing_gear", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().BuyFishingGear(ctx, p.playerID, code, q)
			})
			if err != nil {
				return "", err
			}
			return p.f("%s\n💰 剩餘金幣 **%s**", r.Message, money(r.Gold)), nil
		}
		label := i.Emoji + " " + p.s(i.Name)
		if i.Kind == "bait" {
			pk = &Picker{Key: key, Label: label, PriceText: p.f("每個 %s 金", seaPrice(d.Sea, i.Price)), Verb: p.s("買"),
				Max: max(1, min(fishing.BaitMaxBuy, d.Sea.Affordable(d.Gold, i.Price))), Short: shortOf(d.Gold, d.Sea.Cost(i.Price)), Presets: []int{1, 10, 50, 100}, Keep: true, Run: buy}
			if d.Sea.AtSea() { // 船商的單價可能有小數：按鈕直接寫總價
				pk.LabelFor = func(q int) string { return p.f("買 %d（%s 金）", q, money(d.Sea.Cost(i.Price*q))) }
			}
		} else {
			pk = &Picker{Key: key, Label: label, PriceText: money(d.Sea.Cost(i.Price)) + p.s(" 金"), Confirm: true, Max: 1, Short: shortOf(d.Gold, d.Sea.Cost(i.Price)), Run: buy}
		}
		return pk, nil
	}
	pick := func(ctx context.Context, it ui.Interaction, key string) error {
		pk, err := makePicker(key)
		if err != nil {
			return err
		}
		p.picker = pk
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}
	if p.picker != nil && p.picker.Keep {
		p.picker, _ = makePicker(p.picker.Key) // 商品已經下架時取消選取
	}
	if p.picker != nil {
		hint := p.s("👇 按下方的數量按鈕購買")
		if p.picker.Confirm {
			hint = p.s("👇 按「確認購買」完成購買")
		}
		if n := slices.IndexFunc(d.Items, func(g services.GearView) bool { return "fish:"+g.Code == p.picker.Key }); n >= 0 && d.Items[n].Description != "" {
			hint = "📝 " + p.s(d.Items[n].Description) + "\n" + hint
		}
		e.AddField(p.s("🛒 已選擇"), p.f("**%s**（%s）\n%s", p.picker.Label, p.picker.PriceText, hint), false)
	} else {
		e.Footer = p.s("👇 從選單選一件，看說明和購買。買第一件會自動裝備。")
	}
	var options []option
	for _, i := range d.Items {
		if i.Active && i.Unlocked && (i.Kind == "bait" || !i.Owned) && (i.Stock == nil || *i.Stock > 0) {
			options = append(options, option{p.s(i.Name), "fish:" + i.Code, p.f("%s｜💰 %s 金｜%s", p.s(i.KindName), seaPrice(d.Sea, i.Price), p.s(i.EffectsText)), i.Emoji})
		}
	}
	p.selectMenu(placeholder, options, pick, 0, selected)
	if p.picker != nil {
		p.quantityButtons(1)
	} else {
		p.sellGearRow(e, d.Items, 1) // 2026-12-21：賣掉不要的釣具（第 1 列在選了商品時是數量按鈕）
	}
	p.equipSelect(d.Items, nil, 2)
	if d.Sea.AtSea() { // 岸上的其他商店關門；船上道具在漁船頁買（沒有船的船員不能用道具，不放）
		if d.Sea.Boat {
			p.nav(p.s("船上道具"), "boat", btn{emoji: "🧰", style: ui.Primary, row: 3})
		}
	} else {
		p.shopTabs(3, shopTabFish)
	}
	p.fishShopSwitch(tab, 4)
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: 4})
	p.nav(p.s("回總覽"), "main", btn{emoji: "🏠", row: 4})
	return e, nil
}

// sellGearRow 釣具商店「💰 賣掉不要的釣具」（2026-12-21 使用者要求，Go 版新增）：過渡用的魚竿、魚線、剩下的魚餌太多，
// 更換裝備的選單很擠。選了以後同一列換成確認、取消按鈕（p.confirm = "sell_gear:代碼"）；裝備中的不列出。
func (p *Panel) sellGearRow(e *ui.Embed, items []services.GearView, row int) {
	if code, ok := strings.CutPrefix(p.confirm, "sell_gear:"); ok {
		idx := slices.IndexFunc(items, func(g services.GearView) bool { return g.Code == code && g.Owned && !g.Equipped })
		if idx >= 0 {
			i := items[idx]
			qty := 1
			if i.Kind == "bait" {
				qty = i.Quantity
			}
			gold := services.GearSellValue(i.Price, qty)
			e.AddField(p.s("⚠️ 確認賣掉"), p.f("%s **%s** ×%d，拿回 **%s** 金幣（商店價格的 %d%%）",
				i.Emoji, p.s(i.Name), qty, money(gold), fishing.GearSellPct), false)
			p.button(p.f("確認賣掉（+%s 金）", money(gold)), func(ctx context.Context, it ui.Interaction) error {
				p.act(ctx, it, p.call("sell_fishing_gear", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().SellFishingGear(ctx, p.playerID, code)
				}), actOpts{})
				return nil
			}, btn{emoji: "✅", row: row, style: ui.Danger})
			p.button(p.s("取消"), func(ctx context.Context, it ui.Interaction) error {
				p.confirm = ""
				p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
				return nil
			}, btn{emoji: "✖️", row: row})
			return
		}
		p.confirm = ""
	}
	var options []option
	for _, i := range items {
		if !i.Owned || i.Equipped {
			continue
		}
		qty := 1
		if i.Kind == "bait" {
			qty = i.Quantity
		}
		options = append(options, option{p.f("賣掉%s：%s ×%d", p.s(i.KindName), p.s(i.Name), qty), i.Code,
			p.f("拿回 %s 金幣（商店價格的 %d%%）", money(services.GearSellValue(i.Price, qty)), fishing.GearSellPct), i.Emoji})
	}
	p.selectMenu(p.s("💰 賣掉不要的釣具…"), options, func(ctx context.Context, it ui.Interaction, code string) error {
		p.confirm = "sell_gear:" + code
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, row, "")
}

// ======================================================================
// 週末釣魚大賽（Go 版新增，2026-12-04）
// ======================================================================

// luckLine 釣魚中心：今天有提高稀有度的限時活動（"" = 沒有；不是空字串時結尾有換行；2026-12-25）。
func (p *Panel) luckLine(event string) string {
	if event == "" {
		return ""
	}
	return p.f("🔥 **%s**：稀有以上的機率提高，已經算進上面的機率\n", p.s(event))
}

// cupLine 釣魚中心的大賽狀態（"" = 關閉；不是空字串時結尾有換行）。
func (p *Panel) cupLine(c *services.CupStatus) string {
	if c == nil {
		return ""
	}
	fish := c.Fish.Emoji + " " + p.s(c.Fish.Name)
	if c.Multiplier > 1 { // 輪流換釣點（第 9 批）
		fish += p.f("（%s週，獎金 ×%d）", p.s(fishing.SpotLabel(c.Spot)), c.Multiplier)
	}
	if !c.Running {
		if c.Global { // 全伺服器一起比（2026-12-27 使用者要求，2027-01-02 那一場起）
			return p.f("🏅 全伺服器釣魚大賽：%s 開始，指定魚種 %s\n", ts(&c.StartsAt), fish)
		}
		return p.f("🏅 週末釣魚大賽：%s 開始，指定魚種 %s\n", ts(&c.StartsAt), fish)
	}
	line := p.f("🏅 **釣魚大賽進行中**（%s 結束）：指定魚種 %s", ts(&c.EndsAt), fish)
	if c.Global {
		line = p.f("🏅 **全伺服器釣魚大賽進行中**（%s 結束）：指定魚種 %s", ts(&c.EndsAt), fish)
	}
	switch {
	case !c.HasGroup:
		line += p.s("｜在伺服器裡釣才算成績")
	case c.Mine != nil:
		line += p.f("｜我的最佳 **%s**，第 **%d** / %d 名", fishing.WeightText(c.Mine.WeightG), c.Mine.Rank, c.Participants)
		if len(c.Top) > 0 && c.Top[0].FarmID != c.Mine.FarmID {
			line += p.f("（冠軍 %s）", fishing.WeightText(c.Top[0].WeightG))
		}
	case len(c.Top) > 0:
		line += p.f("｜目前冠軍 %s，你還沒釣到", fishing.WeightText(c.Top[0].WeightG))
	default:
		line += p.s("｜還沒有人釣到，搶頭香！")
	}
	return line + "\n"
}

func (p *Panel) loadFishCup(ctx context.Context) (any, error) {
	return p.svc().FishingCupBoard(ctx, p.playerID, p.cupPage+1)
}

func (p *Panel) buildFishCup(_ context.Context, data any) (*ui.Embed, error) {
	b := data.(services.CupBoard)
	p.cupPage = b.Page - 1
	cfg := fishcup.Current()
	fish := b.Fish.Emoji + " " + p.s(b.Fish.Name)
	head := p.f("指定魚種：%s（%s～%s）\n只算在這個伺服器「手動」釣到的指定魚，比最重的一條；同重量先釣到的贏。",
		fish, ts(&b.StartsAt, "f"), ts(&b.EndsAt, "f"))
	if b.Global {
		head = p.f("指定魚種：%s（%s～%s）\n🌏 **全伺服器一起比**：「手動」釣到的指定魚，比最重的一條；在哪個伺服器釣都算，同重量先釣到的贏。",
			fish, ts(&b.StartsAt, "f"), ts(&b.EndsAt, "f"))
	}
	if !b.Running {
		head = p.f("上一場結果（%s）\n下一場：%s 開始", fish, ts(ptr(fishcup.NextStart(time.Now()))))
	}
	if !b.Global { // 畫面上還是以前各伺服器自己比的那一場
		head += "\n" + p.s("🌏 下一場起改成全伺服器一起比，獎品只有一份")
	}
	mult := max(1, b.Multiplier)
	prizes := p.f("📍 這一場：%s（4 週一輪：🏞️ 小溪 → 🌊 海岸 ×2 → 🏞️ 小溪 → ⛵ 外海 ×4，倍數只算金幣；只有解鎖這個釣點的人釣得到指定魚）\n",
		p.s(fishing.SpotLabel(b.Spot)))
	tickets := false
	for i, gold := range cfg.Prizes { // 🎫 出航券（2026-12-27 使用者要求）
		line := p.f("%s **%s** 金", medalOr(i+1, ""), money(gold*mult))
		for _, x := range cfg.Tickets(i+1, cfg.MinParticipants) {
			line += p.f("＋%s ×%d", p.s(boat.ItemLabel(x.Code)), x.Qty)
			tickets = true
		}
		prizes += line + "\n"
	}
	prizes += p.f("至少 %d 人參加才頒發前三名；冠軍第一次得到名牌「🎣 釣魚冠軍」", cfg.MinParticipants) + "\n"
	if tickets {
		prizes += p.s("🎫 出航券：沒有船、漁船整備中也能組隊出航 1 次") + "\n"
	}
	prizes += p.f("🎁 參加獎：%s 金＋藏寶圖碎片 ×%d", money(cfg.ParticipationGold*mult), cfg.Fragments)
	var rows []string
	for _, r := range b.Rows {
		rows = append(rows, p.f("%s **%s**　%s", medalOr(r.Rank, fmt.Sprintf("`%2d`", r.Rank)), escapeMD(r.Name), fishing.WeightText(r.WeightG)))
	}
	body := p.s("還沒有人釣到指定魚。")
	switch {
	case !b.HasGroup:
		body = p.s("要在伺服器裡打開面板才看得到這個伺服器的排名。")
	case len(rows) > 0:
		body = strings.Join(rows, "\n")
	}
	mine := ""
	if b.Mine != nil {
		mine = p.f("\n%s\n🎣 我的成績：第 **%d** 名，%s", Line, b.Mine.Rank, fishing.WeightText(b.Mine.WeightG))
	}
	e := &ui.Embed{Title: p.s("🏅 週末釣魚大賽"), Color: Sea, Description: runes(
		head+"\n"+prizes+"\n"+Line+"\n"+p.f("**排名**（%d 人參加）\n", b.Participants)+body+mine, 4000)}
	p.pageButtons("", &p.cupPage, b.Pages, 0, "fish_cup")
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: 1})
	p.nav(p.s("回總覽"), "main", btn{emoji: "🏠", row: 1})
	return e, nil
}
