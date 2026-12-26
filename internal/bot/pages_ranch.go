package bot

// 面板頁面：動物、寵物、加工、建造設施、防守（對應 Python panels.py 的同名區段：_build_animals、_build_pets、
// _build_craft、_build_build、_build_defense、_report）。賭場已在 2026-12-18 移除（使用者要求）。

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/pets"
	"farmgm/internal/game/upgrades"
	"farmgm/internal/repositories/steals"
	"farmgm/internal/services"
)

// petLine 寵物一行說明（動物頁與寵物頁共用）。
func petLine(x services.PetView) string {
	if !x.Owned {
		return fmt.Sprintf("%s **%s**　🔒 還沒有領養", x.Emoji, x.Name)
	}
	return fmt.Sprintf("%s **%s**　Lv **%d/%d**　✨ %s", x.Emoji, x.Name, *x.Level, x.MaxLevel, x.Effect)
}

// percent Python f"{x:.0%}"。
func percent(x float64) string { return fmt.Sprintf("%.0f%%", x*100) }

func animalEmoji(code string) string { return lookupOr(AnimalEmoji, code, "🐾") }

// ======================================================================
// 動物
// ======================================================================

type animalsData struct {
	animals  []services.AnimalView
	status   services.AnimalStatus
	types    []services.AnimalTypeView
	workshop services.WorkshopStatus
	pets     []services.PetView
}

func (p *Panel) loadAnimals(ctx context.Context) (any, error) {
	svc, pid := p.svc(), p.playerID
	var d animalsData
	var err error
	if d.animals, err = svc.ListAnimals(ctx, pid); err != nil {
		return nil, err
	}
	if d.status, err = svc.AnimalStatus(ctx, pid); err != nil {
		return nil, err
	}
	if d.types, err = svc.AnimalTypes(ctx, true); err != nil {
		return nil, err
	}
	if d.workshop, err = svc.WorkshopStatus(ctx, pid); err != nil {
		return nil, err
	}
	if d.pets, err = svc.PetStatus(ctx, pid); err != nil {
		return nil, err
	}
	return d, nil
}

// collectAll 收集所有可收集的動物產品；遊戲規則錯誤列在「未完成」，其他錯誤直接回傳。
func (p *Panel) collectAll(ctx context.Context) (string, error) {
	list, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "list_animals", func(ctx context.Context) ([]services.AnimalView, error) {
		return p.svc().ListAnimals(ctx, p.playerID)
	})
	if err != nil {
		return "", err
	}
	var ready []int
	for _, a := range list {
		if a.State == "ready" {
			ready = append(ready, a.AnimalNo)
		}
	}
	if len(ready) == 0 {
		return "", gameerr.Validationf("目前沒有可以收集的動物產品。")
	}
	ok := 0
	var failed, extra []string
	count := map[string]int{} // 學院特效 → 觸發幾次（2026-12-11）
	for _, n := range ready {
		r, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "collect_animal", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().CollectAnimal(ctx, p.playerID, n)
		})
		if err != nil {
			if _, isGame := gameerr.As(err); isGame {
				failed = append(failed, p.f("#%d：%s", n, cleanMessage(p.msg(err))))
				continue
			}
			return "", err
		}
		ok++
		for _, x := range r.Extra {
			if count[x]++; count[x] == 1 {
				extra = append(extra, x)
			}
		}
	}
	if ok == 0 { // 一隻都沒收到（通常是背包滿了）：直接說原因，不顯示成功
		return "", gameerr.Validationf("沒有收到任何產品：%s", strings.Join(failed[:min(3, len(failed))], p.s("；")))
	}
	text := p.f("收集 %d 隻動物的產品。", ok)
	if len(extra) > 0 {
		for i, x := range extra {
			extra[i] = fmt.Sprintf("%s ×%d", x, count[x])
		}
		text += p.f("🎓 學院：%s。", strings.Join(extra, p.s("、")))
	}
	if len(failed) > 0 {
		text += p.s(" 未完成：") + strings.Join(failed[:min(3, len(failed))], p.s("；"))
	}
	return text, nil
}

// feedAll 餵食所有待餵食的動物（動物頁與總覽共用）。
func (p *Panel) feedAll(ctx context.Context, it ui.Interaction) error {
	p.act(ctx, it, p.call("feed_all", func(ctx context.Context) (services.ActionResult, error) {
		return p.svc().FeedAll(ctx, p.playerID)
	}), actOpts{})
	return nil
}

// animalLines 我的動物：同一種動物合成一行，寫各種狀態有幾隻（2026-12-22 精簡，原本每隻一行）。
func (p *Panel) animalLines(animals []services.AnimalView) []string {
	type group struct {
		first                  services.AnimalView
		n, ready, busy, hungry int
		products               int
		next                   *time.Time
	}
	groups := map[string]*group{}
	var order []string
	for _, a := range animals {
		g := groups[a.Code]
		if g == nil {
			g = &group{first: a}
			groups[a.Code] = g
			order = append(order, a.Code)
		}
		g.n++
		switch a.State {
		case "producing":
			g.busy++
			if a.ReadyAt != nil && (g.next == nil || a.ReadyAt.Before(*g.next)) {
				g.next = a.ReadyAt
			}
		case "ready":
			g.ready++
			g.products += a.ProductQuantity
		default:
			g.hungry++
		}
	}
	var lines []string
	for _, code := range order {
		g := groups[code]
		var parts []string
		if g.ready > 0 {
			parts = append(parts, p.f("✅ 可收集 %d 隻（%s ×%d）", g.ready, p.s(g.first.ProductName), g.products))
		}
		if g.busy > 0 {
			parts = append(parts, p.f("⏳ 生產中 %d 隻，最快%s", g.busy, ts(g.next)))
		}
		if g.hungry > 0 {
			parts = append(parts, p.f("🍽️ 待餵食 %d 隻（每隻 %s 金）", g.hungry, money(g.first.FeedCost)))
		}
		lines = append(lines, p.f("%s **%s** ×%d　%s", animalEmoji(code), p.s(g.first.Name), g.n, strings.Join(parts, "　")))
	}
	return lines
}

