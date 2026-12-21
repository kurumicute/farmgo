package bot

import (
	"context"
	"strings"
	"testing"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/fishing"
	"farmgm/internal/services"
)

// TestHabitScreensTranslated 魚的習性（第 6 批）：浮標試探、嚇跑、真咬、招式、巨物的畫面中英文都正常。
func TestHabitScreensTranslated(t *testing.T) {
	now := time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC)
	next := now.Add(2 * time.Second)
	rod, line, bait := "竹製魚竿", "普通魚線", "蚯蚓"
	scared := "🐟 拉太早了，魚被嚇跑！牠還會回來，這次等浮標沉下去再拉（再嚇跑一次魚就走了）"
	hooked := "‼️ 拉竿成功，魚上鉤了！開始拉扯！\n🐋 巨物上鉤了！多拉幾下，穩穩收"
	base := services.FishingView{ID: 1, Status: "casting", StartedAt: now, BiteAt: now.Add(5 * time.Second),
		ReactDeadline: now.Add(10 * time.Second), Rarity: "rare", Rod: &rod, Line: &line, Bait: &bait}
	waiting := base
	waiting.Phase, waiting.Nibbles, waiting.NibbleText, waiting.NextChange = "waiting", 2, fishing.NibbleText(2), &next
	scare := base
	scare.Phase, scare.Scares, scare.LastText = "waiting", 1, &scared
	bites := []services.FishingView{base, base}
	bites[0].Phase, bites[0].BiteText = "bite", fishing.BiteText("nibble")
	bites[1].Phase, bites[1].BiteText = "bite", fishing.BiteText("drag")
	views := []services.FishingView{waiting, scare, bites[0], bites[1]}
	for _, mv := range []string{fishing.MoveBurrow, fishing.MoveDash, fishing.MoveJump, fishing.MoveCoil, ""} {
		f := base
		f.Status, f.Phase, f.Need, f.PullsLeft, f.MaxTension, f.EscapeDistance = "fighting", "fighting", 5, 3, 100, 100
		f.Intent, f.IntentText, f.LastText, f.Giant = "calm", fishing.IntentText["calm"], &hooked, true
		f.Move, f.MoveText = mv, fishing.MoveText[mv]
		if mv == fishing.MoveCoil {
			f.Dodge, f.DodgeText = "left", fishing.DodgeText["left"]
		}
		if mv == "" { // 噴墨
			f.Inked, f.IntentText = true, fishing.InkText
		}
		views = append(views, f)
	}
	for _, fin := range [][]string{{fishing.FinishNet, fishing.FinishHaul}, {fishing.FinishGaff, fishing.FinishHaul}} { // 收尾（第 7 批）
		f := base
		f.Status, f.Phase, f.Need, f.PullsLeft, f.MaxTension, f.EscapeDistance = "fighting", "fighting", 4, 1, 100, 100
		f.Intent, f.IntentText, f.FinishOptions = "calm", fishing.IntentText["calm"], fin
		views = append(views, f)
	}
	bottom := waiting // 底釣看竿尖
	bottom.NibbleText, bottom.Method = fishing.NibbleTextFor(fishing.MethodBottom, 1), fishing.MethodBottom
	lure := bites[0]
	lure.BiteText = fishing.BiteTextFor(fishing.MethodLure, "strike")
	lureWait := base
	lureWait.Phase, lureWait.Method = "waiting", fishing.MethodLure
	views = append(views, bottom, lure, lureWait)
	for _, lang := range []string{"zh-TW", "en"} {
		for i, v := range views {
			p := offlinePanel(lang)
			text := pageText(t, p, must[*ui.Embed](t)(p.buildFishGame(context.Background(), v)))
			checkEnglish(t, lang, v.Phase+string(rune('0'+i)), text)
			if lang == "zh-TW" {
				switch {
				case v.NibbleText != "" && !strings.Contains(text, strings.TrimSuffix(v.NibbleText, "…（還沒咬住，先別拉！）")),
					v.Scares > 0 && !strings.Contains(text, "嚇跑"),
					v.BiteText != "" && !strings.Contains(text, v.BiteText),
					v.MoveText != "" && !strings.Contains(text, v.MoveText),
					v.Inked && !strings.Contains(text, "噴墨"),
					v.Giant && !strings.Contains(text, "🐋"),
					len(v.FinishOptions) > 0 && (!strings.Contains(text, "最後 1 下") || !strings.Contains(text, "直接拉起")):
					t.Errorf("%d: %s", i, text)
				}
			}
		}
	}
	if got := fishing.WeightText(1_250_000); got != "1.25 公噸" {
		t.Fatal(got)
	}
}
