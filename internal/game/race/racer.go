package race

import (
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"farmgm/internal/clock"
	"farmgm/internal/game/gameerr"
)

// ---------- 選手種類、跑法、能力、裝備 ----------

const (
	KindPony = "pony"
	KindPig  = "pig"
	KindDuck = "duck"

	StyleLeader  = "leader"  // 領跑
	StyleStalker = "stalker" // 跟跑
	StyleCloser  = "closer"  // 後追

	StatSpeed   = "speed"
	StatStamina = "stamina"
	StatBurst   = "burst"

	GearShoe = "shoe" // 輕量蹄鐵：速度
	GearVest = "vest" // 透氣背心：耐力
	GearBell = "bell" // 加油鈴鐺：爆發

	// NameMaxRunes 選手名字最多幾個字（資料庫 CHECK 1～12）。
	NameMaxRunes = 12
	// PotentialCap 潛力設定的最大值（資料庫 CHECK 到 200）；實際的範圍與上限在設定裡（potential_min／max／limit）。
	PotentialCap = 200
)

// Kind 選手種類（特色的加成數值在設定裡，見 Config.KindTrait）。
type Kind struct {
	Code, Emoji, Name, Strength string
}

var (
	KindOrder = []string{KindPony, KindPig, KindDuck}
	Kinds     = map[string]Kind{
		KindPony: {KindPony, "🐎", "小馬", "速度"},
		KindPig:  {KindPig, "🐖", "賽豬", "耐力"},
		KindDuck: {KindDuck, "🦆", "賽鴨", "爆發"},
	}
	StyleOrder = []string{StyleLeader, StyleStalker, StyleCloser}
	Styles     = map[string]struct{ Emoji, Name, Desc, Distance string }{
		StyleLeader:  {"🏃", "領跑", "一開始就衝到最前面，後段體力慢慢下降", DistShort},
		StyleStalker: {"🎯", "跟跑", "跟在前段集團，伺機超前", DistMid},
		StyleCloser:  {"🌪️", "後追", "前段保留體力待在後面，最後直線一口氣追上", DistLong},
	}
	StatOrder = []string{StatSpeed, StatStamina, StatBurst}
	StatNames = map[string]string{StatSpeed: "速度", StatStamina: "耐力", StatBurst: "爆發"}
	GearOrder = []string{GearShoe, GearVest, GearBell}
	Gears     = map[string]struct{ Emoji, Name, Stat string }{
		GearShoe: {"🧲", "輕量蹄鐵", StatSpeed},
		GearVest: {"🎽", "透氣背心", StatStamina},
		GearBell: {"🔔", "加油鈴鐺", StatBurst},
	}
)

// Stats 三項能力。
type Stats struct {
	Speed   int `json:"speed"`
	Stamina int `json:"stamina"`
	Burst   int `json:"burst"`
}

// Get 依代碼取一項能力。
func (s Stats) Get(stat string) int {
	switch stat {
	case StatSpeed:
		return s.Speed
	case StatStamina:
		return s.Stamina
	}
	return s.Burst
}

// Total 三項合計。
func (s Stats) Total() int { return s.Speed + s.Stamina + s.Burst }

// With 回傳把 stat 改成 v 的副本。
func (s Stats) With(stat string, v int) Stats {
	switch stat {
	case StatSpeed:
		s.Speed = v
	case StatStamina:
		s.Stamina = v
	default:
		s.Burst = v
	}
	return s
}

// ValidName 檢查選手名字（去掉前後空白後 1～NameMaxRunes 個字，不含換行與控制字元）。
func ValidName(name string) (string, error) {
	s := strings.TrimSpace(name)
	for _, r := range s {
		if unicode.IsControl(r) || r == '​' || r == '‮' {
			return "", gameerr.Validationf("名字不能有換行或特殊控制字元。")
		}
	}
	if !utf8.ValidString(s) {
		return "", gameerr.Validationf("名字格式不正確。")
	}
	if n := utf8.RuneCountInString(s); n < 1 || n > NameMaxRunes {
		return "", gameerr.Validationf("名字要 1～%d 個字。", NameMaxRunes)
	}
	return s, nil
}

// LegacyBonus 跑滿退休的選手有 retired 隻時，新選手每項潛力的加成。
func (c *Config) LegacyBonus(retired int) int { return min(retired*c.LegacyPct, c.LegacyMax) }

// RollPotential 購買時的潛力：每項 PotentialMin～PotentialMax 隨機，再加上傳承加成（不超過 PotentialLimit）。rng 回傳 [0, 1)。
func (c *Config) RollPotential(rng func() float64, bonus int) Stats {
	roll := func() int {
		v := c.PotentialMin + min(int(rng()*float64(c.PotentialMax-c.PotentialMin+1)), c.PotentialMax-c.PotentialMin)
		return max(1, min(v+bonus, c.PotentialLimit, PotentialCap))
	}
	return Stats{roll(), roll(), roll()}
}

// TrainGain 一次訓練增加的能力（TrainGainMin～TrainGainMax）。
func (c *Config) TrainGain(rng func() float64) int {
	return c.TrainGainMin + min(int(rng()*float64(c.TrainGainMax-c.TrainGainMin+1)), c.TrainGainMax-c.TrainGainMin)
}

// TrainFee 能力合計為 total 時，當天第 n 次（1 起算）訓練的費用。
func (c *Config) TrainFee(total, n int) int {
	fee := float64(c.TrainBase) * math.Pow(1+float64(c.TrainGrowth)/10000, float64(total))
	if extra := n - c.TrainFree; extra > 0 {
		fee *= math.Pow(2, float64(extra))
	}
	if fee > 1e15 {
		return 1e15
	}
	return int(math.Ceil(fee))
}

// TrainDay 台灣日期（訓練次數每天重算）。
func TrainDay(now time.Time) string { return now.In(clock.TaipeiTZ).Format("2006-01-02") }

// ConditionNow 上次記錄 cond（時間 at）之後，到 now 的狀態：每滿 24 小時下降 DecayPerDay，最低 0。
func (c *Config) ConditionNow(cond int, at, now time.Time) int {
	if !now.After(at) {
		return cond
	}
	days := int(now.Sub(at) / (24 * time.Hour))
	return max(0, cond-days*c.DecayPerDay)
}

// ConditionFactor 狀態係數：狀態 0 時 ConditionLow%、100 時 ConditionHigh%（預設 0.8～1.2）。
func (c *Config) ConditionFactor(cond int) float64 {
	lo, hi := float64(c.ConditionLow)/100, float64(c.ConditionHigh)/100
	return lo + (hi-lo)*float64(min(max(cond, 0), 100))/100
}

// Prize 同組 n 隻時第 rank 名的獎金（2026-12-10 使用者要求）：5 隻與 10 隻時的金額之間（及以外）照比例算，無條件捨去，最少 0。
// 預設 5 隻 30,000／20,000／10,000、10 隻 100,000／60,000／30,000，例如 8 隻是 72,000／44,000／22,000。
func (c *Config) Prize(rank, n int) int {
	if rank < 1 || rank > 3 {
		return 0
	}
	p5, p10 := c.Prizes5[rank-1], c.Prizes10[rank-1]
	return max(0, p5+(p10-p5)*(n-5)/5)
}
