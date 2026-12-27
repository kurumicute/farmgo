package bot

// 面板的顯示工具（對應 Python app/discord_bot/panels.py 的「顯示工具」與 fishing_panel.fish_line）。
// 字串長度一律以字元計算（Python len）。

import (
	"farmgm/i18n"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/news"
	"farmgm/internal/game/rules"
	"farmgm/internal/numfmt"
	"farmgm/internal/services"
)

// Embed 顏色。
const (
	Green  = 0x57F287
	Blue   = 0x5865F2
	Gold   = 0xF1C40F
	Red    = 0xED4245
	Grey   = 0x99AAB5
	Purple = 0x9B59B6 // 名牌、外觀、成就、稱號（賭場 2026-12-18 已移除）
)

var (
	CropEmoji = map[string]string{"wheat": "🌾", "carrot": "🥕", "tomato": "🍅", "strawberry": "🍓", "amber_melon": "🍈",
		"moonflower": "🌙", "corn": "🌽", "pumpkin": "🎃", "grape": "🍇", "watermelon": "🍉",
		// 種子實驗室的雜交作物（Migration 0039）
		"golden_grain": "🌾", "rainbow_carrot": "🥕", "purple_berry": "🫐", "honey_melon": "🍈", "lantern_gourd": "🏮",
		"starry_night_flower": "🌌", "ruby_corn": "🌽", "sakura_wheat": "🌸", "sunset_squash": "🌇", "jade_grape": "🍇",
		"dawn_melon": "🌅", "crimson_moon_flower": "🌺",
		// 2026-12-09 新增（Migration 0054）
		"flash_sprout": "⚡", "slumber_melon": "💤", "gem_berry": "💎", "spore_wheat": "🍄", "woodear_gourd": "🪵",
		"sugar_beet": "🍬", "resin_cone": "🌰", "herb_berry": "🌿", "gear_gourd": "⚙️", "prism_flower": "🌈"}
	AnimalEmoji   = map[string]string{"chicken": "🐔", "cow": "🐄", "sheep": "🐑"}
	MaterialEmoji = map[string]string{"wood": "🪵", "stone": "🪨", "copper_ore": "🟠", "iron_ore": "⛓️", "resin": "🍯",
		"herb": "🌿", "gear": "⚙️", "crystal": "💎", "ancient_core": "🌳", "machine_core": "🔩", "fake_coin": "🪙"}
	ItemEmoji = map[string]string{"auto_fisher": "🤖", "rare_shovel": "⛏️", "hourglass": "⏳", "fertilizer": "🧪", "earthworm": "🪱", "auto_waterer": "🚿", "patrol_ticket": "🔦",
		"auto_planter": "🤖", "auto_planter_plus": "🤖", "auto_harvester_plus": "🚜", "auto_seller": "🏧", "thief_glove": "🧤", "fish_feed": "🌾"}
	PlotEmoji = map[rules.PlotState]string{rules.PlotEmpty: "⬜", rules.PlotWaitingWater: "💧", rules.PlotGrowing: "🌱",
		rules.PlotReady: "✅", rules.PlotWithered: "🥀", rules.PlotBeehive: "🐝"}
	// plotStateOrder Python PlotState 列舉的順序
	plotStateOrder = []rules.PlotState{rules.PlotEmpty, rules.PlotWaitingWater, rules.PlotGrowing, rules.PlotReady, rules.PlotWithered, rules.PlotBeehive}
	Medals         = map[int]string{1: "🥇", 2: "🥈", 3: "🥉"}
	KindNames      = map[string]string{"money": "金幣", "sales": "農產品販售", "goods": "商品總販售"}
	PeriodNames    = map[string]string{"all": "全部期間", "day": "本日", "week": "本週", "month": "本月"}
	ScopeNames     = map[string]string{"global": "個人總排行", "group": "本伺服器排行", "groups": "群組總排行"}
)

// ts Discord 動態時間戳（玩家端依自己的時區顯示並自動倒數）；style 預設 "R"。
func ts(t *time.Time, style ...string) string {
	if t == nil {
		return "—"
	}
	s := "R"
	if len(style) > 0 {
		s = style[0]
	}
	return fmt.Sprintf("<t:%d:%s>", t.Unix(), s)
}

// cut 超過 limit 個字元時截斷並加上「…」。
func cut(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	r := []rune(text)
	return string(r[:limit-1]) + "…"
}

// bar 進度條；width 預設 10。
func bar(value, total, width int) string {
	filled := 0
	if total > 0 {
		filled = min(width, numfmt.Round(float64(width)*float64(value)/float64(total)))
	}
	filled = max(0, filled)
	return strings.Repeat("▰", filled) + strings.Repeat("▱", width-filled)
}

func cropEmoji(code string) string {
	if e, ok := CropEmoji[code]; ok {
		return e
	}
	return "🌱"
}

