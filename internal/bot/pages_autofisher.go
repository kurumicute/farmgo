package bot

// 子面板：🤖 自動釣魚機（2026-12-21 釣魚深化第 4 批，規則見 game/autofish/modules.go）。
// 狀態、組件（零件＋金幣組裝）、釣魚機的釣點與加速；要決定的事（組裝確認）放最下面貼近按鈕。

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/autofish"
	"farmgm/internal/game/balance"
	"farmgm/internal/services"
)

func (p *Panel) loadAutoFisher(ctx context.Context) (any, error) {
	return p.svc().AutoFisher(ctx, p.playerID)
}

// autoModuleLine 組件清單的一行。
func (p *Panel) autoModuleLine(m services.AutoFishModuleView) string {
	mark := "🔒"
	switch {
	case m.Installed:
		mark = "✅"
	case m.Ready:
		mark = "🔧"
	}
	if m.Installed {
		return p.f("%s **%s**：%s", mark, p.s(m.Label), p.s(m.Desc))
	}
	cost := p.f("💰 %s", money(m.Price))
	for _, part := range m.Parts {
		cost += p.f("　%s %d/%d", p.s(part.Label), part.Have, part.Need)
	}
	return p.f("%s **%s**：%s\n　%s", mark, p.s(m.Label), p.s(m.Desc), cost)
}

// autoModuleLack 還不能組裝的組件差什麼（金幣、零件；導航 II 沒有導航 I 時寫先裝導航 I）。
func (p *Panel) autoModuleLack(v services.AutoFisherView, m services.AutoFishModuleView) string {
	if m.Code == autofish.ModNav2 && !slices.Contains(v.Status.Modules, autofish.ModNav1) {
		return p.s(m.Reason)
	}
	var lacks []string
	if n := m.Price - v.Gold; n > 0 {
		lacks = append(lacks, "💰 "+money(n))
	}
	for _, part := range m.Parts {
		if n := part.Need - part.Have; n > 0 {
			lacks = append(lacks, fmt.Sprintf("%s ×%d", p.s(part.Label), n))
		}
	}
	return p.f("還差 %s", strings.Join(lacks, p.s("、")))
}

func (p *Panel) buildAutoFisher(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.AutoFisherView)
	a := v.Status
	e := &ui.Embed{Title: p.s("🤖 ✦ 自動釣魚機 ✦"), Color: Sea}
	intro := p.f("自己釣魚放進魚簍。裝上組件可以去海上，魚比較貴（釣魚機的海魚只賣 %d%% 價錢）。", autofish.Current().SeaPricePct)
	var mods []string
	for _, m := range v.Modules {
		mods = append(mods, p.autoModuleLine(m))
	}
	sec := []any{intro, Section{Title: p.s("🔧 組件（零件：自己在海岸、出航釣魚時撿，或完成 NPC 訂單拿）"), Lines: mods}}
	if !a.Owned {
		sec = append(sec, p.f("⚠️ 還沒有自動釣魚機：到「🛒 商店」買（%s 金），零件可以先收集。", money(balance.ItemPrice(balance.ToolAutoFisher))))
	} else {
		sec = append(sec, strings.TrimPrefix(autoFishNote(a)+strings.TrimPrefix(autoFishLine(a), "\n"), "\n"))
	}
	if a.LureOnly && len(v.Baits) == 0 { // 身上只有假餌時沒有魚餌可以選（2026-12-22）
		sec = append(sec, p.s("👉 你身上沒有釣魚機能用的魚餌，先到「🛒 釣具商店」買，再回來選。"))
	}
	if code, ok := strings.CutPrefix(p.confirm, "module:"); ok {
		for _, m := range v.Modules {
			if m.Code == code {
				sec = append(sec, p.f("👉 確定組裝 **%s**？要花 💰 %s 和上面列的零件，再按一次「確認組裝」。", p.s(m.Label), money(m.Price)))
			}
		}
	}
	e.Description = runes(sections(sec...), 4000)
	if a.Owned {
		p.autoFisherButtons(v)
	}
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: 0})
	p.navBack(0)
	return e, nil
}

