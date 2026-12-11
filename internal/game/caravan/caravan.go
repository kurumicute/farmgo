// Package caravan 商隊貿易（Go 版新增，2026-12-11，Migration 0056；設計見專案根目錄「金幣回收第三波_新玩法四項_流程圖.md」第 3 節）。
//
// 純規則，不碰資料庫：三條路線（綠洲、雪山、港口）、本週需求、貨物價值、路費、護衛、馬車，以及回來換到的東西。
// 數值都可以在管理網站「新功能設定」的「商隊貿易」調整（featurecfg key = ConfigKey）。
package caravan

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
	"sync"
	"time"

	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/treasure"
)

const (
	ConfigKey = "caravan"
	// WagonMaxLevel 馬車最高等級（資料庫 CHECK）。
	WagonMaxLevel = 10
	// MaxSlots 最多幾支商隊（資料庫 CHECK）。
	MaxSlots = 2
	// GuardMax 護衛最高等級（資料庫 CHECK）。
	GuardMax = 3
	// Fragment 掉落表裡的藏寶圖碎片（領取時隨機一個方位）。
	Fragment = "fragment"
)

// 三條路線。
const (
	Oasis = "oasis"
	Snow  = "snow"
	Port  = "port"
)

// Route 一條路線。Wanted 是每週需求的候選貨物（加工品代碼）。
type Route struct {
	Code, Name, Emoji, Desc string
	Wanted                  []string
}

var RouteOrder = []string{Oasis, Snow, Port}

var Routes = map[string]Route{
	Oasis: {Oasis, "沙漠綠洲", "🏜️", "駱駝商人的市集，最愛甜甜的果醬。",
		[]string{"strawberry_jam", "tomato_jam", "grape_jam", "pumpkin_jam", "watermelon_jam", "mixed_jam"}},
	Snow: {Snow, "雪山小城", "🏔️", "礦工與工匠的小城，想吃麵包和乳製品。",
		[]string{"bread", "cheese", "butter", "cake", "strawberry_cake", "honey_milk"}},
	Port: {Port, "港口大城", "⛵", "各國商船停靠的大城，收高價加工品與菇類料理。",
		[]string{"shiitake_bread", "mushroom_soup", "enoki_pancake", "lingzhi_cake", "truffle_bread", "glowcap_pie", "molasses"}},
}

// RouteConfig 一條路線可以調整的數值。
type RouteConfig struct {
	Hours int
	Level int
	Unit  int // 每次抽獎的價值
	Drops []Drop
}

// Config 目前生效的設定。
type Config struct {
	Enabled     bool
	MinLevel    int
	SlotPrice   int // 第 2 支商隊
	TollMin     int
	TollPct     int
	GuardPct    int // 每一級護衛 = 貨物價值的 %
	Rob         [GuardMax + 1]int
	LossMin     int // 被搶時獎勵減少的 %
	LossMax     int
	WagonPrice  int
	WagonGrowth int // 每級價格倍率 %
	CapBase     int
	CapPerLevel int
	DemandPct   int // 本週需求的貨物價值 %（150 = ×1.5）
	StormPct    int // 暴風出發：路程時間 +%
	MinValuePct int // 最低貨物價值 = 每次抽獎價值的 %（避免只載 1 件便宜貨換 1 次抽獎）
	Routes      map[string]RouteConfig
}