func lookupOr(m map[string]string, key, fallback string) string {
	if v, ok := m[key]; ok {
		return v
	}
	return fallback
}

// secondFieldHeader 第 17 格以上（第二塊農田）前面的分隔行。
func secondFieldHeader(lang string) string { return i18n.T(lang, "ui.plot.second_field") }

// plotLines 每一段一行；第 17 格以上前面加「第二塊農田」分隔行。相鄰的土地作物、品質、突變、狀態都一樣時合成一行「#1–16」
// （2026-12-22：32 格都種同一種時，手機上要捲很久才看得到下面的摘要）。成熟時間、可收成數量、有沒有施肥不一樣也會合併，
// 寫成範圍；原本這些要完全相同才合併，同品質的田常常只有一部分合成一行。
func plotLines(lang string, plots []services.PlotInfo, owner bool) []string {
	lines := make([]string, 0, len(plots)+1)
	for i := 0; i < len(plots); {
		if i == balance.MaxPlots {
			lines = append(lines, secondFieldHeader(lang))
		}
		j := i + 1
		for j < len(plots) && j != balance.MaxPlots && plots[j].PlotNumber == plots[j-1].PlotNumber+1 && samePlot(plots[i], plots[j]) {
			j++
		}
		num := fmt.Sprintf("%2d", plots[i].PlotNumber)
		if j-i > 1 {
			num = fmt.Sprintf("%d–%d", plots[i].PlotNumber, plots[j-1].PlotNumber)
		}
		lines = append(lines, plotRun(lang, plots[i:j], owner, num))
		i = j
	}
	return lines
}

// samePlot 兩格土地可以合成一行：狀態、作物、品質、突變都相同。
func samePlot(a, b services.PlotInfo) bool {
	return a.State == b.State && deref(a.CropCode) == deref(b.CropCode) &&
		deref(a.Quality) == deref(b.Quality) && deref(a.Mutation) == deref(b.Mutation)
}

func money(n int) string { return numfmt.Comma(n) }

// pctFactor 百分比倍率的文字（130 → "1.3"）。
func pctFactor(pct int) string { return strconv.FormatFloat(float64(pct)/100, 'f', -1, 64) }

// linesOr 把多行文字放進 Embed 欄位（上限 1024 字），超過時截斷並註明；沒有內容時回傳 empty。
func linesOr(lines []string, empty string, limit int) string {
	var out []string
	used := 0
	for i, line := range lines {
		n := utf8.RuneCountInString(line)
		if used+n+1 > limit-20 {
			out = append(out, fmt.Sprintf("…另外 %d 項", len(lines)-i))
			break
		}
		out = append(out, line)
		used += n + 1
	}
	if s := strings.Join(out, "\n"); s != "" {
		return s
	}
	return empty
}

// Section 頁面上的一個區塊（Python sections 的 tuple）：標題與行；Sep 預設換行。
type Section struct {
	Title string
	Lines []string
	Sep   string
}

// sections 把頁面內容排成有標題、有空行的區塊（Python sections）：string 為段落，Section 為區塊；空的略過。
func sections(parts ...any) string {
	var blocks []string
	for _, part := range parts {
		switch x := part.(type) {
		case Section:
			var lines []string
			for _, l := range x.Lines {
				if l != "" {
					lines = append(lines, l)
				}
			}
			sep := x.Sep
			if sep == "" {
				sep = "\n"
			}
			if len(lines) > 0 {
				if x.Title != "" {
					blocks = append(blocks, "**"+x.Title+"**\n"+strings.Join(lines, sep))
				} else {
					blocks = append(blocks, strings.Join(lines, sep))
				}
			}
		case string:
			if x != "" {
				blocks = append(blocks, x)
			}
		}
	}
	return cut(strings.Join(blocks, "\n\n"), 4000)
}

// cliHint CMD 介面的指令提示，例如「（workshop build 磨坊）」「（buy wheat 1）」，在 Discord 面板中沒有意義。
var cliHint = regexp.MustCompile(`（[a-z][a-z_]*(?: [^）]*)?）`)

func cleanMessage(text string) string { return cliHint.ReplaceAllString(text, "") }

// HighlightMarks 操作結果含這些字時面板換成金色（稀有收穫、新紀錄、成就達成、新圖鑑）。
var HighlightMarks = []string{"🎉", "✨ 稀有收穫", "✨ 偷到稀有貨", "🏆 新紀錄", "🏅 成就達成", "📖 新圖鑑",
	"✨ Rare harvest", "🏆 New record", "🏅 Achievement unlocked", "📖 New in Collection"} // 英文（2026-11-19）

