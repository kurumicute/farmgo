package bot

// 參觀農場＋按讚（Go 版新增，2026-12-04；規則見 game/visit、services/visit.go）。
//   - 「visit」：參觀清單（人氣高的在前、分頁、搜尋名字、隨機參觀）與自己的開放設定。
//   - 「visit_farm」：完整農田圖（擺設、主題、寵物）＋三種反應按鈕；圖片在交易外產生。

import (
	"context"
	"strconv"
	"strings"

	"farmgm/i18n"
	"farmgm/internal/bot/farmimage"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/visit"
	"farmgm/internal/services"
)

func (p *Panel) loadVisit(ctx context.Context) (any, error) {
	if p.groupID == nil {
		return nil, gameerr.Validationf("參觀農場需要在 Discord 伺服器中使用（只能參觀同一伺服器的成員）。")
	}
	return p.svc().VisitList(ctx, *p.groupID, p.playerID, p.visitPage+1, p.visitQuery)
}

func (p *Panel) buildVisit(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.VisitList)
	p.visitPage = v.Page - 1
	cfg := visit.Current()
	var rows []string
	for i, x := range v.Entries {
		badge := ""
		if x.Badge != "" {
			badge = x.Badge + " "
		}
		rows = append(rows, p.f("`%2d` %s**%s**（%s）Lv.%d　❤️ %d", (v.Page-1)*visit.PageSize+i+1, badge,
			escapeMD(x.FarmName), escapeMD(p.s(x.PlayerName)), x.Level, x.Popularity))
	}
	list := p.s("沒有可以參觀的農場。")
	if len(rows) > 0 {
		list = strings.Join(rows, "\n")
	}
	if v.Query != "" {
		list = p.f("🔍 搜尋「%s」：%d 座農場\n", escapeMD(v.Query), v.Total) + list
	}
	rules := []string{
		p.f("👍 讚／🌸 好漂亮／🤩 好強：都算 1 個人氣；每天最多 **%d** 次，同一座農場每天一次，每次你得到 **%d** 金", cfg.LikesPerDay, cfg.LikeGold),
		p.f("🔒 農場 **Lv.%d** 以上、建立滿 **%d** 天才能按讚；被讚的人只加人氣，不給金幣", cfg.MinLevel, cfg.MinDays),
		p.f("💖 每週一頒發上週各伺服器人氣第 1 名名牌「人氣王」（至少 %d 人按讚）", cfg.KingMinLikers),
	}
	open := p.s("🏡 開放參觀中")
	if v.Hidden {
		open = p.s("🔒 已關閉參觀（別人看不到你的農場）")
	}
	status := p.f("❤️ 我的人氣 **%d**｜%s", v.MyPopularity, open)
	if v.CanLike != "" {
		status += "\n⚠️ " + services.LikeNotAllowed(i18n.WithLang(context.Background(), p.lang), v.CanLike)
	} else {
		status += p.f("\n👍 今天還能按讚 **%d** 次", v.LikesLeft)
	}
	e := &ui.Embed{Title: p.f("🏡 ✦ 參觀農場｜%s ✦", p.groupName), Color: Green,
		Description: sections(Section{Title: p.s("規則"), Lines: rules}, Section{Title: p.f("清單（第 %d/%d 頁）", v.Page, v.Pages), Lines: []string{list}}),
		Footer:      p.s("參觀得到的金幣不算進「淨賺金幣」排行。")}
	// 自己的狀態（下一步要做什麼）放在最下面，緊貼按鈕
	e.Description += "\n" + Line + "\n" + status

	var options []option
	for _, x := range v.Entries {
		options = append(options, option{cut(x.FarmName, 80), strconv.FormatInt(x.FarmID, 10),
			cut(p.f("%s｜Lv.%d｜❤️ %d", p.s(x.PlayerName), x.Level, x.Popularity), 100), "🏡"})
	}
	if len(options) > 0 {
		p.selectMenu(p.s("👀 選一座農場參觀…"), options, func(ctx context.Context, it ui.Interaction, value string) error {
			id, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return gameerr.NotFoundf("找不到這座農場。")
			}
			p.visitFarm = &id
			p.goTo(ctx, it, "visit_farm", "")
			return nil
		}, 0, "")
	}
	p.button(p.s("隨機參觀"), p.visitRandom, btn{emoji: "🎲", style: ui.Success, row: 1})
	p.button(p.s("搜尋名字"), func(ctx context.Context, it ui.Interaction) error {
		return it.SendModal(ctx, &ui.Modal{
			Title:  p.s("搜尋農場"),
			Inputs: []ui.TextInput{{Label: p.s("農場名稱或玩家名稱（留空 = 全部）"), Default: v.Query, MaxLength: 32}},
			OnSubmit: func(ctx context.Context, mit ui.Interaction, values []string) error {
				p.visitQuery, p.visitPage = strings.TrimSpace(first(values)), 0
				p.goTo(ctx, mit, "visit", "")
				return nil
			},
		})
	}, btn{emoji: "🔍", row: 1})
	label, emoji := p.s("關閉參觀"), "🔒"
	if v.Hidden {
		label, emoji = p.s("開放參觀"), "🏡"
	}
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("set_visit_hidden", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().SetVisitHidden(ctx, p.playerID, !v.Hidden)
		}), actOpts{noProgress: true})
		return nil
	}, btn{emoji: emoji, row: 1})
	p.pageButtons("", &p.visitPage, v.Pages, 2, "visit")
	p.navBack(3)
	return e, nil
}