func (p *Panel) buildAnimals(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(animalsData)
	st := d.status
	lines := p.animalLines(d.animals)
	barns := d.workshop.Counts["barn"]
	barn := balance.BuildingOf("barn")
	var shop []string
	for _, t := range d.types {
		shop = append(shop, p.f("%s **%s**　餵 %s 金，%s後產 %s ×%d（每個賣 %s 金）",
			animalEmoji(t.Code), p.s(t.Name), money(t.FeedCost), p.dur(true, t.CycleSeconds), p.s(t.ProductName), t.ProductQuantity, money(t.ProductPrice)))
	}
	var mine any = p.s("還沒有動物，從下方選單購買。")
	if barns == 0 {
		mine = p.s("還沒有動物。先建造畜舍，再購買動物。")
	}
	if len(lines) > 0 {
		mine = Section{Title: p.s("我的動物"), Lines: lines}
	}
	var petNames []string // 效果與升級在「🐾 寵物」頁
	for _, x := range d.pets {
		if x.Owned {
			petNames = append(petNames, fmt.Sprintf("%s %s Lv%d", x.Emoji, p.s(x.Name), *x.Level))
		}
	}
	petsLine := ""
	if len(petNames) > 0 {
		petsLine = p.s("🐾 寵物：") + strings.Join(petNames, "　")
	}
	e := &ui.Embed{Title: p.f("🐔 ✦ 動物（%d/%d）✦", st.Used, st.Capacity), Color: Green, Description: sections(
		Section{Title: p.s("🛒 動物商店"), Lines: shop},
		p.f("🏚️ %s **%d/%d** 座（每座養 %d 隻）", p.s(barn.Name), barns, barn.MaxPerFarm, d.workshop.BarnSlots),
		petsLine,
		mine,
	)}
	if p.picker != nil {
		e.AddField(p.s("🛒 已選擇"), p.f("**%s**\n👇 按下方的數量按鈕購買", p.picker.Label), false)
	}
	c := st.Counts

	p.button(p.f("全部餵食（%s 金）", money(st.FeedCostAll)), p.feedAll, btn{emoji: "🍽️", row: 0, disabled: c["hungry"] == 0, style: ui.Primary,
		short: p.f("餵食 %s 金", money(st.FeedCostAll))})
	p.button(p.s("收集全部"), func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.collectAll, actOpts{})
		return nil
	}, btn{emoji: "🧺", row: 0, disabled: c["ready"] == 0, style: ui.Success})
	p.button(p.f("建造%s（%s 金）", p.s(barn.Name), money(barn.Price)), func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("build", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().Build(ctx, p.playerID, "barn")
		}), actOpts{})
		return nil
	}, btn{emoji: "🏚️", row: 0, disabled: barns >= barn.MaxPerFarm || st.Gold < barn.Price, short: p.f("畜舍 %s 金", money(barn.Price))})
	p.nav(p.s("寵物"), "pets", btn{emoji: "🐾", row: 0, style: ui.Primary})

	pick := func(ctx context.Context, it ui.Interaction, code string) error {
		i := slices.IndexFunc(d.types, func(t services.AnimalTypeView) bool { return t.Code == code })
		if i < 0 {
			return gameerr.NotFoundf("找不到這個商品。")
		}
		t := d.types[i]
		free := max(1, st.Capacity-st.Used)
		// 沒有空欄位時不顯示「買 1」（按了才看到錯誤），直接說明要先做什麼
		short := ""
		switch {
		case barns == 0:
			short = p.s("還沒有畜舍，先按「建造") + p.s(barn.Name) + p.s("」")
		case st.Capacity-st.Used <= 0:
			short = p.s("欄位已滿，先建造") + p.s(barn.Name) + p.s("或放生動物")
		}
		p.picker = &Picker{Key: code, Label: p.f("%s %s（每隻 %s 金，剩餘欄位 %d）", animalEmoji(code), p.s(t.Name), money(t.Price), st.Capacity-st.Used),
			Verb: p.s("買"), Max: min(balance.AnimalMaxBuy, free), Presets: []int{1, 2, 4}, Short: short,
			Run: p.callQty("buy_animals", func(ctx context.Context, q int) (services.ActionResult, error) {
				return p.svc().BuyAnimals(ctx, p.playerID, code, q)
			})}
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}
	options := make([]option, len(d.types))
	for i, t := range d.types {
		options[i] = option{p.s(t.Name), t.Code, p.f("💰 %s 金｜產%s", money(t.Price), p.s(t.ProductName)), animalEmoji(t.Code)}
	}
	selected := ""
	if p.picker != nil {
		selected = p.picker.Key
	}
	p.selectMenu(p.s("🛒 購買動物…"), options, pick, 1, selected)
	p.quantityButtons(2)

	// 放生：先選動物，再按一次「確認放生」（不退款，不能復原）
	releasing, isReleasing := strings.CutPrefix(p.confirm, "release:")
	pickRelease := func(ctx context.Context, it ui.Interaction, value string) error {
		i := slices.IndexFunc(d.animals, func(a services.AnimalView) bool { return fmt.Sprint(a.AnimalNo) == value })
		if i < 0 {
			return gameerr.NotFoundf("找不到這個項目。")
		}
		a := d.animals[i]
		if a.State == "ready" { // 按了確認也不能放生：直接說要先收集
			p.confirm = ""
			p.refresh(ctx, it, p.f("⚠️ %s#%s 還有%s沒收集，先收集再放生。", p.s(a.Name), value, p.s(a.ProductName)), nil, p.s("重繪"), time.Time{})
			return nil
		}
		p.picker, p.confirm = nil, "release:"+value
		warn := ""
		if a.State == "producing" {
			warn = p.s("，這次的餵食不會退還")
		}
		p.refresh(ctx, it, p.f("⚠️ 確定要放生 %s#%s 嗎？放生後不會退款%s。再按一次「確認放生」。", p.s(a.Name), value, warn), nil, p.s("重繪"), time.Time{})
		return nil
	}
	stateText := map[string]string{"producing": p.s("生產中"), "ready": p.s("產品未收集，要先收集"), "hungry": p.s("待餵食")}
	var release []option
	for _, a := range d.animals[:min(len(d.animals), ui.MaxOptions)] {
		release = append(release, option{fmt.Sprintf("#%d %s", a.AnimalNo, p.s(a.Name)), fmt.Sprint(a.AnimalNo),
			p.f("🕊️ 放生（%s）", stateText[a.State]), animalEmoji(a.Code)})
	}
	p.selectMenu(p.s("🕊️ 放生動物（空出欄位買其他動物）…"), release, pickRelease, 3, releasing)
	if isReleasing {
		no, err := parseAnimalNo(releasing)
		if err != nil {
			return nil, err
		}
		p.button(p.s("確認放生 #")+releasing, func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("release_animal", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().ReleaseAnimal(ctx, p.playerID, no)
			}), actOpts{})
			return nil
		}, btn{emoji: "🕊️", row: 4, style: ui.Danger})
	}
	p.navBack(4)
	p.attachImage(e, p.yardImage(d.workshop, d.animals)) // 圖片在交易外產生
	return e, nil
}

