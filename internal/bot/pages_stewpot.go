package bot

// 大鍋菜頁（Go 版新增，2026-12-22 使用者要求，規則見 game/stewpot，設計見「大鍋菜_流程圖.md」）。從「🏘️ 群組小鎮」與總覽待辦進入。
//
//	第 1 列：選菜色（還沒有人放食材時）；第 2 列：四格食材；第 3 列：選食材；第 4 列：數量；第 5 列：盛一碗、加湯、找人幫忙、返回。

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/services"
)

// stewSoup p.stewSlot 的特殊值：正在選加湯的食材。
const stewSoup = "soup"

func (p *Panel) loadStew(ctx context.Context) (any, error) { return p.svc().StewPot(ctx, p.playerID) }

// stewEffect 一道菜的效果說明。
func (p *Panel) stewEffect(d stewpot.Dish) string {
	format, n := d.EffectFormat()
	return p.f(format, n)
}

var stewEmoji = map[string]string{"egg": "🥚", "milk": "🥛", "honey": "🍯", "cheese": "🧀", "butter": "🧈", "cake": "🎂",
	"strawberry_cake": "🍰", "honey_cake": "🍰", "honey_milk": "🥛", "mushroom_soup": "🥣", "enoki_pancake": "🥞", "glowcap_pie": "🥧"}

// foodEmoji 食材的 emoji（魚用魚種自己的）。
func foodEmoji(slot, code, own string) string {
	if own != "" {
		return own
	}
	if e, ok := CropEmoji[code]; ok {
		return e
	}
	if e, ok := stewEmoji[code]; ok {
		return e
	}
	if s, ok := stewpot.SlotOf(slot); ok {
		return s.Emoji
	}
	return "🍲"
}

func (p *Panel) buildStew(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.StewView)
	e := &ui.Embed{Title: p.s("🍲 ✦ 大鍋菜 ✦"), Color: Gold}
	back := func(row int) {
		p.nav(p.s("回群組小鎮"), "town", btn{emoji: "🏘️", row: row, back: true})
		p.navBack(row)
	}
	switch {
	case !v.Enabled:
		e.Description = p.s("大鍋菜目前沒有開放。")
		back(0)
		return e, nil
	case !v.HasGroup:
		e.Description = p.s("你的農場沒有主群組，不能參加大鍋菜。到 Discord 伺服器中開啟面板就會設定。")
		back(0)
		return e, nil
	}
	e.Title += "　" + escapeMD(v.GroupName)
	c := stewpot.Current()
	parts := []any{p.f("大家一起湊 4 格食材，煮好後出過力的人都能盛一碗，吃了有 %d 小時的增益。\n份量看價值，作物和加工品的品質越好算越多，先放品質低的。", c.BuffHours)}
	if v.Cooking {
		parts = append(parts, p.stewCooking(v))
	} else {
		parts = append(parts, p.f("今天的大鍋菜已經煮好了，下一鍋 %s開始。", tsv(v.NextPotAt)))
	}
	if v.Done != nil {
		parts = append(parts, p.stewDone(v))
	}
	if v.Buff != nil {
		parts = append(parts, p.f("✨ 目前的增益：%s %s（%s結束）", v.Buff.Emoji, p.stewEffect(*v.Buff), tsv(v.BuffUntil)))
	}
	if v.Locked {
		parts = append(parts, p.f("🔒 農場 Lv.%d 以上才能參加（目前 Lv.%d）。", v.MinLevel, v.Level))
	}
	e.Description = runes(sections(parts...), 4096)
	if v.Locked {
		back(0)
		return e, nil
	}
	if v.Cooking {
		p.stewPutButtons(e, v)
	}
	p.stewBowlButtons(e, v, back)
	return e, nil
}

// stewCooking 正在煮的鍋：菜色、四格進度、自己放了多少。
func (p *Panel) stewCooking(v services.StewView) Section {
	title := p.s("🔥 今天還沒有人開鍋：第一個放食材的人是掌廚，菜色由掌廚選")
	if v.PotID != 0 {
		title = p.f("🔥 %s %s（掌廚：%s，%d 人出力）", v.Dish.Emoji, p.s(v.Dish.Name), escapeMD(v.Chef), v.CookCount)
	}
	var lines []string
	if v.PotID != 0 {
		lines = append(lines, "✨ "+p.stewEffect(v.Dish))
	}
	for _, s := range v.Slots {
		line := fmt.Sprintf("%s %s %s %s/%s", s.Emoji, p.s(s.Name), bar(s.Amount, s.Target, 10), money(s.Amount), money(s.Target))
		if s.Amount >= s.Target {
			line += " ✅"
		} else if s.SpecialName != "" {
			line += p.f("　🌟 %s %s", foodEmojiOf(s), p.s(s.SpecialName))
		}
		lines = append(lines, line)
	}
	mine := p.f("你放了 **%s** 金", money(v.Mine))
	if v.Mine < v.BowlNeed {
		mine += p.f("，再放 **%s** 金就能盛一碗", money(v.BowlNeed-v.Mine))
	} else {
		mine += p.s("，煮好後可以盛一碗 🥣")
	}
	lines = append(lines, mine)
	return Section{Title: title, Lines: lines}
}

