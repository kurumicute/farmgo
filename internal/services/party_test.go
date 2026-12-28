package services

// 組隊出航（2026-12-22，Migration 0067）：上船條件、招募逾時、出航券、共用魚艙、分錢結算、權限與並行。

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/repositories/repotest"
)

// crew n 個農場 Lv.30、金幣 1,000,000、裝好深海誘餌的玩家（都沒有船），所屬同一個伺服器；關閉隨機事件與漂流瓶。
func (e *env) crew(n int) []int64 {
	e.t.Helper()
	e.fisher(9)
	e.setFishingSettings(successPct(100))
	e.mustFeature(boat.ConfigKey, featurecfg.Value{"event_coast_bp": 0, "event_trip_bp": 0, "bottle_coast_bp": 0, "bottle_trip_bp": 0,
		"plank_bp": 0, "hull_bp": 0, "hull_pity": 10_000})
	g := e.group("主群組")
	var ids []int64
	for i := range n {
		pid := e.farmer(fmt.Sprint("船員", i), g)
		e.fisherWith(pid, "deep_sea_bait", 50)
		e.farmLevel(pid, 30, 1_000_000)
		ids = append(ids, pid)
	}
	return ids
}

// boatOf 給 pid 一艘 level 級的漁船。
func (e *env) boatOf(pid int64, level int) {
	e.t.Helper()
	e.ok(e.f.UpgradeBoat(e.ctx, pid))
	e.exec(`UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{level}', to_jsonb($1::int))::json
		WHERE tool_code = $2 AND farm_id = (SELECT id FROM farms WHERE player_id = $3)`, level, boat.ToolCode, pid)
	e.setGold(pid, 1_000_000)
}

// sail、report 和面板一樣先結算自己那一隊，再讀畫面。
func (e *env) sail(pid int64) SailView {
	e.t.Helper()
	e.settleMine(pid)
	return must[SailView](e.t)(e.f.SailPage(e.ctx, pid))
}

func (e *env) settleMine(pid int64) {
	e.t.Helper()
	if err := e.f.SettleMyParty(e.ctx, pid); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) report(pid int64) PartyReport {
	e.t.Helper()
	e.settleMine(pid)
	return must[PartyReport](e.t)(e.f.PartyReport(e.ctx, pid))
}

// hold 直接放一條魚進出航中的魚艙。
func (e *env) hold(pid int64, code, rarity string, weight, price int) {
	e.t.Helper()
	e.exec(`INSERT INTO farm_fish (farm_id, fish_code, rarity, weight_g, price, caught_at, party_id)
		SELECT f.id, $2, $3, $4, $5, $6, m.party_id FROM farms f JOIN fishing_party_members m ON m.farm_id = f.id AND m.active WHERE f.player_id = $1`,
		pid, code, rarity, weight, price, e.clock.Now())
}

func (e *env) ready(pid int64) FishingView { return e.view(e.f.ReadyParty(e.ctx, pid)) }