func parseAnimalNo(s string) (int, error) {
	var n int
	if _, err := fmt.Sscan(s, &n); err != nil {
		return 0, gameerr.Validationf("動物編號不正確。")
	}
	return n, nil
}

// ======================================================================
// 寵物（貓、狗、兔子、小鳥、刺蝟）：動物頁的子頁，購買與升級都要再按一次確認
// ======================================================================

type petsData struct {
	pets   []services.PetView
	gold   int
	status services.FarmStatus // 圖片在組畫面時（交易外）產生
	treat  services.BoostView  // 寵物零食（2026-11-18）
}

func (p *Panel) loadPets(ctx context.Context) (any, error) {
	status, err := p.svc().GetFarmStatus(ctx, p.playerID)
	if err != nil {
		return nil, err
	}
	list, err := p.svc().PetStatus(ctx, p.playerID)
	if err != nil {
		return nil, err
	}
	boosts, err := p.svc().Boosts(ctx, p.playerID)
	if err != nil {
		return nil, err
	}
	d := petsData{pets: list, gold: status.Gold, status: status}
	for _, b := range boosts {
		if b.Code == balance.ItemPetTreat {
			d.treat = b
		}
	}
	return d, nil
}

func (p *Panel) buildPets(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(petsData)
	var blocks []string
	for _, x := range d.pets {
		var step string
		switch {
		case x.NextPrice == nil:
			step = p.s("✅ 已達最高等級")
		case !x.Owned:
			step = p.f("🛒 領養 **%s** 金（Lv0 就有 %d%%）", money(*x.NextPrice), x.NextPct)
		default:
			step = p.f("⬆️ 升到 Lv%d：**%s** 金 → %d%%", *x.Level+1, money(*x.NextPrice), x.NextPct)
		}
		block := petLine(x) + "\n　" + step
		if !x.Owned { // 還沒領養才寫牠會做什麼；領養後第一行就有效果
			block = petLine(x) + "\n　📝 " + p.s(x.Role) + "\n　" + step
		}
		if o := x.Odds; o != nil {
			// 2026-11-16 加成明細只列前 3 種作物；2026-12-22 只舉第一種當例子
			if len(o.Crops) > 0 {
				c := o.Crops[0]
				block += p.f("\n　🎲 例如 %s %s每格 %d 個：%s", cropEmoji(c.Code), p.s(c.Name), c.Quantity, c.Text)
			}
		}
		blocks = append(blocks, block)
	}
	// 寵物零食（2026-11-18）：在烘焙坊製作，餵了 6 小時內所有寵物效果 ×1.5
	treat := p.f("🦴 寵物零食：持有 **%d** 個（%s；%s）", d.treat.Have, p.s(d.treat.Desc), d.treat.Recipe)
	if d.treat.ActiveUntil != nil {
		treat += p.f("\n　✨ 零食效果中，%s結束", ts(d.treat.ActiveUntil))
	}
	owned := slices.ContainsFunc(d.pets, func(x services.PetView) bool { return x.Owned })
	// 價格階梯與加成規則已寫在每隻寵物與說明頁，不再整段重複；金幣放最後，貼近領養／升級按鈕
	e := &ui.Embed{Title: p.s("🐾 ✦ 寵物 ✦"), Color: Green, Description: sections(
		Section{Lines: blocks, Sep: "\n\n"},
		treat,
		p.f("💰 你的金幣：**%s**", money(d.gold)),
	)}
	pending, hasPending := strings.CutPrefix(p.confirm, "pet:")
	p.foldHolder = p.s("🐾 選擇要領養或升級的寵物…")
	for _, x := range d.pets {
		if x.NextPrice == nil {
			continue
		}
		verb := p.s("領養")
		if x.Owned {
			verb = p.f("升級 Lv%d", *x.Level+1)
		}
		price := money(*x.NextPrice)
		if hasPending && pending == x.Code {
			p.button(p.f("確認%s%s（%s 金）", verb, p.s(x.Name), price), func(ctx context.Context, it ui.Interaction) error {
				pid, code := p.playerID, x.Code
				if x.Owned {
					p.act(ctx, it, p.call("upgrade_pet", func(ctx context.Context) (services.ActionResult, error) {
						return p.svc().UpgradePet(ctx, pid, code)
					}), actOpts{})
				} else {
					p.act(ctx, it, p.call("buy_pet", func(ctx context.Context) (services.ActionResult, error) {
						return p.svc().BuyPet(ctx, pid, code)
					}), actOpts{})
				}
				return nil
			}, btn{emoji: "✅", row: 0, style: ui.Success})
		} else {
			p.button(p.f("%s%s（%s 金）", verb, p.s(x.Name), price), func(ctx context.Context, it ui.Interaction) error {
				p.confirm = "pet:" + x.Code
				p.refresh(ctx, it, p.f("%s 確定要花 %s 金幣%s%s嗎？再按一次「確認」。", x.Emoji, price, verb, p.s(x.Name)), nil, p.s("重繪"), time.Time{})
				return nil
			}, btn{emoji: x.Emoji, row: 0, disabled: d.gold < *x.NextPrice, fold: 1})
		}
	}
	p.button(p.f("餵寵物零食（持有 %d）", d.treat.Have), func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("use_boost", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().UseBoost(ctx, p.playerID, balance.ItemPetTreat)
		}), actOpts{})
		return nil
	}, btn{emoji: "🦴", row: 1, style: ui.Primary, disabled: d.treat.Have == 0 || !owned})
	p.nav(p.s("回動物"), "animals", btn{emoji: "🐔", row: 1})
	p.navBack(1)
	p.attachImage(e, p.farmImage(d.status)) // 圖片在交易外產生
	return e, nil
}

// ======================================================================
// 加工（開始加工）與建造設施（分開兩頁）
// ======================================================================

