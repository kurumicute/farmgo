package bot

// 手機版按鈕排列（2026-12-22 玩家反映：螢幕窄的手機上按鈕文字被截成「開始釣…」「種…」）。
// Discord 不會告訴機器人玩家用的是手機還是電腦；同一列放太多按鈕時，手機 App 會把每顆按鈕壓窄、字截斷。
// 所以各頁照原本的方式建立元件，送出前再估算每一列的寬度，太寬的拆成幾列；
// 5 列放不下時，把標了 fold 的次要按鈕收進同一個下拉選單（選單的字不會被截斷）。
// 總覽切換成「完整版」（適合電腦）的玩家維持一列最多 5 顆。

import (
	"context"
	"slices"
	"strconv"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/gameerr"
)

// phoneRow 窄螢幕手機一列按鈕的估計寬度上限（dp，不含按鈕間距）：3 顆 2～3 個字，或 2 顆 4～5 個字的按鈕。
const phoneRow = 300

// btnHint 按鈕在窄螢幕上的處理方式（btn.fold、btn.short）。
type btnHint struct {
	fold  int
	short string
}

// buttonWidth 按鈕的估計寬度：左右留白、emoji 與文字（中文字 14、其他 8）。
func buttonWidth(b *ui.Button) int {
	w := 32
	if b.Emoji != "" {
		w += 20
		if b.Label != "" {
			w += 6
		}
	}
	for _, r := range b.Label {
		if r >= 0x1100 {
			w += 14
		} else {
			w += 8
		}
	}
	return w
}

// splitRow 依序把按鈕排成幾列，每列不超過 limit 與 5 顆。
func splitRow(buttons []ui.Item, limit int) [][]ui.Item {
	var rows [][]ui.Item
	used := 0
	for _, it := range buttons {
		w := buttonWidth(it.(*ui.Button))
		if n := len(rows); n > 0 && used+w <= limit && len(rows[n-1]) < ui.MaxRowItems {
			rows[n-1] = append(rows[n-1], it)
			used += w
			continue
		}
		rows, used = append(rows, []ui.Item{it}), w
	}
	return rows
}

func isSelectRow(row []ui.Item) bool {
	_, ok := row[0].(*ui.Select)
	return ok
}

// arrange 把各列排進 5 列以內：先各列自己拆，不行就把相鄰的按鈕列接起來重排，再不行就選單全部放上面、按鈕全部放下面。
// 都放不下時回傳 nil。
func arrange(rows [][]ui.Item, limit int) [][]ui.Item {
	var split, joined, selects [][]ui.Item
	var run, all []ui.Item
	flush := func() {
		joined = append(joined, splitRow(run, limit)...)
		run = nil
	}
	for _, row := range rows {
		if isSelectRow(row) {
			flush()
			split, joined, selects = append(split, row), append(joined, row), append(selects, row)
			continue
		}
		split = append(split, splitRow(row, limit)...)
		run, all = append(run, row...), append(all, row...)
	}
	flush()
	for _, out := range [][][]ui.Item{split, joined, append(selects, splitRow(all, limit)...)} {
		if len(out) <= ui.MaxRows {
			return out
		}
	}
	return nil
}