type visitData struct{ v services.VisitView }

func (p *Panel) loadVisitFarm(ctx context.Context) (any, error) {
	if p.groupID == nil || p.visitFarm == nil {
		return nil, gameerr.Validationf("先從參觀清單選一座農場。")
	}
	v, err := p.svc().VisitFarm(ctx, *p.groupID, p.playerID, *p.visitFarm)
	if err != nil {
		return nil, err
	}
	return visitData{v: v}, nil
}

func (p *Panel) buildVisitFarm(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(visitData)
	v, st := d.v, d.v.Status
	name := escapeMD(st.Name)
	if v.Badge != "" {
		name = v.Badge + " " + name
	}
	lines := []string{p.f("👤 %s　Lv.%d　❤️ 人氣 **%d**", escapeMD(p.s(st.PlayerName)), st.Level, v.Popularity)}
	if st.Title != nil && *st.Title != "" {
		lines = append(lines, p.f("🎖️ 稱號：%s", p.s(*st.Title)))
	}
	lines = append(lines, p.f("🌱 生長中 %d 格｜🌾 成熟 %d 格｜⬜ 空地 %d 格", st.GrowingPlots(), st.ReadyPlots(), st.EmptyPlots()))
	var status string
	switch {
	case v.CanLike != "":
		status = "⚠️ " + services.LikeNotAllowed(i18n.WithLang(context.Background(), p.lang), v.CanLike)
	case v.LikedKind != "":
		status = p.f("✅ 今天已經送出 %s %s", visit.KindEmoji[v.LikedKind], p.s(visit.KindNames[v.LikedKind]))
	case v.LikesLeft <= 0:
		status = p.s("今天的按讚次數用完了，明天再來")
	default:
		status = p.f("👇 選一個反應送給他（今天還能按 %d 次，每次 +%d 金）", v.LikesLeft, v.LikeGold)
	}
	e := &ui.Embed{Title: p.f("🏡 參觀：%s", name), Color: Green, Description: strings.Join(lines, "\n") + "\n" + Line + "\n" + status}
	p.attachImage(e, p.visitImage(st)) // 圖片在交易外產生；完整農田圖（擺設、主題、寵物），畫面相同時用快取
	can := v.CanLike == "" && v.LikedKind == "" && v.LikesLeft > 0
	for _, kind := range visit.Kinds {
		kind := kind
		p.button(p.s(visit.KindNames[kind]), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("like_farm", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().LikeFarm(ctx, *p.groupID, p.playerID, *p.visitFarm, kind)
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: visit.KindEmoji[kind], style: ui.Success, row: 0, disabled: !can})
	}
	p.nav(p.s("送禮互助"), "aid", btn{emoji: "🤝", row: 1})
	p.button(p.s("下一座（隨機）"), p.visitRandom, btn{emoji: "🎲", row: 1})
	p.nav(p.s("回參觀清單"), "visit", btn{emoji: "📋", row: 1})
	p.navBack(1)
	return e, nil
}

// visitRandom 隨機參觀一座最近有上線的農場。
func (p *Panel) visitRandom(ctx context.Context, it ui.Interaction) error {
	return p.visitBy(ctx, it, "visit_random", func(ctx context.Context, groupID int64) (int64, error) {
		return p.svc().VisitRandom(ctx, groupID, p.playerID)
	})
}

// visitPlayer 從偷菜頁、送禮互助頁直接參觀這位玩家的農場。
func (p *Panel) visitPlayer(target int64) ui.Handler {
	return func(ctx context.Context, it ui.Interaction) error {
		return p.visitBy(ctx, it, "visit_player", func(ctx context.Context, groupID int64) (int64, error) {
			return p.svc().VisitFarmOf(ctx, groupID, p.playerID, target)
		})
	}
}

// visitBy 找出要參觀的農場，再切到參觀頁。
func (p *Panel) visitBy(ctx context.Context, it ui.Interaction, name string, find func(context.Context, int64) (int64, error)) error {
	if p.groupID == nil {
		return gameerr.Validationf("參觀農場需要在 Discord 伺服器中使用（只能參觀同一伺服器的成員）。")
	}
	groupID := *p.groupID
	id, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, name, func(ctx context.Context) (int64, error) {
		return find(ctx, groupID)
	})
	if err != nil {
		logUnexpected(err, "參觀失敗", "player", p.playerID, "op", name)
		p.showError(ctx, it, cleanMessage(p.msg(err)))
		return nil
	}
	p.visitFarm = &id
	p.goTo(ctx, it, "visit_farm", "")
	return nil
}

// visitImage 參觀用的農田圖（很多人看同一座農場時用快取，見 farmimage.FarmPNGForVisit）。
func (p *Panel) visitImage(st services.FarmStatus) []byte {
	return p.image(p.s("農田"), func() ([]byte, error) { return farmimage.FarmPNGForVisit(st) })
}
