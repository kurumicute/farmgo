package bot

// 面板頁面：種子實驗室（Go 版新增，2026-11-13；從「🌱 農田」頁進入）。
// 實驗室頁面不產生圖片（雜交、選種子的點擊很頻繁，只用文字與 Embed，避免卡頓）。

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/hourglass"
	"farmgm/internal/game/market"
	"farmgm/internal/game/seedlab"
	"farmgm/internal/services"
)

// Teal 種子實驗室的顏色。
const Teal = 0x1ABC9C

// labState 實驗室頁面的選擇（面板狀態）。
type labState struct {
	seed     int64 // 種子庫頁選取的種子
	mother   int64 // 雜交頁的母本、父本
	father   int64
	resin    bool
	herb     bool
	catalyst string // 基因代碼；"" = 不使用
	// 育苗頁：選取的種子、排程次數（0 = 1 次）、是否加藥草、次數選單的頁碼（上限超過 25 次時選單內翻頁）
	cloneSeed      int64
	cloneBatches   int
	cloneHerb      bool
	cloneBatchPage int
	// 種子超過 25 顆（Discord 選單上限）時分頁：種子庫頁、雜交頁的母本與父本選單各自的頁碼
	seedPage, motherPage, fatherPage int
	// 種子庫「分享給…」選單的頁碼（2026-12-17 玩家反映伺服器超過 25 人時看不到某些人）
	sharePage int
	// 種子庫頁的作物篩選（"" / cropFilterAll = 全部）與篩選選單的頁碼（2026-11-17）
	filter     string
	filterPage int
	// 雜交頁母本、父本選單的作物篩選（"" / cropFilterAll = 全部；2026-11-17）與篩選選單的頁碼
	// （2026-11-30 改成種子庫的獨立篩選選單，母本、父本各一個）
	motherCrop, fatherCrop             string
	motherFilterPage, fatherFilterPage int
	// 丟棄頁（2026-11-20）：勾選要丟棄的種子（跨頁保留）、作物篩選、清單與篩選選單的頁碼
	discard                        []int64
	discardCrop                    string
	discardPage, discardFilterPage int
	// 取消研究頁（2026-12-16）：選取的研究槽（0 = 還沒選）
	cancelSlot int
}

// pageOf 第 page 頁（每頁 ui.MaxOptions 項）的內容、修正後的頁碼與總頁數。
func pageOf[T any](items []T, page int) ([]T, int, int) {
	pages := pageCount(len(items), ui.MaxOptions)
	page = max(0, min(page, pages-1))
	return items[min(len(items), page*ui.MaxOptions):min(len(items), (page+1)*ui.MaxOptions)], page, pages
}

// 選單內翻頁的選項值。
const (
	pagePrev = "__page_prev"
	pageNext = "__page_next"
)

// pagedOptions 選單內翻頁：超過 25 項時每頁 23 項，第一項「上一頁」、最後一項「下一頁」（翻頁不用另外佔一列按鈕，
// 也一定緊貼在對應的選單上）。回傳這一頁的選項、修正後的頁碼與總頁數。
func pagedOptions(all []option, page int) ([]option, int, int) {
	if len(all) <= ui.MaxOptions {
		return all, 0, 1
	}
	items, page, pages := pageSlice(all, page, ui.MaxOptions-2)
	return pageNavOptions(items, page, pages), page, pages
}

// pageNavOptions 在這一頁的選項前後加上「上一頁」「下一頁」（只有一頁時不加；每頁最多 23 項）。
func pageNavOptions(items []option, page, pages int) []option {
	if pages <= 1 {
		return items
	}
	prev, next := (page-1+pages)%pages+1, (page+1)%pages+1
	out := []option{{fmt.Sprintf("上一頁：翻到第 %d 頁（目前第 %d/%d 頁）", prev, page+1, pages), pagePrev, "選這項只會翻頁", "◀️"}}
	out = append(out, items...)
	return append(out, option{fmt.Sprintf("下一頁：翻到第 %d 頁（目前第 %d/%d 頁）", next, page+1, pages), pageNext, "選這項只會翻頁", "▶️"})
}

// turnPage 選到選單內的翻頁選項時更新頁碼（循環）並回傳 true。
func turnPage(value string, page *int, pages int) bool {
	switch value {
	case pagePrev:
		*page = ((*page-1)%pages + pages) % pages
	case pageNext:
		*page = (*page + 1) % pages
	default:
		return false
	}
	return true
}

// pageSlice 每頁 size 項時第 page 頁的內容、修正後的頁碼與總頁數（文字清單分頁用，例如紀錄、價目表）。
func pageSlice[T any](items []T, page, size int) ([]T, int, int) {
	pages := pageCount(len(items), size)
	page = max(0, min(page, pages-1))
	return items[min(len(items), page*size):min(len(items), (page+1)*size)], page, pages
}

// navFirstPage 前往有分頁的頁面，並從第 1 頁開始（從別頁進入時用；頁內翻頁用 pageButtons）。
func (p *Panel) navFirstPage(label, page string, field *int, o btn) {
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		*field = 0
		p.goTo(ctx, it, page, "")
		return nil
	}, o)
}

// pageButtons 上一頁／下一頁按鈕（循環翻頁）；只有一頁時不顯示。
func (p *Panel) pageButtons(label string, page *int, pages, row int, target string) {
	if pages <= 1 {
		return
	}
	move := func(delta int) ui.Handler {
		return func(ctx context.Context, it ui.Interaction) error {
			*page = ((*page+delta)%pages + pages) % pages
			p.goTo(ctx, it, target, "")
			return nil
		}
	}
	prev, next := p.f("上一頁（%d/%d）", *page+1, pages), p.s("下一頁")
	if label != "" {
		prev, next = p.f("%s上一頁（%d/%d）", label, *page+1, pages), p.f("%s下一頁", label)
	}
	p.button(prev, move(-1), btn{emoji: "◀️", row: row})
	p.button(next, move(1), btn{emoji: "▶️", row: row})
}

func (p *Panel) loadLab(ctx context.Context) (any, error) {
	return p.svc().SeedLab(ctx, p.playerID)
}

// labIntro 實驗室介紹（也放在未解鎖畫面）。
func labIntro() string {
	return fmt.Sprintf("🧪 把一般種子**鑑定**成有基因的特殊種子，再用兩顆種子**雜交**培育出更好的基因或全新的雜交作物；"+
		"**突變研究**能讓種子帶上突變並一直傳承下去（珍稀變種、夜光作物每次種下有機率不出現）。基因有 4 種（%s），每種 1–5 級。",
		strings.Join(func() []string {
			out := make([]string, len(seedlab.GeneOrder))
			for i, g := range seedlab.GeneOrder {
				out[i] = seedlab.GeneEmoji[g] + seedlab.GeneNames[g]
			}
			return out
		}(), "、"))
}

func geneEffects() string {
	c := seedlab.Current()
	return fmt.Sprintf("⏱️ 生長：每級生長時間 -%d%%　🧺 產量：每級收成數量 +%d%%（無條件進位）　⭐ 品質：每級品質加成 +%s%%　🧬 突變：每級突變機率 +%s%%（1 級沒有加成）",
		c.GrowthPctPerLevel, c.YieldPctPerLevel, bpPct(c.QualityBPPerLevel), bpPct(c.MutationBPPerLevel))
}

// bpPct 萬分比 → 百分比文字（例如 50 → 0.5）。
func bpPct(bp int) string { return strconv.FormatFloat(float64(bp)/100, 'f', -1, 64) }

// labCodexButtons 實驗室頁的圖鑑按鈕：特殊種子與菇類（開啟圖鑑頁的對應分類）。
// labSeedSources 特殊種子與雜交種子的取得方式（2026-11-14 玩家詢問後加上）。
func (p *Panel) labSeedSources() []string {
	return []string{
		p.s("🔬 **鑑定**：背包的一般種子 → 特殊種子（商店不賣的稀有種子，例如琥珀瓜、月光花，基因比較高）"),
		p.s("🧬 **雜交／改良**：兩顆特殊種子培育出一顆新的（只消耗父本，母本放回種子庫）；不同品種配對成功會得到雜交作物"),
		p.f("🌱 **育苗**：付金幣複製同基因的種子，每次 1–3 顆（加藥草機率更高；群組小鎮的種子實驗室最多 4 顆；原本有突變時每顆 %s%% 機率複製），可以一次排程好幾次，用來種滿農田", bpPct(seedlab.Current().CloneMutationBP)),
		p.f("🌾 **收成取回**：種下特殊種子，收成時有 %s%% 機率取回 1 顆同基因的種子", bpPct(seedlab.Current().InheritBP)),
		p.f("🎁 **朋友分享**：同伺服器的玩家每天最多送 %d 顆，沒有實驗室也能收", seedlab.Current().ShareSendPerDay),
		p.s("🍈 稀有的一般種子（琥珀瓜、月光花）來自⛰️ 山洞探險與🎁 每週特賣，拿到後可以鑑定；雜交作物的種子只能靠雜交、收成取回或朋友分享。"),
	}
}

func (p *Panel) labCodexButtons(row int) {
	for _, c := range []struct{ key, label, emoji string }{{"lab", p.s("特殊種子圖鑑"), "📖"}, {"mushroom", p.s("菇類圖鑑"), "🍄"}} {
		key := c.key
		p.button(c.label, func(ctx context.Context, it ui.Interaction) error {
			p.codexCategory = key
			p.goTo(ctx, it, "codex", "")
			return nil
		}, btn{emoji: c.emoji, row: row, fold: 1})
	}
}

func labMaterialLine(v services.SeedLabView, codes ...string) string {
	var parts []string
	for _, code := range codes {
		parts = append(parts, fmt.Sprintf("%s%s %d", lookupOr(MaterialEmoji, code, ""), lookupOr(v.MaterialNames, code, code), v.Materials[code]))
	}
	return strings.Join(parts, "　")
}

func seedLine(s services.LabSeedView) string {
	line := fmt.Sprintf("%s **%s** 第 %d 代　%s", cropEmoji(s.CropCode), s.CropName, s.Generation, s.Genes.Stars())
	if s.MutationName != "" {
		line += "　✨" + s.MutationName
	}
	if s.Busy {
		line += "　⏳培育中"
	}
	switch {
	case s.MarketLocked: // 2026-12-18：市集買的雜交種子只能種下或上架
		line += "　🏪"
	case s.NoClone: // 2026-12-18：受贈的雜交種子只能種下或再分享
		line += "　🎁"
	}
	if s.PollenOpen {
		line += "　🌸"
	}
	return line
}

func seedOptionLabel(s services.LabSeedView) string {
	return fmt.Sprintf("%s 第 %d 代", s.CropName, s.Generation) // 同名種子以說明欄的基因星等區分，不顯示資料庫編號
}

func seedOptionDesc(s services.LabSeedView) string {
	desc := s.Genes.Stars()
	if s.MutationName != "" {
		desc += "　✨" + s.MutationName
	}
	return desc
}