// progressDiff 操作前後的圖鑑與成就標記差異（新圖鑑、新達成的成就）。
func progressDiff(lang string, old, now services.ProgressMarks) string {
	var lines []string
	var found []string
	for _, key := range now.CodexOrder {
		if _, ok := old.Codex[key]; !ok {
			name := now.Codex[key]
			if _, code, ok := strings.Cut(key, ":"); ok {
				name = i18n.Name(lang, "crop."+code, name) // 目前只有作物有英文名；其他沿用中文
			}
			found = append(found, name)
		}
	}
	if len(found) > 0 {
		more := ""
		if len(found) > 5 {
			more = i18n.T(lang, "ui.progress.codex_more", "n", len(found))
		}
		lines = append(lines, i18n.T(lang, "ui.progress.codex", "list", strings.Join(found[:min(5, len(found))], i18n.T(lang, "svc.list_sep")),
			"more", more, "n", len(now.Codex), "total", now.CodexTotal))
	}
	var reached []string
	for _, code := range now.ReadyOrder {
		if _, ok := old.Ready[code]; !ok {
			reached = append(reached, i18n.Name(lang, "achievement."+code, now.Ready[code]))
		}
	}
	if len(reached) > 0 {
		lines = append(lines, i18n.T(lang, "ui.progress.achievement", "list", strings.Join(reached[:min(3, len(reached))], i18n.T(lang, "svc.list_sep"))))
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("\n" + l)
	}
	return b.String()
}

// quote 操作結果的引用區塊（Discord 顯示為左側有直線的區塊），和頁面內容分開。
func quote(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			lines[i] = "> " + l
		} else {
			lines[i] = ">"
		}
	}
	return strings.Join(lines, "\n")
}

// placeNotice 操作結果與提示放在畫面最下方（最後一個欄位），貼近玩家剛按的按鈕；
// 太長或欄位已滿時改接在說明的最後。
//
// 2026-11-16 修正：太長時不再改接到說明（會跑到畫面上方、整頁太長時又最先被截掉），一律放欄位並截到欄位上限；
// 確認問題（⚠️ 開頭）標成「⚠️ 請確認」，不和已完成的結果混在一起；
// 有大圖的頁面（Discord 把大圖排在所有欄位之後），另外把第一行寫進 footer，footer 一定緊貼按鈕。
func placeNotice(lang string, e *ui.Embed, notice string) {
	notice = strings.TrimSpace(notice)
	name := i18n.T(lang, "ui.notice.result")
	if strings.HasPrefix(notice, "⚠️") {
		name = i18n.T(lang, "ui.notice.confirm")
	}
	if len(e.Fields) >= 25 { // 欄位已滿（目前沒有頁面會到）：換掉最後一個欄位，結果仍在最下面
		e.Fields = e.Fields[:24]
	}
	e.AddField(name, cut(quote(notice), 1024), false)
	if e.Image != "" {
		// 結果第一行接在頁面原本的 footer 下面（不覆蓋原本的說明或待辦摘要），最下面一行就是剛才的結果
		first, _, _ := strings.Cut(notice, "\n")
		line := cut(plainText(first), 200)
		if discordTS.MatchString(first) { // footer 不會轉換時間戳，硬刪掉會讓句子斷掉（「…，回來」）：這種結果只放欄位
			line = ""
		}
		if e.Footer != "" && line != "" {
			e.Footer = cut(e.Footer, 1800) + "\n" + line
		} else if line != "" {
			e.Footer = line
		}
	}
}

// escapeMD 玩家可以自訂的文字（農場名稱、玩家名稱、Discord 伺服器名稱）放進 markdown 前先跳脫：
// 避免名稱裡的 ** 打亂排版，或用 [文字](網址) 偽裝成可點的連結（以前這些清單包在程式碼區塊裡，2026-11-16 改成一般排版後需要跳脫）。
// 和日報共用 news.SafeName 的跳脫表（@ 後面加零寬空白，不會變成提及），另外跳脫 <（避免 <@id>、<#id> 提及語法）。
func escapeMD(s string) string { return strings.ReplaceAll(news.SafeName(s), "<", `\<`) }

