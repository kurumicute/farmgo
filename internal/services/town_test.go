package services

import (
	"strings"
	"testing"
	"time"

	"farmgm/internal/game/balance"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/town"
)

// townFarmer 主群組裡可以捐款的玩家（Lv.5、有金幣）。
func (e *env) townFarmer(name string, groupID int64, gold int) int64 {
	e.t.Helper()
	pid := e.farmer(name, groupID)
	e.exec("UPDATE farms SET level = 5 WHERE player_id = $1", pid)
	e.setGoldRecorded(pid, gold)
	return pid
}

func (e *env) town(pid int64) TownView {
	e.t.Helper()
	return must[TownView](e.t)(e.s.Town(e.ctx, pid))
}

func (e *env) townBuilding(pid int64, code string) TownBuildingView {
	e.t.Helper()
	for _, b := range e.town(pid).Buildings {
		if b.Code == code {
			return b
		}
	}
	e.t.Fatal("沒有建築", code)
	return TownBuildingView{}
}

// 捐款蓋市集：最低金額、等級限制、超過的部分不扣；蓋好後同群組賣作物有加成，並記錄市集多賺多少。
func TestTownDonateAndMarketBuff(t *testing.T) {
	e := setup(t)
	home := e.group("主群組")
	newbie := e.farmer("新手", home)
	e.setGoldRecorded(newbie, 100_000)
	_, err := e.s.DonateTown(e.ctx, newbie, town.Market, town.KindUpgrade, 5_000)
	wantMsg(t, err, gameerr.Validation, "Lv.2 以上")
	pid := e.townFarmer("阿明", home, 100_000)
	_, err = e.s.DonateTown(e.ctx, pid, town.Market, town.KindUpgrade, 999)
	wantMsg(t, err, gameerr.Validation, "最少")
	_, err = e.s.DonateTown(e.ctx, pid, town.Market, town.KindUpkeep, 5_000)
	wantMsg(t, err, gameerr.Validation, "還沒蓋好")
	_, err = e.s.DonateTown(e.ctx, pid, town.Lab, town.KindUpgrade, 5_000) // 第二版才開放
	wantMsg(t, err, gameerr.NotFound, "沒有")

	v := e.town(pid)
	if !v.HasGroup || len(v.Buildings) != 2 || v.Buildings[0].State != "empty" || v.Buildings[0].Target != 5_000 || v.BaseSales != 0 {
		t.Fatalf("%+v", v)
	}
	r := e.ok(e.s.DonateTown(e.ctx, pid, town.Market, town.KindUpgrade, 8_000)) // S = 0：Lv.1 是最低建造費 5,000
	if r.GoldDelta != -5_000 || !strings.Contains(r.Message, "蓋好了") || !strings.Contains(r.Message, "超過的 3,000") {
		t.Fatal(r.Message)
	}
	b := e.townBuilding(pid, town.Market)
	if b.Level != 1 || b.State != "active" || b.Target != 7_500 || b.TargetLocked || b.EffectText != "作物售價 +3%" {
		t.Fatalf("%+v", b)
	}
	if e.gold(pid) != 95_000 {
		t.Fatal(e.gold(pid))
	}

	// 同群組賣作物 +3%，別的群組沒有
	other := e.townFarmer("阿華", e.group("別的群組"), 0)
	berry := must[CropCatalogEntry](t)(e.s.FindCropInfo(e.ctx, "strawberry"))
	e.give(pid, "strawberry", 100)
	e.give(other, "strawberry", 100)
	boosted := e.ok(e.s.SellCrop(e.ctx, pid, "strawberry", 100, "normal", "none")).GoldDelta
	plain := e.ok(e.s.SellCrop(e.ctx, other, "strawberry", 100, "normal", "none")).GoldDelta
	if plain != berry.SellPrice*100 || boosted != berry.SellPrice*103/100*100 {
		t.Fatal(plain, boosted)
	}
	b = e.townBuilding(pid, town.Market)
	if b.WeekGold != boosted-plain || b.MyGold != boosted-plain {
		t.Fatalf("%+v", b)
	}
	if n := e.scalar("SELECT count(*) FROM game_transactions WHERE event_type = 'sell' AND description LIKE '%群組小鎮・市集 Lv.1%'"); n != 1 {
		t.Fatal(n)
	}
	v = e.town(pid)
	if v.Points != 0 || v.DonatedToday != 5_000 || v.WeekRank != 1 || v.WeekDonated != 5_000 || len(v.Donors) != 1 || !v.Donors[0].Mine ||
		len(v.Logs) != 1 || v.Logs[0].Kind != town.LogBuilt {
		t.Fatalf("%+v", v)
	}
	e.invariant()
}

