package boat

import (
	"math/rand"
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/fishing"
)

func questRng(seed int64) func() float64 { return rand.New(rand.NewSource(seed)).Float64 }

var questFishes = []QuestFish{
	{Code: "creek_a", Spot: fishing.SpotCreek, Rarity: "common", Temper: "school", Layer: "top"},
	{Code: "creek_b", Spot: fishing.SpotCreek, Rarity: "rare", Temper: "burrow", Layer: "bottom"},
	{Code: "creek_lim", Spot: fishing.SpotCreek, Rarity: "common", Temper: "jump", Layer: "mid", Limited: true},
	{Code: "coast_a", Spot: fishing.SpotCoast, Rarity: "common", Temper: "dash", Layer: "mid", Tide: fishing.TideRising},
	{Code: "coast_b", Spot: fishing.SpotCoast, Rarity: "common", Temper: "burrow", Layer: "bottom"},
	{Code: "sea_a", Spot: fishing.SpotOffshore, Rarity: "common", Temper: "dash", Layer: "top"},
	{Code: "abyss_a", Spot: fishing.SpotAbyss, Rarity: "common", Temper: "heavy", Layer: "bottom"},
}

func TestQuestsDailyAndDistinct(t *testing.T) {
	now := time.Date(2026, 12, 21, 23, 0, 0, 0, clock.TaipeiTZ)
	for seed := range int64(200) {
		for _, maxSpot := range []int{fishing.SpotCreek, fishing.SpotCoast, fishing.SpotOffshore, fishing.SpotAbyss} {
			var s QuestState
			if !s.Ensure(now, maxSpot, questFishes, questRng(seed)) || len(s.Quests) != QuestsPerDay {
				t.Fatalf("seed %d spot %d: %+v", seed, maxSpot, s)
			}
			kinds := map[string]bool{}
			for _, q := range s.Quests {
				if kinds[q.Kind] {
					t.Fatalf("重複的類型 %+v", s.Quests)
				}
				kinds[q.Kind] = true
				if q.Fish == "creek_lim" || q.Spot > maxSpot || q.Need <= 0 {
					t.Fatalf("%+v", q)
				}
				if maxSpot > fishing.SpotCreek && q.Spot == fishing.SpotCreek { // 有漁船就不出小溪的題目（2026-12-24）
					t.Fatalf("最遠 %d 還出小溪：%+v", maxSpot, q)
				}
				if maxSpot == fishing.SpotCreek && (q.Kind == QTide || q.Kind == QStars) {
					t.Fatalf("小溪不出潮汐、品相：%+v", q)
				}
				band := Current().Quests.GoldCreek
				if IsSea(maxSpot) {
					band = Current().Quests.GoldSea
				} else if maxSpot == fishing.SpotCoast {
					band = Current().Quests.GoldCoast
				}
				if q.Gold < band[0]/100*100 || q.Gold > band[1] {
					t.Fatalf("獎勵 %d 不在 %v", q.Gold, band)
				}
				switch q.Item {
				case "", QuestBottle:
				case exploration.FishPlank:
					if maxSpot != fishing.SpotCoast {
						t.Fatal(q)
					}
				case exploration.FishCore:
					if maxSpot != fishing.SpotAbyss {
						t.Fatal(q)
					}
				default:
					if !IsSea(maxSpot) {
						t.Fatal(q)
					}
				}
			}
			if s.Ensure(now, maxSpot, questFishes, questRng(seed)) { // 同一天不會重出
				t.Fatal("same day")
			}
		}
	}
}

func TestQuestRecordAndRollover(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, clock.TaipeiTZ)
	s := QuestState{Day: QuestDay(now), NextID: 4, Quests: []Quest{
		{ID: 1, Kind: QFish, Fish: "coast_a", Need: 2},
		{ID: 2, Kind: QTide, Fish: "coast_a", Tide: fishing.TideRising, Need: 1},
		{ID: 3, Kind: QGiant, Need: 1, Expires: QuestDay(now.AddDate(0, 0, 2))},
		{ID: 4, Kind: QDeliver, Fish: "coast_a", Need: 3},
	}}
	c := QuestCatch{Fish: "coast_b", Spot: fishing.SpotCoast, Tide: fishing.TideRising}
	if hits := s.Record(c, now); len(hits) != 0 { // 不是指定的魚
		t.Fatal(hits)
	}
	c.Fish = "coast_a"
	if hits := s.Record(c, now); len(hits) != 2 || s.Quests[0].Have != 1 || !s.Quests[1].Done() || s.Quests[3].Have != 0 {
		t.Fatalf("%+v", s.Quests)
	}
	s.Record(c, now)
	if !s.Quests[0].Done() || s.Quests[1].Have != 1 { // 完成後不再增加
		t.Fatalf("%+v", s.Quests)
	}
	// 隔天：巨物委託留下，其他換新的
	tomorrow := now.AddDate(0, 0, 1)
	if !s.Ensure(tomorrow, fishing.SpotCoast, questFishes, questRng(1)) || len(s.Quests) != 3 || s.Quests[0].ID != 3 {
		t.Fatalf("%+v", s.Quests)
	}
	if hits := s.Record(QuestCatch{Fish: "x", Giant: true}, tomorrow); len(hits) != 1 || !s.Quests[0].Done() {
		t.Fatal(hits)
	}
	// 巨物委託過期就不留
	s.Quests[0].Have = 0
	if s.Ensure(now.AddDate(0, 0, 3), fishing.SpotCoast, questFishes, questRng(2)); s.Quests[0].Kind == QGiant && s.Quests[0].ID == 3 {
		t.Fatal("expired giant kept")
	}
}

