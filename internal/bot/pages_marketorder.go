package bot

// 市集收購單（Go 版新增，2026-12-25 使用者要求；規則見 game/market/orders.go、services/market_orders.go）。
//   - 「market_orders」：官方與玩家的收購單，選一張就能交貨，不用開店。打開時先選好第一張交得出來的。
//   - 「market_order_mine」：我的收購單（取消、領取收到的東西）。
//   - 「market_order_new」：貼收購單（選種類 → 選東西 → 選最低品質 → 輸入數量與單價 → 確定）。
//   - 背包、販售頁提示「有人在收」；NPC 訂單、合作訂單、實驗室缺東西時提示「市集有賣」。

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/market"
	"farmgm/internal/services"
)

// ---------- 別的頁面用的提示 ----------

// wantLine 一張收購單寫成一行。
func (p *Panel) wantLine(w services.MarketWant) string {
	who := "📢 " + escapeMD(w.Buyer)
	if w.Official {
		who = p.s("🏛️ 官方")
	}
	line := p.f("%s 收 %s %s ×%d ・ 每個 **%s** 金", who, marketEmoji(w.Kind, w.ItemCode), w.Name, w.QtyLeft, money(w.UnitPrice))
	if w.Can > 0 {
		line += p.f(" ・ ✅ 你可以交 %d 個", w.Can)
	}
	return line
}

// wantsHint 背包、販售頁：有人在收自己手上的東西時，寫在最下面並加一顆交貨按鈕。
func (p *Panel) wantsHint(e *ui.Embed, wants []services.MarketWant, row int) {
	if len(wants) == 0 {
		return
	}
	var lines []string
	for _, w := range wants[:min(3, len(wants))] {
		lines = append(lines, p.wantLine(w))
	}
	if n := len(wants) - 3; n > 0 {
		lines = append(lines, p.f("…還有 %d 張", n))
	}
	e.AddField(p.s("📢 有人在收你手上的東西"), strings.Join(lines, "\n"), false)
	p.button(p.f("交貨給收購單（%d）", len(wants)), func(ctx context.Context, it ui.Interaction) error {
		p.mkt.want, p.mkt.wantPage = 0, 0
		p.goTo(ctx, it, "market_orders", "")
		return nil
	}, btn{emoji: "📢", row: row, style: ui.Success, short: p.f("交貨（%d）", len(wants))})
}