var intFields = []struct {
	key, label string
	low, high  int
	def        int
	get        func(c *Config) *int
}{
	{"min_level", "開放等級", 1, 100, 3, func(c *Config) *int { return &c.MinLevel }},
	{"slot_price", "第 2 支商隊的價格", 1, 1_000_000_000, 500_000, func(c *Config) *int { return &c.SlotPrice }},
	{"toll_min", "最低路費", 0, 1_000_000, 1_000, func(c *Config) *int { return &c.TollMin }},
	{"toll_pct", "路費（貨物價值的 %）", 0, 100, 10, func(c *Config) *int { return &c.TollPct }},
	{"guard_pct", "每一級護衛（貨物價值的 %）", 0, 50, 5, func(c *Config) *int { return &c.GuardPct }},
	{"rob_0", "沒有護衛的盜賊機率 %", 0, 100, 30, func(c *Config) *int { return &c.Rob[0] }},
	{"rob_1", "1 級護衛的盜賊機率 %", 0, 100, 20, func(c *Config) *int { return &c.Rob[1] }},
	{"rob_2", "2 級護衛的盜賊機率 %", 0, 100, 10, func(c *Config) *int { return &c.Rob[2] }},
	{"rob_3", "3 級護衛的盜賊機率 %", 0, 100, 3, func(c *Config) *int { return &c.Rob[3] }},
	{"loss_min", "被搶最少少掉 %", 0, 100, 30, func(c *Config) *int { return &c.LossMin }},
	{"loss_max", "被搶最多少掉 %", 0, 100, 60, func(c *Config) *int { return &c.LossMax }},
	{"wagon_price", "馬車升級基本價", 1, 10_000_000, 20_000, func(c *Config) *int { return &c.WagonPrice }},
	{"wagon_growth_pct", "馬車每級價格倍率 %", 100, 300, 180, func(c *Config) *int { return &c.WagonGrowth }},
	{"cap_base", "載貨量基本值", 1, 1_000, 20, func(c *Config) *int { return &c.CapBase }},
	{"cap_per_level", "馬車每級載貨量 +", 0, 1_000, 20, func(c *Config) *int { return &c.CapPerLevel }},
	{"demand_pct", "本週需求的貨物價值 %", 100, 500, 150, func(c *Config) *int { return &c.DemandPct }},
	{"storm_pct", "暴風出發路程時間 +%", 0, 200, 25, func(c *Config) *int { return &c.StormPct }},
	{"min_value_pct", "最低貨物價值（每次抽獎價值的 %）", 0, 100, 20, func(c *Config) *int { return &c.MinValuePct }},
}

var routeDefaults = map[string]struct {
	hours, level, unit int
	drops              string
}{
	Oasis: {12, 3, 5_000, "樹脂:35:2-4；藥草:35:3-5；幸運香包:15:1-1；藏寶圖碎片:15:1-1"},
	Snow:  {24, 10, 15_000, "鐵礦:40:2-4；齒輪:25:1-2；水晶:15:1-1；加速沙漏:20:1-1"},
	Port:  {36, 15, 40_000, "水晶:45:2-3；古木核心:20:1-1；機械核心:20:1-1；龍涎香餌:15:5-8"},
}

func defaults() featurecfg.Value {
	v := featurecfg.Value{"enabled": 1}
	for _, f := range intFields {
		v[f.key] = f.def
	}
	for _, r := range RouteOrder {
		d := routeDefaults[r]
		v[r+"_hours"], v[r+"_level"], v[r+"_unit"], v[r+"_drops"] = d.hours, d.level, d.unit, d.drops
	}
	return v
}

func parse(raw featurecfg.Value) (*Config, error) {
	c := &Config{Enabled: true, Routes: map[string]RouteConfig{}}
	get := func(key string, def any) any {
		if v, ok := raw[key]; ok {
			return v
		}
		return def // 之後新增的 key：舊快照沒有時用預設值
	}
	n, err := featurecfg.IntValue(get("enabled", 1), "是否開放", 0, 1)
	if err != nil {
		return nil, err
	}
	c.Enabled = n == 1
	for _, f := range intFields {
		n, err := featurecfg.IntValue(get(f.key, f.def), f.label, f.low, f.high)
		if err != nil {
			return nil, err
		}
		*f.get(c) = n
	}
	if c.LossMin > c.LossMax {
		return nil, gameerr.Validationf("被搶最少少掉的比例不能大於最多少掉的比例。")
	}
	for _, code := range RouteOrder {
		d, name := routeDefaults[code], Routes[code].Name
		var rc RouteConfig
		for _, f := range []struct {
			key, label string
			low, high  int
			def        int
			ptr        *int
		}{
			{"_hours", "時間（小時）", 1, 168, d.hours, &rc.Hours},
			{"_level", "開放等級", 1, 100, d.level, &rc.Level},
			{"_unit", "每次抽獎的價值", 100, 10_000_000, d.unit, &rc.Unit},
		} {
			if *f.ptr, err = featurecfg.IntValue(get(code+f.key, f.def), name+f.label, f.low, f.high); err != nil {
				return nil, err
			}
		}
		s, ok := get(code+"_drops", d.drops).(string)
		if !ok {
			return nil, gameerr.Validationf("%s的獎勵要是文字。", name)
		}
		if rc.Drops, err = ParseDrops(s); err != nil {
			return nil, gameerr.Validationf("%s的獎勵：%s", name, err.Error())
		}
		c.Routes[code] = rc
	}
	return c, nil
}