func findSeed(v services.SeedLabView, id int64) *services.LabSeedView {
	for i := range v.Seeds {
		if v.Seeds[i].ID == id {
			return &v.Seeds[i]
		}
	}
	return nil
}

func (p *Panel) labNav(row int) {
	p.nav(p.s("回實驗室"), "lab", btn{emoji: "🧪", row: row, short: p.s("返回")})
}

// ---------- 實驗室主頁 ----------

// vaultFull 種子庫滿了的說明（2026-12-25 使用者要求：有些操作會因為滿了用不了，要寫出來）；還有空位時是空字串。
func (p *Panel) vaultFull(v services.SeedLabView) string {
	if !v.Built || len(v.Seeds) < v.Capacity {
		return ""
	}
	msg := p.f("⚠️ **種子庫滿了（%d／%d）**：不能鑑定、育苗，也不能收朋友分享或買特殊種子，收成時拿不回種子。", len(v.Seeds), v.Capacity)
	if v.NextLibraryPrice > 0 {
		return msg + "\n" + p.f("到「種子庫」種下、分享或丟棄一些，或花 %s 金擴充 %d 格。", money(v.NextLibraryPrice), seedlab.Current().LibraryStep)
	}
	return msg + "\n" + p.s("到「種子庫」種下、分享或丟棄一些，就能繼續。")
}

func (p *Panel) buildLab(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.SeedLabView)
	e := &ui.Embed{Title: p.s("🧪 ✦ 種子實驗室 ✦"), Color: Teal}
	if !v.Unlocked || !v.Built {
		if !v.Unlocked {
			e.Description = sections(p.f("🔒 種子實驗室在農場 **Lv.%d** 開放（目前 Lv.%d）。", v.UnlockLevel, v.Level), labIntro(),
				Section{Title: p.s("特殊種子怎麼來"), Lines: p.labSeedSources()})
		} else {
			mark := "✅"
			if v.Gold < v.BuildGold {
				mark = "❌"
			}
			e.Description = sections(labIntro(), Section{Title: p.s("建造需要"),
				Lines: []string{p.f("%s 💰 金幣 %s／%s", mark, money(v.Gold), money(v.BuildGold))}},
				Section{Title: p.s("特殊種子怎麼來"), Lines: p.labSeedSources()})
			confirming := p.confirm == "lab_build"
			label, style := p.s("建造實驗室"), ui.Success
			if confirming {
				label, style = p.s("確認建造"), ui.Danger
			}
			p.button(label, func(ctx context.Context, it ui.Interaction) error {
				if p.confirm != "lab_build" {
					p.confirm = "lab_build"
					p.refresh(ctx, it, p.f("⚠️ 建造會花費 %s 金幣，再按一次「確認建造」。", money(v.BuildGold)), nil, p.s("重繪"), time.Time{})
					return nil
				}
				p.act(ctx, it, p.call("build_seed_lab", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().BuildSeedLab(ctx, p.playerID)
				}), actOpts{})
				return nil
			}, btn{emoji: "🏗️", style: style, row: 0, disabled: v.Gold < v.BuildGold})
		}
		if len(v.Seeds) > 0 { // 沒有實驗室也能收朋友分享的種子並種下
			e.Description += p.f("\n\n🎁 種子庫裡有 **%d** 顆朋友分享的特殊種子，沒有實驗室也能種下。", len(v.Seeds))
			p.nav(p.f("種子庫（%d）", len(v.Seeds)), "lab_seeds", btn{emoji: "🌰", style: ui.Primary, row: 1})
		}
		p.labCodexButtons(1)
		p.nav(p.s("回農田"), "plots", btn{emoji: "🌱", row: 2})
		p.navBack(2)
		return e, nil
	}

	levelLine := p.f("🔬 研究等級 **Lv.%d**　經驗 %d", v.LabLevel, v.Exp)
	if v.NextExp > 0 {
		levelLine += p.f("／%d（%s）", v.NextExp, bar(v.Exp, v.NextExp, 8))
	} else {
		levelLine += p.s("（已滿級）")
	}
	levelLine += p.f("　研究槽 %d 個", v.Slots)
	var slots []string
	for _, j := range v.Jobs {
		state := "⏳ " + tsv(j.ReadyAt)
		if j.Ready {
			state = p.s("✅ **可以領取**")
		}
		var what string
		switch {
		case j.Kind == "cross" && j.Father != nil && j.Unknown:
			what = fmt.Sprintf("🧬 %s × %s → %s", p.s(j.Mother.CropName), p.s(j.Father.CropName), j.ResultName)
		case j.Kind == "cross" && j.Father != nil:
			what = p.f("🧬 %s × %s → %s（成功率 %s%%）", p.s(j.Mother.CropName), p.s(j.Father.CropName), j.ResultName, fmtPct(j.SuccessPct))
		case j.Kind == "clone":
			what = p.f("🌱 育苗 ×%d 次：%s 第 %d 代（%s）", max(1, j.Batches), p.s(j.Mother.CropName), j.Mother.Generation, j.Mother.Genes.Stars())
		default:
			what = p.f("☢️ 突變研究：%s（成功率 %s%%）", p.s(j.Mother.CropName), fmtPct(j.SuccessPct))
		}
		if j.PollenFrom != "" {
			what += p.f("（🌸 借用 %s 的花粉）", escapeMD(j.PollenFrom))
		}
		slots = append(slots, p.f("#%d　%s　%s\n　%s", j.Slot, bar(int(j.Progress*100), 100, 6), state, what))
	}
	for i := len(v.Jobs); i < v.Slots; i++ {
		slots = append(slots, p.f("#%d　空的", i+1))
	}
	stored, busy := 0, 0
	for _, s := range v.Seeds {
		if s.Busy {
			busy++
		} else {
			stored++
		}
	}
	share := p.f("🎁 今天已分享 %d／%d 顆", v.SentToday, seedlab.Current().ShareSendPerDay)
	if len(v.ReceivedFrom) > 0 {
		share += p.s("　今天收到：") + strings.Join(v.ReceivedFrom, p.s("、"))
	}
	// 研究槽（哪些可以領取、還要多久）放在最後，貼近「領取」按鈕
	mats := "🧰 " + labMaterialLine(v, seedlab.MatResin, seedlab.MatHerb, seedlab.MatCrystal, seedlab.MatAncientCore)
	var short [][2]string // 用完的材料：市集有人賣就提示（2026-12-25）
	for _, code := range []string{seedlab.MatResin, seedlab.MatHerb, seedlab.MatCrystal, seedlab.MatAncientCore} {
		short = append(short, [2]string{code, lookupOr(v.MaterialNames, code, code)})
	}
	if hint := p.marketHint(v.Market, short); hint != "" {
		mats += "\n" + hint
	}
	e.Description = sections(
		levelLine,
		p.f("🌰 種子庫 %d／%d 顆（培育中 %d）　%s", len(v.Seeds), v.Capacity, busy, share),
		mats,
		Section{Title: p.s("研究槽"), Lines: slots},
		p.vaultFull(v),
	)
	e.Footer = p.s("研究在背景計時，完成後回來按「領取」。看不懂術語？按「📖 實驗室說明」。")

	p.button(p.f("領取（%d）", v.ReadyCount), func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("collect_lab", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().CollectLab(ctx, p.playerID)
		}), actOpts{})
		return nil
	}, btn{emoji: "🧺", style: ui.Success, row: 0, disabled: v.ReadyCount == 0})
	p.button(p.s("重新整理"), func(ctx context.Context, it ui.Interaction) error {
		p.goTo(ctx, it, "lab", "")
		return nil
	}, btn{emoji: "🔄", row: 0, fold: 2})
	// 研究槽擴充（2026-11-15）：研究 Lv.3 後才能買，按兩次確認
	if v.NextSlotPrice > 0 {
		label, style := p.f("研究槽擴充（%s 金）", money(v.NextSlotPrice)), ui.Secondary
		if p.confirm == "lab_slot" {
			label, style = p.s("確認擴充研究槽"), ui.Danger
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if p.confirm != "lab_slot" {
				p.confirm = "lab_slot"
				p.refresh(ctx, it, p.f("⚠️ 研究槽擴充到 %d 個需要 %s 金幣，再按一次「確認擴充研究槽」。", v.Slots+1, money(v.NextSlotPrice)),
					nil, p.s("重繪"), time.Time{})
				return nil
			}
			p.act(ctx, it, p.call("buy_lab_slot", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().BuyLabSlot(ctx, p.playerID)
			}), actOpts{})
			return nil
		}, btn{emoji: "🔬", row: 0, style: style, disabled: v.Gold < v.NextSlotPrice, fold: 1})
	}
	p.marketHintButton(v.Market, btn{row: 0, fold: 1})
	p.hourglassSelect(v, 4)
	p.nav(p.f("種子庫（%d）", stored), "lab_seeds", btn{emoji: "🌰", style: ui.Primary, row: 1})
	p.nav(p.s("雜交培育"), "lab_cross", btn{emoji: "🧬", style: ui.Primary, row: 1, disabled: stored < 2 || v.FreeSlots == 0})
	p.navFirstPage(p.s("培育紀錄"), "lab_records", &p.labRecordPage, btn{emoji: "📜", row: 1, fold: 1})
	p.foldHolder = p.s("📂 更多：培育紀錄、圖鑑、借花粉、說明…")
	p.labCodexButtons(1)

	// 2026-11-19 批量鑑定：選了作物後跳出數量對話框，預填這次最多能鑑定的顆數（種子數、種子庫空位、金幣、單次上限取最小）
	var options []option
	room := v.Capacity - len(v.Seeds)
	limits := map[string]int{}
	for _, o := range v.Identify {
		kind := p.s("一般作物：基因 1–2 級")
		if o.Rare {
			kind = p.s("稀有作物：基因 2–3 級")
		}
		most := min(o.Have, room, services.IdentifyMax)
		if o.Fee > 0 {
			most = min(most, v.Gold/o.Fee)
		}
		limits[o.CropCode] = most
		options = append(options, option{p.f("%s（持有 %d，鑑定費 %s 金／顆）", p.s(o.Name), o.Have, money(o.Fee)), o.CropCode,
			p.f("%s｜這次最多 %d 顆", kind, most), cropEmoji(o.CropCode)})
	}
	if room <= 0 { // 種子庫滿了：選單留在原位並寫出原因（原本整個消失，玩家不知道為什麼；2026-12-25）
		if s := p.selectMenu(p.s("🔬 種子庫滿了，空出位置才能鑑定種子"), options, func(context.Context, ui.Interaction, string) error { return nil }, 2, ""); s != nil {
			s.Disabled = true
		}
	} else {
		p.selectMenu(p.s("🔬 鑑定一般種子（背包的種子 → 特殊種子，可以一次鑑定多顆）…"), options, func(ctx context.Context, it ui.Interaction, code string) error {
			most := limits[code]
			if most <= 1 { // 只能鑑定 1 顆（或金幣不足）時直接鑑定，錯誤原因由服務層說明
				p.act(ctx, it, p.call("identify_seed", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().IdentifySeed(ctx, p.playerID, code)
				}), actOpts{noProgress: true})
				return nil
			}
			return it.SendModal(ctx, &ui.Modal{
				Title: p.s("鑑定種子"),
				Inputs: []ui.TextInput{{Label: p.f("鑑定幾顆？（1–%d）", most), Default: strconv.Itoa(most),
					MaxLength: 3, Required: true}},
				OnSubmit: func(ctx context.Context, mit ui.Interaction, values []string) error {
					n, ok := parseDigits(strings.TrimSpace(first(values)))
					if !ok || n < 1 || n > most {
						return mit.SendMessage(ctx, ui.Message{Content: ptr(p.f("請輸入 1–%d 的整數。", most)), Ephemeral: true})
					}
					p.act(ctx, mit, p.call("identify_seed", func(ctx context.Context) (services.ActionResult, error) {
						return p.svc().IdentifySeeds(ctx, p.playerID, code, n)
					}), actOpts{noProgress: true})
					return nil
				},
			})
		}, 2, "")
	}
	p.nav(p.s("實驗室說明"), "lab_help", btn{emoji: "📖", row: 3, fold: 1})
	// 取消研究（2026-12-16 使用者要求）：只有還在計時的研究槽可以取消
	running := slices.ContainsFunc(v.Jobs, func(j services.LabJobView) bool { return !j.Ready })
	p.button(p.s("取消研究"), func(ctx context.Context, it ui.Interaction) error {
		p.lab.cancelSlot = 0
		p.goTo(ctx, it, "lab_cancel", "")
		return nil
	}, btn{emoji: "↩️", row: 3, disabled: !running, fold: 1})
	// 2026-12-18；2026-12-30 起沒有空的研究槽也能進去：裡面可以關閉自己開放的花粉
	p.nav(p.s("借花粉"), "lab_pollen", btn{emoji: "🌸", row: 3, disabled: len(v.Seeds) == 0, fold: 1})
	p.nav(p.s("回農田"), "plots", btn{emoji: "🌱", row: 3, short: p.s("農田")})
	p.navBack(3)
	return e, nil
}

