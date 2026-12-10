package race

import (
	"math"
	"sort"
)

// ---------- 直播劇本 ----------
//
// 開跑前（下注截止後）先照勝率抽好名次，再產生劇本把這個結果演出來：
//  1. 抽每兩個相鄰名次之間的差距，換算成每隻衝線的時間（名次越前面越早）。
//  2. 每隻一條跑法曲線：只往前、不後退，剛好在自己的衝線時間抵達終點。
//  3. 安排 8～12 個事件：只在中途把位置暫時往前或往後推，之後補回來。
//
// 劇本存進 race_heats.script，只有 Bot 的直播迴圈讀，而且只播到目前時間的那一回合；公布前不出現在任何回應裡。

// ScriptInput 產生劇本需要的資料（各隻的順序 = 編號順序）。
type ScriptInput struct {
	Distance, Weather, Season  string
	Rainbow, Night, BossActive bool
	Entrants                   []Entrant
	WinBP, Top3BP              []int
	BetTotals                  []int64
}

// ScriptLane 劇本裡的一隻選手（入場介紹用；名字在播出時才跳脫）。
type ScriptLane struct {
	Name   string `json:"name"`
	Owner  string `json:"owner"`
	Kind   string `json:"kind"`
	Style  string `json:"style"`
	WinBP  int    `json:"win_bp"`
	Top3BP int    `json:"top3_bp"`
	Bets   int64  `json:"bets"`
}

// ScriptEvent 劇本裡的一個事件：第 Tick 回合，主角 Lane（索引；-1 = 全體），另一隻 Other（-1 = 沒有）。
type ScriptEvent struct {
	Tick  int    `json:"t"`
	Code  string `json:"c"`
	Lane  int    `json:"l"`
	Other int    `json:"o"`
}

// Script 一組的直播劇本。
type Script struct {
	Version  int           `json:"v"`
	Seed     uint64        `json:"seed"` // 旁白的寫法依這個種子挑（重新啟動後播出的文字也一樣）
	Distance string        `json:"distance"`
	Weather  string        `json:"weather"`
	Meters   int           `json:"meters"`
	Lanes    []ScriptLane  `json:"lanes"`
	Order    []int         `json:"order"`   // 名次：第 0 個是第 1 名（索引）
	Margins  []string      `json:"margins"` // 第 r 個 = 第 r+1 名和第 r+2 名的差距代碼
	Pos      [][]int       `json:"pos"`     // [回合][索引] 跑了幾公尺（0～Ticks）
	Events   []ScriptEvent `json:"events"`
}

// 差距代碼與長度（身）。1 身約 2.5 公尺。
const LengthMeters = 2.5

var marginLengths = map[string]float64{
	"nose": 0.05, "head": 0.2, "neck": 0.35, "half": 0.5, "1": 1, "2": 2, "3": 3, "4": 4, "5": 5,
}

// MarginLengths 差距代碼換算成幾身。
func MarginLengths(code string) float64 { return marginLengths[code] }

// drawMargin 鼻差 20%、頭差／頸差 30%、半身～1 身 30%、2 身以上 20%。
func drawMargin(rng func() float64) string {
	r := rng()
	switch {
	case r < 0.20:
		return "nose"
	case r < 0.50:
		return []string{"head", "neck"}[int(rng()*2)%2]
	case r < 0.80:
		return []string{"half", "1"}[int(rng()*2)%2]
	}
	return []string{"2", "3", "4", "5"}[int(rng()*4)%4]
}

// curve 跑法曲線：c(0) = 0、c(1) = 1、一路遞增（a、b、c 夠小，導數一定大於 0）。
type curve struct{ a, b, c float64 }

func (k curve) at(u float64) float64 {
	if u >= 1 {
		return 1
	}
	return u + k.a*math.Sin(math.Pi*u) + k.b*math.Sin(2*math.Pi*u) + k.c*math.Sin(3*math.Pi*u)
}