func TestPartyTripAndSettlement(t *testing.T) {
	e := setup(t)
	ids := e.crew(4)
	cap1, a, b, idle := ids[0], ids[1], ids[2], ids[3]
	e.boatOf(cap1, 3)
	fee := boat.TripFee(fishing.SpotOffshore)
	e.ok(e.f.CreateParty(e.ctx, cap1, fishing.SpotOffshore))
	room := e.sail(cap1).Room
	if room == nil || !room.IsCaptain || room.Ticket || room.Capacity != 200 || room.Fee != fee || len(room.Members) != 1 {
		t.Fatalf("%+v", room)
	}
	open := e.sail(a).Open
	if len(open) != 1 || open[0].Captain != "船員0的農場" || open[0].Crew != 1 {
		t.Fatalf("%+v", open)
	}
	for _, pid := range []int64{a, b, idle} {
		e.ok(e.f.JoinParty(e.ctx, pid, open[0].ID))
	}
	if v := e.ready(a); v.Phase != PhaseParty {
		t.Fatalf("%+v", v)
	}
	e.ready(b)
	sigBefore := must[string](t)(e.f.PartySignal(e.ctx, a))
	if e.gold(a) != 1_000_000 {
		t.Fatal("出發前不能扣出航費")
	}
	// 船長出發：沒準備好的人留在岸上、不扣費
	v := e.ready(cap1)
	if v.Phase != "waiting" || v.Spot != fishing.SpotOffshore || !strings.Contains(v.Trip, "3 人一起出航") || !strings.Contains(v.Trip, "船員3") {
		t.Fatalf("%+v", v)
	}
	if v.Crew == nil || v.Crew.Capacity != 200 || len(v.Crew.Members) != 3 || v.Crew.Members[0].State != CrewWaiting || v.Crew.Members[1].State != CrewIdle {
		t.Fatalf("%+v", v.Crew)
	}
	if e.gold(cap1) != 1_000_000-fee || e.gold(a) != 1_000_000-fee || e.gold(idle) != 1_000_000 || e.sail(idle).Room != nil {
		t.Fatal(e.gold(cap1), e.gold(a), e.gold(idle))
	}
	if sig := must[string](t)(e.f.PartySignal(e.ctx, a)); sig == sigBefore || !strings.Contains(sig, "sailing") {
		t.Fatal(sigBefore, sig)
	}
	e.giveUp(cap1, v)
	if e.boatState(cap1).TripsSinceService != 1 || e.boatState(a).TripsSinceService != 0 || e.boatState(a).Level != 0 {
		t.Fatal("只有開自己船的船長累計保養次數")
	}
	// 沒有船的船員也能在外海釣魚；魚進魚艙，不進魚簍，也不能賣
	fish := e.landOne(a)
	if spotOf(fish.Code) != fishing.SpotOffshore {
		t.Fatal(fish.Code)
	}
	if n := len(e.basket(a).Fish); n != 0 {
		t.Fatal("魚艙的魚不能出現在魚簍", n)
	}
	_, err := e.f.SellFish(e.ctx, a, []int64{fish.ID})
	wantKind(t, err, gameerr.Validation)
	_, err = e.f.PutFishInPond(e.ctx, a, []int64{fish.ID})
	wantKind(t, err, gameerr.Validation)
	e.exec("DELETE FROM farm_fish") // 換成固定的魚，方便驗算
	e.hold(cap1, "loach", "common", 100, 1_000)
	e.hold(a, "loach", "common", 100, 999)
	e.hold(a, "loach", "rare", 100, 500)
	e.hold(b, "loach", "legendary", 900, 20_000)
	e.hold(b, "loach", "epic", 300, 5_000)
	c := e.fov(a).Crew
	if c == nil || c.Hold != 5 || len(c.Recent) != 2 || c.Recent[0].Rarity != "epic" || c.Recent[1].Name != "船員2的農場" {
		t.Fatalf("%+v", c) // 只列史詩以上，最新的在前面
	}
	if c.Recent[0].Mine { // a 看到的是隊友的魚
		t.Fatalf("%+v", c.Recent)
	}
	if c := e.fov(b).Crew; len(c.Recent) != 2 || !c.Recent[0].Mine || !c.Recent[1].Mine { // 自己釣到的也列出來（2026-12-24）
		t.Fatalf("%+v", c.Recent)
	}
	r := e.report(a)
	if r.Settled || len(r.Fish) != 5 || r.Sold != 27_499 || r.Fish[0].Owner != "船員2的農場" {
		t.Fatalf("%+v", r)
	}
	if ok := must[bool](t)(e.f.SettleParty(e.ctx, room.ID)); ok {
		t.Fatal("還沒回航不能結算")
	}
	// 出航中不能再單人出航、開別的船
	_, err = e.f.DepartFishing(e.ctx, cap1, fishing.SpotOffshore)
	wantMsg(t, err, gameerr.Validation, "還沒結算")
	_, err = e.f.CreateParty(e.ctx, cap1, fishing.SpotOffshore)
	wantMsg(t, err, gameerr.Validation, "還沒結算")

	gap := e.goldGap()
	e.clock.Advance(31 * 60)
	if n := must[int](t)(e.f.SettleFishingParties(e.ctx)); n != 1 {
		t.Fatal("背景結算", n)
	}
	r = e.report(a)
	// 船長 1,000＋a 的 10%（149）＋b 的 10%（500）；a 1,499−149；b 5,000−500，最貴的 20,000 帶走
	if !r.Settled || r.Sold != 7_499 || r.Best == nil || r.Best.Owner != "船員2的農場" || r.Best.Price != 20_000 || r.Counts["legendary"] != 1 || len(r.Fish) != 5 {
		t.Fatalf("%+v", r)
	}
	want := map[string][3]int{"船員0的農場": {1_000, 649, 1_649}, "船員1的農場": {1_499, 149, 1_350}, "船員2的農場": {5_000, 500, 4_500}}
	paid := 0
	for _, m := range r.Members {
		if got := [3]int{m.Sold, m.Cut, m.Payout}; got != want[m.Name] {
			t.Errorf("%s：%v，要 %v", m.Name, got, want[m.Name])
		}
		paid += m.Payout
	}
	if paid != r.Sold {
		t.Fatal("分出去的錢要等於賣掉的錢", paid)
	}
	if e.gold(cap1) != 1_000_000-fee+1_649 || e.gold(a) != 1_000_000-fee+1_350 || e.gold(b) != 1_000_000-fee+4_500 {
		t.Fatal(e.gold(cap1), e.gold(a), e.gold(b))
	}
	if e.goldGap() != gap {
		t.Fatal("金幣進出都要有交易紀錄")
	}
	if n := e.scalar("SELECT coalesce(sum(gold_delta), 0) FROM game_transactions WHERE event_type = 'crew_share'"); n != 0 {
		t.Fatal("分帳合計要是 0", n)
	}
	if bk := e.basket(b).Fish; len(bk) != 1 || bk[0].Price != 20_000 { // 最貴的那條放進釣到的人的魚簍，之後可以自己賣
		t.Fatalf("%+v", bk)
	}
	e.ok(e.f.SellFish(e.ctx, b, nil))
	if ok := must[bool](t)(e.f.SettleParty(e.ctx, room.ID)); ok {
		t.Fatal("不能重複結算")
	}
	if s := e.sail(a); s.Result != room.ID || s.ResultNew { // 看過了
		t.Fatalf("%+v", s)
	}
	if s := e.sail(b); !s.ResultNew || s.TripsLeft != boat.Current().TripsPerDay-1 || s.NextTripAt == nil {
		t.Fatalf("%+v", s)
	}
	// 沒上船的人看不到這一隊的結算（只能看自己的隊伍）
	_, err = e.f.PartyReport(e.ctx, idle)
	wantKind(t, err, gameerr.NotFound)
	// 7 天後就看不到了
	e.clock.Advance(8 * 86400)
	_, err = e.f.PartyReport(e.ctx, a)
	wantKind(t, err, gameerr.NotFound)
}

