// Package fishcup 週末釣魚大賽（Go 版新增，2026-12-04，Migration 0052；設計見專案根目錄的 上線動機五項_流程圖.md #7）。
//
//   - 每週六 00:00～週一 00:00（台灣時間）自動舉辦，比「指定魚種」手動釣到的最重一條；同分先釣到的贏。
//     GlobalStart（2027-01-02）那一場起全伺服器一起比，一份獎品（2026-12-27 使用者要求）；之前是各伺服器自己比。
//   - 指定魚種每週 1 種、所有伺服器相同：從「普通或稀有、不需要特定魚餌、沒有時段限制、整個週末都在季節內」的魚裡，
//     由 SHA-256(週六日期) 決定。
//   - 週一背景結算：參加人數 ≥ MinParticipants 才頒前三名的獎金與 🎫 出航券（2026-12-27 使用者要求：獎金 ×10、加出航券）；
//     每位參加者都有參加獎（金幣＋藏寶圖碎片）。
//
// 數值可在管理網站「週末釣魚大賽」調整（featurecfg key = ConfigKey）。
package fishcup

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
	"slices"
	"sort"
	"sync"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/seasons"
)

const (
	ConfigKey = "fishcup"
	BadgeCode = "fish_champion" // 冠軍名牌（cosmetics.Badges）
	Duration  = 48 * time.Hour  // 週六 00:00～週一 00:00
	KeepWeeks = 8               // 成績表保留幾週
	PageSize  = 10              // 排名頁每頁幾人
)

// Config 目前生效的設定。
type Config struct {
	Enabled           bool
	Prizes            []int // 第 1、2、3 名獎金
	Offshore          []int // 第 1、2、3 名的 🎫 出航券（外海）張數
	Abyss             []int // 第 1、2、3 名的 🎫 出航券（深海）張數
	Legend            []int // 第 1、2、3 名的 🎫 出航券（傳說海域）張數（2026-12-28）
	MinParticipants   int   // 頒發前三名的最低參加人數
	ParticipationGold int   // 參加獎金幣
	Fragments         int   // 參加獎藏寶圖碎片
	MaxGroups         int   // 每一輪背景結算最多結算幾場（全伺服器一起比之後，一週只有 1 場）
}

func defaults() featurecfg.Value {
	return featurecfg.Value{"enabled": 1, "prize_1": 50_000, "prize_2": 30_000, "prize_3": 10_000, "min_participants": 3,
		"abyss_1": 2, "abyss_2": 0, "abyss_3": 0, "offshore_1": 0, "offshore_2": 2, "offshore_3": 1, "legend_1": 1, "legend_2": 0, "legend_3": 0,
		"participation_gold": 100, "fragments": 1, "max_groups": 200}
}

