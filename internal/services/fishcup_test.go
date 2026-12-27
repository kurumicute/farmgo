package services

// 週末釣魚大賽（Go 版新增，2026-12-04）：只算比賽期間、在伺服器裡手動釣到的指定魚，成績只往上；週一結算可以重跑。

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishcup"
	"farmgm/internal/game/fishing"
)

func TestFishingCup(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	pids := []int64{e.farmer("阿明", g), e.farmer("小美", g), e.farmer("小華", g)}
	e.setFishingSettings(successPct(100))
	e.fisher(7)
	thu := time.Date(2026, 12, 3, 10, 0, 0, 0, clock.TaipeiTZ)
	e.clock.Set(thu)
	cup := e.fov(pids[0]).Cup
	if cup == nil || cup.Running || cup.Fish.Code == "" || !cup.StartsAt.Equal(time.Date(2026, 12, 5, 0, 0, 0, 0, clock.TaipeiTZ)) {
		t.Fatalf("週四只有預告：%+v", cup)
	}
	target := cup.Fish.Code
	old := pickFish
	pickFish = func(pools map[string][]models.FishType, _ string, _ fishing.RNG, _ func(models.FishType) float64) (models.FishType, bool) {
		for _, list := range pools {
			for _, f := range list {
				if f.Code == target {
					return f, true
				}
			}
		}
		return models.FishType{}, false
	}
	defer func() { pickFish = old }()

	gf := e.f.InGroupContext(&g)
	land := func(pid int64) FishingView {
		t.Helper()
		v := e.view(gf.StartFishing(e.ctx, pid))
		e.clock.Set(v.BiteAt)
		r := e.fight(pid, e.view(gf.HookFish(e.ctx, pid, v.ID)))
		if r.Status != "landed" {
			t.Fatal(r.Status)
		}
		return r
	}
	for _, pid := range pids {
		e.setGoldRecorded(pid, 10_000) // 有交易紀錄（equipStarter 直接改金幣），最後才能檢查金幣與交易紀錄一致
		e.ok(e.f.BuyFishingGear(e.ctx, pid, "bamboo_rod", 1))
		e.ok(e.f.BuyFishingGear(e.ctx, pid, "basic_line", 1))
		e.ok(e.f.BuyFishingGear(e.ctx, pid, "worm_bait", 20))
	}
	// 比賽期間外不算
	if r := land(pids[0]); r.CupNote != "" {
		t.Fatal("週四不算：", r.CupNote)
	}
	e.clock.Set(time.Date(2026, 12, 5, 9, 0, 0, 0, clock.TaipeiTZ))
	for _, pid := range pids {
		if r := land(pid); !strings.Contains(r.CupNote, "釣魚大賽") {
			t.Fatal(r.CupNote)
		}
	}
	// 沒有在伺服器裡釣（沒有群組）不算
	v := e.view(e.f.StartFishing(e.ctx, pids[0]))
	e.clock.Set(v.BiteAt)
	if r := e.fight(pids[0], e.view(e.f.HookFish(e.ctx, pids[0], v.ID))); r.CupNote != "" {
		t.Fatal("私訊裡釣的不算", r.CupNote)
	}
	land(pids[0])
	if e.scalar("SELECT count(*) FROM fishing_cup_entries") != 3 || e.scalar("SELECT catches FROM fishing_cup_entries e JOIN farms f ON f.id = e.farm_id WHERE f.player_id = $1", pids[0]) != 2 {
		t.Fatal("每人一列，次數累加")
	}
	if e.scalar("SELECT count(*) FROM fishing_cup_entries e JOIN farm_fish f ON f.id = e.best_fish_id WHERE f.weight_g = e.best_weight_g") != 3 {
		t.Fatal("最佳成績指向最重的那條魚")
	}
	st := must[FishingOverview](t)(gf.FishingOverview(e.ctx, pids[1])).Cup
	if !st.Running || !st.HasGroup || st.Participants != 3 || st.Mine == nil || len(st.Top) != 3 {
		t.Fatalf("%+v", st)
	}
	board := must[CupBoard](t)(gf.FishingCupBoard(e.ctx, pids[1], 1))
	if len(board.Rows) != 3 || board.Rows[0].WeightG < board.Rows[2].WeightG || board.Mine == nil {
		t.Fatalf("%+v", board)
	}

	// 週一結算：前三名 50,000／30,000／10,000＋參加獎 100、出航券（2026-12-27）；冠軍名牌；重跑不重複發
	e.clock.Set(time.Date(2026, 12, 7, 1, 0, 0, 0, clock.TaipeiTZ))
	before := map[int64]int{}
	for _, pid := range pids {
		before[pid] = e.gold(pid)
	}
	if n := must[int](t)(e.wb.SettleFishingCups(e.ctx)); n != 1 {
		t.Fatal(n)
	}
	if n := must[int](t)(e.wb.SettleFishingCups(e.ctx)); n != 0 {
		t.Fatal("重跑不重複", n)
	}
	got := map[int]string{} // 金幣 → 深海、外海出航券
	for _, pid := range pids {
		got[e.gold(pid)-before[pid]] = fmt.Sprint(e.itemQty(pid, boat.ItemTicketAbyss), e.itemQty(pid, boat.ItemTicketOffshore))
	}
	if got[50_100] != "2 0" || got[30_100] != "0 2" || got[10_100] != "0 1" {
		t.Fatal(got)
	}
	if e.scalar(`SELECT count(*) FROM game_transactions WHERE event_type = 'competition_reward' AND item_code IN ($1, $2)`, boat.ItemTicketAbyss, boat.ItemTicketOffshore) != 3 ||
		e.scalar(`SELECT (results->0->'tickets'->>'ticket_abyss')::int FROM fishing_cups`) != 2 {
		t.Fatal("出航券的交易紀錄與結果")
	}
	if e.scalar("SELECT count(*) FROM farm_cosmetics WHERE code = 'fish_champion'") != 1 ||
		e.scalar("SELECT participants FROM fishing_cups") != 3 {
		t.Fatal("名牌與結果")
	}
	// 8 週後清掉成績
	e.clock.Set(time.Date(2027, 2, 8, 1, 0, 0, 0, clock.TaipeiTZ))
	must[int](t)(e.wb.SettleFishingCups(e.ctx))
	if e.scalar("SELECT count(*) FROM fishing_cup_entries") != 0 {
		t.Fatal("清除舊成績")
	}
	e.invariant()
}

