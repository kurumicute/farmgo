package bot

// 玩家市集與借花粉（Go 版新增，2026-12-18；規則見 game/market、services/market.go、services/pollen.go）。
//   - 「market」：市集總覽（直接列商品，同樣的商品便宜的在前；篩選、每頁 10 件、⬅️／➡️ 翻頁；2026-12-25 前是列賣場）。
//   - 「market_shop」：一間賣場的商品，選商品 → 選數量 → 確定購買。
//   - 「market_mine」：我的賣場（開店、下架、取回、改標題、升級、營業開關）；沒開店的人是免費小攤位（2026-12-25）。
//   - 「market_list」：上架（選種類 → 選物品 → 輸入數量與單價 → 確定）。
//   - 收購單的頁面在 pages_marketorder.go（2026-12-25）。
//   - 「lab_pollen」：用借來的花粉雜交（只列出和自己有共同群組的玩家）。
//   - 「lab_pollen_mine」：我開放的花粉，可以直接關閉。
// 提示與待辦都放在畫面最下面、貼近按鈕。

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/db/models"
	"farmgm/internal/game/market"
	"farmgm/internal/game/seedlab"
	"farmgm/internal/services"
)

// marketState 市集的頁面狀態。
type marketState struct {
	filter   string
	page     int      // 總覽的頁碼（從 0 開始）
	codes    []string // 只看這些東西（從訂單、實驗室的「去市集買」進來；換篩選時清掉）
	shop     int64    // 正在逛的賣場（農場 ID）
	item     int64    // 選取的商品
	itemPage int
	qty      int // 要買的數量（0 = 還沒選）
	// 上架
	listKind  string
	listKey   string
	listQty   int
	listPrice int
	listPage  int
	// 我的賣場：下架選單的頁碼
	cancelPage int
	// 收購單（2026-12-25）
	want                                int64 // 選取的收購單
	wantPage                            int
	orderKind, orderCode, orderQuality  string // 貼收購單
	orderQty, orderPrice, orderItemPage int
	// 借花粉
	pollenMother     int64
	pollenSeed       int64
	pollenMotherPage int
	pollenPage       int
	pollenResin      bool
	pollenHerb       bool
	pollenCatalyst   string
}

var marketFilterLabels = map[string][2]string{
	services.MarketFilterAll:      {"全部", "🏪"},
	services.MarketFilterGroup:    {"只看本群組", "🏠"},
	services.MarketFilterHybrid:   {"雜交種子", "🧬"},
	services.MarketFilterSeed:     {"特殊種子", "🌰"},
	services.MarketFilterCrop:     {"作物", "🌾"},
	services.MarketFilterGood:     {"加工品", "🍞"},
	services.MarketFilterMaterial: {"素材", "⛏️"},
}

var marketKindLabels = map[string][2]string{
	models.MarketKindCrop:     {"作物", "🌾"},
	models.MarketKindGood:     {"加工品、動物產品", "🍞"},
	models.MarketKindMaterial: {"山洞素材", "⛏️"},
	models.MarketKindSeed:     {"特殊種子", "🧬"},
}

var marketKindOrder = []string{models.MarketKindSeed, models.MarketKindCrop, models.MarketKindGood, models.MarketKindMaterial}

// marketItemEmoji 商品的圖示。
func marketItemEmoji(x services.MarketItemView) string {
	if x.Kind == models.MarketKindSeed {
		if x.Hybrid {
			return "🧬"
		}
		return "🌰"
	}
	return marketEmoji(x.Kind, x.ItemCode)
}

// marketEmoji 作物、加工品、素材的圖示。
func marketEmoji(kind, code string) string {
	switch kind {
	case models.MarketKindCrop:
		return lookupOr(CropEmoji, code, "🌾")
	case models.MarketKindMaterial:
		return lookupOr(MaterialEmoji, code, "⛏️")
	}
	return "📦"
}

// seedCredit 種子的培育者、育苗者、共同培育者與受贈（自己培育的不顯示培育者；育苗者和培育者相同時不顯示）。
func (p *Panel) seedCredit(s services.LabSeedView, selfFarm int64) string {
	var parts []string
	switch {
	case s.CoBreederID != 0 && s.Breeder != "" && s.CoBreeder != "":
		parts = append(parts, p.f("共同培育：%s × %s", s.Breeder, s.CoBreeder))
	case s.BreederID != 0 && s.BreederID != selfFarm && s.Breeder != "":
		parts = append(parts, p.f("培育：%s", s.Breeder))
	}
	if s.ClonerID != 0 && s.ClonerID != s.BreederID && s.Cloner != "" {
		parts = append(parts, p.f("育苗：%s", s.Cloner))
	}
	switch {
	case s.MarketLocked:
		parts = append(parts, p.s("🏪 市集購入"))
	case s.NoClone:
		parts = append(parts, p.s("🎁 受贈"))
	}
	return strings.Join(parts, " ・ ")
}

// ---------- 市集總覽 ----------

func (p *Panel) loadMarket(ctx context.Context) (any, error) {
	return p.svc().MarketOverview(ctx, p.playerID, services.MarketQuery{Filter: p.mkt.filter, Page: p.mkt.page, Codes: p.mkt.codes})
}

