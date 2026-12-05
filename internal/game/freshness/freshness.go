// Package freshness 新鮮收成（Go 版新增，2026-12-04）：作物成熟後 WindowMinutes 分鐘內「手動」收成，
// 有 UpgradePct% 機率品質提升一級（和刺蝟分開擲骰）；生長時間少於 MinGrowMinutes 的作物不算，自動收割機與偷菜不算。
// 數值可在管理網站「新鮮收成」調整（featurecfg key = ConfigKey）。設計見專案根目錄的 上線動機五項_流程圖.md。
package freshness

import (
	"sync"
	"time"

	"farmgm/internal/game/featurecfg"
)

const ConfigKey = "freshness"

// Config 目前生效的設定。
type Config struct {
	Enabled        bool
	WindowMinutes  int // 成熟後幾分鐘內算新鮮
	UpgradePct     int // 新鮮收成時品質提升一級的機率（%）
	MinGrowMinutes int // 作物基本生長時間至少幾分鐘才有新鮮加成
}

func defaults() featurecfg.Value {
	return featurecfg.Value{"enabled": 1, "window_minutes": 60, "upgrade_pct": 20, "min_grow_minutes": 30}
}

func parse(raw featurecfg.Value) (*Config, error) {
	c := &Config{}
	enabled := 0
	for _, f := range []struct {
		key, label string
		low, high  int
		ptr        *int
	}{
		{"enabled", "是否開放", 0, 1, &enabled},
		{"window_minutes", "新鮮期（分鐘）", 1, 1_440, &c.WindowMinutes},
		{"upgrade_pct", "品質提升機率（%）", 0, 100, &c.UpgradePct},
		{"min_grow_minutes", "最短生長時間（分鐘）", 0, 10_080, &c.MinGrowMinutes},
	} {
		v, ok := raw[f.key]
		if !ok { // 之後新增的 key：舊快照沒有時用預設值
			v = defaults()[f.key]
		}
		n, err := featurecfg.IntValue(v, f.label, f.low, f.high)
		if err != nil {
			return nil, err
		}
		*f.ptr = n
	}
	c.Enabled = enabled == 1
	return c, nil
}

func b01(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ValidateConfig 驗證並正規化設定。
func ValidateConfig(raw featurecfg.Value) (featurecfg.Value, error) {
	c, err := parse(raw)
	if err != nil {
		return nil, err
	}
	return featurecfg.Value{"enabled": b01(c.Enabled), "window_minutes": c.WindowMinutes, "upgrade_pct": c.UpgradePct,
		"min_grow_minutes": c.MinGrowMinutes}, nil
}

var (
	cfgMu      sync.Mutex
	cfgVersion = -1
	cfgCache   *Config
)

// Current 目前生效的設定。
func Current() *Config {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if v := featurecfg.Version(); cfgCache == nil || cfgVersion != v {
		c, err := parse(featurecfg.Get(ConfigKey))
		if err != nil {
			c, _ = parse(defaults())
		}
		cfgCache, cfgVersion = c, v
	}
	return cfgCache
}

// TestOff 測試用：true 時一律沒有新鮮加成（svctest.Prepare 打開，避免既有收成測試的品質隨機改變；新鮮收成的測試自己關掉）。
var TestOff bool

// Eligible 這種作物（基本生長秒數）有沒有新鮮加成。
func (c *Config) Eligible(growSeconds int) bool {
	return c.Enabled && !TestOff && growSeconds >= c.MinGrowMinutes*60
}

// Fresh 成熟時間 readyAt 的作物在 now 收成算不算新鮮（readyAt 之前還沒成熟，不算）。
func (c *Config) Fresh(growSeconds int, readyAt, now time.Time) bool {
	return c.Eligible(growSeconds) && !now.Before(readyAt) && now.Before(readyAt.Add(time.Duration(c.WindowMinutes)*time.Minute))
}

// Left 新鮮期還剩多久（不新鮮時回傳 0）。
func (c *Config) Left(growSeconds int, readyAt, now time.Time) time.Duration {
	if !c.Fresh(growSeconds, readyAt, now) {
		return 0
	}
	return readyAt.Add(time.Duration(c.WindowMinutes) * time.Minute).Sub(now)
}

func init() {
	featurecfg.Register(ConfigKey, "新鮮收成", defaults, ValidateConfig)
}
