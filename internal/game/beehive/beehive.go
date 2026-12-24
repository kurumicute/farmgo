// Package beehive 蜂箱（Go 版新增，2026-11-20，設計見「新玩法六項_流程圖.md」#3）。
//
//   - 農場 Lv.UnlockLevel 開放，放在一格空地上（那一格不能種植），每座農場 1 個，可以升到 MaxLevel 級、付費搬到別格。
//   - 授粉：周圍 8 格（同一塊農田的 3×3）種下的作物，突變機率 +MutationBP。
//   - 收成：在周圍 8 格、蜂箱放好之後才種下的作物，收成數量 +YieldPct%（2026-12-24 使用者反映蜂箱比少掉的那一格差太多：
//     8 格 × 加成大約補回一格，Lv.3 起開始賺）。搬家後原本種著的作物不算，避免收成前把蜂箱搬來搬去。
//   - 產蜜：每 IntervalSeconds 產 HoneyPerInterval 罐，存量上限 Capacity，收成後放倉庫（天氣與周圍的花不影響；
//     2026-12-24 起等級越高產越多、存越多，之前是不分等級每 12 小時 2 罐、存 10 罐）。
//   - 叮小偷：別人偷周圍格子時，防守設施都沒擋住的話，再有 StingBP 機率被叮跑。
//   - 2026-11-21 起各級價格、突變加成、叮小偷機率、搬家費、產蜜間隔與數量、存量上限都可在管理網站「設施與道具價格」調整
//     （game/upgrades），一律經這裡的函式讀取。降低等級數時，已超過的蜂箱以新的最高等級計算。
//   - 狀態存在 farm_tools（ToolCode）的 settings：不需要 Migration。蜂蜜與蜂蜜料理是新的物品代碼，
//     和新果醬一樣，有玩家取得後就不能切回 Python 版 Bot。
package beehive

import (
	"slices"
	"time"

	"farmgm/internal/game/upgrades"
)

const (
	ToolCode     = "beehive"
	UnlockLevel  = 3
	Honey        = "honey"   // 物品代碼（balance.Goods）
	Blocker      = "beehive" // steal_records.blocked_by（被蜜蜂叮跑時）
	FieldSlots   = 16        // 一塊農田的格數（4×4）
	FieldCols    = 4
	maxIntervals = 4 * 60 // 結算時最多往回算幾次，避免資料異常時數字溢位
)

// MaxLevel 目前的最高等級（預設 5 級）。
func MaxLevel() int { return len(upgrades.Current().BeehivePrices) }

// Price 放置（level = 1）或升到 level 的價格；超出範圍時是 0。
func Price(level int) int {
	p := upgrades.Current().BeehivePrices
	if level < 1 || level > len(p) {
		return 0
	}
	return p[level-1]
}

// levelValue 各級的數值（超過目前最高等級時以最高等級計算）。
func levelValue(list []int, level int) int {
	level = min(level, len(list))
	if level < 1 {
		return 0
	}
	return list[level-1]
}

// MutationBP 周圍作物的突變加成（萬分比）。
func MutationBP(level int) int { return levelValue(upgrades.Current().BeehiveMutationBP, level) }

// YieldPct 周圍作物的收成加成 %（2026-12-24）。
func YieldPct(level int) int { return levelValue(upgrades.Current().BeehiveYieldPct, level) }

// StingBP 叮跑小偷的機率（萬分比）。
func StingBP(level int) int { return levelValue(upgrades.Current().BeehiveStingBP, level) }

// MoveFee 搬家費。
func MoveFee() int { return upgrades.Current().BeehiveMoveFee }

// IntervalSeconds 每幾秒產一次蜂蜜。
func IntervalSeconds() int { return upgrades.Current().BeehiveHours * 3600 }

// HoneyPerInterval 這個等級每次產幾罐。
func HoneyPerInterval(level int) int {
	c := upgrades.Current()
	return c.BeehiveHoney + max(0, EffectiveLevel(level)-1)*c.BeehiveHoneyStep
}

// Capacity 這個等級的存量上限（每個蜂箱）。
func Capacity(level int) int {
	c := upgrades.Current()
	return c.BeehiveCapacity + max(0, EffectiveLevel(level)-1)*c.BeehiveCapacityStep
}

// EffectiveLevel 計算效果用的等級（不超過目前的最高等級）。
func EffectiveLevel(level int) int { return min(level, MaxLevel()) }

