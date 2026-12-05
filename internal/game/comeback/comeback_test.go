package comeback

import (
	"testing"
	"time"

	"farmgm/internal/game/featurecfg"
)

func TestDefaults(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	c := Current()
	if !c.Enabled || c.MinLevel != 5 || c.MinFarmDays != 21 || c.MinCheckins != 10 || c.CooldownDays != 45 || len(c.Tiers) != 3 || len(c.Track) != 7 {
		t.Fatalf("預設值不對：%+v", *c)
	}
	day := 24 * time.Hour
	for _, tc := range []struct {
		away time.Duration
		tier int
		ok   bool
	}{{6*day + 23*time.Hour, -1, false}, {7 * day, 0, true}, {13 * day, 0, true}, {14 * day, 1, true}, {29 * day, 1, true}, {30 * day, 2, true}, {400 * day, 2, true}} {
		if tier, ok := c.TierFor(tc.away); tier != tc.tier || ok != tc.ok {
			t.Errorf("離開 %v：得到第 %d 級 %v，應該是第 %d 級 %v", tc.away, tier, ok, tc.tier, tc.ok)
		}
	}
	// 金幣隨農場等級增加：Lv.10 → 4,000／8,000／13,000；Lv.29 → 5,900／11,800／18,700
	for i, want := range [][2]int{{4_000, 5_900}, {8_000, 11_800}, {13_000, 18_700}} {
		if g10, g29 := c.Tiers[i].GoldFor(10), c.Tiers[i].GoldFor(29); g10 != want[0] || g29 != want[1] {
			t.Errorf("第 %d 級：Lv.10 %d、Lv.29 %d", i+1, g10, g29)
		}
	}
	if !c.Tiers[2].Badge || c.Tiers[0].Badge || c.Tiers[0].BoostHours != 72 || c.Tiers[2].SachetHours != 12 {
		t.Fatal("老朋友禮包才送名牌；效果時數")
	}
	total := 0
	for _, r := range c.Track {
		total += r.Gold
	}
	if total != 6_000 || c.Track[6].RareSeeds != 1 || c.Track[5].Fragments != 1 {
		t.Fatalf("回歸 7 日禮合計 6,000 金：%d", total)
	}
}

func TestTrackAndCooldown(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	c := Current()
	tz := time.FixedZone("Asia/Taipei", 8*3600)
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, tz)
	today := DayNumber(now, tz)
	if today != 20261204 {
		t.Fatal(today)
	}
	if !c.CooldownOver(State{}, now) {
		t.Fatal("沒領過禮包可以領")
	}
	s := c.Start(now, today)
	if _, ok := c.NextTrack(s, now, today); ok {
		t.Fatal("回來當天不能領 7 日禮")
	}
	tomorrow := now.Add(24 * time.Hour)
	idx, ok := c.NextTrack(s, tomorrow, DayNumber(tomorrow, tz))
	if !ok || idx != 0 {
		t.Fatal("隔天領第 1 格")
	}
	s.Claimed, s.Day = 1, DayNumber(tomorrow, tz)
	if _, ok := c.NextTrack(s, tomorrow.Add(time.Hour), DayNumber(tomorrow, tz)); ok {
		t.Fatal("同一天只能領一格")
	}
	// 中間斷掉不會重來：隔 3 天再來領第 2 格
	later := tomorrow.Add(3 * 24 * time.Hour)
	if idx, ok := c.NextTrack(s, later, DayNumber(later, tz)); !ok || idx != 1 {
		t.Fatal("斷掉後接著領第 2 格")
	}
	// 期限到了就不能領
	if _, ok := c.NextTrack(s, now.Add(14*24*time.Hour), DayNumber(now.Add(14*24*time.Hour), tz)); ok {
		t.Fatal("超過 14 天不能領")
	}
	s.Claimed = 7
	if _, ok := c.NextTrack(s, later, 0); ok {
		t.Fatal("領完 7 格")
	}
	if c.CooldownOver(s, now.Add(44*24*time.Hour)) || !c.CooldownOver(s, now.Add(45*24*time.Hour)) {
		t.Fatal("45 天才能再領")
	}
	// 狀態寫回 records 不影響其他 key
	rec := s.Apply(map[string]int{"harvest_quantity": 12})
	if rec["harvest_quantity"] != 12 || ParseState(rec) != s {
		t.Fatal("records 來回")
	}
}

func TestConfigValidation(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	raw, _ := featurecfg.DeepCopy(defaults())
	v, err := featurecfg.Validate(ConfigKey, raw)
	if err != nil {
		t.Fatal("預設值要通過驗證：", err)
	}
	featurecfg.SetCurrent(ConfigKey, v)
	if c := Current(); len(c.Tiers) != 3 || c.Tiers[1].Items["fertilizer"] != 20 {
		t.Fatal("來回後內容不變")
	}
	// 舊快照少了 key 時用預設值
	featurecfg.SetCurrent(ConfigKey, featurecfg.Value{"min_level": 3})
	if c := Current(); c.MinLevel != 3 || len(c.Tiers) != 3 {
		t.Fatalf("缺少的 key 要用預設值：%+v", *c)
	}
	for name, bad := range map[string]func(featurecfg.Value){
		"沒有禮包":   func(v featurecfg.Value) { v["tiers"] = []any{} },
		"天數相同":   func(v featurecfg.Value) { v["tiers"] = []any{map[string]any{"days": 7}, map[string]any{"days": 7}} },
		"沒有的道具":  func(v featurecfg.Value) { v["track"] = []any{map[string]any{"items": map[string]any{"nope": 1}}} },
		"格數超過期限": func(v featurecfg.Value) { v["track_window_days"] = 7 },
		"負的金幣":   func(v featurecfg.Value) { v["track"] = []any{map[string]any{"gold": -1}} },
	} {
		raw, _ := featurecfg.DeepCopy(defaults())
		bad(raw)
		if _, err := featurecfg.Validate(ConfigKey, raw); err == nil {
			t.Errorf("%s：應該拒絕", name)
		}
	}
}
