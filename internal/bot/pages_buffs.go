package bot

// 增益總表（使用者要求，2026-12-25；數字見 services/buffs.go），從農業學院頁打開。
// 預設列出所有種類的合計；選一類再看每個加成是從哪裡來的。

import (
	"context"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/services"
)

func (p *Panel) loadBuffs(ctx context.Context) (any, error) {
	return p.svc().BuffSummary(ctx, p.playerID)
}

// buffSources 一種加成的來源，例如「溫室 Lv.3 -15%、灑水器 -10%（2 小時後結束）」。
func (p *Panel) buffSources(l services.BuffLine) string {
	parts := make([]string, len(l.Sources))
	for i, s := range l.Sources {
		parts[i] = strings.TrimSpace(s.Name + " " + s.Value)
		if s.Until != nil {
			parts[i] += p.f("（%s結束）", ts(s.Until))
		}
	}
	return strings.Join(parts, p.s("、"))
}

func (p *Panel) buildBuffs(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.BuffSummary)
	e := &ui.Embed{Title: p.s("📊 ✦ 增益總表 ✦"), Color: Teal}
	opts := []option{{p.s("全部（只看合計）"), "all", p.s("所有加成加總後的數字"), "📊"}}
	sel := "all"
	for _, g := range v.Groups {
		if g.Code == p.buffGroup && len(g.Lines) > 0 {
			sel = g.Code
		}
	}
	parts := []any{p.s("現在生效的所有加成，數字是加總後遊戲實際套用的。")}
	var none []string
	for _, g := range v.Groups {
		name := g.Emoji + " " + g.Name
		if len(g.Lines) == 0 {
			none = append(none, name)
			continue
		}
		opts = append(opts, option{g.Name, g.Code, p.f("%d 種加成，看從哪裡來", len(g.Lines)), g.Emoji})
		if sel != "all" && sel != g.Code {
			continue
		}
		var lines []string
		for _, l := range g.Lines {
			line := l.Label + "　**" + l.Total + "**"
			if sel != "all" { // 選了一類：每種加成寫出來源與適用範圍
				line += "\n　" + p.buffSources(l)
				if l.Note != "" {
					line += "\n　*" + l.Note + "*"
				}
			}
			lines = append(lines, line)
		}
		parts = append(parts, Section{Title: name, Lines: lines})
	}
	if sel == "all" && len(none) > 0 {
		parts = append(parts, p.s("還沒有加成：")+strings.Join(none, p.s("、")))
	}
	e.Description = runes(sections(parts...), 4000)
	if sel == "all" {
		e.Footer = p.s("👇 選一類，看每個加成是從哪裡來的")
	}
	p.selectMenu(p.s("📊 選擇要看的種類…"), opts, func(ctx context.Context, it ui.Interaction, val string) error {
		p.buffGroup = val
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, 0, sel)
	p.nav(p.s("回學院"), "academy", btn{emoji: "🎓", row: 1})
	p.navBack(1)
	return e, nil
}
