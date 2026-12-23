package autofish

import (
	"math/rand"
	"testing"

	"farmgm/internal/game/featurecfg"
)

// 一天完成 4 張 NPC 訂單，大約 7 天收齊全部組件的零件（2026-12-23 使用者要求）。
func TestOrderPartsAboutSevenDays(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	rng := rand.New(rand.NewSource(7))
	const runs = 2_000
	orders := 0
	for range runs {
		have := map[string]int{}
		for lacking := true; lacking; {
			orders++
			code, n := OrderParts(nil, have, rng.Float64)
			have[code] += n
			lacking = false
			need := map[string]int{}
			for _, m := range ModuleOrder {
				_, parts := ModuleCost(m)
				for p, q := range parts {
					need[p] += q
				}
			}
			for p, q := range need {
				if have[p] > q {
					t.Fatalf("%s 給超過需要的：%d／%d", p, have[p], q)
				}
				lacking = lacking || have[p] < q
			}
		}
	}
	days := float64(orders) / runs / 4
	t.Logf("平均 %.1f 張訂單，一天 4 張約 %.1f 天", days*4, days)
	if days < 6 || days > 8.5 {
		t.Fatalf("%.1f 天", days)
	}
	if code, n := OrderParts(ModuleOrder, nil, func() float64 { return 0 }); code != "" || n != 0 {
		t.Fatal("組件都裝好了就不再給", code, n)
	}
}
