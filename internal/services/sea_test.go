package services

// 🧭 航海船商、出航中不能在岸上買東西、船員有船長那艘船的效果（2026-12-26）。

import (
	"strings"
	"testing"
	"time"

	"farmgm/internal/game/boat"
	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/decor"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

func TestSeaMerchantPrice(t *testing.T) {
	e := setup(t)
	pid := e.sailor(3, "deep_sea_bait")
	ledger := func() string {
		return e.text("SELECT (f.gold - COALESCE(sum(g.gold_delta), 0))::text FROM farms f LEFT JOIN game_transactions g ON g.farm_id = f.id GROUP BY f.id, f.gold")
	}
	start := ledger() // sailor 直接改過金幣：只比對之後的變化
	shop := must[FishingShop](t)(e.f.FishingShop(e.ctx, pid))
	price := map[string]int{}
	for _, i := range shop.Items {
		price[i.Code] = i.Price
	}
	if shop.Sea.AtSea() || shop.Sea.Cost(33) != 33 {
		t.Fatalf("%+v", shop.Sea)
	}
	// 在岸上：原價
	if r := e.ok(e.f.BuyFishingGear(e.ctx, pid, "worm_bait", 10)); r.GoldDelta != -10*price["worm_bait"] {
		t.Fatalf("%+v", r)
	}
	v := e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
	shop = must[FishingShop](t)(e.f.FishingShop(e.ctx, pid))
	if !shop.Sea.AtSea() || !shop.Sea.Open || !shop.Sea.Boat || !shop.Sea.Until.Equal(e.boatState(pid).TripEnd()) {
		t.Fatalf("%+v", shop.Sea)
	}
	// 海上：總價 +10%，不滿 1 金進位（不是每個進位）
	for _, c := range []struct {
		code string
		qty  int
	}{{"worm_bait", 1}, {"worm_bait", 7}, {"deep_sea_bait", 10}} {
		total := c.qty * price[c.code]
		want := (total*110 + 99) / 100
		if want <= total {
			t.Fatal("題目沒有加價", c)
		}
		if r := e.ok(e.f.BuyFishingGear(e.ctx, pid, c.code, c.qty)); r.GoldDelta != -want {
			t.Errorf("%s ×%d：%d，應該是 -%d", c.code, c.qty, r.GoldDelta, want)
		}
	}
	lamp := boat.ItemPrice(boat.ItemLamp)
	if r := e.ok(e.f.BuyBoatItem(e.ctx, pid, boat.ItemLamp, 2)); r.GoldDelta != -(lamp*2*110+99)/100 {
		t.Fatalf("%+v", r)
	}
	if n := e.text(`SELECT count(*)::text FROM game_transactions WHERE description LIKE '%（航海船商）'`); n != "4" {
		t.Fatal("交易紀錄要寫是跟船商買的", n)
	}
	// 船的等級不夠（活動、資料修改等）：船上沒有船商
	e.exec("UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{level}', '2')::json WHERE tool_code = $1", boat.ToolCode)
	_, err := e.f.BuyFishingGear(e.ctx, pid, "worm_bait", 1)
	wantMsg(t, err, gameerr.Validation, "沒有 🧭 航海船商")
	_, err = e.f.BuyBoatItem(e.ctx, pid, boat.ItemLamp, 1)
	wantMsg(t, err, gameerr.Validation, "沒有 🧭 航海船商")
	// 回岸：恢復原價
	e.giveUp(pid, v)
	e.clock.Advance(float64(boat.Current().TripMinutes+10) * 60)
	if r := e.ok(e.f.BuyFishingGear(e.ctx, pid, "worm_bait", 10)); r.GoldDelta != -10*price["worm_bait"] {
		t.Fatalf("%+v", r)
	}
	if now := ledger(); now != start {
		t.Fatal("金幣和交易紀錄對不起來", start, now)
	}
}

// 出航中，岸上的每一種商店都不能買；回岸後就能買。
func TestShoreShopsClosedAtSea(t *testing.T) {
	e := setup(t)
	pid := e.sailor(3, "deep_sea_bait")
	badge, theme := "", ""
	for _, b := range cosmetics.Badges {
		if cosmetics.BadgePrice(b.Code) > 0 {
			badge = b.Code
			break
		}
	}
	for _, it := range cosmetics.Themes {
		if cosmetics.Price(cosmetics.KindTheme, it.Code) > 0 {
			theme = it.Code
			break
		}
	}
	buys := map[string]func() (ActionResult, error){
		"種子":     func() (ActionResult, error) { return e.s.BuySeeds(e.ctx, pid, "wheat", 1) },
		"道具":     func() (ActionResult, error) { return e.s.BuyItem(e.ctx, pid, "fertilizer", 1) },
		"倉庫擴大卷":  func() (ActionResult, error) { return e.s.ExpandWarehouse(e.ctx, pid) },
		"素材背包擴充": func() (ActionResult, error) { return e.s.ExpandMaterialBag(e.ctx, pid) },
		"溫室":     func() (ActionResult, error) { return e.s.UpgradeGreenhouse(e.ctx, pid) },
		"擺設":     func() (ActionResult, error) { return e.s.BuyDecor(e.ctx, pid, decor.Catalog[0].Code) },
		"名牌":     func() (ActionResult, error) { return e.s.BuyBadge(e.ctx, pid, badge) },
		"外觀":     func() (ActionResult, error) { return e.s.BuyCosmetic(e.ctx, pid, cosmetics.KindTheme, theme) },
		"動物":     func() (ActionResult, error) { return e.r.BuyAnimals(e.ctx, pid, "chicken", 1) },
		"寵物":     func() (ActionResult, error) { return e.r.BuyPet(e.ctx, pid, "dog") },
		"防守設施":   func() (ActionResult, error) { return e.so.BuyDefense(e.ctx, pid, "scarecrow") },
	}
	v := e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotOffshore))
	gold := e.gold(pid)
	for name, buy := range buys {
		if _, err := buy(); err == nil || !strings.Contains(err.Error(), "你正在出航，不能在岸上的商店買東西") {
			t.Errorf("出航中買%s：%v", name, err)
		}
	}
	if e.gold(pid) != gold {
		t.Fatal("擋下來的購買不能扣錢")
	}
	if until, err := e.s.SeaUntil(e.ctx, pid); err != nil || until == nil || !until.Equal(e.boatState(pid).TripEnd()) {
		t.Fatal(until, err)
	}
	e.giveUp(pid, v)
	e.clock.Advance(float64(boat.Current().TripMinutes+10) * 60)
	if until, err := e.s.SeaUntil(e.ctx, pid); err != nil || until != nil {
		t.Fatal(until, err)
	}
	for name, buy := range buys {
		if _, err := buy(); err != nil && strings.Contains(err.Error(), "出航") {
			t.Errorf("回岸後買%s：%v", name, err)
		}
	}
	e.ok(e.s.BuySeeds(e.ctx, pid, "wheat", 1))
}

