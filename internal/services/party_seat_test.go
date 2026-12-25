package services

// 組隊出航沒上船的說明（2026-12-25）：留在岸上、招募逾時、船長解散都看得到原因；用道具前先問，不會白白用掉。

import (
	"strings"
	"testing"

	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
)

// missed 出航頁、釣魚中心、總覽寫的沒上船說明（三個地方要一樣）。
func (e *env) missed(pid int64) string {
	e.t.Helper()
	note := e.sail(pid).Missed
	if ov := must[FishingOverview](e.t)(e.f.FishingOverview(e.ctx, pid)); ov.Missed != note {
		e.t.Fatalf("釣魚中心 %q，出航頁 %q", ov.Missed, note)
	}
	if td := must[TodoSummary](e.t)(e.f.TodoSummary(e.ctx, pid)); td.Missed != note {
		e.t.Fatalf("總覽 %q，出航頁 %q", td.Missed, note)
	}
	return note
}

func (e *env) useItem(pid int64, code string, sure bool) ActionResult {
	e.t.Helper()
	return must[ActionResult](e.t)(e.f.UseBoatItem(e.ctx, pid, code, sure))
}

func has(t *testing.T, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Fatalf("%q 沒有 %q", text, w)
		}
	}
}

// TestLeftAshoreIsTold 玩家反映的情況：等出發時面板重置，沒按「準備好了」，船長出發後才開集魚燈。
func TestLeftAshoreIsTold(t *testing.T) {
	e := setup(t)
	ids := e.crew(4)
	cap1, late, ok, broke := ids[0], ids[1], ids[2], ids[3]
	e.boatOf(cap1, 3)
	for _, pid := range []int64{late, broke} {
		e.boatOf(pid, 1)
		e.give(pid, boat.ItemLamp, 3)
	}
	e.give(ok, boat.ItemLamp, 1)
	e.boatOf(ok, 1)
	e.ok(e.f.CreateParty(e.ctx, cap1, fishing.SpotOffshore))
	id := e.sail(cap1).Room.ID
	for _, pid := range []int64{late, ok, broke} {
		e.ok(e.f.JoinParty(e.ctx, pid, id))
	}
	// 還沒準備好：先問，不用掉；總覽也看得到還沒準備好
	if r := e.useItem(late, boat.ItemLamp, false); !r.Ask || !strings.Contains(r.Message, "你還沒按「準備好了」") || e.itemQty(late, boat.ItemLamp) != 3 {
		t.Fatalf("%+v", r)
	}
	seat, note, err := e.f.PartyStatus(e.ctx, late)
	if err != nil || note != "" || seat == nil || seat.State != SeatWaiting || seat.Ready || !seat.Aboard(e.clock.Now()) {
		t.Fatalf("%+v %q %v", seat, note, err)
	}
	// 準備好了：直接用，提醒時間已經開始算
	e.ready(ok)
	e.ready(broke)
	if r := e.useItem(ok, boat.ItemLamp, false); r.Ask || !strings.Contains(r.Message, "船還沒出發") || e.itemQty(ok, boat.ItemLamp) != 0 {
		t.Fatalf("%+v", r)
	}
	// 準備好之後魚餌用完：出發前就看得到會被留下的原因
	e.exec("UPDATE farm_fishing_gear SET quantity = 0 WHERE gear_code = 'deep_sea_bait' AND farm_id = (SELECT id FROM farms WHERE player_id = $1)", broke)
	has(t, e.sail(broke).Room.Blocked, "深海誘餌")
	if e.sail(ok).Room.Blocked != "" || e.sail(cap1).Room.Blocked != "" {
		t.Fatal("可以上船的人不能顯示原因")
	}
	if r := e.useItem(broke, boat.ItemLamp, false); !r.Ask || !strings.Contains(r.Message, "深海誘餌") || e.itemQty(broke, boat.ItemLamp) != 3 {
		t.Fatalf("%+v", r)
	}

	v := e.ready(cap1)
	has(t, v.Trip, "2 人一起出航", "留在岸上", "船員1", "船員3")
	if len(v.Crew.Members) != 2 {
		t.Fatalf("留在岸上的人不算隊員 %+v", v.Crew.Members)
	}
	has(t, e.missed(late), "你沒有在船上", "還沒按「準備好了」", "沒有扣出航費")
	has(t, e.missed(broke), "你沒有在船上", "魚餌、金幣或今天的次數不夠")
	has(t, must[BoatView](t)(e.f.FishingBoat(e.ctx, late)).Missed, "你沒有在船上")
	if e.missed(ok) != "" || e.sail(late).Room != nil || e.sail(late).Crew != nil || e.gold(late) != 1_000_000 {
		t.Fatal("上船的人不用說明；留在岸上的人不在船上、不扣費")
	}
	// 沒上船：用道具先問、不用掉；知道了還是要用才用掉，之後不再提示
	r := e.useItem(late, boat.ItemLamp, false)
	has(t, r.Message, "你沒有在船上", "道具還沒用掉", "只對海岸有效")
	if !r.Ask || e.itemQty(late, boat.ItemLamp) != 3 {
		t.Fatalf("%+v", r)
	}
	if r := e.useItem(late, boat.ItemLamp, true); r.Ask || e.itemQty(late, boat.ItemLamp) != 2 {
		t.Fatalf("%+v", r)
	}
	if e.missed(late) != "" || e.useItem(late, boat.ItemLamp, false).Ask {
		t.Fatal("確認過就不再問")
	}
	// 上船的人在船上用道具：不問
	e.give(ok, boat.ItemPowder, 1)
	if r := e.useItem(ok, boat.ItemPowder, false); r.Ask {
		t.Fatalf("%+v", r)
	}
	// 再上別的船：之前的說明不再出現
	e.exec("UPDATE farm_fishing_gear SET quantity = 9 WHERE gear_code = 'deep_sea_bait' AND farm_id = (SELECT id FROM farms WHERE player_id = $1)", broke)
	e.boatOf(late, 3)
	e.ok(e.f.CreateParty(e.ctx, late, fishing.SpotOffshore))
	e.ok(e.f.JoinParty(e.ctx, broke, e.sail(late).Room.ID))
	e.ok(e.f.LeaveParty(e.ctx, broke)) // 自己離開：不用說明
	if n := e.missed(broke); n != "" {
		t.Fatal(n)
	}

	// 結算只算上船的 2 個人；留在岸上的人沒有結算可看
	e.hold(ok, "loach", "common", 100, 1_000)
	e.clock.Advance(60 * 60)
	if rep := e.report(cap1); !rep.Settled || len(rep.Members) != 2 || rep.Members[1].Fish != 1 {
		t.Fatalf("%+v", rep)
	}
	if v := e.sail(broke); v.Result != 0 || must[TodoSummary](t)(e.f.TodoSummary(e.ctx, broke)).PartyResult {
		t.Fatalf("留在岸上的人不能看到結算 %+v", v)
	}
	if !must[TodoSummary](t)(e.f.TodoSummary(e.ctx, ok)).PartyResult {
		t.Fatal("船員要看得到結算")
	}
}

