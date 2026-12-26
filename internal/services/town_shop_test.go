package services

// 建設點商店的限定商品（2026-12-26）：每週限量、自選碎片、小鎮收藏，以及沒有漁船、出航中不能換。

import (
	"testing"

	"farmgm/internal/game/boat"
	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/town"
	"farmgm/internal/game/treasure"
)

// townPoints 直接給建設點（以加碼的方式，不影響金幣）。
func (e *env) townPoints(pid int64, n int) {
	e.t.Helper()
	e.exec(`INSERT INTO farm_town_points (farm_id, bonus_points) SELECT id, $2 FROM farms WHERE player_id = $1
		ON CONFLICT (farm_id) DO UPDATE SET bonus_points = farm_town_points.bonus_points + EXCLUDED.bonus_points`, pid, n)
}

func (e *env) townShop(pid int64) TownShopView {
	e.t.Helper()
	return must[TownShopView](e.t)(e.s.TownShop(e.ctx, pid))
}

func TestTownSpecialWeeklyLimit(t *testing.T) {
	e := setup(t)
	pid := e.sailor(1, "worm_bait")
	e.townPoints(pid, 100)
	v := e.townShop(pid)
	if len(v.Specials) != len(town.Specials) || v.Specials[0].Code != boat.ItemClip || v.Specials[0].Left != 5 || !v.HasBoat {
		t.Fatalf("%+v", v.Specials)
	}
	for _, s := range v.Specials { // 出航券不賣（使用者要求）
		if s.Code == boat.ItemTicketOffshore || s.Code == boat.ItemTicketAbyss {
			t.Fatal("建設點商店不賣出航券")
		}
	}
	r := e.ok(e.s.RedeemTownSpecial(e.ctx, pid, boat.ItemClip, "", 3))
	if e.itemQty(pid, boat.ItemClip) != 3 || r.GoldDelta != 0 {
		t.Fatal(e.itemQty(pid, boat.ItemClip), r)
	}
	if v = e.townShop(pid); v.Points != 91 || v.Specials[0].Left != 2 || v.Specials[1].Left != 5 {
		t.Fatalf("%d %+v", v.Points, v.Specials)
	}
	_, err := e.s.RedeemTownSpecial(e.ctx, pid, boat.ItemClip, "", 3)
	wantMsg(t, err, gameerr.Validation, "這週還能換 2 個")
	e.ok(e.s.RedeemTownSpecial(e.ctx, pid, boat.ItemClip, "", 2))
	_, err = e.s.RedeemTownSpecial(e.ctx, pid, boat.ItemClip, "", 1)
	wantMsg(t, err, gameerr.Validation, "已經換滿 5 個")
	// 測試時鐘是 2026-01-01（週四）：四天後是下週一，重置
	e.clock.Advance(4 * 86400)
	if v = e.townShop(pid); v.Specials[0].Left != 5 {
		t.Fatalf("%+v", v.Specials[0])
	}
	// 點數不夠：不扣次數、不給道具
	e.exec("UPDATE farm_town_points SET spent_points = bonus_points - 2")
	_, err = e.s.RedeemTownSpecial(e.ctx, pid, boat.ItemClip, "", 1)
	wantMsg(t, err, gameerr.Validation, "建設點不足")
	if v = e.townShop(pid); v.Specials[0].Left != 5 || v.Points != 2 || e.itemQty(pid, boat.ItemClip) != 5 {
		t.Fatalf("%+v", v)
	}
	_, err = e.s.RedeemTownSpecial(e.ctx, pid, boat.ItemTicketAbyss, "", 1)
	wantMsg(t, err, gameerr.NotFound, "建設點不能換")
	// sailor 直接設定金幣，所以不能用 invariant()：比對兌換沒有動到金幣，而且有交易紀錄
	if n := e.scalar("SELECT gold FROM farms WHERE player_id = $1", pid); n != 1_000_000 {
		t.Fatal("兌換不能動到金幣", n)
	}
	if n := e.scalar("SELECT coalesce(sum(quantity), 0)::int FROM game_transactions WHERE event_type = 'exchange' AND item_code = $1", boat.ItemClip); n != 5 {
		t.Fatal("交易紀錄", n)
	}
}

