package services

// 農場賽跑的管理功能（2026-12-10）：關閉自動排程、自己排期、改時間、取消退費、調整保底基金。

import (
	"strings"
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/featurecfg"
	racing "farmgm/internal/game/race"
)

func (e *env) raceConfig(v featurecfg.Value) {
	e.t.Helper()
	must[featurecfg.Value](e.t)(e.a.UpdateFeatureSettings(e.ctx, "root", racing.ConfigKey, v))
}

func TestRaceAdminSchedule(t *testing.T) {
	e := setup(t)
	pids := racers(e, 6)
	spectator := pids[5]
	day1 := time.Date(2026, 12, 10, 1, 0, 0, 0, clock.TaipeiTZ)
	e.clock.Set(day1)

	// 關閉自動排程：不會自動開一期
	e.raceConfig(featurecfg.Value{"auto_schedule": 0})
	if r := e.raceSettle(); r.Created != 0 {
		t.Fatalf("自動排程關閉時不建立：%+v", r)
	}
	if st := e.raceStatus(pids[0]); st.Meet != nil || st.NextStart != nil {
		t.Fatalf("沒有任何一期：%+v", st)
	}

	// 排一期：1 小時後開放報名、指定長距離
	h := func(n float64) time.Time { return day1.Add(time.Duration(n * float64(time.Hour))) }
	in := RaceMeetInput{StartsAt: ptrTime(h(1)), EntryCloseAt: h(3), BetCloseAt: h(4), RaceAt: h(5),
		HeatGapMinutes: 5, TickSeconds: 10, Distance: racing.DistLong, Reason: "測試排期"}
	bad := in
	bad.BetCloseAt = h(3.1)
	if _, err := e.a.CreateRaceMeet(e.ctx, "root", bad); err == nil || !strings.Contains(err.Error(), "10 分鐘") {
		t.Fatalf("報名截止到停止下注太短：%v", err)
	}
	bad = in
	bad.HeatGapMinutes = 3
	if _, err := e.a.CreateRaceMeet(e.ctx, "root", bad); err == nil || !strings.Contains(err.Error(), "間隔太短") {
		t.Fatalf("各組間隔太短：%v", err)
	}
	m := must[RaceMeetAdmin](t)(e.a.CreateRaceMeet(e.ctx, "root", in))
	if m.Phase != racing.PhaseNew || m.Distance != racing.DistLong || !m.EndsAt.Equal(h(8)) || !m.Cancelable {
		t.Fatalf("新排的一期：%+v", m)
	}
	if _, err := e.a.CreateRaceMeet(e.ctx, "root", in); err == nil || !strings.Contains(err.Error(), "重疊") {
		t.Fatalf("時間重疊：%v", err)
	}
	st := e.raceStatus(pids[0])
	if st.Meet != nil || st.NextStart == nil || !st.NextStart.Equal(h(1)) {
		t.Fatalf("還沒開放報名時，面板顯示下一期的時間：%+v", st)
	}
	for _, pid := range pids {
		e.ok(e.s.RaceBuyRacer(e.ctx, pid, racing.KindPig, "選手"))
	}
	e.raceFail("報名期間")(e.s.RaceRegister(e.ctx, pids[0]))
	e.ok(e.s.RaceBuyGear(e.ctx, pids[0], racing.GearShoe))
	gearBefore := e.scalar("SELECT (gear::jsonb->>'shoe')::int FROM farm_racers r JOIN farms f ON f.id = r.farm_id WHERE f.player_id = $1", pids[0])

	// 開放報名後：可以延後報名截止，不能改開放時間
	e.clock.Set(h(1.5))
	gold := map[int64]int{}
	for _, pid := range pids {
		e.ok(e.s.RaceRegister(e.ctx, pid))
		gold[pid] = e.gold(pid)
	}
	up := in
	up.StartsAt = ptrTime(h(10))
	up.EntryCloseAt = h(3.5)
	m = must[RaceMeetAdmin](t)(e.a.UpdateRaceMeet(e.ctx, "root", m.ID, up))
	if m.Phase != racing.PhaseEntry || !m.StartsAt.Equal(h(1)) || !m.EntryCloseAt.Equal(h(3.5)) {
		t.Fatalf("報名中修改：%+v", m)
	}

	// 分組：距離照管理員指定；下注後還可以延後開跑，各組時間跟著改
	e.clock.Set(h(3.6))
	if r := e.raceSettle(); r.Grouped != 1 {
		t.Fatalf("分組：%+v", r)
	}
	st = e.raceStatus(spectator)
	if st.Meet.Distance != racing.DistLong || st.Meet.Status != "betting" {
		t.Fatalf("指定的距離：%+v", st.Meet)
	}
	heat := st.Meet.Heats[0]
	e.ok(e.s.RaceBet(e.ctx, spectator, heat.ID, 1, 1_000))
	gold[spectator] -= 1_000
	up = in
	up.EntryCloseAt = h(9) // 已分組：報名截止不會被改
	up.BetCloseAt, up.RaceAt = h(5), h(6)
	m = must[RaceMeetAdmin](t)(e.a.UpdateRaceMeet(e.ctx, "root", m.ID, up))
	if m.Phase != racing.PhaseBetting || !m.EntryCloseAt.Equal(h(3.5)) || !m.RaceAt.Equal(h(6)) || m.Bettors != 1 {
		t.Fatalf("下注中修改：%+v", m)
	}
	if st := e.raceStatus(spectator); !st.Meet.Heats[0].StartAt.Equal(h(6)) {
		t.Fatalf("各組開跑時間跟著改：%v", st.Meet.Heats[0].StartAt)
	}
	if e.scalar("SELECT (gear::jsonb->>'shoe')::int FROM farm_racers r JOIN farms f ON f.id = r.farm_id WHERE f.player_id = $1", pids[0]) != gearBefore-1 {
		t.Fatal("分組時裝備用掉一場")
	}

	// 取消：退回報名費與下注、裝備還原、基金收回、分組刪除
	if _, err := e.a.CancelRaceMeet(e.ctx, "root", m.ID, " "); err == nil {
		t.Fatal("取消要填原因")
	}
	m = must[RaceMeetAdmin](t)(e.a.CancelRaceMeet(e.ctx, "root", m.ID, "測試取消"))
	if m.Status != "canceled" || m.Heats != 0 || m.Bettors != 0 || m.CanceledBy != "root" || m.Cancelable || m.Phase != "" {
		t.Fatalf("取消後：%+v", m)
	}
	for _, pid := range pids {
		if want := gold[pid] + racing.Current().EntryFee; pid != spectator && e.gold(pid) != want {
			t.Fatalf("玩家 %d 退回報名費：%d，想要 %d", pid, e.gold(pid), want)
		}
	}
	if e.gold(spectator) != gold[spectator]+1_000+racing.Current().EntryFee {
		t.Fatal("退回下注與報名費")
	}
	if e.scalar("SELECT balance FROM race_fund") != 0 || e.scalar("SELECT burned_total FROM race_fund") != 0 {
		t.Fatal("報名費放進基金與銷毀的部分都收回")
	}
	if e.scalar("SELECT (gear::jsonb->>'shoe')::int FROM farm_racers r JOIN farms f ON f.id = r.farm_id WHERE f.player_id = $1", pids[0]) != gearBefore {
		t.Fatal("裝備場數還原")
	}
	if _, err := e.a.CancelRaceMeet(e.ctx, "root", m.ID, "再取消"); err == nil {
		t.Fatal("不能重複取消")
	}
	if txt := e.raceNewsText(day1.AddDate(0, 0, -1)); txt != "" {
		t.Fatalf("前一天沒有賽跑消息：%q", txt)
	}
	if txt := e.raceNewsText(day1); !strings.Contains(txt, "報名費與下注已全額退回") {
		t.Fatalf("取消當天的日報：%q", txt)
	}
	if st := e.raceStatus(spectator); st.Meet != nil || st.Last == nil || st.Last.Status != "canceled" {
		t.Fatalf("取消後面板：%+v", st)
	}

	// 打開自動排程：取消的那一期結束（開跑後 3 小時）以後，從下一個台灣 00:00 開始
	e.raceConfig(featurecfg.Value{"auto_schedule": 1})
	e.clock.Set(h(8.5))
	if r := e.raceSettle(); r.Created != 0 {
		t.Fatalf("取消的那一期還沒到結束時間：%+v", r)
	}
	e.clock.Set(h(9.5))
	if r := e.raceSettle(); r.Created != 1 {
		t.Fatalf("自動排程：%+v", r)
	}
	if st := e.raceStatus(spectator); st.Meet != nil || st.NextStart == nil || !st.NextStart.Equal(time.Date(2026, 12, 11, 0, 0, 0, 0, clock.TaipeiTZ)) {
		t.Fatalf("自動排程的開始時間：%+v", st)
	}

	// 保底基金
	if f := must[RaceFundAdmin](t)(e.a.SetRaceFund(e.ctx, "root", 5_000, "補基金")); f.Balance != 5_000 {
		t.Fatal(f)
	}
	if _, err := e.a.SetRaceFund(e.ctx, "root", int64(racing.Current().FundCap)+1, ""); err == nil {
		t.Fatal("不能超過上限")
	}
	meets := must[[]RaceMeetAdmin](t)(NewMonitorService(e.d, e.clock).RaceMeets(e.ctx, 30))
	if len(meets) != 2 || meets[0].Status != "entry" || meets[1].Status != "canceled" {
		t.Fatalf("期別一覽：%+v", meets)
	}
	e.invariant()
}

func ptrTime(t time.Time) *time.Time { return &t }