// 組隊：沒有船的船員也有船長那艘船的效果（上鉤、售價）、可以跟船商買；集魚燈、冰鮮箱各用各的。
func TestCrewSharesCaptainShip(t *testing.T) {
	e := setup(t)
	ids := e.crew(2)
	captain, mate := ids[0], ids[1]
	e.boatOf(captain, 5)
	e.give(captain, boat.ItemIce, 1)
	e.ok(e.f.CreateParty(e.ctx, captain, fishing.SpotAbyss))
	e.ok(e.f.JoinParty(e.ctx, mate, e.sail(captain).Room.ID))
	e.ready(mate)
	e.ready(captain)
	e.ok(e.f.UseBoatItem(e.ctx, captain, boat.ItemIce, true))
	v := e.view(e.f.StartFishing(e.ctx, mate))
	if v.Crew == nil || v.Crew.Ship != 5 {
		t.Fatalf("%+v", v.Crew)
	}
	var level, ice int
	if err := e.d.Pool.QueryRow(e.ctx, `SELECT COALESCE((state->>'boat_level')::int, 0), COALESCE((state->>'ice_pct')::int, 0)
		FROM fishing_sessions WHERE id = $1`, v.ID).Scan(&level, &ice); err != nil {
		t.Fatal(err)
	}
	if level != 5 || ice != 0 {
		t.Fatalf("船員這一竿：漁船 Lv.%d、冰鮮箱 +%d%%", level, ice)
	}
	if boat.BiteSpeedPct(level, fishing.SpotAbyss) != boat.Current().SpeedPct || boat.Bonus(level, fishing.SpotAbyss, 0, 1) != boat.Current().ColdPct {
		t.Fatal("Lv.5 的船要有快艇、冷藏艙的效果")
	}
	shop := must[FishingShop](t)(e.f.FishingShop(e.ctx, mate))
	if !shop.Sea.Open || shop.Sea.Boat {
		t.Fatalf("%+v", shop.Sea)
	}
	e.ok(e.f.BuyFishingGear(e.ctx, mate, "deep_sea_bait", 1))
	_, err := e.s.BuySeeds(e.ctx, mate, "wheat", 1)
	wantMsg(t, err, gameerr.Validation, "不能在岸上的商店買東西")
	// 提早下船就回岸了：原價、岸上的商店也能買
	e.giveUp(mate, v)
	e.ok(e.f.LeaveParty(e.ctx, mate))
	if shop := must[FishingShop](t)(e.f.FishingShop(e.ctx, mate)); shop.Sea.AtSea() {
		t.Fatalf("%+v", shop.Sea)
	}
	e.ok(e.s.BuySeeds(e.ctx, mate, "wheat", 1))
}

// 買得起幾個要和實際扣的錢一致：剛好買得起 N 個、少 1 金就只能買 N-1 個（岸上、跟航海船商買都一樣，2026-12-27）。
func TestSeaShopAffordable(t *testing.T) {
	for name, sea := range map[string]SeaShop{"岸上": {}, "出航中": {Until: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC), Open: true, Boat: true}} {
		for _, price := range []int{1, 33, 105, 5_000, 12_345} {
			for n := 1; n <= boat.ItemMaxBuy; n++ {
				cost := sea.Cost(price * n)
				if got := sea.Affordable(cost, price); got != n {
					t.Fatal(name, price, n, got)
				}
				if got := sea.Affordable(cost-1, price); got >= n {
					t.Fatal(name, "錢不夠", price, n, got)
				}
			}
		}
	}
}
