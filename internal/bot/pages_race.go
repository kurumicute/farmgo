package bot

// 動物競賽（Go 版新增，2026-12-10；規則見 game/race，服務見 services/race.go）。
// 面板不提供直播（人多時每 10 秒更新會卡住 Bot）：直播期間只顯示「正在官方群組直播中、約幾點公布」，
// 公布之後才顯示名次與派彩。直播只在官方群組的頻道（discordio/race_broadcast.go）。

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	racing "farmgm/internal/game/race"
	"farmgm/internal/game/weather"
	"farmgm/internal/services"
)

func (p *Panel) loadRace(ctx context.Context) (any, error) {
	return p.svc().RaceStatus(ctx, p.playerID)
}

func (p *Panel) raceKind(kind string) string {
	k := racing.Kinds[kind]
	return k.Emoji + " " + p.s(k.Name)
}

func (p *Panel) raceStyle(style string) string {
	st := racing.Styles[style]
	return st.Emoji + " " + p.s(st.Name)
}

func racePct(bp int) string { return fmt.Sprintf("%.1f%%", float64(bp)/100) }

func (p *Panel) raceLaneName(l services.RaceLane) string {
	return racing.LaneMark(l.Lane) + " " + racing.Kinds[l.Kind].Emoji + " " + escapeMD(p.raceName(l))
}

// raceName 選手的名字：NPC 的名字會翻譯，玩家取的照原樣。
func (p *Panel) raceName(l services.RaceLane) string {
	if l.NPC {
		return p.s(l.Name)
	}
	return l.Name
}

// raceRacerLines 自己的選手。
func (p *Panel) raceRacerLines(c *racing.Config, r *services.RaceRacer) []string {
	stat := func(code string) string {
		v, pot := r.Stats.Get(code), r.Pot.Get(code)
		return p.f("%s %d／%d　%s", p.s(racing.StatNames[code]), v, pot, bar(v, max(pot, 1), 10))
	}
	gear := []string{}
	for _, g := range racing.GearOrder {
		if n := r.Gear[g]; n > 0 {
			gear = append(gear, p.f("%s ×%d 場", racing.Gears[g].Emoji, n))
		}
	}
	gearText := p.s("沒有")
	if len(gear) > 0 {
		gearText = strings.Join(gear, "　")
	}
	auto := []string{}
	if r.AutoEntries > 0 {
		auto = append(auto, p.f("🔁 自動報名：接下來 %d 期（每期 %s 金，金幣不夠就跳過）", r.AutoEntries, money(c.EntryFee)))
	}
	return append([]string{
		p.f("**%s「%s」**　跑法 %s", p.raceKind(r.Kind), escapeMD(r.Name), p.raceStyle(r.Style)),
		stat(racing.StatSpeed), stat(racing.StatStamina), stat(racing.StatBurst),
		p.f("❤️ 狀態 %d／100（每天 -%d，餵作物可以補）　🧰 裝備 %s", r.Condition, c.DecayPerDay, gearText),
		p.f("🏁 已跑 %d／%d 場　🏆 %d／%d／%d　🎟️ 訓練券 %d", r.Races, c.RetireRaces, r.Trophies[0], r.Trophies[1], r.Trophies[2], r.Tickets),
		p.f("🏋️ 下一次訓練 %s 金（今天已付費訓練 %d 次，前 %d 次原價、之後每次 ×2）", money(r.NextFee), r.TrainToday, c.TrainFree),
	}, auto...)
}