func (p *Panel) buildMarket(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.MarketOverview)
	p.mkt.page, p.mkt.filter = v.Page, v.Filter
	cfg := market.Current()
	e := &ui.Embed{Title: p.s("🏪 ✦ 玩家市集 ✦"), Color: Gold}
	head := []string{p.f("🌏 所有群組的商品都看得到、買得到：**%d** 間賣場與攤位（本群組 %d 間 🏠）", v.OpenShops, v.GroupShops)}
	if !v.Enabled {
		head = append(head, p.s("⚠️ 玩家市集目前暫停開放。"))
	}
	var wants []string
	for i, w := range v.Wants {
		if i == 4 {
			wants = append(wants, p.f("…還有 %d 張，按「📢 收購單」看全部", len(v.Wants)-i))
			break
		}
		wants = append(wants, p.wantLine(w))
	}
	label := marketFilterLabels[v.Filter]
	title, holder, current := label[1]+" "+p.s(label[0]), p.f("篩選：%s", p.s(label[0])), v.Filter
	if len(v.Codes) > 0 {
		title, holder, current = p.s("🔎 只看你缺的東西"), p.s("🔎 只看你缺的東西（選這裡看其他商品）"), ""
	}
	var lines []string
	for i, x := range v.Offers {
		name := fmt.Sprintf("%s **%s**", marketItemEmoji(x.MarketItemView), x.Name)
		if x.Seed != nil {
			name += " " + x.Seed.Genes.Stars()
		}
		if x.Again { // 同樣的商品只寫一次名稱
			name = "　↳"
		}
		owner := escapeMD(x.Owner)
		switch {
		case x.Mine:
			owner = p.s("自己賣的")
		case x.SameGroup:
			owner = "🏠 " + owner
		}
		lines = append(lines, p.f("`%2d` %s **%s** 金 ×%d ・ %s", v.Page*market.PageSize+i+1, name, money(x.UnitPrice), x.QtyLeft, owner))
	}
	if len(lines) == 0 {
		lines = []string{p.s("目前沒有符合條件的商品。想要什麼，可以貼「📢 收購單」請別人賣給你。")}
	}
	lines = append(lines, p.f("第 %d／%d 頁（共 %d 件，同樣的商品便宜的在前）", v.Page+1, v.Pages, v.Total))
	e.Description = runes(sections(Section{Lines: head}, Section{Title: p.s("📢 正在收購（不用開店就能賣）"), Lines: wants},
		Section{Title: title, Lines: lines}), 3700)
	var notes []string
	if v.UnseenSales > 0 {
		notes = append(notes, p.f("🏪 你的賣場有 %d 筆商品賣出了", v.UnseenSales))
	}
	if v.PendingReturn > 0 {
		notes = append(notes, p.f("📦 賣場有 %d 格到期或下架，可以取回", v.PendingReturn))
	}
	if v.Received > 0 {
		notes = append(notes, p.f("📢 你的收購單收到 %d 個，到「📢 收購單 → 我的收購單」領取", v.Received))
	}
	if len(notes) > 0 {
		e.Description += "\n" + Line + "\n" + strings.Join(notes, "\n")
	}
	e.Footer = p.f("上架不收費、成交手續費 %d%%；市集的收支不算進「淨賺金幣」排行。", cfg.TradeFeePct)
	if cfg.HasListFee() {
		e.Footer = p.f("擺攤費 %d%%（最低 %s、最高 %s）、成交手續費 %d%%；市集的收支不算進「淨賺金幣」排行。",
			cfg.ListFeePct, money(cfg.ListFeeMin), money(cfg.ListFeeMax), cfg.TradeFeePct)
	}

	var filters []option
	for _, f := range services.MarketFilters {
		l := marketFilterLabels[f]
		filters = append(filters, option{p.s(l[0]), f, "", l[1]})
	}
	p.selectMenu(holder, filters, func(ctx context.Context, it ui.Interaction, value string) error {
		p.mkt.filter, p.mkt.page, p.mkt.codes = value, 0, nil // 換篩選時回到第 1 頁
		p.goTo(ctx, it, "market", "")
		return nil
	}, 0, current)
	var opts []option
	for i, x := range v.Offers {
		desc := p.f("%s 金 ×%d｜%s", money(x.UnitPrice), x.QtyLeft, x.Owner)
		if x.Seed != nil {
			desc += "｜" + seedOptionDesc(*x.Seed)
		}
		opts = append(opts, option{cut(fmt.Sprintf("%d. %s", v.Page*market.PageSize+i+1, x.Name), 80),
			fmt.Sprintf("%d:%d", x.FarmID, x.ListingID), desc, marketItemEmoji(x.MarketItemView)})
	}
	p.selectMenu(p.s("🛒 選擇要買的商品…"), opts, func(ctx context.Context, it ui.Interaction, value string) error {
		shop, item, _ := strings.Cut(value, ":")
		p.mkt.shop, _ = strconv.ParseInt(shop, 10, 64)
		p.mkt.item, _ = strconv.ParseInt(item, 10, 64)
		p.mkt.itemPage, p.mkt.qty = 0, 0
		p.goTo(ctx, it, "market_shop", "")
		return nil
	}, 1, "")
	p.button(p.s("上一頁"), func(ctx context.Context, it ui.Interaction) error {
		p.mkt.page--
		p.goTo(ctx, it, "market", "")
		return nil
	}, btn{emoji: "⬅️", row: 2, disabled: v.Page == 0})
	p.button(p.s("下一頁"), func(ctx context.Context, it ui.Interaction) error {
		p.mkt.page++
		p.goTo(ctx, it, "market", "")
		return nil
	}, btn{emoji: "➡️", row: 2, disabled: v.Page >= v.Pages-1})
	p.nav(p.s("收購單"), "market_orders", btn{emoji: "📢", row: 2, style: ui.Primary})
	p.nav(p.s("我的賣場"), "market_mine", btn{emoji: "🏠", row: 2, style: ui.Primary})
	p.navBack(2)
	return e, nil
}

// ---------- 逛賣場 ----------

func (p *Panel) loadMarketShop(ctx context.Context) (any, error) {
	return p.svc().MarketShopDetail(ctx, p.playerID, p.mkt.shop)
}