// 船長自己選收 1% 或 10%（2026-12-27 使用者要求）：預設 10%、記住上次的選擇；有人上船後只能調低；照出發時選的分。
func TestPartyShareChoice(t *testing.T) {
	e := setup(t)
	ids := e.crew(3)
	cap1, a, b := ids[0], ids[1], ids[2]
	off := fishing.SpotOffshore
	_, err := e.f.SetPartyShare(e.ctx, cap1, true)
	wantMsg(t, err, gameerr.Validation, "已經出發或解散")
	e.boatOf(cap1, 3)
	e.ok(e.f.CreateParty(e.ctx, cap1, off))
	room := e.sail(cap1).Room
	if room.SharePct != 10 || e.sail(a).Open[0].SharePct != 10 {
		t.Fatalf("預設 10%%：%+v", room)
	}
	e.ok(e.f.SetPartyShare(e.ctx, cap1, true))
	e.ok(e.f.SetPartyShare(e.ctx, cap1, false)) // 還沒有人上船：可以改回來
	e.ok(e.f.JoinParty(e.ctx, a, room.ID))
	_, err = e.f.SetPartyShare(e.ctx, a, true)
	wantMsg(t, err, gameerr.Validation, "只有船長")
	sig := must[string](t)(e.f.PartySignal(e.ctx, a))
	if r := e.ok(e.f.SetPartyShare(e.ctx, cap1, true)); !strings.Contains(r.Message, "1%") || strings.Contains(r.Message, "%%") {
		t.Fatal(r.Message)
	}
	if must[string](t)(e.f.PartySignal(e.ctx, a)) == sig || e.sail(a).Room.SharePct != 1 {
		t.Fatal("船員的畫面要跟著更新")
	}
	_, err = e.f.SetPartyShare(e.ctx, cap1, false)
	wantMsg(t, err, gameerr.Validation, "只能調低")
	if e.sail(a).Room.SharePct != 1 {
		t.Fatal("失敗時不能改")
	}
	// 記住選擇：解散重開還是 1%
	e.ok(e.f.LeaveParty(e.ctx, cap1))
	e.ok(e.f.CreateParty(e.ctx, cap1, off))
	room = e.sail(cap1).Room
	if room.SharePct != 1 || e.sail(b).Open[0].SharePct != 1 {
		t.Fatalf("%+v", room)
	}
	e.ok(e.f.JoinParty(e.ctx, a, room.ID))
	e.ready(a)
	e.giveUp(cap1, e.ready(cap1))
	_, err = e.f.SetPartyShare(e.ctx, cap1, true)
	wantMsg(t, err, gameerr.Validation, "已經出發或解散")
	e.hold(cap1, "loach", "common", 100, 1_000)
	e.hold(a, "loach", "common", 100, 1_999)
	e.hold(a, "loach", "legendary", 900, 20_000)
	gap, before, boss := e.goldGap(), e.gold(a), e.gold(cap1)
	e.clock.Advance(31 * 60)
	r := e.report(a)
	if !r.Settled || r.SharePct != 1 || e.gold(a) != before+1_999-19 || e.gold(cap1) != boss+1_000+19 || e.goldGap() != gap {
		t.Fatalf("1%%（小數捨去）：%+v", r)
	}
}

func TestPartyJoinRules(t *testing.T) {
	e := setup(t)
	ids := e.crew(8)
	cap1 := ids[0]
	off, abyss := fishing.SpotOffshore, fishing.SpotAbyss
	// 沒有船、沒有券不能當船長
	_, err := e.f.CreateParty(e.ctx, cap1, off)
	wantMsg(t, err, gameerr.Validation, "出航券（外海）")
	e.boatOf(cap1, 3)
	_, err = e.f.CreateParty(e.ctx, cap1, abyss)
	wantMsg(t, err, gameerr.Validation, "出航券（深海）")
	e.ok(e.f.CreateParty(e.ctx, cap1, off))
	_, err = e.f.CreateParty(e.ctx, cap1, off)
	wantMsg(t, err, gameerr.Validation, "已經在一艘船上")
	_, err = e.f.DepartFishing(e.ctx, cap1, off)
	wantMsg(t, err, gameerr.Validation, "已經在一艘船上")
	id := e.sail(cap1).Room.ID

	e.farmLevel(ids[1], 9, 1_000_000)
	_, err = e.f.JoinParty(e.ctx, ids[1], id)
	wantMsg(t, err, gameerr.Validation, "農場 Lv.10") // 船員比船長低 2 級
	e.farmLevel(ids[1], 10, boat.TripFee(off)-1)
	_, err = e.f.JoinParty(e.ctx, ids[1], id)
	wantKind(t, err, gameerr.InsufficientGold)
	e.farmLevel(ids[1], 10, boat.TripFee(off))
	e.ok(e.f.JoinParty(e.ctx, ids[1], id))
	e.ok(e.f.JoinParty(e.ctx, ids[1], id)) // 重複點擊沒有影響
	// 沒有裝深海誘餌以上不能上船
	e.exec("UPDATE farm_fishing_gear SET quantity = 0 WHERE kind = 'bait' AND farm_id = (SELECT id FROM farms WHERE player_id = $1)", ids[2])
	_, err = e.f.JoinParty(e.ctx, ids[2], id)
	wantMsg(t, err, gameerr.Validation, "深海誘餌")
	// 正在釣魚不能上船
	v := e.view(e.f.StartFishing(e.ctx, ids[3]))
	_, err = e.f.JoinParty(e.ctx, ids[3], id)
	wantMsg(t, err, gameerr.Validation, "已經在釣魚")
	e.giveUp(ids[3], v)
	e.ok(e.f.JoinParty(e.ctx, ids[3], id))
}