// 每日上限只算手動捐款。
func TestTownDailyCap(t *testing.T) {
	e := setup(t)
	pid := e.townFarmer("阿明", e.group("主群組"), 10_000_000)
	v := must[featurecfg.Value](t)(featurecfg.DeepCopy(featurecfg.Defaults(town.ConfigKey)))
	v["daily_cap"] = 10_000
	must[featurecfg.Value](t)(e.a.UpdateFeatureSettings(e.ctx, "root", town.ConfigKey, v))
	e.ok(e.s.DonateTown(e.ctx, pid, town.Market, town.KindUpgrade, 5_000))
	e.ok(e.s.DonateTown(e.ctx, pid, town.Market, town.KindUpgrade, 5_000))
	_, err := e.s.DonateTown(e.ctx, pid, town.Windmill, town.KindUpgrade, 5_000)
	wantMsg(t, err, gameerr.Validation, "每天最多手動捐")
}

// 風車：澆水後生長時間 -4%，記錄省下的秒數。
func TestTownWindmill(t *testing.T) {
	e := setup(t)
	home := e.group("主群組")
	pid := e.townFarmer("阿明", home, 100_000)
	e.ok(e.s.DonateTown(e.ctx, pid, town.Windmill, town.KindUpgrade, 5_000))
	e.grow(pid, 1, "tomato") // 300 秒 × 96% = 288 秒
	e.clock.Advance(287)
	if _, err := e.s.HarvestCrop(e.ctx, pid, 1); err == nil {
		t.Fatal("還沒長好")
	}
	e.clock.Advance(1)
	e.ok(e.s.HarvestCrop(e.ctx, pid, 1))
	if b := e.townBuilding(pid, town.Windmill); b.WeekSeconds != 12 || b.MySeconds != 12 {
		t.Fatalf("%+v", b)
	}
}

