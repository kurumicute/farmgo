package services

// 介紹網站：上線動機五項（Go 版新增，2026-12-04）——新鮮收成、回歸禮包、參觀按讚、週末釣魚大賽、提醒私訊。
// 只輸出管理網站可調整的規則數值（不含任何玩家資料），手冊打開「engage」部分時才讀取。

import (
	"maps"
	"slices"

	"farmgm/internal/game/balance"
	"farmgm/internal/game/comeback"
	"farmgm/internal/game/fishcup"
	"farmgm/internal/game/freshness"
	"farmgm/internal/game/reminder"
	"farmgm/internal/game/visit"
)

func buildEngage() map[string]any {
	f, c, cup, v, r := freshness.Current(), comeback.Current(), fishcup.Current(), visit.Current(), reminder.Current()
	tiers := make([]map[string]any, 0, len(c.Tiers))
	for _, t := range c.Tiers {
		items := []map[string]any{}
		for _, code := range slices.Sorted(maps.Keys(t.Items)) {
			items = append(items, map[string]any{"name": balance.ItemOf(code).Name, "qty": t.Items[code]})
		}
		tiers = append(tiers, map[string]any{"days": t.Days, "gold": t.Gold, "gold_per_level": t.GoldPerLevel, "items": items,
			"fragments": t.Fragments, "boost_hours": t.BoostHours, "treat_hours": t.TreatHours, "sachet_hours": t.SachetHours, "badge": t.Badge})
	}
	trackGold := 0
	for _, x := range c.Track {
		trackGold += x.Gold
	}
	kinds := make([]string, 0, len(reminder.Kinds))
	for _, k := range reminder.Kinds {
		kinds = append(kinds, reminder.KindEmoji[k]+" "+reminder.KindNames[k])
	}
	return map[string]any{
		"fresh": map[string]any{"enabled": f.Enabled, "window_minutes": f.WindowMinutes, "upgrade_pct": f.UpgradePct,
			"min_grow_minutes": f.MinGrowMinutes},
		"comeback": map[string]any{"enabled": c.Enabled, "min_level": c.MinLevel, "min_farm_days": c.MinFarmDays,
			"min_checkins": c.MinCheckins, "cooldown_days": c.CooldownDays, "track_days": len(c.Track),
			"track_window_days": c.TrackWindowDays, "track_gold": trackGold, "refund_withered": c.RefundWithered, "tiers": tiers},
		"fishcup": map[string]any{"enabled": cup.Enabled, "prizes": cup.Prizes, "min_participants": cup.MinParticipants,
			"participation_gold": cup.ParticipationGold, "fragments": cup.Fragments},
		"visit": map[string]any{"enabled": v.Enabled, "min_level": v.MinLevel, "min_days": v.MinDays, "likes_per_day": v.LikesPerDay,
			"like_gold": v.LikeGold, "king_min_likers": v.KingMinLikers},
		"reminder": map[string]any{"enabled": r.Enabled, "kinds": kinds, "daily_max": r.DailyMax,
			"min_gap_minutes": int(r.MinGap.Minutes()), "online_minutes": int(r.Online.Minutes()),
			"ready_delay_minutes": int(reminder.ReadyDelay.Minutes()), "wither_notice_hours": int(reminder.WitherNotice.Hours()),
			"pause_hours": reminder.PauseHours},
	}
}
