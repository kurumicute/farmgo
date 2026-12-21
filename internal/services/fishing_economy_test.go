package services

// 📊 釣魚經濟儀表板（2026-12-21 釣魚深化第 10 批）：交易紀錄分類、各釣點賣魚、箱形圖、上週同一天比較。

import (
	"testing"

	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
)

func TestFiveNumbers(t *testing.T) {
	if fiveNumbers(nil) != [5]int{} || fiveNumbers([]int{7}) != [5]int{7, 7, 7, 7, 7} {
		t.Fatal(fiveNumbers(nil), fiveNumbers([]int{7}))
	}
	if got := fiveNumbers([]int{50, 10, 40, 20, 30}); got != [5]int{10, 20, 30, 40, 50} {
		t.Fatal(got)
	}
}

func TestFishingEconomy(t *testing.T) {
	e := setup(t)
	m := NewMonitorService(e.d, e.clock)
	before := must[*FishEconomy](t)(m.FishingEconomy(e.ctx, 14))
	sum := func(s []FishEconomySeries, key string) int {
		for _, x := range s {
			if x.Key == key {
				n := 0
				for _, v := range x.Values {
					n += v
				}
				return n
			}
		}
		t.Fatal("沒有", key)
		return 0
	}
	// 出航（出航費 item_code = fishing_trip）＋保養
	pid := e.sailor(5, "deep_sea_bait")
	e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
	// 賣魚、事件、委託、換委託、船上道具、引擎故障：直接寫交易紀錄（分類只看 event_type 與 item_code）
	farm := e.farmID(pid)
	ins := func(ev, code string, gold int) {
		e.exec(`INSERT INTO game_transactions (farm_id, event_type, item_code, quantity, gold_delta, description, created_at)
			VALUES ($1, $2, NULLIF($3, ''), 1, $4, 'test', $5)`, farm, ev, code, gold, e.clock.Now())
	}
	ins("fish_sell", "", 1000)
	ins("fish_sell", "event_"+boat.EvChest, 300)
	ins("quest_reward", "fishing_quest", 500)
	ins("quest_reward", "", 9999) // 不是釣魚委託（社群任務），不算
	ins("buy_item", "fishing_quest", -200)
	ins("buy_item", boat.ServiceItemCode, -25_000)
	ins("fishing_buy", boat.ShopItems[0], -400)
	ins("fishing_buy", "event_"+boat.EvEngine, -150)
	got := must[*FishEconomy](t)(m.FishingEconomy(e.ctx, 14))
	if len(got.Days) != 14 || len(got.Income[0].Values) != 14 || len(got.Boxes) != 4 {
		t.Fatalf("%d %d %d", len(got.Days), len(got.Income[0].Values), len(got.Boxes))
	}
	fee := boat.TripFee(fishing.SpotOffshore)
	for _, c := range []struct {
		s, old []FishEconomySeries
		key    string
		want   int
	}{
		{got.Income, before.Income, "sell", 1000}, {got.Income, before.Income, "event", 300}, {got.Income, before.Income, "quest", 500},
		{got.Expense, before.Expense, "reroll", 200}, {got.Expense, before.Expense, "service", 25_000},
		{got.Expense, before.Expense, "item", 400}, {got.Expense, before.Expense, "engine", 150}, {got.Expense, before.Expense, "trip", fee},
		{got.Counts, before.Counts, "trips", 1}, {got.Counts, before.Counts, "quests", 1}, {got.Counts, before.Counts, "services", 1},
	} {
		if d := sum(c.s, c.key) - sum(c.old, c.key); d != c.want {
			t.Errorf("%s 多了 %d，應該是 %d", c.key, d, c.want)
		}
	}
	if got.TodaySales-before.TodaySales != 1000 {
		t.Fatal(got.TodaySales, before.TodaySales)
	}
	// 各釣點賣魚：照魚種的釣點加總售價
	e.exec(`INSERT INTO farm_fish (farm_id, fish_code, rarity, weight_g, price, caught_at, sold_at, sold_price)
		SELECT $1, code, rarity, 100, 777, $2, $2, 777 FROM fish_types WHERE spot = 2 ORDER BY code LIMIT 1`, farm, e.clock.Now())
	got = must[*FishEconomy](t)(m.FishingEconomy(e.ctx, 14))
	if sum(got.SpotSales, "2")-sum(before.SpotSales, "2") < 777 {
		t.Fatal(got.SpotSales)
	}
	if week := must[*FishEconomy](t)(m.FishingEconomy(e.ctx, 7)); len(week.Days) != 7 || week.Days[6] != got.Days[13] {
		t.Fatal(week.Days, got.Days)
	}
	// 箱形圖：這位玩家今天有釣魚收入（賣魚＋事件＋委託），等級 30 在「Lv.13 以上」
	if b := got.Boxes[3]; b.Samples < 1 || b.Box[4] < 1800 {
		t.Fatalf("%+v", b)
	}
}