type craftData struct {
	workshop services.WorkshopStatus
	recipes  []services.RecipeView
	orders   []services.OrderView
	animals  []services.AnimalView // 建築畫面在組畫面時（交易外）產生
	hints    services.OrderHints   // 訂單要的加工品（只有加工頁，2026-12-24）
}

// loadWorkshop 加工與建造頁共用：設施、配方與建築畫面（orders 只有加工頁需要）。
func (p *Panel) loadWorkshop(ctx context.Context, orders bool) (craftData, error) {
	svc, pid := p.svc(), p.playerID
	var d craftData
	var err error
	if d.workshop, err = svc.WorkshopStatus(ctx, pid); err != nil {
		return d, err
	}
	if d.recipes, err = svc.Recipes(ctx, &pid); err != nil {
		return d, err
	}
	if orders {
		if d.orders, err = svc.CraftOrders(ctx, pid, false, 20); err != nil {
			return d, err
		}
		if d.hints, err = svc.OrderHints(ctx, pid, p.groupID); err != nil {
			return d, err
		}
	}
	if d.animals, err = svc.ListAnimals(ctx, pid); err != nil {
		return d, err
	}
	return d, nil
}

func (p *Panel) loadCraft(ctx context.Context) (any, error) { return p.loadWorkshop(ctx, true) }
func (p *Panel) loadBuild(ctx context.Context) (any, error) { return p.loadWorkshop(ctx, false) }

// collectCrafts 領取所有已完成的加工訂單。
func (p *Panel) collectCrafts(ctx context.Context) (string, error) {
	orders, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "craft_orders", func(ctx context.Context) ([]services.OrderView, error) {
		return p.svc().CraftOrders(ctx, p.playerID, false, 20)
	})
	if err != nil {
		return "", err
	}
	var msgs []string
	for _, o := range orders {
		if o.State != "ready" {
			continue
		}
		r, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "collect_craft", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().CollectCraft(ctx, p.playerID, o.OrderID)
		})
		if _, isGame := gameerr.As(err); isGame && len(msgs) > 0 { // 前面的已經領到了：保留結果，說明剩下的為什麼沒領
			return strings.Join(msgs, " ") + "\n" + p.f("⚠️ %s：%s", p.s("領取加工品"), cleanMessage(p.msg(err))), nil
		}
		if err != nil {
			return "", err
		}
		msgs = append(msgs, r.Message)
	}
	if len(msgs) == 0 {
		return "", gameerr.Validationf("沒有已完成的加工訂單。")
	}
	return strings.Join(msgs, " "), nil
}

// craftProfit 每份加工的損益（2026-11-18）：原料直接賣掉的價值 vs 成品售價；原料或成品沒有售價時不顯示。
func craftProfit(r services.RecipeView) string {
	pct, ok := craftGain(r)
	if !ok {
		return ""
	}
	out := *r.SellPrice * r.OutputQuantity
	diff := out - r.InputValue
	mark := "📈"
	if diff < 0 {
		mark = "📉"
	}
	return fmt.Sprintf("%s 每份：原料直接賣約 %s 金 → 成品 %s 金（%s 金，%+d%%）", mark, money(r.InputValue), money(out),
		signedMoney(diff), pct)
}

// recipeLoses 這一期做這個配方會賠（成品比原料直接賣還便宜）。
func recipeLoses(r services.RecipeView) bool {
	return r.SellPrice != nil && services.RecipeLoses(*r.SellPrice*r.OutputQuantity, r.InputValue)
}

// craftGain 每份賺賠的百分比；算不出來（沒有售價）時 ok = false。
func craftGain(r services.RecipeView) (pct int, ok bool) {
	if r.SellPrice == nil || *r.SellPrice == 0 || r.InputValue == 0 {
		return 0, false
	}
	return (*r.SellPrice*r.OutputQuantity - r.InputValue) * 100 / r.InputValue, true
}

// signedMoney 帶正負號的金額，例如 +1,250、-30。
func signedMoney(n int) string {
	if n < 0 {
		return "-" + money(-n)
	}
	return "+" + money(n)
}

func canMake(r services.RecipeView) int {
	if r.CanMake == nil {
		return 0
	}
	return *r.CanMake
}

// craftChoice 加工頁選單的一項：配方＋品質（2026-12-23）。
type craftChoice struct {
	services.RecipeView
	quality string
	label   string // 名稱（優良以上加上【品質】）
}

// key 選單的值：普通品質是配方代碼，其他是「配方|品質」。
func (c craftChoice) key() string {
	if c.quality == "normal" {
		return c.Code
	}
	return c.Code + "|" + c.quality
}

// craftChoices 這個配方現在可以做的各個品質。
func (p *Panel) craftChoices(r services.RecipeView) []craftChoice {
	var out []craftChoice
	for _, q := range r.Qualities {
		out = append(out, craftChoice{r.ForQuality(q), q.Quality, p.s(r.Name) + services.GeneticsLabelLang(p.lang, q.Quality, "")})
	}
	return out
}

