package services

// 回歸禮包與回歸 7 日禮（Go 版新增，2026-12-04；規則在 game/comeback，設計見 上線動機五項_流程圖.md）。
//
// 由 WelcomeBack（打開面板）呼叫：farm_feedback 那一列已被 TouchSeen 鎖定，同一座農場同時打開兩個面板會依序執行，
// 第二個看到的上次上線時間已經是剛才，不會重複發禮包；7 日禮以台灣日期判斷每天一格。
// 一般打開面板（沒有禮包、7 日禮也不能領）時不多查任何 SQL：狀態由 TouchSeen 同一條 SQL 讀回。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/checkin"
	"farmgm/internal/game/comeback"
	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/expansion"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/seedlab"
	"farmgm/internal/game/treasure"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/crops"
	"farmgm/internal/repositories/farms"
	"farmgm/internal/repositories/feedback"
	"farmgm/internal/repositories/inventory"
	labrepo "farmgm/internal/repositories/seedlab"
)

// comebackLines 回歸禮包或今天的回歸 7 日禮；都沒有時回傳 nil。prev 是上次打開面板的時間，records 是 TouchSeen 讀回的。
func (p *ProgressService) comebackLines(ctx context.Context, t *db.Tx, playerID int64, farm *models.Farm, prev *time.Time,
	records map[string]int, now time.Time) ([]string, error) {
	c := comeback.Current()
	if !c.Enabled {
		return nil, nil
	}
	st := comeback.ParseState(records)
	today := comeback.DayNumber(now, clock.TaipeiTZ)
	if prev != nil {
		if tier, ok := c.TierFor(now.Sub(*prev)); ok && c.CooldownOver(st, now) &&
			farm.Level >= c.MinLevel && now.Sub(farm.CreatedAt) >= time.Duration(c.MinFarmDays)*24*time.Hour {
			checkins, _, err := db.QueryValue[int](ctx, t, "SELECT count(*)::int FROM daily_checkins WHERE farm_id = $1", farm.ID)
			if err != nil {
				return nil, err
			}
			if checkins >= c.MinCheckins {
				return p.grantComeback(ctx, t, playerID, c, tier, int(now.Sub(*prev)/(24*time.Hour)), records, now, today)
			}
		}
	}
	idx, ok := c.NextTrack(st, now, today)
	if !ok {
		return nil, nil
	}
	locked, err := p.lockedFarm(ctx, t, playerID)
	if err != nil {
		return nil, err
	}
	label := fmt.Sprintf("回歸 7 日禮第 %d 格", idx+1)
	got, err := p.grantComebackReward(ctx, t, locked, c.Track[idx], label, now)
	if err != nil {
		return nil, err
	}
	st.Claimed, st.Day = idx+1, today
	if err := feedback.SetRecords(ctx, t, farm.ID, st.Apply(records)); err != nil {
		return nil, err
	}
	line := txf(ctx, "🎁 回歸 7 日禮第 %d／%d 格：%s", idx+1, len(c.Track), got)
	if idx+1 < len(c.Track) {
		line += txt(ctx, "（明天再來領下一格）")
	} else {
		line += txt(ctx, "（全部領完了，歡迎回來！）")
	}
	return []string{line}, nil
}

// grantComeback 發回歸禮包、整理乾枯作物、開始回歸 7 日禮。
func (p *ProgressService) grantComeback(ctx context.Context, t *db.Tx, playerID int64, c *comeback.Config, tier, awayDays int,
	records map[string]int, now time.Time, today int) ([]string, error) {
	farm, err := p.lockedFarm(ctx, t, playerID)
	if err != nil {
		return nil, err
	}
	names := []string{"回歸禮包", "大禮包", "老朋友禮包"}
	name := names[min(tier, len(names)-1)]
	r := c.Tiers[tier].Reward
	r.Gold = r.GoldFor(farm.Level)
	got, err := p.grantComebackReward(ctx, t, farm, r, fmt.Sprintf("%s（離開 %d 天）", name, awayDays), now)
	if err != nil {
		return nil, err
	}
	lines := []string{txf(ctx, "🎁 歡迎回來！你離開了 %d 天，送你「%s」：%s", awayDays, txt(ctx, name), got)}
	if c.RefundWithered {
		note, err := p.refundWithered(ctx, t, farm, now)
		if err != nil {
			return nil, err
		}
		if note != "" {
			lines = append(lines, note)
		}
	}
	if len(c.Track) > 0 {
		lines = append(lines, txf(ctx, "📅 回歸 7 日禮：明天起每天打開面板領一格，共 %d 格，%d 天內有效（中間斷掉不會重來）",
			len(c.Track), c.TrackWindowDays))
	}
	if err := feedback.SetRecords(ctx, t, farm.ID, c.Start(now, today).Apply(records)); err != nil {
		return nil, err
	}
	return lines, nil
}