func TestTownSpecialPieces(t *testing.T) {
	e := setup(t)
	pid := e.townFarmer("阿明", e.group("主群組"), 1_000)
	e.townPoints(pid, 100)
	_, err := e.s.RedeemTownSpecial(e.ctx, pid, town.PieceCode, "", 1)
	wantMsg(t, err, gameerr.Validation, "方位")
	for _, piece := range treasure.Pieces { // 四個方位共用每週 4 片
		e.ok(e.s.RedeemTownSpecial(e.ctx, pid, town.PieceCode, piece, 1))
	}
	tv := must[TreasureView](t)(e.s.TreasureMap(e.ctx, pid))
	if !tv.Complete {
		t.Fatalf("%+v", tv.Pieces)
	}
	_, err = e.s.RedeemTownSpecial(e.ctx, pid, town.PieceCode, "n", 1)
	wantMsg(t, err, gameerr.Validation, "換滿")
	if v := e.townShop(pid); v.Points != 80 {
		t.Fatal(v.Points)
	}
	// 沒有漁船：船上道具用不到，不能換
	if v := e.townShop(pid); v.HasBoat || !v.Specials[0].NeedBoat {
		t.Fatalf("%+v", v.Specials[0])
	}
	_, err = e.s.RedeemTownSpecial(e.ctx, pid, boat.ItemChart, "", 1)
	wantMsg(t, err, gameerr.Validation, "漁船")
	e.invariant()
}

func TestTownSouvenirs(t *testing.T) {
	e := setup(t)
	pid := e.townFarmer("阿明", e.group("主群組"), 1_000)
	e.townPoints(pid, 135)
	_, err := e.s.RedeemTownSpecial(e.ctx, pid, "榮譽鎮長", "", 1)
	wantMsg(t, err, gameerr.Validation, "建設點不足")
	e.ok(e.s.RedeemTownSpecial(e.ctx, pid, town.BadgeCode, "", 1))
	e.ok(e.s.RedeemTownSpecial(e.ctx, pid, "小鎮功臣", "", 1))
	_, err = e.s.RedeemTownSpecial(e.ctx, pid, town.BadgeCode, "", 1)
	wantMsg(t, err, gameerr.AlreadyExists, "已經有")
	v := e.townShop(pid)
	if v.Points != 5 || !v.Souvenirs[0].Owned || !v.Souvenirs[1].Owned || v.Souvenirs[2].Owned {
		t.Fatalf("%d %+v", v.Points, v.Souvenirs)
	}
	owned := false
	for _, b := range must[BadgeView](t)(e.s.Badges(e.ctx, pid)).Items {
		owned = owned || b.Code == town.BadgeCode && b.Owned && b.Source == cosmetics.SourceTown && b.Price == 0
	}
	if !owned {
		t.Fatal("名牌頁要看得到小鎮居民")
	}
	if _, err := e.p.SetTitle(e.ctx, pid, "小鎮功臣"); err != nil {
		t.Fatal(err)
	}
	if TitleSource(cosmetics.SourceTown) != "群組小鎮" {
		t.Fatal(TitleSource(cosmetics.SourceTown))
	}
	e.invariant()
}

// 出航中人在海上：建設點商店也是岸上的商店，不能拿來補船上道具。
func TestTownShopClosedAtSea(t *testing.T) {
	e := setup(t)
	pid := e.sailor(3, "deep_sea_bait")
	e.townPoints(pid, 100)
	e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
	if v := e.townShop(pid); v.SeaUntil == nil {
		t.Fatal("要顯示出航中")
	}
	_, err := e.s.RedeemTownSpecial(e.ctx, pid, boat.ItemClip, "", 1)
	wantMsg(t, err, gameerr.Validation, "正在出航")
	_, err = e.s.RedeemTownPoints(e.ctx, pid, "fertilizer", 1)
	wantMsg(t, err, gameerr.Validation, "正在出航")
	e.clock.Advance(float64(boat.Current().TripMinutes*60 + 1))
	e.ok(e.s.RedeemTownSpecial(e.ctx, pid, boat.ItemClip, "", 1))
}

// 點數與上限可以在管理網站調整；點數 0 = 不賣。
func TestTownSpecialSettings(t *testing.T) {
	e := setup(t)
	pid := e.sailor(1, "worm_bait")
	e.townPoints(pid, 100)
	e.mustFeature(town.ConfigKey, featurecfg.Value{"special_points": []any{0, 8, 5, 5, 15}, "special_weekly": []any{5, 1, 3, 4, 2},
		"souvenir_points": []any{30, 0, 300}})
	v := e.townShop(pid)
	if len(v.Specials) != 4 || v.Specials[0].Code != boat.ItemTrident || v.Specials[0].Points != 8 || v.Specials[0].Left != 1 || len(v.Souvenirs) != 2 {
		t.Fatalf("%+v %+v", v.Specials, v.Souvenirs)
	}
	_, err := e.s.RedeemTownSpecial(e.ctx, pid, boat.ItemClip, "", 1)
	wantMsg(t, err, gameerr.NotFound, "建設點不能換")
}