// labJobWhat 研究槽工作的簡短說明（取消研究頁用）。
func (p *Panel) labJobWhat(j services.LabJobView) string {
	switch {
	case j.Kind == "cross" && j.Father != nil && j.PollenFrom != "":
		return p.f("🧬 雜交 %s × %s（借用 %s 的花粉，謝禮與手續費不退）", p.s(j.Mother.CropName), p.s(j.Father.CropName), j.PollenFrom)
	case j.Kind == "cross" && j.Father != nil:
		return p.f("🧬 雜交 %s × %s", p.s(j.Mother.CropName), p.s(j.Father.CropName))
	case j.Kind == "clone":
		return p.f("🌱 育苗 ×%d 次：%s", max(1, j.Batches), p.s(j.Mother.CropName))
	}
	return p.f("☢️ 突變研究：%s", p.s(j.Mother.CropName))
}

// labJobRefundText 取消時退回的東西。
func (p *Panel) labJobRefundText(v services.SeedLabView, j services.LabJobView) string {
	var parts []string
	for _, code := range []string{seedlab.MatResin, seedlab.MatHerb, seedlab.MatCrystal, seedlab.MatAncientCore} {
		if n := j.RefundMats[code]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s%s ×%d", lookupOr(MaterialEmoji, code, ""), p.s(lookupOr(v.MaterialNames, code, code)), n))
		}
	}
	if j.RefundGold > 0 {
		parts = append(parts, p.f("💰 %s 金幣", money(j.RefundGold)))
	}
	if len(parts) == 0 {
		return p.s("（沒有消耗材料）")
	}
	return strings.Join(parts, p.s("、"))
}

// buildLabCancel 取消研究（2026-12-16）：選一個還在計時的研究槽，按兩次確認；種子放回種子庫，材料與金幣全部退回。
func (p *Panel) buildLabCancel(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.SeedLabView)
	e := &ui.Embed{Title: p.s("↩️ ✦ 取消研究 ✦"), Color: Teal}
	var running []services.LabJobView
	for _, j := range v.Jobs {
		if !j.Ready {
			running = append(running, j)
		}
	}
	if !slices.ContainsFunc(running, func(j services.LabJobView) bool { return j.Slot == p.lab.cancelSlot }) {
		p.lab.cancelSlot = 0
	}
	var lines []string
	var opts []option
	for _, j := range running {
		lines = append(lines, p.f("#%d　%s　⏳ %s\n　退回：%s", j.Slot, p.labJobWhat(j), tsv(j.ReadyAt), p.labJobRefundText(v, j)))
		opts = append(opts, option{p.f("研究槽 #%d %s", j.Slot, p.labJobWhat(j)), fmt.Sprint(j.Slot),
			p.f("剩餘 %s", p.dur(true, int(j.ReadyAt.Sub(v.Now).Seconds()))), "↩️"})
	}
	if len(lines) == 0 {
		lines = []string{p.s("目前沒有還在進行的研究（已完成的研究請回實驗室按「領取」）。")}
	}
	e.Description = sections(
		p.s("取消後種子放回種子庫，開始時用掉的材料和金幣**全部退回**，不會得到研究經驗；已完成的研究不能取消，請按「領取」。"),
		Section{Title: p.s("進行中的研究"), Lines: lines},
	)
	if len(opts) > 0 {
		holder := p.s("↩️ 選要取消的研究…")
		if p.lab.cancelSlot > 0 {
			holder = p.f("已選研究槽 #%d（可以改選）", p.lab.cancelSlot)
		}
		p.selectMenu(holder, opts, func(ctx context.Context, it ui.Interaction, value string) error {
			n, ok := parseDigits(value)
			if !ok {
				return nil
			}
			p.lab.cancelSlot = n
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}, 0, "")
	}
	if slot := p.lab.cancelSlot; slot > 0 {
		p.button(p.f("確定取消研究槽 #%d", slot), func(ctx context.Context, it ui.Interaction) error {
			p.lab.cancelSlot = 0
			p.act(ctx, it, p.call("cancel_lab_job", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().CancelLabJob(ctx, p.playerID, slot)
			}), actOpts{page: "lab"})
			return nil
		}, btn{emoji: "⚠️", style: ui.Danger, row: 1})
	}
	p.labNav(2)
	p.navBack(2)
	return e, nil
}

// buildLabHelp 實驗室說明：術語、基因效果、遺傳機率與特殊種子的取得方式集中在這裡，其他頁面只留操作需要的一句話。
func (p *Panel) buildLabHelp(_ context.Context, _ any) (*ui.Embed, error) {
	c := seedlab.Current()
	two, three := seedlab.CloneChanceBP(false)
	e := &ui.Embed{Title: p.s("📖 ✦ 實驗室說明 ✦"), Color: Teal, Description: runes(sections(
		labIntro(),
		Section{Title: p.s("名詞"), Lines: []string{
			p.s("♀ **母本**：培育時保留的那顆種子，完成後放回種子庫"),
			p.s("♂ **父本**：培育時會被用掉的那顆種子"),
			p.s("🧬 **雜交**：兩種不同作物配對，成功會得到全新的雜交作物"),
			p.s("🔧 **改良**：同一種作物配對，一定成功，用來提升基因"),
			p.s("🔢 **世代**：培育出的新種子 = 兩顆種子中較大的世代 + 1"),
			p.s("☢️ **突變**：讓種子帶上夜光、豐收等特性，之後培育會一直傳下去"),
		}},
		Section{Title: p.s("實驗室限定突變（只能從突變研究取得）"), Lines: labMutationEffects()},
		Section{Title: p.s("基因效果（1 級沒有加成）"), Lines: strings.Split(strings.ReplaceAll(geneEffects(), "　", "\n"), "\n")},
		Section{Title: p.s("培育時基因怎麼決定"), Lines: []string{
			p.f("每個基因有 %s%% 機率直接拿兩顆中**較高**的那個，其餘母本、父本各一半機率", bpPct(c.DominantBP)),
			p.f("之後再有 %s%% 機率升 1 級、%s%% 機率降 1 級", bpPct(c.GeneUpBP), bpPct(c.GeneDownBP)),
		}},
		Section{Title: p.s("育苗"), Lines: []string{
			p.f("付金幣複製同基因、同世代的種子，每次 1–3 顆（2 顆以上 %s%%、3 顆以上 %s%%；加藥草、農業學院的植物育種家更高，機率最高 100%%；群組小鎮的種子實驗室運轉中時還會再提高，並有機率得到 4 顆）", bpPct(two), bpPct(three)),
			p.f("原本的種子有突變時，得到的每顆種子有 %s%% 機率帶同樣的突變", bpPct(c.CloneMutationBP)),
		}},
		Section{Title: p.s("特殊種子怎麼來"), Lines: p.labSeedSources()},
	), 4000)}
	p.labNav(0)
	p.navBack(0)
	return e, nil
}

func fmtPct(pct float64) string { return strconv.FormatFloat(pct, 'f', -1, 64) }

// hourglassSelect 有加速沙漏、而且有還在計時的研究槽時，顯示「使用加速沙漏」選單（2026-11-15）。
func (p *Panel) hourglassSelect(v services.SeedLabView, row int) {
	have := v.Materials[balance.ItemHourglass]
	if have == 0 {
		return
	}
	cfg := hourglass.Current()
	var options []option
	for _, j := range v.Jobs {
		left := j.ReadyAt.Sub(v.Now)
		if j.Ready || !hourglass.Usable(left) {
			continue
		}
		what := p.s("☢️ 突變研究")
		switch j.Kind {
		case "cross":
			what = p.s("🧬 雜交")
		case "clone":
			what = p.s("🌱 育苗")
		}
		options = append(options, option{p.f("研究槽 #%d %s %s", j.Slot, what, p.s(j.Mother.CropName)), fmt.Sprintf("lab:%d", j.Slot),
			p.f("剩餘 %s → %s", p.dur(true, int(left.Seconds())), p.dur(true, int(hourglass.Cut(left).Seconds()))), "⏳"})
	}
	p.selectMenu(p.f("⏳ 使用加速沙漏（持有 %d，剩餘時間 -%d%%）…", have, cfg.CutPct), options,
		func(ctx context.Context, it ui.Interaction, key string) error {
			p.act(ctx, it, p.call("use_hourglass", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().UseHourglass(ctx, p.playerID, key)
			}), actOpts{noProgress: true})
			return nil
		}, row, "")
}

// ---------- 種子庫 ----------

type labSeedsData struct {
	lab     services.SeedLabView
	targets []services.LabShareTargetView
}

