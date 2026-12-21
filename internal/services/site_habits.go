package services

// 介紹網站「🎐 看浮標、🐟 魚的招式、🐋 巨物」（2026-12-21 釣魚深化 v9，第 6 批）：數值從目前的設定讀，例子從魚種資料挑。

import (
	"fmt"

	"farmgm/internal/db/models"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
)

var biteEmoji = map[string]string{"strike": "🦈", "nibble": "🐟", "wary": "🧠", "drag": "🐢"}

// habitExamples 每種習性挑幾條魚當例子（依魚種排序，最多 n 條）。
func habitExamples(types []models.FishType, n int, ok func(models.FishType) bool) []string {
	out := []string{}
	for _, f := range types {
		if ok(f) && len(out) < n {
			out = append(out, f.Emoji+" "+f.Name)
		}
	}
	return out
}

func habitsGuide(types []models.FishType) map[string]any {
	h := boat.Current().Habits
	moves := h.Moves()
	bites := []map[string]any{}
	for _, b := range fishing.Bites {
		r := fishing.BiteNibbles[b]
		times := fmt.Sprintf("%d～%d 次", r[0], r[1])
		note := "—"
		switch {
		case r[1] == 0:
			times = "0 次，直接沉"
		case r[0] == r[1]:
			times = fmt.Sprintf("%d 次", r[0])
		}
		switch b {
		case "wary":
			note = "試探比較多，真咬前會停比較久"
		case "drag":
			note = fmt.Sprintf("浮標是「慢慢被拖走」，反應時間 +%s 秒", pyG(float64(h.DragReactMs)/1000))
		}
		bites = append(bites, map[string]any{"label": biteEmoji[b] + " " + fishing.BiteNames[b], "nibbles": times, "note": note,
			"fish": habitExamples(types, 4, func(f models.FishType) bool { return f.Bite == b })})
	}
	chance := func(t string) string {
		if p := moves.Pct[t]; p > 0 {
			return fmt.Sprintf("（每回合 %d%%）", p)
		}
		return ""
	}
	tempers := []map[string]any{}
	for _, t := range fishing.Tempers {
		var move, counter string
		switch t {
		case "school":
			move, counter = "沒有招式，少拉 1 下", "照提示收線（新手最好釣）"
		case "burrow":
			move, counter = fmt.Sprintf("🪨 鑽進礁石，吸住 %d 回合", fishing.BurrowTurns), "只能按 ⏳ 等待把牠等出來；這時收線張力 ×2"
		case "dash":
			move, counter = fmt.Sprintf("🚀 連續衝刺 %d～%d 回合", fishing.DashTurns[0], fishing.DashTurns[1]), "按 ⏳ 等待或 ↩️ 放線，衝完再收"
		case "jump":
			move, counter = "🐬 跳出水面甩頭", "一定要按 ↩️ 放線；收線或等待魚鉤會被甩掉（🛟 保險扣可以救）"
		case "roll":
			move, counter = fmt.Sprintf("竄向一邊的次數 +%d", fishing.RollDodges), "專心看方向，左右壓對"
		case "coil":
			move, counter = "🌀 纏線：每次竄動往同一邊連竄 2 次", "同一邊連壓 2 次；第二次壓錯張力加倍"
		case "heavy":
			move, counter = fmt.Sprintf("很少衝刺，但多拉 %d 下", fishing.HeavyPulls), "耐心收線，注意連續收線的張力"
		case "ink":
			move, counter = "🖤 噴墨：下一回合看不到魚的動作提示", "憑上一回合判斷；不確定就按 ⏳ 等待"
		}
		tempers = append(tempers, map[string]any{"label": fishing.TemperEmoji[t] + " " + fishing.TemperNames[t], "move": move,
			"chance": chance(t), "counter": counter, "fish": habitExamples(types, 4, func(f models.FishType) bool { return f.Temper == t })})
	}
	mc := h.Method
	tideFish := func(tide string) []string {
		return habitExamples(types, 12, func(f models.FishType) bool { return f.Tide != nil && *f.Tide == tide })
	}
	methods := []map[string]any{
		{"label": fishing.MethodNames[fishing.MethodFloat], "where": "🏞️ 小溪、🌊 海岸、⛵ 外海（🌀 深海不能用）",
			"effect": fmt.Sprintf("「上層」的魚出現機會 ×%d；浮標最好判斷", mc.LayerWeight)},
		{"label": fishing.MethodNames[fishing.MethodBottom], "where": "全部",
			"effect": fmt.Sprintf("「底層」的魚 ×%d；巨物 %s；上鉤等待 +%d%%；看竿尖判斷（試探和真咬比較像）", mc.LayerWeight,
				pyG(float64(h.GiantBottomBP)/100)+"%", mc.BottomWaitPct)},
		{"label": fishing.MethodNames[fishing.MethodLure], "where": "全部（⛵ 外海、🌀 深海要用 🪝 鐵板假餌）",
			"effect": fmt.Sprintf("不用魚餌（要裝假餌）；掠食魚 ×%d、其他魚 ×%s；上鉤等待 −%d%%；沒有試探；拉扯多 %d 下",
				mc.PredatorWeight, pyG(float64(mc.LureOtherPct)/100), mc.LureWaitPct, mc.LurePulls)},
	}
	qc := boat.Current().Quests // 📜 漁會委託（第 8 批）
	quests := map[string]any{
		"gold": [][]int{qc.GoldCreek, qc.GoldCoast, qc.GoldSea}, "item_pct": qc.ItemPct, "reroll_cost": qc.RerollCost,
		"deliver_pct": qc.DeliverPct, "per_day": boat.QuestsPerDay, "giant_days": boat.QuestGiantDays,
	}
	return map[string]any{
		"quests":  quests,
		"methods": methods, "tide_rare_pct": float64(mc.RisingRareBP) / 100, "tide_epic_pct": float64(mc.RisingEpicBP) / 100,
		"tide_wait_pct": mc.FallingWaitPct, "tide_weight": mc.TideWeight,
		"rising_fish": tideFish(fishing.TideRising), "falling_fish": tideFish(fishing.TideFalling),
		"net_max_kg": fishing.NetMaxG / 1000,
		"bites":      bites, "tempers": tempers, "move_max": moves.Max, "scare_seconds": h.ScareSeconds,
		"giant_pct": float64(h.GiantBP) / 100, "giant_weight_pct": h.GiantWeightPct, "giant_price_pct": h.GiantPricePct,
		"giant_pulls": h.GiantPulls, "giant_dodges": h.GiantDodges,
	}
}