func (p *Panel) buildMarketShop(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.MarketShopView)
	status := p.s("營業中")
	if !v.IsOpen {
		status = p.s("休息中")
	}
	e := &ui.Embed{Title: p.f("🏪 %s ─ %s（%s）", escapeMD(v.Title), escapeMD(v.Owner), status), Color: Gold}
	var sel *services.MarketItemView
	var lines []string
	hybrid := false
	for i := range v.Items {
		x := &v.Items[i]
		if x.ListingID == p.mkt.item {
			sel = x
		}
		hybrid = hybrid || x.Hybrid
		line := p.f("%d. %s %s ・ **%s** 金 ×%d", i+1, marketItemEmoji(*x), x.Name, money(x.UnitPrice), x.QtyLeft)
		if x.Seed != nil {
			line += "　" + x.Seed.Genes.Stars()
			if c := p.seedCredit(*x.Seed, 0); c != "" {
				line += "\n　" + c
			}
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		lines = []string{p.s("這間賣場目前沒有商品。")}
	}
	if sel == nil {
		p.mkt.item, p.mkt.qty = 0, 0
	} else if p.mkt.qty > sel.QtyLeft {
		p.mkt.qty = sel.QtyLeft
	}
	parts := []any{Section{Title: p.s("商品"), Lines: lines}}
	cfg := market.Current()
	var bottom []string
	if sel != nil && p.mkt.qty > 0 {
		total := sel.UnitPrice * p.mkt.qty
		bottom = append(bottom, p.f("🧾 %s ×%d：單價 %s × %d ＝ **%s** 金，買完剩 %s 金", sel.Name, p.mkt.qty, money(sel.UnitPrice),
			p.mkt.qty, money(total), money(v.Gold-total)))
	} else if sel != nil {
		bottom = append(bottom, p.f("已選：%s（剩 %d 個），選數量後按「確定購買」。", sel.Name, sel.QtyLeft))
	}
	bottom = append(bottom, p.f("💰 金幣 %s ・ 今天已買 %s／%s ・ 今天和這位賣家還能成交 %s", money(v.Gold), money(v.BuyToday),
		money(v.BuyCap), money(v.PairLeft)))
	if v.Blocked != "" {
		bottom = append(bottom, "⚠️ "+v.Blocked)
	}
	if hybrid {
		bottom = append(bottom, p.s("⚠️ 雜交種子買到後只能種下或再上架，不能育苗、雜交、分享。"))
	}
	e.Description = runes(sections(parts...), 3500) + "\n" + Line + "\n" + strings.Join(bottom, "\n")
	e.Footer = p.f("同一對玩家每天成交最多 %s 金；買到的東西 %d 小時內不能再上架。", money(cfg.PairDayCap), cfg.ResaleHours)

	if v.Mine {
		p.nav(p.s("我的賣場"), "market_mine", btn{emoji: "🏠", row: 0, style: ui.Primary})
		p.nav(p.s("回市集"), "market", btn{emoji: "⬅️", row: 0})
		return e, nil
	}
	var opts []option
	for _, x := range v.Items {
		desc := p.f("%s 金 ×%d", money(x.UnitPrice), x.QtyLeft)
		if x.Seed != nil {
			desc += "｜" + seedOptionDesc(*x.Seed)
		}
		opts = append(opts, option{cut(x.Name, 80), fmt.Sprint(x.ListingID), desc, marketItemEmoji(x)})
	}
	shown, page, pages := pagedOptions(opts, p.mkt.itemPage)
	p.mkt.itemPage = page
	selected := ""
	if sel != nil {
		selected = fmt.Sprint(sel.ListingID)
	}
	p.selectMenu(p.s("🛒 選擇商品…"), shown, func(ctx context.Context, it ui.Interaction, value string) error {
		if !turnPage(value, &p.mkt.itemPage, pages) {
			p.mkt.item, _ = strconv.ParseInt(value, 10, 64)
			p.mkt.qty = 0
		}
		p.goTo(ctx, it, "market_shop", "")
		return nil
	}, 0, selected)
	blocked := sel == nil || v.Blocked != ""
	setQty := func(label string, n int) {
		style := ui.Secondary
		if sel != nil && p.mkt.qty == n {
			style = ui.Success
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			p.mkt.qty = n
			p.goTo(ctx, it, "market_shop", "")
			return nil
		}, btn{row: 1, style: style, disabled: blocked || n < 1 || (sel != nil && n > sel.QtyLeft)})
	}
	all := 0
	if sel != nil {
		all = sel.QtyLeft
	}
	setQty(p.s("1 個"), 1)
	setQty(p.s("5 個"), 5)
	setQty(p.s("10 個"), 10)
	setQty(p.f("全部（%d）", all), all)
	p.button(p.s("輸入數量"), func(ctx context.Context, it ui.Interaction) error {
		return it.SendModal(ctx, p.quantityModal(p.s("購買數量"), p.f("要買幾個（最多 %d）", all), all,
			func(ctx context.Context, mit ui.Interaction, q int) {
				p.mkt.qty = q
				p.goTo(ctx, mit, "market_shop", "")
			}))
	}, btn{emoji: "✏️", row: 1, disabled: blocked || all < 1})
	listing, qty := p.mkt.item, p.mkt.qty
	p.button(p.s("確定購買"), func(ctx context.Context, it ui.Interaction) error {
		p.mkt.qty = 0
		p.act(ctx, it, p.call("market_buy", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().BuyFromMarket(ctx, p.playerID, listing, qty)
		}), actOpts{})
		return nil
	}, btn{emoji: "✅", row: 2, style: ui.Success, disabled: blocked || qty < 1})
	p.nav(p.s("回市集"), "market", btn{emoji: "⬅️", row: 2})
	p.nav(p.s("我的賣場"), "market_mine", btn{emoji: "🏠", row: 2})
	return e, nil
}

// ---------- 我的賣場 ----------

func (p *Panel) loadMarketMine(ctx context.Context) (any, error) {
	return p.svc().MyMarketShop(ctx, p.playerID)
}

func (p *Panel) marketItemLine(x services.MarketItemView, now time.Time) string {
	line := p.f("%s %s %s 金 ×%d", marketItemEmoji(x), x.Name, money(x.UnitPrice), x.QtyLeft)
	if sold := x.QtyTotal - x.QtyLeft; sold > 0 {
		line += p.f("（已賣 %d）", sold)
	}
	if left := int(x.ExpiresAt.Sub(now).Seconds()); left > 0 && !x.Cancelled {
		line += p.f(" ・ 剩 %s", p.dur(false, left))
	}
	return line
}

