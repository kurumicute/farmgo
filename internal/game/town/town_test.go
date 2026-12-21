package town

import (
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/events"
	"farmgm/internal/game/featurecfg"
)

var t0 = time.Date(2026, 11, 30, 12, 0, 0, 0, clock.TaipeiTZ) // 週一

func TestDefaultsValid(t *testing.T) {
	v, err := ValidateConfig(defaults())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parse(v); err != nil {
		t.Fatal(err)
	}
	bad := defaults()
	bad["market_effects"] = toAny([]int{3, 2, 7, 8, 9, 10, 11, 12, 13, 14})
	if _, err := ValidateConfig(bad); err == nil {
		t.Fatal("加成遞減要擋下")
	}
	bad = defaults()
	bad["market_effects"] = toAny([]int{3, 5})
	if _, err := ValidateConfig(bad); err == nil {
		t.Fatal("要有 10 級")
	}
	open := Open()
	if len(open) != 5 || open[0].Code != Market || open[1].Code != Windmill || open[2].Code != Lab || open[3].Code != Shrine ||
		open[4].Code != SeedLab { // 研究所、豐收祭壇 2026-12-18 開放；種子實驗室 2026-12-19 新增
		t.Fatal(open)
	}
	// 舊的設定快照沒有種子實驗室的欄位：用預設值補上，原本的設定照樣生效
	old := defaults()
	for k := range old {
		if k == "open_seedlab" || strings.HasPrefix(k, "seedlab_") {
			delete(old, k)
		}
	}
	old["min_build"] = 7_000
	c, err := parse(old)
	if err != nil || c.MinBuild != 7_000 || !c.Buildings[SeedLab].Open || c.SeedLabCrossPct != 25 {
		t.Fatal(err, c)
	}
}

// 建造費看 B（成員昨天的平均收入，2026-12-21）：B = 10 萬時 Lv.1 = 94,410，每級 ×1.5，Lv.1～10 合計約 B × 107；
// 維護費照舊看 S（設計稿第 2 節的數值，S = 300 萬）。
func TestCosts(t *testing.T) {
	const b = 100_000
	want := []int{94_410, 141_615, 212_423, 318_634, 477_951}
	for i, w := range want {
		if got := BuildCost(Market, i+1, b); got != w {
			t.Fatalf("Lv.%d %d", i+1, got)
		}
	}
	if got := BuildCost(Market, 10, b); got != 3_629_438 {
		t.Fatal(got)
	}
	if got := TotalBuildCost(Market, b); got < 10_600_000 || got > 10_800_000 {
		t.Fatal("合計約 B × 107", got)
	}
	if got := TotalBuildCost(Market, 0); got < 566_000 || got > 567_000 { // 沒有收入：全部用最低建造費
		t.Fatal(got)
	}
	const s = 3_000_000
	for lv, w := range map[int]int{1: 18_090, 2: 30_150, 3: 42_210, 4: 48_240, 10: 84_420} { // 維護費倍率 67%（2026-12-19）
		if got := Upkeep(Market, lv, s); got != w {
			t.Fatalf("維護 Lv.%d %d", lv, got)
		}
	}
	if got := Upkeep(Windmill, 1, s); got != 16_080 { // 3,000,000 × 20% × 4% × 67%
		t.Fatal(got)
	}
	if got := BuildCost(Windmill, 1, b); got != 94_410 { // 每棟的建造費率相同
		t.Fatal(got)
	}
	// 最低金額：B、S 很小時
	if BuildCost(Market, 1, 5_000) != 5_000 || Upkeep(Market, 1, 55_166) != 503 || BuildCost(Market, 3, 0) != 11_250 {
		t.Fatal(BuildCost(Market, 1, 5_000), Upkeep(Market, 1, 55_166), BuildCost(Market, 3, 0))
	}
	if MinBuild(10) != 192_217 || Upkeep(Market, 0, s) != 0 {
		t.Fatal(MinBuild(10))
	}
	if BaseSales(3_124_037, 3_894_424) != 3_124_037 || BaseSales(100, 4_000) != 1_000 {
		t.Fatal("S 取大的")
	}
}