// 維護基金：快到期就續約；基金不夠時向設定自動捐款的玩家依比例扣款；都沒有就停工，停工滿 14 天降級。
func TestTownUpkeepAutopayStall(t *testing.T) {
	e := setup(t)
	home := e.group("主群組")
	pid := e.townFarmer("阿明", home, 1_000_000)
	pid2 := e.townFarmer("阿華", home, 1_000_000)
	e.ok(e.s.DonateTown(e.ctx, pid, town.Market, town.KindUpgrade, 5_000))
	// S = 0：維護費是最低的 750，基金最多 2 次（2026-12-18 維護費減半）
	r := e.ok(e.s.DonateTown(e.ctx, pid, town.Market, town.KindUpkeep, 5_000))
	if r.GoldDelta != -1_500 {
		t.Fatal(r.Message)
	}
	_, err := e.s.DonateTown(e.ctx, pid, town.Market, town.KindUpkeep, 1_000)
	wantMsg(t, err, gameerr.Validation, "存滿")
	first := *e.townBuilding(pid, town.Market).ActiveUntil
	e.clock.Advance(6*day + 3600) // 剩不到 24 小時
	if n := must[int](t)(e.s.SettleTowns(e.ctx)); n != 1 {
		t.Fatal(n)
	}
	b := e.townBuilding(pid, town.Market)
	if b.Fund != 750 || !b.ActiveUntil.Equal(first.Add(7*24*time.Hour)) {
		t.Fatalf("%+v", b)
	}
	// 兩個人設定自動捐款，基金用完後依比例分攤
	e.ok(e.s.SetTownAutopay(e.ctx, pid, town.Market, 3_000))
	e.ok(e.s.SetTownAutopay(e.ctx, pid2, town.Market, 1_000))
	e.clock.Advance(7 * day)
	must[int](t)(e.s.SettleTowns(e.ctx)) // 用掉基金的 750
	e.clock.Advance(7 * day)
	must[int](t)(e.s.SettleTowns(e.ctx)) // 基金 0：自動捐 750 = 563 + 187
	if a, b := e.scalar("SELECT coalesce(sum(amount), 0) FROM town_donations WHERE auto AND farm_id = (SELECT id FROM farms WHERE player_id = $1)", pid),
		e.scalar("SELECT coalesce(sum(amount), 0) FROM town_donations WHERE auto AND farm_id = (SELECT id FROM farms WHERE player_id = $1)", pid2); a != 563 || b != 187 {
		t.Fatal(a, b)
	}
	if b := e.townBuilding(pid, town.Market); b.State != "active" || b.Fund != 0 || b.Autopay != 3_000 {
		t.Fatalf("%+v", b)
	}
	// 取消自動捐款：到期就停工，日報有停工消息
	e.ok(e.s.SetTownAutopay(e.ctx, pid, town.Market, 0))
	e.ok(e.s.SetTownAutopay(e.ctx, pid2, town.Market, 0))
	e.clock.Advance(8 * day) // 過了到期時間
	must[int](t)(e.s.SettleTowns(e.ctx))
	b = e.townBuilding(pid, town.Market)
	if b.State != "stalled" || b.DowngradeAt == nil {
		t.Fatalf("%+v", b)
	}
	e.clock.Advance(day)
	if d := e.news(home, time.Time{}); !strings.Contains(d.Text, "停工") {
		t.Fatal(d.Text)
	}
	// 停工中賣作物沒有加成
	e.give(pid, "strawberry", 10)
	berry := must[CropCatalogEntry](t)(e.s.FindCropInfo(e.ctx, "strawberry"))
	if g := e.ok(e.s.SellCrop(e.ctx, pid, "strawberry", 10, "normal", "none")).GoldDelta; g != berry.SellPrice*10 {
		t.Fatal(g)
	}
	e.clock.Advance(14 * day)
	must[int](t)(e.s.SettleTowns(e.ctx))
	if b := e.townBuilding(pid, town.Market); b.Level != 0 || b.State != "empty" {
		t.Fatalf("%+v", b)
	}
	if n := e.scalar("SELECT count(*) FROM town_logs WHERE kind = 'downgrade'"); n != 1 {
		t.Fatal(n)
	}
	e.invariant()
}

