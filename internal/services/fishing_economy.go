package services

// 📊 釣魚經濟儀表板（2026-12-21 釣魚深化 v10，第 10 批，設計第 24 節）：管理網站「釣魚經濟」頁（ECharts）的資料。
// 資料直接從交易紀錄（game_transactions）與魚的販售紀錄（farm_fish.sold_price）查，不另外存。只有登入的管理員看得到。
//
// 分類（交易紀錄的 event_type ＋ item_code）：
//   - 收入：賣魚 = fish_sell（item_code 不是 event_ 開頭）；隨機事件 = fish_sell 的 event_*；委託 = quest_reward 的 fishing_quest
//   - 支出：出航費 = fishing_buy 的 fishing_trip；船上道具 = fishing_buy 的 boat.ShopItems；引擎故障 = fishing_buy 的 event_engine；
//     老漁夫的押金、幽靈船長的貝殼 = fishing_buy 的 event_dare、event_ghost（從隨機事件的收入扣掉）；釣具魚餌 = 其他 fishing_buy；漁船 = buy_item 的 fishing_boat；保養 = buy_item 的 boat_service；換委託 = buy_item 的 fishing_quest

import (
	"context"
	"slices"
	"sort"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/db"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
)

// FishEconomySeries 一條線（或一組長條）：每天一個值，順序同 FishEconomy.Days。
type FishEconomySeries struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Values []int  `json:"values"`
}

// FishEconomyBox 箱形圖的一組：最少、第 1 四分位數、中位數、第 3 四分位數、最多（每人每天的釣魚收入）。
type FishEconomyBox struct {
	Label   string `json:"label"`
	Samples int    `json:"samples"`
	Box     [5]int `json:"box"`
}

// FishEconomy 釣魚經濟儀表板。
type FishEconomy struct {
	Days        []string            `json:"days"` // 台灣日期，舊到新
	Income      []FishEconomySeries `json:"income"`
	Expense     []FishEconomySeries `json:"expense"`
	SpotSales   []FishEconomySeries `json:"spot_sales"` // 各釣點每天賣魚金額
	Counts      []FishEconomySeries `json:"counts"`     // 出航、委託領取、保養次數
	Boxes       []FishEconomyBox    `json:"boxes"`      // 依農場等級分組
	TodaySales  int                 `json:"today_sales"`
	LastWeek    int                 `json:"last_week_sales"` // 上週同一天
	ChangePct   *float64            `json:"change_pct"`      // 和上週同一天比較（上週是 0 時 null）
	GeneratedAt time.Time           `json:"generated_at"`
}

var fishLevelBands = []struct {
	label  string
	lo, hi int
}{{"Lv.1～5", 1, 5}, {"Lv.6～9", 6, 9}, {"Lv.10～12", 10, 12}, {"Lv.13 以上", 13, 1 << 30}}