func styleCurve(style string, rng func() float64) curve {
	a := (rng()*2 - 1) * 0.02
	switch style {
	case StyleLeader:
		a = 0.06 + rng()*0.02
	case StyleCloser:
		a = -0.06 - rng()*0.02
	}
	return curve{a, (rng()*2 - 1) * 0.03, (rng()*2 - 1) * 0.02}
}

// GenerateScript 依抽好的名次 order 產生劇本。rng 回傳 [0, 1)。
func GenerateScript(in *ScriptInput, order []int, seed uint64, rng func() float64) *Script {
	n := len(in.Entrants)
	d := Distances[in.Distance]
	s := &Script{Version: 1, Seed: seed, Distance: in.Distance, Weather: in.Weather, Meters: d.Meters,
		Order: append([]int(nil), order...)}
	for i, e := range in.Entrants {
		s.Lanes = append(s.Lanes, ScriptLane{Name: e.Name, Owner: e.Owner, Kind: e.Kind, Style: e.Style,
			WinBP: in.WinBP[i], Top3BP: in.Top3BP[i], Bets: in.BetTotals[i]})
	}

	// 1. 差距 → 衝線時間（單位：回合）
	finish := make([]float64, n)
	f := 17.2 + rng()*0.3
	perTick := float64(d.Meters) / f
	for r, idx := range order {
		if r > 0 {
			m := drawMargin(rng)
			s.Margins = append(s.Margins, m)
			f += marginLengths[m] * LengthMeters / perTick
		}
		finish[idx] = f
	}

	// 2. 跑法曲線：第 t 回合的位置 = 距離 × c((t + 0.5) ÷ 衝線時間)
	s.Pos = make([][]int, Ticks+1)
	fpos := make([][]float64, Ticks+1)
	for t := range fpos {
		fpos[t] = make([]float64, n)
	}
	for i := range n {
		k := styleCurve(in.Entrants[i].Style, rng)
		for t := range Ticks {
			fpos[t][i] = float64(d.Meters) * k.at((float64(t)+0.5)/finish[i])
		}
	}

	// 3. 事件
	ctx := newPickCtx(in, order)
	s.Events = pickEvents(ctx, fpos, rng)
	seg := float64(d.Meters) / 20
	apply := func(t, i int, eff Effect) {
		switch eff {
		case EffForward:
			fpos[t][i] += seg * 0.8
			if t+1 < Ticks {
				fpos[t+1][i] += seg * 0.4
			}
		case EffSlow:
			fpos[t][i] -= seg * 0.6
			if t+1 < Ticks {
				fpos[t+1][i] -= seg * 0.3
			}
		case EffPause:
			if t == 0 {
				fpos[t][i] = 0
			} else {
				fpos[t][i] = fpos[t-1][i]
			}
		}
	}
	for _, ev := range s.Events {
		def := EventByCode(ev.Code)
		switch {
		case def.All:
			for i := range n {
				apply(ev.Tick, i, def.Effect)
			}
		case def.HitOther && ev.Other >= 0:
			apply(ev.Tick, ev.Other, def.Effect)
		default:
			apply(ev.Tick, ev.Lane, def.Effect)
		}
	}

	// 只往前、不後退；衝線前不會到終點
	for t := range Ticks + 1 {
		s.Pos[t] = make([]int, n)
		for i := range n {
			if t == Ticks {
				s.Pos[t][i] = d.Meters
				continue
			}
			v := int(math.Round(fpos[t][i]))
			if t > 0 {
				v = max(v, s.Pos[t-1][i])
			}
			s.Pos[t][i] = min(max(v, 0), d.Meters-1)
		}
	}
	return s
}

