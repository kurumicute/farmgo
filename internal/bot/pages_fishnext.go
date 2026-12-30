package bot

// 結算畫面的下一步（2026-12-30 使用者要求）：
//
//   - ❗ 特殊事件：觀光客、遭遇還沒選時換標題和顏色，拋竿的按鈕變灰；直接按拋竿會先提醒一次，再按一次才略過
//     （玩家反映連按「再釣一次」，按下去那一刻才看到有事件）。
//   - 🧰 使用道具：在釣魚中心、結算畫面直接用船上道具，不用到漁船頁。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/boat"
	"farmgm/internal/services"
)

// EventOrange 有特殊事件要選時的顏色：和四種稀有度的顏色都不一樣。
const EventOrange = 0xFF7A1A

// eventPending 有還沒選的特殊事件（下一竿就沒有了）。
func eventPending(v services.FishingView) bool { return v.Encounter != nil || v.Tourist > 0 }

// eventTitle 有特殊事件要選時的標題，例如「❗ 特殊事件：🐙 章魚猜拳」。
func (p *Panel) eventTitle(v services.FishingView) string {
	name := p.s(boat.EventLabel(boat.EvTourist))
	if v.Encounter != nil {
		name = v.Encounter.Label
	}
	if name == "" {
		return p.s("❗ 特殊事件")
	}
	return p.f("❗ 特殊事件：%s", name)
}

// eventLines 剛發生的隨機事件（直接生效的那種，或觀光客）；沒有時是空字串。
func (p *Panel) eventLines(v services.FishingView) string {
	if v.Event == "" {
		return ""
	}
	return "\n### " + p.s("⚡ 特殊事件") + "\n" + v.Event
}

func skipEventKey(v services.FishingView) string { return fmt.Sprintf("skip_event:%d", v.ID) }

// skippingEvent 已經提醒過一次，再按拋竿就略過事件。
func (p *Panel) skippingEvent(v services.FishingView) bool { return p.confirm == skipEventKey(v) }

// castGuard 拋竿按鈕的處理：有特殊事件還沒選時，第一次按只提醒，畫面和按鈕位置都不變。
func (p *Panel) castGuard(v services.FishingView, cast ui.Handler) ui.Handler {
	if !eventPending(v) || p.skippingEvent(v) {
		return cast
	}
	return func(ctx context.Context, it ui.Interaction) error {
		p.confirm = skipEventKey(v)
		p.fishCache = &v // 釣到的魚和這一竿的說明照樣留著
		p.refresh(ctx, it, p.s("❗ 有特殊事件還沒選！可以先選下面的做法；不要的話，再按一次就釣下一竿。"), nil, p.s("重繪"), time.Time{})
		return nil
	}
}

// castStyle 拋竿按鈕的顏色：有特殊事件還沒選時是灰色。
func (p *Panel) castStyle(v services.FishingView) ui.Style {
	if eventPending(v) && !p.skippingEvent(v) {
		return ui.Secondary
	}
	return ui.Success
}

// ---------- 使用道具 ----------

const useItemPrefix = "item:"

// itemOptions 可以直接用的船上道具。
func (p *Panel) itemOptions(items []services.BoatItemView) []option {
	var out []option
	for _, i := range items {
		emoji, name, _ := strings.Cut(p.s(i.Label), " ")
		out = append(out, option{p.f("使用 %s（剩 %d）", name, i.Have), useItemPrefix + i.Code, i.Desc, emoji})
	}
	return out
}

// itemSelect 結算畫面的「🧰 使用道具」選單：用完留在同一個畫面。
func (p *Panel) itemSelect(v services.FishingView, row int) {
	p.selectMenu(p.s("🧰 使用道具…"), p.itemOptions(v.Usable), func(ctx context.Context, it ui.Interaction, value string) error {
		p.useItemHere(ctx, it, strings.TrimPrefix(value, useItemPrefix), &v)
		return nil
	}, row, "")
}

// useItemHere 在釣魚畫面直接用船上道具；v 是結算畫面（nil = 釣魚中心）。
// 還沒上船之類要先問一下的，換到漁船頁用原本的確認按鈕。
func (p *Panel) useItemHere(ctx context.Context, it ui.Interaction, code string, v *services.FishingView) {
	var r services.ActionResult
	var next services.NextCast
	var err error
	_ = p.cmds.Runner.Do(ctx, func(ctx context.Context) error {
		ctx = i18n.WithLang(ctx, p.lang)
		r, err = Call(ctx, p.cmds.Runner, "use_boat_item", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().UseBoatItem(ctx, p.playerID, code, false)
		})
		if err == nil && !r.Ask && v != nil { // 效果、剩下的道具、魚影（幸運浮標）都可能變了
			next, err = Call(ctx, p.cmds.Runner, "fishing_next", func(ctx context.Context) (services.NextCast, error) {
				return p.svc().FishingNext(ctx, p.playerID)
			})
		}
		return nil
	})
	if err != nil {
		logUnexpected(err, "使用道具失敗", "player", p.playerID, "item", code)
		p.showError(ctx, it, cleanMessage(p.msg(err)))
		return
	}
	p.confirm = ""
	if r.Ask {
		p.Page, p.picker, p.confirm = "boat", nil, "use_item:"+code
		p.refresh(ctx, it, r.Message, nil, p.s("重繪"), time.Time{})
		return
	}
	if v != nil {
		p.setNext(*v, next)
	}
	p.refresh(ctx, it, "✅ "+r.Message, nil, p.s("重繪"), time.Time{})
}

// setNext 結算畫面只換掉和下一竿有關的部分：釣到的魚和這一竿的說明照樣留著（重讀的話，碎片、委託等說明會不見）。
func (p *Panel) setNext(v services.FishingView, next services.NextCast) {
	v.Aim, v.Effects, v.Usable = next.Aim, next.Effects, next.Usable
	p.fishCache = &v
}