// marketHint 缺的東西在市集有人賣：「🏪 市集有賣：水晶（最低 15,000 金）」；沒有時是空字串。items 是 [代碼, 名稱]。
func (p *Panel) marketHint(hints map[string]services.MarketHint, items [][2]string) string {
	var parts []string
	seen := map[string]bool{}
	for _, x := range items {
		if h, ok := hints[x[0]]; ok && !seen[x[0]] {
			seen[x[0]] = true
			parts = append(parts, p.f("%s（最低 %s 金，剩 %d 個）", p.s(x[1]), money(h.Price), h.Qty))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return p.f("🏪 市集有賣：%s", strings.Join(parts, p.s("、")))
}

// marketHintButton 「去市集買」：打開市集，只列出缺的東西。
func (p *Panel) marketHintButton(hints map[string]services.MarketHint, o btn) {
	if len(hints) == 0 {
		return
	}
	codes := make([]string, 0, len(hints))
	for code := range hints {
		codes = append(codes, code)
	}
	slices.Sort(codes)
	o.emoji = "🛒"
	p.button(p.s("去市集買"), func(ctx context.Context, it ui.Interaction) error {
		p.mkt.filter, p.mkt.page, p.mkt.codes = services.MarketFilterAll, 0, codes
		p.goTo(ctx, it, "market", "")
		return nil
	}, o)
}

// ---------- 收購單 ----------

func (p *Panel) loadMarketOrders(ctx context.Context) (any, error) {
	return p.svc().MarketWants(ctx, p.playerID)
}

func (p *Panel) buildMarketOrders(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.MarketWantsView)
	cfg := market.Current()
	e := &ui.Embed{Title: p.s("📢 ✦ 收購單 ✦"), Color: Gold}
	var sel *services.MarketWant
	for i := range v.Wants {
		if v.Wants[i].ID == p.mkt.want {
			sel = &v.Wants[i]
		}
	}
	if sel == nil { // 沒選過（或已經收滿）：先選好第一張交得出來的，按一下就能交
		if i := slices.IndexFunc(v.Wants, func(w services.MarketWant) bool { return w.Can > 0 }); i >= 0 {
			sel = &v.Wants[i]
		}
	}
	p.mkt.want = 0
	if sel != nil {
		p.mkt.want = sel.ID
	}
	var official, players []string
	var opts []option
	for i, w := range v.Wants {
		mark := ""
		if w.ID == p.mkt.want {
			mark = "▶ "
		}
		line := fmt.Sprintf("%s`%2d` ", mark, i+1) + p.wantLine(w)
		if w.Official {
			official = append(official, line)
		} else {
			players = append(players, line+" ・ "+p.f("%s到期", tsv(w.ExpiresAt)))
		}
		who := w.Buyer
		if w.Official {
			who = p.s("官方收購")
		}
		opts = append(opts, option{cut(fmt.Sprintf("%d. %s ×%d", i+1, w.Name, w.QtyLeft), 80), fmt.Sprint(w.ID),
			p.f("%s｜每個 %s 金｜你可以交 %d 個", who, money(w.UnitPrice), w.Can), marketEmoji(w.Kind, w.ItemCode)})
	}
	if len(official) > 0 {
		official = append(official, p.f("單價是參考價的 %d%%、不收手續費，品質越好付越多；每人每張最多交 %d%%，每天 00:00 換新。", cfg.OfficialPct, cfg.OfficialSharePct))
	}
	if len(players) == 0 {
		players = []string{p.s("目前沒有玩家在收東西。想要什麼，自己貼一張吧！")}
	}
	e.Description = runes(sections(
		p.s("不用開店，手上有東西就能直接交，馬上拿到金幣。"),
		Section{Title: p.s("🏛️ 今天的官方收購"), Lines: official},
		Section{Title: p.s("📢 玩家收購"), Lines: players}), 3300)
	var bottom []string
	can := 0
	if sel != nil {
		can = sel.Can
		bottom = append(bottom, p.f("▶ 已選：%s（參考價 %s 金，你有 %d 個可以交）", sel.Name, money(sel.Ref), sel.Have))
		switch {
		case can > 0:
			bottom = append(bottom, p.f("💰 全部交出 %d 個，實拿 **%s** 金（先交品質最低的）", can, money(sel.PayFor(can))))
			if sel.UnitPrice < sel.Ref {
				bottom = append(bottom, p.s("⚠️ 開的價錢比參考價低，交之前先想一下。"))
			}
		case v.Blocked != "": // 原因寫在最下面
		case sel.Have == 0:
			bottom = append(bottom, p.s("你手上沒有這個東西。"))
		case sel.Official:
			bottom = append(bottom, p.f("這張你已經交了 %d 個，到每人的上限了。", sel.Delivered))
		default:
			bottom = append(bottom, p.s("今天和這位買家的成交總額到上限了，明天再交。"))
		}
	}
	if v.Pending > 0 {
		bottom = append(bottom, p.f("📦 你的收購單收到 %d 個，到「我的收購單」領取", v.Pending))
	}
	if !v.Enabled {
		bottom = append(bottom, p.s("⚠️ 玩家市集目前暫停開放。"))
	}
	if v.Blocked != "" {
		bottom = append(bottom, "⚠️ "+v.Blocked)
	}
	if len(bottom) > 0 {
		e.Description += "\n" + Line + "\n" + strings.Join(bottom, "\n")
	}
	e.Footer = p.f("玩家的收購單成交收 %d%% 手續費；%d 小時內在市集買到的東西不能拿來交。", cfg.TradeFeePct, cfg.ResaleHours)

	shown, page, pages := pagedOptions(opts, p.mkt.wantPage)
	p.mkt.wantPage = page
	selected := ""
	if sel != nil {
		selected = fmt.Sprint(sel.ID)
	}
	p.selectMenu(p.s("📢 選一張收購單…"), shown, func(ctx context.Context, it ui.Interaction, value string) error {
		if !turnPage(value, &p.mkt.wantPage, pages) {
			p.mkt.want, _ = strconv.ParseInt(value, 10, 64)
		}
		p.goTo(ctx, it, "market_orders", "")
		return nil
	}, 0, selected)
	id := p.mkt.want
	fill := func(ctx context.Context, it ui.Interaction, q int) {
		p.act(ctx, it, p.call("market_fill", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().FillBuyOrder(ctx, p.playerID, id, q)
		}), actOpts{})
	}
	blocked := can < 1 || v.Blocked != "" || !v.Enabled
	p.button(p.f("全部交出（%d）", can), func(ctx context.Context, it ui.Interaction) error {
		fill(ctx, it, can)
		return nil
	}, btn{emoji: "✅", row: 1, style: ui.Success, disabled: blocked})
	for _, n := range []int{1, 10} {
		p.button(p.f("交 %d 個", n), func(ctx context.Context, it ui.Interaction) error {
			fill(ctx, it, n)
			return nil
		}, btn{row: 1, disabled: blocked || n > can})
	}
	p.button(p.s("輸入數量"), func(ctx context.Context, it ui.Interaction) error {
		return it.SendModal(ctx, p.quantityModal(p.s("交貨數量"), p.f("要交幾個（最多 %d）", can), can, fill))
	}, btn{emoji: "✏️", row: 1, disabled: blocked})
	p.button(p.s("貼收購單"), func(ctx context.Context, it ui.Interaction) error {
		p.startOrder("")
		p.goTo(ctx, it, "market_order_new", "")
		return nil
	}, btn{emoji: "➕", row: 2, style: ui.Primary, disabled: v.Blocked != "" || !v.Enabled || v.Slots == 0})
	p.nav(p.f("我的收購單（%d／%d）", v.MineOpen, v.Slots), "market_order_mine", btn{emoji: "📋", row: 2})
	p.nav(p.s("回市集"), "market", btn{emoji: "⬅️", row: 2})
	p.navBack(2)
	return e, nil
}