func (p *Panel) buildMarketMine(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.MyMarketShopView)
	cfg := market.Current()
	now := time.Now()
	var rules []string
	if !v.Exists {
		rules = []string{
			p.f("🏪 開店 **%s** 金，一開始可以放 **%d** 件商品，每升一級 +%d 格，最多 %d 格。", money(v.OpenGold), cfg.Slots(1),
				cfg.SlotStep, cfg.Slots(market.MaxLevel)),
			listRule(p, cfg),
			p.f("🔒 農場 Lv.%d、建立滿 %d 天才能使用；最高價是參考價的 %d 倍（特殊種子是作物基本售價的 %d 倍）。",
				cfg.MinLevel, cfg.MinFarmDays, cfg.ItemPriceX, cfg.SeedPriceX),
			p.s("🧬 雜交種子賣出後，買家只能種下或再上架，不能育苗、雜交、分享。"),
		}
	}
	status := p.s("營業中")
	switch {
	case v.AdminClosed:
		status = p.s("已被管理員關閉")
	case !v.IsOpen:
		status = p.s("休息中")
	}
	e := &ui.Embed{Title: p.f("🏠 我的賣場 ─「%s」Lv.%d（%d 格）%s", escapeMD(v.Title), v.Level, v.Slots, status), Color: Gold}
	if !v.Exists { // 免費小攤位（2026-12-25）
		e.Title = p.f("🧺 我的小攤位（免費 %d 格）", v.Slots)
		if v.AdminClosed {
			e.Title += " " + status
		}
	}
	var active []string
	for i, x := range v.Active {
		active = append(active, fmt.Sprintf("%d. ", i+1)+p.marketItemLine(x, now))
	}
	for i := len(v.Active); i < v.Slots; i++ {
		active = append(active, p.f("%d. （空）", i+1))
	}
	var parts []any
	if v.Slots > 0 || len(v.Active) > 0 {
		parts = append(parts, Section{Title: p.f("上架中 %d／%d", len(v.Active), v.Slots), Lines: active})
	}
	if len(v.Pending) > 0 {
		var pend []string
		for _, x := range v.Pending {
			why := p.s("到期")
			if x.Cancelled {
				why = p.s("已下架")
			}
			pend = append(pend, p.f("%s %s ×%d（%s）", marketItemEmoji(x), x.Name, x.QtyLeft, why))
		}
		parts = append(parts, Section{Title: p.s("📦 待取回"), Lines: pend})
	}
	parts = append(parts, p.f("今天賣出：%d 筆，實拿 %s 金（手續費 %s）", v.TodayCount, money(v.TodayNet), money(v.TodayFee)))
	if len(rules) > 0 {
		parts = append(parts, Section{Title: p.s("開店說明"), Lines: rules})
	}
	e.Description = runes(sections(parts...), 3500)
	var bottom []string
	if !v.Exists && v.Slots > 0 {
		bottom = append(bottom, p.f("🧺 不用開店也能賣：直接按「➕ 上架」，免費放 %d 件。", v.Slots))
	}
	for _, s := range v.NewSales {
		bottom = append(bottom, p.f("🏪 %s 買了 %s ×%d，你實拿 %s 金", escapeMD(s.Buyer), s.Name, s.Qty, money(s.Total-s.Fee)))
	}
	if v.Blocked != "" {
		bottom = append(bottom, "⚠️ "+v.Blocked)
	}
	if len(bottom) > 0 {
		e.Description += "\n" + Line + "\n" + strings.Join(bottom, "\n")
	}
	e.Footer = p.f("休息中別人看不到你的賣場，但上架期限照樣計時。改標題 %s 金，每天 1 次。", money(v.TitleGold))
	cancel := p.s("➖ 下架商品…")
	if cfg.HasListFee() {
		e.Footer = p.f("下架時擺攤費不退。休息中別人看不到你的賣場，但上架期限照樣計時。改標題 %s 金，每天 1 次。", money(v.TitleGold))
		cancel = p.s("➖ 下架商品（擺攤費不退）…")
	}
	if !v.Exists {
		e.Footer = p.s("商品賣完或下架後，格子就空出來，可以再放下一件。")
	}

	var opts []option
	for _, x := range v.Active {
		opts = append(opts, option{cut(x.Name, 80), fmt.Sprint(x.ListingID), p.f("%s 金 ×%d", money(x.UnitPrice), x.QtyLeft), "➖"})
	}
	shown, page, pages := pagedOptions(opts, p.mkt.cancelPage)
	p.mkt.cancelPage = page
	p.selectMenu(cancel, shown, func(ctx context.Context, it ui.Interaction, value string) error {
		if turnPage(value, &p.mkt.cancelPage, pages) {
			p.goTo(ctx, it, "market_mine", "")
			return nil
		}
		id, _ := strconv.ParseInt(value, 10, 64)
		p.act(ctx, it, p.call("market_cancel", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().CancelListing(ctx, p.playerID, id)
		}), actOpts{noProgress: true})
		return nil
	}, 0, "")
	full := len(v.Active) >= v.Slots
	p.button(p.s("上架"), func(ctx context.Context, it ui.Interaction) error {
		if p.mkt.listKind == "" {
			p.mkt.listKind = models.MarketKindSeed
		}
		p.mkt.listKey, p.mkt.listQty, p.mkt.listPrice, p.mkt.listPage = "", 0, 0, 0
		p.goTo(ctx, it, "market_list", "")
		return nil
	}, btn{emoji: "➕", row: 1, style: ui.Success, disabled: full || v.AdminClosed || v.Blocked != "" || !v.Enabled})
	p.button(p.f("取回（%d）", len(v.Pending)), func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("market_collect", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().CollectListings(ctx, p.playerID)
		}), actOpts{noProgress: true})
		return nil
	}, btn{emoji: "📦", row: 1, disabled: len(v.Pending) == 0})
	if !v.Exists {
		p.button(p.f("開店（%s 金）", money(v.OpenGold)), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("market_open", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().OpenMarketShop(ctx, p.playerID)
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: "🏪", row: 1, style: ui.Primary, disabled: !v.Enabled || v.Blocked != "" || v.Gold < v.OpenGold})
		p.nav(p.s("收購單"), "market_orders", btn{emoji: "📢", row: 2})
		p.nav(p.s("回市集"), "market", btn{emoji: "⬅️", row: 2})
		p.navBack(2)
		return e, nil
	}
	p.button(p.s("改標題"), func(ctx context.Context, it ui.Interaction) error {
		return it.SendModal(ctx, &ui.Modal{
			Title: cut(p.f("賣場標題（%s 金，每天 1 次）", money(v.TitleGold)), 45),
			Inputs: []ui.TextInput{{Label: p.f("新的標題（1–%d 字）", market.TitleMaxLen), Default: v.Title,
				MaxLength: market.TitleMaxLen, Required: true}},
			OnSubmit: func(ctx context.Context, mit ui.Interaction, values []string) error {
				title := strings.TrimSpace(first(values))
				p.act(ctx, mit, p.call("market_title", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().SetMarketTitle(ctx, p.playerID, title)
				}), actOpts{noProgress: true})
				return nil
			},
		})
	}, btn{emoji: "✏️", row: 1, disabled: v.TitleToday || v.Gold < v.TitleGold})
	if v.UpgradeCost > 0 {
		label, style := p.f("升級 %d 格（%s 金）", v.NextSlots, money(v.UpgradeCost)), ui.Secondary
		if p.confirm == "market_upgrade" {
			label, style = p.s("確認升級賣場"), ui.Danger
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if p.confirm != "market_upgrade" {
				p.confirm = "market_upgrade"
				p.refresh(ctx, it, p.f("⚠️ 賣場升級到 %d 格需要 %s 金幣，再按一次「確認升級賣場」。", v.NextSlots, money(v.UpgradeCost)),
					nil, p.s("重繪"), time.Time{})
				return nil
			}
			p.act(ctx, it, p.call("market_upgrade", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().UpgradeMarketShop(ctx, p.playerID)
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: "⬆️", row: 1, style: style, disabled: v.Gold < v.UpgradeCost})
	}
	openLabel, openEmoji := p.s("營業中"), "🔔"
	if !v.IsOpen {
		openLabel, openEmoji = p.s("休息中"), "💤"
	}
	p.button(openLabel, func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("market_toggle", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().ToggleMarketShop(ctx, p.playerID)
		}), actOpts{noProgress: true})
		return nil
	}, btn{emoji: openEmoji, row: 1, disabled: v.AdminClosed})
	p.nav(p.s("收購單"), "market_orders", btn{emoji: "📢", row: 2})
	p.nav(p.s("回市集"), "market", btn{emoji: "⬅️", row: 2})
	p.navBack(2)
	return e, nil
}

