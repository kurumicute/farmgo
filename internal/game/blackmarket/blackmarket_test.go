package blackmarket

import (
	"math/rand/v2"
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/town"
	"farmgm/internal/game/treasure"
)

var thursday = time.Date(2026, 12, 31, 12, 0, 0, 0, clock.TaipeiTZ)

func TestOffers(t *testing.T) {
	list := Offers(thursday)
	if len(list) != 6 {
		t.Fatalf("%+v", list)
	}
	for _, o := range list {
		if o.Cost <= 0 || o.Name == "" || o.Emoji == "" {
			t.Fatalf("%+v", o)
		}
		if got, ok := OfferOf(o.Code, thursday); !ok || got != o {
			t.Fatal(o.Code)
		}
		if b, known := cosmetics.FindBadge(o.Code); o.Kind == town.KindBadge && (!known || b.Name != o.Name || b.DefaultPrice != 0 || o.Weekly != 0) {
			t.Fatal("名牌資料不一致", o, b)
		}
		if o.Code == exploration.FakeCoin {
			t.Fatal("不能用假幣買假幣")
		}
	}
	if len([]rune(Title)) > 20 {
		t.Fatal("稱號太長")
	}
}

// 稀有素材每週一 00:00（台灣時間）換一種，三週輪完；不是這一週的素材買不到。
func TestWeekMaterialRotates(t *testing.T) {
	seen := map[string]bool{}
	for w := range len(Materials) {
		day := thursday.AddDate(0, 0, 7*w)
		code := WeekMaterial(day)
		if seen[code] || exploration.Materials[code].Name == "" {
			t.Fatal(w, code)
		}
		seen[code] = true
		for _, m := range Materials {
			if _, ok := OfferOf(m, day); ok != (m == code) {
				t.Fatal(w, m, ok)
			}
		}
	}
	monday := time.Date(2027, 1, 4, 0, 0, 0, 0, clock.TaipeiTZ)
	if WeekMaterial(monday.Add(-time.Second)) != WeekMaterial(thursday) || WeekMaterial(monday) == WeekMaterial(thursday) {
		t.Fatal("要在週一 00:00 換")
	}
	if early := time.Date(2025, 12, 31, 0, 0, 0, 0, clock.TaipeiTZ); exploration.Materials[WeekMaterial(early)].Name == "" { // 第 0 週以前也要有
		t.Fatal(WeekMaterial(early))
	}
}

func TestConfig(t *testing.T) {
	t.Cleanup(featurecfg.Reset)
	v := defaults()
	delete(v, "guide_rolls") // 舊快照沒有的欄位用預設值
	if c, err := parse(v); err != nil || c.GuideRolls != 1 {
		t.Fatal(c, err)
	}
	v["piece_cost"] = -1
	if _, err := ValidateConfig(v); err == nil {
		t.Fatal("價格不能是負的")
	}
}

// 假幣不能自己生假幣：賄賂嚮導多抽的那一份、用假幣買 4 片碎片去尋寶，平均拿回的假幣都要比花掉的少很多。
func TestCoinsDoNotPayForThemselves(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	const n = 20_000
	cost, rolls, _ := Guide()
	for _, area := range exploration.AreaOrder {
		for _, level := range []int{1, 50} {
			coins := 0
			for range n {
				coins += exploration.Explore(area, level, rng.Float64, rolls).Items[exploration.FakeCoin]
				coins -= exploration.Explore(area, level, rng.Float64, 0).Items[exploration.FakeCoin]
			}
			if got := float64(coins) / n; got > float64(cost)/2 {
				t.Errorf("%s Lv.%d：賄賂一次平均多拿 %.2f 個假幣，花 %d 個", area, level, got, cost)
			}
		}
	}
	piece, _ := OfferOf(town.PieceCode, thursday)
	spend := piece.Cost * len(treasure.Pieces)
	for code, site := range treasure.Sites {
		coins := 0
		for range n {
			coins += treasure.Roll(site, rng.Float64).Items[exploration.FakeCoin]
		}
		if got := float64(coins) / n; got > float64(spend)/2 {
			t.Errorf("%s：一次尋寶平均拿回 %.2f 個假幣，4 片碎片花 %d 個", code, got, spend)
		} else {
			t.Logf("%s：平均拿回 %.2f／%d 個假幣", code, got, spend)
		}
	}
}