func (p *Panel) loadLabSeeds(ctx context.Context) (any, error) {
	v, err := p.svc().SeedLab(ctx, p.playerID)
	if err != nil {
		return nil, err
	}
	d := labSeedsData{lab: v}
	if p.groupID != nil {
		if s := findSeed(v, p.lab.seed); s != nil && !s.Busy {
			if d.targets, err = p.svc().LabShareTargets(ctx, *p.groupID, p.playerID); err != nil {
				return nil, err
			}
		}
	}
	return d, nil
}

func (p *Panel) buildLabSeeds(ctx context.Context, data any) (*ui.Embed, error) {
	d := data.(labSeedsData)
	v := d.lab
	if !v.Built && len(v.Seeds) == 0 {
		return p.buildLab(ctx, v)
	}
	cfg := seedlab.Current()
	e := &ui.Embed{Title: p.s("🌰 ✦ 種子庫 ✦"), Color: Teal}
	// 同作物排在一起，可依作物篩選（2026-11-17）；篩選的作物已經沒有種子時回到全部
	seeds := filterSeeds(sortSeedsByCrop(v.Seeds), p.lab.filter)
	if len(seeds) == 0 {
		p.lab.filter, seeds = "", sortSeedsByCrop(v.Seeds)
	}
	// 種子超過 25 顆時分頁：清單與選單都只顯示這一頁。翻頁放在種子選單裡（2026-12-03 使用者要求；每頁 23 顆，
	// 第一項「上一頁」、最後一項「下一頁」，不用另外佔一列按鈕）
	// 有兩種以上作物時，種子選單第一項留給「🔎 換其他作物」（選了種子後篩選選單讓給「種下」，2026-12-18 玩家反映
	// 選過種子就不知道怎麼改選別的作物），所以每頁少放一顆，頁數不會因為有沒有選種子而改變
	codes, _, _ := seedCrops(v.Seeds)
	refilter := len(codes) > 1
	size := ui.MaxOptions
	if refilter {
		size--
	}
	if len(seeds) > size {
		size -= 2
	}
	pageSeeds, page, pages := pageSlice(seeds, p.lab.seedPage, size)
	p.lab.seedPage = page
	var lines []string
	for _, s := range pageSeeds {
		if s.PlanterKept { // 鎖定不給自動播種機-改種（2026-12-19）
			lines = append(lines, seedLine(s)+" 🔒")
			continue
		}
		lines = append(lines, seedLine(s))
	}
	sel := findSeed(v, p.lab.seed)
	if sel != nil && sel.Busy {
		sel = nil
	}
	listTitle := p.f("特殊種子 %d／%d", len(v.Seeds), v.Capacity)
	if name := cropFilterName(v.Seeds, p.lab.filter); name != "" {
		listTitle += p.f("｜只看 %s %d 顆", name, len(seeds))
	}
	if pages > 1 {
		listTitle += p.f("（第 %d/%d 頁）", page+1, pages)
	}
	parts := []any{Section{Title: listTitle, Lines: lines}}
	if len(lines) == 0 {
		parts = []any{p.s("種子庫是空的。到實驗室把背包裡的一般種子拿去鑑定吧！")}
	}
	if sel != nil {
		detail := []string{fmt.Sprintf("%s %s", cropEmoji(sel.CropCode), sel.Label()), sel.Genes.Text()}
		if eff := labMutationEffect(sel.Mutation); eff != "" {
			detail = append(detail, p.f("✨ %s：%s", sel.MutationName, eff))
		} else if sel.Mutation == "variant" { // 2026-11-26：珍稀變種不再一定出現
			detail = append(detail, p.f("✨ 珍稀變種：每次種下有 %s%% 機率長出變種", bpPct(seedlab.ExpressBP("variant"))))
		}
		if c := p.seedCredit(*sel, v.FarmID); c != "" { // 2026-12-18：培育者、育苗者、受贈
			detail = append(detail, c)
		}
		switch {
		case sel.MarketLocked:
			detail = append(detail, "🏪 "+p.s(services.MarketLockedReason))
		case sel.NoClone:
			detail = append(detail, "🎁 "+p.s(services.NoCloneReason))
		}
		if sel.PollenOpen {
			detail = append(detail, p.f("🌸 開放借花粉中：謝禮 %s 金（今天被借 %d／%d）", money(sel.PollenFee), sel.PollenToday,
				market.Current().PollenPerSeedDay), p.s("🔒 已鎖定：不會被種下、當父本或丟棄，關閉借花粉後解除。"))
		}
		if sel.PlanterKept {
			detail = append(detail, p.s("🔒 已鎖定：自動播種機-改不會種下這顆種子。"))
		}
		if sel.Hybrid {
			detail = append(detail, p.s("🌟 雜交作物：商店買不到，只能自己培育或由朋友分享。"))
			if trait := seedlab.Traits[sel.CropCode]; trait != "" { // 特殊作物的效果（2026-12-09）
				detail = append(detail, p.s(trait))
			}
		}
		switch {
		case sel.OffSeason != "":
			detail = append(detail, "⚠️ "+sel.OffSeason+p.s("。可以先留在種子庫、拿去雜交或分享給朋友。"))
		case len(v.EmptyPlots) == 0:
			detail = append(detail, p.s("⚠️ 農田目前沒有空地：收成後空出來的土地就能種下這顆種子。"))
		}
		if v.Built {
			cloneLine := p.f("🌱 育苗：%s 金、約 %s，得到 1–%d 顆同基因的種子", money(sel.CloneFee), p.dur(true, cloneSeconds(v, *sel, 1)), v.Breed.MaxCopies())
			if seedlab.CloneFixed(sel.CropCode) {
				cloneLine = p.f("🌱 育苗：%s 金、約 %s，固定得到 1 顆同基因的種子", money(sel.CloneFee), p.dur(true, cloneSeconds(v, *sel, 1)))
			}
			detail = append(detail, cloneLine)
			detail = append(detail, p.f("☢️ 突變研究：成功率 %s%%（加古木核心 %s%%），💎水晶 ×%d、約 %s",
				bpPct(v.Breed.Mutate(seedlab.MutateChanceBP(sel.Genes.Mutation, false))),
				bpPct(v.Breed.Mutate(seedlab.MutateChanceBP(sel.Genes.Mutation, true))),
				cfg.MutateCrystal, p.dur(true, int(v.Breed.Time(seedlab.MutateDuration()).Seconds()))))
		}
		parts = append(parts, Section{Title: p.s("選取的種子"), Lines: detail})
	}
	e.Description = runes(sections(parts...), 3700)
	if full := p.vaultFull(v); full != "" { // 貼近按鈕
		e.Description += "\n\n" + full
	}
	e.Footer = p.f("收成特殊種子有 %s%% 機率取回 1 顆。每天最多分享 %d 顆給朋友。",
		bpPct(v.Breed.Inherit(cfg.InheritBP)), cfg.ShareSendPerDay)

	var options []option
	for _, s := range pageSeeds {
		if s.Busy {
			continue
		}
		options = append(options, option{seedOptionLabel(s), fmt.Sprint(s.ID), seedOptionDesc(s), cropEmoji(s.CropCode)})
	}
	options = pageNavOptions(options, page, pages)
	if sel != nil && refilter {
		options = append([]option{{p.s("換其他作物的種子"), labRefilter, p.s("取消選取，回到作物篩選"), "🔎"}}, options...)
	}
	selected := ""
	if sel != nil {
		selected = fmt.Sprint(sel.ID)
	}
	placeholder := p.s("🌰 選擇種子…")
	if pages > 1 {
		placeholder = p.f("🌰 選擇種子（第 %d/%d 頁）…", page+1, pages)
	}
	p.selectMenu(placeholder, options, func(ctx context.Context, it ui.Interaction, value string) error {
		switch {
		case value == labRefilter:
			p.lab.seed = 0
		case !turnPage(value, &p.lab.seedPage, pages):
			id, _ := strconv.ParseInt(value, 10, 64)
			p.lab.seed = id
		}
		p.goTo(ctx, it, "lab_seeds", "")
		return nil
	}, 0, selected)
	if sel == nil {
		// 作物篩選（2026-11-17）：選了種子之後這一列給「種下」選單，按「取消選取」回來改篩選
		p.cropFilterMenu("", v.Seeds, &p.lab.filter, &p.lab.filterPage, &p.lab.seedPage, p.s("種子庫顯示所有種子"), 1, p.goToFn("lab_seeds"))
	}
	if sel != nil {
		p.button(p.s("取消選取／篩選"), func(ctx context.Context, it ui.Interaction) error {
			p.lab.seed = 0
			p.goTo(ctx, it, "lab_seeds", "")
			return nil
		}, btn{emoji: "🔎", row: 4, fold: 2, short: p.s("取消選取")})
		p.foldHolder = p.s("📂 更多：借花粉、播種機、丟棄、擴充種子庫…") // 窄螢幕（layout.go）
	}
	if sel != nil {
		seedID := sel.ID
		var plots []option
		for _, n := range v.EmptyPlots {
			plots = append(plots, option{p.f("種到第 %d 格", n), fmt.Sprint(n), p.s(sel.CropName), "🌱"})
		}
		// 不能種的時候留一個停用的選單說明原因（以前沒有空地時選單會整個消失，玩家以為不能種）
		blocked := ""
		switch {
		case sel.PollenOpen: // 2026-12-19：開放借花粉的種子鎖定，不會被種掉
			blocked = p.s("🌸 開放借花粉中，已鎖定不能種下（先關閉借花粉）")
		case sel.OffSeason != "":
			blocked = p.s("🌱 現在不是") + p.s(sel.CropName) + p.s("的季節，不能種下")
		case len(plots) == 0:
			blocked = p.s("🌱 農田沒有空地，收成後才能種下這顆種子")
		}
		if blocked != "" {
			if s := p.selectMenu(blocked, []option{{p.s("目前不能種下"), "none", "", "🌱"}},
				func(context.Context, ui.Interaction, string) error { return nil }, 1, ""); s != nil {
				s.Disabled = true
			}
			plots = nil
		}
		p.selectMenu(p.f("🌱 種下這顆種子（空地 %d 格）…", len(v.EmptyPlots)), plots, func(ctx context.Context, it ui.Interaction, value string) error {
			n, _ := strconv.Atoi(value)
			p.lab.seed = 0
			p.act(ctx, it, p.call("plant_lab_seed", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().PlantLabSeed(ctx, p.playerID, seedID, n)
			}), actOpts{})
			return nil
		}, 1, "")
		if p.groupID != nil && !sel.MarketLocked { // 市集買的雜交種子不能分享
			groupID := *p.groupID
			var targets []option
			for _, tg := range d.targets {
				o := option{p.f("分享給 %s", tg.FarmName), fmt.Sprint(tg.PlayerID), "👤 " + tg.PlayerName, "🎁"}
				if tg.Full { // 2026-11-19：今天收滿了先標出來，不用選了才知道送不出去
					o.desc, o.emoji = p.f("%s｜今天已收滿 %d 位玩家的分享", "👤 "+tg.PlayerName, cfg.ShareReceiveSenders), "🚫"
				}
				targets = append(targets, o)
			}
			left := max(0, cfg.ShareSendPerDay-v.SentToday)
			if left > 0 {
				// 超過 25 人時在選單內翻頁（第一項上一頁、最後一項下一頁）
				shown, page, pages := pagedOptions(targets, p.lab.sharePage)
				p.lab.sharePage = page
				placeholder := p.f("🎁 分享給同伺服器的玩家（今天還能送 %d 顆）…", left)
				if pages > 1 {
					placeholder = p.f("🎁 分享給同伺服器的玩家（今天還能送 %d 顆，第 %d/%d 頁）…", left, page+1, pages)
				}
				p.selectMenu(placeholder, shown,
					func(ctx context.Context, it ui.Interaction, value string) error {
						if turnPage(value, &p.lab.sharePage, pages) {
							p.goTo(ctx, it, "lab_seeds", "")
							return nil
						}
						target, _ := strconv.ParseInt(value, 10, 64)
						p.lab.seed = 0
						p.act(ctx, it, p.call("share_lab_seed", func(ctx context.Context) (services.ActionResult, error) {
							return p.svc().ShareLabSeed(ctx, groupID, p.playerID, seedID, target)
						}), actOpts{noProgress: true})
						return nil
					}, 2, "")
			}
		}
		free := v.Built && v.FreeSlots > 0
		crystals := v.Materials[seedlab.MatCrystal] >= cfg.MutateCrystal
		// 突變研究要按兩次確認（2026-12-10 使用者要求：選好種子後誤按就直接開始）
		mutateButton := func(label, confirmLabel, emoji string, core bool, style ui.Style, disabled bool, fold int, short string) {
			key := fmt.Sprintf("mutate:%d:%v", seedID, core)
			if p.confirm == key {
				label, style, short = confirmLabel, ui.Danger, ""
			}
			p.button(label, func(ctx context.Context, it ui.Interaction) error {
				if p.confirm != key {
					p.confirm = key
					p.refresh(ctx, it, p.labMutateNotice(v, sel, core, confirmLabel), nil, p.s("重繪"), time.Time{})
					return nil
				}
				p.lab.seed = 0
				p.act(ctx, it, p.call("start_mutation", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().StartMutation(ctx, p.playerID, seedID, core)
				}), actOpts{page: "lab", noProgress: true})
				return nil
			}, btn{emoji: emoji, style: style, row: 3, disabled: disabled, fold: fold, short: short})
		}
		mutateButton(p.s("突變研究"), p.s("確認突變研究"), "☢️", false, ui.Primary, !free || !crystals || sel.NoClone, 0, p.s("突變"))
		mutateButton(p.s("突變研究＋古木核心"), p.s("確認突變＋古木核心"), "🌳", true, ui.Secondary,
			!free || !crystals || v.Materials[seedlab.MatAncientCore] == 0 || sel.NoClone, 1, "")
		p.button(p.s("育苗"), func(ctx context.Context, it ui.Interaction) error {
			p.lab.cloneSeed, p.lab.cloneBatches, p.lab.cloneHerb, p.lab.cloneBatchPage = seedID, 1, false, 0
			p.goTo(ctx, it, "lab_clone", "")
			return nil
		}, btn{emoji: "🌱", style: ui.Success, row: 3, disabled: !free || sel.NoClone})
		// 借花粉（2026-12-18）：開放時輸入謝禮，關閉時直接關
		if sel.PollenOpen {
			p.button(p.s("關閉借花粉"), func(ctx context.Context, it ui.Interaction) error {
				p.act(ctx, it, p.call("set_pollen", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().SetPollen(ctx, p.playerID, seedID, false, 0)
				}), actOpts{noProgress: true})
				return nil
			}, btn{emoji: "🌸", row: 3, fold: 1})
		} else {
			mcfg := market.Current()
			maxFee := mcfg.PollenMaxFee(sel.SellPrice)
			p.button(p.s("開放借花粉"), func(ctx context.Context, it ui.Interaction) error {
				return it.SendModal(ctx, &ui.Modal{
					Title: cut(p.s("開放借花粉"), 45),
					Inputs: []ui.TextInput{{Label: cut(p.f("謝禮（0–%s 金，借的人付給你）", money(maxFee)), 45), Default: "0",
						MaxLength: 9, Required: true}},
					OnSubmit: func(ctx context.Context, mit ui.Interaction, values []string) error {
						fee, ok := parseDigits(strings.ReplaceAll(strings.TrimSpace(first(values)), ",", ""))
						if !ok || fee > maxFee {
							return mit.SendMessage(ctx, ui.Message{Content: ptr(p.f("請輸入 0–%s 的謝禮。", money(maxFee))), Ephemeral: true})
						}
						p.act(ctx, mit, p.call("set_pollen", func(ctx context.Context) (services.ActionResult, error) {
							return p.svc().SetPollen(ctx, p.playerID, seedID, true, fee)
						}), actOpts{noProgress: true})
						return nil
					},
				})
			}, btn{emoji: "🌸", row: 3, disabled: !mcfg.Enabled || sel.NoClone, fold: 1})
		}
		// 自動播種機-改（2026-12-19）：鎖定這顆種子不被自動種下，留著育苗、雜交
		if v.PlanterPlus {
			label, emoji := p.s("播種機不種這顆"), "🔒"
			if sel.PlanterKept {
				label, emoji = p.s("讓播種機種這顆"), "🔓"
			}
			p.button(label, func(ctx context.Context, it ui.Interaction) error {
				p.act(ctx, it, p.call("set_planter_seed_lock", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().SetAutoPlanterSeedLock(ctx, p.playerID, []int64{seedID}, !sel.PlanterKept)
				}), actOpts{noProgress: true})
				return nil
			}, btn{emoji: emoji, row: 3, fold: 1})
		}
	}
	// 丟棄不要的種子（2026-11-20）：沒選種子時放在空著的第 3 列；選了種子時放在最後一列，並預先勾選這顆
	if stored := len(v.Seeds) - countBusy(v.Seeds); stored > 0 {
		var pre []int64
		row := 2
		if sel != nil {
			pre, row = []int64{sel.ID}, 4
		}
		p.button(p.s("丟棄種子"), func(ctx context.Context, it ui.Interaction) error {
			p.lab.discard, p.lab.discardCrop, p.lab.discardPage, p.lab.discardFilterPage = pre, p.lab.filter, 0, 0
			p.lab.seed = 0
			p.goTo(ctx, it, "lab_discard", "")
			return nil
		}, btn{emoji: "🗑️", row: row, fold: 1})
	}
	if sel == nil && len(pollenSeeds(v)) > 0 {
		p.myPollenNav(v, 2)
	}
	p.labNav(4)
	p.nav(p.s("回農田"), "plots", btn{emoji: "🌱", row: 4, fold: 2, short: p.s("農田")})
	// 種子庫擴充（2026-11-15）：按兩次確認
	if v.Built && v.NextLibraryPrice > 0 {
		step := seedlab.Current().LibraryStep
		label, style := p.f("種子庫 +%d 格（%s 金）", step, money(v.NextLibraryPrice)), ui.Secondary
		if p.confirm == "seed_library" {
			label, style = p.s("確認擴充種子庫"), ui.Danger
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if p.confirm != "seed_library" {
				p.confirm = "seed_library"
				p.refresh(ctx, it, p.f("⚠️ 種子庫擴充到 %d 格需要 %s 金幣，再按一次「確認擴充種子庫」。", v.Capacity+step, money(v.NextLibraryPrice)),
					nil, p.s("重繪"), time.Time{})
				return nil
			}
			p.act(ctx, it, p.call("expand_seed_library", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().ExpandSeedLibrary(ctx, p.playerID)
			}), actOpts{})
			return nil
		}, btn{emoji: "🌰", row: 4, style: style, disabled: v.Gold < v.NextLibraryPrice, fold: 1})
	}
	return e, nil
}