func newPickCtx(in *ScriptInput, order []int) *pickCtx {
	n := len(in.Entrants)
	c := &pickCtx{in: in, rankOf: make([]int, n), popIdx: -1}
	for r, idx := range order {
		c.rankOf[idx] = r + 1
	}
	var sum Stats
	for _, e := range in.Entrants {
		sum.Speed += e.Stats.Speed
		sum.Stamina += e.Stats.Stamina
		sum.Burst += e.Stats.Burst
	}
	if n > 0 {
		c.avg = Stats{sum.Speed / n, sum.Stamina / n, sum.Burst / n}
	}
	var best int64
	for i, b := range in.BetTotals {
		if b > best {
			best, c.popIdx = b, i
		}
	}
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return in.WinBP[idx[a]] < in.WinBP[idx[b]] })
	c.lowIdx = idx[:min(2, n)]
	return c
}

// pickEvents 每場 8～12 個；🦄 0～2 個（60% 至少 1 個）；🌟 3%。同一隻每回合最多 1 個，同一個事件每場最多 1 次。
func pickEvents(c *pickCtx, fpos [][]float64, rng func() float64) []ScriptEvent {
	n := len(c.in.Entrants)
	target := 8 + int(rng()*5)
	used := map[string]bool{}
	busy := map[[2]int]bool{} // (回合, 索引)；索引 -1 = 這一回合已經有全體事件
	var out []ScriptEvent

	place := func(def *EventDef) bool {
		tick := def.From + int(rng()*float64(def.To-def.From+1))
		tick = min(tick, def.To)
		if def.All {
			if busy[[2]int{tick, -1}] || (def.Cond != nil && !def.Cond(c, -1)) {
				return false
			}
			busy[[2]int{tick, -1}] = true
			out = append(out, ScriptEvent{Tick: tick, Code: def.Code, Lane: -1, Other: -1})
			return true
		}
		var good, bad []int
		for i := range n {
			if busy[[2]int{tick, i}] || (def.Cond != nil && !def.Cond(c, i)) {
				continue
			}
			top3 := c.rankOf[i] <= 3
			if def.Bias == 0 || (def.Bias > 0) == top3 {
				good = append(good, i)
			} else {
				bad = append(bad, i)
			}
		}
		pool := good
		if def.Bias != 0 && (len(good) == 0 || (len(bad) > 0 && rng() < 0.2)) {
			pool = bad // 20% 假線索
		}
		if len(pool) == 0 {
			return false
		}
		lane := pool[min(int(rng()*float64(len(pool))), len(pool)-1)]
		other := -1
		if def.Other {
			best := math.Inf(1)
			for j := range n {
				if j == lane || (def.HitOther && busy[[2]int{tick, j}]) {
					continue
				}
				if dist := math.Abs(fpos[tick][j] - fpos[tick][lane]); dist < best {
					best, other = dist, j
				}
			}
			if other < 0 {
				return false
			}
			busy[[2]int{tick, other}] = true
		}
		busy[[2]int{tick, lane}] = true
		out = append(out, ScriptEvent{Tick: tick, Code: def.Code, Lane: lane, Other: other})
		return true
	}

	pickFrom := func(cat Category, want int) {
		var defs []*EventDef
		for i := range Events {
			if Events[i].Cat == cat {
				defs = append(defs, &Events[i])
			}
		}
		for tries := 0; want > 0 && tries < 200; tries++ {
			def := defs[min(int(rng()*float64(len(defs))), len(defs)-1)]
			if used[def.Code] {
				continue
			}
			if place(def) {
				used[def.Code] = true
				want--
			}
		}
	}

	if rng() < 0.03 {
		pickFrom(CatRare, 1)
	}
	whims := 0
	switch r := rng(); {
	case r < 0.4:
	case r < 0.8:
		whims = 1
	default:
		whims = 2
	}
	pickFrom(CatWhim, whims)
	pickFrom(CatNormal, max(0, target-len(out)))
	sort.SliceStable(out, func(a, b int) bool { return out[a].Tick < out[b].Tick })
	return out
}

// RankAt 第 t 回合依位置由前到後的索引（同位置時編號小的在前）。
func (s *Script) RankAt(t int) []int {
	t = min(max(t, 0), Ticks)
	idx := make([]int, len(s.Lanes))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return s.Pos[t][idx[a]] > s.Pos[t][idx[b]] })
	return idx
}