// foodEmojiOf 今日特選的 emoji：魚是牠自己的 emoji，其他欄位存的是物品代碼。
func foodEmojiOf(s services.StewSlotView) string {
	if s.Code == stewpot.Sea {
		return s.SpecialEmoji
	}
	return foodEmoji(s.Code, s.SpecialEmoji, "")
}

// stewDone 煮好、還沒收走的鍋。
func (p *Panel) stewDone(v services.StewView) Section {
	d := v.Done
	var names []string
	for _, x := range d.Cooks[:min(8, len(d.Cooks))] {
		names = append(names, p.f("%s（%s）", escapeMD(x.Name), money(x.Value)))
	}
	cooks := strings.Join(names, p.s("、"))
	if n := len(d.Cooks); n > 8 {
		cooks += p.f("…等 %d 人", n)
	}
	lines := []string{p.f("吃了 %d 小時內%s", stewpot.Current().BuffHours, p.stewEffect(d.Dish)), "👨‍🍳 " + cooks, p.f("⏰ %s收走", tsv(d.Until))}
	switch {
	case d.EatenAt != nil:
		lines = append(lines, p.s("😋 你已經吃過這一鍋了。"))
	case d.Bowl && d.EatenDay:
		lines = append(lines, p.s("🥣 你有一碗。今天已經吃過別鍋了，明天再來吃。"))
	case d.Bowl:
		lines = append(lines, p.s("🥣 你有一碗，還沒盛！"))
	default:
		lines = append(lines, p.f("🥄 加湯：補放 %s 金的食材就能盛一碗。", money(d.SoupNeed)))
	}
	return Section{Title: p.f("🎉 %s %s煮好了！（掌廚：%s）", d.Dish.Emoji, p.s(d.Dish.Name), escapeMD(d.Chef)), Lines: lines}
}