// FishingEconomy 最近 days 天（含今天）的釣魚經濟。
func (m *MonitorService) FishingEconomy(ctx context.Context, days int) (*FishEconomy, error) {
	now := m.Now()
	local := now.In(clock.TaipeiTZ)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, clock.TaipeiTZ)
	// 上週同一天要比較，所以至少查 8 天
	queryDays := max(days, 8)
	start := today.AddDate(0, 0, -(queryDays - 1))
	return readOnlyValue(ctx, m, func(t *db.Tx) (*FishEconomy, error) {
		out := &FishEconomy{GeneratedAt: now}
		index := map[string]int{}
		var all []string
		for i := range queryDays {
			d := start.AddDate(0, 0, i).Format("2006-01-02")
			index[d] = i
			all = append(all, d)
		}
		series := func(defs [][2]string) []FishEconomySeries {
			var s []FishEconomySeries
			for _, d := range defs {
				s = append(s, FishEconomySeries{Key: d[0], Label: d[1], Values: make([]int, queryDays)})
			}
			return s
		}
		out.Income = series([][2]string{{"sell", "賣魚"}, {"event", "隨機事件"}, {"quest", "漁會委託"}})
		out.Expense = series([][2]string{{"gear", "釣具魚餌"}, {"item", "船上道具"}, {"trip", "出航費"}, {"service", "保養"},
			{"boat", "買漁船"}, {"engine", "引擎故障"}, {"reroll", "換委託"}})
		out.SpotSales = series([][2]string{{"0", fishing.SpotLabel(0)}, {"1", fishing.SpotLabel(1)}, {"2", fishing.SpotLabel(2)},
			{"3", fishing.SpotLabel(3)}, {"4", fishing.SpotLabel(4)}})
		out.Counts = series([][2]string{{"trips", "出航次數"}, {"quests", "委託領取"}, {"services", "保養次數"}})
		at := func(s []FishEconomySeries, key string) []int {
			for _, x := range s {
				if x.Key == key {
					return x.Values
				}
			}
			return nil
		}
		// 交易紀錄：依日期、分類加總（參數化查詢；只查需要的事件類型與日期範圍，走 created_at 索引）
		rows, err := t.Query(ctx, `SELECT to_char(created_at AT TIME ZONE 'Asia/Taipei', 'YYYY-MM-DD') AS day, event_type,
				COALESCE(item_code, ''), SUM(gold_delta)::bigint, COUNT(*)::bigint
			FROM game_transactions
			WHERE created_at >= $1 AND event_type IN ('fish_sell', 'quest_reward', 'fishing_buy', 'buy_item')
			GROUP BY 1, 2, 3`, start.UTC())
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var day, ev, code string
			var gold, count int64
			if err := rows.Scan(&day, &ev, &code, &gold, &count); err != nil {
				rows.Close()
				return nil, err
			}
			i, ok := index[day]
			if !ok {
				continue
			}
			g, n := int(gold), int(count)
			switch {
			case ev == "fish_sell" && len(code) > 6 && code[:6] == "event_":
				at(out.Income, "event")[i] += g
			case ev == "fishing_buy" && (code == "event_"+boat.EnDare || code == "event_"+boat.EnGhost): // 🧓 押金、👻 貝殼：從隨機事件的收入扣掉
				at(out.Income, "event")[i] += g
			case ev == "fish_sell":
				at(out.Income, "sell")[i] += g
			case ev == "quest_reward" && code == "fishing_quest":
				at(out.Income, "quest")[i] += g
				at(out.Counts, "quests")[i] += n
			case ev == "fishing_buy" && code == boat.TripItemCode:
				at(out.Expense, "trip")[i] -= g
				at(out.Counts, "trips")[i] += n
			case ev == "fishing_buy" && code == "event_"+boat.EvEngine:
				at(out.Expense, "engine")[i] -= g
			case ev == "fishing_buy" && slices.Contains(boat.ShopItems, code):
				at(out.Expense, "item")[i] -= g
			case ev == "fishing_buy":
				at(out.Expense, "gear")[i] -= g
			case ev == "buy_item" && code == boat.ServiceItemCode:
				at(out.Expense, "service")[i] -= g
				at(out.Counts, "services")[i] += n
			case ev == "buy_item" && code == boat.ToolCode:
				at(out.Expense, "boat")[i] -= g
			case ev == "buy_item" && code == "fishing_quest":
				at(out.Expense, "reroll")[i] -= g
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		// 各釣點賣魚：魚自己的售價紀錄（一次賣很多種魚時交易紀錄分不出釣點）
		rows, err = t.Query(ctx, `SELECT to_char(f.sold_at AT TIME ZONE 'Asia/Taipei', 'YYYY-MM-DD'), t.spot, SUM(f.sold_price)::bigint
			FROM farm_fish f JOIN fish_types t ON t.code = f.fish_code
			WHERE f.sold_at >= $1 AND f.sold_price IS NOT NULL GROUP BY 1, 2`, start.UTC())
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var day string
			var spot int
			var gold int64
			if err := rows.Scan(&day, &spot, &gold); err != nil {
				rows.Close()
				return nil, err
			}
			if i, ok := index[day]; ok && spot >= 0 && spot < len(out.SpotSales) {
				out.SpotSales[spot].Values[i] += int(gold)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		// 每人每天的釣魚收入（賣魚＋事件＋委託；有收入的人才算一筆），依目前的農場等級分組
		boxStart := today.AddDate(0, 0, -(days - 1))
		rows, err = t.Query(ctx, `SELECT f.level, SUM(g.gold_delta)::bigint
			FROM game_transactions g JOIN farms f ON f.id = g.farm_id
			WHERE g.created_at >= $1 AND (g.event_type = 'fish_sell' OR (g.event_type = 'quest_reward' AND g.item_code = 'fishing_quest'))
			GROUP BY g.farm_id, f.level, to_char(g.created_at AT TIME ZONE 'Asia/Taipei', 'YYYY-MM-DD')
			HAVING SUM(g.gold_delta) > 0`, boxStart.UTC())
		if err != nil {
			return nil, err
		}
		samples := make([][]int, len(fishLevelBands))
		for rows.Next() {
			var level int
			var gold int64
			if err := rows.Scan(&level, &gold); err != nil {
				rows.Close()
				return nil, err
			}
			for b, band := range fishLevelBands {
				if level >= band.lo && level <= band.hi {
					samples[b] = append(samples[b], int(gold))
				}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		for b, band := range fishLevelBands {
			out.Boxes = append(out.Boxes, FishEconomyBox{Label: band.label, Samples: len(samples[b]), Box: fiveNumbers(samples[b])})
		}
		// 今天和上週同一天的賣魚金額
		last := queryDays - 1
		out.TodaySales, out.LastWeek = at(out.Income, "sell")[last], at(out.Income, "sell")[last-7]
		if out.LastWeek > 0 {
			pct := float64(out.TodaySales-out.LastWeek) * 100 / float64(out.LastWeek)
			out.ChangePct = &pct
		}
		// 只回傳要畫的天數
		cut := queryDays - days
		out.Days = all[cut:]
		for _, group := range [][]FishEconomySeries{out.Income, out.Expense, out.SpotSales, out.Counts} {
			for i := range group {
				group[i].Values = group[i].Values[cut:]
			}
		}
		return out, nil
	})
}

// fiveNumbers 箱形圖的五個數字（四分位數用線性內插）；沒有資料時全是 0。
func fiveNumbers(v []int) [5]int {
	if len(v) == 0 {
		return [5]int{}
	}
	s := slices.Clone(v)
	sort.Ints(s)
	q := func(p float64) int {
		pos := p * float64(len(s)-1)
		lo := int(pos)
		if lo+1 >= len(s) {
			return s[lo]
		}
		return s[lo] + int(float64(s[lo+1]-s[lo])*(pos-float64(lo)))
	}
	return [5]int{s[0], q(0.25), q(0.5), q(0.75), s[len(s)-1]}
}