func (p *Panel) buildCraft(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(craftData)
	ws := d.workshop
	var facilities, idle, notBuilt []string // 2026-12-22 精簡：閒置與未建造的各合成一行
	for _, code := range balance.BuildingOrder {
		if code == "barn" {
			continue
		}
		b := balance.BuildingOf(code)
		busy := ws.Busy[code]
		var state string
		switch {
		case ws.Counts[code] == 0:
			notBuilt = append(notBuilt, p.s(b.Name))
			continue
		case busy != nil && busy.State == "in_progress":
			ready := busy.ReadyAt
			state = p.f("⚙️ 加工中：%s ×%d，%s完成", p.orderName(*busy), busy.OutputQuantity, ts(&ready))
			if q := ws.Queued[code]; q != 0 {
				state += p.f("\n　⏳ 排隊 %d 張（最多 %d 張）", q, ws.QueueMax)
			}
			if x := ws.Second[code]; x != nil && x.State == "in_progress" { // 學院「雙生產線」（2026-12-11）
				ready := x.ReadyAt
				state += p.f("\n　⚙️ 第二條線：%s ×%d，%s完成", p.orderName(*x), x.OutputQuantity, ts(&ready))
			}
		case busy != nil:
			state = p.f("✅ %s 完成，可以領取", p.orderName(*busy))
		default:
			idle = append(idle, p.s(b.Name)+levelTag(ws, code))
			continue
		}
		facilities = append(facilities, p.f("🏭 **%s**%s　%s", p.s(b.Name), levelTag(ws, code), state))
	}
	if len(idle) > 0 {
		facilities = append(facilities, p.s("💤 閒置：")+strings.Join(idle, p.s("、")))
	}
	if len(notBuilt) > 0 {
		facilities = append(facilities, p.s("🔒 還沒建造：")+strings.Join(notBuilt, p.s("、")))
	}
	// 只列出「設施已建造、現有原料至少做得出 1 份」的配方（配方很多，全部列出太長；2026-11-13 使用者要求）
	var recipes []string
	var built, makeable []services.RecipeView
	lacking, unbuilt := 0, 0
	for _, r := range d.recipes {
		if !r.Built {
			unbuilt++
			continue
		}
		built = append(built, r)
		if canMake(r) == 0 {
			lacking++
			continue
		}
		makeable = append(makeable, r)
	}
	// 最划算的排最前面（2026-12-22；售價每幾天浮動一次，原本照固定順序，賠錢的常排在最上面）；算不出賺賠的排最後
	slices.SortStableFunc(makeable, func(a, b services.RecipeView) int {
		x, okX := craftGain(a)
		y, okY := craftGain(b)
		if okX != okY {
			return btoi(okY) - btoi(okX)
		}
		return y - x
	})
	// 2026-12-22 精簡：每個配方一行（原本 5 行）；做了會賠的只列名字，選了之後才顯示完整的賺賠
	var losing []string
	for _, r := range makeable {
		gain, ok := craftGain(r)
		if ok && gain < 0 {
			losing = append(losing, p.f("%s %d%%", p.s(r.Name), gain))
			continue
		}
		inputs := make([]string, len(r.InputOrder))
		for i, name := range r.InputOrder {
			inputs[i] = fmt.Sprintf("%s ×%d", p.s(name), r.Inputs[name])
		}
		// 有優良以上的原料時，列出各品質可以做幾份（2026-12-23）
		amount := p.f("可做 **%d** 份", canMake(r))
		if n := len(r.Qualities); n > 1 || (n == 1 && r.Qualities[0].Quality != "normal") {
			var each []string
			for _, q := range r.Qualities {
				each = append(each, p.f("%s **%d** 份", p.s(balance.Qualities[q.Quality]), q.CanMake))
			}
			amount = p.s("可做 ") + strings.Join(each, p.s("、"))
		}
		line := p.f("**%s**　%s　📥 %s", p.s(r.Name), amount, strings.Join(inputs, p.s("、")))
		if ok {
			line = fmt.Sprintf("📈 +%d%%　", gain) + line
		}
		recipes = append(recipes, line)
	}
	if len(losing) > 0 {
		recipes = append(recipes, p.s("📉 現在做會賠：")+strings.Join(losing, p.s("、")))
	}
	var others []string
	if lacking > 0 {
		others = append(others, p.f("%d 個原料不足", lacking))
	}
	if unbuilt > 0 {
		others = append(others, p.f("%d 個需要先建造設施", unbuilt))
	}
	othersNote := ""
	if len(others) > 0 && len(built) > 0 {
		othersNote = p.s("📋 沒列出的配方：") + strings.Join(others, p.s("、")) + p.s("（原料看「📋 售價表」）")
	}
	if len(recipes) == 0 && len(built) > 0 {
		recipes = []string{p.s("目前的原料一份都做不了，先去收成或購買原料吧。")}
	}
	var choices []craftChoice
	for _, r := range makeable {
		choices = append(choices, p.craftChoices(r)...)
	}
	if p.picker != nil { // 每次重繪依最新的原料重算份數按鈕
		most := 0
		if i := slices.IndexFunc(choices, func(c craftChoice) bool { return c.key() == p.picker.Key }); i >= 0 {
			most = canMake(choices[i].RecipeView)
		}
		p.picker.Max, p.picker.Most = max(1, most), most
		p.picker.Presets = nil
		for _, q := range []int{1, 5, most} {
			if 1 <= q && q <= most && !slices.Contains(p.picker.Presets, q) {
				p.picker.Presets = append(p.picker.Presets, q)
			}
		}
		slices.Sort(p.picker.Presets)
	}
	hint := ""
	if len(built) == 0 {
		hint = p.s("💡 還沒有任何加工設施，請先按「🏗️ 建造設施」。")
	}
	e := &ui.Embed{Title: p.s("🏭 ✦ 加工 ✦"), Color: Blue, Description: sections(
		Section{Title: p.s("設施狀態"), Lines: facilities},
		Section{Title: p.s("📖 現在可以做的（和原料直接賣掉相比）"), Lines: recipes},
		othersNote,
		p.orderHints(p.s("🧾 訂單要的加工品、動物產品"), d.hints.Goods),
		hint,
	)}
	if p.picker != nil {
		most := p.picker.Most
		h := p.s("⚠️ 原料不足，一份都做不了")
		if most != 0 {
			h = p.f("最多可做 **%d** 份（一次上限 %d 份）👇 按數量開始加工", most, balance.CraftMaxQuantity)
		}
		if p.picker.PriceText != "" {
			h = p.picker.PriceText + "\n" + h
		}
		e.AddField(p.s("🛒 已選擇"), p.f("**%s**\n%s\n設施忙碌時會排隊（最多 %d 張）；成品的品質和選的相同，品質越好賣越貴",
			p.picker.Label, h, ws.QueueMax), false)
	}
	ready := 0
	for _, o := range d.orders {
		if o.State == "ready" {
			ready++
		}
	}

	pick := func(ctx context.Context, it ui.Interaction, key string) error {
		if turnPage(key, &p.craftPage, pageCount(len(choices), ui.MaxOptions-2)) {
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}
		i := slices.IndexFunc(choices, func(c craftChoice) bool { return c.key() == key })
		if i < 0 {
			return gameerr.NotFoundf("找不到這個項目。")
		}
		r, quality := choices[i], choices[i].quality
		// 份數按鈕（Max／Most／Presets）在 buildCraft 依最新原料計算，只顯示做得出來的份數
		p.picker = &Picker{Key: key, Label: p.f("🏭 %s（%s）", r.label, p.s(r.BuildingName)), Verb: p.s("做"), Max: 1, PriceText: craftProfit(r.RecipeView),
			Run: p.callQty("start_craft", func(ctx context.Context, q int) (services.ActionResult, error) {
				return p.svc().StartCraftQuality(ctx, p.playerID, r.Code, q, quality)
			})}
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}
	options := make([]option, len(choices))
	for i, r := range choices {
		desc := p.f("%s｜%s／份", p.s(r.BuildingName), p.dur(true, r.Seconds))
		if pct, ok := craftGain(r.RecipeView); ok {
			mark := "📈"
			if pct < 0 {
				mark = "📉"
			}
			desc += fmt.Sprintf("｜%s %+d%%", mark, pct)
		}
		if len(r.Qualities) > 1 || r.quality != "normal" {
			desc = p.f("可做 %d 份｜", canMake(r.RecipeView)) + desc
		}
		options[i] = option{r.label, r.key(), desc, "🏭"}
	}
	options, p.craftPage, _ = pagedOptions(options, p.craftPage)
	selected := ""
	if p.picker != nil {
		selected = p.picker.Key
	}
	p.selectMenu(p.s("🏭 開始加工（只列出現在做得出來的配方）…"), options, pick, 0, selected)
	p.quantityButtons(1)
	p.nav(p.s("建造設施"), "build", btn{emoji: "🏗️", row: 2, style: ui.Primary})
	p.button(p.f("領取完成品（%d）", ready), func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.collectCrafts, actOpts{})
		return nil
	}, btn{emoji: "📥", row: 2, disabled: ready == 0, style: ui.Success})
	p.nav(p.s("售價表"), "craft_prices", btn{emoji: "📋", row: 2}) // 2026-11-19：所有加工品的售價與損益
	p.nav(p.s("機器"), "machines", btn{emoji: "🔧", row: 2})
	p.orderHintsButton(d.hints.Goods, 2)
	p.cancelCraftControls(d.orders)
	p.navBack(4)
	p.attachImage(e, p.yardImage(d.workshop, d.animals)) // 圖片在交易外產生
	return e, nil
}