// ValidateConfig 驗證並正規化設定。
func ValidateConfig(raw featurecfg.Value) (featurecfg.Value, error) {
	c, err := parse(raw)
	if err != nil {
		return nil, err
	}
	out := featurecfg.Value{"enabled": 0}
	if c.Enabled {
		out["enabled"] = 1
	}
	for _, f := range intFields {
		out[f.key] = *f.get(c)
	}
	for _, r := range RouteOrder {
		rc := c.Routes[r]
		out[r+"_hours"], out[r+"_level"], out[r+"_unit"], out[r+"_drops"] = rc.Hours, rc.Level, rc.Unit, FormatDrops(rc.Drops)
	}
	return out, nil
}

var (
	cfgMu      sync.Mutex
	cfgVersion = -1
	cfgCache   *Config
)

// Current 目前生效的設定（呼叫端不可修改）。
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

func init() {
	featurecfg.Register(ConfigKey, "商隊貿易", defaults, ValidateConfig)
}

// ---------- 規則 ----------

// UnlockLevel 這條路線需要的農場等級（不會低於玩法的開放等級）。
func (c *Config) UnlockLevel(route string) int { return max(c.MinLevel, c.Routes[route].Level) }

// Demand 這條路線本週特別缺的 1～2 種貨物：由 SHA-256("caravan-<路線>-<週一日期>") 決定，所有玩家相同。
func Demand(route string, now time.Time) []string {
	list := Routes[route].Wanted
	if len(list) == 0 {
		return nil
	}
	sum := sha256.Sum256([]byte("caravan-" + route + "-" + treasure.WeekStart(now).Format("2006-01-02")))
	first := int(binary.BigEndian.Uint64(sum[:8]) % uint64(len(list)))
	out := []string{list[first]}
	if sum[8]%2 == 1 && len(list) > 1 {
		second := int(binary.BigEndian.Uint64(sum[9:17]) % uint64(len(list)-1))
		if second >= first {
			second++
		}
		out = append(out, list[second])
	}
	return out
}

// ItemValue 一種貨物的價值：市價 × 數量，本週需求再 × DemandPct。
func (c *Config) ItemValue(price, qty int, demanded bool) int64 {
	v := int64(price) * int64(qty)
	if demanded {
		v = v * int64(c.DemandPct) / 100
	}
	return v
}

// Toll 路費。
func (c *Config) Toll(value int64) int64 { return max(int64(c.TollMin), value*int64(c.TollPct)/100) }

// GuardFee level 級護衛的費用。
func (c *Config) GuardFee(value int64, level int) int64 {
	return value * int64(c.GuardPct) * int64(level) / 100
}

// MinValue 這條路線最低的貨物價值。
func (c *Config) MinValue(route string) int64 {
	return int64(c.Routes[route].Unit) * int64(c.MinValuePct) / 100
}

// Draws 抽獎次數 = 1 + floor(V ÷ 每次抽獎的價值)。
func (c *Config) Draws(route string, value int64) int {
	return 1 + int(value/int64(c.Routes[route].Unit))
}

// Duration 路程時間（暴風天出發 +StormPct%）。
func (c *Config) Duration(route string, storm bool) time.Duration {
	d := time.Duration(c.Routes[route].Hours) * time.Hour
	if storm {
		d = d * time.Duration(100+c.StormPct) / 100
	}
	return d
}

// Capacity 馬車的載貨量。
func (c *Config) Capacity(wagon int) int { return c.CapBase + c.CapPerLevel*wagon }

// WagonUpgrade 從 wagon 級升到下一級的價格；已經最高時 ok = false。
func (c *Config) WagonUpgrade(wagon int) (price int, ok bool) {
	if wagon >= WagonMaxLevel {
		return 0, false
	}
	v := math.Round(float64(c.WagonPrice) * math.Pow(float64(c.WagonGrowth)/100, float64(wagon)))
	return int(min(v, float64(math.MaxInt32))), true
}