// Neighbors 周圍 8 格的格子編號（1 起算；同一塊 4×4 農田內，不跨到另一塊）。不檢查格子是否存在。
func Neighbors(plot int) []int {
	if plot < 1 {
		return nil
	}
	k := plot - 1
	block, idx := k/FieldSlots, k%FieldSlots
	row, col := idx/FieldCols, idx%FieldCols
	var out []int
	for dr := -1; dr <= 1; dr++ {
		for dc := -1; dc <= 1; dc++ {
			r, c := row+dr, col+dc
			if (dr == 0 && dc == 0) || r < 0 || c < 0 || r >= FieldSlots/FieldCols || c >= FieldCols {
				continue
			}
			out = append(out, block*FieldSlots+r*FieldCols+c+1)
		}
	}
	return out
}

// IsNeighbor plot 是否在蜂箱 hive 的周圍 8 格。
func IsNeighbor(hive, plot int) bool { return slices.Contains(Neighbors(hive), plot) }

// State 一座農場的蜂箱（Plot 0 表示還沒放）。
type State struct {
	Plot  int
	Level int
	Honey int       // 存量
	Last  time.Time // 上次結算到的時間
	Since time.Time // 放在現在這一格的時間（2026-12-24 之前放的是零值）：之後種下的作物才有收成加成
}

// Capacity 這個蜂箱的存量上限。
func (s State) Capacity() int { return Capacity(s.Level) }

// Placed 已經放了蜂箱。
func (s State) Placed() bool { return s.Plot > 0 && s.Level >= 1 }

// Accrue 從 Last 結算到 now：每 IntervalSeconds 產 HoneyPerInterval 罐，存量不超過 Capacity。
// 存量滿了時 Last 直接推到 now（滿的期間不累積）。回傳這次增加的數量。
func (s *State) Accrue(now time.Time) int {
	if !s.Placed() {
		return 0
	}
	if s.Last.IsZero() || s.Last.After(now) {
		s.Last = now
		return 0
	}
	step := time.Duration(IntervalSeconds()) * time.Second
	capacity, per := Capacity(s.Level), HoneyPerInterval(s.Level)
	n := int(now.Sub(s.Last) / step)
	if n <= 0 {
		return 0
	}
	if n > maxIntervals {
		s.Last = now.Add(-time.Duration(maxIntervals) * step)
		n = maxIntervals
	}
	before := s.Honey
	// 舊規則（Lv.2、Lv.3 上限 20、30 罐）存下的超過 Capacity 的蜂蜜保留，收走之前不再增加
	s.Honey = max(s.Honey, min(capacity, s.Honey+n*per))
	if s.Honey >= capacity { // 存滿了：滿的期間不累積
		s.Last = now
	} else {
		s.Last = s.Last.Add(time.Duration(n) * step)
	}
	return max(0, s.Honey-before)
}

// FullAt 存滿的時間（沒有蜂箱或狀態不完整時 nil；已經滿了時是上次結算的時間）。提醒私訊用（2026-12-04）。
func (s State) FullAt() *time.Time {
	if !s.Placed() || s.Last.IsZero() {
		return nil
	}
	capacity, per := Capacity(s.Level), HoneyPerInterval(s.Level)
	if s.Honey >= capacity {
		t := s.Last
		return &t
	}
	if per <= 0 {
		return nil
	}
	need := (capacity - s.Honey + per - 1) / per
	t := s.Last.Add(time.Duration(need*IntervalSeconds()) * time.Second)
	return &t
}

// NextAt 下一次產蜜的時間（存量滿了或沒有蜂箱時為 nil）。
func (s State) NextAt() *time.Time {
	if !s.Placed() || s.Honey >= s.Capacity() {
		return nil
	}
	t := s.Last.Add(time.Duration(IntervalSeconds()) * time.Second)
	return &t
}

func num(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	}
	return 0
}

// Parse 讀出狀態；格式錯誤時當成沒有蜂箱。
func Parse(settings map[string]any) State {
	s := State{Plot: num(settings["plot"]), Level: num(settings["level"]), Honey: max(0, num(settings["honey"]))}
	for key, ptr := range map[string]*time.Time{"last": &s.Last, "since": &s.Since} {
		if raw, _ := settings[key].(string); raw != "" {
			if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
				*ptr = t
			}
		}
	}
	if s.Level < 1 || s.Level > upgrades.BeehiveLevelLimit || s.Plot < 1 { // 超過目前最高等級的保留（降低等級數時不會消失）
		return State{}
	}
	return s
}