func TestFishingCupNeedsThree(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	a, b := e.farmer("阿明", g), e.farmer("小美", g)
	e.exec(`INSERT INTO fishing_cup_entries (week_start, group_id, farm_id, best_weight_g, best_at)
		SELECT '2026-12-05', $1, id, 100 + id, '2026-12-05 10:00+08' FROM farms`, g)
	e.clock.Set(time.Date(2026, 12, 8, 9, 0, 0, 0, clock.TaipeiTZ))
	ga, gb := e.gold(a), e.gold(b)
	must[int](t)(e.wb.SettleFishingCups(e.ctx))
	if e.gold(a)-ga != 100 || e.gold(b)-gb != 100 {
		t.Fatal("不到 3 人只發參加獎", e.gold(a)-ga, e.gold(b)-gb)
	}
	if e.scalar(`SELECT count(*) FROM inventory_items WHERE item_code LIKE 'ticket_%'`)+e.scalar(`SELECT count(*) FROM farm_cosmetics WHERE code = 'fish_champion'`) != 0 {
		t.Fatal("不到 3 人不發出航券與名牌")
	}
}

// 輪流換釣點（第 9 批）：海岸週的指定魚是海岸的魚，獎勵 2 倍。
func TestFishingCupCoastWeekDoubles(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	a, b := e.farmer("阿明", g), e.farmer("小美", g)
	week := fishcup.RotationStart.AddDate(0, 0, 7) // 海岸週
	if fishcup.WeekSpot(week) != fishing.SpotCoast {
		t.Fatal("rotation")
	}
	e.exec(`INSERT INTO fishing_cup_entries (week_start, group_id, farm_id, best_weight_g, best_at)
		SELECT $1::date, NULL, id, 100 + id, $2 FROM farms`, fishcup.WeekKey(week), week.Add(10*time.Hour))
	e.clock.Set(week.AddDate(0, 0, 3))
	ga, gb := e.gold(a), e.gold(b)
	must[int](t)(e.wb.SettleFishingCups(e.ctx))
	join := fishcup.Current().ParticipationGold * 2
	if e.gold(a)-ga != join || e.gold(b)-gb != join {
		t.Fatal(e.gold(a)-ga, e.gold(b)-gb)
	}
	code := e.text(`SELECT fish_code FROM fishing_cups WHERE week_start = $1::date`, fishcup.WeekKey(week))
	if spot := e.scalar(`SELECT spot FROM fish_types WHERE code = $1`, code); spot != fishing.SpotCoast {
		t.Fatal(code, spot)
	}
}