// labMutateNotice 突變研究按第一次時的確認說明（2026-12-10）。
func (p *Panel) labMutateNotice(v services.SeedLabView, sel *services.LabSeedView, core bool, confirmLabel string) string {
	cfg := seedlab.Current()
	cost := p.f("💎水晶 ×%d", cfg.MutateCrystal)
	if core {
		cost += p.s("、古木核心 ×1")
	}
	msg := p.f("⚠️ 要讓%s種子做突變研究嗎？成功率 %s%%，消耗 %s，約 %s。", p.s(sel.CropName),
		bpPct(v.Breed.Mutate(seedlab.MutateChanceBP(sel.Genes.Mutation, core))), cost,
		p.dur(true, int(v.Breed.Time(seedlab.MutateDuration()).Seconds())))
	if sel.Mutation != "" && sel.Mutation != "none" {
		msg += "\n" + p.f("成功時目前的「%s」會換成另一種突變（不會相同）；失敗時保持原樣。", sel.MutationName)
	} else {
		msg += "\n" + p.s("成功時種子帶上一種突變；失敗時保持原樣。")
	}
	return msg + "\n" + p.f("確定的話再按一次「%s」。", confirmLabel)
}

// ---------- 育苗（2026-11-15） ----------

func (p *Panel) buildLabClone(ctx context.Context, data any) (*ui.Embed, error) {
	v := data.(services.SeedLabView)
	st := &p.lab
	sel := findSeed(v, st.cloneSeed)
	if !v.Built || sel == nil || sel.Busy {
		st.cloneSeed = 0
		return p.buildLabSeeds(ctx, labSeedsData{lab: v})
	}
	cfg := seedlab.Current()
	batches := max(1, min(st.cloneBatches, cfg.CloneMaxBatches))
	st.cloneBatches = batches
	herbNeed := cfg.CloneHerb * batches
	// 七彩星花育苗每次固定 1 顆（2026-12-09），藥草沒有效果
	fixed := seedlab.CloneFixed(sel.CropCode)
	if st.cloneHerb && (fixed || v.Materials[seedlab.MatHerb] < herbNeed) {
		st.cloneHerb = false
	}
	// 得到的顆數範圍（一般 1–3 顆；固定的作物每次 1 顆）
	most := v.Breed.MaxCopies() // 小鎮的種子實驗室運轉中時最多 4 顆（2026-12-19）
	yield := func(n int) string {
		if fixed {
			return fmt.Sprint(n)
		}
		return fmt.Sprintf("%d–%d", n, n*most)
	}
	fee := sel.CloneFee
	total := fee * batches
	two, three := v.Breed.Clone(seedlab.CloneChanceBP(false))
	htwo, hthree := v.Breed.Clone(seedlab.CloneChanceBP(true))
	room := v.Capacity - len(v.Seeds) // 每次至少 1 顆要放得下（還沒領取的育苗在服務端另外算）
	e := &ui.Embed{Title: p.s("🌱 ✦ 育苗 ✦"), Color: Teal}
	chance := func(two, three int) string {
		o := seedlab.CloneOdds(two, three, v.Breed.Four())
		if most == 4 {
			return p.f("1 顆 %s%%、2 顆 %s%%、3 顆 %s%%、4 顆 %s%%", bpPct(o[0]), bpPct(o[1]), bpPct(o[2]), bpPct(o[3]))
		}
		return p.f("1 顆 %s%%、2 顆 %s%%、3 顆 %s%%", bpPct(o[0]), bpPct(o[1]), bpPct(o[2]))
	}
	results := []string{p.f("💰 每次 %s 金幣、約 %s", money(fee), p.dur(true, cloneSeconds(v, *sel, 1))),
		p.f("🌿 不加藥草：%s", chance(two, three)), p.f("🌿 加藥草（每次 ×%d）：%s", cfg.CloneHerb, chance(htwo, hthree))}
	if fixed {
		results = []string{results[0], p.f("🌈 %s育苗每次固定 **1** 顆（不會多得種子，不需要藥草）", p.s(sel.CropName))}
	} else if v.TownLab > 0 { // 小鎮種子實驗室的加成已經算進上面的機率（2026-12-19）
		results = append(results, p.f("🏘️ 群組小鎮的種子實驗室 Lv.%d 加成中（已算進上面的機率與時間）", v.TownLab))
	}
	if sel.MutationName != "" { // 2026-12-12 起育苗有機會複製突變
		results = append(results, p.f("✨ 每顆有 %s%% 機率複製到「%s」", bpPct(v.Breed.Mutate(cfg.CloneMutationBP)), p.s(sel.MutationName)))
	}
	plan := []string{
		p.f("排程 **%d** 次：%s 金幣%s，約 %s 後一起領取", batches, money(total),
			map[bool]string{true: p.f("＋🌿藥草 ×%d", herbNeed), false: ""}[st.cloneHerb],
			p.dur(true, cloneSeconds(v, *sel, batches))),
	}
	if fixed {
		plan = append(plan, p.f("預計得到 **%d** 顆", batches))
	} else {
		plan = append(plan, p.f("預計得到 **%d–%d** 顆（%s）", batches, batches*most, map[bool]string{true: p.s("加藥草"), false: p.s("不加藥草")}[st.cloneHerb]))
	}
	if v.Gold < total {
		plan = append(plan, p.f("❌ 金幣不足（目前 %s）", money(v.Gold)))
	}
	if room < batches {
		plan = append(plan, p.f("❌ 種子庫空位不夠：排程 %d 次至少要 %d 個空位（目前 %d）", batches, batches, max(0, room)))
	}
	e.Description = sections(
		Section{Title: p.s("要育苗的種子"), Lines: []string{seedLine(*sel), sel.Genes.Text()}},
		Section{Title: p.s("每次的結果"), Lines: results},
		Section{Title: p.s("這次排程"), Lines: plan},
		"🧰 "+labMaterialLine(v, seedlab.MatHerb)+p.f("　💰 金幣 %s", money(v.Gold)),
	)
	e.Footer = p.f("育苗的種子基因、世代和原本的一樣；原本有突變時每顆有 %s%% 機率複製到。完成前原本的種子不能種或雜交，完成後放回種子庫。", bpPct(v.Breed.Mutate(cfg.CloneMutationBP)))

	var counts []option
	for n := 1; n <= cfg.CloneMaxBatches; n++ {
		counts = append(counts, option{p.f("排程 %d 次", n), fmt.Sprint(n),
			p.f("%s 金幣、約 %s、得到 %s 顆", money(fee*n), p.dur(true, cloneSeconds(v, *sel, n)), yield(n)), "🗓️"})
	}
	// 上限超過 25 次（2026-12-09 預設 30 次）時選單內翻頁：第一項「上一頁」、最後一項「下一頁」
	counts, cpg, cpages := pagedOptions(counts, st.cloneBatchPage)
	st.cloneBatchPage = cpg
	holder := p.s("🗓️ 選擇育苗次數…")
	if cpages > 1 {
		holder = p.f("🗓️ 選擇育苗次數（第 %d/%d 頁）…", cpg+1, cpages)
	}
	p.selectMenu(holder, counts, func(ctx context.Context, it ui.Interaction, value string) error {
		if !turnPage(value, &st.cloneBatchPage, cpages) {
			st.cloneBatches, _ = strconv.Atoi(value)
		}
		p.goTo(ctx, it, "lab_clone", "")
		return nil
	}, 0, fmt.Sprint(batches))
	herbLabel, herbStyle := p.f("加藥草（需要 %d，持有 %d）", herbNeed, v.Materials[seedlab.MatHerb]), ui.Secondary
	if st.cloneHerb {
		herbLabel, herbStyle = "✓ "+herbLabel, ui.Success
	}
	p.button(herbLabel, func(ctx context.Context, it ui.Interaction) error {
		st.cloneHerb = !st.cloneHerb
		p.goTo(ctx, it, "lab_clone", "")
		return nil
	}, btn{emoji: "🌿", style: herbStyle, row: 1, disabled: fixed || (!st.cloneHerb && v.Materials[seedlab.MatHerb] < herbNeed)})
	seedID, herb := sel.ID, st.cloneHerb
	p.button(p.f("開始育苗（%s 金）", money(total)), func(ctx context.Context, it ui.Interaction) error {
		st.cloneSeed, st.seed = 0, 0
		p.act(ctx, it, p.call("start_clone", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().StartClone(ctx, p.playerID, seedID, batches, herb)
		}), actOpts{page: "lab", noProgress: true})
		return nil
	}, btn{emoji: "🌱", style: ui.Success, row: 1, disabled: v.FreeSlots == 0 || v.Gold < total || room < batches})
	p.nav(p.s("回種子庫"), "lab_seeds", btn{emoji: "🌰", row: 2})
	p.labNav(2)
	return e, nil
}