// ---------- 上架 ----------

type marketListData struct {
	shop  services.MyMarketShopView
	items []services.MarketSellable
}

func (p *Panel) loadMarketList(ctx context.Context) (any, error) {
	shop, err := p.svc().MyMarketShop(ctx, p.playerID)
	if err != nil {
		return nil, err
	}
	if p.mkt.listKind == "" {
		p.mkt.listKind = models.MarketKindSeed
	}
	items, err := p.svc().MarketSellables(ctx, p.playerID, p.mkt.listKind)
	return marketListData{shop, items}, err
}

func (p *Panel) buildMarketList(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(marketListData)
	cfg := market.Current()
	kind := marketKindLabels[p.mkt.listKind]
	e := &ui.Embed{Title: p.f("➕ ✦ 上架：%s ✦", p.s(kind[0])), Color: Gold}
	var sel *services.MarketSellable
	for i := range d.items {
		if d.items[i].Key == p.mkt.listKey {
			sel = &d.items[i]
		}
	}
	if sel == nil {
		p.mkt.listKey, p.mkt.listQty, p.mkt.listPrice = "", 0, 0
	}
	head := []string{p.f("賣場 %d／%d 格", len(d.shop.Active), d.shop.Slots)}
	if len(d.items) == 0 {
		head = append(head, p.s("沒有這一類可以上架的物品。"))
	}
	if p.mkt.listKind == models.MarketKindSeed {
		head = append(head, p.s("🧬 作物、基因、突變都相同就算同款，可以放在同一格（不分世代和培育者）；雜交種子賣出後，買家只能種下或再上架。"))
	}
	parts := []any{Section{Lines: head}}
	var bottom []string
	if sel != nil {
		info := []string{p.f("%s ・ 可以上架 %d 個", sel.Name, sel.Qty)}
		if sel.Locked > 0 {
			info = append(info, p.f("🔒 另外 %d 個是 %d 小時內在市集買到的，還不能上架", sel.Locked, cfg.ResaleHours))
		}
		if sel.Seed != nil {
			if c := p.seedCredit(*sel.Seed, 0); c != "" {
				info = append(info, c)
			}
		}
		info = append(info, p.f("參考價 %s 金 ・ 建議 %s～%s 金 ・ **最高 %s 金**", money(sel.Ref), money(sel.SuggestLow),
			money(sel.SuggestHigh), money(sel.MaxPrice)))
		parts = append(parts, Section{Title: p.s("選取的物品"), Lines: info})
		if p.mkt.listQty > 0 && p.mkt.listPrice > 0 {
			total := p.mkt.listQty * p.mkt.listPrice
			fee := cfg.ListFee(total)
			net := total - cfg.TradeFee(total)
			if fee > 0 {
				bottom = append(bottom, p.f("🧾 %s ×%d，單價 %s：總價 %s，擺攤費 **%s**（不退），全部賣掉實拿 %s 金", sel.Name, p.mkt.listQty,
					money(p.mkt.listPrice), money(total), money(fee), money(net)))
			} else {
				bottom = append(bottom, p.f("🧾 %s ×%d，單價 %s：總價 %s，全部賣掉實拿 %s 金", sel.Name, p.mkt.listQty,
					money(p.mkt.listPrice), money(total), money(net)))
			}
			if p.mkt.listPrice > sel.MaxPrice {
				bottom = append(bottom, p.f("⚠️ 單價超過最高價 %s 金", money(sel.MaxPrice)))
			}
		} else {
			bottom = append(bottom, p.s("按「✏️ 數量與單價」輸入後再確定上架。"))
		}
	}
	e.Description = sections(parts...)
	if len(bottom) > 0 {
		e.Description += "\n" + Line + "\n" + strings.Join(bottom, "\n")
	}
	e.Footer = p.f("上架後物品先移出背包；%d 小時到期，沒賣完的放在「待取回」。", cfg.ListHours)

	var kinds []option
	for _, k := range marketKindOrder {
		l := marketKindLabels[k]
		kinds = append(kinds, option{p.s(l[0]), k, "", l[1]})
	}
	p.selectMenu(p.s("選擇種類…"), kinds, func(ctx context.Context, it ui.Interaction, value string) error {
		p.mkt.listKind, p.mkt.listKey, p.mkt.listQty, p.mkt.listPrice, p.mkt.listPage = value, "", 0, 0, 0
		p.goTo(ctx, it, "market_list", "")
		return nil
	}, 0, p.mkt.listKind)
	var opts []option
	for _, x := range d.items {
		desc := p.f("可上架 %d 個｜參考價 %s｜最高 %s", x.Qty, money(x.Ref), money(x.MaxPrice))
		emoji := kind[1]
		if x.Seed != nil {
			desc = p.f("×%d｜%s｜最高 %s", x.Qty, seedOptionDesc(*x.Seed), money(x.MaxPrice))
			emoji = cropEmoji(x.Seed.CropCode)
		} else if em, ok := MaterialEmoji[strings.Split(x.Key, "|")[1]]; ok {
			emoji = em
		}
		opts = append(opts, option{cut(x.Name, 80), x.Key, desc, emoji})
	}
	shown, page, pages := pagedOptions(opts, p.mkt.listPage)
	p.mkt.listPage = page
	selected := ""
	if sel != nil {
		selected = sel.Key
	}
	p.selectMenu(p.s("選擇要上架的物品…"), shown, func(ctx context.Context, it ui.Interaction, value string) error {
		if !turnPage(value, &p.mkt.listPage, pages) {
			p.mkt.listKey, p.mkt.listQty, p.mkt.listPrice = value, 0, 0
		}
		p.goTo(ctx, it, "market_list", "")
		return nil
	}, 1, selected)
	maxQty, defPrice, maxPrice := 0, 0, 0
	if sel != nil {
		maxQty, defPrice, maxPrice = min(sel.Qty, market.MaxListQty), sel.Ref, sel.MaxPrice
		if p.mkt.listPrice > 0 {
			defPrice = p.mkt.listPrice
		}
	}
	p.button(p.s("數量與單價"), func(ctx context.Context, it ui.Interaction) error {
		defQty := maxQty
		if p.mkt.listQty > 0 {
			defQty = p.mkt.listQty
		}
		return it.SendModal(ctx, &ui.Modal{
			Title: cut(p.s("上架的數量與單價"), 45),
			Inputs: []ui.TextInput{
				{Label: p.f("數量（1–%d）", maxQty), Default: fmt.Sprint(defQty), MaxLength: 4, Required: true},
				{Label: p.f("單價（最高 %s）", money(maxPrice)), Default: fmt.Sprint(defPrice), MaxLength: 9, Required: true},
			},
			OnSubmit: func(ctx context.Context, mit ui.Interaction, values []string) error {
				if len(values) < 2 {
					return nil
				}
				q, ok1 := parseDigits(strings.TrimSpace(values[0]))
				price, ok2 := parseDigits(strings.ReplaceAll(strings.TrimSpace(values[1]), ",", ""))
				if !ok1 || !ok2 || q < 1 || q > maxQty || price < 1 {
					return mit.SendMessage(ctx, ui.Message{Content: ptr(p.f("請輸入 1–%d 的數量與正整數的單價。", maxQty)), Ephemeral: true})
				}
				p.mkt.listQty, p.mkt.listPrice = q, price
				p.goTo(ctx, mit, "market_list", "")
				return nil
			},
		})
	}, btn{emoji: "✏️", row: 2, disabled: sel == nil || maxQty < 1})
	key, qty, price := p.mkt.listKey, p.mkt.listQty, p.mkt.listPrice
	p.button(p.s("確定上架"), func(ctx context.Context, it ui.Interaction) error {
		p.mkt.listKey, p.mkt.listQty, p.mkt.listPrice = "", 0, 0
		p.act(ctx, it, p.call("market_list", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().ListOnMarket(ctx, p.playerID, key, qty, price)
		}), actOpts{page: "market_mine", noProgress: true})
		return nil
	}, btn{emoji: "✅", row: 2, style: ui.Success, disabled: sel == nil || qty < 1 || price < 1 || price > sel.MaxPrice})
	p.nav(p.s("我的賣場"), "market_mine", btn{emoji: "🏠", row: 2})
	return e, nil
}