// autoFisherButtons 加速（按兩次確認）、釣點選單、組裝選單與確認按鈕。
func (p *Panel) autoFisherButtons(v services.AutoFisherView) {
	a := v.Status
	if a.NextSpeedMinutes > 0 { // 自動釣魚機加速（2026-11-15，2026-12-21 從釣魚中心搬來）
		label, style := p.f("釣魚機加速（%d 分鐘，%s 金）", a.NextSpeedMinutes, money(a.NextSpeedPrice)), ui.Secondary
		if p.confirm == "auto_fisher_speed" {
			label, style = p.s("確認加速"), ui.Danger
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if p.confirm != "auto_fisher_speed" {
				p.confirm = "auto_fisher_speed"
				p.refresh(ctx, it, p.f("⚠️ 自動釣魚機加速到每 %d 分鐘 1 條需要 %s 金幣（魚餌也會用得比較快），再按一次「確認加速」。",
					a.NextSpeedMinutes, money(a.NextSpeedPrice)), nil, p.s("重繪"), time.Time{})
				return nil
			}
			p.act(ctx, it, p.call("upgrade_auto_fisher_speed", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().UpgradeAutoFisherSpeed(ctx, p.playerID)
			}), actOpts{})
			return nil
		}, btn{emoji: "⚡", row: 0, style: style, disabled: v.Gold < a.NextSpeedPrice})
	} else if a.SpeedLevel > 0 && !strings.HasPrefix(p.confirm, "module:") { // 滿級時留著按鈕說明，不要直接消失（2027-01-01）
		p.button(p.s("釣魚機加速已滿級"), p.noop, btn{emoji: "⚡", row: 0, disabled: true})
	}
	var spots []option
	for _, s := range v.Spots {
		if s.Unlocked && !s.Current {
			spots = append(spots, option{p.f("移到%s", p.s(s.Label)), strconv.Itoa(s.Spot), "", ""})
		}
	}
	p.selectMenu(p.f("📍 釣魚機的釣點：%s（切換…）", p.s(a.SpotLabel)), spots, func(ctx context.Context, it ui.Interaction, value string) error {
		spot, err := strconv.Atoi(value)
		if err != nil {
			return err
		}
		p.act(ctx, it, p.call("set_auto_fish_spot", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().SetAutoFishSpot(ctx, p.playerID, spot)
		}), actOpts{})
		return nil
	}, 1, "")
	// 還沒裝的組件都列出來：以前只列現在就能組裝的，裝完導航 II 金幣或零件不夠時整個選單會不見（2027-01-01 玩家反映）
	var modules []option
	lack := map[string]string{} // 還不能組裝的組件差什麼
	for _, m := range v.Modules {
		if m.Installed {
			continue
		}
		o := option{p.f("組裝%s（%s 金）", p.s(m.Label), money(m.Price)), m.Code, runes(p.s(m.Desc), 100), "🔧"}
		if !m.Ready {
			lack[m.Code] = p.autoModuleLack(v, m)
			o.desc, o.emoji = runes(lack[m.Code], 100), "🔒"
		}
		modules = append(modules, o)
	}
	if len(v.Baits) > 0 || a.Bait != "" { // 釣魚機自己的魚餌（2026-12-22）：手動換貴的魚餌、假餌時不受影響
		baits := []option{{p.s("跟著我裝備的魚餌"), "equipped", "", "🎣"}}
		current := "equipped"
		for _, b := range v.Baits {
			baits = append(baits, option{p.s(b.Name), b.Code, p.f("持有 %d", b.Have), b.Emoji})
			if b.Current {
				current = b.Code
			}
		}
		p.selectMenu(p.s("🪱 釣魚機用哪種魚餌…"), baits, func(ctx context.Context, it ui.Interaction, code string) error {
			if code == "equipped" {
				code = ""
			}
			p.act(ctx, it, p.call("set_auto_fish_bait", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().SetAutoFishBait(ctx, p.playerID, code)
			}), actOpts{})
			return nil
		}, 3, current)
	}
	selected, _ := strings.CutPrefix(p.confirm, "module:")
	p.selectMenu(p.s("🔧 組裝組件…"), modules, func(ctx context.Context, it ui.Interaction, code string) error {
		if why := lack[code]; why != "" {
			p.confirm = ""
			p.refresh(ctx, it, p.f("🔒 還不能組裝%s：%s", p.s(autofish.ModuleLabel(code)), why), nil, p.s("重繪"), time.Time{})
			return nil
		}
		p.confirm = "module:" + code
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, 2, selected)
	if selected != "" && strings.HasPrefix(p.confirm, "module:") {
		p.button(p.s("確認組裝"), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("assemble_auto_fish_module", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().AssembleAutoFishModule(ctx, p.playerID, selected)
			}), actOpts{})
			return nil
		}, btn{emoji: "🔧", style: ui.Danger, row: 4})
		p.button(p.s("取消"), func(ctx context.Context, it ui.Interaction) error {
			p.confirm = ""
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}, btn{emoji: "✖️", row: 4})
	}
}