// TestDisbandedCrewIsTold 招募逾時、船長解散：隊員看得到原因；船長自己解散的不用說明；2 小時後不再顯示。
func TestDisbandedCrewIsTold(t *testing.T) {
	e := setup(t)
	ids := e.crew(3)
	cap1, a, b := ids[0], ids[1], ids[2]
	e.boatOf(cap1, 3)
	open := func() {
		e.ok(e.f.CreateParty(e.ctx, cap1, fishing.SpotOffshore))
		e.ok(e.f.JoinParty(e.ctx, a, e.sail(cap1).Room.ID))
	}
	open()
	e.clock.Advance(20 * 60)
	has(t, e.missed(a), "招募時間到了") // 背景還沒解散就看得到
	must[int](t)(e.f.SettleFishingParties(e.ctx))
	has(t, e.missed(a), "招募時間到了")
	has(t, e.missed(cap1), "招募時間到了")
	open()
	if e.missed(a) != "" || e.missed(cap1) != "" {
		t.Fatal("又上船了，不用再說明之前的")
	}
	e.ok(e.f.LeaveParty(e.ctx, cap1))
	has(t, e.missed(a), "船長", "解散了隊伍")
	if n := e.missed(cap1) + e.missed(b); n != "" {
		t.Fatal("自己解散、沒上過船的不用說明", n)
	}
	e.clock.Advance(partyMissedFor.Seconds() + 1)
	if n := e.missed(a); n != "" {
		t.Fatal("太久以前的不再顯示", n)
	}
}