// ---------- 借花粉雜交 ----------

type labPollenData struct {
	lab    services.SeedLabView
	offers []services.PollenOfferView
}

func (p *Panel) loadLabPollen(ctx context.Context) (any, error) {
	v, err := p.svc().SeedLab(ctx, p.playerID)
	if err != nil {
		return nil, err
	}
	offers, err := p.svc().PollenOffers(ctx, p.playerID)
	return labPollenData{v, offers}, err
}

func (p *Panel) buildLabPollen(ctx context.Context, data any) (*ui.Embed, error) {
	d := data.(labPollenData)
	v := d.lab
	if !v.Built {
		return p.buildLab(ctx, v)
	}
	st := &p.mkt
	cfg := market.Current()
	mother := findSeed(v, st.pollenMother)
	if mother != nil && mother.Busy {
		mother, st.pollenMother = nil, 0
	}
	var pollen *services.PollenOfferView
	for i := range d.offers {
		if d.offers[i].SeedID == st.pollenSeed {
			pollen = &d.offers[i]
		}
	}
	if pollen == nil {
		st.pollenSeed = 0
	}
	if st.pollenResin && v.Materials[seedlab.MatResin] == 0 {
		st.pollenResin = false
	}
	if st.pollenHerb && v.Materials[seedlab.MatHerb] == 0 {
		st.pollenHerb = false
	}
	if st.pollenCatalyst != "" && v.Materials[seedlab.MatCrystal] == 0 {
		st.pollenCatalyst = ""
	}
	name := func(code string) string { return lookupOr(v.CropNames, code, code) }
	e := &ui.Embed{Title: p.s("🌸 ✦ 借花粉雜交 ✦"), Color: Teal}
	var preview []string
	if mother != nil {
		preview = append(preview, p.s("♀ 母本：")+seedLine(*mother))
	}
	if pollen != nil {
		preview = append(preview, p.f("🌸 花粉：%s ─ %s（%s）", seedLine(pollen.Seed), escapeMD(pollen.Lender), escapeMD(pollen.GroupName)))
	}
	if mother != nil && pollen != nil {
		plan := seedlab.CrossPlan{Mother: mother.CropCode, Father: pollen.Seed.CropCode, Resin: st.pollenResin, Herb: st.pollenHerb,
			Catalyst: st.pollenCatalyst}
		code, bp, _ := plan.Result()
		duration := v.Breed.Time(plan.Duration())
		switch {
		case mother.CropCode == pollen.Seed.CropCode:
			preview = append(preview, p.f("➡️ 改良基因（同品種）：**%s**　約 %s", name(code), p.dur(true, int(duration.Seconds()))))
		case services.CrossKnown(mother.CropCode, pollen.Seed.CropCode, v.KnownHybrids):
			preview = append(preview, p.f("➡️ 雜交：**%s**　成功率 %s%%　約 %s", name(code), fmtPct(float64(v.Breed.Cross(bp))/100),
				p.dur(true, int(duration.Seconds()))))
		default:
			preview = append(preview, p.s("➡️ 試驗雜交：**❔ 結果未知**（成功率、時間培育後才知道）"))
		}
		preview = append(preview, p.f("💰 謝禮 %s＋手續費 %s ＝ **%s** 金（取消時不退）", money(pollen.Fee), money(pollen.SystemFee),
			money(pollen.Total())))
	} else {
		preview = append(preview, p.s("選好自己的母本與別人開放的花粉。花粉不會用掉對方的種子。"))
	}
	var offers []string
	for _, o := range d.offers {
		fee := p.s("免費")
		if o.Fee > 0 {
			fee = p.f("謝禮 %s", money(o.Fee))
		}
		offers = append(offers, p.f("%s ─ %s（%s）・ %s ・ 今天 %d／%d", seedLine(o.Seed), escapeMD(o.Lender), escapeMD(o.GroupName), fee,
			o.UsedToday, o.PerDay))
	}
	if len(offers) == 0 {
		offers = []string{p.s("和你在同一個群組的玩家目前沒有開放花粉。")}
	}
	e.Description = runes(sections(
		Section{Title: p.s("這次培育"), Lines: preview},
		Section{Title: p.f("可以借的花粉（%d 份）", len(d.offers)), Lines: offers},
		"🧰 "+labMaterialLine(v, seedlab.MatResin, seedlab.MatHerb, seedlab.MatCrystal),
	), 3500)
	e.Description += "\n" + Line + "\n" + p.f("🌸 只列出和你在同一個群組的玩家；借花粉要付謝禮＋%s 金手續費（另加謝禮的 %d%%），成功培育出新作物時對方也會拿到一顆。每天最多借 %d 次。",
		money(cfg.PollenSystemFee), cfg.PollenFeePct, cfg.PollenPerBorrowDay)
	e.Footer = p.f("研究槽空 %d 個。兩人一起培育出來的種子都可以育苗。", v.FreeSlots)

	var mothers []option
	for _, s := range sortSeedsByCrop(v.Seeds) {
		if !s.Busy && !s.NoClone { // 受贈的雜交種子不能當母本（2026-12-18）
			mothers = append(mothers, option{seedOptionLabel(s), fmt.Sprint(s.ID), seedOptionDesc(s), cropEmoji(s.CropCode)})
		}
	}
	shown, page, pages := pagedOptions(mothers, st.pollenMotherPage)
	st.pollenMotherPage = page
	msel := ""
	if mother != nil {
		msel = fmt.Sprint(mother.ID)
	}
	p.selectMenu(p.s("♀ 選擇母本"), shown, func(ctx context.Context, it ui.Interaction, value string) error {
		if !turnPage(value, &st.pollenMotherPage, pages) {
			st.pollenMother, _ = strconv.ParseInt(value, 10, 64)
		}
		p.goTo(ctx, it, "lab_pollen", "")
		return nil
	}, 0, msel)
	var opts []option
	for _, o := range d.offers {
		desc := p.f("%s｜%s｜%s 金", o.Lender, seedOptionDesc(o.Seed), money(o.Total()))
		opts = append(opts, option{p.f("%s 第 %d 代", o.Seed.CropName, o.Seed.Generation), fmt.Sprint(o.SeedID), desc, "🌸"})
	}
	pshown, ppage, ppages := pagedOptions(opts, st.pollenPage)
	st.pollenPage = ppage
	psel := ""
	if pollen != nil {
		psel = fmt.Sprint(pollen.SeedID)
	}
	p.selectMenu(p.s("🌸 選擇借用的花粉"), pshown, func(ctx context.Context, it ui.Interaction, value string) error {
		if !turnPage(value, &st.pollenPage, ppages) {
			st.pollenSeed, _ = strconv.ParseInt(value, 10, 64)
		}
		p.goTo(ctx, it, "lab_pollen", "")
		return nil
	}, 1, psel)
	toggle := func(label, emoji string, on *bool, have int) {
		style := ui.Secondary
		if *on {
			style, label = ui.Success, "✓ "+label
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			*on = !*on
			p.goTo(ctx, it, "lab_pollen", "")
			return nil
		}, btn{emoji: emoji, style: style, row: 2, disabled: have == 0 && !*on})
	}
	toggle(p.f("樹脂（%d）", v.Materials[seedlab.MatResin]), "🍯", &st.pollenResin, v.Materials[seedlab.MatResin])
	toggle(p.f("藥草（%d）", v.Materials[seedlab.MatHerb]), "🌿", &st.pollenHerb, v.Materials[seedlab.MatHerb])
	if v.Materials[seedlab.MatCrystal] > 0 {
		label, style := p.s("不使用水晶催化劑"), ui.Secondary
		if st.pollenCatalyst != "" {
			label, style = "✓ "+p.f("水晶催化%s基因", seedlab.GeneNames[st.pollenCatalyst]), ui.Success
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			st.pollenCatalyst = nextCatalyst(st.pollenCatalyst)
			p.goTo(ctx, it, "lab_pollen", "")
			return nil
		}, btn{emoji: "💎", style: style, row: 2})
	}
	p.button(p.s("借花粉雜交"), func(ctx context.Context, it ui.Interaction) error {
		m, seed, resin, herb, cat := st.pollenMother, st.pollenSeed, st.pollenResin, st.pollenHerb, st.pollenCatalyst
		st.pollenMother, st.pollenSeed = 0, 0
		p.act(ctx, it, p.call("start_pollen_cross", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().StartPollenCross(ctx, p.playerID, m, seed, resin, herb, cat)
		}), actOpts{page: "lab", noProgress: true})
		return nil
	}, btn{emoji: "🌸", style: ui.Success, row: 3, disabled: mother == nil || pollen == nil || v.FreeSlots == 0})
	p.myPollenNav(v, 3)
	p.labNav(3)
	p.nav(p.s("玩家市集"), "market", btn{emoji: "🏪", row: 3, fold: 1})
	return e, nil
}