func TestEvent(t *testing.T) {
	m, _ := Find(Market)
	w, _ := Find(Windmill)
	evs := []*events.Event{m.Event(3), w.Event(1)}
	if b := events.BonusOf(evs, "sell_price_pct", nil); b.Value != 7 || b.Applied[0].ID != -10 {
		t.Fatal(b)
	}
	if b := events.BonusOf(evs, "grow_reduction_pct", nil); b.Value != 4 {
		t.Fatal(b)
	}
	if m.Event(3).Name != "群組小鎮・市集 Lv.3" || m.Event(3).Description != "作物售價 +7%" {
		t.Fatal(m.Event(3))
	}
	if EffectText(Shrine, 1) != "種下的作物突變機率 +0.3%" || EffectText(Lab, 1) != "種下的作物品質機率 +1%" {
		t.Fatal(EffectText(Shrine, 1))
	}
}

// 種子實驗室：育苗 2、3 顆的機率，附帶雜交成功率與研究時間；不經活動效果加總。
func TestSeedLabEffect(t *testing.T) {
	if got := EffectText(SeedLab, 1); got != "育苗得到 2 顆以上 +8%、3 顆以上 +6%、4 顆 +4% 的機率，雜交成功率 +2%、育苗／雜交／突變研究時間 -2%" {
		t.Fatal(got)
	}
	d, _ := Find(SeedLab)
	e := d.Event(10)
	if e.LabCloneBP != 4_000 || e.LabThreeBP != 3_000 || e.LabFourBP != 2_000 || e.LabCrossBP != 1_000 || e.LabTimePct != 20 || e.Name != "群組小鎮・種子實驗室 Lv.10" {
		t.Fatalf("%+v", e)
	}
	for _, eff := range []string{"sell_price_pct", "grow_reduction_pct", "quality_bonus_bp", "mutation_bonus_bp"} {
		if b := events.BonusOf([]*events.Event{e}, eff, nil); b.Value != 0 || len(b.Applied) != 0 {
			t.Fatal(eff, b)
		}
	}
	if d.Plot != 4 || EffectText(SeedLab, 0) != "育苗得到 2 顆以上 +0%、3 顆以上 +0%、4 顆 +0% 的機率，雜交成功率 +0%、育苗／雜交／突變研究時間 -0%" {
		t.Fatal(d.Plot, EffectText(SeedLab, 0))
	}
}

func at(d time.Duration) time.Time { return t0.Add(d) }

const day = 24 * time.Hour

// 募集、蓋好、續約、停工、恢復、降級的完整流程（一棟建築用共用基金）。
func TestLifecycle(t *testing.T) {
	b := &Building{Code: Market, BaseSales: 3_000_000, BuildBase: 100_000}
	list := []*Building{b}
	fund := 0
	// 第一筆升級捐款鎖定目標 94,410（B = 10 萬）
	took, logs := ApplyUpgrade(b, &fund, 50_000, t0)
	if took != 50_000 || len(logs) != 0 || b.Target != 94_410 || b.Level != 0 || !b.TargetUntil.Equal(at(14*day)) {
		t.Fatalf("%+v %v", b, logs)
	}
	// 超過剩餘目標的部分不收
	took, logs = ApplyUpgrade(b, &fund, 100_000, at(time.Hour))
	if took != 44_410 || b.Level != 1 || len(logs) != 1 || logs[0].Kind != LogBuilt || !b.ActiveUntil.Equal(at(time.Hour+7*day)) {
		t.Fatalf("%d %+v %v", took, b, logs)
	}
	if b.Progress != 0 || b.Target != 0 || !b.Active(at(2*day)) {
		t.Fatalf("%+v", b)
	}
	// 沒有蓋好的建築不能存維護基金；Lv.1 最多 2 次維護費
	empty := 0
	if took, _ := AddFund([]*Building{{Code: Market}}, &empty, 1_000, t0); took != 0 || empty != 0 {
		t.Fatal(took)
	}
	took, _ = AddFund(list, &fund, 200_000, at(2*day))
	if took != 36_180 || fund != 36_180 || FundCap(list) != 36_180 {
		t.Fatal(took, fund)
	}
	// 剩超過 24 小時不續約
	if logs := Settle(b, &fund, at(5*day)); len(logs) != 0 || fund != 36_180 {
		t.Fatal(logs, fund)
	}
	// 剩不到 24 小時：扣一週，從原本的到期時間接下去
	if logs := Settle(b, &fund, at(6*day+2*time.Hour)); len(logs) != 0 || fund != 18_090 || !b.ActiveUntil.Equal(at(time.Hour+14*day)) {
		t.Fatal(logs, fund, b.ActiveUntil)
	}
	Settle(b, &fund, at(13*day+2*time.Hour))
	if fund != 0 || !b.ActiveUntil.Equal(at(time.Hour+21*day)) {
		t.Fatal(fund, b.ActiveUntil)
	}
	// 基金用完：到期就停工，停工從到期時間算
	end := at(time.Hour + 21*day)
	logs = Settle(b, &fund, end.Add(3*day))
	if len(logs) != 1 || logs[0].Kind != LogStall || !logs[0].At.Equal(end) || !b.Stalled(end.Add(3*day)) {
		t.Fatal(logs)
	}
	if !b.DowngradeAt(end.Add(3 * day)).Equal(end.Add(14 * day)) {
		t.Fatal(b.DowngradeAt(end.Add(3 * day)))
	}
	// 停工中補滿一週：從現在起運轉 7 天（不補停工的時間）
	now := end.Add(5 * day)
	took, logs = AddFund(list, &fund, 30_000, now)
	if took != 30_000 || len(logs) != 1 || logs[0].Kind != LogRestart || fund != 11_910 || !b.ActiveUntil.Equal(now.Add(7*day)) || b.StallFrom != nil {
		t.Fatalf("%d %v %+v", took, logs, b)
	}
	// 再停工滿 14 天降一級，降到 Lv.0
	stop := now.Add(7 * day)
	logs = Settle(b, &fund, stop.Add(14*day))
	if b.Level != 0 || len(logs) != 2 || logs[1].Kind != LogDowngrade || logs[1].Level != 0 || !logs[1].At.Equal(stop.Add(14*day)) ||
		b.ActiveUntil != nil || b.StallFrom != nil || fund != 11_910 {
		t.Fatalf("%v %+v", logs, b)
	}
}

