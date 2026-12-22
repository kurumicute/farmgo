package bot

// 提醒設定（Go 版新增，2026-12-04；規則見 game/reminder，送信見 discordio/reminder.go）。
// 玩家自己開啟（預設關閉）；開啟時記下這個伺服器與頻道，私訊裡的「回到農場」連結到這裡。

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/reminder"
	"farmgm/internal/services"
)

// quietPresets 安靜時段選單的選項（台灣時間 [開始, 結束)）。
var quietPresets = [][2]int{{0, 8}, {23, 7}, {22, 8}, {1, 9}, {0, 6}}

const quietOff = "off"

func (p *Panel) loadReminder(ctx context.Context) (any, error) {
	return p.svc().Reminder(ctx, p.playerID)
}

func (p *Panel) reminderWho(it ui.Interaction) services.ReminderWho {
	guild := p.who.GuildID
	channel := ""
	if guild != "" {
		channel = ui.ChannelOf(it)
	}
	return services.ReminderWho{DiscordUserID: p.who.UserID, GuildID: guild, ChannelID: channel, Lang: p.lang}
}

func (p *Panel) updateReminder(ctx context.Context, it ui.Interaction, ch services.ReminderChange) {
	who := p.reminderWho(it)
	p.act(ctx, it, p.call("update_reminder", func(ctx context.Context) (services.ActionResult, error) {
		return p.svc().UpdateReminder(ctx, p.playerID, who, ch)
	}), actOpts{noProgress: true})
}

func (p *Panel) buildReminder(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.ReminderView)
	var picked, others []string // 2026-12-22 精簡：15 個項目分成「會提醒」「不提醒」兩行，勾選看下面的選單
	for _, k := range reminder.Kinds {
		name := reminder.KindEmoji[k] + " " + p.s(reminder.KindNames[k])
		if slices.Contains(v.Kinds, k) {
			picked = append(picked, name)
		} else {
			others = append(others, name)
		}
	}
	var kinds []string
	if len(picked) > 0 {
		kinds = append(kinds, p.s("✅ 會提醒：")+strings.Join(picked, p.s("、")))
	}
	if len(others) > 0 {
		kinds = append(kinds, p.s("⬜ 不提醒：")+strings.Join(others, p.s("、")))
	}
	quiet := p.s("不設定（任何時間都可能收到）")
	if v.QuietStart != nil && v.QuietEnd != nil {
		quiet = p.f("%02d:00～%02d:00（台灣時間）", *v.QuietStart, *v.QuietEnd)
	}
	rules := []string{
		p.s("同一件事只提醒一次；每小時最多 1 則（快乾枯、競賽開跑除外），每天最多 8 則"),
		p.s("10 分鐘內有打開面板就不提醒"),
	}
	var status string
	switch {
	case !v.ConfigEnabled:
		status = p.s("⏸️ 提醒私訊目前暫停開放")
	case v.Enabled:
		status = p.s("🔔 提醒私訊：**開啟中**")
		if v.PausedUntil != nil {
			status += p.f("（暫停到 %s）", ts(v.PausedUntil))
		}
	case v.DisabledReason == "dm_closed":
		status = p.s("⚠️ 你關閉了這個伺服器成員的私訊，Bot 送不出提醒，已自動關閉。到 Discord 的「隱私設定」允許私訊後，再按「開啟提醒」。")
	case v.DisabledReason == "dm_failed":
		status = p.s("⚠️ 私訊連續送不出去，已自動關閉。請確認可以收到 Bot 的私訊後，再按「開啟提醒」。")
	default:
		status = p.s("🔕 提醒私訊：**關閉**（按「開啟提醒」開始）")
	}
	if p.who.GuildID == "" {
		status += "\n" + p.s("💡 在伺服器裡開啟，私訊才會有「回到農場」的連結。")
	}
	e := &ui.Embed{Title: p.s("🔔 提醒設定"), Color: Green, Description: sections(
		Section{Title: p.s("提醒項目"), Lines: kinds}, Section{Title: p.s("安靜時段"), Lines: []string{quiet}},
		Section{Title: p.s("規則"), Lines: rules}) + "\n" + Line + "\n" + status}

	var kindOpts []option
	for _, k := range reminder.Kinds {
		desc := p.s("目前沒勾選，選了就勾選")
		if slices.Contains(v.Kinds, k) {
			desc = p.s("目前已勾選，選了就取消")
		}
		kindOpts = append(kindOpts, option{p.s(reminder.KindNames[k]), k, desc, reminder.KindEmoji[k]})
	}
	p.selectMenu(p.s("✅ 勾選或取消提醒項目…"), kindOpts, func(ctx context.Context, it ui.Interaction, k string) error {
		p.updateReminder(ctx, it, services.ReminderChange{ToggleKind: k})
		return nil
	}, 0, "")
	quietOpts := []option{}
	for _, q := range quietPresets {
		quietOpts = append(quietOpts, option{p.f("%02d:00～%02d:00", q[0], q[1]), fmt.Sprintf("%d-%d", q[0], q[1]), p.s("這段時間不私訊，結束後再送"), "🌙"})
	}
	quietOpts = append(quietOpts, option{p.s("不設安靜時段"), quietOff, p.s("任何時間都可能收到"), "☀️"})
	p.selectMenu(p.s("🌙 安靜時段…"), quietOpts, func(ctx context.Context, it ui.Interaction, value string) error {
		if value == quietOff {
			p.updateReminder(ctx, it, services.ReminderChange{QuietOff: true})
			return nil
		}
		var a, b int
		if _, err := fmt.Sscanf(strings.TrimSpace(value), "%d-%d", &a, &b); err != nil {
			return nil
		}
		p.updateReminder(ctx, it, services.ReminderChange{Quiet: &[2]int{a, b}})
		return nil
	}, 1, "")
	on := !v.Enabled
	label, emoji, style := p.s("關閉提醒"), "🔕", ui.Secondary
	if on {
		label, emoji, style = p.s("開啟提醒"), "🔔", ui.Success
	}
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		p.updateReminder(ctx, it, services.ReminderChange{Enable: &on})
		return nil
	}, btn{emoji: emoji, style: style, row: 2, disabled: on && !v.ConfigEnabled})
	if v.Enabled && v.PausedUntil != nil {
		p.button(p.s("取消暫停"), func(ctx context.Context, it ui.Interaction) error {
			p.updateReminder(ctx, it, services.ReminderChange{Resume: true})
			return nil
		}, btn{emoji: "▶️", row: 2})
	}
	p.navBack(2)
	return e, nil
}