// ---------- 我開放的花粉（2026-12-30 使用者要求：想關掉時找不到是哪一顆開放了） ----------

// pollenSeeds 開放借花粉的種子（含培育中的）。
func pollenSeeds(v services.SeedLabView) []services.LabSeedView {
	return slices.DeleteFunc(sortSeedsByCrop(v.Seeds), func(s services.LabSeedView) bool { return !s.PollenOpen })
}

func (p *Panel) myPollenNav(v services.SeedLabView, row int) {
	p.nav(p.f("我開放的花粉（%d）", len(pollenSeeds(v))), "lab_pollen_mine", btn{emoji: "🌼", row: row, fold: 1})
}

// buildMyPollen 列出自己開放借花粉的種子，選了就直接關閉。
func (p *Panel) buildMyPollen(ctx context.Context, data any) (*ui.Embed, error) {
	v := data.(services.SeedLabView)
	if !v.Built {
		return p.buildLab(ctx, v)
	}
	cfg := market.Current()
	open := pollenSeeds(v)
	e := &ui.Embed{Title: p.s("🌼 ✦ 我開放的花粉 ✦"), Color: Teal}
	var lines []string
	var opts []option
	for _, s := range open {
		fee := p.s("免費")
		if s.PollenFee > 0 {
			fee = p.f("謝禮 %s", money(s.PollenFee))
		}
		lines = append(lines, p.f("%s ・ %s ・ 今天 %d／%d", seedLine(s), fee, s.PollenToday, cfg.PollenPerSeedDay))
		opts = append(opts, option{p.f("關閉 %s", seedOptionLabel(s)), fmt.Sprint(s.ID), seedOptionDesc(s) + "　" + fee, cropEmoji(s.CropCode)})
	}
	title := Section{Title: p.f("開放中（%d／%d 顆）", len(open), cfg.PollenOpenMax), Lines: lines}
	hint := p.s("👇 選一顆就關閉，關閉後可以種下、當父本或丟棄；已經借出去的花粉照樣能用。")
	if len(open) == 0 {
		title.Lines = []string{p.s("目前沒有開放任何種子。")}
		hint = p.s("到種子庫選一顆種子，按「開放借花粉」就會列在這裡。")
	}
	e.Description = runes(sections(title, hint), 3900)
	p.selectMenu(p.s("🌼 選擇要關閉的種子…"), opts, func(ctx context.Context, it ui.Interaction, value string) error {
		id, _ := strconv.ParseInt(value, 10, 64)
		p.act(ctx, it, p.call("set_pollen", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().SetPollen(ctx, p.playerID, id, false, 0)
		}), actOpts{noProgress: true})
		return nil
	}, 0, "")
	p.nav(p.s("種子庫"), "lab_seeds", btn{emoji: "🌰", row: 1})
	p.nav(p.s("借花粉"), "lab_pollen", btn{emoji: "🌸", row: 1})
	p.labNav(1)
	return e, nil
}

// listRule 我的賣場的上架規則說明（沒有擺攤費時不提，2026-12-18）。
func listRule(p *Panel, cfg *market.Config) string {
	if cfg.HasListFee() {
		return p.f("🏷️ 上架付擺攤費（總價的 %d%%，最低 %s、最高 %s），賣出時收 %d%% 手續費；%d 小時後到期。",
			cfg.ListFeePct, money(cfg.ListFeeMin), money(cfg.ListFeeMax), cfg.TradeFeePct, cfg.ListHours)
	}
	return p.f("🏷️ 上架不收費，賣出時收 %d%% 手續費；%d 小時後到期。", cfg.TradeFeePct, cfg.ListHours)
}