// 共用維護基金（2026-12-19）：上限是所有蓋好的建築維護費合計的 FundWeeks 倍；捐一次給所有建築用，不夠時排前面的先續約。
func TestSharedFund(t *testing.T) {
	end := at(12 * time.Hour)
	m := &Building{Code: Market, Level: 1, ActiveUntil: ptrTime(end), BaseSales: 3_000_000}
	w := &Building{Code: Windmill, Level: 1, ActiveUntil: ptrTime(end), BaseSales: 3_000_000}
	e := &Building{Code: Lab, BaseSales: 3_000_000} // 還沒蓋：不算維護費
	list := Ordered(map[string]*Building{Windmill: w, Lab: e, Market: m})
	if len(list) != 3 || list[0] != m || list[1] != w || list[2] != e {
		t.Fatal(list)
	}
	um, uw := Upkeep(Market, 1, 3_000_000), Upkeep(Windmill, 1, 3_000_000)
	if TotalUpkeep(list) != um+uw || FundCap(list) != 2*(um+uw) || FundRoom(list, um) != 2*(um+uw)-um {
		t.Fatal(TotalUpkeep(list), FundCap(list))
	}
	// 只夠一棟：市集（排前面）續約，風車到期後停工
	fund := um + 100
	logs := SettleAll(list, &fund, t0)
	if len(logs) != 0 || fund != 100 || !m.ActiveUntil.Equal(end.Add(7*day)) || !w.ActiveUntil.Equal(end) {
		t.Fatal(logs, fund, m.ActiveUntil, w.ActiveUntil)
	}
	logs = SettleAll(list, &fund, end.Add(time.Hour))
	if len(logs) != 1 || logs[0].Code != Windmill || logs[0].Kind != LogStall {
		t.Fatal(logs)
	}
	// 捐一次：停工的風車恢復運轉，剩下的留在共用基金
	took, logs := AddFund(list, &fund, 10_000_000, end.Add(2*time.Hour))
	if took != 2*(um+uw)-100 || len(logs) != 1 || logs[0].Code != Windmill || logs[0].Kind != LogRestart ||
		fund != 2*(um+uw)-uw || !w.Active(end.Add(3*time.Hour)) {
		t.Fatal(took, logs, fund)
	}
}

func TestDowngradeSteps(t *testing.T) {
	end := t0
	b := &Building{Code: Windmill, Level: 3, ActiveUntil: &end, BaseSales: 1_000_000}
	fund := 0
	logs := Settle(b, &fund, end.Add(29*day))
	kinds := []string{}
	for _, l := range logs {
		kinds = append(kinds, l.Kind)
	}
	if b.Level != 1 || !slices.Equal(kinds, []string{LogStall, LogDowngrade, LogDowngrade}) || !b.StallFrom.Equal(end.Add(28*day)) {
		t.Fatal(b.Level, kinds, b.StallFrom)
	}
	// 降級後基金夠新等級的維護費：直接恢復運轉
	fund = Upkeep(Windmill, 1, b.BaseSales)
	logs = Settle(b, &fund, end.Add(30*day))
	if len(logs) != 1 || logs[0].Kind != LogRestart || fund != 0 {
		t.Fatal(logs)
	}
}