// cloneSeconds 這顆種子排程 batches 次育苗的總秒數（每次的時間依作物生長時間，2026-12-09；
// 植物育種家的快速育種和服務端一樣算在總時間上，2026-12-18）。
func cloneSeconds(v services.SeedLabView, s services.LabSeedView, batches int) int {
	return int(v.Breed.Time(time.Duration(s.CloneMinutes*max(1, batches)) * time.Minute).Seconds())
}

// ---------- 雜交培育 ----------

func (p *Panel) buildLabCross(ctx context.Context, data any) (*ui.Embed, error) {
	v := data.(services.SeedLabView)
	if !v.Built {
		return p.buildLab(ctx, v)
	}
	st := &p.lab
	mother := findSeed(v, st.mother)
	if mother != nil && mother.Busy {
		mother, st.mother = nil, 0
	}
	father := findSeed(v, st.father)
	// 配方隱藏（2026-11-14）：任兩顆種子都能試驗配對，不再只列出相容的種子。
	// 2026-12-09 父本選單一開始就顯示（不用等選好母本，介面才不會跳動），可以先選父本；母本改選成同一顆時清掉父本
	if father == nil || father.Busy || father.PollenOpen || (mother != nil && father.ID == mother.ID) {
		father, st.father = nil, 0
	}
	if st.resin && v.Materials[seedlab.MatResin] == 0 {
		st.resin = false
	}
	if st.herb && v.Materials[seedlab.MatHerb] == 0 {
		st.herb = false
	}
	if st.catalyst != "" && v.Materials[seedlab.MatCrystal] == 0 {
		st.catalyst = ""
	}
	name := func(code string) string { return lookupOr(v.CropNames, code, code) }
	e := &ui.Embed{Title: p.s("🧬 ✦ 雜交培育 ✦"), Color: Teal}
	var preview []string
	if mother != nil {
		preview = append(preview, p.s("♀ 母本：")+seedLine(*mother))
	}
	if father != nil {
		preview = append(preview, p.s("♂ 父本：")+seedLine(*father))
	}
	if mother != nil && father != nil {
		plan := seedlab.CrossPlan{Mother: mother.CropCode, Father: father.CropCode, Resin: st.resin, Herb: st.herb, Catalyst: st.catalyst}
		code, bp, _ := plan.Result()
		duration := v.Breed.Time(plan.Duration())
		switch {
		case mother.CropCode == father.CropCode:
			preview = append(preview, p.f("➡️ 改良基因（同品種）：**%s**　成功率 100%%　約 %s", name(code),
				p.dur(true, int(duration.Seconds()))))
		case services.CrossKnown(mother.CropCode, father.CropCode, v.KnownHybrids):
			preview = append(preview, p.f("➡️ 雜交：**%s**　成功率 %s%%　約 %s", name(code), fmtPct(float64(v.Breed.Cross(bp))/100),
				p.dur(true, int(duration.Seconds()))),
				p.f("失敗時得到%s種子，材料退回。", p.s(mother.CropName)))
		default:
			preview = append(preview, p.s("➡️ 試驗雜交：**❔ 結果未知**（成功率、時間培育後才知道）"),
				p.f("不能雜交或失敗時得到%s種子，材料退回。", p.s(mother.CropName)))
		}
	} else {
		preview = append(preview, p.s("選好母本與父本（先選哪個都可以）。不同品種的組合要自己試驗，成功雜交出新作物就會記進配方表。"))
	}
	var mats []string
	if st.resin {
		mats = append(mats, p.f("🍯 樹脂（成功率 +%s%%）", bpPct(seedlab.Current().ResinSuccessBP)))
	}
	if st.herb {
		mats = append(mats, p.f("🌿 藥草（時間 -%d%%）", seedlab.Current().HerbTimePct))
	}
	if st.catalyst != "" {
		mats = append(mats, p.f("💎 水晶催化%s基因（升級機率 +%s%%）", seedlab.GeneNames[st.catalyst], bpPct(seedlab.Current().CatalystUpBP)))
	}
	if len(mats) == 0 {
		mats = []string{p.s("沒有使用（材料都是選用的）")}
	}
	// 配方表只列出已發現的配方（取得過該雜交作物的種子），其餘只顯示數量
	var table []string
	hybrids := seedlab.CurrentHybrids()
	for _, h := range hybrids {
		if v.KnownHybrids[h.Code] {
			table = append(table, p.f("%s × %s → **%s**（%s%%、%s）", name(h.A), name(h.B), name(h.Code), bpPct(h.SuccessBP),
				p.dur(true, h.Minutes*60)))
		}
	}
	found := len(table)
	if hidden := len(hybrids) - found; hidden > 0 {
		table = append(table, p.f("❔ 還有 **%d** 種配方沒有發現：把兩種**不同的作物**配對試試看，有些配方要用**雜交作物**當親本！", hidden))
	}
	tableTitle := p.f("雜交配方（已發現 %d/%d）", found, len(hybrids))
	e.Description = runes(sections(
		Section{Title: p.s("這次培育"), Lines: preview},
		Section{Title: p.s("培育材料"), Lines: mats},
		"🧰 "+labMaterialLine(v, seedlab.MatResin, seedlab.MatHerb, seedlab.MatCrystal),
		Section{Title: tableTitle, Lines: table},
	), 4000)
	e.Footer = p.f("♂ 父本會被用掉，♀ 母本保留。研究槽空 %d 個。基因怎麼遺傳見「📖 實驗室說明」。", v.FreeSlots)

	var mothers []services.LabSeedView
	for _, s := range v.Seeds {
		if !s.Busy && !s.NoClone { // 市集買的、別人送的雜交種子不能雜交（2026-12-18）
			mothers = append(mothers, s)
		}
	}
	selected := ""
	if mother != nil {
		selected = fmt.Sprint(mother.ID)
	}
	// 種子超過 25 顆時分頁：翻頁放在選單裡（第一項「上一頁」、最後一項「下一頁」），不再另外佔用按鈕列
	mPage, mPages := p.seedSelect(p.s("♀ 選擇母本"), mothers, &st.motherCrop, &st.motherPage, 0, selected,
		func(s services.LabSeedView) option {
			return option{seedOptionLabel(s), fmt.Sprint(s.ID), seedOptionDesc(s), cropEmoji(s.CropCode)}
		}, func(id int64) { st.mother = id }, "lab_cross")
	if mPages > 1 && mother != nil {
		// 2026-11-16 選好母本後選單只顯示已選的種子、看不到頁碼，玩家不知道怎麼改選其他頁的種子
		e.Description += p.f("\n\n🔄 母本選單共 %d 頁（目前第 %d 頁）：要改選其他頁的種子，打開母本選單，選最上面的「上一頁」或最下面的「下一頁」。",
			mPages, mPage+1)
	}
	// 父本選單一開始就顯示（2026-12-09 使用者反映：選完母本才冒出父本選單，介面跳動容易按錯）。
	// 選好母本後不列母本那顆；還沒選母本時說明只顯示種子本身。
	var fathers []services.LabSeedView
	for _, s := range mothers {
		if (mother == nil || s.ID != mother.ID) && !s.PollenOpen { // 父本會用掉，開放借花粉的種子不能當父本（2026-12-19）
			fathers = append(fathers, s)
		}
	}
	fsel := ""
	if father != nil {
		fsel = fmt.Sprint(father.ID)
	}
	if mother != nil && len(fathers) == 0 {
		e.Description += p.s("\n\n⚠️ 種子庫沒有其他可以配對的種子。")
	}
	if len(fathers) > 0 {
		p.seedSelect(p.s("♂ 選擇父本"), fathers, &st.fatherCrop, &st.fatherPage, 2, fsel,
			func(s services.LabSeedView) option {
				if mother == nil {
					return option{seedOptionLabel(s), fmt.Sprint(s.ID), seedOptionDesc(s), cropEmoji(s.CropCode)}
				}
				result := p.s("改良") + name(mother.CropCode)
				if s.CropCode != mother.CropCode {
					result = p.s("❔ 試驗雜交")
					if services.CrossKnown(mother.CropCode, s.CropCode, v.KnownHybrids) {
						result = name(seedlab.FindHybrid(mother.CropCode, s.CropCode).Code)
					}
				}
				return option{seedOptionLabel(s), fmt.Sprint(s.ID), "→ " + result + p.s("　") + seedOptionDesc(s), cropEmoji(s.CropCode)}
			}, func(id int64) { st.father = id }, "lab_cross")
	}
	// 作物篩選（2026-11-30 改成和種子庫一樣的獨立選單）：母本、父本各自一個篩選選單，放在各自的選單下面，
	// 一直顯示，隨時可以改篩選、改選其他種子（使用者要求分開，不然選完母本就不能換）。
	// 父本的篩選依所有可用的種子決定要不要顯示（不扣掉母本），選母本前後選單列數才不會變。
	// 5 列都給種子選單與篩選用，水晶催化劑改成最後一列的切換按鈕。
	p.cropFilterMenu("♀ ", mothers, &st.motherCrop, &st.motherFilterPage, &st.motherPage, p.s("所有作物的種子一起列出"), 1, p.goToFn("lab_cross"))
	if len(fathers) > 0 {
		p.cropFilterMenu("♂ ", mothers, &st.fatherCrop, &st.fatherFilterPage, &st.fatherPage, p.s("所有作物的種子一起列出"), 3, p.goToFn("lab_cross"))
	}
	toggle := func(label, emoji string, on *bool, have int) {
		style := ui.Secondary
		if *on {
			style, label = ui.Success, "✓ "+label
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			*on = !*on
			p.goTo(ctx, it, "lab_cross", "")
			return nil
		}, btn{emoji: emoji, style: style, row: 4, disabled: have == 0 && !*on, short: emojiOnly}) // 用了什麼材料寫在內文
	}
	toggle(p.f("樹脂（%d）", v.Materials[seedlab.MatResin]), "🍯", &st.resin, v.Materials[seedlab.MatResin])
	toggle(p.f("藥草（%d）", v.Materials[seedlab.MatHerb]), "🌿", &st.herb, v.Materials[seedlab.MatHerb])
	if v.Materials[seedlab.MatCrystal] > 0 {
		// 水晶催化劑：每按一次換下一個基因（不使用 → 生長 → 產量 → 品質 → 突變 → 不使用）
		label, style := p.s("不使用水晶催化劑"), ui.Secondary
		if st.catalyst != "" {
			label, style = "✓ "+p.f("水晶催化%s基因", seedlab.GeneNames[st.catalyst]), ui.Success
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			st.catalyst = nextCatalyst(st.catalyst)
			p.goTo(ctx, it, "lab_cross", "")
			return nil
		}, btn{emoji: "💎", style: style, row: 4, short: emojiOnly})
	}
	p.button(p.s("開始培育"), func(ctx context.Context, it ui.Interaction) error {
		m, f, resin, herb, cat := st.mother, st.father, st.resin, st.herb, st.catalyst
		// 開始後留在雜交頁、保留母本與父本的作物篩選（2026-12-18 玩家建議：原本回到實驗室主頁、篩選也清掉）
		st.mother, st.father, st.resin, st.herb, st.catalyst = 0, 0, false, false, ""
		p.act(ctx, it, p.call("start_cross", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().StartCross(ctx, p.playerID, m, f, resin, herb, cat)
		}), actOpts{page: "lab_cross", noProgress: true})
		return nil
	}, btn{emoji: "🧬", style: ui.Success, row: 4, short: p.t("ui.short.start"), disabled: mother == nil || father == nil || v.FreeSlots == 0})
	p.labNav(4)
	return e, nil
}