// stewPutButtons 放食材：菜色選單、四格按鈕、食材選單、數量按鈕。
func (p *Panel) stewPutButtons(e *ui.Embed, v services.StewView) {
	if v.PotID == 0 {
		var options []option
		for _, d := range stewpot.Dishes {
			options = append(options, option{p.s(d.Name), d.Code, p.stewEffect(d), d.Emoji})
		}
		p.selectMenu(p.s("👨‍🍳 你是掌廚：選要煮的菜…"), options, func(ctx context.Context, it ui.Interaction, code string) error {
			p.stewDish = code
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}, 0, p.stewDish)
	}
	ready := v.PotID != 0 || p.stewDish != ""
	var picked *services.StewSlotView
	for i, s := range v.Slots {
		if p.stewSlot == s.Code && s.Room > 0 {
			picked = &v.Slots[i]
		}
		style := ui.Secondary
		if p.stewSlot == s.Code {
			style = ui.Primary
		}
		p.button(p.s(s.Name), func(ctx context.Context, it ui.Interaction) error {
			p.stewSlot, p.picker = s.Code, nil
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}, btn{emoji: s.Emoji, row: 1, style: style, disabled: !ready || s.Room <= 0, short: emojiOnly})
	}
	switch {
	case !ready:
		e.Footer = p.s("👇 先選要煮的菜，再選要放哪一格。")
		return
	case p.stewSlot == stewSoup:
		return
	case picked == nil:
		e.Footer = p.s("👇 選要放哪一格食材。")
		if v.Relaxed {
			e.Footer += p.s("（開鍋很久了，不再限制每個人放多少）")
		} else if v.SlotLimit < len(v.Slots) {
			e.Footer += p.f("（每人最多放 %d 種格子）", v.SlotLimit)
		}
		return
	}
	const prefix = "stew:"
	slot := picked.Code
	selected := ""
	if p.picker != nil {
		selected = strings.TrimPrefix(p.picker.Key, prefix+slot+":")
	}
	var food *services.StewFood
	var options []option
	for i, f := range picked.Foods {
		label := p.f("%s（有 %d 個）", p.s(f.Name), f.Have)
		if f.Pct > 100 {
			label = "🌟 " + label
		}
		options = append(options, option{label, f.Code, p.f("全部算 %s 金的份量", money(f.Value(f.Have))), foodEmoji(slot, f.Code, f.Emoji)})
		if f.Code == selected {
			food = &picked.Foods[i]
		}
	}
	if food == nil { // 選的食材用完了
		p.picker = nil
	}
	dish := p.stewDish
	if p.selectMenu(p.f("%s 選要放的食材…", picked.Emoji), options, func(ctx context.Context, it ui.Interaction, code string) error {
		p.picker = &Picker{Key: prefix + slot + ":" + code, Label: p.s("放食材"), Verb: p.s("放"),
			Run: p.callQty("put_stew", func(ctx context.Context, q int) (services.ActionResult, error) {
				return p.svc().PutStew(ctx, p.playerID, dish, slot, code, q)
			})}
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, 2, selected) == nil {
		e.Footer = p.f("你身上沒有可以放的食材：%s", p.s(picked.Hint))
		return
	}
	if food == nil {
		e.Footer = p.f("%s：%s", p.s(picked.Name), p.s(picked.Hint))
		return
	}
	most := food.Need(picked.Room)
	base := []int{1, 10}
	bowl := 0
	if need := v.BowlNeed - v.Mine; need > 0 && food.Value(most) >= need {
		if bowl = food.Need(need); bowl > 1 && bowl != 10 && bowl < most {
			base = append(base, bowl)
			if bowl < 10 {
				base = []int{1, bowl, 10}
			}
		}
	}
	p.picker.Max, p.picker.Presets = most, presetsUpTo(base, most)
	p.picker.LabelFor = func(q int) string {
		switch q {
		case bowl:
			return p.f("夠一碗（%d）", q)
		case most:
			if food.Value(q) >= picked.Room {
				return p.f("放滿（%d）", q)
			}
			return p.f("全部放（%d）", q)
		}
		return p.f("放 %d", q)
	}
	text := p.f("這一格你還能放 **%s** 金，最多放 **%d** 個（算 %s 金）", money(picked.Room), most, money(food.Value(most)))
	if over := food.Value(most) - picked.Room; over > 0 {
		text += p.f("\n⚠️ 放滿會多出 **%s** 金的份量，多的不算", money(over))
	}
	e.AddField(p.f("%s 放 %s", picked.Emoji, p.s(food.Name)), text+"\n"+p.s("👇 選擇要放的數量"), false)
	p.quantityButtons(3)
}

// stewBowlButtons 最下面一列：盛一碗、加湯、找人幫忙、返回；加湯時多一個選食材的選單。
func (p *Panel) stewBowlButtons(e *ui.Embed, v services.StewView, back func(row int)) {
	if d := v.Done; d != nil {
		id := d.ID
		if d.Bowl && d.EatenAt == nil {
			replace := v.Buff != nil && p.confirm != "stew_eat"
			label := p.s("盛一碗")
			if v.Buff != nil && !replace {
				label = p.s("確認吃掉")
				e.AddField(p.s("⚠️ 身上還有大鍋菜的增益"), p.f("%s %s（%s結束）會被取代，確定要吃就再按一次。", v.Buff.Emoji, p.stewEffect(*v.Buff), tsv(v.BuffUntil)), false)
			}
			if d.BiteCap > 0 {
				e.AddField(p.s("⚠️ 現在吃海鮮鍋不會更快"), p.f("你的魚餌、誘魚粉等加起來，上鉤等待已經到上限 -%d%%。", d.BiteCap), false)
			}
			p.button(label, func(ctx context.Context, it ui.Interaction) error {
				if replace {
					p.confirm = "stew_eat"
					p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
					return nil
				}
				p.act(ctx, it, p.call("eat_stew", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().EatStew(ctx, p.playerID, id)
				}), actOpts{})
				return nil
			}, btn{emoji: "😋", row: 4, style: ui.Success, disabled: d.EatenDay})
		}
		if !d.Bowl && d.EatenAt == nil {
			if p.stewSlot == stewSoup {
				var options []option
				for _, f := range d.SoupFoods {
					n := f.Need(d.SoupNeed)
					options = append(options, option{p.f("%s ×%d", p.s(f.Name), n), f.Code, p.f("算 %s 金的份量", money(f.Value(n))), foodEmoji(stewpot.Veg, f.Code, f.Emoji)})
				}
				if p.selectMenu(p.s("🥄 選加湯的食材（選了就放）…"), options, func(ctx context.Context, it ui.Interaction, code string) error {
					p.act(ctx, it, p.call("soup_stew", func(ctx context.Context) (services.ActionResult, error) {
						return p.svc().SoupStew(ctx, p.playerID, id, code)
					}), actOpts{})
					return nil
				}, 2, "") == nil {
					e.Footer = p.s("你身上沒有可以加湯的食材（作物、菇類、加工品、普通或稀有的魚都可以）。")
				}
			}
			p.button(p.s("加湯"), func(ctx context.Context, it ui.Interaction) error {
				p.picker, p.stewSlot = nil, stewSoup
				p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
				return nil
			}, btn{emoji: "🥄", row: 4, style: ui.Primary})
		}
	}
	label := p.s("找人幫忙")
	if !v.Cooking {
		label = p.s("告訴大家")
	}
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		p.shareStew(ctx, it)
		return nil
	}, btn{emoji: "📢", row: 4, disabled: p.groupID == nil, short: emojiOnly})
	back(4)
}