func TestPartyOtherServerAndFullShip(t *testing.T) {
	e := setup(t)
	ids := e.crew(8)
	e.boatOf(ids[0], 5)
	e.ok(e.f.CreateParty(e.ctx, ids[0], fishing.SpotAbyss))
	id := e.sail(ids[0]).Room.ID
	// 不限群組（2026-12-25 使用者要求）：別的伺服器的人看得到、也上得了船；不存在的船還是要說找不到
	other := e.farmer("外人", e.group("別的群組"))
	e.fisherWith(other, "deep_sea_bait", 5)
	e.farmLevel(other, 30, 1_000_000)
	if v := e.sail(other); len(v.Open) != 1 || v.Open[0].ID != id || !v.Open[0].Elsewhere {
		t.Fatalf("%+v", v.Open)
	}
	if v := e.sail(ids[1]); len(v.Open) != 1 || v.Open[0].Elsewhere {
		t.Fatalf("%+v", v.Open)
	}
	_, err := e.f.JoinParty(e.ctx, other, id+99)
	wantKind(t, err, gameerr.NotFound)
	e.ok(e.f.JoinParty(e.ctx, other, id))
	e.ok(e.f.LeaveParty(e.ctx, other))
	// 7 個人同時搶 5 個位子
	var wg sync.WaitGroup
	var mu sync.Mutex
	joined := 0
	for _, pid := range ids[1:] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.f.JoinParty(e.ctx, pid, id)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				joined++
			} else if ge, ok := gameerr.As(err); !ok || !strings.Contains(ge.Msg, "已經滿了") {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if joined != 5 || e.scalar("SELECT count(*) FROM fishing_party_members WHERE party_id = $1", id) != 6 {
		t.Fatal(joined)
	}
}

func TestPartyExpireLeaveAndDisband(t *testing.T) {
	e := setup(t)
	ids := e.crew(3)
	cap1, a, b := ids[0], ids[1], ids[2]
	e.boatOf(cap1, 3)
	e.ok(e.f.CreateParty(e.ctx, cap1, fishing.SpotOffshore))
	id := e.sail(cap1).Room.ID
	e.ok(e.f.JoinParty(e.ctx, a, id))
	e.ok(e.f.LeaveParty(e.ctx, a)) // 船員離開
	if e.sail(a).Room != nil || len(e.sail(cap1).Room.Members) != 1 {
		t.Fatal("離開後還在船上")
	}
	e.ok(e.f.JoinParty(e.ctx, a, id))
	// 20 分鐘沒出發：自動解散，不扣費，馬上可以開新的
	e.clock.Advance(20 * 60)
	if e.sail(cap1).Room != nil || e.sail(a).Room != nil || len(e.sail(b).Open) != 0 {
		t.Fatal("招募逾時要解散")
	}
	if v := e.ready(cap1); v.Phase != PhaseParty || e.gold(cap1) != 1_000_000 {
		t.Fatalf("%+v", v)
	}
	e.ok(e.f.CreateParty(e.ctx, cap1, fishing.SpotOffshore))
	id2 := e.sail(cap1).Room.ID
	e.ok(e.f.JoinParty(e.ctx, a, id2))
	e.ok(e.f.LeaveParty(e.ctx, cap1)) // 船長離開就解散
	if e.sail(a).Room != nil || e.scalar("SELECT count(*) FROM fishing_party_members WHERE active") != 0 {
		t.Fatal("船長解散後船員還在船上")
	}
	_, err := e.f.JoinParty(e.ctx, b, id2)
	wantMsg(t, err, gameerr.Validation, "已經出發或解散")
	// 背景工作也會解散逾時的
	e.ok(e.f.CreateParty(e.ctx, cap1, fishing.SpotOffshore))
	e.clock.Advance(21 * 60)
	must[int](t)(e.f.SettleFishingParties(e.ctx))
	if n := e.scalar("SELECT count(*) FROM fishing_parties WHERE status = 'recruiting'"); n != 0 {
		t.Fatal(n)
	}
}