// ---------- 培育紀錄 ----------

func (p *Panel) loadLabRecords(ctx context.Context) (any, error) {
	return p.svc().LabRecords(ctx, p.playerID, logMaxRecords)
}

// labRecordsPerPage 培育紀錄每頁幾筆（每筆一行，最長約 150 字）。
const labRecordsPerPage = 15

func (p *Panel) buildLabRecords(_ context.Context, data any) (*ui.Embed, error) {
	all := data.([]services.LabRecordView)
	rows, page, pages := pageSlice(all, p.labRecordPage, labRecordsPerPage)
	p.labRecordPage = page
	e := &ui.Embed{Title: p.s("📜 ✦ 培育紀錄 ✦"), Color: Teal}
	var lines []string
	for _, r := range rows {
		lines = append(lines, p.f("%s　%s", tsv(r.CreatedAt, "d"), r.Text))
	}
	if len(lines) == 0 {
		e.Description = p.s("還沒有培育紀錄。")
	} else {
		e.Description = runes(strings.Join(lines, "\n"), 4000)
	}
	e.Footer = p.f("第 %d/%d 頁，共 %d 筆（可翻閱最近 %d 筆）。突變：%s。", page+1, pages, len(all), logMaxRecords, labMutationNames())
	p.labNav(0)
	p.navBack(0)
	p.pageButtons("", &p.labRecordPage, pages, 0, "lab_records")
	return e, nil
}

// labMutationEffect 實驗室限定突變（夜光、豐收、水晶）的效果；其他突變回傳 ""（效果在「品質與突變」頁）。
func labMutationEffect(m string) string {
	switch m {
	case "glow":
		return fmt.Sprintf("售價 ×%s（和黃金作物一樣疊在品質倍率之後），每次種下有 %s%% 機率出現", bpPct(balance.GlowPricePct),
			bpPct(seedlab.ExpressBP("glow")))
	case "bountiful":
		return fmt.Sprintf("收成數量 +%d%%（無條件捨去，至少 +1）", balance.BountifulBonusPct)
	case "crystal":
		return fmt.Sprintf("收成時額外得到 💎 水晶 %d–%d 個（素材背包要有空位）", balance.CrystalDropMin, balance.CrystalDropMax)
	}
	return ""
}

// labMutationEffects 實驗室限定突變的說明列（2026-11-17 玩家反映沒寫屬性）。
func labMutationEffects() []string {
	var out []string
	for _, m := range seedlab.LabMutations {
		if eff := labMutationEffect(m); eff != "" {
			out = append(out, fmt.Sprintf("**%s**：%s", balance.Mutations[m], eff))
		}
	}
	return out
}

func labMutationNames() string {
	names := make([]string, len(seedlab.LabMutations))
	for i, m := range seedlab.LabMutations {
		names[i] = balance.Mutations[m]
	}
	return strings.Join(names, "、")
}

// ---------- 特殊種子依作物篩選（2026-11-17） ----------

// labRefilter 種子庫選單的「換其他作物的種子」：取消選取，篩選選單回來（2026-12-18）。
const labRefilter = "__refilter"

// cropFilterPrefix 篩選選項的值：cropFilterPrefix + 作物代碼；cropFilterAll 顯示全部作物。
const (
	cropFilterPrefix = "__crop:"
	cropFilterAll    = "*"
	cropFilterPick   = "?" // 農田頁：正在選要篩選的作物
)

// cropFilterMenu 依作物篩選特殊種子的獨立選單（種子庫的做法；2026-11-30 使用者要求雜交頁、農田頁也改成這樣，
// 原本是種子選單第一項「🔎 篩選作物」，選了才把同一個選單換成作物清單）。
// 種子有兩種以上作物時才顯示：第一項「全部作物」，接著每種作物一項，超過 25 項時選單內翻頁。
// 選了作物後 filter 設成作物代碼（cropFilterAll = 全部）、種子清單的頁碼 listPage 歸零，再呼叫 reload 重畫。
// tag 放在選單文字最前面（雜交頁用 ♀／♂ 區分母本、父本的篩選）。回傳有沒有加上選單。
func (p *Panel) cropFilterMenu(tag string, seeds []services.LabSeedView, filter *string, fpage, listPage *int, allDesc string, row int,
	reload func(ctx context.Context, it ui.Interaction)) bool {
	if codes, _, _ := seedCrops(seeds); len(codes) <= 1 {
		return false
	}
	opts, pg, pages := pagedOptions(cropFilterOptions(seeds, allDesc), *fpage)
	*fpage = pg
	holder := tag + p.s("🔎 篩選作物：全部")
	if name := cropFilterName(seeds, *filter); name != "" {
		holder = tag + p.s("🔎 篩選作物：只看 ") + name
	}
	p.selectMenu(holder+p.s("（選擇要看的作物）…"), opts, func(ctx context.Context, it ui.Interaction, value string) error {
		if !turnPage(value, fpage, pages) {
			*filter, *listPage = strings.TrimPrefix(value, cropFilterPrefix), 0
		}
		reload(ctx, it)
		return nil
	}, row, "")
	return true
}