// 鎖定期限到了還沒蓋完：依新的 B 重算，進度保留；新目標比進度低時直接蓋完。
func TestTargetRelock(t *testing.T) {
	b := &Building{Code: Market, BaseSales: 3_000_000, BuildBase: 200_000}
	fund := 0
	ApplyUpgrade(b, &fund, 100_000, t0)
	b.BuildBase = 50_000 // 收入下降
	if logs := Settle(b, &fund, at(13*day)); len(logs) != 0 || b.Target != 188_820 {
		t.Fatal(b.Target)
	}
	logs := Settle(b, &fund, at(14*day))
	if b.Level != 1 || len(logs) != 1 || logs[0].Kind != LogBuilt || b.Progress != 52_795 {
		t.Fatalf("%+v %v", b, logs)
	}
	b.BuildBase = 500_000
	ApplyUpgrade(b, &fund, 1_000, at(15*day))
	if b.Target != 708_075 || b.Progress != 53_795 {
		t.Fatalf("%+v", b)
	}
	full := &Building{Code: Market, Level: MaxLevel}
	if took, _ := ApplyUpgrade(full, &fund, 1_000, t0); took != 0 || full.NextTarget() != 0 {
		t.Fatal(took)
	}
}

func TestSplit(t *testing.T) {
	for _, c := range []struct {
		need int
		caps []int
		want []int
	}{
		{100, []int{60, 0, 20}, []int{60, 0, 20}}, // 額度不夠：每人扣滿
		{100, []int{100, 100}, []int{50, 50}},
		{100, []int{200, 100}, []int{67, 33}},
		{10, []int{1, 1, 1, 100}, []int{0, 0, 0, 10}}, // 100/103 × 10 ≈ 9.7，餘數給小數最大的
		{0, []int{5}, []int{0}},
	} {
		got := Split(c.need, c.caps)
		sum := 0
		for i, g := range got {
			sum += g
			if g > max(c.caps[i], 0) {
				t.Fatal(c, got)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Fatal(c, got)
		}
	}
}

func TestPointsAndBundle(t *testing.T) {
	if Points(125_000, 3, 5) != 10 || Points(9_999, 0, 0) != 0 {
		t.Fatal(Points(125_000, 3, 5))
	}
	if p, q := Bundle(30); p != 1 || q != 33 {
		t.Fatal(p, q)
	}
	if p, q := Bundle(2_800); p != 3 || q != 1 {
		t.Fatal(p, q)
	}
	if p, q := Bundle(balance.Items[balance.ItemEarthworm].Price); p != 1 || q != 3 {
		t.Fatal(p, q)
	}
	if RankBonusPct(1) != 20 || RankBonusPct(3) != 5 || RankBonusPct(4) != 0 {
		t.Fatal(RankBonusPct(1))
	}
}

func TestWeekStart(t *testing.T) {
	sun := time.Date(2026, 12, 6, 23, 59, 0, 0, clock.TaipeiTZ)
	if !WeekStart(sun).Equal(time.Date(2026, 11, 30, 0, 0, 0, 0, clock.TaipeiTZ)) || !WeekStart(t0).Equal(WeekStart(sun)) {
		t.Fatal(WeekStart(sun))
	}
}

// 管理網站存過的設定會生效。
func TestCurrentFollowsSettings(t *testing.T) {
	t.Cleanup(featurecfg.Reset)
	v := defaults()
	v["open_lab"] = 0
	v["min_build"] = 8_000
	v["upkeep_scale_pct"] = 100
	featurecfg.SetCurrent(ConfigKey, v)
	if IsOpen(Lab) || MinBuild(1) != 8_000 || len(Open()) != 4 || Upkeep(Market, 1, 0) != 1_200 {
		t.Fatal(Open())
	}
}

// 建設點商店的道具清單可以在管理網站設定：只能是消耗型道具、不能重複；舊設定沒有這個欄位時用預設清單。
func TestRedeemItemsConfig(t *testing.T) {
	t.Cleanup(featurecfg.Reset)
	v := defaults()
	v["redeem_items"] = toAnyStrings([]string{balance.ItemPatrolTicket, balance.ItemFertilizer})
	out, err := ValidateConfig(v)
	if err != nil {
		t.Fatal(err)
	}
	featurecfg.SetCurrent(ConfigKey, out)
	if got := RedeemItems(); !slices.Equal(got, []string{balance.ItemPatrolTicket, balance.ItemFertilizer}) {
		t.Fatal(got)
	}
	for _, bad := range [][]string{{balance.ToolAutoWaterer}, {balance.ItemFertilizer, balance.ItemFertilizer}, {"nope"}, {}} {
		v["redeem_items"] = toAnyStrings(bad)
		if _, err := ValidateConfig(v); err == nil {
			t.Fatal("要擋下", bad)
		}
	}
	old := defaults()
	delete(old, "redeem_items")
	c, err := parse(old)
	if err != nil || !slices.Equal(c.RedeemItems, DefaultRedeemItems) {
		t.Fatal(err, c.RedeemItems)
	}
}

// TestPause 投票暫停（2026-12-19）：付過的運轉期跑完後不續約、不停工降級，維護費合計不算；恢復後照常續約或從恢復時停工倒數。
func TestPause(t *testing.T) {
	end := at(12 * time.Hour)
	m := &Building{Code: Market, Level: 3, ActiveUntil: ptrTime(end), BaseSales: 3_000_000}
	w := &Building{Code: Windmill, Level: 2, ActiveUntil: ptrTime(end), BaseSales: 3_000_000}
	list := []*Building{m, w}
	um := m.Upkeep()
	if l := w.Pause(t0); l.Kind != LogPause || !w.Paused() || w.VoteAction() != VoteResume || m.VoteAction() != VotePause {
		t.Fatal(l)
	}
	if TotalUpkeep(list) != um {
		t.Fatal("暫停的建築不算維護費", TotalUpkeep(list), um)
	}
	fund := 10 * um
	SettleAll(list, &fund, t0)
	if !w.ActiveUntil.Equal(end) || !w.Active(t0) || fund != 9*um {
		t.Fatal("暫停的建築不續約，但付過的運轉期照常運轉", w.ActiveUntil, fund)
	}
	// 一年後：沒有停工、沒有降級
	later := end.Add(365 * day)
	logs := Settle(w, &fund, later)
	if len(logs) != 0 || w.Level != 2 || w.Stalled(later) || w.Active(later) || w.DowngradeAt(later) != nil || w.StallFrom != nil {
		t.Fatal(logs, w)
	}
	// 恢復：基金夠就馬上續約
	if l := w.Resume(later); l.Kind != LogResume || w.Paused() {
		t.Fatal(l)
	}
	before := fund
	logs = Settle(w, &fund, later)
	if len(logs) != 1 || logs[0].Kind != LogRestart || fund != before-w.Upkeep() || !w.ActiveUntil.Equal(later.Add(7*day)) {
		t.Fatal(logs, fund, w.ActiveUntil)
	}
	// 恢復時基金不夠：從恢復的時間開始停工倒數（不會因為暫停期間直接降級）
	w.Pause(later)
	gone := later.Add(100 * day)
	fund = 0
	w.Resume(gone)
	logs = Settle(w, &fund, gone)
	if len(logs) != 1 || logs[0].Kind != LogStall || !w.StallFrom.Equal(gone) || w.Level != 2 {
		t.Fatal(logs, w.StallFrom)
	}
	// 停工中暫停：不再往降級倒數
	w.Pause(gone.Add(time.Hour))
	if Settle(w, &fund, gone.Add(60*day)); w.Level != 2 || w.StallFrom != nil {
		t.Fatal(w)
	}
	if VotesNeeded(10) != 3 || VotesNeeded(2) != 2 || VotesNeeded(0) != 1 {
		t.Fatal(VotesNeeded(10), VotesNeeded(2))
	}
}

// TestBuildCostCap 種子實驗室建造費合計最多 1,000 萬（2026-12-19）：合計超過時各級按比例壓低，沒超過的不變；其他建築不限。
func TestBuildCostCap(t *testing.T) {
	if got := TotalBuildCost(SeedLab, 200_000); got < 9_999_990 || got > 10_000_010 {
		t.Fatal(got)
	}
	// B = 5 萬：合計約 535 萬，沒超過上限，照原本的算法
	if BuildCost(SeedLab, 3, 50_000) != 106_211 || TotalBuildCost(SeedLab, 50_000) >= 10_000_000 {
		t.Fatal(BuildCost(SeedLab, 3, 50_000))
	}
	if TotalBuildCost(Market, 200_000) < 20_000_000 {
		t.Fatal("市集不限")
	}
	if BuildCost(SeedLab, 1, 0) != 5_000 {
		t.Fatal(BuildCost(SeedLab, 1, 0))
	}
	for l := 1; l <= MaxLevel; l++ {
		t.Logf("Lv.%d %d", l, BuildCost(SeedLab, l, 200_000))
	}
}