// Encode 寫回 settings 的格式。
func (s State) Encode() map[string]any {
	out := map[string]any{"plot": s.Plot, "level": s.Level, "honey": s.Honey, "last": s.Last.UTC().Format(time.RFC3339Nano)}
	if !s.Since.IsZero() {
		out["since"] = s.Since.UTC().Format(time.RFC3339Nano)
	}
	return out
}

// ---------- 多個蜂箱（2026-12-06 使用者要求：第二塊農田也能放蜂箱） ----------
//
// 每塊農田（4×4）最多 1 個蜂箱，各自有等級、各自產蜜。授粉與叮小偷的效果不疊加：一格同時在兩個蜂箱的周圍時，
// 取效果比較高的那一個；兩個蜂箱合起來讓作用範圍變大。
// 存法：第一個蜂箱沿用 settings 頂層的 plot／level／honey／last（舊資料不用轉換、可以直接降回舊版程式，只是看不到第二個），
// 其他的放在 "more" 陣列。

// MoreKey 其他蜂箱在 settings 裡的鍵。
const MoreKey = "more"

// Field 格子在第幾塊農田（0 起算）。
func Field(plot int) int { return (plot - 1) / FieldSlots }

// Hives 一座農場已放置的蜂箱（依放置順序，第一個存在頂層）。
type Hives []State

// ParseAll 讀出所有蜂箱（格式錯誤、重複格子或同一塊農田的第二個都略過）。
func ParseAll(settings map[string]any) Hives {
	var out Hives
	add := func(s State) {
		if s.Placed() && out.InField(Field(s.Plot)) < 0 {
			out = append(out, s)
		}
	}
	add(Parse(settings))
	if more, ok := settings[MoreKey].([]any); ok {
		for _, raw := range more {
			if m, ok := raw.(map[string]any); ok {
				add(Parse(m))
			}
		}
	}
	return out
}

// Encode 寫回 settings 的格式（沒有蜂箱時是空物件）。
func (h Hives) Encode() map[string]any {
	if len(h) == 0 {
		return map[string]any{}
	}
	out := h[0].Encode()
	if len(h) > 1 {
		more := make([]any, 0, len(h)-1)
		for _, s := range h[1:] {
			more = append(more, s.Encode())
		}
		out[MoreKey] = more
	}
	return out
}

// InField 第 field 塊農田的蜂箱在 h 的位置（-1 = 沒有）。
func (h Hives) InField(field int) int {
	return slices.IndexFunc(h, func(s State) bool { return Field(s.Plot) == field })
}

// At 放在 plot 的蜂箱在 h 的位置（-1 = 沒有）。
func (h Hives) At(plot int) int {
	return slices.IndexFunc(h, func(s State) bool { return s.Plot == plot })
}

// Plots 所有蜂箱所在的格子（這些格子不能種植）。
func (h Hives) Plots() []int {
	out := make([]int, len(h))
	for i, s := range h {
		out[i] = s.Plot
	}
	return out
}

// bestAt plot 周圍有蜂箱時，各蜂箱 f(等級) 的最大值（效果不疊加）；沒有蜂箱照顧到時是 0。
func (h Hives) bestAt(plot int, f func(int) int) int {
	best := 0
	for _, s := range h {
		if IsNeighbor(s.Plot, plot) {
			best = max(best, f(s.Level))
		}
	}
	return best
}

// MutationBPAt plot 種下的作物得到的突變加成（萬分比）。
func (h Hives) MutationBPAt(plot int) int { return h.bestAt(plot, MutationBP) }

// YieldPctAt plot 的作物（planted 種下）收成時的加成 %：只算種下之前就放在那裡的蜂箱，多個時取較高的。
func (h Hives) YieldPctAt(plot int, planted time.Time) int {
	best := 0
	for _, s := range h {
		if IsNeighbor(s.Plot, plot) && !planted.Before(s.Since) {
			best = max(best, YieldPct(s.Level))
		}
	}
	return best
}

// StingBPAt 偷 plot 時被叮跑的機率（萬分比）。
func (h Hives) StingBPAt(plot int) int { return h.bestAt(plot, StingBP) }

// Covered 周圍有蜂箱的格子（依編號排序、不重複；不檢查格子是否存在）。
func (h Hives) Covered() []int {
	var out []int
	for _, s := range h {
		out = append(out, Neighbors(s.Plot)...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// FullAt 最早存滿的那個蜂箱的時間（提醒私訊用；沒有蜂箱時 nil）。
func (h Hives) FullAt() *time.Time {
	var best *time.Time
	for _, s := range h {
		if t := s.FullAt(); t != nil && (best == nil || t.Before(*best)) {
			best = t
		}
	}
	return best
}