// 建設點：每捐 GoldPerPoint 得 1 點，換道具；每週一結算繁榮榜，前 3 名加碼建設點，下週有獎牌。
func TestTownPointsAndProsperity(t *testing.T) {
	e := setup(t)
	v := must[featurecfg.Value](t)(featurecfg.DeepCopy(featurecfg.Defaults(town.ConfigKey)))
	v["gold_per_point"] = 1_000
	must[featurecfg.Value](t)(e.a.UpdateFeatureSettings(e.ctx, "root", town.ConfigKey, v))
	ga, gb := e.group("甲群組"), e.group("乙群組")
	a := e.townFarmer("阿明", ga, 1_000_000)
	b := e.townFarmer("阿華", gb, 1_000_000)
	e.ok(e.s.DonateTown(e.ctx, a, town.Market, town.KindUpgrade, 5_000))
	r := e.ok(e.s.DonateTown(e.ctx, a, town.Market, town.KindUpgrade, 7_500))
	if !strings.Contains(r.Message, "Lv.2") || !strings.Contains(r.Message, "建設點 +7") {
		t.Fatal(r.Message)
	}
	e.ok(e.s.DonateTown(e.ctx, b, town.Windmill, town.KindUpgrade, 5_000))
	shop := must[TownShopView](t)(e.s.TownShop(e.ctx, a))
	if shop.Points != 12 || len(shop.Items) != len(town.RedeemItems()) || shop.Items[0].Qty != 33 || shop.Items[0].Points != 1 {
		t.Fatalf("%+v", shop)
	}
	r = e.ok(e.s.RedeemTownPoints(e.ctx, a, balance.ItemFertilizer, 2))
	if e.qty(a, balance.ItemFertilizer) != 66 || !strings.Contains(r.Message, "剩 10 點") {
		t.Fatal(r.Message)
	}
	_, err := e.s.RedeemTownPoints(e.ctx, a, balance.ItemFertilizer, 11)
	wantMsg(t, err, gameerr.Validation, "建設點不足")
	board := must[TownBoardView](t)(e.s.TownBoard(e.ctx, b))
	if len(board.Rows) != 2 || board.Rows[0].GroupID != ga || board.Mine == nil || board.Mine.Rank != 2 || board.Rows[0].Levels != 2 {
		t.Fatalf("%+v", board)
	}
	// 週日的日報公布本週名次（2026-01-04 是週日）
	e.clock.Set(time.Date(2026, 1, 5, 1, 0, 0, 0, time.UTC)) // 台灣時間週一 09:00
	if d := e.news(ga, time.Time{}); !strings.Contains(d.Text, "本週小鎮繁榮榜：本群組第 **1** 名") {
		t.Fatal(d.Text)
	}
	must[int](t)(e.s.SettleTowns(e.ctx))
	must[int](t)(e.s.SettleTowns(e.ctx))                                                                                                   // 重複結算不會重複加碼
	if n := e.scalar("SELECT bonus_points FROM farm_town_points WHERE farm_id = (SELECT id FROM farms WHERE player_id = $1)", a); n != 2 { // 12 × 20%
		t.Fatal(n)
	}
	if va := e.town(a); va.Medal != 1 || va.Points != 12 {
		t.Fatalf("%+v", va)
	}
	if vb := e.town(b); vb.Medal != 2 {
		t.Fatalf("%+v", vb)
	}
	board = must[TownBoardView](t)(e.s.TownBoard(e.ctx, a))
	if len(board.Rows) != 0 || len(board.LastWeek) != 2 || board.LastWeek[0].GroupID != ga {
		t.Fatalf("%+v", board)
	}
	// 匿名顯示：其他群組不顯示名稱
	v["anonymous"] = 1
	must[featurecfg.Value](t)(e.a.UpdateFeatureSettings(e.ctx, "root", town.ConfigKey, v))
	board = must[TownBoardView](t)(e.s.TownBoard(e.ctx, a))
	if board.LastWeek[0].Name == "" || board.LastWeek[1].Name != "" {
		t.Fatalf("%+v", board.LastWeek)
	}
	e.invariant()
}

// 捐款不影響「淨賺金幣」。
func TestTownDonationNotNetGold(t *testing.T) {
	e := setup(t)
	pid := e.townFarmer("阿明", e.group("主群組"), 100_000)
	net := e.scalar("SELECT f.gold - s.non_operating_gold FROM farms f JOIN farm_stats s ON s.farm_id = f.id WHERE f.player_id = $1", pid)
	e.ok(e.s.DonateTown(e.ctx, pid, town.Market, town.KindUpgrade, 5_000))
	if n := e.scalar("SELECT f.gold - s.non_operating_gold FROM farms f JOIN farm_stats s ON s.farm_id = f.id WHERE f.player_id = $1", pid); n != net {
		t.Fatal(net, n)
	}
	e.invariant()
}
