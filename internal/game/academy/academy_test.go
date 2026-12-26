package academy

import (
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/featurecfg"
)

func TestPriceAndTime(t *testing.T) {
	c := Current()
	if got := c.Price(1); got != 1_250 {
		t.Fatalf("Lv.1 = %d", got)
	}
	total := 0
	for lv := 1; lv <= MaxLevel; lv++ {
		if lv > 1 && c.Price(lv) <= c.Price(lv-1) {
			t.Fatalf("Lv.%d 沒有比較貴", lv)
		}
		total += c.Price(lv)
	}
	// 使用者確認的總額：一條約 2,903 萬、四條約 1.16 億
	if c.Price(30) < 7_500_000 || c.Price(30) > 7_550_000 || total*4 < 116_000_000 || total*4 > 116_200_000 {
		t.Fatalf("Lv.30 = %d，四條合計 %d", c.Price(30), total*4)
	}
	if c.Duration(1) != time.Hour || c.Duration(24) != 24*time.Hour || c.Duration(30) != 24*time.Hour {
		t.Fatal("研究時間不對")
	}
}

func TestMaterialsOnlyAtNodes(t *testing.T) {
	c := Current()
	for _, b := range BranchOrder {
		for lv := 1; lv <= MaxLevel; lv++ {
			if got, want := len(c.Needs(b, lv)) > 0, lv%NodeStep == 0; got != want {
				t.Fatalf("%s Lv.%d 素材 = %v", b, lv, c.Needs(b, lv))
			}
		}
		if len(c.Needs(b, 35)) == 0 { // 傳承星之後的等級比照 Lv.30
			t.Fatalf("%s Lv.35 沒有素材", b)
		}
		if got := FormatMaterials(c.Materials[b]); got != defaultMaterials[b] {
			t.Fatalf("%s 來回轉換不同：%s", b, got)
		}
	}
	if lv, m := c.NextNeeds(Plant, 5); lv != 10 || m[0].Code != "wood" || m[0].Qty != 10 {
		t.Fatalf("NextNeeds = %d %v", lv, m)
	}
}

func TestParseMaterialsErrors(t *testing.T) {
	for _, s := range []string{"7:木材5", "5:黃金5", "5:木材", "5:木材0", "5:木材5、木材3", "5:木材5；5:石塊1", "木材5", "5:假幣5", "5:木材-5"} {
		if _, err := ParseMaterials(s); err == nil {
			t.Errorf("%q 應該要被擋下", s)
		}
	}
	if m, err := ParseMaterials(" 5：wood 5， herb×3 ; "); err != nil || len(m[5]) != 2 || m[5][1].Qty != 3 {
		t.Fatalf("半形／代碼格式：%v %v", m, err)
	}
	if m, err := ParseMaterials(""); err != nil || len(m) != 0 {
		t.Fatal("清空 = 都不用素材")
	}
}

func TestPerksUnlockByLevel(t *testing.T) {
	c := Current()
	p := c.Perks(Levels{})
	if p.BarnSlots != 4 || p.QueueMax != 10 || p.Lines != 1 || p.HarvestPct != 0 || p.FishBP != nil || p.Feast || p.Tide {
		t.Fatalf("沒有學院：%+v", p)
	}
	p = c.Perks(Levels{Plant: 24, Ranch: 29, Craft: 19, Fish: 29})
	if p.HarvestPct != 24 || p.SellPct != 0 || p.FindPct != 5 || p.OrderPct != 20 || p.BarnSlots != 4 || p.QueueMax != 10 || p.TwinPct != 5 || p.FishBP["rare"] != 580 {
		t.Fatalf("%+v", p)
	}
	p = c.Perks(Levels{Plant: 30, Ranch: 30, Craft: 30, Fish: 30})
	if p.Breed != (Breeder{}) {
		t.Fatalf("沒研究植物育種家：%+v", p.Breed)
	}
	if !p.Feast || !p.Tide || p.BarnSlots != 8 || p.Lines != 2 || p.QueueMax != 13 {
		t.Fatalf("大師技能：%+v", p)
	}
	// 農學博士：機率特效加倍；每級效果、品質突變、時間類不加倍
	if p.FindPct != 10 || p.SellPct != 5 || p.OrderPct != 20 || p.ManurePct != 20 || p.TreatPct != 20 || p.RefundPct != 20 || p.BaitPct != 20 ||
		p.FragmentBP != 200 || p.TwinPct != 10 || p.HarvestPct != 30 || p.QualityBP != 100 || p.FullRolls != 1 || p.CyclePct != 10 {
		t.Fatalf("農學博士：%+v", p)
	}
	if p.FeedCost(15) != 14 || p.CycleSeconds(86_400) != 77_760 {
		t.Fatalf("餵食 %d、週期 %d", p.FeedCost(15), p.CycleSeconds(86_400))
	}
	if (Perks{}).FeedCost(15) != 15 || (Perks{}).CycleSeconds(100) != 100 {
		t.Fatal("沒有加成時不能改變")
	}
}

