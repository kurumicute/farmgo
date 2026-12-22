package services

import (
	"testing"

	"farmgm/internal/game/boat"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/gameerr"
)

// 漁船 Lv.1 降價退差額（2026-12-22）：用舊價格 150,000 買的退 100,000，用新價格買的不退；試算不寫入，只能執行一次。
func TestRefundBoatPriceCut(t *testing.T) {
	e := setup(t)
	old := e.player()
	cur := e.player()
	// 舊價格買
	v := must[featurecfg.Value](t)(featurecfg.DeepCopy(featurecfg.Defaults(boat.ConfigKey)))
	v["prices"] = []int{150_000, 200_000, 450_000, 800_000, 1_700_000}
	must[featurecfg.Value](t)(e.a.UpdateFeatureSettings(e.ctx, "root", boat.ConfigKey, v))
	e.exec("UPDATE farms SET level = $2 WHERE player_id = $1", old, boat.FarmLevel(1))
	e.setGoldRecorded(old, 150_000)
	e.ok(e.f.UpgradeBoat(e.ctx, old))
	// 改回預設（50,000）再買
	must[featurecfg.Value](t)(e.a.UpdateFeatureSettings(e.ctx, "root", boat.ConfigKey, featurecfg.Defaults(boat.ConfigKey)))
	if boat.Price(1) != 50_000 {
		t.Fatal(boat.Price(1))
	}
	e.exec("UPDATE farms SET level = $2 WHERE player_id = $1", cur, boat.FarmLevel(1))
	e.setGoldRecorded(cur, 50_000)
	e.ok(e.f.UpgradeBoat(e.ctx, cur))

	dry := must[BoatRefundReport](t)(e.a.RefundBoatPriceCut(e.ctx, "root", false))
	if dry.Applied || len(dry.Rows) != 1 || e.gold(old) != 0 {
		t.Fatalf("%+v", dry)
	}
	r := must[BoatRefundReport](t)(e.a.RefundBoatPriceCut(e.ctx, "root", true))
	if !r.Applied || len(r.Rows) != 1 || r.Rows[0].Paid != 150_000 || r.Rows[0].Refund != 100_000 || e.gold(old) != 100_000 || e.gold(cur) != 0 {
		t.Fatalf("%+v", r)
	}
	_, err := e.a.RefundBoatPriceCut(e.ctx, "root", true)
	wantMsg(t, err, gameerr.Validation, "已經退過")
	e.invariant()
}