// orderName 加工訂單的成品名稱（優良以上加上【品質】）。
func (p *Panel) orderName(o services.OrderView) string {
	return p.s(o.RecipeName) + services.GeneticsLabelLang(p.lang, o.Quality, "")
}

// levelTag 加工設施的等級標示（已建造且升級過才顯示），例如「 Lv.2（加工時間 -40%）」。
func levelTag(ws services.WorkshopStatus, code string) string {
	lv := ws.Levels[code]
	if ws.Counts[code] == 0 || lv == 0 {
		return ""
	}
	return fmt.Sprintf(" Lv.%d（加工時間 -%d%%）", lv, upgrades.BuildingCutPct(lv))
}

func (p *Panel) buildBuild(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(craftData)
	ws := d.workshop
	var lines []string
	var options, ups []option
	for _, code := range balance.BuildingOrder {
		b := balance.BuildingOf(code)
		var use string
		if code == "barn" {
			use = p.f("安置動物（每座 %d 隻）", ws.BarnSlots)
		} else {
			var names []string
			for _, r := range d.recipes {
				if r.BuildingCode == code {
					names = append(names, p.s(r.Name))
				}
			}
			use = p.s("可加工：") + strings.Join(names, p.s("、"))
		}
		owned := ws.Counts[code]
		state := p.f("💰 **%s** 金（已有 %d/%d）", money(b.Price), owned, b.MaxPerFarm)
		if owned >= b.MaxPerFarm {
			state = p.s("✅ 已建造")
		} else {
			options = append(options, option{p.f("%s（%s 金）", p.s(b.Name), money(b.Price)), code, p.f("已有 %d/%d", owned, b.MaxPerFarm), "🏗️"})
		}
		if balance.Upgradable(code) && owned > 0 {
			lv := ws.Levels[code]
			if lv >= upgrades.BuildingMaxLevel() {
				use += p.f("\n　⬆️ Lv.%d 已滿級：加工時間 -%d%%", lv, upgrades.BuildingCutPct(lv))
			} else {
				use += p.f("\n　⬆️ Lv.%d → Lv.%d：加工時間 -%d%% → -%d%%（%s 金）", lv, lv+1,
					upgrades.BuildingCutPct(lv), upgrades.BuildingCutPct(lv+1), money(upgrades.BuildingUpgradePrice(lv)))
				ups = append(ups, option{p.f("升級%s到 Lv.%d（%s 金）", p.s(b.Name), lv+1, money(upgrades.BuildingUpgradePrice(lv))),
					code, p.f("加工時間 -%d%% → -%d%%", upgrades.BuildingCutPct(lv), upgrades.BuildingCutPct(lv+1)), "⬆️"})
			}
		}
		lines = append(lines, p.f("🏭 **%s**%s　%s\n　%s", p.s(b.Name), levelTag(ws, code), state, use))
	}
	e := &ui.Embed{Title: p.s("🏗️ ✦ 建造設施 ✦"), Color: Blue, Description: sections(
		p.f("💰 你的金幣：**%s**", money(ws.Gold)),
		Section{Title: p.s("設施"), Lines: lines, Sep: "\n\n"},
	)}
	p.selectMenu(p.s("🏗️ 選擇要建造的設施…"), options, func(ctx context.Context, it ui.Interaction, code string) error {
		p.act(ctx, it, p.call("build", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().Build(ctx, p.playerID, code)
		}), actOpts{})
		return nil
	}, 0, "")
	// 加工設施升級（2026-11-17）：選了先顯示確認按鈕，再按一次才扣錢
	upgrading := strings.TrimPrefix(p.confirm, "upgrade:")
	if !strings.HasPrefix(p.confirm, "upgrade:") || !slices.ContainsFunc(ups, func(o option) bool { return o.value == upgrading }) {
		upgrading = ""
	}
	if len(ups) > 0 {
		p.selectMenu(p.s("⬆️ 升級加工設施（縮短加工時間）…"), ups, func(ctx context.Context, it ui.Interaction, code string) error {
			p.confirm = "upgrade:" + code
			lv := ws.Levels[code]
			p.refresh(ctx, it, p.f("⚠️ %s升到 Lv.%d 需要 %s 金幣，加工時間 -%d%%（已排隊的訂單不變）。按「確認升級」完成。",
				p.s(balance.BuildingOf(code).Name), lv+1, money(upgrades.BuildingUpgradePrice(lv)), upgrades.BuildingCutPct(lv+1)), nil, p.s("重繪"), time.Time{})
			return nil
		}, 1, upgrading)
	}
	if upgrading != "" {
		code, lv := upgrading, ws.Levels[upgrading]
		price := upgrades.BuildingUpgradePrice(lv)
		p.button(p.f("確認升級%s（%s 金）", p.s(balance.BuildingOf(code).Name), money(price)), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("upgrade_building", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().UpgradeBuilding(ctx, p.playerID, code)
			}), actOpts{})
			return nil
		}, btn{emoji: "⬆️", row: 2, style: ui.Danger, disabled: ws.Gold < price})
	}
	p.nav(p.s("回加工"), "craft", btn{emoji: "↩️", row: 2})
	p.navBack(2)
	p.attachImage(e, p.yardImage(d.workshop, d.animals)) // 圖片在交易外產生
	return e, nil
}

