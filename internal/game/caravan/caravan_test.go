package caravan

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/featurecfg"
)

func TestCosts(t *testing.T) {
	c := Current()
	if c.Toll(1_500) != 200 || c.Toll(3_000) != 300 || c.Toll(50_000) != 5_000 || c.GuardFee(50_000, 3) != 7_500 || c.GuardFee(50_000, 0) != 0 {
		t.Fatal("路費、護衛費不對")
	}
	if c.Draws(Oasis, 4_999) != 1 || c.Draws(Oasis, 5_000) != 2 || c.Draws(Port, 100_000) != 3 {
		t.Fatal("抽獎次數不對")
	}
	if c.MinValue(Oasis) != 1_000 || c.MinValue(Port) != 8_000 {
		t.Fatal("最低貨物價值不對")
	}
	if c.ItemValue(300, 10, false) != 3_000 || c.ItemValue(300, 10, true) != 4_500 {
		t.Fatal("本週需求 ×1.5")
	}
	if c.Duration(Oasis, false) != 12*time.Hour || c.Duration(Oasis, true) != 15*time.Hour {
		t.Fatal("暴風 +25%")
	}
	if c.Capacity(0) != 20 || c.Capacity(10) != 220 {
		t.Fatal("載貨量不對")
	}
	if p, ok := c.WagonUpgrade(0); !ok || p != 20_000 {
		t.Fatalf("第 1 級 %d", p)
	}
	if p, ok := c.WagonUpgrade(9); !ok || p < 3_960_000 || p > 3_970_000 {
		t.Fatalf("最後一級 %d", p)
	}
	if _, ok := c.WagonUpgrade(10); ok {
		t.Fatal("最高 10 級")
	}
}

func TestDemandStableWithinWeek(t *testing.T) {
	mon := time.Date(2026, 12, 7, 0, 0, 0, 0, clock.TaipeiTZ)
	one, two := false, false
	for _, r := range RouteOrder {
		for _, w := range Routes[r].Wanted {
			if _, ok := balance.Goods[w]; !ok {
				t.Errorf("%s 的 %s 不是加工品", r, w)
			}
		}
		for w := range 60 {
			start := mon.AddDate(0, 0, 7*w)
			got := Demand(r, start)
			if !slices.Equal(got, Demand(r, start.AddDate(0, 0, 7).Add(-time.Second))) {
				t.Fatal("同一週要一樣")
			}
			one, two = one || len(got) == 1, two || len(got) == 2
			if len(got) < 1 || len(got) > 2 || (len(got) == 2 && got[0] == got[1]) {
				t.Fatalf("%v", got)
			}
		}
	}
	if !one || !two {
		t.Fatal("應該有時 1 種、有時 2 種")
	}
}

func TestRollRobbery(t *testing.T) {
	c := Current()
	seq := func(v ...float64) func() float64 {
		i := -1
		return func() float64 { i++; return v[min(i, len(v)-1)] }
	}
	r := c.Roll(Oasis, 50_000, 0, seq(0.29, 0.999, 0.5)) // 被搶、少最多
	if !r.Robbed || r.LossPct != 60 || r.Planned != 11 || r.Draws != 4 {
		t.Fatalf("%+v", r)
	}
	if r := c.Roll(Oasis, 0, 0, seq(0, 0.999)); r.Draws != 1 { // 至少保留 1 次
		t.Fatalf("%+v", r)
	}
	if r := c.Roll(Oasis, 50_000, 3, seq(0.05)); r.Robbed || r.Draws != 11 {
		t.Fatalf("3 級護衛 3%%：%+v", r)
	}
}

// 能賣錢或有商店價格的獎勵，期望值要低於貨物價值的 30%（確保商隊不會比直接賣貨更賺）。
func TestSellableRewardsUnderThirtyPercent(t *testing.T) {
	c := Current()
	rng := rand.New(rand.NewPCG(1, 2)).Float64
	for _, route := range RouteOrder {
		const trips = 20_000
		value := int64(c.Routes[route].Unit) * 2
		total := 0
		for range trips {
			for _, it := range c.Roll(route, value, 0, rng).Items {
				price := balance.Goods[it.Code].SellPrice
				if price == 0 {
					price = balance.Items[it.Code].Price
				}
				total += price * it.Qty
			}
		}
		if avg := float64(total) / trips; avg >= float64(value)*0.3 {
			t.Errorf("%s：平均 %.0f，貨物價值 %d", route, avg, value)
		}
	}
}

func TestDropsText(t *testing.T) {
	c := Current()
	for _, r := range RouteOrder {
		if got := FormatDrops(c.Routes[r].Drops); got != routeDefaults[r].drops {
			t.Errorf("%s 來回轉換不同：%s", r, got)
		}
	}
	for _, s := range []string{"", "樹脂:35", "假幣:10:1-1", "麵包:10:1-1", "樹脂:0:1-2", "樹脂:5:3-2", "樹脂:5:1-2；樹脂:5:1-2", "樹脂:5:1-999"} {
		if _, err := ParseDrops(s); err == nil {
			t.Errorf("%q 應該要被擋下", s)
		}
	}
	if d, err := ParseDrops("resin:5:2"); err != nil || d[0].Low != 2 || d[0].High != 2 {
		t.Fatalf("%v %v", d, err)
	}
}

func TestValidateConfig(t *testing.T) {
	d := featurecfg.Defaults(ConfigKey)
	v, err := ValidateConfig(d)
	if err != nil || len(v) != len(d) {
		t.Fatalf("%v（%d／%d 個欄位）", err, len(v), len(d))
	}
	d["loss_min"], d["loss_max"] = 70, 60
	if _, err := ValidateConfig(d); err == nil {
		t.Fatal("最少不能大於最多")
	}
}