// startOrder 開始貼一張新的收購單（kind 空字串 = 沿用上次選的種類，第一次是素材）。
func (p *Panel) startOrder(kind string) {
	if kind == "" {
		kind = p.mkt.orderKind
	}
	if kind == "" {
		kind = models.MarketKindMaterial
	}
	p.mkt.orderKind, p.mkt.orderCode, p.mkt.orderQuality = kind, "", "normal"
	p.mkt.orderQty, p.mkt.orderPrice, p.mkt.orderItemPage = 0, 0, 0
}

// ---------- 我的收購單 ----------

func (p *Panel) loadMarketOrderMine(ctx context.Context) (any, error) {
	return p.svc().MyBuyOrders(ctx, p.playerID)
}

func (p *Panel) buildMarketOrderMine(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.MyBuyOrdersView)
	e := &ui.Embed{Title: p.f("📋 我的收購單（%d／%d）", len(v.Orders), v.Slots), Color: Gold}
	now := time.Now()
	var lines []string
	var opts []option
	for i, w := range v.Orders {
		left := p.s("到期，正在退回金幣")
		if sec := int(w.ExpiresAt.Sub(now).Seconds()); sec > 0 {
			left = p.f("剩 %s", p.dur(false, sec))
		}
		lines = append(lines, p.f("%d. %s %s ・ 每個 %s 金 ・ 收到 **%d／%d** ・ %s", i+1, marketEmoji(w.Kind, w.ItemCode), w.Name,
			money(w.UnitPrice), w.QtyTotal-w.QtyLeft, w.QtyTotal, left))
		opts = append(opts, option{cut(w.Name, 80), fmt.Sprint(w.ID), p.f("還差 %d 個，取消會退回 %s 金", w.QtyLeft, money(w.QtyLeft*w.UnitPrice)), "➖"})
	}
	if len(lines) == 0 {
		lines = []string{p.s("還沒有貼收購單。貼一張寫好要什麼、出多少錢，別人看到就能直接賣給你。")}
	}
	parts := []any{Section{Title: p.s("開著的收購單"), Lines: lines}}
	pending := 0
	if len(v.Pending) > 0 {
		var got []string
		for _, x := range v.Pending {
			pending += x.Qty
			got = append(got, fmt.Sprintf("%s ×**%d**", x.Name, x.Qty))
		}
		parts = append(parts, Section{Title: p.s("📦 收到、還沒領取"), Lines: []string{strings.Join(got, "　")}})
	}
	parts = append(parts, p.f("💰 金幣 %s ・ 已先扣住 %s", money(v.Gold), money(v.Escrow)))
	e.Description = sections(parts...)
	if v.Blocked != "" {
		e.Description += "\n" + Line + "\n⚠️ " + v.Blocked
	}
	e.Footer = p.f("貼單時先扣住總價；取消或 %d 小時到期，沒收到的部分全部退回。", v.Hours)
	p.selectMenu(p.s("➖ 取消收購單（退回金幣）…"), opts, func(ctx context.Context, it ui.Interaction, value string) error {
		id, _ := strconv.ParseInt(value, 10, 64)
		p.act(ctx, it, p.call("market_order_cancel", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().CancelBuyOrder(ctx, p.playerID, id)
		}), actOpts{noProgress: true})
		return nil
	}, 0, "")
	p.button(p.f("領取（%d）", pending), func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("market_order_collect", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().CollectBuyOrders(ctx, p.playerID)
		}), actOpts{noProgress: true})
		return nil
	}, btn{emoji: "📦", row: 1, style: ui.Success, disabled: pending == 0})
	p.button(p.s("貼收購單"), func(ctx context.Context, it ui.Interaction) error {
		p.startOrder("")
		p.goTo(ctx, it, "market_order_new", "")
		return nil
	}, btn{emoji: "➕", row: 1, style: ui.Primary, disabled: v.Blocked != "" || !v.Enabled || len(v.Orders) >= v.Slots})
	p.nav(p.s("回收購單"), "market_orders", btn{emoji: "⬅️", row: 1})
	p.navBack(1)
	return e, nil
}

