package race

import (
	"math"
	"sort"
)

// ---------- 距離 ----------

const (
	DistShort = "short"
	DistMid   = "mid"
	DistLong  = "long"
)

// Distance 距離：公尺與三項能力的比重（速度、耐力、爆發）。
type Distance struct {
	Code, Name string
	Meters     int
	Weights    [3]float64
}

var (
	DistanceOrder = []string{DistShort, DistMid, DistLong}
	Distances     = map[string]Distance{
		DistShort: {DistShort, "短距離", 1200, [3]float64{0.35, 0.15, 0.50}},
		DistMid:   {DistMid, "中距離", 2000, [3]float64{0.40, 0.30, 0.30}},
		DistLong:  {DistLong, "長距離", 3000, [3]float64{0.30, 0.50, 0.20}},
	}
)

// PickDistance 這一期的距離（報名截止時抽）。rng 回傳 [0, 1)。
func PickDistance(rng func() float64) string {
	return DistanceOrder[min(int(rng()*float64(len(DistanceOrder))), len(DistanceOrder)-1)]
}

// ---------- 實力分數 ----------

// Entrant 報名截止時鎖定的一隻選手（存進 race_entries.snapshot）。
type Entrant struct {
	RacerID   int64          `json:"racer_id"`
	FarmID    int64          `json:"farm_id"`
	Name      string         `json:"name"`
	Owner     string         `json:"owner"` // 主人的農場名稱
	Kind      string         `json:"kind"`
	Style     string         `json:"style"`
	Stats     Stats          `json:"stats"`
	Condition int            `json:"condition"`
	Gear      map[string]int `json:"gear,omitempty"` // 這一場有穿的裝備（值 = 穿之前剩幾場）
	// 主人農場上有的東西（農場彩蛋事件用）
	Beehive   bool `json:"beehive,omitempty"`
	Pet       bool `json:"pet,omitempty"`
	Cellar    bool `json:"cellar,omitempty"`
	Scarecrow bool `json:"scarecrow,omitempty"`
}

// Strength 實力分數（≥ 1）：能力依距離加權 × 狀態係數 × 種類特色 × 跑法相合 × 裝備，最後 +1。
func (c *Config) Strength(e Entrant, distance, weather string) float64 {
	d := Distances[distance]
	stat := func(code string, v int) float64 {
		f := float64(v)
		for g, info := range Gears {
			if info.Stat == code && e.Gear[g] > 0 {
				f *= 1 + float64(c.GearPct)/100
			}
		}
		return f
	}
	base := stat(StatSpeed, e.Stats.Speed)*d.Weights[0] + stat(StatStamina, e.Stats.Stamina)*d.Weights[1] +
		stat(StatBurst, e.Stats.Burst)*d.Weights[2]
	base *= c.ConditionFactor(e.Condition)
	base *= c.KindBonus(e.Kind, distance, weather)
	if Styles[e.Style].Distance == distance {
		base *= 1 + float64(c.StylePct)/100
	}
	return base + 1
}

// KindBonus 種類特色（預設小馬晴天 +5%、賽豬長距離 +5%、賽鴨雨天 +10%）。
func (c *Config) KindBonus(kind, distance, weather string) float64 {
	switch {
	case kind == KindPony && weather == "sunny":
		return 1 + float64(c.PonySunnyPct)/100
	case kind == KindPig && distance == DistLong:
		return 1 + float64(c.PigLongPct)/100
	case kind == KindDuck && weather == "rainy":
		return 1 + float64(c.DuckRainyPct)/100
	}
	return 1
}

// KindTrait 種類特色的說明（中文格式字串與數值，呼叫端自己翻譯，例如 p.f(format, pct)）。
func (c *Config) KindTrait(kind string) (format string, pct int) {
	switch kind {
	case KindPony:
		return "晴天 +%d%%", c.PonySunnyPct
	case KindPig:
		return "長距離 +%d%%", c.PigLongPct
	}
	return "雨天 +%d%%", c.DuckRainyPct
}

