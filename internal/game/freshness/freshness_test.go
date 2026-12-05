package freshness

import (
	"testing"
	"time"

	"farmgm/internal/game/featurecfg"
)

func TestFreshnessDefaults(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	c := Current()
	ready := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	hour := 3600
	switch {
	case !c.Enabled || c.WindowMinutes != 60 || c.UpgradePct != 20 || c.MinGrowMinutes != 30:
		t.Fatalf("預設值不對：%+v", *c)
	case c.Fresh(hour, ready, ready.Add(-time.Second)):
		t.Fatal("還沒成熟不算新鮮")
	case !c.Fresh(hour, ready, ready) || !c.Fresh(hour, ready, ready.Add(59*time.Minute)):
		t.Fatal("成熟後 60 分鐘內算新鮮")
	case c.Fresh(hour, ready, ready.Add(time.Hour)):
		t.Fatal("剛好 60 分鐘就不算")
	case c.Fresh(29*60, ready, ready):
		t.Fatal("生長時間不到 30 分鐘的作物不算")
	case !c.Fresh(30*60, ready, ready):
		t.Fatal("剛好 30 分鐘的作物算")
	case c.Left(hour, ready, ready.Add(18*time.Minute)) != 42*time.Minute || c.Left(hour, ready, ready.Add(2*time.Hour)) != 0:
		t.Fatal("剩餘時間")
	}
}

func TestFreshnessConfig(t *testing.T) {
	featurecfg.Reset()
	defer featurecfg.Reset()
	raw, _ := featurecfg.DeepCopy(defaults())
	raw["enabled"], raw["window_minutes"], raw["upgrade_pct"], raw["min_grow_minutes"] = 0, 30, 50, 0
	v, err := featurecfg.Validate(ConfigKey, raw)
	if err != nil {
		t.Fatal(err)
	}
	featurecfg.SetCurrent(ConfigKey, v)
	ready := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	if c := Current(); c.UpgradePct != 50 || c.Fresh(60, ready, ready) {
		t.Fatal("關閉時沒有新鮮加成")
	}
	// 舊快照少了 key 時用預設值
	featurecfg.SetCurrent(ConfigKey, featurecfg.Value{"window_minutes": 15})
	if c := Current(); !c.Enabled || c.WindowMinutes != 15 || c.UpgradePct != 20 {
		t.Fatalf("缺少的 key 要用預設值：%+v", *c)
	}
	for _, bad := range []func(featurecfg.Value){
		func(v featurecfg.Value) { v["window_minutes"] = 0 },
		func(v featurecfg.Value) { v["upgrade_pct"] = 101 },
		func(v featurecfg.Value) { v["enabled"] = 2 },
	} {
		raw, _ := featurecfg.DeepCopy(defaults())
		bad(raw)
		if _, err := featurecfg.Validate(ConfigKey, raw); err == nil {
			t.Errorf("應該拒絕：%v", raw)
		}
	}
}