// ======================================================================
// 防守
// ======================================================================

type defenseData struct {
	status  services.DefenseStatus
	tickets int
}

func (p *Panel) loadDefense(ctx context.Context) (any, error) {
	svc, pid := p.svc(), p.playerID
	bp, err := svc.GetBackpack(ctx, pid)
	if err != nil {
		return nil, err
	}
	st, err := svc.DefenseStatus(ctx, pid)
	if err != nil {
		return nil, err
	}
	return defenseData{st, lineQty(bp.Consumables, balance.ItemPatrolTicket)}, nil
}

func (p *Panel) buildDefense(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(defenseData)
	st := d.status
	var devices []string
	for _, x := range st.Devices {
		where := p.s("全部農田")
		if x.EndPlot != nil {
			where = p.f("第 %d–%d 格", *x.StartPlot, *x.EndPlot)
		} else if x.Second {
			where = p.s("整塊第二農田")
		}
		devices = append(devices, p.f("🛡️ **%s #%d**　守護%s", p.s(x.Name), x.Slot, where))
	}
	var chances []string // 2026-12-22 精簡：機率一樣的連續農田合成一段（原本每格一個數字）
	for i := 0; i < len(st.Plots); {
		j := i
		for j+1 < len(st.Plots) && percent(st.Plots[j+1].Chance) == percent(st.Plots[i].Chance) {
			j++
		}
		no := fmt.Sprintf("`#%d`", st.Plots[i].PlotNumber)
		if j > i {
			no = fmt.Sprintf("`#%d–%d`", st.Plots[i].PlotNumber, st.Plots[j].PlotNumber)
		}
		chances = append(chances, no+" **"+percent(st.Plots[i].Chance)+"**")
		i = j + 1
	}
	secondField := len(st.Plots) > balance.MaxPlots
	var shop, locked []string
	for _, code := range balance.DefenseOrder {
		x := balance.DefenseOf(code)
		where := p.s("守護全部農田")
		if x.Range != nil {
			where = p.f("守護連續 %d 格（可調整）", *x.Range)
		}
		if x.SecondField { // 第二塊農田專用（2026-12-24）：還沒有第 17 格時合成一行
			if !secondField {
				locked = append(locked, p.s(x.Name))
				continue
			}
			if where = p.s("守護整塊第二農田"); x.Range != nil {
				where = p.f("守護第二農田連續 %d 格（可調整）", *x.Range)
			}
		}
		shop = append(shop, p.f("🛡️ **%s**　擋下 %s　%s", p.s(x.Name), percent(x.BlockChance), where))
	}
	if len(locked) > 0 {
		shop = append(shop, p.f("🔒 有第二塊農田（第 %d 格起）之後可以買：%s", balance.MaxPlots+1, strings.Join(locked, p.s("、"))))
	}
	var installed any = p.s("還沒有防守設施。")
	if len(devices) > 0 {
		installed = Section{Title: p.s("已設置的設施"), Lines: devices}
	}
	e := &ui.Embed{Title: p.s("🛡️ ✦ 防守 ✦"), Color: Blue, Description: sections(
		installed,
		Section{Title: p.s("擋下小偷的機率"), Lines: []string{strings.Join(chances, p.s("　"))}},
		Section{Title: p.s("🛒 防守商店"), Lines: shop},
		p.f("🔦 巡查券：查看近 %d 天誰來偷過菜", balance.PatrolDays),
	)}

	ticket := balance.ItemOf(balance.ItemPatrolTicket)
	var options []option
	for _, code := range balance.DefenseOrder {
		x := balance.DefenseOf(code)
		if st.Owned[code] >= x.MaxPerFarm || x.SecondField && !secondField { // 已經買滿的不列（2026-12-22；上面的「已設置的設施」看得到）
			continue
		}
		options = append(options, option{p.f("%s（%s 金）", p.s(x.Name), money(x.Price)), code, p.f("持有 %d/%d", st.Owned[code], x.MaxPerFarm), "🛡️"})
	}
	options = append(options, option{p.f("%s（%s 金）", p.s(ticket.Name), money(ticket.Price)), balance.ItemPatrolTicket, p.s("買 1 張"), "🔦"})
	p.selectMenu(p.s("🛒 購買防守設施或巡查券…"), options, func(ctx context.Context, it ui.Interaction, code string) error {
		if code == balance.ItemPatrolTicket {
			p.act(ctx, it, p.call("buy_item", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().BuyItem(ctx, p.playerID, code, 1)
			}), actOpts{})
		} else {
			p.act(ctx, it, p.call("buy_defense", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().BuyDefense(ctx, p.playerID, code)
			}), actOpts{})
		}
		return nil
	}, 0, "")

	var placeable []option
	for _, x := range st.Devices {
		if x.EndPlot != nil {
			placeable = append(placeable, option{fmt.Sprintf("%s #%d", p.s(x.Name), x.Slot), fmt.Sprintf("%s|%d", x.Code, x.Slot),
				p.f("目前第 %d–%d 格", *x.StartPlot, *x.EndPlot), "📍"})
		}
	}
	p.selectMenu(p.s("📍 調整守護範圍…"), placeable, func(ctx context.Context, it ui.Interaction, value string) error {
		code, rawSlot, _ := strings.Cut(value, "|")
		var slot int
		if _, err := fmt.Sscan(rawSlot, &slot); err != nil {
			return gameerr.Validationf("找不到這個項目。")
		}
		label := p.s("起始農田編號")
		if first := balance.DefenseOf(code).MinStart(); first > 1 {
			label = p.f("起始農田編號（%d 以後）", first)
		}
		return it.SendModal(ctx, p.quantityModal(p.s("調整守護範圍"), label, max(1, len(st.Plots)), func(ctx context.Context, mit ui.Interaction, start int) {
			p.act(ctx, mit, p.call("place_defense", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().PlaceDefense(ctx, p.playerID, code, start, slot)
			}), actOpts{})
		}))
	}, 1, "")

	p.button(p.f("巡查（消耗 1 張，持有 %d）", d.tickets), func(ctx context.Context, it ui.Interaction) error {
		p.report(ctx, it, p.s("🔦 巡查報告"), true)
		return nil
	}, btn{emoji: "🔦", row: 2, disabled: d.tickets == 0})
	p.button(p.s("被阻止的偷菜紀錄"), func(ctx context.Context, it ui.Interaction) error {
		p.report(ctx, it, p.s("📋 防守紀錄"), false)
		return nil
	}, btn{emoji: "📋", row: 2})
	p.nav(p.s("偷菜"), "steal", btn{emoji: "🥷", row: 4})
	p.navBack(4)
	return e, nil
}

