package grouporder

import (
	"slices"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/game/questboard"
)

func seq(values ...float64) func() float64 {
	i := 0
	return func() float64 {
		v := values[i%len(values)]
		i++
		return v
	}
}

func TestGenerate(t *testing.T) {
	eligible := map[string]int{"wheat": 10, "carrot": 25, "tomato": 40, "corn": 0}
	client, lines, ok := Generate(eligible, 5, seq(0, 0, 0, 0))
	if !ok || client != "chief" || len(lines) != Lines {
		t.Fatal(client, lines)
	}
	seen := map[string]bool{}
	for _, l := range lines {
		if seen[l.Code] || l.Code == "corn" {
			t.Fatal("不重複、不要售價 0 的", lines)
		}
		seen[l.Code] = true
		want := min(MaxQty, max(MinQty, (ValuePerMember*5/Lines+eligible[l.Code]-1)/eligible[l.Code]))
		if l.Qty != want || l.Delivered != 0 {
			t.Fatal(l, want)
		}
	}
	// 人數有上下限；物品不夠 3 種時就少幾種
	_, few, _ := Generate(map[string]int{"wheat": 10}, 1, seq(0.5))
	if len(few) != 1 || few[0].Qty != ValuePerMember*MinMembers/10 {
		t.Fatal(few)
	}
	if _, _, ok := Generate(map[string]int{}, 5, seq(0)); ok {
		t.Fatal("沒有物品")
	}
	// 相同亂數得到相同結果
	_, a, _ := Generate(eligible, 20, seq(0.3, 0.7, 0.1, 0.9))
	_, b, _ := Generate(eligible, 20, seq(0.3, 0.7, 0.1, 0.9))
	for i := range a {
		if a[i] != b[i] || a[i].Qty != min(MaxQty, max(MinQty, (ValuePerMember*MaxMembers/Lines+eligible[a[i].Code]-1)/eligible[a[i].Code])) {
			t.Fatal(a, b)
		}
	}
}

// 交齊後的增益：每張 BuffCount 種、不重複、依難度排序、同一張固定；三種都會出現。數值和委託板相同，活動 ID 不同（可以疊加）。
func TestBuffTiers(t *testing.T) {
	seen := map[string]int{}
	for id := range int64(300) {
		got := BuffTiers(id)
		if len(got) != BuffCount || !slices.Equal(got, BuffTiers(id)) {
			t.Fatal(id, got)
		}
		last := -1
		for _, tier := range got {
			i := slices.Index(questboard.Tiers, tier)
			if i <= last {
				t.Fatal(id, got)
			}
			last = i
			seen[tier]++
		}
	}
	ids := map[int64]bool{}
	for _, tier := range questboard.Tiers {
		if seen[tier] < 150 { // 平均 200 次
			t.Fatal(seen)
		}
		a, b := questboard.Buffs[tier].Event(tier), BuffEvent(tier)
		if a.SellPricePct != b.SellPricePct || a.GrowReductionPct != b.GrowReductionPct || a.MutationBonusBP != b.MutationBonusBP || a.Name == b.Name {
			t.Fatal(a, b)
		}
		if i18n.Texts(i18n.English)[b.Name] == "" {
			t.Fatal("沒有英文", b.Name)
		}
		ids[a.ID], ids[b.ID] = true, true
	}
	if len(ids) != 2*len(questboard.Tiers) || ids[-1] || ids[-10] {
		t.Fatal(ids)
	}
}

func TestPayBonusDone(t *testing.T) {
	if Pay(10, 700) != 84 || Value(10, 240) != 24 {
		t.Fatal(Pay(10, 700))
	}
	if Bonus(0) != 0 || Bonus(100) != 50 || Bonus(FlatMinValue) != FlatMinValue/2+FlatBonus {
		t.Fatal(Bonus(100), Bonus(FlatMinValue))
	}
	lines := []Line{{Code: "wheat", Qty: 10, Delivered: 10}, {Code: "carrot", Qty: 5, Delivered: 3}} // 之前交的沒有記價值
	if Done(lines) || Find(lines, "carrot") != 1 || lines[1].Left() != 200 {
		t.Fatal(lines[1].Left())
	}
	lines[1].Add(1, 120) // 一個優良
	if lines[1].Left() != 80 || lines[1].Delivered != 4 {
		t.Fatal(lines[1])
	}
	lines[1].Add(1, 200) // 一個傳說：超過也算交齊
	if !Done(lines) || Done(nil) {
		t.Fatal()
	}
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	if !Claimable(now, now.AddDate(0, 0, ClaimDays-1)) || Claimable(now, now.AddDate(0, 0, ClaimDays)) {
		t.Fatal()
	}
}