// 田間拾寶的比重、產地信譽的報酬（2026-12-25）。
func TestFindAndOrderReward(t *testing.T) {
	total, count := 0, map[string]int{}
	for _, f := range Finds {
		total += f.Weight
	}
	for i := range 1_000 {
		count[Find((float64(i)+0.5)/1_000)]++
	}
	if total != 100 || count["resin"] != 450 || count["herb"] != 450 || count["crystal"] != 100 {
		t.Fatal(total, count)
	}
	if (Perks{}).OrderReward(1_234) != 1_234 || (Perks{OrderPct: 20}).OrderReward(1_234) != 1_480 {
		t.Fatal("沒有加成時不變；+20% 無條件捨去")
	}
}

// TestBreederPerks 植物育種家（2026-12-18）：每級收成取回 +0.5%，每 5 級一個種子實驗室特效；農學博士不加倍，也不需要它。
func TestBreederPerks(t *testing.T) {
	c := Current()
	b := c.Perks(Levels{Breed: 4}).Breed
	if b != (Breeder{InheritBP: 200}) {
		t.Fatalf("Lv.4 只有每級效果：%+v", b)
	}
	b = c.Perks(Levels{Breed: 24}).Breed
	if b != (Breeder{InheritBP: 1200, TimePct: 30, FeePct: 30, CrossBP: 1000, CloneBP: 1500}) {
		t.Fatalf("Lv.24：%+v", b)
	}
	if got := c.Perks(Levels{Breed: 30}).Breed; got.MutateBP != 1500 || got.Slots != 1 || got.InheritBP != 1500 {
		t.Fatalf("Lv.30：%+v", got)
	}
	if c.Perks(Levels{Plant: 30, Ranch: 30, Craft: 30, Fish: 30, Breed: 30}).Breed != c.Perks(Levels{Breed: 30}).Breed {
		t.Fatal("農學博士不加倍植物育種家")
	}
	if (Levels{Breed: 30}).Doctor() {
		t.Fatal("農學博士只看原本四條路線")
	}
	b = c.Perks(Levels{Breed: 30}).Breed
	if b.Inherit(1000) != 2500 || b.Cross(9500) != 10_000 || b.Mutate(9000) != 10_000 || b.Mutate(0) != 1500 {
		t.Fatalf("機率：取回 %d、雜交 %d、突變 %d", b.Inherit(1000), b.Cross(9500), b.Mutate(9000))
	}
	if two, three := b.Clone(3000, 1000); two != 4500 || three != 2500 {
		t.Fatalf("育苗 2 顆 %d、3 顆 %d", two, three)
	}
	if b.Fee(342) != 240 || b.Fee(10) != 7 || b.Fee(0) != 0 {
		t.Fatalf("育苗費 %d、%d", b.Fee(342), b.Fee(10))
	}
	if b.Time(3*time.Minute) != 126*time.Second || b.Time(45*time.Minute) != 1890*time.Second || b.Time(time.Hour) != 42*time.Minute {
		t.Fatalf("時間 %v、%v", b.Time(3*time.Minute), b.Time(45*time.Minute))
	}
	if (Breeder{TimePct: 80}).Time(time.Minute) != time.Minute || (Breeder{TimePct: 80}).Time(30*time.Second) != 30*time.Second {
		t.Fatal("時間最少 1 分鐘（原本不到 1 分鐘的不變）")
	}
	if (Breeder{}).Fee(342) != 342 || (Breeder{}).Time(time.Hour) != time.Hour || (Breeder{}).Inherit(1000) != 1000 {
		t.Fatal("沒有加成時不能改變")
	}
	if len(c.Needs(Breed, 30)) == 0 || len(c.Needs(Breed, 5)) == 0 {
		t.Fatal("植物育種家每 5 級要素材")
	}
}