// 指定魚的委託不看重量（2026-12-26 使用者要求）：之前出的題目存了 min_g，讀進來就不算，寫回去也不再留。
func TestFishQuestIgnoresOldWeight(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, clock.TaipeiTZ)
	s := ParseQuests(map[string]any{"day": QuestDay(now), "next_id": 1, "quests": []any{
		map[string]any{"id": 1, "kind": QFish, "spot": 2, "fish": "coast_a", "min_g": 999_999, "need": 1, "have": 0, "gold": 3000}}})
	if hits := s.Record(QuestCatch{Fish: "coast_a", Spot: fishing.SpotCoast}, now); len(hits) != 1 || !s.Quests[0].Done() {
		t.Fatalf("%+v", s.Quests)
	}
	if _, ok := s.Encode()["quests"].([]any)[0].(map[string]any)["min_g"]; ok {
		t.Fatal("不該再存重量")
	}
}

func TestQuestReroll(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, clock.TaipeiTZ)
	var s QuestState
	rng := questRng(7)
	s.Ensure(now, fishing.SpotCoast, questFishes, rng)
	id, kind := s.Quests[0].ID, s.Quests[0].Kind
	for i, want := range Current().Quests.RerollCost {
		target := s.Quests[0].ID
		cost, err := s.Reroll(target, now, fishing.SpotCoast, questFishes, rng)
		if err != nil || cost != want {
			t.Fatal(i, cost, err)
		}
	}
	if cost, _ := s.Reroll(s.Quests[0].ID, now, fishing.SpotCoast, questFishes, rng); cost != Current().Quests.RerollCost[len(Current().Quests.RerollCost)-1] {
		t.Fatal(cost)
	}
	if s.Quests[0].ID == id && s.Quests[0].Kind == kind {
		t.Fatal("not replaced")
	}
	s.Quests[1].Claimed = true
	if _, err := s.Reroll(s.Quests[1].ID, now, fishing.SpotCoast, questFishes, rng); err == nil {
		t.Fatal("claimed")
	}
	if _, err := s.Reroll(999, now, fishing.SpotCoast, questFishes, rng); err == nil {
		t.Fatal("missing")
	}
	if MaxQuestSpot(0) != fishing.SpotCreek || MaxQuestSpot(1) != fishing.SpotCoast || MaxQuestSpot(LevelOffshore) != fishing.SpotOffshore ||
		MaxQuestSpot(MaxLevel) != fishing.SpotAbyss {
		t.Fatal("max spot")
	}
}

func TestTutorials(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, clock.TaipeiTZ)
	var s QuestState
	if !s.EnsureTutorials(0, 0) || len(s.Tutorial) != 1 || s.EnsureTutorials(5, 0) {
		t.Fatalf("%+v", s.Tutorial)
	}
	s.EnsureTutorials(NoviceCatches, MaxLevel)
	if len(s.Tutorial) != 5 {
		t.Fatalf("%+v", s.Tutorial)
	}
	kinds := func() map[string]int {
		m := map[string]int{}
		for _, q := range s.Tutorial {
			m[q.Kind] = q.Have
		}
		return m
	}
	s.Record(QuestCatch{Spot: fishing.SpotCoast, Tide: fishing.TideFalling, Method: fishing.MethodBottom, Layer: "mid"}, now)
	s.Record(QuestCatch{Spot: fishing.SpotCoast, Tide: fishing.TideRising, Method: fishing.MethodBottom, Layer: "bottom",
		Finish: fishing.FinishNet}, now)
	if !s.RecordTrip() || s.RecordTrip() {
		t.Fatal("trip once")
	}
	if k := kinds(); k[TCatch] != 2 || k[TNet] != 1 || k[TBottom] != 1 || k[TTide] != 1 || k[TTrip] != 1 {
		t.Fatal(k)
	}
	if _, err := s.Reroll(s.Tutorial[0].ID, now, fishing.SpotCoast, questFishes, questRng(1)); err == nil {
		t.Fatal("教學委託不能換")
	}
	if NoviceTemper("jump", 0) != "school" || NoviceTemper("burrow", 0) != "burrow" || NoviceTemper("jump", NoviceCatches) != "jump" {
		t.Fatal("temper")
	}
}