// 2027-01-02 那一場起全伺服器一起比（2026-12-27 使用者要求）：在哪個伺服器、私訊釣都算，每座農場一個成績、全部一份獎品；
// 前一場照各伺服器自己的成績結算。
func TestGlobalFishingCup(t *testing.T) {
	e := setup(t)
	g1, g2 := e.group("甲群"), e.group("乙群")
	a, b, c := e.farmer("阿明", g1), e.farmer("小美", g2), e.farmer("小華", g2)
	pids := []int64{a, b, c}
	e.setFishingSettings(successPct(100))
	week := fishcup.GlobalStart
	prev := week.AddDate(0, 0, -7)
	for _, g := range []int64{g1, g2} { // 前一場：同三座農場在兩個伺服器都有成績
		e.exec(`INSERT INTO fishing_cup_entries (week_start, group_id, farm_id, best_weight_g, best_at)
			SELECT $2::date, $1, id, 1000 - id, $3 FROM farms`, g, fishcup.WeekKey(prev), prev.Add(10*time.Hour))
	}
	e.clock.Set(week.Add(-time.Hour))
	cup := e.fov(a).Cup
	if cup == nil || cup.Running || !cup.Global || !cup.StartsAt.Equal(week) {
		t.Fatalf("週五預告全伺服器的比賽：%+v", cup)
	}
	if board := must[CupBoard](t)(e.f.InGroupContext(&g1).FishingCupBoard(e.ctx, a, 1)); board.Global || board.Participants != 3 {
		t.Fatalf("上一場還是各伺服器自己的：%+v", board)
	}
	cast := func(groupID *int64, pid int64, weight int) string {
		t.Helper()
		note := must[string](t)(inTx(e.ctx, e.f.GameService, func(tx *db.Tx) (string, error) {
			farm, err := e.f.lockedFarm(e.ctx, tx, pid)
			if err != nil {
				return "", err
			}
			fish, _, err := db.QueryValue[int64](e.ctx, tx, `INSERT INTO farm_fish (farm_id, fish_code, rarity, weight_g, price, caught_at)
				VALUES ($1, $2, 'common', $3, 10, $4) RETURNING id`, farm.ID, cup.Fish.Code, weight, e.clock.Now())
			if err != nil {
				return "", err
			}
			return e.f.cupCatch(e.ctx, tx, farm, &models.FishingSession{ContextGroupID: groupID, FishCode: cup.Fish.Code, WeightG: weight,
				StartedAt: e.clock.Now()}, fish, e.clock.Now())
		}))
		e.clock.Advance(60)
		return note
	}
	e.clock.Set(week.Add(time.Hour))
	cast(&g1, a, 500)
	cast(&g2, b, 800)
	cast(nil, c, 700) // 私訊
	if note := cast(&g2, a, 600); !strings.Contains(note, "第 3 名") {
		t.Fatal("換伺服器釣也是同一個成績、同一個排名：", note)
	}
	if n := e.scalar(`SELECT count(*) FROM fishing_cup_entries WHERE week_start = $1::date AND group_id IS NULL`, fishcup.WeekKey(week)); n != 3 {
		t.Fatal("每座農場一列", n)
	}
	for _, g := range []*int64{&g1, &g2, nil} { // 哪裡看都是同一份排名
		svc := e.f.InGroupContext(g)
		st := must[FishingOverview](t)(svc.FishingOverview(e.ctx, a)).Cup
		if !st.Running || !st.Global || !st.HasGroup || st.Participants != 3 || st.Mine == nil || st.Mine.Rank != 3 || st.Mine.WeightG != 600 || st.Top[0].WeightG != 800 {
			t.Fatalf("%+v", st)
		}
		if board := must[CupBoard](t)(svc.FishingCupBoard(e.ctx, a, 1)); !board.Global || len(board.Rows) != 3 || board.Rows[0].Name != "小美的農場" || board.Mine == nil {
			t.Fatalf("%+v", board)
		}
	}
	// 週一結算：前一場兩個伺服器各一場＋全伺服器一場；重跑不重複
	settle := func(want int) map[int64]int {
		t.Helper()
		before, got := map[int64]int{}, map[int64]int{}
		for _, pid := range pids {
			before[pid] = e.gold(pid)
		}
		if n := must[int](t)(e.wb.SettleFishingCups(e.ctx)); n != want {
			t.Fatal(n, want)
		}
		for _, pid := range pids {
			got[pid] = e.gold(pid) - before[pid]
		}
		return got
	}
	if got := settle(2); got[a] != 2*50_100 || got[b] != 2*30_100 || got[c] != 2*10_100 {
		t.Fatal("前一場照各伺服器結算（比賽期間也會補結算）", got)
	}
	e.clock.Set(week.Add(fishcup.Duration + time.Hour))
	mult := fishcup.SpotMultiplier(fishcup.WeekSpot(week))
	if got := settle(1); got[a] != 10_100*mult || got[b] != 50_100*mult || got[c] != 30_100*mult {
		t.Fatal("全伺服器一份獎品", got)
	}
	settle(0)
	if n := e.scalar(`SELECT count(*) FROM fishing_cups WHERE group_id IS NULL AND participants = 3`); n != 1 {
		t.Fatal(n)
	}
	if n := e.scalar(`SELECT count(*) FROM game_transactions x JOIN farms f ON f.id = x.farm_id WHERE x.event_type = 'competition_reward'
		AND x.created_at >= $1 AND x.context_group_id IS DISTINCT FROM f.home_group_id`, week.Add(fishcup.Duration)); n != 0 {
		t.Fatal("交易紀錄算在自己的主群組", n)
	}
	// 日報：兩個伺服器公布同一位冠軍
	for _, g := range []int64{g1, g2} {
		lines := must[[]string](t)(inTx(e.ctx, e.f.GameService, func(tx *db.Tx) ([]string, error) { return cupNews(e.ctx, tx, g, week.AddDate(0, 0, 1)) }))
		if len(lines) != 1 || !strings.Contains(lines[0], "全伺服器釣魚大賽") || !strings.Contains(lines[0], "冠軍：**小美的農場**") {
			t.Fatal(lines)
		}
	}
	lines := must[[]string](t)(inTx(e.ctx, e.f.GameService, func(tx *db.Tx) ([]string, error) { return cupNews(e.ctx, tx, g1, week.AddDate(0, 0, -2)) }))
	if len(lines) != 1 || !strings.Contains(lines[0], "全伺服器") {
		t.Fatal(lines)
	}
}

