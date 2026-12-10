package discordio

// 農場賽跑的官方頻道直播迴圈（Go 版新增，2026-12-10；畫面與認領見 services/race_broadcast.go、game/race/commentary.go）。
//   - 只在管理功能「新功能設定 → 農場賽跑」的 broadcast_channel_id 這一個頻道直播；留空時不直播，比賽照常結算。
//   - 每 2 秒認領一次：開跑前 1 分鐘發一則訊息（入場），之後每回合編輯同一則訊息，公布時改成成績。
//     不管多少人在看，每一組每 10 秒只更新 1 則訊息；面板不提供直播（人多時會卡住 Bot）。
//   - Discord 回 429 時 discordgo 依 Retry-After 自動等待；訊息被刪掉（10008）時下一輪重新發一則。
//   - 日誌不記玩家名稱與訊息內容；沒有權限時只記錯誤代碼。
//   - 公布成績時附上頒獎圖（farmimage.RacePodium：前三名的選手＋農場主名稱）；圖畫不出來時照樣公布文字。
//     出閘圖不做（使用者決定：參賽不只 3 隻，比賽中用文字進度條）。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"farmgm/internal/bot/farmimage"
	racing "farmgm/internal/game/race"
	"farmgm/internal/services"
)

// RaceBroadcastInterval 直播迴圈的間隔。
const RaceBroadcastInterval = 2 * time.Second

func (b *Bot) raceBroadcastLoop(ctx context.Context) {
	warned := ""
	for sleep(ctx, RaceBroadcastInterval) {
		channel := racing.Current().BroadcastChannelID
		if channel == "" {
			continue
		}
		jobs, err := b.Svc.ClaimRaceFrames(ctx)
		if err != nil {
			if ctx.Err() == nil && warned != "claim" {
				b.Log.Warn("認領賽跑直播畫面失敗", "type", fmt.Sprintf("%T", err))
				warned = "claim"
			}
			continue
		}
		warned = ""
		for _, j := range jobs {
			b.sendRaceFrame(ctx, channel, j)
		}
	}
}

func raceEmbed(sc racing.Screen) *discordgo.MessageEmbed {
	e := &discordgo.MessageEmbed{Title: sc.Title, Description: sc.Desc, Color: 0xF1C40F}
	if sc.Footer != "" {
		e.Footer = &discordgo.MessageEmbedFooter{Text: sc.Footer}
	}
	return e
}

// raceNoMentions 直播訊息不會提及任何人（名字已經跳脫 @，這裡再擋一次）。
var raceNoMentions = &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}}

func (b *Bot) sendRaceFrame(ctx context.Context, channel string, j services.RaceFrameJob) {
	opt := discordgo.WithContext(ctx)
	embeds := []*discordgo.MessageEmbed{raceEmbed(j.Screen)}
	var files []*discordgo.File
	if j.Screen.Image == "podium" && len(j.Screen.Podium) > 0 {
		if data, err := farmimage.RacePodium(j.Screen.Podium); err == nil {
			embeds[0].Image = &discordgo.MessageEmbedImage{URL: "attachment://" + farmimage.PodiumFile}
			files = []*discordgo.File{{Name: farmimage.PodiumFile, ContentType: "image/jpeg", Reader: bytes.NewReader(data)}}
		} else {
			b.Log.Warn("產生賽跑頒獎圖失敗", "type", fmt.Sprintf("%T", err))
		}
	}
	var target string
	var err error
	if ch, msg, ok := strings.Cut(j.Target, ":"); ok && ch == channel {
		_, err = b.S.ChannelMessageEditComplex(&discordgo.MessageEdit{Channel: ch, ID: msg, Embeds: &embeds,
			AllowedMentions: raceNoMentions, Files: files}, opt)
		target = j.Target
	} else { // 第一次發，或管理員換了頻道：在目前的頻道發一則新的
		var m *discordgo.Message
		if m, err = b.S.ChannelMessageSendComplex(channel, &discordgo.MessageSend{Embeds: embeds, AllowedMentions: raceNoMentions,
			Files: files}, opt); err == nil {
			target = channel + ":" + m.ID
		}
		j.Target = ""
	}
	if err == nil {
		if serr := b.Svc.RaceFrameSent(ctx, j, target); serr != nil {
			b.Log.Warn("記錄賽跑直播進度失敗", "type", fmt.Sprintf("%T", serr))
		}
		return
	}
	gone := false
	code := 0
	var rest *discordgo.RESTError
	if errors.As(err, &rest) && rest.Message != nil {
		code = rest.Message.Code
		gone = code == discordgo.ErrCodeUnknownMessage
	}
	if ferr := b.Svc.RaceFrameFailed(context.WithoutCancel(ctx), j, gone); ferr != nil {
		b.Log.Warn("退回賽跑直播進度失敗", "type", fmt.Sprintf("%T", ferr))
	}
	if ctx.Err() == nil {
		b.Log.Warn("賽跑直播發文失敗（請確認 Bot 在直播頻道有檢視頻道、傳送訊息、嵌入連結的權限）",
			"heat", j.HeatID, "frame", j.Frame, "code", code, "type", fmt.Sprintf("%T", err))
	}
}
