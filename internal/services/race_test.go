package services

// 動物競賽（Go 版新增，2026-12-10）：一整期的流程（建立 → 報名 → 分組 → 下注 → 劇本 → 直播 → 公布）、
// 報名不足取消退費、金幣守恆、公布前不洩漏名次。

import (
	"strings"
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/db"
	"farmgm/internal/game/gameerr"
	racing "farmgm/internal/game/race"
)

func (e *env) raceSettle() RaceTick {
	e.t.Helper()
	r, err := e.s.SettleRaces(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *env) raceStatus(pid int64) *RaceStatus {
	e.t.Helper()
	return must[*RaceStatus](e.t)(e.s.RaceStatus(e.ctx, pid))
}

func (e *env) raceFail(want string) func(ActionResult, error) {
	return func(r ActionResult, err error) { e.raceFailed(r, err, want) }
}

func (e *env) raceFailed(r ActionResult, err error, want string) {
	e.t.Helper()
	if err == nil {
		e.t.Fatalf("應該失敗（%s），結果：%s", want, r.Message)
	}
	if _, ok := gameerr.As(err); !ok || !strings.Contains(err.Error(), want) {
		e.t.Fatalf("錯誤不對：想要「%s」，得到 %v", want, err)
	}
}

// raceNewsText 某一天日報的賽跑段落（合成一段方便比對）。
func (e *env) raceNewsText(day time.Time) string {
	e.t.Helper()
	lines, err := inTx(e.ctx, e.s, func(t *db.Tx) ([]string, error) { return raceNews(e.ctx, t, day) })
	if err != nil {
		e.t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

func racers(e *env, n int) []int64 {
	g := e.group("主群組")
	names := []string{"阿明", "小美", "小華", "阿強", "小芳", "阿德", "小玉", "阿光"}
	var pids []int64
	for i := range n {
		pid := e.farmer(names[i], g)
		e.setGoldRecorded(pid, 1_000_000)
		pids = append(pids, pid)
	}
	e.exec("UPDATE farms SET level = 3")
	return pids
}

func TestRaceFullCycle(t *testing.T) {
	e := setup(t)
	c := racing.Current()
	pids := racers(e, 6)
	spectator := e.farmer("觀眾", e.group("別的群組"))
	e.setGoldRecorded(spectator, 1_000_000)
	e.exec("UPDATE farms SET level = 3")

	day1 := time.Date(2026, 12, 10, 1, 0, 0, 0, clock.TaipeiTZ)
	e.clock.Set(day1)
	if r := e.raceSettle(); r.Created != 1 {
		t.Fatalf("要建立第一期：%+v", r)
	}
	if r := e.raceSettle(); r.Created != 0 {
		t.Fatal("同一期不會重複建立")
	}
	if txt := e.raceNewsText(day1); !strings.Contains(txt, "報名到今天 12:00 截止") {
		t.Fatalf("日報預告報名截止：%q", txt)
	}
	st := e.raceStatus(pids[0])
	if st.Meet == nil || st.Meet.Status != "entry" || !st.Meet.Times.Start.Equal(time.Date(2026, 12, 10, 0, 0, 0, 0, clock.TaipeiTZ)) {
		t.Fatalf("第一期從當天 00:00 開始：%+v", st.Meet)
	}

	// 沒有選手不能報名；Lv.2 不能買
	e.raceFail("還沒有選手")(e.s.RaceRegister(e.ctx, pids[0]))
	e.exec("UPDATE farms SET level = 2 WHERE player_id = $1", pids[0])
	e.raceFail("Lv.3")(e.s.RaceBuyRacer(e.ctx, pids[0], racing.KindPony, "疾風"))
	e.exec("UPDATE farms SET level = 3 WHERE player_id = $1", pids[0])
	e.raceFail("名字")(e.s.RaceBuyRacer(e.ctx, pids[0], racing.KindPony, "  "))
	e.raceFail("名字")(e.s.RaceBuyRacer(e.ctx, pids[0], racing.KindPony, "一二三四五六七八九十一二三"))

	for i, pid := range pids {
		e.ok(e.s.RaceBuyRacer(e.ctx, pid, racing.KindOrder[i%3], []string{"疾風", "小黃", "胖胖", "閃電", "嘎嘎", "@everyone"}[i]))
	}
	e.raceFail("只能養 1 隻")(e.s.RaceBuyRacer(e.ctx, pids[0], racing.KindDuck, "第二隻"))
	if e.gold(pids[0]) != 1_000_000-c.RacerPrice {
		t.Fatal("買選手扣款")
	}

	// 訓練：第 1 次 250（能力合計 0），每次 +1～3；第 4 次起 ×2
	g0 := e.gold(pids[0])
	r := e.ok(e.s.RaceTrain(e.ctx, pids[0], racing.StatSpeed, false))
	if r.GoldDelta != -250 || e.gold(pids[0]) != g0-250 {
		t.Fatalf("第一次訓練 250：%+v", r)
	}
	for range 3 {
		e.ok(e.s.RaceTrain(e.ctx, pids[0], racing.StatBurst, false))
	}
	st = e.raceStatus(pids[0])
	total := st.Racer.Stats.Total()
	if st.Racer.TrainToday != 4 || st.Racer.Stats.Speed < 1 || st.Racer.Stats.Speed > 3 || total < 4 || total > 12 {
		t.Fatalf("訓練結果：%+v", st.Racer)
	}
	if st.Racer.NextFee != c.TrainFee(total, 5) {
		t.Fatal("下一次訓練費")
	}
	e.raceFail("訓練券")(e.s.RaceTrain(e.ctx, pids[0], racing.StatSpeed, true))

	// 餵食：只吃到 100 為止
	e.give(pids[1], "wheat", 30)
	r = e.ok(e.s.RaceFeed(e.ctx, pids[1], "wheat", 20))
	if r.Quantity != -10 || e.qty(pids[1], "wheat") != 20 || e.raceStatus(pids[1]).Racer.Condition != 100 {
		t.Fatalf("從 50 餵到 100 用 10 個：%+v", r)
	}
	e.raceFail("吃飽")(e.s.RaceFeed(e.ctx, pids[1], "wheat", 1))
	// 裝備：還有剩餘場數時不能重買
	e.ok(e.s.RaceBuyGear(e.ctx, pids[2], racing.GearShoe))
	e.raceFail("還可以用")(e.s.RaceBuyGear(e.ctx, pids[2], racing.GearShoe))
	e.ok(e.s.RaceSetStyle(e.ctx, pids[3], racing.StyleCloser))
	e.ok(e.s.RaceRename(e.ctx, pids[4], "新名字"))

	// 報名
	for _, pid := range pids {
		e.ok(e.s.RaceRegister(e.ctx, pid))
	}
	e.raceFail("已經報名")(e.s.RaceRegister(e.ctx, pids[0]))
	if e.raceStatus(spectator).Meet.Entrants != 6 {
		t.Fatal("報名 6 隻")
	}

	// 報名截止：6 隻一組；報名費一半進保底基金
	e.clock.Set(time.Date(2026, 12, 11, 12, 0, 1, 0, clock.TaipeiTZ))
	if r := e.raceSettle(); r.Grouped != 1 {
		t.Fatalf("分組：%+v", r)
	}
	e.raceFail("報名期間")(e.s.RaceRegister(e.ctx, spectator))
	fund := int64(6 * c.EntryFee * c.EntryFundPct / 100)
	if int64(e.scalar("SELECT balance FROM race_fund")) != fund || e.scalar("SELECT burned_total FROM race_fund") != 6*c.EntryFee-int(fund) {
		t.Fatal("保底基金與銷毀")
	}
	if e.scalar("SELECT (gear::jsonb->>'shoe')::int FROM farm_racers r JOIN farms f ON f.id = r.farm_id WHERE f.player_id = $1", pids[2]) != c.GearUses-1 {
		t.Fatal("裝備用掉一場")
	}
	st = e.raceStatus(spectator)
	if st.Meet.Status != "betting" || len(st.Meet.Heats) != 1 || len(st.Meet.Heats[0].Lanes) != 6 {
		t.Fatalf("分組結果：%+v", st.Meet)
	}
	heat := st.Meet.Heats[0]
	sumBP := 0
	for _, l := range heat.Lanes {
		sumBP += l.WinBP
		if l.WinBP < 800 || l.Rank != 0 {
			t.Fatalf("保底勝率 1/6 × 50%% ≈ 8.3%%，公布前沒有名次：%+v", l)
		}
	}
	if sumBP < 9990 || sumBP > 10010 {
		t.Fatal("勝率合計 100%", sumBP)
	}

	// 下注：只押一隻時最多 基金 ÷ (1.3 − 0.9)
	want := fund * 100 / int64(c.MinMult[0]-100+c.CutPct)
	if heat.Lanes[0].MaxBet != want {
		t.Fatalf("最多可押 %d，畫面顯示 %d", want, heat.Lanes[0].MaxBet)
	}
	e.raceFail("最多還能押")(e.s.RaceBet(e.ctx, spectator, heat.ID, 1, want+1))
	e.raceFail("最多押")(e.s.RaceBet(e.ctx, spectator, heat.ID, 1, int64(c.BetMaxPerMet)+1))
	e.raceFail("沒有 9 號")(e.s.RaceBet(e.ctx, spectator, heat.ID, 9, 1000))
	e.raceFail("最少")(e.s.RaceBet(e.ctx, spectator, heat.ID, 1, 99))
	// 觀眾開啟提醒並勾選賽跑；下一次檢查排在很久以後，下注後要提前到開跑前 5 分鐘
	on := true
	who := ReminderWho{DiscordUserID: "u-spectator", GuildID: "g1", ChannelID: "c1", Lang: "zh-TW"}
	e.ok(e.s.UpdateReminder(e.ctx, spectator, who, ReminderChange{QuietOff: true}))
	e.ok(e.s.UpdateReminder(e.ctx, spectator, who, ReminderChange{Enable: &on}))
	e.ok(e.s.UpdateReminder(e.ctx, spectator, who, ReminderChange{ToggleKind: "race"}))
	e.exec("UPDATE farm_reminders SET next_check_at = $1", heat.StartAt.Add(24*time.Hour))
	// 平均押各隻時可以押很多
	var bets int64
	for lane := 1; lane <= 6; lane++ {
		for _, pid := range []int64{spectator, pids[lane-1]} {
			e.ok(e.s.RaceBet(e.ctx, pid, heat.ID, lane, 3_000))
			bets += 3_000
		}
	}
	e.ok(e.s.RaceBet(e.ctx, pids[0], heat.ID, 2, 5_000))
	bets += 5_000
	if e.scalar("SELECT count(*) FROM farm_reminders WHERE next_check_at = $1", heat.StartAt.Add(-5*time.Minute)) != 1 {
		t.Fatal("下注後提醒檢查提前到開跑前 5 分鐘")
	}
	if txt := e.raceNewsText(time.Date(2026, 12, 11, 0, 0, 0, 0, clock.TaipeiTZ)); !strings.Contains(txt, "比賽日") {
		t.Fatalf("前一天的日報預告比賽日：%q", txt)
	}
	st = e.raceStatus(spectator)
	if st.Meet.Heats[0].Pool != bets || st.Meet.MyBetTotal != 18_000 {
		t.Fatalf("獎池 %d、我的下注 %d", st.Meet.Heats[0].Pool, st.Meet.MyBetTotal)
	}

	// 下注截止：產生劇本；名次不出現在面板
	e.clock.Set(time.Date(2026, 12, 12, 20, 0, 0, 0, clock.TaipeiTZ))
	e.raceFail("不能下注")(e.s.RaceBet(e.ctx, spectator, heat.ID, 1, 1000))
	if r := e.raceSettle(); r.Scripted != 1 || r.Settled != 0 {
		t.Fatalf("產生劇本：%+v", r)
	}
	if e.scalar("SELECT count(*) FROM race_heats WHERE seed IS NOT NULL AND script IS NOT NULL") != 1 {
		t.Fatal("種子與劇本存進資料庫")
	}
	st = e.raceStatus(spectator)
	for _, l := range st.Meet.Heats[0].Lanes {
		if l.Rank != 0 || l.Margin != "" {
			t.Fatal("公布前不能有名次")
		}
	}
	for _, b := range st.Meet.MyBets {
		if b.Payout != nil || b.Rank != 0 {
			t.Fatal("公布前不能有派彩")
		}
	}

	// 開跑前 5 分鐘：提醒私訊（開跑前 6 分鐘還不送）
	e.clock.Set(heat.StartAt.Add(-6 * time.Minute))
	e.exec("UPDATE farm_reminders SET next_check_at = $1", e.clock.Now())
	if jobs, _ := must2(t)(e.s.ClaimDueReminders(e.ctx, 500)); len(jobs) != 0 {
		t.Fatalf("還沒到開跑前 5 分鐘：%+v", jobs)
	}
	e.clock.Set(heat.StartAt.Add(-5 * time.Minute))
	e.exec("UPDATE farm_reminders SET next_check_at = $1", e.clock.Now())
	if jobs, _ := must2(t)(e.s.ClaimDueReminders(e.ctx, 500)); len(jobs) != 1 || !strings.Contains(strings.Join(jobs[0].Lines, "\n"), "5 分鐘") {
		t.Fatalf("開跑前 5 分鐘提醒：%+v", jobs)
	}

	// 直播：開跑前 1 分鐘發一則；之後每回合編輯同一則；還沒結算時停在判定畫面
	start := heat.StartAt
	e.clock.Set(start.Add(-30 * time.Second))
	jobs := must[[]RaceFrameJob](t)(e.s.ClaimRaceFrames(e.ctx))
	if len(jobs) != 1 || jobs[0].Target != "" || jobs[0].Frame != racing.FrameIntro {
		t.Fatalf("入場畫面：%+v", jobs)
	}
	if strings.Contains(jobs[0].Screen.Desc, "@everyone") {
		t.Fatal("名字要跳脫 @")
	}
	if len(must[[]RaceFrameJob](t)(e.s.ClaimRaceFrames(e.ctx))) != 0 {
		t.Fatal("發文中（pending）不會重複發")
	}
	if err := e.s.RaceFrameSent(e.ctx, jobs[0], "111111111111111111:222222222222222222"); err != nil {
		t.Fatal(err)
	}
	e.clock.Set(start.Add(25 * time.Second))
	jobs = must[[]RaceFrameJob](t)(e.s.ClaimRaceFrames(e.ctx))
	if len(jobs) != 1 || jobs[0].Target == "" || jobs[0].Frame != 2 || !strings.Contains(jobs[0].Screen.Desc, "剩") {
		t.Fatalf("第 2 回合：%+v", jobs)
	}
	e.clock.Set(heat.RevealAt.Add(time.Second))
	jobs = must[[]RaceFrameJob](t)(e.s.ClaimRaceFrames(e.ctx))
	if len(jobs) != 1 || jobs[0].Frame != racing.FrameJudge || strings.Contains(jobs[0].Screen.Desc, "🥇") {
		t.Fatalf("還沒結算：停在判定畫面 %+v", jobs)
	}

	// 公布
	if r := e.raceSettle(); r.Settled != 1 || r.Finished != 1 {
		t.Fatalf("公布：%+v", r)
	}
	if r := e.raceSettle(); r.Settled != 0 {
		t.Fatal("不會重複結算")
	}
	jobs = must[[]RaceFrameJob](t)(e.s.ClaimRaceFrames(e.ctx))
	if len(jobs) != 1 || !jobs[0].Final || !strings.Contains(jobs[0].Screen.Desc, "🥇") {
		t.Fatalf("公布畫面：%+v", jobs)
	}
	if err := e.s.RaceFrameSent(e.ctx, jobs[0], jobs[0].Target); err != nil {
		t.Fatal(err)
	}
	if len(must[[]RaceFrameJob](t)(e.s.ClaimRaceFrames(e.ctx))) != 0 {
		t.Fatal("直播結束")
	}

	// 名次、派彩、守恆
	if e.scalar("SELECT count(DISTINCT rank) FROM race_entries WHERE rank BETWEEN 1 AND 6") != 6 {
		t.Fatal("名次 1～6")
	}
	if e.scalar("SELECT count(*) FROM race_bets b JOIN race_entries e ON e.racer_id = b.racer_id AND e.meet_id = b.meet_id WHERE e.rank <= 3 AND b.payout <= b.amount") != 0 {
		t.Fatal("押中前三名一定拿回比本金多")
	}
	if e.scalar("SELECT count(*) FROM race_bets b JOIN race_entries e ON e.racer_id = b.racer_id AND e.meet_id = b.meet_id WHERE e.rank > 3 AND b.payout <> 0") != 0 {
		t.Fatal("沒押中沒有派彩")
	}
	paid := int64(e.scalar("SELECT sum(payout) FROM race_bets"))
	var res heatResults
	if err := e.d.Pool.QueryRow(e.ctx, "SELECT results FROM race_heats").Scan(&res); err != nil {
		t.Fatal(err)
	}
	if res.Total != bets || res.Paid != paid || res.Total+res.FromFund != res.Paid+res.Burned+res.ToFund {
		t.Fatalf("派彩守恆：%+v paid=%d", res, paid)
	}
	if int64(e.scalar("SELECT balance FROM race_fund")) != fund-res.FromFund+res.ToFund {
		t.Fatal("保底基金餘額")
	}
	if e.scalar("SELECT count(*) FROM farm_racers WHERE races = 1") != 6 || e.scalar("SELECT sum(tickets) FROM farm_racers") != 6 {
		t.Fatal("每隻跑了 1 場；前三名訓練券 3＋2＋1")
	}
	if e.scalar("SELECT count(*) FROM farm_cosmetics WHERE code = $1", racing.BadgeCode) != 1 {
		t.Fatal("冠軍名牌")
	}
	// 名次獎金（6 隻：44,000／28,000／14,000），記成競賽獎勵
	if e.scalar("SELECT count(*) FROM game_transactions WHERE event_type = 'competition_reward'") != 3 ||
		e.scalar("SELECT sum(gold_delta) FROM game_transactions WHERE event_type = 'competition_reward'") != 44_000+28_000+14_000 {
		t.Fatal("前三名的名次獎金")
	}
	if len(res.Prizes) != 3 || res.Prizes[0] != 44_000 || res.Prizes[2] != 14_000 {
		t.Fatalf("結果記下名次獎金：%+v", res.Prizes)
	}
	if !e.goldMatchesTransactions() {
		t.Fatal("金幣與交易紀錄一致")
	}
	st = e.raceStatus(spectator)
	if st.Meet != nil || st.Last == nil || st.Last.Status != "finished" || st.Last.Heats[0].Lanes[0].Rank == 0 {
		t.Fatalf("公布後顯示名次：%+v", st.Last)
	}
	for _, l := range st.Last.Heats[0].Lanes {
		if want := int64(racing.Current().Prize(l.Rank, 6)); l.Prize != want {
			t.Fatalf("第 %d 名的獎金 %d（應為 %d）", l.Rank, l.Prize, want)
		}
	}
	for _, b := range st.Last.MyBets {
		if b.Payout == nil {
			t.Fatal("公布後有派彩")
		}
	}

	if txt := e.raceNewsText(time.Date(2026, 12, 12, 0, 0, 0, 0, clock.TaipeiTZ)); !strings.Contains(txt, "冠軍") || strings.Contains(txt, "@everyone") {
		t.Fatalf("比賽當天的日報公布冠軍（名字跳脫）：%q", txt)
	}

	// 下一期：自動排程預先排好（2026-12-10），接在上一期結束（第 4 天 00:00）之後，到時間才開放報名
	e.raceSettle()
	if st := e.raceStatus(spectator); st.NextStart == nil || !st.NextStart.Equal(time.Date(2026, 12, 13, 0, 0, 0, 0, clock.TaipeiTZ)) {
		t.Fatalf("預告下一期：%+v", st.NextStart)
	}
	if n := e.scalar("SELECT count(*) FROM race_meets WHERE status = 'entry'"); n != racing.Current().PlanAhead {
		t.Fatalf("預先排好 %d 期：%d", racing.Current().PlanAhead, n)
	}
	e.clock.Set(time.Date(2026, 12, 13, 0, 0, 30, 0, clock.TaipeiTZ))
	if st := e.raceStatus(spectator); st.Meet == nil {
		t.Fatal("第 4 天開放下一期")
	}
}

// 關閉 NPC 補滿（npc_fill = 0）時，不足開賽門檻照舊取消並退費。
func TestRaceCanceledRefund(t *testing.T) {
	e := setup(t)
	c := racing.Current()
	fill := c.NPCFill
	c.NPCFill = 0
	t.Cleanup(func() { c.NPCFill = fill })
	pids := racers(e, 3)
	e.clock.Set(time.Date(2026, 12, 10, 8, 0, 0, 0, clock.TaipeiTZ))
	e.raceSettle()
	for i, pid := range pids {
		e.ok(e.s.RaceBuyRacer(e.ctx, pid, racing.KindOrder[i], "選手"))
		e.ok(e.s.RaceRegister(e.ctx, pid))
	}
	before := e.gold(pids[0])
	e.clock.Set(time.Date(2026, 12, 11, 13, 0, 0, 0, clock.TaipeiTZ))
	if r := e.raceSettle(); r.Canceled != 1 {
		t.Fatalf("不足 %d 隻取消：%+v", c.HeatMin, r)
	}
	if e.gold(pids[0]) != before+c.EntryFee || e.scalar("SELECT balance FROM race_fund") != 0 {
		t.Fatal("全額退回報名費，不進保底基金")
	}
	if !e.goldMatchesTransactions() {
		t.Fatal("金幣與交易紀錄一致")
	}
	if st := e.raceStatus(pids[0]); st.Meet != nil || st.Last == nil || st.Last.Status != "canceled" {
		t.Fatal("這一期取消")
	}
	if txt := e.raceNewsText(time.Date(2026, 12, 11, 0, 0, 0, 0, clock.TaipeiTZ)); !strings.Contains(txt, "取消") {
		t.Fatalf("日報說明取消：%q", txt)
	}
}

// NPC 選手補滿與自動報名（2026-12-25）：2 隻也能開賽；NPC 不付報名費、不拿獎金；可以下注；自動報名每期扣 1 次；
// 沒有人報名才取消；管理員取消時刪掉 NPC 的報名。
func TestRaceNPCFillAndAutoEntry(t *testing.T) {
	e := setup(t)
	c := racing.Current()
	pids := racers(e, 3)
	e.clock.Set(time.Date(2026, 12, 10, 8, 0, 0, 0, clock.TaipeiTZ))
	for i, pid := range pids[:2] {
		e.ok(e.s.RaceBuyRacer(e.ctx, pid, racing.KindOrder[i], "選手"))
	}
	e.raceFail("還沒有選手")(e.s.RaceSetAuto(e.ctx, pids[2], true))
	if r := e.ok(e.s.RaceSetAuto(e.ctx, pids[0], true)); !strings.Contains(r.Message, "接下來 10 期") {
		t.Fatal(r.Message)
	}
	before := e.gold(pids[0])
	if r := e.raceSettle(); r.Entered != 1 { // 開放報名後自動報名
		t.Fatalf("%+v", r)
	}
	if r := e.raceSettle(); r.Entered != 0 {
		t.Fatal("同一期只報名一次")
	}
	st := e.raceStatus(pids[0])
	if !st.Meet.MyEntry || st.Racer.AutoEntries != racing.AutoEntryRounds-1 || e.gold(pids[0]) != before-c.EntryFee {
		t.Fatalf("自動報名：%+v", st.Racer)
	}
	e.ok(e.s.RaceRegister(e.ctx, pids[1]))

	e.clock.Set(time.Date(2026, 12, 11, 13, 0, 0, 0, clock.TaipeiTZ))
	if r := e.raceSettle(); r.Grouped != 1 {
		t.Fatalf("2 隻也要開賽：%+v", r)
	}
	m := e.raceStatus(pids[2]).Meet
	if len(m.Heats) != 1 || len(m.Heats[0].Lanes) != c.NPCFill {
		t.Fatalf("%+v", m)
	}
	var npc *RaceLane
	npcs := 0
	for i, l := range m.Heats[0].Lanes {
		if l.NPC {
			npc, npcs = &m.Heats[0].Lanes[i], npcs+1
			if l.Owner != racing.NPCOwner || l.Mine || l.WinBP <= 0 {
				t.Fatalf("%+v", l)
			}
		}
	}
	if npcs != c.NPCFill-2 || e.scalar("SELECT count(*) FROM race_entries WHERE farm_id IS NULL AND fee = 0") != npcs {
		t.Fatal("NPC 隻數", npcs)
	}
	e.ok(e.s.RaceBet(e.ctx, pids[2], m.Heats[0].ID, npc.Lane, int64(c.BetMin))) // NPC 也可以押
	e.clock.Set(time.Date(2026, 12, 12, 23, 0, 0, 0, clock.TaipeiTZ))
	if r := e.raceSettle(); r.Settled != 1 || r.Finished != 1 {
		t.Fatalf("%+v", r)
	}
	last := e.raceStatus(pids[2]).Last
	prizes := 0
	for _, l := range last.Heats[0].Lanes {
		if l.Rank < 1 || (l.NPC && l.Prize != 0) || (!l.NPC && l.Rank <= 3 && int(l.Prize) != c.Prize(l.Rank, c.NPCFill)) {
			t.Fatalf("名次與獎金：%+v", l)
		}
		prizes += int(l.Prize)
	}
	if got := e.scalar("SELECT coalesce(sum(gold_delta), 0)::int FROM game_transactions WHERE event_type = 'competition_reward'"); got != prizes {
		t.Fatal("只有玩家拿獎金", got, prizes)
	}
	if n := e.scalar("SELECT coalesce(sum(races + tickets), 0)::int FROM farm_racers WHERE farm_id IS NULL"); n != 0 {
		t.Fatal("NPC 不累計場數與訓練券", n)
	}
	if !e.goldMatchesTransactions() {
		t.Fatal("金幣與交易紀錄一致")
	}
	if txt := e.raceNewsText(time.Date(2026, 12, 12, 0, 0, 0, 0, clock.TaipeiTZ)); !strings.Contains(txt, "動物競賽冠軍") {
		t.Fatalf("冠軍是 NPC 時日報也要有：%q", txt)
	}

	// 下一期：自動報名；分組後管理員取消，NPC 的報名一起刪掉、報名費退回
	e.clock.Set(time.Date(2026, 12, 13, 1, 0, 0, 0, clock.TaipeiTZ))
	before = e.gold(pids[0])
	if r := e.raceSettle(); r.Entered != 1 {
		t.Fatalf("下一期自動報名：%+v", r)
	}
	e.clock.Set(time.Date(2026, 12, 14, 13, 0, 0, 0, clock.TaipeiTZ))
	if r := e.raceSettle(); r.Grouped != 1 {
		t.Fatalf("1 隻也開賽：%+v", r)
	}
	id := int64(e.scalar("SELECT id FROM race_meets WHERE status = 'betting'"))
	if v := must[RaceMeetAdmin](t)(e.a.CancelRaceMeet(e.ctx, "tester", id, "測試取消")); v.Entrants != 1 {
		t.Fatalf("報名數只算玩家：%+v", v)
	}
	if e.gold(pids[0]) != before || e.scalar("SELECT count(*) FROM race_entries WHERE meet_id = $1 AND farm_id IS NULL", id) != 0 {
		t.Fatal("取消要退費並刪除 NPC 的報名")
	}

	// 關掉自動報名：沒有人報名的一期取消
	e.ok(e.s.RaceSetAuto(e.ctx, pids[0], false))
	e.clock.Set(time.Date(2026, 12, 16, 1, 0, 0, 0, clock.TaipeiTZ))
	if r := e.raceSettle(); r.Entered != 0 {
		t.Fatalf("%+v", r)
	}
	e.clock.Set(time.Date(2026, 12, 17, 13, 0, 0, 0, clock.TaipeiTZ))
	if r := e.raceSettle(); r.Canceled != 1 {
		t.Fatalf("%+v", r)
	}
	if txt := e.raceNewsText(time.Date(2026, 12, 17, 0, 0, 0, 0, clock.TaipeiTZ)); !strings.Contains(txt, "沒有人報名") {
		t.Fatalf("%q", txt)
	}
}