// sharePublic 把一張公開訊息發到目前的頻道（固定文字，沿用分享的冷卻時間）；card 讀資料並組出訊息。
func (p *Panel) sharePublic(ctx context.Context, it ui.Interaction, name string, card func(ctx context.Context) (ui.Message, error)) {
	if p.shareWait(ctx, it) {
		return
	}
	p.deferFirst(ctx, it)
	var msg ui.Message
	err := p.cmds.Runner.Do(ctx, func(ctx context.Context) error {
		var err error
		msg, err = Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, name, card)
		return err
	})
	if err != nil {
		p.lastShareAt = time.Time{} // 沒有分享出去，不算冷卻
		logUnexpected(err, "分享失敗", "player", p.playerID, "what", name)
		p.showError(ctx, it, p.msg(err))
		return
	}
	notice := p.s("📢 已分享到這個頻道！")
	if _, err := it.Followup(ctx, msg); err != nil {
		slog.Warn("分享失敗", "what", name, "type", fmt.Sprintf("%T", err))
		p.lastShareAt = time.Time{}
		notice = p.s("⚠️ 訊息沒有送出（Bot 可能沒有這個頻道的發言權限）。")
	}
	p.refresh(ctx, it, notice, nil, p.s("重繪"), time.Time{})
}

// shareStew 把大鍋菜的進度（或煮好了）發到頻道。
func (p *Panel) shareStew(ctx context.Context, it ui.Interaction) {
	p.sharePublic(ctx, it, "stew_pot", func(ctx context.Context) (ui.Message, error) {
		v, err := p.svc().StewPot(ctx, p.playerID)
		if err != nil {
			return ui.Message{}, err
		}
		return ui.Message{Embed: p.stewCard(v)}, nil
	})
}

func (p *Panel) stewCard(v services.StewView) *ui.Embed {
	how := p.s("👉 輸入 /farm →「更多功能」→「群組小鎮」→「大鍋菜」")
	if d := v.Done; d != nil && !v.Cooking {
		return &ui.Embed{Color: Gold, Title: p.f("🎉 %s %s煮好了！", d.Dish.Emoji, p.s(d.Dish.Name)), Description: strings.Join([]string{
			"✨ " + p.f("吃了 %d 小時內%s", stewpot.Current().BuffHours, p.stewEffect(d.Dish)),
			p.f("👨‍🍳 掌廚：%s，%d 人出力", escapeMD(d.Chef), len(d.Cooks)),
			p.f("⏰ %s收走，沒放食材的人也可以「加湯」盛一碗", tsv(d.Until)), how}, "\n")}
	}
	var lines []string
	if v.PotID != 0 {
		lines = append(lines, fmt.Sprintf("%s **%s**｜%s", v.Dish.Emoji, p.s(v.Dish.Name), p.stewEffect(v.Dish)))
	}
	for _, s := range v.Slots {
		if left := s.Target - s.Amount; left > 0 {
			line := p.f("%s %s還差 **%s** 金的份量", s.Emoji, p.s(s.Name), money(left))
			if s.SpecialName != "" {
				line += p.f("　🌟 %s %s算 %d%%", foodEmojiOf(s), p.s(s.SpecialName), stewpot.Current().SpecialPct)
			}
			lines = append(lines, line)
		}
	}
	return &ui.Embed{Color: Gold, Title: p.f("🍲 %s 想找人一起煮大鍋菜！", escapeMD(v.PlayerName)), Description: strings.Join(append(lines, how), "\n")}
}