// raceHeatLines 一組的選手（公布後依名次，否則依編號）。
func (p *Panel) raceHeatLines(h services.RaceHeat, showOdds bool) []string {
	lanes := h.Lanes
	if h.Settled {
		sorted := make([]services.RaceLane, len(lanes))
		copy(sorted, lanes)
		for i := range sorted {
			for j := i + 1; j < len(sorted); j++ {
				if sorted[j].Rank < sorted[i].Rank {
					sorted[i], sorted[j] = sorted[j], sorted[i]
				}
			}
		}
		lanes = sorted
	}
	var out []string
	for _, l := range lanes {
		line := p.raceLaneName(l) + p.f("（%s）", escapeMD(cut(l.Owner, 12)))
		if h.Settled && l.Rank > 0 {
			line = medalOr(l.Rank, fmt.Sprintf("`%d.`", l.Rank)) + " " + line
			if l.Rank == 1 && l.Margin != "" {
				line += "　" + p.f("領先 %s", p.s(racing.MarginText(l.Margin)))
			}
			if l.Prize > 0 {
				line += "　" + p.f("💰 獎金 %s", money(int(l.Prize)))
			}
		}
		if showOdds {
			line += "　" + p.f("%s　勝率 %s　前三 %s　被押 %s", p.raceStyle(l.Style), racePct(l.WinBP), racePct(l.Top3BP), money(int(l.BetTotal)))
		}
		if l.Mine {
			line += "　" + p.s("⭐ 你的")
		}
		out = append(out, line)
	}
	return out
}

// raceMeetTitle 「第 12 期・中距離 2,000m・☀️ 晴天」
func (p *Panel) raceMeetTitle(m *services.RaceMeet) string {
	t := p.f("第 %d 期", m.ID)
	if d, ok := racing.Distances[m.Distance]; ok {
		t += p.f("・%s %sm", p.s(d.Name), money(d.Meters))
	}
	if k, ok := weather.Kinds[m.Weather]; ok {
		t += "・" + k.Emoji + " " + p.s(k.Name)
	}
	return t
}

func (p *Panel) raceBetLines(m *services.RaceMeet) []string {
	var out []string
	for _, b := range m.MyBets {
		line := p.f("%s 組 %s %s：押 %s", racing.HeatLetter(b.HeatNo), racing.LaneMark(b.Lane), escapeMD(b.Name), money(int(b.Amount)))
		switch {
		case b.Payout == nil:
			line += p.s("（等待公布）")
		case *b.Payout > 0:
			line += p.f("　→ 第 %d 名，拿回 **%s**（%.2f 倍）", b.Rank, money(int(*b.Payout)), float64(*b.Payout)/float64(b.Amount))
		default:
			line += p.f("　→ 第 %d 名，沒有拿回", b.Rank)
		}
		out = append(out, line)
	}
	return out
}

func (p *Panel) raceSelectedHeat(m *services.RaceMeet) *services.RaceHeat {
	if m == nil || len(m.Heats) == 0 {
		return nil
	}
	for i := range m.Heats {
		if m.Heats[i].No == p.raceHeat {
			return &m.Heats[i]
		}
	}
	for i := range m.Heats { // 預設：自己的選手所在的組
		for _, l := range m.Heats[i].Lanes {
			if l.Mine {
				return &m.Heats[i]
			}
		}
	}
	return &m.Heats[0]
}