func TestPartyTicketAndHoldUpgrade(t *testing.T) {
	e := setup(t)
	ids := e.crew(2)
	cap1, a := ids[0], ids[1]
	e.give(cap1, boat.ItemTicketAbyss, 2)
	e.farmLevel(cap1, 14, 1_000_000)
	// 沒有船也能升級魚艙
	r := e.ok(e.f.UpgradeHold(e.ctx, cap1))
	if r.GoldDelta != -50_000 || e.boatState(cap1).HoldLevel != 1 {
		t.Fatalf("%+v", r)
	}
	e.farmLevel(a, 11, 1_000_000)
	_, err := e.f.UpgradeHold(e.ctx, a)
	wantMsg(t, err, gameerr.Validation, "農場 Lv.12")
	e.farmLevel(a, 14, 1_000_000)
	if v := e.sail(cap1); v.Tickets[fishing.SpotAbyss] != 2 || !v.Party[1].Ticket || !v.Party[1].Ready || v.Party[0].Ready || len(v.Solo) != 0 {
		t.Fatalf("%+v", v)
	}
	e.ok(e.f.CreateParty(e.ctx, cap1, fishing.SpotAbyss))
	id := e.sail(cap1).Room.ID
	e.ok(e.f.JoinParty(e.ctx, a, id))
	e.ready(a)
	if e.itemQty(cap1, boat.ItemTicketAbyss) != 2 {
		t.Fatal("招募中不能用掉出航券")
	}
	// 船員在船長出發前把錢花掉：留在岸上，不影響其他人
	e.setGold(a, 1)
	v := e.ready(cap1)
	if v.Crew == nil || v.Crew.Capacity != 250 || len(v.Crew.Members) != 1 || e.gold(a) != 1 || e.itemQty(cap1, boat.ItemTicketAbyss) != 1 {
		t.Fatalf("%+v %d", v.Crew, e.itemQty(cap1, boat.ItemTicketAbyss))
	}
	st := e.boatState(cap1)
	if st.ShipLevel != 5 || st.Level != 0 || st.TripsSinceService != 0 || st.TripsLeft(e.clock.Now()) != boat.Current().TripsPerDay-1 {
		t.Fatalf("%+v", st)
	}
	if v.Phase != PhaseAim || v.Aim == nil || v.Aim.School == "" || len(v.Aim.Choices) != 3 { // 深海先選釣法，不會自動拋第一竿（2026-12-28）
		t.Fatalf("%+v", v)
	}
	// 一個人也能組隊；提早下船就結算；沒有魚也能結算
	e.ok(e.f.LeaveParty(e.ctx, cap1))
	if s := e.sail(cap1); s.Crew != nil || s.Result != id || !s.ResultNew {
		t.Fatalf("%+v", s)
	}
	if rep := e.report(cap1); rep.Best != nil || rep.Sold != 0 {
		t.Fatalf("%+v", rep)
	}
	// 券還有 1 張：無視整備（2026-12-27 使用者要求）；外海沒有券，照樣要等
	if v := e.sail(cap1); v.NextTripAt == nil || !v.Party[1].Ticket || !v.Party[1].Ready || v.Party[0].Ready {
		t.Fatalf("%+v", v)
	}
	_, err = e.f.CreateParty(e.ctx, cap1, fishing.SpotOffshore)
	wantMsg(t, err, gameerr.Validation, "整備")
	e.ok(e.f.CreateParty(e.ctx, cap1, fishing.SpotAbyss))
	e.ok(e.f.LeaveParty(e.ctx, cap1))
	if e.itemQty(cap1, boat.ItemTicketAbyss) != 1 {
		t.Fatal("沒出發不能用掉出航券")
	}
	// 升到最高級
	e.setGold(cap1, 10_000_000)
	for range 5 {
		e.ok(e.f.UpgradeHold(e.ctx, cap1))
	}
	_, err = e.f.UpgradeHold(e.ctx, cap1)
	wantKind(t, err, gameerr.AlreadyExists)
	if e.gold(cap1) != 10_000_000-2_500_000 || boat.HoldCapacity(e.boatState(cap1).HoldLevel) != 500 {
		t.Fatal(e.gold(cap1))
	}
}

// 🎫 出航券無視冷卻（2026-12-27 使用者要求）：自己的船剛出航回來也能馬上用券再出航；不算進保養次數，每天的次數照算。
func TestTicketIgnoresCooldown(t *testing.T) {
	e := setup(t)
	pid := e.crew(1)[0]
	e.boatOf(pid, 5)
	e.give(pid, boat.ItemTicketAbyss, 3)
	depart := func(spot int) error {
		e.settleMine(pid) // 面板打開出航頁時會先結算上一趟
		if _, err := e.f.CreateParty(e.ctx, pid, spot); err != nil {
			return err
		}
		if r := e.sail(pid).Room; r == nil || r.Ticket != (spot == fishing.SpotAbyss) {
			t.Fatalf("%+v", r)
		}
		if v := e.ready(pid); v.Phase != PhaseAim { // 深海先選釣法，不會自動拋第一竿（2026-12-28）
			e.giveUp(pid, v)
		}
		e.ok(e.f.LeaveParty(e.ctx, pid))
		return nil
	}
	// 船可以用的時候先用自己的船，券留著
	if err := depart(fishing.SpotOffshore); err != nil {
		t.Fatal(err)
	}
	if st := e.boatState(pid); st.TripsSinceService != 1 || e.itemQty(pid, boat.ItemTicketAbyss) != 3 {
		t.Fatalf("%+v", st)
	}
	wantMsg(t, depart(fishing.SpotOffshore), gameerr.Validation, "整備") // 沒有外海的券
	if v := e.sail(pid); v.NextTripAt == nil || v.Party[0].Ready || !v.Party[1].Ready || !v.Party[1].Ticket {
		t.Fatalf("%+v", v)
	}
	_, err := e.f.DepartFishing(e.ctx, pid, fishing.SpotAbyss) // 單人出航不用券
	wantMsg(t, err, gameerr.Validation, "整備")
	for i := range boat.Current().TripsPerDay - 1 {
		if err := depart(fishing.SpotAbyss); err != nil {
			t.Fatal(i, err)
		}
	}
	st := e.boatState(pid)
	if st.TripsSinceService != 1 || e.itemQty(pid, boat.ItemTicketAbyss) != 1 || st.TripsLeft(e.clock.Now()) != 0 {
		t.Fatalf("%+v", st)
	}
	wantMsg(t, depart(fishing.SpotAbyss), gameerr.Validation, "已經出航")
}

