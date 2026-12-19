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

// 捐獻紀錄：新的在前、每頁 10 筆、頁碼超過時讀最後一頁；可以只看自己的。
func TestTownRecords(t *testing.T) {
	e := setup(t)
	home := e.group("主群組")
	a := e.townFarmer("阿明", home, 1_000_000)
	b := e.townFarmer("阿華", home, 1_000_000)
	for range 12 {
		e.ok(e.s.DonateTown(e.ctx, a, town.Windmill, town.KindUpgrade, 1_000))
	}
	e.clock.Advance(60)
	e.ok(e.s.DonateTown(e.ctx, b, town.Market, town.KindUpgrade, 5_000))
	v := must[TownRecordsView](t)(e.s.TownRecords(e.ctx, a, 0, false))
	if v.Total != 13 || v.Pages != 2 || len(v.Rows) != 10 || v.Rows[0].Name != "阿華的農場" || v.Rows[0].Mine || v.Rows[0].What != "市集" ||
		!v.Rows[1].Mine || v.Rows[1].Kind != town.KindUpgrade || v.MyTotal != 12_000 {
		t.Fatalf("%+v", v)
	}
	if v := must[TownRecordsView](t)(e.s.TownRecords(e.ctx, a, 9, false)); v.Page != 1 || len(v.Rows) != 3 {
		t.Fatalf("%+v", v)
	}
	mine := must[TownRecordsView](t)(e.s.TownRecords(e.ctx, b, 0, true))
	if mine.Total != 1 || len(mine.Rows) != 1 || !mine.Rows[0].Mine || mine.Rows[0].Amount != 5_000 {
		t.Fatalf("%+v", mine)
	}
}

// 管理網站：各群組建築一覽與詳情；管理員調整等級、運轉時間、基金與進度（寫入管理紀錄）。
func TestTownAdminMonitorAndAdjust(t *testing.T) {
	e := setup(t)
	home := e.group("主群組")
	pid := e.townFarmer("阿明", home, 1_000_000)
	e.ok(e.s.DonateTown(e.ctx, pid, town.Market, town.KindUpgrade, 5_000))
	e.ok(e.s.SetTownAutopay(e.ctx, pid, 3_000))
	m := NewMonitorService(e.d, e.clock)
	list := must[[]TownGroupJSON](t)(m.Towns(e.ctx))
	if len(list) != 1 || list[0].GroupID != home || len(list[0].Buildings) != len(town.Defs) || list[0].Buildings[0].State != "active" ||
		list[0].Levels != 1 || list[0].WeekRank != 1 || list[0].WeekDonated != 5_000 || !list[0].Buildings[2].Open {
		t.Fatalf("%+v", list)
	}
	d := must[*TownDetailJSON](t)(m.TownDetail(e.ctx, home))
	if d == nil || len(d.Records) != 1 || d.RecordsTotal != 1 || len(d.Logs) != 1 || d.Logs[0].Kind != town.LogBuilt ||
		len(d.Autopay) != 1 || d.Autopay[0].WeeklyMax != 3_000 {
		t.Fatalf("%+v", d)
	}
	if d := must[*TownDetailJSON](t)(m.TownDetail(e.ctx, 999_999)); d != nil {
		t.Fatal("沒有的群組回傳 nil")
	}

	lv, hours, fund := 3, 48.0, 2_000
	b := must[TownBuildingJSON](t)(e.a.AdjustTownBuilding(e.ctx, "root", home, town.Windmill,
		TownAdjust{Level: &lv, RunHours: &hours, Fund: &fund, Reason: "補償停機"}))
	if b.Level != 3 || b.State != "active" || !b.ActiveUntil.Equal(e.clock.Now().Add(48*time.Hour)) || e.town(pid).Fund != 2_000 {
		t.Fatalf("%+v", b)
	}
	if d := must[*TownDetailJSON](t)(m.TownDetail(e.ctx, home)); d.Fund != 2_000 || d.TotalUpkeep == 0 || d.FundCap != 2*d.TotalUpkeep {
		t.Fatalf("%+v", d.TownGroupJSON)
	}
	if w := e.townBuilding(pid, town.Windmill); w.Level != 3 || w.State != "active" || w.EffectText != "澆水後生長時間 -10%" {
		t.Fatalf("%+v", w)
	}
	if n := e.scalar(`SELECT count(*) FROM admin_actions WHERE action = 'adjust_town_building' AND target_type = 'town'
		AND target_id = $1 AND details->>'reason' = '補償停機' AND details->>'code' = 'windmill'`, home); n != 1 {
		t.Fatal(n)
	}
	// 運轉時間 0：立刻停工，從現在開始算降級
	zero := 0.0
	b = must[TownBuildingJSON](t)(e.a.AdjustTownBuilding(e.ctx, "root", home, town.Market, TownAdjust{RunHours: &zero}))
	if b.State != "stalled" || b.DowngradeAt == nil || !b.DowngradeAt.Equal(e.clock.Now().Add(14*24*time.Hour)) {
		t.Fatalf("%+v", b)
	}
	// 降到 Lv.0
	none := 0
	if b := must[TownBuildingJSON](t)(e.a.AdjustTownBuilding(e.ctx, "root", home, town.Market, TownAdjust{Level: &none})); b.State != "empty" || b.ActiveUntil != nil {
		t.Fatalf("%+v", b)
	}
	bad := 11
	for _, c := range []struct {
		group int64
		code  string
		in    TownAdjust
		kind  gameerr.Kind
		msg   string
	}{
		{home, town.Market, TownAdjust{}, gameerr.Validation, "沒有要調整"},
		{home, town.Market, TownAdjust{Level: &bad}, gameerr.Validation, "等級"},
		{home, town.Shrine, TownAdjust{RunHours: &hours}, gameerr.Validation, "Lv.0"},
		{999_999, town.Market, TownAdjust{Level: &lv}, gameerr.NotFound, "找不到群組"},
		{home, "castle", TownAdjust{Level: &lv}, gameerr.NotFound, "沒有"},
	} {
		_, err := e.a.AdjustTownBuilding(e.ctx, "root", c.group, c.code, c.in)
		wantMsg(t, err, c.kind, c.msg)
	}
}