// grantComebackReward 發一份獎勵（farm 必須已鎖定），回傳給玩家看的內容（例如「金幣 +4,000、化肥 ×10」）。
// 金幣、道具走 grantReward（放不下時改發金幣），記成 checkin_reward（不算淨賺金幣）。
func (p *ProgressService) grantComebackReward(ctx context.Context, t *db.Tx, farm *models.Farm, r comeback.Reward, label string,
	now time.Time) (string, error) {
	var parts []string
	gold, given, _, err := p.grantReward(ctx, t, farm, rules.EvCheckinReward, label, r.Gold, r.Items)
	if err != nil {
		return "", err
	}
	if gold > 0 {
		parts = append(parts, txf(ctx, "金幣 +%s", numfmt.Comma(gold)))
	}
	for _, code := range checkin.SortedItemCodes(given) {
		parts = append(parts, fmt.Sprintf("%s ×%d", txt(ctx, balance.Items[code].Name), given[code]))
	}
	for range r.Fragments {
		if _, err := p.addPiece(ctx, t, farm, treasure.RandomPiece(p.TreasureRng()), now); err != nil {
			return "", err
		}
	}
	if r.Fragments > 0 {
		parts = append(parts, txf(ctx, "藏寶圖碎片 ×%d", r.Fragments))
	}
	if r.RareSeeds > 0 {
		note, err := p.grantRareSeeds(ctx, t, farm, r.RareSeeds, label)
		if err != nil {
			return "", err
		}
		parts = append(parts, note)
	}
	for _, e := range []struct {
		codes []string
		hours int
		text  string
	}{
		{[]string{balance.ItemSprinkler, balance.ItemStormGuard}, r.BoostHours, "灑水器＋雨衣稻草人效果 %d 小時"},
		{[]string{balance.ItemPetTreat}, r.TreatHours, "寵物零食效果 %d 小時"},
		{[]string{balance.ItemLuckySachet}, r.SachetHours, "幸運香包效果 %d 小時"},
	} {
		if e.hours <= 0 {
			continue
		}
		for _, code := range e.codes {
			if code == balance.ItemPetTreat { // 同 UseBoost：自動釣魚機先結算到現在
				if _, err := p.settleAutoFish(ctx, t, farm); err != nil {
					return "", err
				}
			}
			if _, _, err := extendEffect(ctx, t, farm.ID, code, time.Duration(e.hours)*time.Hour, now); err != nil {
				return "", err
			}
		}
		text := fmt.Sprintf(e.text, e.hours)
		if err := p.record(ctx, t, farm, rules.EvCheckinReward, truncRunes(label+"："+text, 200), rec{}); err != nil {
			return "", err
		}
		parts = append(parts, txf(ctx, e.text, e.hours))
	}
	if r.Badge {
		added, err := grantCosmetic(ctx, t, farm.ID, cosmetics.KindBadge, comeback.BadgeCode, "comeback", now)
		if err != nil {
			return "", err
		}
		if added {
			b, _ := cosmetics.FindBadge(comeback.BadgeCode)
			parts = append(parts, txf(ctx, "名牌「%s %s」", b.Emoji, txt(ctx, b.Name)))
		}
	}
	return strings.Join(parts, txt(ctx, "、")), nil
}