func TestPartyHoldFullAndLateFight(t *testing.T) {
	e := setup(t)
	ids := e.crew(2)
	cap1, a := ids[0], ids[1]
	e.boatOf(cap1, 3)
	e.mustFeature(boat.ConfigKey, featurecfg.Value{"event_coast_bp": 0, "event_trip_bp": 0, "bottle_coast_bp": 0, "bottle_trip_bp": 0, "hold_base": 2, "hold_step": 0})
	e.ok(e.f.CreateParty(e.ctx, cap1, fishing.SpotOffshore))
	e.ok(e.f.JoinParty(e.ctx, a, e.sail(cap1).Room.ID))
	e.ready(a)
	id := e.sail(a).Room.ID
	v := e.ready(cap1)
	e.clock.Set(v.BiteAt)
	v = e.view(e.f.HookFish(e.ctx, cap1, v.ID)) // 船長開始拉魚
	e.hold(a, "loach", "common", 100, 10)
	e.hold(a, "loach", "common", 100, 20)
	_, err := e.f.StartFishing(e.ctx, a)
	wantMsg(t, err, gameerr.Validation, "魚艙滿了")
	if c := e.fov(a).Crew; !c.Full() || c.Members[0].State != CrewFighting {
		t.Fatalf("%+v", c)
	}
	// 時間到了船長還在拉魚：先不結算，拉起來的魚照樣進魚艙（已經上鉤的一定放得進去）
	e.clock.Advance(30 * 60)
	if ok := must[bool](t)(e.f.SettleParty(e.ctx, id)); ok {
		t.Fatal("還有人在拉魚不能結算")
	}
	r := e.fight(cap1, v)
	if r.Status != "landed" || r.Crew == nil || r.Crew.Hold != 3 {
		t.Fatalf("%s %+v", r.Status, r.Crew)
	}
	if ok := must[bool](t)(e.f.SettleParty(e.ctx, id)); !ok {
		t.Fatal("都回航了要結算")
	}
	if n := len(e.basket(cap1).Fish); n != 1 { // 最貴的那條
		t.Fatal(n)
	}
}

func TestPartyGraceAndLateFish(t *testing.T) {
	e := setup(t)
	ids := e.crew(1)
	e.boatOf(ids[0], 3)
	e.ok(e.f.CreateParty(e.ctx, ids[0], fishing.SpotOffshore))
	v := e.ready(ids[0])
	e.giveUp(ids[0], v)
	e.clock.Advance(29 * 60)
	v = e.castAndHook(ids[0])
	e.clock.Advance(7 * 60) // 回航超過 5 分鐘還在拉：先結算，之後釣起來的進自己的魚簍
	if n := must[int](t)(e.f.SettleFishingParties(e.ctx)); n != 1 {
		t.Fatal(n)
	}
	r := e.fight(ids[0], v)
	if r.Status != "landed" || r.Crew != nil || len(e.basket(ids[0]).Fish) != 1 {
		t.Fatalf("%s %+v", r.Status, r.Crew)
	}
}

func TestPartyGuardCheck(t *testing.T) {
	e := setup(t)
	guardOn(t)
	ids := e.crew(2)
	cap1, a := ids[0], ids[1]
	e.boatOf(cap1, 3)
	answer := func(pid int64) string {
		var s string
		repotest.Tx(t, e.d, func(ctx context.Context, tx *db.Tx) error {
			return tx.QueryRow(ctx, "SELECT challenge->>'answer' FROM fishing_guards g JOIN farms f ON f.id = g.farm_id WHERE f.player_id = $1", pid).Scan(&s)
		})
		return s
	}
	wrong := func(pid int64, v FishingView) string {
		for _, o := range v.Options {
			if o.Code != answer(pid) {
				return o.Code
			}
		}
		return ""
	}
	e.ok(e.f.CreateParty(e.ctx, cap1, fishing.SpotOffshore))
	id := e.sail(cap1).Room.ID
	e.ok(e.f.JoinParty(e.ctx, a, id))
	// 船員答錯：離開隊伍
	v := e.ready(a)
	if v.Phase != "check" {
		t.Fatalf("%+v", v)
	}
	if v = e.view(e.f.AnswerFishingCheck(e.ctx, a, wrong(a, v))); v.Phase != "check_failed" || v.Note == "" || e.sail(a).Room != nil || e.sail(cap1).Room == nil {
		t.Fatalf("%+v", v)
	}
	e.exec("UPDATE fishing_guards SET locked_until = NULL")
	e.ok(e.f.JoinParty(e.ctx, a, id))
	e.ready(a)
	if v = e.view(e.f.AnswerFishingCheck(e.ctx, a, answer(a))); v.Phase != PhaseParty || !e.sail(a).Room.Ready {
		t.Fatalf("%+v", v)
	}
	// 船長答對：馬上出發
	if v = e.ready(cap1); v.Phase != "check" || e.gold(cap1) != 1_000_000 {
		t.Fatalf("%+v", v)
	}
	v = e.view(e.f.AnswerFishingCheck(e.ctx, cap1, answer(cap1)))
	if v.Phase != "waiting" || v.Crew == nil || len(v.Crew.Members) != 2 {
		t.Fatalf("%+v", v)
	}
	// 船長答錯：隊伍解散，不扣費
	e.exec("DELETE FROM farm_fish; ")
	e.exec("UPDATE fishing_sessions SET status = 'abandoned', ended_at = started_at")
	e.clock.Advance(5 * 3600)
	must[int](t)(e.f.SettleFishingParties(e.ctx))
	gold := e.gold(cap1)
	e.ok(e.f.CreateParty(e.ctx, cap1, fishing.SpotOffshore))
	v = e.ready(cap1)
	if v = e.view(e.f.AnswerFishingCheck(e.ctx, cap1, wrong(cap1, v))); v.Phase != "check_failed" || e.sail(cap1).Room != nil || e.gold(cap1) != gold {
		t.Fatalf("%+v", v)
	}
}

