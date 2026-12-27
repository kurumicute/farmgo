package services

// 介紹網站：上線動機五項（Go 版新增，2026-12-04）——新鮮收成、回歸禮包、參觀按讚、週末釣魚大賽、提醒私訊。
// 只輸出管理網站可調整的規則數值（不含任何玩家資料），手冊打開「engage」部分時才讀取。

import (
	"maps"
	"slices"

	"farmgm/internal/game/academy"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/caravan"
	"farmgm/internal/game/comeback"
	"farmgm/internal/game/fishcup"
	"farmgm/internal/game/freshness"
	"farmgm/internal/game/market"
	racing "farmgm/internal/game/race"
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
		"fishcup": map[string]any{"enabled": cup.Enabled, "prizes": cup.Prizes, "tickets": cupTicketsGuide(cup), "min_participants": cup.MinParticipants,
			"participation_gold": cup.ParticipationGold, "fragments": cup.Fragments},
		"stew": stewGuide(), // 大鍋菜（2026-12-22）
		"visit": map[string]any{"enabled": v.Enabled, "min_level": v.MinLevel, "min_days": v.MinDays, "likes_per_day": v.LikesPerDay,
			"like_gold": v.LikeGold, "king_min_likers": v.KingMinLikers},
		"reminder": map[string]any{"enabled": r.Enabled, "kinds": kinds, "daily_max": r.DailyMax,
			"min_gap_minutes": int(r.MinGap.Minutes()), "online_minutes": int(r.Online.Minutes()),
			"ready_delay_minutes": int(reminder.ReadyDelay.Minutes()), "wither_notice_hours": int(reminder.WitherNotice.Hours()),
			"pause_hours": reminder.PauseHours},
		"race":    raceSiteInfo(racing.Current()), // 動物競賽（2026-12-10）
		"academy": academySiteInfo(),              // 農業學院、商隊貿易（2026-12-11）
		"caravan": caravanSiteInfo(),
		"market":  marketSiteInfo(), // 玩家市集與借花粉（2026-12-18）
	}
}

func marketSiteInfo() map[string]any {
	c := market.Current()
	return map[string]any{"enabled": c.Enabled, "open_gold": c.OpenGold, "base_slots": c.Slots(1), "slot_step": c.SlotStep,
		"max_slots": c.Slots(market.MaxLevel), "list_hours": c.ListHours, "list_fee_pct": c.ListFeePct, "list_fee_min": c.ListFeeMin,
		"list_fee_max": c.ListFeeMax, "trade_fee_pct": c.TradeFeePct, "seed_price_x": c.SeedPriceX, "item_price_x": c.ItemPriceX,
		"buyer_day_cap": c.BuyerDayCap, "pair_day_cap": c.PairDayCap, "resale_hours": c.ResaleHours, "min_level": c.MinLevel,
		"min_farm_days": c.MinFarmDays, "pollen_system_fee": c.PollenSystemFee, "pollen_fee_pct": c.PollenFeePct,
		"pollen_fee_x": c.PollenFeeX, "pollen_open_max": c.PollenOpenMax, "pollen_per_seed_day": c.PollenPerSeedDay,
		"pollen_per_borrow_day": c.PollenPerBorrowDay,
		// 小攤位、收購單、官方收購（2026-12-25）
		"stall_slots": c.StallSlots, "order_slots": c.OrderSlots, "order_hours": c.OrderHours, "official_count": c.OfficialCount,
		"official_value": c.OfficialValue, "official_pct": c.OfficialPct, "official_share_pct": c.OfficialSharePct}
}

func academySiteInfo() map[string]any {
	c := academy.Current()
	return map[string]any{"enabled": c.Enabled, "min_level": c.MinLevel, "max_level": academy.MaxLevel, "base_price": c.BasePrice,
		"growth_pct": c.GrowthPct, "hour_cap": c.HourCap, "feast_days": c.FeastDays, "tide_minutes": c.TideMinutes,
		"angler_slip_pct": c.AnglerSlipPct}
}

func caravanSiteInfo() map[string]any {
	c := caravan.Current()
	routes := make([]map[string]any, len(caravan.RouteOrder))
	for i, code := range caravan.RouteOrder {
		r := caravan.Routes[code]
		routes[i] = map[string]any{"name": r.Name, "emoji": r.Emoji, "level": c.UnlockLevel(code), "hours": c.Routes[code].Hours}
	}
	return map[string]any{"enabled": c.Enabled, "min_level": c.MinLevel, "routes": routes, "toll_pct": c.TollPct,
		"rob_pct": c.Rob[0], "slot_price": c.SlotPrice}
}

// raceSiteInfo 介紹網站的動物競賽數值（不含直播頻道與邀請連結）。
func raceSiteInfo(c *racing.Config) map[string]any {
	return map[string]any{"enabled": c.Enabled, "min_level": c.MinLevel, "racer_price": c.RacerPrice, "train_free": c.TrainFree,
		"gear_pct": c.GearPct, "gear_uses": c.GearUses, "retire_races": c.RetireRaces, "npc_fill": c.NPCFill, "cycle_days": c.CycleDays,
		"entry_fee": c.EntryFee, "race_hour": c.RaceHour, "heat_min": c.HeatMin, "bet_min": c.BetMin,
		"bet_max_per_meet": c.BetMaxPerMet, "min_mult": c.MinMult[:]}
}

// cupTicketsGuide 釣魚大賽前三名的 🎫 出航券（介紹網站用）：每一名一列 {名稱, 張數}。
func cupTicketsGuide(cup *fishcup.Config) [][]map[string]any {
	out := make([][]map[string]any, len(cup.Prizes))
	for i := range cup.Prizes {
		out[i] = []map[string]any{}
		for _, x := range cup.Tickets(i+1, cup.MinParticipants) {
			out[i] = append(out[i], map[string]any{"name": boat.ItemLabel(x.Code), "qty": x.Qty})
		}
	}
	return out
}
