package bot

// 送禮與互助（Go 版新增，2026-11-17）：選一位同群組的玩家，送他一份作物或幫他拔草（2026-11-19 由幫忙澆水改成），雙方都拿少量金幣。

import (
	"context"
	"strconv"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/aid"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/visit"
	"farmgm/internal/services"
)

func (p *Panel) loadAid(ctx context.Context) (any, error) {
	if p.groupID == nil {
		return nil, gameerr.Validationf("送禮與互助需要在 Discord 伺服器中使用（只能幫同一伺服器的成員）。")
	}
	return p.svc().AidOverview(ctx, *p.groupID, p.playerID)
}

func (p *Panel) buildAid(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.AidView)
	c := v.Config
	var target *services.AidTargetView
	for i := range v.Targets {
		if p.aidTarget != nil && v.Targets[i].PlayerID == *p.aidTarget {
			target = &v.Targets[i]
		}
	}
	if target == nil {
		p.aidTarget = nil
	}
	rules := []string{
		p.f("🎁 **送禮**：送普通作物（最多 %d 個、%s 金以內），雙方各得 **%d** 金", c.GiftMaxQuantity, money(c.GiftMaxValue), c.GiftRewardGold),
		p.f("🌿 **幫忙拔草**：對方的作物剩餘時間 **-%d%%**，雙方各得 **%d** 金", aid.WeedGrowPct, c.WeedRewardGold),
		p.f("🔒 雙方都要 **Lv.%d** 以上、農場滿 **%d** 天；同一個人每天各一次", c.MinLevel, c.MinFarmDays),
	}
	today := []string{
		p.f("🎁 送出 %d／%d 份　📥 收到 %d／%d 份", v.GiftSent, c.GiftSendPerDay, v.GiftReceived, c.GiftReceivePerDay),
		p.f("🌿 幫忙拔草 %d／%d 位　🙏 被拔草 %d／%d 次　👍 還能按讚 %d 次", v.WeedSent, c.WeedSendPerDay, v.WeedReceived, aid.WeedReceivePerDay, v.LikesLeft),
	}
	parts := []any{Section{Lines: rules}, Section{Title: p.s("今天（台灣時間 0 點重新計算）"), Lines: today}}
	if v.Blocked != "" {
		parts = append(parts, "⚠️ "+v.Blocked+p.s("。"))
	}
	if target != nil {
		lines := []string{p.f("👤 **%s**（%s）Lv.%d　🌱 %d 格生長中", escapeMD(target.FarmName), escapeMD(p.s(target.Name)), target.Level, target.Growing)}
		if target.Blocked != "" {
			lines = append(lines, "⚠️ "+target.Blocked)
		}
		if target.GiftedToday {
			lines = append(lines, p.s("✅ 今天已經送過禮物給他"))
		}
		if target.WeededToday {
			lines = append(lines, p.s("✅ 今天已經幫他拔過草"))
		} else if target.WeedTaken {
			lines = append(lines, p.s("🌿 今天已經有人幫他拔過草了"))
		}
		parts = append(parts, Section{Title: p.s("選擇的對象"), Lines: lines})
	} else {
		parts = append(parts, p.s("👇 先用第一個選單選一位玩家。"))
	}
	e := &ui.Embed{Title: p.f("🤝 ✦ 送禮與互助｜%s ✦", p.groupName), Color: Green, Description: sections(parts...)}
	e.Footer = p.s("獎勵不算進「淨賺金幣」排行。")

	// 第 1 列：選對象（超過 25 人時選單內翻頁）
	var people []option
	for _, t := range v.Targets {
		desc, emoji := p.f("Lv.%d｜🌱 %d 格生長中", t.Level, t.Growing), "👤"
		var done []string
		if t.GiftedToday {
			done = append(done, p.s("已送禮"))
		}
		if t.WeededToday {
			done = append(done, p.s("已幫忙拔草"))
		} else if t.WeedTaken {
			done = append(done, p.s("已被拔草"))
		}
		switch {
		case t.Blocked != "":
			desc, emoji = p.f("Lv.%d｜還不能互助", t.Level), "🔒"
		case len(done) > 0:
			desc += p.s("｜今天") + strings.Join(done, p.s("、"))
		case t.Growing > 0:
			emoji = "🌿"
		}
		people = append(people, option{t.FarmName, strconv.FormatInt(t.PlayerID, 10), desc + "｜👤 " + t.Name, emoji})
	}
	if len(people) == 0 {
		e.Description += p.s("\n\n這個伺服器還沒有其他玩家。")
	} else {
		shown, page, pages := pagedOptions(people, p.aidTargetPage)
		p.aidTargetPage = page
		selected := ""
		if target != nil {
			selected = strconv.FormatInt(target.PlayerID, 10)
		}
		p.selectMenu(p.s("👥 選擇要送禮或幫忙的玩家…"), shown, func(ctx context.Context, it ui.Interaction, value string) error {
			if turnPage(value, &p.aidTargetPage, pages) {
				p.goTo(ctx, it, "aid", "")
				return nil
			}
			id, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return gameerr.Validationf("找不到這個項目。")
			}
			p.aidTarget, p.aidItemPage = &id, 0
			p.goTo(ctx, it, "aid", "")
			return nil
		}, 0, selected)
	}

	if target != nil {
		victim, name := target.PlayerID, target.FarmName
		// 第 2 列：選要送的作物；選了之後第 3 列出現數量按鈕（2026-12-08 使用者要求，原本固定送上限數量）
		var gifts []option
		limits, names := map[string]int{}, map[string]string{}
		for _, it := range v.Items {
			limits[it.Code], names[it.Code] = it.Limit, p.s(it.Name)
			gifts = append(gifts, option{p.f("送 %s（最多 %d 個）", p.s(it.Name), it.Limit), it.Code,
				p.f("持有 %d 個｜單價 %d 金", it.Quantity, it.UnitPrice), cropEmoji(it.Code)})
		}
		canGift := v.Blocked == "" && target.Blocked == "" && !target.GiftedToday && v.GiftSent < c.GiftSendPerDay
		if canGift && len(gifts) > 0 {
			shown, page, pages := pagedOptions(gifts, p.aidItemPage)
			p.aidItemPage = page
			picked := ""
			if p.picker != nil {
				picked, _ = strings.CutPrefix(p.picker.Key, "gift:")
				if n, ok := limits[picked]; ok { // 持有數量可能變了，每次重算上限
					p.picker.Max, p.picker.Presets = n, giftPresets(n)
				} else {
					p.picker, picked = nil, ""
				}
			}
			p.selectMenu(p.f("🎁 選擇要送給 %s 的作物…", name), shown, func(ctx context.Context, it ui.Interaction, value string) error {
				if turnPage(value, &p.aidItemPage, pages) {
					p.goTo(ctx, it, "aid", "")
					return nil
				}
				p.picker = &Picker{Key: "gift:" + value, Label: p.f("送 %s（最多 %d 個）", names[value], limits[value]), Verb: p.s("送出"),
					Max: limits[value], Presets: giftPresets(limits[value]),
					Run: p.callQty("send_gift", func(ctx context.Context, q int) (services.ActionResult, error) {
						return p.svc().SendGift(ctx, *p.groupID, p.playerID, victim, value, q)
					})}
				p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
				return nil
			}, 1, picked)
			if picked != "" {
				e.Description += p.f("\n\n🎁 要送幾個 **%s** 給 **%s**？用下方按鈕選數量（1～%d 個）。", names[picked], escapeMD(name), limits[picked])
				p.quantityButtons(2)
			}
		} else if canGift {
			e.Description += p.s("\n\n🎁 倉庫裡沒有可以當禮物的作物（只能送普通品質、沒有突變的作物）。")
		}
		// 第 4 列：幫忙拔草
		canWeed := v.Blocked == "" && target.Blocked == "" && !target.WeedTaken && target.Growing > 0 && v.WeedSent < c.WeedSendPerDay
		p.button(p.f("幫 %s 拔草（%d 格）", name, target.Growing), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("help_weed", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().HelpWeed(ctx, *p.groupID, p.playerID, victim)
			}), actOpts{})
			return nil
		}, btn{emoji: "🌿", style: ui.Primary, row: 3, disabled: !canWeed})
		// 按讚（2026-12-25）：幫完忙直接按，不用再進參觀頁；對方關閉參觀時伺服器會說明原因
		farm, like := target.FarmID, p.f("按讚（+%d 金）", v.LikeGold)
		if target.Liked {
			like = p.s("今天已按讚")
		}
		p.button(like, func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("like_farm", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().LikeFarm(ctx, *p.groupID, p.playerID, farm, visit.Kinds[0])
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: visit.KindEmoji[visit.Kinds[0]], style: ui.Success, row: 3, disabled: target.Liked || v.LikesLeft <= 0})
		p.button(p.s("參觀農場"), p.visitPlayer(victim), btn{emoji: "🏡", row: 3})
	} else {
		p.nav(p.s("參觀農場"), "visit", btn{emoji: "🏡", row: 3}) // 還沒選玩家：看清單（2026-12-22 從「更多功能」併進來）
	}
	p.nav(p.s("重新整理"), "aid", btn{emoji: "🔄", row: 4})
	p.nav(p.s("偷菜"), "steal", btn{emoji: "🥷", row: 4})
	p.nav(p.s("群組合作訂單"), "group_order", btn{emoji: "🤝", row: 4}) // 2026-12-06 使用者要求互助這邊也能進
	p.navBack(4)
	return e, nil
}

// giftPresets 送禮的數量按鈕：1、5 與這種作物的上限。
func giftPresets(most int) []int {
	var out []int
	for _, q := range []int{1, 5} {
		if q < most {
			out = append(out, q)
		}
	}
	return append(out, most)
}