// ---------- 勝率 ----------

// Floor 這一組 n 隻時的保底勝率 t = min（上限，平均勝率 × 比例）。
func (c *Config) Floor(n int) float64 {
	if n <= 0 {
		return 0
	}
	return math.Min(float64(c.FloorCapBP)/10000, float64(c.FloorRatioPct)/100/float64(n))
}

// WinProbs 每隻選手的勝率：p = (1 − α) × s ÷ Σs ＋ α ÷ N，α = t × N。每隻都 ≥ t，合計 = 1。
func (c *Config) WinProbs(strengths []float64) []float64 {
	n := len(strengths)
	out := make([]float64, n)
	if n == 0 {
		return out
	}
	alpha := c.Floor(n) * float64(n)
	total := 0.0
	for _, s := range strengths {
		total += math.Max(s, 0)
	}
	for i, s := range strengths {
		share := 1 / float64(n)
		if total > 0 {
			share = math.Max(s, 0) / total
		}
		out[i] = (1-alpha)*share + alpha/float64(n)
	}
	return out
}

// Top3Probs 每隻選手跑進前三名的機率（Plackett–Luce 模型，窮舉前三名的所有排列）。
func Top3Probs(p []float64) []float64 {
	n := len(p)
	out := make([]float64, n)
	if n <= 3 {
		for i := range out {
			out[i] = 1
		}
		return out
	}
	for a := range n {
		pa := p[a]
		if pa <= 0 {
			continue
		}
		out[a] += pa
		restA := 1 - pa
		for b := range n {
			if b == a || restA <= 0 {
				continue
			}
			pb := pa * p[b] / restA
			out[b] += pb
			restB := restA - p[b]
			for k := range n {
				if k == a || k == b || restB <= 0 {
					continue
				}
				out[k] += pb * p[k] / restB
			}
		}
	}
	return out
}

// DrawOrder 照勝率抽出完整名次（Plackett–Luce）：回傳索引，第 0 個是第 1 名。rng 回傳 [0, 1)。
func DrawOrder(p []float64, rng func() float64) []int {
	left := make([]int, len(p))
	for i := range left {
		left[i] = i
	}
	order := make([]int, 0, len(p))
	for len(left) > 0 {
		total := 0.0
		for _, i := range left {
			total += p[i]
		}
		pick := len(left) - 1
		if total > 0 {
			r := rng() * total
			for j, i := range left {
				if r < p[i] {
					pick = j
					break
				}
				r -= p[i]
			}
		} else {
			pick = int(rng() * float64(len(left)))
		}
		order = append(order, left[pick])
		left = append(left[:pick], left[pick+1:]...)
	}
	return order
}

// ToBP 機率轉成萬分比（四捨五入）。
func ToBP(p float64) int { return int(math.Round(p * 10000)) }

// ---------- 分組 ----------

// HeatSizes n 隻報名時各組的隻數（每組 HeatMin～HeatMax；n < HeatMin 時回傳 nil，這一期取消）。
// 組數 = n ÷ HeatMax 無條件進位；平均分配後如果有一組不足 HeatMin（例如 9 隻、每組 5～8 隻），就少分一組，
// 這時某些組會超過 HeatMax（但不超過 LaneLimit 時才允許；再多就照 HeatMin 的上限切）。
func (c *Config) HeatSizes(n int) []int {
	if n < c.HeatMin {
		return nil
	}
	heats := (n + c.HeatMax - 1) / c.HeatMax
	for heats > 1 && n/heats < c.HeatMin {
		heats--
	}
	for (n+heats-1)/heats > LaneLimit {
		heats++
	}
	sizes := make([]int, heats)
	for i := range sizes {
		sizes[i] = n / heats
		if i < n%heats {
			sizes[i]++
		}
	}
	return sizes
}

// SortByStrength 依實力由強到弱排列的索引（同分時照原本順序）。
func SortByStrength(strengths []float64) []int {
	idx := make([]int, len(strengths))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return strengths[idx[a]] > strengths[idx[b]] })
	return idx
}
