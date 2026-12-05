// Package visit 參觀農場＋按讚（Go 版新增，2026-12-04，Migration 0052；設計見專案根目錄的 上線動機五項_流程圖.md #5）。
//
//   - 只能參觀同一個伺服器（目前群組）的成員；玩家可以關閉參觀。
//   - 按讚門檻：農場 MinLevel 級以上、建立滿 MinDays 天（防小號）。每天最多 LikesPerDay 次，同一座農場每天一次。
//   - 按讚的人得到 LikeGold 金；被讚的人只加人氣，不給金幣（避免開小號互刷）。
//   - 每週一頒發上週各伺服器人氣第 1 名（至少 KingMinLikers 人按過讚）名牌「💖 人氣王」，只給一次。
//   - 按讚明細只保留 KeepDays 天。
//
// 數值可在管理網站「參觀農場＋按讚」調整（featurecfg key = ConfigKey）。
package visit

import (
	"sync"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/featurecfg"
)

const (
	ConfigKey = "visit"
	BadgeCode = "popular" // 人氣王名牌（cosmetics.Badges）
	PageSize  = 23        // 清單每頁幾人（選單 25 項扣掉上一頁、下一頁）
	KeepDays  = 35        // 按讚明細保留天數
	// ActiveDays 隨機參觀只抽最近幾天有上線的人
	ActiveDays = 7
)

// Kinds 三種反應（都算 1 個讚）。
var Kinds = []string{"like", "pretty", "strong"}

// KindEmoji、KindNames 反應的表情與名稱。
var (
	KindEmoji = map[string]string{"like": "👍", "pretty": "🌸", "strong": "🤩"}
	KindNames = map[string]string{"like": "讚", "pretty": "好漂亮", "strong": "好強"}
)

// Config 目前生效的設定。
type Config struct {
	Enabled       bool
	MinLevel      int
	MinDays       int
	LikesPerDay   int
	LikeGold      int
	KingMinLikers int
}

func defaults() featurecfg.Value {
	return featurecfg.Value{"enabled": 1, "min_level": 5, "min_days": 3, "likes_per_day": 5, "like_gold": 10, "king_min_likers": 3}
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
		{"min_level", "按讚的最低農場等級", 1, 100, &c.MinLevel},
		{"min_days", "按讚需要農場建立幾天", 0, 365, &c.MinDays},
		{"likes_per_day", "每天最多按讚幾次", 1, 50, &c.LikesPerDay},
		{"like_gold", "每次按讚得到的金幣", 0, 1_000, &c.LikeGold},
		{"king_min_likers", "人氣王最少要幾人按讚", 1, 100, &c.KingMinLikers},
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
	return featurecfg.Value{"enabled": b01(c.Enabled), "min_level": c.MinLevel, "min_days": c.MinDays,
		"likes_per_day": c.LikesPerDay, "like_gold": c.LikeGold, "king_min_likers": c.KingMinLikers}, nil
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

// ValidKind 是不是三種反應之一。
func ValidKind(kind string) bool { _, ok := KindEmoji[kind]; return ok }

// CanLike 按讚門檻：回傳不能按的原因（"" = 可以）。
func (c *Config) CanLike(level int, createdAt, now time.Time) string {
	switch {
	case !c.Enabled:
		return "disabled"
	case level < c.MinLevel:
		return "level"
	case now.Sub(createdAt) < time.Duration(c.MinDays)*24*time.Hour:
		return "days"
	}
	return ""
}

// Day 台灣日期（寫進 like_day 的字串）。
func Day(now time.Time) string { return now.In(clock.TaipeiTZ).Format("2006-01-02") }

// WeekStart now 所在週的週一 00:00（台灣時間）。
func WeekStart(now time.Time) time.Time {
	local := now.In(clock.TaipeiTZ)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, clock.TaipeiTZ)
	return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
}

func init() {
	featurecfg.Register(ConfigKey, "參觀農場＋按讚", defaults, ValidateConfig)
}
