package bot

// 自動播種機-改設定頁（2026-12-19 使用者要求，仿照自動販售機設定頁）：
//   - 第 1 列：勾選要種的作物（有種子的作物；特殊種子和背包的一般種子都只種有勾選的）。
//   - 第 2 列：鎖定的特殊種子，勾選後解除鎖定。鎖定要到種子庫選種子按「🔒 播種機不種這顆」。
//   - 兩個選單超過 25 項時分頁（2026-12-29 玩家反映選不到第 26 種以後的作物），每一頁的勾選分開儲存，不會動到別頁。

import (
	"context"
	"strconv"
	"strings"

	"farmgm/internal/bot/ui"
	"farmgm/internal/services"
)

func (p *Panel) loadAutoPlanter(ctx context.Context) (any, error) {
	return p.svc().AutoPlanter(ctx, p.playerID)
}

// autoPlanterSummary 要種的作物與鎖定的種子數（背包頁與設定頁共用）。
func (p *Panel) autoPlanterSummary(v services.AutoPlanterView) string {
	var picked []string
	for _, o := range v.Options {
		if o.Selected {
			picked = append(picked, p.s(o.Name))
		}
	}
	text := p.s("種：") + p.s("全部")
	if !v.All {
		text = p.s("種：") + strings.Join(picked, p.s("、"))
	}
	if !v.Enabled {
		text += p.s("（目前停用）")
	}
	text = runes(text, 700)
	if len(v.Locked) > 0 {
		text += "\n" + p.f("🔒 鎖定 %d 顆特殊種子（不會被種下）", len(v.Locked))
	}
	return text
}

func (p *Panel) buildAutoPlanter(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.AutoPlanterView)
	e := &ui.Embed{Title: p.s("🤖 ✦ 自動播種機-改設定 ✦"), Color: Blue,
		Description: p.s("農田空滿 1 小時後，自動播種機-改先隨機種種子庫的特殊種子，不夠的空地再用背包的一般種子。") + "\n" +
			p.s("👇 第 1 個選單勾選要種的作物，沒勾選的作物不會種（特殊種子和一般種子都一樣）。") + "\n" +
			p.s("🔒 想留著育苗、雜交的種子，到「🌰 種子庫」選那顆種子按「播種機不種這顆」。")}
	if !v.Owned {
		e.AddField(p.s("🤖 自動播種機-改"), p.s("你還沒有自動播種機-改。買了自動播種機之後，可以在商店購買這個升級。"), false)
		p.nav(p.s("返回背包"), "backpack", btn{emoji: "↩️", row: 0})
		return e, nil
	}
	e.AddField(p.s("🧾 目前設定"), p.autoPlanterSummary(v), false)
	if len(v.Locked) > 0 {
		lines := make([]string, 0, min(len(v.Locked), 15))
		for _, s := range v.Locked[:min(len(v.Locked), 15)] {
			lines = append(lines, "🔒 "+seedLine(s))
		}
		if len(v.Locked) > 15 {
			lines = append(lines, p.f("…還有 %d 顆", len(v.Locked)-15))
		}
		e.AddField(p.s("🔒 鎖定的特殊種子"), runes(strings.Join(lines, "\n"), 1000), false)
	}

	// 第 1 列：要種的作物（這一頁沒勾選的就不種，其他頁照原本的設定；有分頁時可以把一整頁都取消）
	opts, cropPage, cropPages := pageOf(v.Options, p.planterPage)
	p.planterPage = cropPage
	if len(opts) > 0 {
		shown := make([]string, len(opts))
		for i, o := range opts {
			shown[i] = o.Code
		}
		holder := p.s("🌱 勾選自動播種機-改要種的作物（可複選）…")
		if cropPages > 1 {
			holder = p.f("🌱 勾選要種的作物（可複選，第 %d/%d 頁）…", cropPage+1, cropPages)
			e.AddField(p.s("📄 作物分頁"), p.f("共 %d 種作物，分成 %d 頁，按下方「作物下一頁」看其他的。每一頁的勾選分開儲存，不會動到別頁。",
				len(v.Options), cropPages), false)
		}
		sel := &ui.Select{Placeholder: holder, Row: 0, MinValues: 1, MaxValues: len(opts), AllowNone: cropPages > 1,
			OnSelectMany: func(ctx context.Context, it ui.Interaction, values []string) error {
				p.act(ctx, it, p.call("set_auto_planter_crops", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().SetAutoPlanterCrops(ctx, p.playerID, values, shown)
				}), actOpts{})
				return nil
			}}
		for _, o := range opts {
			sel.Options = append(sel.Options, ui.SelectOption{Label: p.s(o.Name), Value: o.Code, Emoji: cropEmoji(o.Code), Default: o.Selected})
		}
		p.add(sel)
	} else {
		e.AddField(p.s("🌱 要種的作物"), p.s("背包和種子庫目前都沒有種子。有種子之後這裡會列出可以選的作物。"), false)
	}

	// 第 2 列：解除鎖定
	locked, lockPage, lockPages := pageOf(v.Locked, p.planterLockPage)
	p.planterLockPage = lockPage
	if len(locked) > 0 {
		holder := p.s("🔓 勾選要解除鎖定的種子（可複選）…")
		if lockPages > 1 {
			holder = p.f("🔓 勾選要解除鎖定的種子（可複選，第 %d/%d 頁）…", lockPage+1, lockPages)
		}
		sel := &ui.Select{Placeholder: holder, Row: 1, MinValues: 1, MaxValues: len(locked),
			OnSelectMany: func(ctx context.Context, it ui.Interaction, values []string) error {
				ids := make([]int64, 0, len(values))
				for _, x := range values {
					if id, err := strconv.ParseInt(x, 10, 64); err == nil {
						ids = append(ids, id)
					}
				}
				p.act(ctx, it, p.call("set_planter_seed_lock", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().SetAutoPlanterSeedLock(ctx, p.playerID, ids, false)
				}), actOpts{})
				return nil
			}}
		for _, s := range locked {
			sel.Options = append(sel.Options, ui.SelectOption{Label: cut(s.Label(), 100), Value: strconv.FormatInt(s.ID, 10),
				Description: cut(s.Genes.Text(), 100), Emoji: cropEmoji(s.CropCode)})
		}
		p.add(sel)
	}

	p.pageButtons(p.s("作物"), &p.planterPage, cropPages, 2, "auto_planter")
	p.pageButtons(p.s("鎖定種子"), &p.planterLockPage, lockPages, 2, "auto_planter")
	p.nav(p.s("種子庫"), "lab_seeds", btn{emoji: "🌰", row: 3})
	p.nav(p.s("返回背包"), "backpack", btn{emoji: "↩️", row: 3})
	p.navBack(3)
	return e, nil
}