// grantRareSeeds 琥珀瓜、月光花種子各 n 顆（放素材背包；放不下時改發種子的商店價金幣）。
func (p *ProgressService) grantRareSeeds(ctx context.Context, t *db.Tx, farm *models.Farm, n int, label string) (string, error) {
	used, err := inventory.MaterialQuantity(ctx, t, farm.ID)
	if err != nil {
		return "", err
	}
	room := expansion.MaterialBagCapacity(farm.MaterialBagLevel, exploration.BagCapacity()) - used
	var parts []string
	for _, c := range exploration.RareCrops {
		code := "seed_" + c.Code
		if room >= n {
			room -= n
			if err := inventory.Add(ctx, t, farm.ID, code, n, "normal", "none"); err != nil {
				return "", err
			}
			if err := p.record(ctx, t, farm, rules.EvCheckinReward, truncRunes(fmt.Sprintf("%s：獲得%s種子 ×%d", label, c.Name, n), 200),
				rec{ItemCode: code, Quantity: n}); err != nil {
				return "", err
			}
			parts = append(parts, txf(ctx, "%s種子 ×%d", txt(ctx, c.Name), n))
			continue
		}
		gold := c.SeedPrice * n
		farm.Gold += gold
		if err := p.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return "", err
		}
		if err := p.record(ctx, t, farm, rules.EvCheckinReward, truncRunes(fmt.Sprintf("%s：%s種子改發金幣 +%d（素材背包已滿）", label, c.Name, gold), 200),
			rec{GoldDelta: gold}); err != nil {
			return "", err
		}
		parts = append(parts, txf(ctx, "金幣 +%s（素材背包已滿，%s種子改發金幣）", numfmt.Comma(gold), txt(ctx, c.Name)))
	}
	return strings.Join(parts, txt(ctx, "、")), nil
}

// refundWithered 清除離開期間乾枯的作物並退還種子：一般作物退 1 顆種子到素材背包；特殊種子放回種子庫
// （種子庫滿了照舊消耗）；雜交作物沒有一般種子，不退。回傳給玩家看的一行，沒有乾枯作物時為 ""。
func (p *ProgressService) refundWithered(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) (string, error) {
	plots, err := p.plotsInState(ctx, t, farm, rules.PlotWithered)
	if err != nil || len(plots) == 0 {
		return "", err
	}
	libraryRoom := -1 // 第一次遇到特殊種子時才查
	seeds, kept, lost := 0, 0, 0
	for _, plot := range plots {
		crop, err := crops.Get(ctx, t, *plot.CropTypeID)
		if err != nil {
			return "", err
		}
		note := ""
		switch {
		case plot.LabSeedID != nil:
			if libraryRoom < 0 {
				n, err := labrepo.CountLibrary(ctx, t, farm.ID)
				if err != nil {
					return "", err
				}
				capacity, err := p.libraryCap(ctx, t, farm.ID)
				if err != nil {
					return "", err
				}
				libraryRoom = max(0, capacity-n)
			}
			if libraryRoom > 0 {
				libraryRoom--
				kept++
				// 先改回種子庫，farms.Clear 只會把「planted」的種子標成已消耗
				if err := labrepo.SetStatus(ctx, t, *plot.LabSeedID, "stored", now); err != nil {
					return "", err
				}
				note = "，特殊種子放回種子庫"
			} else {
				lost++
			}
		case seedlab.IsHybrid(crop.Code):
			// 雜交作物沒有一般種子
		default:
			if err := inventory.Add(ctx, t, farm.ID, "seed_"+crop.Code, 1, "normal", "none"); err != nil {
				return "", err
			}
			seeds++
			note = "，退回種子 ×1"
		}
		if err := farms.Clear(ctx, t, plot); err != nil {
			return "", err
		}
		if err := p.record(ctx, t, farm, rules.EvClear, fmt.Sprintf("回歸整理：清除第 %d 格乾枯的%s%s", plot.PlotNumber, crop.Name, note), rec{}); err != nil {
			return "", err
		}
	}
	line := txf(ctx, "🧹 幫你清掉 %d 格乾枯作物", len(plots))
	if seeds > 0 {
		line += txf(ctx, "，退回種子 ×%d", seeds)
	}
	if kept > 0 {
		line += txf(ctx, "，%d 顆特殊種子放回種子庫", kept)
	}
	if lost > 0 {
		line += txf(ctx, "（種子庫已滿，%d 顆特殊種子沒辦法放回）", lost)
	}
	return line, nil
}