// nextCatalyst 雜交頁水晶催化劑的下一個選擇（"" = 不使用，依 seedlab.GeneOrder 循環）。
func nextCatalyst(cur string) string {
	if cur == "" {
		return seedlab.GeneOrder[0]
	}
	if i := slices.Index(seedlab.GeneOrder, cur); i >= 0 && i+1 < len(seedlab.GeneOrder) {
		return seedlab.GeneOrder[i+1]
	}
	return ""
}

// goToFn 重新整理到 page 的函式（給 cropFilterMenu 用）。
func (p *Panel) goToFn(page string) func(ctx context.Context, it ui.Interaction) {
	return func(ctx context.Context, it ui.Interaction) { p.goTo(ctx, it, page, "") }
}

// seedSelect 單選的種子選單（雜交頁的母本、父本）：同作物排在一起，只列 filter 這種作物的種子
// （""／cropFilterAll = 全部；篩選的作物已經沒有種子時回到全部）。作物篩選是另外一個選單（cropFilterMenu）。
// 超過 25 項時選單內翻頁。回傳修正後的頁碼與總頁數。
func (p *Panel) seedSelect(holder string, seeds []services.LabSeedView, filter *string, page *int, row int, selected string,
	opt func(services.LabSeedView) option, pick func(id int64), reload string) (int, int) {
	shown := filterSeeds(sortSeedsByCrop(seeds), *filter)
	if len(shown) == 0 {
		*filter, shown = "", sortSeedsByCrop(seeds)
	}
	all := make([]option, 0, len(shown))
	for _, s := range shown {
		all = append(all, opt(s))
	}
	opts, pg, pages := pagedOptions(all, *page)
	*page = pg
	h := holder
	if name := cropFilterName(seeds, *filter); name != "" {
		h += p.s("（只看") + name + p.s("）")
	}
	if pages > 1 {
		h += p.f("（第 %d/%d 頁）", pg+1, pages)
	}
	p.selectMenu(h+"…", opts, func(ctx context.Context, it ui.Interaction, value string) error {
		if !turnPage(value, page, pages) {
			id, _ := strconv.ParseInt(value, 10, 64)
			pick(id)
		}
		p.goTo(ctx, it, reload, "")
		return nil
	}, row, selected)
	return pg, pages
}

// sortSeedsByCrop 同一種作物的種子排在一起（依作物名稱；同作物維持原本順序），不再各種種子穿插。
func sortSeedsByCrop(seeds []services.LabSeedView) []services.LabSeedView {
	out := slices.Clone(seeds)
	slices.SortStableFunc(out, func(a, b services.LabSeedView) int { return strings.Compare(a.CropName, b.CropName) })
	return out
}

// filterSeeds 只留 crop 這種作物的種子（"" 或 cropFilterAll = 全部）。
func filterSeeds(seeds []services.LabSeedView, crop string) []services.LabSeedView {
	if crop == "" || crop == cropFilterAll {
		return seeds
	}
	return slices.DeleteFunc(slices.Clone(seeds), func(s services.LabSeedView) bool { return s.CropCode != crop })
}

// seedCrops 種子裡有哪些作物（依作物名稱）與各自的顆數。
func seedCrops(seeds []services.LabSeedView) (codes []string, names map[string]string, counts map[string]int) {
	names, counts = map[string]string{}, map[string]int{}
	for _, s := range sortSeedsByCrop(seeds) {
		if counts[s.CropCode] == 0 {
			codes = append(codes, s.CropCode)
			names[s.CropCode] = s.CropName
		}
		counts[s.CropCode]++
	}
	return codes, names, counts
}

// cropFilterOptions 篩選選單：第一項「全部作物」，接著每種作物一項（超過 25 項時由呼叫端分頁）。
func cropFilterOptions(seeds []services.LabSeedView, allDesc string) []option {
	codes, names, counts := seedCrops(seeds)
	out := []option{{fmt.Sprintf("全部作物（%d 顆）", len(seeds)), cropFilterPrefix + cropFilterAll, allDesc, "🌈"}}
	for _, c := range codes {
		out = append(out, option{fmt.Sprintf("只看 %s（%d 顆）", names[c], counts[c]), cropFilterPrefix + c, "", cropEmoji(c)})
	}
	return out
}

// cropFilterName 篩選條件的顯示名稱（全部時為 ""）。
func cropFilterName(seeds []services.LabSeedView, crop string) string {
	if crop == "" || crop == cropFilterAll {
		return ""
	}
	for _, s := range seeds {
		if s.CropCode == crop {
			return s.CropName
		}
	}
	return ""
}

// buildLabDiscard 丟棄特殊種子（Go 版新增，2026-11-20 使用者要求）：勾選不要的種子（可跨頁、可篩選作物），
// 按兩次「丟棄」確認。培育中的種子不能丟棄，不會列出。
func (p *Panel) buildLabDiscard(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.SeedLabView)
	e := &ui.Embed{Title: p.s("🗑️ ✦ 丟棄特殊種子 ✦"), Color: Teal}
	var stored []services.LabSeedView
	byID := map[int64]services.LabSeedView{}
	for _, s := range v.Seeds {
		if !s.Busy && !s.PollenOpen { // 開放借花粉的種子鎖定，不列出（2026-12-19）
			stored = append(stored, s)
			byID[s.ID] = s
		}
	}
	// 已經不在種子庫（種下、分享、丟棄）的勾選要拿掉
	picked := p.lab.discard[:0]
	for _, id := range p.lab.discard {
		if _, ok := byID[id]; ok {
			picked = append(picked, id)
		}
	}
	p.lab.discard = picked
	seeds := filterSeeds(sortSeedsByCrop(stored), p.lab.discardCrop)
	if len(seeds) == 0 {
		p.lab.discardCrop, seeds = "", sortSeedsByCrop(stored)
	}
	pageSeeds, page, pages := pageOf(seeds, p.lab.discardPage)
	p.lab.discardPage = page

	var lines []string
	for _, id := range p.lab.discard {
		lines = append(lines, seedLine(byID[id]))
	}
	intro := p.s("勾選不要的特殊種子，按兩次「丟棄」就會刪除。丟棄後**不會退回任何東西，也不能復原**。培育中的種子不能丟棄。")
	parts := []any{intro}
	switch {
	case len(stored) == 0:
		parts = append(parts, p.s("種子庫沒有可以丟棄的種子。"))
	case len(lines) == 0:
		parts = append(parts, p.s("👇 用下方選單勾選要丟棄的種子（可以翻頁、篩選作物後再勾）。"))
	default:
		parts = append(parts, Section{Title: p.f("準備丟棄 %d 顆", len(lines)), Lines: lines})
	}
	e.Description = runes(sections(parts...), 4000)
	e.Footer = p.f("一次最多丟棄 %d 顆。", services.MaxDiscardSeeds)

	if len(pageSeeds) > 0 {
		holder := p.s("🗑️ 勾選要丟棄的種子（可複選）…")
		if pages > 1 {
			holder = p.f("🗑️ 勾選要丟棄的種子（第 %d/%d 頁）…", page+1, pages)
		}
		onPage := map[int64]bool{}
		multi := &ui.Select{Placeholder: holder, Row: 0, MinValues: 1, MaxValues: len(pageSeeds),
			OnSelectMany: func(ctx context.Context, it ui.Interaction, values []string) error {
				// 這一頁的勾選以這次選的為準，其他頁的勾選保留
				var keep []int64
				for _, id := range p.lab.discard {
					if !onPage[id] {
						keep = append(keep, id)
					}
				}
				for _, val := range values {
					if id, err := strconv.ParseInt(val, 10, 64); err == nil && !slices.Contains(keep, id) {
						keep = append(keep, id)
					}
				}
				notice := ""
				if len(keep) > services.MaxDiscardSeeds {
					keep = keep[:services.MaxDiscardSeeds]
					notice = p.f("⚠️ 一次最多丟棄 %d 顆，超過的沒有勾選。", services.MaxDiscardSeeds)
				}
				p.lab.discard = keep
				p.confirm = ""
				p.refresh(ctx, it, notice, nil, p.s("重繪"), time.Time{})
				return nil
			}}
		for _, s := range pageSeeds {
			onPage[s.ID] = true
			multi.Options = append(multi.Options, ui.SelectOption{Label: cut(seedOptionLabel(s), 100), Value: fmt.Sprint(s.ID),
				Description: cut(seedOptionDesc(s), 100), Emoji: cropEmoji(s.CropCode), Default: slices.Contains(p.lab.discard, s.ID)})
		}
		p.add(multi)
	}
	p.cropFilterMenu("", stored, &p.lab.discardCrop, &p.lab.discardFilterPage, &p.lab.discardPage, p.s("列出所有種子"), 1,
		func(ctx context.Context, it ui.Interaction) { p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{}) })
	p.pageButtons("", &p.lab.discardPage, pages, 2, "lab_discard")
	confirming := p.confirm == "lab_discard"
	label, style := p.f("丟棄 %d 顆", len(p.lab.discard)), ui.Danger
	if confirming {
		label = p.f("確認丟棄 %d 顆", len(p.lab.discard))
	}
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		if p.confirm != "lab_discard" {
			p.confirm = "lab_discard"
			p.refresh(ctx, it, p.f("⚠️ 丟棄後不能復原，確定要丟棄這 %d 顆種子的話，再按一次「確認丟棄」。", len(p.lab.discard)),
				nil, p.s("重繪"), time.Time{})
			return nil
		}
		ids := slices.Clone(p.lab.discard)
		p.lab.discard = nil
		p.act(ctx, it, p.call("discard_lab_seeds", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().DiscardLabSeeds(ctx, p.playerID, ids)
		}), actOpts{noProgress: true})
		return nil
	}, btn{emoji: "🗑️", style: style, row: 3, disabled: len(p.lab.discard) == 0})
	if len(p.lab.discard) > 0 {
		p.button(p.s("清除勾選"), func(ctx context.Context, it ui.Interaction) error {
			p.lab.discard, p.confirm = nil, ""
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}, btn{emoji: "↩️", row: 3})
	}
	p.nav(p.s("回種子庫"), "lab_seeds", btn{emoji: "🌰", row: 4})
	p.labNav(4)
	return e, nil
}

// countBusy 培育中的種子顆數。
func countBusy(seeds []services.LabSeedView) int {
	n := 0
	for _, s := range seeds {
		if s.Busy {
			n++
		}
	}
	return n
}