func (p *Panel) buildRace(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(*services.RaceStatus)
	c := racing.Current()
	e := &ui.Embed{Title: p.s("🏇 ✦ 動物競賽 ✦"), Color: Gold}
	intro := p.f("養一隻選手、訓練、報名比賽；其他玩家可以押你的選手跑進前三名。每 %d 天一期，比賽在官方群組的頻道直播，結束後才公布名次。", c.CycleDays)
	if !c.AutoSchedule { // 只有管理員排的期別（2026-12-10）
		intro = p.s("養一隻選手、訓練、報名比賽；其他玩家可以押你的選手跑進前三名。比賽時間由官方公布，在官方群組的頻道直播，結束後才公布名次。")
	}
	if !v.Enabled {
		e.Description = p.s("動物競賽目前暫停中。")
		p.navBack(0)
		return e, nil
	}
	if v.Level < v.MinLevel {
		e.Description = intro + "\n\n" + p.f("🔒 農場 Lv.%d 以上才開放（目前 Lv.%d）。", v.MinLevel, v.Level)
		p.navBack(0)
		return e, nil
	}
	var parts []any
	parts = append(parts, intro)
	if v.Racer != nil {
		parts = append(parts, Section{Title: p.s("🐾 我的選手"), Lines: p.raceRacerLines(c, v.Racer)})
	} else {
		line := p.f("還沒有選手。一隻 %s 金，能力從 0 開始練，潛力（每項上限）隨機 %d～%d。", money(v.NextPrice), c.PotentialMin, c.PotentialMax)
		if v.NextPotentialPlus > 0 {
			line += p.f("名人堂有 %d 隻，新選手潛力 +%d。", v.Retired, v.NextPotentialPlus)
		}
		parts = append(parts, Section{Title: p.s("🐾 我的選手"), Lines: []string{line}})
	}
	if last := v.Last; last != nil && last.Status == "finished" && (v.Meet == nil || v.Meet.Status == "entry") {
		var lines []string
		for _, h := range last.Heats {
			lines = append(lines, p.f("**%s 組**", racing.HeatLetter(h.No)))
			hl := p.raceHeatLines(h, false)
			lines = append(lines, hl[:min(3, len(hl))]...)
		}
		lines = append(lines, p.raceBetLines(last)...)
		parts = append(parts, Section{Title: p.s("🏆 上一期成績") + "（" + p.raceMeetTitle(last) + "）", Lines: lines})
	}

	m := v.Meet
	heat := p.raceSelectedHeat(m)
	var now []string // 限時的狀態放在最下面，貼近按鈕
	switch {
	case m == nil && v.NextStart != nil:
		now = append(now, p.f("📅 下一期 %s 開放報名。", ts(v.NextStart, "f")))
	case m == nil:
		now = append(now, p.s("下一期準備中，稍後再來看看。"))
	case m.Status == "entry":
		if c.NPCFill > 0 {
			now = append(now, p.f("📝 **第 %d 期報名中**，%s 截止（已報名 %d 隻，不夠時由 NPC 選手補滿）", m.ID, ts(&m.Times.EntryClose), m.Entrants))
		} else {
			now = append(now, p.f("📝 **第 %d 期報名中**，%s 截止（已報名 %d 隻，至少 %d 隻才開賽）", m.ID, ts(&m.Times.EntryClose), m.Entrants, c.HeatMin))
		}
		if m.MyEntry {
			now = append(now, p.s("✅ 你的選手已經報名。能力、狀態、裝備、跑法在報名截止時鎖定。"))
		}
		now = append(now, p.f("📅 下注 %s～%s，開跑 %s", ts(&m.Times.EntryClose, "f"), ts(&m.Times.BetClose, "f"), ts(&m.Times.RaceAt, "f")))
	default:
		now = append(now, p.f("**%s**", p.raceMeetTitle(m)))
		if heat != nil {
			showOdds := !heat.Settled
			lines := p.raceHeatLines(*heat, showOdds)
			title := p.f("%s 組　開跑 %s　獎池 %s 金", racing.HeatLetter(heat.No), ts(&heat.StartAt, "t"), money(int(heat.Pool)))
			parts = append(parts, Section{Title: title, Lines: lines})
			if heat.Settled {
				parts = append(parts, p.f("💰 押中的人 %d 位，派出 %s 金；🔥 銷毀 %s 金", heat.Winners, money(int(heat.Paid)), money(int(heat.Burned))))
			}
		}
		if bets := p.raceBetLines(m); len(bets) > 0 {
			parts = append(parts, Section{Title: p.f("🎫 我的下注（這一期 %s／%s 金）", money(int(m.MyBetTotal)), money(c.BetMaxPerMet)), Lines: bets})
		}
		switch {
		case m.Status == "betting" && time.Now().Before(m.Times.BetClose):
			now = append(now, p.f("🎫 **下注中**，%s 截止。押選手跑進前三名：押中第 1／2／3 名至少拿回 %d%%／%d%%／%d%%，再分其他人押錯的錢。",
				ts(&m.Times.BetClose), c.MinMult[0], c.MinMult[1], c.MinMult[2]))
			now = append(now, p.f("🏁 %s 起各組依序開跑（每組間隔 %d 分鐘）", ts(&m.Times.RaceAt, "t"), int(m.Times.HeatGap/time.Minute)))
		case m.LiveHeat != nil:
			now = append(now, p.f("🔴 **%s 組正在官方群組直播中**，約 %s 公布結果。面板不提供直播，結束後才公布名次。",
				racing.HeatLetter(m.LiveHeat.No), ts(&m.LiveHeat.RevealAt, "t")))
		case m.NextHeat != nil:
			now = append(now, p.f("⏳ 下注已截止。%s 組 %s 開跑，在官方群組的頻道直播。", racing.HeatLetter(m.NextHeat.No), ts(&m.NextHeat.StartAt, "t")))
		default:
			now = append(now, p.s("⏳ 成績整理中，稍後公布。"))
		}
	}
	if m != nil && (m.MyEntry || len(m.MyBets) > 0) && m.Status != "finished" && m.Status != "canceled" {
		now = append(now, p.s("🔔 想在開跑前 5 分鐘收到私訊：「更多功能 → 🔔 提醒設定」勾選「🏇 動物競賽開跑」。"))
	}
	parts = append(parts, Section{Title: p.s("📅 本期"), Lines: now})
	e.Description = runes(sections(parts...), 4000)
	e.Footer = p.f("💳 金幣 %s｜🛡️ 保底基金 %s 金", money(v.Gold), money(int(v.Fund)))

	// ---- 元件 ----
	// 第 0 列：選組（下注、直播、公布）
	if m != nil && len(m.Heats) > 1 {
		var opts []option
		for _, h := range m.Heats {
			desc := p.f("%d 隻　獎池 %s 金", len(h.Lanes), money(int(h.Pool)))
			if h.Settled {
				desc = p.s("已公布")
			}
			opts = append(opts, option{p.f("%s 組", racing.HeatLetter(h.No)), strconv.Itoa(h.No), desc, "🏇"})
		}
		sel := ""
		if heat != nil {
			sel = strconv.Itoa(heat.No)
		}
		p.selectMenu(p.s("🏇 選擇組別…"), opts, func(ctx context.Context, it ui.Interaction, val string) error {
			p.raceHeat, _ = strconv.Atoi(val)
			p.confirm = ""
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}, 0, sel)
	}
	// 第 1 列：下注
	betting := m != nil && m.Status == "betting" && time.Now().Before(m.Times.BetClose) && heat != nil
	if betting {
		h := *heat
		var opts []option
		for _, l := range h.Lanes {
			desc := p.f("勝率 %s　前三 %s　最多還能押 %s", racePct(l.WinBP), racePct(l.Top3BP), money(int(l.MaxBet)))
			opts = append(opts, option{cut(racing.LaneMark(l.Lane)+" "+p.raceName(l), 80), strconv.Itoa(l.Lane), desc, racing.Kinds[l.Kind].Emoji})
		}
		p.selectMenu(p.f("🎫 押 %s 組的選手跑進前三名…", racing.HeatLetter(h.No)), opts, func(ctx context.Context, it ui.Interaction, val string) error {
			lane, _ := strconv.Atoi(val)
			return it.SendModal(ctx, &ui.Modal{
				Title:  p.f("押 %s 組 %s", racing.HeatLetter(h.No), racing.LaneMark(lane)),
				Inputs: []ui.TextInput{{Label: p.s("下注金額（金幣）"), Placeholder: p.f("%s～%s", money(c.BetMin), money(c.BetMaxPerMet)), MaxLength: 12, Required: true}},
				OnSubmit: func(ctx context.Context, mit ui.Interaction, values []string) error {
					n, ok := parseDigits(strings.ReplaceAll(strings.TrimSpace(first(values)), ",", ""))
					if !ok || n < 1 {
						return mit.SendMessage(ctx, ui.Message{Content: ptr(p.s("請輸入正整數的金額。")), Ephemeral: true})
					}
					p.raceHeat, p.confirm = h.No, fmt.Sprintf("race_bet:%d:%d:%d", h.ID, lane, n)
					p.refresh(ctx, mit, "", nil, p.s("重繪"), time.Time{})
					return nil
				},
			})
		}, 1, "")
	}
	// 第 2 列：養選手（或買選手）
	if v.Racer == nil {
		var opts []option
		for _, k := range racing.KindOrder {
			kd := racing.Kinds[k]
			opts = append(opts, option{p.f("買%s（%s 金）", p.s(kd.Name), money(v.NextPrice)), k, p.f("擅長%s，%s", p.s(kd.Strength), p.f(c.KindTrait(k))), kd.Emoji})
		}
		p.selectMenu(p.s("🐾 買一隻選手…"), opts, func(ctx context.Context, it ui.Interaction, kind string) error {
			return it.SendModal(ctx, &ui.Modal{
				Title:  p.f("幫%s取名字", p.s(racing.Kinds[kind].Name)),
				Inputs: []ui.TextInput{{Label: p.f("名字（1～%d 個字）", racing.NameMaxRunes), MaxLength: racing.NameMaxRunes, Required: true}},
				OnSubmit: func(ctx context.Context, mit ui.Interaction, values []string) error {
					name := first(values)
					p.act(ctx, mit, p.call("race_buy", func(ctx context.Context) (services.ActionResult, error) {
						return p.svc().RaceBuyRacer(ctx, p.playerID, kind, name)
					}), actOpts{noProgress: true})
					return nil
				},
			})
		}, 2, "")
	} else {
		p.raceCareMenu(v, c)
	}
	// 第 3 列：報名、確認下注、前往官方群組
	if strings.HasPrefix(p.confirm, "race_bet:") {
		parts := strings.Split(p.confirm, ":")
		if len(parts) == 4 && betting {
			heatID, _ := strconv.ParseInt(parts[1], 10, 64)
			lane, _ := strconv.Atoi(parts[2])
			amount, _ := strconv.Atoi(parts[3])
			name := ""
			for _, l := range heat.Lanes {
				if l.Lane == lane {
					name = p.raceLaneName(l)
				}
			}
			e.AddField(p.s("🎫 確認下注"), p.f("押 %s 組 %s 跑進前三名：**%s** 金（下注後不能取消）", racing.HeatLetter(heat.No), name, money(amount)), false)
			p.button(p.f("確認押 %s 金", money(amount)), func(ctx context.Context, it ui.Interaction) error {
				p.confirm = ""
				p.act(ctx, it, p.call("race_bet", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().RaceBet(ctx, p.playerID, heatID, lane, int64(amount))
				}), actOpts{noProgress: true})
				return nil
			}, btn{emoji: "✅", row: 3, style: ui.Danger})
			p.button(p.s("取消"), func(ctx context.Context, it ui.Interaction) error {
				p.confirm = ""
				p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
				return nil
			}, btn{emoji: "✖️", row: 3})
		}
	}
	if m != nil && m.Status == "entry" && !m.MyEntry && time.Now().Before(m.Times.EntryClose) {
		p.button(p.f("報名（%s 金）", money(c.EntryFee)), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("race_register", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().RaceRegister(ctx, p.playerID)
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: "📝", row: 3, style: ui.Primary, disabled: v.Racer == nil || v.Gold < c.EntryFee})
	}
	if r := v.Racer; r != nil { // 自動報名（2026-12-25）
		on := r.AutoEntries > 0
		label := p.f("自動報名（接下來 %d 期）", racing.AutoEntryRounds)
		if on {
			label = p.s("取消自動報名")
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("race_auto", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().RaceSetAuto(ctx, p.playerID, !on)
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: "🔁", row: 3})
	}
	if v.InviteURL != "" {
		p.add(&ui.Button{Label: p.s("前往官方群組觀看"), Emoji: "🔗", Style: ui.Link, URL: v.InviteURL, Row: 4})
	}
	p.button(p.s("重新整理"), func(ctx context.Context, it ui.Interaction) error {
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, btn{emoji: "🔄", row: 4})
	p.nav(p.s("世界Boss"), "boss", btn{emoji: "🐉", row: 4})
	p.navBack(4)
	return e, nil
}