func parse(raw featurecfg.Value) (*Config, error) {
	c := &Config{Prizes: make([]int, 3), Offshore: make([]int, 3), Abyss: make([]int, 3), Legend: make([]int, 3)}
	enabled := 0
	for _, f := range []struct {
		key, label string
		low, high  int
		ptr        *int
	}{
		{"enabled", "是否開放", 0, 1, &enabled},
		{"prize_1", "冠軍獎金", 0, 1_000_000, &c.Prizes[0]},
		{"prize_2", "亞軍獎金", 0, 1_000_000, &c.Prizes[1]},
		{"prize_3", "季軍獎金", 0, 1_000_000, &c.Prizes[2]},
		{"abyss_1", "冠軍的深海出航券", 0, 20, &c.Abyss[0]},
		{"abyss_2", "亞軍的深海出航券", 0, 20, &c.Abyss[1]},
		{"abyss_3", "季軍的深海出航券", 0, 20, &c.Abyss[2]},
		{"offshore_1", "冠軍的外海出航券", 0, 20, &c.Offshore[0]},
		{"offshore_2", "亞軍的外海出航券", 0, 20, &c.Offshore[1]},
		{"offshore_3", "季軍的外海出航券", 0, 20, &c.Offshore[2]},
		{"legend_1", "冠軍的傳說海域出航券", 0, 20, &c.Legend[0]},
		{"legend_2", "亞軍的傳說海域出航券", 0, 20, &c.Legend[1]},
		{"legend_3", "季軍的傳說海域出航券", 0, 20, &c.Legend[2]},
		{"min_participants", "頒發前三名的最低人數", 1, 100, &c.MinParticipants},
		{"participation_gold", "參加獎金幣", 0, 10_000, &c.ParticipationGold},
		{"fragments", "參加獎藏寶圖碎片", 0, 5, &c.Fragments},
		{"max_groups", "每輪最多結算幾場", 1, 5_000, &c.MaxGroups},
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
	if c.Prizes[0] < c.Prizes[1] || c.Prizes[1] < c.Prizes[2] {
		return nil, gameerr.Validationf("獎金要依名次遞減（冠軍 ≥ 亞軍 ≥ 季軍）。")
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
	return featurecfg.Value{"enabled": b01(c.Enabled), "prize_1": c.Prizes[0], "prize_2": c.Prizes[1], "prize_3": c.Prizes[2],
		"abyss_1": c.Abyss[0], "abyss_2": c.Abyss[1], "abyss_3": c.Abyss[2],
		"offshore_1": c.Offshore[0], "offshore_2": c.Offshore[1], "offshore_3": c.Offshore[2],
		"legend_1": c.Legend[0], "legend_2": c.Legend[1], "legend_3": c.Legend[2],
		"min_participants": c.MinParticipants, "participation_gold": c.ParticipationGold, "fragments": c.Fragments,
		"max_groups": c.MaxGroups}, nil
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

// Prize 第 rank 名（1 起算）的獎金；人數不足或名次在三名外時 0。
func (c *Config) Prize(rank, participants int) int {
	if participants < c.MinParticipants || rank < 1 || rank > len(c.Prizes) {
		return 0
	}
	return c.Prizes[rank-1]
}

// Item 獎品的一種道具。
type Item struct {
	Code string
	Qty  int
}

// Tickets 第 rank 名（1 起算）的 🎫 出航券（傳說海域、深海、外海）；人數不足、名次在三名外或沒有設定時是空的。不乘釣點倍數。
func (c *Config) Tickets(rank, participants int) []Item {
	if participants < c.MinParticipants || rank < 1 || rank > len(c.Prizes) {
		return nil
	}
	var out []Item
	for _, x := range []Item{{boat.ItemTicketLegend, c.Legend[rank-1]}, {boat.ItemTicketAbyss, c.Abyss[rank-1]}, {boat.ItemTicketOffshore, c.Offshore[rank-1]}} {
		if x.Qty > 0 {
			out = append(out, x)
		}
	}
	return out
}

// MaxPayout 一場最多發出的金幣（管理網站顯示用）。
func (c *Config) MaxPayout(participants int) int {
	total := participants * c.ParticipationGold
	if participants >= c.MinParticipants {
		for _, p := range c.Prizes {
			total += p
		}
	}
	return total
}

// ---------- 期間 ----------

// WeekStart now 所在的「大賽週」開始時間：最近一個週六 00:00（台灣時間，週六當天就是當天）。
func WeekStart(now time.Time) time.Time {
	local := now.In(clock.TaipeiTZ)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, clock.TaipeiTZ)
	return day.AddDate(0, 0, -((int(day.Weekday()) + 1) % 7)) // 週六 = 0、週日 = 1、週一 = 2…
}

// WeekKey 週六的日期字串（寫進 DATE 欄位用，避免時區轉換）。
func WeekKey(week time.Time) string { return week.In(clock.TaipeiTZ).Format("2006-01-02") }

// Running now 是不是比賽期間（週六 00:00～週一 00:00）。
func Running(now time.Time) bool { return now.Before(WeekStart(now).Add(Duration)) }

// NextStart 下一場（或正在進行的這一場）開始的時間。
func NextStart(now time.Time) time.Time {
	if Running(now) {
		return WeekStart(now)
	}
	return WeekStart(now).AddDate(0, 0, 7)
}

// LastFinished 最近一場已經結束的大賽的週六（比賽期間回傳上週六）。
func LastFinished(now time.Time) time.Time {
	w := WeekStart(now)
	if Running(now) {
		return w.AddDate(0, 0, -7)
	}
	return w
}

// GlobalStart 全伺服器一起比的第一場（2026-12-27 使用者要求，下一場起生效）；之前的比賽照各伺服器的成績結算。
var GlobalStart = time.Date(2027, 1, 2, 0, 0, 0, 0, clock.TaipeiTZ)

// Global week 這一場是不是全伺服器一起比。
func Global(week time.Time) bool { return !week.Before(GlobalStart) }

// ---------- 輪流換釣點（2026-12-21 釣魚深化 v10，第 9 批） ----------

// RotationStart 開始輪流換釣點的那一場（之前的比賽都是小溪，結算舊比賽時指定魚不會變）。
var RotationStart = time.Date(2026, 12, 26, 0, 0, 0, 0, clock.TaipeiTZ)

// spotRotation 4 週一輪：小溪週 → 海岸週 → 小溪週 → 外海週（深海、傳說海域不排：每天出航有上限）。
var spotRotation = []int{fishing.SpotCreek, fishing.SpotCoast, fishing.SpotCreek, fishing.SpotOffshore}

// WeekSpot week 這一場的釣點。
func WeekSpot(week time.Time) int {
	if week.Before(RotationStart) {
		return fishing.SpotCreek
	}
	n := int(math.Round(week.Sub(RotationStart).Hours()/24/7)) % len(spotRotation)
	return spotRotation[n]
}

// SpotMultiplier 獎金倍數：海岸週 2 倍、外海週 4 倍（前三名獎金與參加獎金幣；出航券、碎片不乘）。
func SpotMultiplier(spot int) int {
	switch spot {
	case fishing.SpotCoast:
		return 2
	case fishing.SpotOffshore:
		return 4
	}
	return 1
}

// ---------- 指定魚種 ----------

// Fish 魚種資料中決定能不能當指定魚的欄位。
type Fish struct {
	Code          string
	Rarity        string
	RequiredBaits []string
	Seasons       []string
	HourStart     *int
	HourEnd       *int
}

// Eligible 這種魚能不能當 week 這一場的指定魚：普通或稀有、任何魚餌都釣得到、沒有時段限制，
// 而且整個週末（週六與週日）都在季節內（換季剛好落在週末時，兩個季節都要有）。
func Eligible(f Fish, week time.Time) bool {
	hours := f.HourStart != nil && f.HourEnd != nil && *f.HourStart != *f.HourEnd // 同 seasons.InHours：相同或沒設定 = 不限
	if f.Rarity != "common" && f.Rarity != "rare" || len(f.RequiredBaits) > 0 || hours {
		return false
	}
	if len(f.Seasons) == 0 {
		return true
	}
	return slices.Contains(f.Seasons, seasons.SeasonOf(week)) && slices.Contains(f.Seasons, seasons.SeasonOf(week.Add(Duration-time.Second)))
}

// Pick 從 list（目前啟用的魚種）挑出 week 這一場的指定魚；沒有符合的魚時 ""。
// 依代碼排序後由 SHA-256(週六日期) 選一個：所有伺服器、所有程序算出來都一樣。
func Pick(list []Fish, week time.Time) string {
	var codes []string
	for _, f := range list {
		if Eligible(f, week) {
			codes = append(codes, f.Code)
		}
	}
	if len(codes) == 0 {
		return ""
	}
	sort.Strings(codes)
	sum := sha256.Sum256([]byte("fishcup:" + WeekKey(week)))
	return codes[binary.BigEndian.Uint64(sum[:8])%uint64(len(codes))]
}

// ---------- 名次 ----------

// Entry 一位參加者的成績。
type Entry struct {
	FarmID  int64
	WeightG int
	At      time.Time
}

// Rank 依最重一條排序（同重量先釣到的在前，再同就農場編號小的在前），回傳新的切片。
func Rank(list []Entry) []Entry {
	out := slices.Clone(list)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.WeightG != b.WeightG {
			return a.WeightG > b.WeightG
		}
		if !a.At.Equal(b.At) {
			return a.At.Before(b.At)
		}
		return a.FarmID < b.FarmID
	})
	return out
}

func init() {
	featurecfg.Register(ConfigKey, "週末釣魚大賽", defaults, ValidateConfig)
}