// TestPartyConcurrentSettle 同時結算、同時釣魚、同時打開頁面：錢只發一次，也不會互相卡死。
func TestPartyConcurrentSettle(t *testing.T) {
	e := setup(t)
	ids := e.crew(6)
	e.boatOf(ids[3], 3) // 船長的農場編號在中間
	e.ok(e.f.CreateParty(e.ctx, ids[3], fishing.SpotOffshore))
	id := e.sail(ids[3]).Room.ID
	for i, pid := range ids {
		if i != 3 {
			e.ok(e.f.JoinParty(e.ctx, pid, id))
			e.ready(pid)
		}
	}
	e.giveUp(ids[3], e.ready(ids[3]))
	for i, pid := range ids {
		e.hold(pid, "loach", "common", 100, 1_000*(i+1))
	}
	total := e.scalar("SELECT sum(gold) FROM farms")
	e.clock.Advance(31 * 60)
	var wg sync.WaitGroup
	for range 3 {
		for _, pid := range ids {
			wg.Add(2)
			go func() {
				defer wg.Done()
				if err := e.f.SettleMyParty(e.ctx, pid); err != nil {
					t.Error(err)
				}
				if _, err := e.f.FishingOverview(e.ctx, pid); err != nil {
					t.Error(err)
				}
			}()
			go func() {
				defer wg.Done()
				if _, err := e.f.SettleParty(e.ctx, id); err != nil {
					t.Error(err)
				}
			}()
		}
	}
	wg.Wait()
	if got := e.scalar("SELECT sum(gold) FROM farms"); got != total+15_000 { // 1～5 千賣掉，最貴的 6,000 帶走
		t.Fatal(got - total)
	}
	if n := e.scalar("SELECT count(*) FROM fishing_party_members WHERE active"); n != 0 {
		t.Fatal(n)
	}
}

func TestPartyTailwindExtendsOnlyMe(t *testing.T) {
	e := setup(t)
	ids := e.crew(2)
	e.boatOf(ids[0], 3)
	e.ok(e.f.CreateParty(e.ctx, ids[0], fishing.SpotOffshore))
	id := e.sail(ids[0]).Room.ID
	e.ok(e.f.JoinParty(e.ctx, ids[1], id))
	e.ready(ids[1])
	e.giveUp(ids[0], e.ready(ids[0]))
	e.onlyEvent(boat.EvTailwind)
	e.landOne(ids[1])
	if n := e.scalar("SELECT count(DISTINCT ends_at) FROM fishing_party_members WHERE party_id = $1", id); n != 2 {
		t.Fatal("順風只延長自己", n)
	}
	// 觀光客不會來買還沒分帳的魚
	e.onlyEvent(boat.EvTourist)
	v := e.fight(ids[1], e.castAndHook(ids[1]))
	if v.Status != "landed" || v.Tourist != 0 {
		t.Fatalf("%s %d", v.Status, v.Tourist)
	}
	// 三叉鉤、雙魚多的魚也進魚艙
	if n := e.scalar("SELECT count(*) FROM farm_fish WHERE party_id IS NULL"); n != 0 {
		t.Fatal(n)
	}
	e.clock.Set(e.clock.Now().Add(time.Minute))
}