func TestNodesMatchLevels(t *testing.T) {
	c := Current()
	for _, b := range BranchOrder {
		n := c.Nodes(b)
		want := 6
		if b == Fish { // Lv.30 有兩個：大漁汛、真正的釣魚大師（2026-12-26）
			want = 7
		}
		if len(n) != want || len(c.NodesAt(b, MaxLevel)) != want-5 {
			t.Fatalf("%s 有 %d 個節點", b, len(n))
		}
		for i, x := range n {
			if x.Level != min(i+1, 6)*NodeStep || x.Name == "" || x.Desc == "" {
				t.Fatalf("%s 第 %d 個節點：%+v", b, i, x)
			}
		}
	}
}

func TestHit(t *testing.T) {
	if Hit(0, 0) || !Hit(10, 0.0999) || Hit(10, 0.1) || !Hit(100, 0.9999) {
		t.Fatal("機率判斷不對")
	}
}

func TestStateCooldowns(t *testing.T) {
	c := Current()
	at := time.Date(2026, 12, 11, 23, 50, 0, 0, clock.TaipeiTZ)
	s := Parse(State{FeastAt: &at, TideAt: &at, GlassDay: Day(at), GlassN: 1}.Encode())
	if got := c.FeastReadyAt(s); !got.Equal(at.AddDate(0, 0, 7)) {
		t.Fatalf("豐收祭 %v", got)
	}
	if got := c.TideReadyAt(s); !got.Equal(time.Date(2026, 12, 12, 0, 0, 0, 0, clock.TaipeiTZ)) {
		t.Fatalf("大漁汛每天 00:00 重置：%v", got)
	}
	if !c.TideOn(s, at) || !c.TideOn(s, at.Add(29*time.Minute)) || c.TideOn(s, at.Add(30*time.Minute)) || c.TideOn(s, at.Add(-time.Second)) {
		t.Fatal("大漁汛期間判斷不對")
	}
	if s.GlassLeft(1, at) != 0 || s.GlassLeft(1, at.Add(time.Hour)) != 1 {
		t.Fatal("沙漏每天重置")
	}
	empty := Parse(nil)
	if !c.FeastReadyAt(empty).IsZero() || c.TideOn(empty, at) || empty.GlassLeft(1, at) != 1 {
		t.Fatal("沒有狀態")
	}
}

func TestValidateConfig(t *testing.T) {
	d := featurecfg.Defaults(ConfigKey)
	v, err := ValidateConfig(d)
	if err != nil {
		t.Fatal(err)
	}
	for k := range d {
		if _, ok := v[k]; !ok {
			t.Errorf("少了 %s", k)
		}
	}
	d["growth_pct"], d["base_price"] = 200, 10_000
	if _, err := ValidateConfig(d); err == nil {
		t.Fatal("Lv.30 超過上限時要擋下")
	}
	d = featurecfg.Defaults(ConfigKey)
	d["barn_slots"] = 9 // 27 隻會超過下拉選單 25 項
	if _, err := ValidateConfig(d); err == nil {
		t.Fatal("畜舍最多 8 隻")
	}
}