// 建設點商店的道具清單可以在管理網站設定；不在清單上的道具不能換。
func TestTownRedeemItemsSetting(t *testing.T) {
	e := setup(t)
	pid := e.townFarmer("阿明", e.group("主群組"), 1_000_000)
	v := must[featurecfg.Value](t)(featurecfg.DeepCopy(featurecfg.Defaults(town.ConfigKey)))
	v["redeem_items"] = []any{balance.ItemPatrolTicket}
	must[featurecfg.Value](t)(e.a.UpdateFeatureSettings(e.ctx, "root", town.ConfigKey, v))
	v["redeem_items"] = []any{balance.ToolAutoWaterer}
	_, err := e.a.UpdateFeatureSettings(e.ctx, "root", town.ConfigKey, v)
	wantMsg(t, err, gameerr.Validation, "不是消耗型道具")
	e.ok(e.s.DonateTown(e.ctx, pid, town.Market, town.KindUpgrade, 5_000))
	e.ok(e.s.DonateTown(e.ctx, pid, town.Market, town.KindUpgrade, 5_000)) // 累計 10,000 = 1 點
	shop := must[TownShopView](t)(e.s.TownShop(e.ctx, pid))
	if len(shop.Items) != 1 || shop.Items[0].Code != balance.ItemPatrolTicket || shop.Points != 1 {
		t.Fatalf("%+v", shop)
	}
	_, err = e.s.RedeemTownPoints(e.ctx, pid, balance.ItemFertilizer, 1)
	wantMsg(t, err, gameerr.NotFound, "建設點不能換")
	r := e.ok(e.s.RedeemTownPoints(e.ctx, pid, balance.ItemPatrolTicket, 1))
	if !strings.Contains(r.Message, "巡查券") || e.qty(pid, balance.ItemPatrolTicket) != shop.Items[0].Qty {
		t.Fatal(r.Message)
	}
}