// fitRows 把按鈕排成窄螢幕也看得到完整文字的樣子（建好頁面、翻譯完之後呼叫）。
func (p *Panel) fitRows() {
	if !p.cmds.PhoneButtons || p.cmds.mainFullOf(p.ownerID) {
		return
	}
	rows := p.View.Rows()
	if len(rows) == 0 {
		return
	}
	var folds []int
	for _, b := range p.View.Buttons() {
		if n := p.hints[b].fold; n > 0 && !slices.Contains(folds, n) {
			folds = append(folds, n)
		}
	}
	slices.Sort(folds)
	for _, level := range append([]int{0}, folds...) {
		folded := p.foldRows(rows, level)
		if out := arrange(folded, phoneRow); out != nil {
			p.View.SetRows(out)
			return
		}
		if p.useShort(folded, func() bool {
			out := arrange(folded, phoneRow)
			if out != nil {
				p.View.SetRows(out)
			}
			return out != nil
		}) {
			return
		}
	}
	// 還是放不下：能收的都收、能縮的都縮、拿掉現在不能按的按鈕，再慢慢放寬每列的寬度
	last := 0
	if len(folds) > 0 {
		last = folds[len(folds)-1]
	}
	folded := p.foldRows(rows, last)
	p.useShort(folded, func() bool {
		for _, try := range []struct {
			limit int
			drop  bool
		}{{phoneRow + 40, false}, {phoneRow, true}, {phoneRow + 40, true}, {380, true}, {440, true}, {1 << 20, false}} {
			r := folded
			if try.drop {
				r = enabledRows(folded)
			}
			if out := arrange(r, try.limit); out != nil {
				p.View.SetRows(out)
				return true
			}
		}
		return false
	})
}

// useShort 把有短標籤的按鈕換成短標籤後執行 try；try 回傳 false 時換回原本的標籤。
func (p *Panel) useShort(rows [][]ui.Item, try func() bool) bool {
	old := map[*ui.Button]string{}
	for _, row := range rows {
		for _, it := range row {
			b, ok := it.(*ui.Button)
			if !ok || p.hints[b].short == "" {
				continue
			}
			old[b] = b.Label
			b.Label = p.hints[b].short
			if b.Label == emojiOnly {
				b.Label = ""
			}
		}
	}
	if try() {
		return true
	}
	for b, label := range old {
		b.Label = label
	}
	return false
}

// emojiOnly btn.short 的特殊值：放不下時只留 emoji（狀態寫在內文、顏色也看得出來的切換按鈕用）。
const emojiOnly = "-"

// enabledRows 拿掉停用的按鈕。
func enabledRows(rows [][]ui.Item) [][]ui.Item {
	var out [][]ui.Item
	for _, row := range rows {
		row = slices.DeleteFunc(slices.Clone(row), func(it ui.Item) bool {
			b, ok := it.(*ui.Button)
			return ok && b.Disabled
		})
		if len(row) > 0 {
			out = append(out, row)
		}
	}
	return out
}

// foldRows 把 fold 在 1～level 的按鈕收進一個下拉選單，放在最後一列按鈕（通常是「回總覽」）的上面；
// 現在不能按的按鈕直接拿掉，正在等玩家再按一次確認的紅色按鈕不收。只有一顆能收時不收。
func (p *Panel) foldRows(rows [][]ui.Item, level int) [][]ui.Item {
	var picked []*ui.Button
	var out [][]ui.Item
	for _, row := range rows {
		var keep []ui.Item
		for _, it := range row {
			b, ok := it.(*ui.Button)
			if n := p.hints[b].fold; !ok || n == 0 || n > level || b.Style == ui.Danger {
				keep = append(keep, it)
			} else if !b.Disabled {
				picked = append(picked, b)
			}
		}
		if len(keep) > 0 {
			out = append(out, keep)
		}
	}
	if len(picked) < 2 {
		return rows
	}
	holder := p.foldHolder
	if holder == "" {
		holder = p.s("📂 更多…")
	}
	menu := &ui.Select{Placeholder: cut(holder, 150), OnSelect: func(ctx context.Context, it ui.Interaction, value string) error {
		i, err := strconv.Atoi(value)
		if err != nil || i < 0 || i >= len(picked) {
			return gameerr.NotFoundf("找不到這個頁面。")
		}
		return picked[i].OnClick(ctx, it)
	}}
	for i, b := range picked[:min(len(picked), ui.MaxOptions)] {
		menu.Options = append(menu.Options, ui.SelectOption{Label: b.Label, Value: strconv.Itoa(i), Emoji: b.Emoji})
	}
	at := len(out)
	if at > 0 && !isSelectRow(out[at-1]) {
		at--
	}
	return slices.Insert(out, at, []ui.Item{menu})
}