// 2026-12-25 使用者要求：不限群組就能上船（2026-12-22 時還限同一個群組的成員）；自己的船在整備中也能上別人的船，但每天最多 2 次。
func TestPartyGroupMemberAndCooldown(t *testing.T) {
	e := setup(t)
	ids := e.crew(2)
	cap1, a := ids[0], ids[1]
	off := fishing.SpotOffshore
	e.boatOf(cap1, 3)
	e.ok(e.f.CreateParty(e.ctx, cap1, off))
	id := e.sail(cap1).Room.ID
	// 主群組是別的群組：不是成員也可以上船；加入這個群組後，這艘船就算自己群組的
	guest := e.farmer("客人", e.group("別的群組"))
	e.fisherWith(guest, "deep_sea_bait", 5)
	e.farmLevel(guest, 30, 1_000_000)
	if v := e.sail(guest); len(v.Open) != 1 || !v.Open[0].Elsewhere {
		t.Fatalf("%+v", v.Open)
	}
	e.exec(`INSERT INTO group_members (group_id, player_id) SELECT home_group_id, $2 FROM farms WHERE player_id = $1`, cap1, guest)
	if v := e.sail(guest); len(v.Open) != 1 || v.Open[0].ID != id || v.Open[0].Elsewhere {
		t.Fatalf("%+v", v.Open)
	}
	e.ok(e.f.JoinParty(e.ctx, guest, id))
	// 自己的船在整備中（剛出航 1 小時前回來）：可以上別人的船，但不能自己當船長
	now := e.clock.Now()
	setTrips := func(pid int64, start time.Time, n int) {
		e.exec(`UPDATE farm_tools SET settings = (settings::jsonb || jsonb_build_object('trip_start', $1::timestamptz, 'trip_day', $2::text, 'trips_today', $3::int, 'trip_spot', 2))::json
			WHERE tool_code = $4 AND farm_id = (SELECT id FROM farms WHERE player_id = $5)`, start, boat.DayKey(now), n, boat.ToolCode, pid)
	}
	e.boatOf(a, 3)
	setTrips(a, now.Add(-90*time.Minute), 1)
	_, err := e.f.CreateParty(e.ctx, a, off)
	wantMsg(t, err, gameerr.Validation, "整備")
	e.ok(e.f.JoinParty(e.ctx, a, id))
	e.ok(e.f.LeaveParty(e.ctx, a))
	// 今天已經出航 3 次：還是不能上船
	setTrips(a, now.Add(-90*time.Minute), 3)
	_, err = e.f.JoinParty(e.ctx, a, id)
	wantMsg(t, err, gameerr.Validation, "已經出航 3 次")
	// 出發時：整備中的船員照樣上船、算 1 次
	setTrips(a, now.Add(-90*time.Minute), 1)
	e.ok(e.f.JoinParty(e.ctx, a, id))
	for _, pid := range []int64{guest, a} {
		e.ready(pid)
	}
	v := e.ready(cap1)
	if v.Crew == nil || len(v.Crew.Members) != 3 {
		t.Fatalf("%+v", v.Crew)
	}
	if st := e.boatState(a); st.TripsToday != 2 || st.TripsLeft(e.clock.Now()) != boat.Current().TripsPerDay-2 {
		t.Fatalf("%+v", st)
	}
}

// 不同群組的人一起出航、結算（2026-12-25）：費用與分錢照常，不是船那個群組的人，交易紀錄算在自己的主群組。自己群組的船排在前面。
func TestPartyAcrossServers(t *testing.T) {
	e := setup(t)
	ids := e.crew(2)
	captain, near := ids[0], ids[1]
	off := fishing.SpotOffshore
	e.boatOf(captain, 3)
	e.ok(e.f.CreateParty(e.ctx, captain, off))
	id := e.sail(captain).Room.ID

	elsewhere := e.group("別的群組")
	away := e.farmer("遠方", elsewhere)
	third := e.farmer("旅人", e.group("第三個群組"))
	for _, pid := range []int64{away, third} {
		e.fisherWith(pid, "deep_sea_bait", 20)
		e.farmLevel(pid, 30, 1_000_000)
	}

	// 遠方自己的群組也有人開船（比較晚開）：排在別的伺服器的船前面
	friend := e.farmer("同鄉", elsewhere)
	e.fisherWith(friend, "deep_sea_bait", 20)
	e.farmLevel(friend, 30, 1_000_000)
	e.boatOf(friend, 3)
	e.ok(e.f.CreateParty(e.ctx, friend, off))
	if v := e.sail(away); len(v.Open) != 2 || v.Open[0].Captain != "同鄉的農場" || v.Open[0].Elsewhere || !v.Open[1].Elsewhere {
		t.Fatalf("%+v", v.Open)
	}
	if v := e.sail(third); len(v.Open) != 2 || v.Open[0].ID != id || !v.Open[0].Elsewhere || !v.Open[1].Elsewhere {
		t.Fatalf("%+v", v.Open)
	}

	for _, pid := range []int64{near, away, third} {
		e.ok(e.f.JoinParty(e.ctx, pid, id))
		e.ready(pid)
	}
	v := e.ready(captain)
	if v.Crew == nil || len(v.Crew.Members) != 4 {
		t.Fatalf("%+v", v.Crew)
	}
	e.giveUp(captain, v)
	e.hold(away, "loach", "common", 100, 1_000)
	e.hold(away, "loach", "legendary", 100, 9_000)
	e.clock.Advance(31 * 60)
	r := e.report(away)
	if !r.Settled || len(r.Members) != 4 {
		t.Fatalf("%+v", r)
	}
	// 出航費、賣魚、分給船長：算在自己的主群組；船長與同群組的船員算在船的群組
	const trips = `SELECT count(*) FROM game_transactions tr JOIN farms f ON f.id = tr.farm_id JOIN fishing_parties p ON p.id = $2
		WHERE f.player_id = $1 AND tr.description LIKE '組隊出航%' AND tr.context_group_id = `
	for pid, want := range map[int64]string{captain: "p.group_id", near: "p.group_id", away: "f.home_group_id", third: "f.home_group_id"} {
		all, right := e.scalar(trips+"tr.context_group_id", pid, id), e.scalar(trips+want, pid, id)
		if all == 0 || right != all {
			t.Errorf("玩家 %d：%d 筆紀錄只有 %d 筆算在 %s", pid, all, right, want)
		}
	}
	if e.scalar(trips+"p.group_id", away, id) != 0 {
		t.Error("別的群組的人不能算進船的群組")
	}
	if n := e.scalar("SELECT count(DISTINCT context_group_id) FROM game_transactions WHERE description LIKE '組隊出航結算%'"); n != 1 {
		t.Error("只有遠方有賣魚", n)
	}
}