// report 巡查報告或防守紀錄，以私密訊息回覆（不改變面板）；巡查消耗巡查券，之後重繪面板（Python _report）。
func (p *Panel) report(ctx context.Context, it ui.Interaction, title string, patrol bool) {
	p.deferFirst(ctx, it)
	var text string
	err := p.cmds.Runner.Do(ctx, func(ctx context.Context) error {
		var err error
		if patrol {
			text, err = p.patrolText(ctx)
		} else {
			text, err = p.defenseLogText(ctx)
		}
		return err
	})
	msg := ui.Message{Ephemeral: true}
	if err != nil {
		msg.Content = ptr("❌ " + cleanMessage(p.msg(err)))
	} else {
		msg.Embed = &ui.Embed{Title: title, Color: Blue, Description: cut(text, 4096)}
	}
	if _, ferr := it.Followup(ctx, msg); ferr != nil {
		logUnexpected(ferr, "送出報告失敗", "player", p.playerID)
	}
	if patrol {
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
	}
}

func blockerName(code *string) string {
	if code == nil {
		return pets.BlockerName("")
	}
	return pets.BlockerName(*code)
}

// defenseLogText 防守紀錄（Python CMD「defense log」的輸出）。
func (p *Panel) defenseLogText(ctx context.Context) (string, error) {
	rows, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "defense_log", func(ctx context.Context) ([]services.DefenseLogRow, error) {
		return p.svc().DefenseLog(ctx, p.playerID, 20)
	})
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return p.s("目前沒有被阻止的偷菜紀錄。"), nil
	}
	lines := []string{p.s("**🛡️ 被阻止的偷菜**（想知道是誰，請使用巡查券）")}
	for _, r := range rows {
		lines = append(lines, p.f("• %s　第 %d 格 %s：有人想偷 %d 個，被**%s**阻止",
			ts(&r.CreatedAt), r.PlotNumber, p.s(r.CropName), r.Quantity, p.s(blockerName(r.BlockedBy))))
	}
	return strings.Join(lines, "\n"), nil
}

// patrolText 巡查報告（Python CMD「patrol」的輸出）：消耗 1 張巡查券。
func (p *Panel) patrolText(ctx context.Context) (string, error) {
	rows, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "patrol", func(ctx context.Context) ([]steals.SearchRow, error) {
		return p.svc().Patrol(ctx, p.playerID)
	})
	if err != nil {
		return "", err
	}
	lines := []string{p.f("**近 %d 天的偷菜紀錄**（已消耗 1 張巡查券）", balance.PatrolDays)}
	if len(rows) == 0 {
		lines = append(lines, p.s("近期沒有任何偷菜嘗試。"))
	}
	for _, r := range rows {
		result := p.f("🥷 偷走 %d 個", r.Quantity)
		if r.Outcome != "success" {
			result = p.f("🛡️ 想偷 %d 個，被%s阻止", r.Quantity, p.s(blockerName(r.BlockedBy)))
		}
		lines = append(lines, p.f("• %s　**%s**（%s）第 %d 格 %s：%s",
			ts(&r.CreatedAt), escapeMD(r.ThiefFarm), escapeMD(r.GroupName), r.PlotNumber, p.s(r.CropName), result))
	}
	return strings.Join(lines, "\n"), nil
}

// cancelCraftControls 取消加工訂單（Go 版新增）：從選單選一張加工中或排隊中的訂單，再按一次「確認取消」才取消，
// 退回原料，後面排隊的訂單往前遞補。
func (p *Panel) cancelCraftControls(orders []services.OrderView) {
	pending, hasPending := strings.CutPrefix(p.confirm, "cancel_craft:")
	var options []option
	for _, o := range orders {
		if o.State != "in_progress" {
			continue
		}
		options = append(options, option{fmt.Sprintf("%s ×%d", p.orderName(o), o.OutputQuantity), fmt.Sprint(o.OrderID),
			p.f("%s｜還要 %s｜取消後退回原料", p.s(o.BuildingName), p.dur(true, o.RemainingSeconds)), "❌"})
	}
	p.selectMenu(p.s("❌ 取消加工訂單（退回原料）…"), options, func(ctx context.Context, it ui.Interaction, value string) error {
		i := slices.IndexFunc(orders, func(o services.OrderView) bool { return fmt.Sprint(o.OrderID) == value })
		if i < 0 {
			return gameerr.NotFoundf("找不到這個項目。")
		}
		o := orders[i]
		p.picker, p.confirm = nil, "cancel_craft:"+value
		p.refresh(ctx, it, p.f("⚠️ 確定要取消加工訂單（%d 份%s）嗎？原料會全部退回，後面排隊的訂單會往前遞補。再按一次「確認取消」。",
			o.OutputQuantity, p.orderName(o)), nil, p.s("重繪"), time.Time{})
		return nil
	}, 3, pending)
	if hasPending {
		id, err := strconv.ParseInt(pending, 10, 64)
		if err != nil {
			return
		}
		p.button(p.s("確認取消"), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("cancel_craft", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().CancelCraft(ctx, p.playerID, id)
			}), actOpts{})
			return nil
		}, btn{emoji: "❌", row: 4, style: ui.Danger})
	}
}
