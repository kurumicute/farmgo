package discordio

// 提醒私訊的送信迴圈（Go 版新增，2026-12-04；判斷規則見 game/reminder，認領與標記見 services/reminder.go）。
//   - 每分鐘一輪：一批一批認領到期的提醒（每批 BatchSize 座，一輪最多 MaxPerRound 座），照 RatePerSec 的速率送出。
//     認領用 FOR UPDATE SKIP LOCKED 並在同一筆交易先標記已提醒：部署時新舊 Bot 短暫同時執行也不會重複發。
//   - Discord 回 429 時 discordgo 依 Retry-After 自動等待；對方關閉私訊（50007）時自動關閉提醒，其他錯誤退回標記稍後重試。
//   - 私訊頻道 ID 記在資料庫，下次不用再建立；日誌不記玩家名稱與私訊內容。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/reminder"
	"farmgm/internal/services"
)

// ReminderPauseID 私訊裡「暫停 24 小時」按鈕的 custom_id（私訊沒有面板，由 onInteraction 直接處理）。
const ReminderPauseID = "farmgm:reminder_pause"

// ReminderInterval 每一輪的間隔。
const ReminderInterval = time.Minute

func (b *Bot) reminderLoop(ctx context.Context) {
	for sleep(ctx, ReminderInterval) {
		b.reminderRound(ctx)
	}
}

// reminderRound 一輪：認領、送出，記一行統計。
func (b *Bot) reminderRound(ctx context.Context) {
	cfg := reminder.Current()
	if !cfg.Enabled {
		return
	}
	started := time.Now()
	gap := time.Second / time.Duration(cfg.RatePerSec)
	var checked, sent, closed, failed int
	for checked < cfg.MaxPerRound {
		jobs, n, err := b.Svc.ClaimDueReminders(ctx, min(cfg.BatchSize, cfg.MaxPerRound-checked))
		if err != nil {
			if ctx.Err() == nil {
				b.Log.Warn("認領提醒失敗", "type", fmt.Sprintf("%T", err))
			}
			break
		}
		checked += n
		for _, j := range jobs {
			if !sleep(ctx, gap) {
				return // 結束中：已標記的提醒這次不送（寧可漏發也不重複發）
			}
			switch b.sendReminder(ctx, j) {
			case nil:
				sent++
			case errDMClosed:
				closed++
			default:
				failed++
			}
		}
		if n < cfg.BatchSize {
			break
		}
	}
	if checked > 0 {
		b.Log.Info("提醒私訊", "checked", checked, "sent", sent, "dm_closed", closed, "failed", failed,
			"ms", time.Since(started).Milliseconds())
	}
}

var errDMClosed = errors.New("dm closed")

// dmClosed Discord 回應表示對方不收這個 Bot 的私訊（50007）或使用者不存在（10013）。
func dmClosed(err error) bool {
	var re *discordgo.RESTError
	return errors.As(err, &re) && re.Message != nil &&
		(re.Message.Code == discordgo.ErrCodeCannotSendMessagesToThisUser || re.Message.Code == discordgo.ErrCodeUnknownUser)
}

// sendReminder 送一則提醒；回傳 nil、errDMClosed 或其他錯誤（已寫回資料庫）。
func (b *Bot) sendReminder(ctx context.Context, j services.ReminderJob) error {
	opt := discordgo.WithContext(ctx)
	channel := j.DMChannelID
	var err error
	if channel == "" {
		var ch *discordgo.Channel
		if ch, err = b.S.UserChannelCreate(j.DiscordUserID, opt); err == nil {
			channel = ch.ID
		}
	}
	if err == nil {
		_, err = b.S.ChannelMessageSendComplex(channel, reminderMessage(j), opt)
	}
	if err == nil {
		if derr := b.Svc.ReminderDelivered(ctx, j.FarmID, channel); derr != nil {
			b.Log.Warn("記錄提醒結果失敗", "type", fmt.Sprintf("%T", derr))
		}
		return nil
	}
	closedNow := dmClosed(err)
	if ferr := b.Svc.ReminderFailed(context.WithoutCancel(ctx), j, closedNow); ferr != nil {
		b.Log.Warn("退回提醒標記失敗", "type", fmt.Sprintf("%T", ferr))
	}
	if closedNow {
		return errDMClosed
	}
	b.Log.Warn("提醒私訊送出失敗", "farm", j.FarmID, "type", fmt.Sprintf("%T", err))
	return err
}

// reminderMessage 私訊內容：一則 Embed 條列這次的事件，下方「回到農場」連結與「暫停 24 小時」按鈕。
func reminderMessage(j services.ReminderJob) *discordgo.MessageSend {
	t := func(zh string) string { return i18n.Text(j.Lang, zh) }
	e := &discordgo.MessageEmbed{Title: t("🔔 農場提醒"), Color: 0x2ECC71,
		Description: strings.Join(j.Lines, "\n"),
		Footer:      &discordgo.MessageEmbedFooter{Text: t("在面板「更多功能 → 提醒設定」可以調整項目、安靜時段或關閉提醒。")}}
	var buttons []discordgo.MessageComponent
	if j.GuildID != "" && j.ChannelID != "" {
		buttons = append(buttons, discordgo.Button{Label: t("回到農場"), Style: discordgo.LinkButton,
			URL: "https://discord.com/channels/" + j.GuildID + "/" + j.ChannelID, Emoji: &discordgo.ComponentEmoji{Name: "🏡"}})
	}
	buttons = append(buttons, discordgo.Button{Label: t("暫停 24 小時"), Style: discordgo.SecondaryButton,
		CustomID: ReminderPauseID, Emoji: &discordgo.ComponentEmoji{Name: "🔕"}})
	return &discordgo.MessageSend{Embeds: []*discordgo.MessageEmbed{e},
		Components: []discordgo.MessageComponent{discordgo.ActionsRow{Components: buttons}}}
}

// onReminderPause 私訊裡的「暫停 24 小時」：依按的人的 Discord 使用者找提醒（不需要伺服器與面板）。
func (b *Bot) onReminderPause(ctx context.Context, it *Interaction) {
	lang := i18n.Default
	if strings.HasPrefix(it.Locale(), "en") {
		lang = "en"
	}
	until, err := b.Svc.PauseRemindersByDiscord(ctx, it.UserID())
	msg := i18n.Text(lang, "🔕 已暫停提醒私訊 24 小時，時間到會自動恢復。")
	if err != nil {
		msg = i18n.Text(lang, "找不到開啟中的提醒，可能已經關閉了。")
	} else {
		msg += fmt.Sprintf(" <t:%d:R>", until.Unix())
	}
	_ = it.SendMessage(ctx, ui.Message{Content: &msg, Ephemeral: true})
}