// raceCareMenu 養選手的下拉選單：訓練、用訓練券訓練、餵食、裝備、跑法、改名。
func (p *Panel) raceCareMenu(v *services.RaceStatus, c *racing.Config) {
	r := v.Racer
	var opts []option
	for _, st := range racing.StatOrder {
		if r.Stats.Get(st) >= r.Pot.Get(st) {
			continue
		}
		opts = append(opts, option{p.f("訓練%s（%s 金）", p.s(racing.StatNames[st]), money(r.NextFee)), "train:" + st,
			p.f("+1～3，目前 %d／%d", r.Stats.Get(st), r.Pot.Get(st)), "🏋️"})
		if r.Tickets > 0 {
			opts = append(opts, option{p.f("用訓練券練%s（剩 %d 張）", p.s(racing.StatNames[st]), r.Tickets), "ticket:" + st, p.s("不花金幣、不算今天的次數"), "🎟️"})
		}
	}
	if r.Condition < 100 {
		for i, it := range v.FeedItems {
			if i >= 6 {
				break
			}
			opts = append(opts, option{p.f("餵%s（有 %d 個）", p.s(it.Name), it.Qty), "feed:" + it.Code,
				p.f("每個狀態 +%d，最多餵到 100", c.FeedGain), "🥕"})
		}
	}
	for _, g := range racing.GearOrder {
		gi := racing.Gears[g]
		if r.Gear[g] > 0 {
			continue
		}
		opts = append(opts, option{p.f("買%s（%s 金）", p.s(gi.Name), money(c.GearPrice)), "gear:" + g,
			p.f("%s +%d%%，可以用 %d 場", p.s(racing.StatNames[gi.Stat]), c.GearPct, c.GearUses), gi.Emoji})
	}
	for _, s := range racing.StyleOrder {
		if s == r.Style {
			continue
		}
		st := racing.Styles[s]
		opts = append(opts, option{p.f("跑法改成%s", p.s(st.Name)), "style:" + s, p.s(st.Desc), st.Emoji})
	}
	opts = append(opts, option{p.f("改名（%s 金）", money(c.RenamePrice)), "rename", p.f("目前叫「%s」", r.Name), "✏️"})
	if len(opts) > 25 {
		opts = opts[:25]
	}
	p.selectMenu(p.s("🐾 照顧選手…"), opts, func(ctx context.Context, it ui.Interaction, val string) error {
		kind, arg, _ := strings.Cut(val, ":")
		var fn func(ctx context.Context) (services.ActionResult, error)
		switch kind {
		case "train", "ticket":
			fn = func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().RaceTrain(ctx, p.playerID, arg, kind == "ticket")
			}
		case "feed":
			fn = func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().RaceFeed(ctx, p.playerID, arg, c.FeedMax)
			}
		case "gear":
			fn = func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().RaceBuyGear(ctx, p.playerID, arg)
			}
		case "style":
			fn = func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().RaceSetStyle(ctx, p.playerID, arg)
			}
		case "rename":
			return it.SendModal(ctx, &ui.Modal{
				Title:  p.s("幫選手改名"),
				Inputs: []ui.TextInput{{Label: p.f("新名字（1～%d 個字）", racing.NameMaxRunes), MaxLength: racing.NameMaxRunes, Required: true}},
				OnSubmit: func(ctx context.Context, mit ui.Interaction, values []string) error {
					name := first(values)
					p.act(ctx, mit, p.call("race_rename", func(ctx context.Context) (services.ActionResult, error) {
						return p.svc().RaceRename(ctx, p.playerID, name)
					}), actOpts{noProgress: true})
					return nil
				},
			})
		default:
			return nil
		}
		p.act(ctx, it, p.call("race_"+kind, fn), actOpts{noProgress: true})
		return nil
	}, 2, "")
}