// ---------- 貼收購單 ----------

type marketOrderData struct {
	mine  services.MyBuyOrdersView
	items []services.MarketOrderable
}

func (p *Panel) loadMarketOrderNew(ctx context.Context) (any, error) {
	if p.mkt.orderKind == "" {
		p.startOrder("")
	}
	mine, err := p.svc().MyBuyOrders(ctx, p.playerID)
	if err != nil {
		return nil, err
	}
	items, err := p.svc().BuyOrderItems(ctx, p.playerID, p.mkt.orderKind)
	return marketOrderData{mine, items}, err
}

func (p *Panel) buildMarketOrderNew(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(marketOrderData)
	cfg := market.Current()
	st := &p.mkt
	e := &ui.Embed{Title: p.s("➕ ✦ 貼收購單 ✦"), Color: Gold}
	var sel *services.MarketOrderable
	var opts []option
	for i := range d.items {
		x := &d.items[i]
		if x.Code == st.orderCode {
			sel = x
		}
		desc := p.f("參考價 %s 金｜你有 %d 個", money(x.Refs["normal"]), x.Have)
		if x.Cheapest > 0 {
			desc += p.f("｜市集最低 %s 金", money(x.Cheapest))
		}
		opts = append(opts, option{cut(x.Name, 80), x.Code, desc, marketEmoji(x.Kind, x.Code)})
	}
	if sel == nil {
		st.orderCode, st.orderQty, st.orderPrice = "", 0, 0
	}
	if sel == nil || !sel.HasQuality {
		st.orderQuality = "normal"
	}
	parts := []any{p.s("寫好要收什麼、幾個、每個出多少錢。金幣先扣住，別人交貨後到「我的收購單」領取。")}
	var bottom []string
	ref, most, total := 0, 0, st.orderQty*st.orderPrice
	if sel != nil {
		ref = sel.Refs[st.orderQuality]
		most = min(cfg.MaxPrice(ref, false), cfg.PairDayCap)
		low, high := cfg.Suggest(ref)
		name := sel.Name
		if st.orderQuality != "normal" {
			name += p.f("（%s以上）", p.s(balance.Qualities[st.orderQuality]))
		}
		info := []string{fmt.Sprintf("%s **%s**", marketEmoji(sel.Kind, sel.Code), name),
			p.f("參考價 %s 金 ・ 建議 %s～%s 金 ・ **最高 %s 金**", money(ref), money(low), money(high), money(most))}
		if sel.Cheapest > 0 {
			info = append(info, p.f("🏪 市集現在就買得到，最低 %s 金", money(sel.Cheapest)))
		}
		parts = append(parts, Section{Title: p.s("要收的東西"), Lines: info})
		if st.orderQty > 0 && st.orderPrice > 0 {
			bottom = append(bottom, p.f("🧾 收 %s ×%d，每個 %s 金：先扣住 **%s** 金（目前有 %s）", name, st.orderQty, money(st.orderPrice),
				money(total), money(d.mine.Gold)))
			if st.orderPrice > most {
				bottom = append(bottom, p.f("⚠️ 單價超過最高價 %s 金", money(most)))
			}
			if total > cfg.BuyerDayCap {
				bottom = append(bottom, p.f("⚠️ 一張收購單的總價最多 %s 金", money(cfg.BuyerDayCap)))
			}
			if total > d.mine.Gold {
				bottom = append(bottom, p.s("⚠️ 金幣不夠"))
			}
		} else {
			bottom = append(bottom, p.s("按「✏️ 數量與單價」輸入後再確定貼出。"))
		}
	} else {
		bottom = append(bottom, p.s("👇 先選要收的東西。"))
	}
	if d.mine.Blocked != "" {
		bottom = append(bottom, "⚠️ "+d.mine.Blocked)
	}
	e.Description = sections(parts...) + "\n" + Line + "\n" + strings.Join(bottom, "\n")
	e.Footer = p.f("最多同時 %d 張，%d 小時到期；同一對玩家每天最多成交 %s 金，出價太高可能要分幾天收。", d.mine.Slots, d.mine.Hours, money(cfg.PairDayCap))

	var kinds []option
	for _, k := range []string{models.MarketKindMaterial, models.MarketKindCrop, models.MarketKindGood} {
		l := marketKindLabels[k]
		kinds = append(kinds, option{p.s(l[0]), k, "", l[1]})
	}
	p.selectMenu(p.s("選擇種類…"), kinds, func(ctx context.Context, it ui.Interaction, value string) error {
		p.startOrder(value)
		p.goTo(ctx, it, "market_order_new", "")
		return nil
	}, 0, st.orderKind)
	shown, page, pages := pagedOptions(opts, st.orderItemPage)
	st.orderItemPage = page
	p.selectMenu(p.s("選擇要收的東西…"), shown, func(ctx context.Context, it ui.Interaction, value string) error {
		if !turnPage(value, &st.orderItemPage, pages) {
			st.orderCode, st.orderQuality, st.orderQty, st.orderPrice = value, "normal", 0, 0
		}
		p.goTo(ctx, it, "market_order_new", "")
		return nil
	}, 1, st.orderCode)
	if sel != nil && sel.HasQuality {
		var qs []option
		for _, q := range models.QualityCodes {
			label := p.s("不限品質")
			if q != "normal" {
				label = p.f("%s以上", p.s(balance.Qualities[q]))
			}
			qs = append(qs, option{label, q, p.f("參考價 %s 金", money(sel.Refs[q])), "✨"})
		}
		p.selectMenu(p.s("最低品質…"), qs, func(ctx context.Context, it ui.Interaction, value string) error {
			st.orderQuality, st.orderPrice = value, 0
			p.goTo(ctx, it, "market_order_new", "")
			return nil
		}, 2, st.orderQuality)
	}
	p.button(p.s("數量與單價"), func(ctx context.Context, it ui.Interaction) error {
		qty, price := max(1, st.orderQty), ref
		if st.orderPrice > 0 {
			price = st.orderPrice
		}
		return it.SendModal(ctx, &ui.Modal{
			Title: cut(p.s("收購的數量與單價"), 45),
			Inputs: []ui.TextInput{
				{Label: p.f("數量（1–%d）", market.MaxListQty), Default: fmt.Sprint(qty), MaxLength: 4, Required: true},
				{Label: p.f("單價（最高 %s）", money(most)), Default: fmt.Sprint(price), MaxLength: 9, Required: true},
			},
			OnSubmit: func(ctx context.Context, mit ui.Interaction, values []string) error {
				if len(values) < 2 {
					return nil
				}
				q, ok1 := parseDigits(strings.TrimSpace(values[0]))
				price, ok2 := parseDigits(strings.ReplaceAll(strings.TrimSpace(values[1]), ",", ""))
				if !ok1 || !ok2 || q < 1 || q > market.MaxListQty || price < 1 {
					return mit.SendMessage(ctx, ui.Message{Content: ptr(p.f("請輸入 1–%d 的數量與正整數的單價。", market.MaxListQty)), Ephemeral: true})
				}
				st.orderQty, st.orderPrice = q, price
				p.goTo(ctx, mit, "market_order_new", "")
				return nil
			},
		})
	}, btn{emoji: "✏️", row: 3, disabled: sel == nil})
	kind, code, quality, qty, price := st.orderKind, st.orderCode, st.orderQuality, st.orderQty, st.orderPrice
	p.button(p.s("確定貼出"), func(ctx context.Context, it ui.Interaction) error {
		p.startOrder("")
		p.act(ctx, it, p.call("market_order_post", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().PostBuyOrder(ctx, p.playerID, kind, code, quality, qty, price)
		}), actOpts{page: "market_order_mine", noProgress: true})
		return nil
	}, btn{emoji: "✅", row: 3, style: ui.Success, disabled: sel == nil || qty < 1 || price < 1 || price > most || total > d.mine.Gold ||
		total > cfg.BuyerDayCap || d.mine.Blocked != "" || !d.mine.Enabled || len(d.mine.Orders) >= d.mine.Slots})
	p.nav(p.s("我的收購單"), "market_order_mine", btn{emoji: "📋", row: 3})
	p.nav(p.s("回收購單"), "market_orders", btn{emoji: "⬅️", row: 3})
	return e, nil
}