// plainReplacer 去掉 markdown 符號。escapeMD 加上的跳脫序列（例如 \_、\`）排在前面、優先比對：
// 還原成原本的字元，不會被當成 markdown 符號拿掉（footer 不支援 markdown，反斜線會原樣顯示，2026-11-16）。
var plainReplacer = func() *strings.Replacer {
	var pairs []string
	for _, c := range "\\*_~`|>[]()#<" {
		pairs = append(pairs, `\`+string(c), string(c))
	}
	return strings.NewReplacer(append(pairs, "**", "", "__", "", "`", "", "> ", "")...)
}()

// discordTS Discord 動態時間戳 <t:秒數:樣式>（footer 不會轉換，會顯示原始文字）。
var discordTS = regexp.MustCompile(`<t:\d+(?::[a-zA-Z])?>`)

// plainText 去掉 Discord markdown 符號與時間戳（footer 不支援）。
func plainText(s string) string {
	s = discordTS.ReplaceAllString(s, "")
	s = plainReplacer.Replace(s)
	return strings.TrimSpace(strings.TrimPrefix(s, "### "))
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// plotLine 一格土地的說明；owner=false 是查看別人的農田（偷菜），不顯示給主人的操作提示。
func plotLine(lang string, p services.PlotInfo, owner bool, num string) string {
	return plotRun(lang, []services.PlotInfo{p}, owner, num)
}

// plotRun 一段相同的土地（samePlot）合成的一行；時間與數量不同時寫成範圍。
func plotRun(lang string, run []services.PlotInfo, owner bool, num string) string {
	p := run[0]
	emoji := PlotEmoji[p.State]
	if p.State == rules.PlotEmpty {
		return i18n.T(lang, "ui.plot.empty", "emoji", emoji, "n", num)
	}
	if p.State == rules.PlotBeehive {
		return i18n.T(lang, "ui.plot.beehive", "emoji", emoji, "n", num)
	}
	genes := services.GeneticsLabelLang(lang, deref(p.Quality), deref(p.Mutation))
	if deref(p.Mutation) == "variant" {
		genes += i18n.T(lang, "ui.plot.variant")
	}
	name := fmt.Sprintf("%s %s%s", cropEmoji(deref(p.CropCode)), services.CropName(lang, deref(p.CropCode), deref(p.CropName)), genes)
	first, last := p.ReadyAt, p.ReadyAt // 最早與最晚成熟的時間
	left := func(x services.PlotInfo) int {
		if x.RemainingQuantity == nil {
			return 0
		}
		return *x.RemainingQuantity
	}
	least, most, fertilized := left(p), left(p), 0
	for _, x := range run {
		if x.ReadyAt != nil && (first == nil || x.ReadyAt.Before(*first)) {
			first = x.ReadyAt
		}
		if x.ReadyAt != nil && (last == nil || x.ReadyAt.After(*last)) {
			last = x.ReadyAt
		}
		least, most = min(least, left(x)), max(most, left(x))
		fertilized += btoi(x.Fertilized)
	}
	var tail string
	switch p.State {
	case rules.PlotWaitingWater:
		tail = i18n.T(lang, "ui.plot.waiting")
	case rules.PlotGrowing:
		when := ts(first)
		if ts(last) != when {
			when += "～" + ts(last)
		}
		tail = i18n.T(lang, "ui.plot.growing", "time", when)
		switch {
		case fertilized == len(run):
			tail += " 🧪"
		case fertilized > 0:
			tail += fmt.Sprintf(" 🧪×%d", fertilized)
		}
	case rules.PlotReady:
		qty := strconv.Itoa(least)
		if most != least {
			qty += "～" + strconv.Itoa(most)
		}
		var wither *time.Time // 最早乾枯的那一格
		if first != nil {
			w := rules.WitherTime(*first)
			wither = &w
		}
		key := "ui.plot.ready"
		if len(run) > 1 {
			key = "ui.plot.ready_each"
		}
		tail = i18n.T(lang, key, "n", qty, "time", ts(wither))
	default:
		if owner {
			tail = i18n.T(lang, "ui.plot.withered_owner")
		} else {
			tail = i18n.T(lang, "ui.plot.withered")
		}
	}
	return fmt.Sprintf("%s `#%s` %s · %s", emoji, num, name, tail)
}

// summaryCounts 各狀態的格數（依 PlotState 的順序，沒有的不列）。
func summaryCounts(lang string, plots []services.PlotInfo) string {
	var parts []string
	for _, s := range plotStateOrder {
		n := 0
		for _, p := range plots {
			if p.State == s {
				n++
			}
		}
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%s%s %d", PlotEmoji[s], i18n.T(lang, "plot_state."+string(s)), n))
		}
	}
	return strings.Join(parts, "　")
}

// fishLine 魚簍中的一條魚（Python fishing_panel.fish_line）；n 為 0 時不顯示編號。
func fishLine(f services.BasketFish, n int) string {
	num := ""
	if n != 0 {
		num = fmt.Sprintf("`%2d` ", n)
	}
	record := ""
	if f.Record {
		record = "　🏆"
	}
	return fmt.Sprintf("%s%s %s **%s**　⚖️ %s　💰 %s 金%s", num, f.RarityEmoji, f.Emoji, f.Name, f.WeightText, money(f.Price), record)
}

// toolRow 背包頁工具開關按鈕的列：第 1 列最多 5 個，自動播種機-改（2026-12-19 新增的第 6 個工具）放到第 4 列。
func toolRow(code string) int {
	if code == balance.ToolAutoPlanterPlus || code == balance.ToolAutoHarvesterPlus {
		return 3
	}
	return 0
}