// 海岸週的獎金 2 倍，出航券張數不變（2026-12-27）。
func TestFishingCupTicketsNotMultiplied(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	pids := []int64{e.farmer("阿明", g), e.farmer("小美", g), e.farmer("小華", g)}
	week := fishcup.RotationStart.AddDate(0, 0, 7) // 海岸週
	e.exec(`INSERT INTO fishing_cup_entries (week_start, group_id, farm_id, best_weight_g, best_at)
		SELECT $1::date, NULL, id, 1000 - id, $2 FROM farms`, fishcup.WeekKey(week), week.Add(10*time.Hour)) // 先建立的農場比較重
	e.clock.Set(week.AddDate(0, 0, 3))
	cfg := fishcup.Current()
	want := [][2]int{{2, 0}, {0, 2}, {0, 1}} // 深海、外海
	before := []int{e.gold(pids[0]), e.gold(pids[1]), e.gold(pids[2])}
	must[int](t)(e.wb.SettleFishingCups(e.ctx))
	for i, pid := range pids {
		if d := e.gold(pid) - before[i]; d != (cfg.Prizes[i]+cfg.ParticipationGold)*2 {
			t.Fatal(i, d)
		}
		if got := [2]int{e.itemQty(pid, boat.ItemTicketAbyss), e.itemQty(pid, boat.ItemTicketOffshore)}; got != want[i] {
			t.Fatal(i, got)
		}
	}
	e.invariant()
}

// 參加的人超過一頁時，每一頁都看得到自己的名次（2026-12-22 修正：原本要翻到自己那一頁才有）。
func TestFishingCupBoardMineOnEveryPage(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	var last int64
	for i := range fishcup.PageSize + 1 {
		last = e.farmer(fmt.Sprintf("玩家%d", i), g)
	}
	week := time.Date(2026, 12, 5, 0, 0, 0, 0, clock.TaipeiTZ)
	e.exec(`INSERT INTO fishing_cup_entries (week_start, group_id, farm_id, best_weight_g, best_at)
		SELECT $2::date, $1, id, 10000 - id, $3 FROM farms`, g, fishcup.WeekKey(week), week.Add(10*time.Hour))
	e.clock.Set(week.Add(12 * time.Hour))
	gf := e.f.InGroupContext(&g)
	for page := 1; page <= 2; page++ {
		b := must[CupBoard](t)(gf.FishingCupBoard(e.ctx, last, page))
		if b.Pages != 2 || b.Mine == nil || b.Mine.Rank != fishcup.PageSize+1 {
			t.Fatalf("第 %d 頁：%+v", page, b.Mine)
		}
	}
	out := e.farmer("沒參加", g)
	if b := must[CupBoard](t)(gf.FishingCupBoard(e.ctx, out, 1)); b.Mine != nil {
		t.Fatalf("%+v", b.Mine)
	}
}
