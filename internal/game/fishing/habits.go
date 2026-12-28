package fishing

// 魚的習性（2026-12-21 釣魚深化 v9，第 6 批）：浮標判讀（試探）、魚的個性招式、巨物。
//
// - 浮標判讀：等上鉤的時間裡魚會先「試探」0～4 次（依咬法），試探時拉竿會嚇跑魚；試探都在原本的等待時間內，不會讓等待變長。
// - 個性招式：拉扯中依個性出招，招式**取代**一般的回合（照提示做就算 1 下），不會多加回合；
//   只有 🐟 群游 少 1 下、🐢 笨重 多 2 下、🦈 翻滾 多竄 2 次。
// - 招式和試探另外用「習性亂數」（Habit.Rng），不影響原本拉扯的亂數順序。

import "slices"

// 招式代碼（State.Move）。
const (
	MoveBurrow = "burrow" // 🪨 鑽洞：只能等待，收線張力 ×2
	MoveDash   = "dash"   // 🚀 連續衝刺：等待或放線
	MoveJump   = "jump"   // 🐬 跳出水面：一定要放線，否則魚鉤被甩掉
	MoveCoil   = "coil"   // 🌀 纏線：往同一邊再壓一次，壓錯張力加倍
	MoveInk    = "ink"    // 🖤 噴墨：這一回合看不到魚的動作提示
)

// MoveTempers 會出招的個性（依序對應管理網站的「招式機率」）。纏繞不用機率：每次竄動都要連壓 2 次。
var MoveTempers = []string{"burrow", "dash", "jump", "ink"}

// MoveText 招式提示（拉扯畫面最下面一行，直接寫該按什麼）。
var MoveText = map[string]string{
	MoveBurrow: "🪨 鑽進礁石了！⭐ 只能按「⏳ 等待」把牠等出來，收線張力 ×2",
	MoveDash:   "🚀 連續衝刺！⭐ 按「⏳ 等待」或「↩️ 放線」，衝完再收",
	MoveJump:   "🐬 跳出水面！⭐ 一定要按「↩️ 放線」，收線或等待會被甩掉",
	MoveCoil:   "🌀 纏線！⭐ 往同一邊再壓一次，壓錯張力加倍",
}

// InkText 噴墨那一回合取代魚的動作提示。
const InkText = "🖤 噴墨！看不清楚魚在做什麼…不確定就按「⏳ 等待」"

const (
	BurrowTurns   = 2 // 鑽洞吸住幾回合
	JumpPenalty   = "🐬 魚跳出水面甩頭，把魚鉤甩掉了！"
	SchoolPulls   = -1 // 群游少拉 1 下
	HeavyPulls    = 2  // 笨重多拉 2 下
	RollDodges    = 2  // 翻滾多竄 2 次
	HeavySurgePct = 50 // 笨重的衝刺、強力衝刺機率 ×50%
)

// DashTurns 連續衝刺幾回合（最少、最多）。
var DashTurns = [2]int{2, 3}

// MoveConfig 招式設定（管理網站「釣魚深化」可調）。
type MoveConfig struct {
	Pct map[string]int // 每回合出招機率（%）：鑽洞、衝刺、跳躍、噴墨
	Max int            // 一場拉扯最多出招幾次
}

// DefaultMoves 預設的招式機率。
func DefaultMoves() MoveConfig {
	return MoveConfig{Pct: map[string]int{MoveBurrow: 20, MoveDash: 20, MoveJump: 15, MoveInk: 20}, Max: 2}
}

// Habit 拉扯時的習性：招式用的亂數與設定。nil 表示沒有招式（舊的拉扯、模擬）。
type Habit struct {
	Rng   RNG
	Moves MoveConfig
}

// TemperOpts 個性對「要拉幾下」「竄幾次」的影響。
func TemperOpts(temper string) (pulls, dodges int) {
	switch temper {
	case "school":
		return SchoolPulls, 0
	case "heavy":
		return HeavyPulls, 0
	case "roll":
		return 0, RollDodges
	}
	return 0, 0
}

// temperDiff 笨重的魚很少衝刺。
func temperDiff(diff Difficulty, temper string) Difficulty {
	if temper == "heavy" {
		diff.SurgePct = diff.SurgePct * HeavySurgePct / 100
		diff.StrongPct = diff.StrongPct * HeavySurgePct / 100
	}
	return diff
}

// pendingDodge 這個進度（或之前被招式跳過的進度）還有沒有壓過的竄動。
func pendingDodge(s State) bool {
	return slices.ContainsFunc(s.DodgeAt, func(x int) bool { return x <= s.Progress })
}

// MoveHint 拉扯畫面的招式提示（沒有招式時回傳 ""）。
func (s State) MoveHint() string {
	if s.CoilTwice {
		return MoveText[MoveCoil]
	}
	return MoveText[s.Move]
}

// rollMove 這一回合結束後要不要出招（只在沒有竄動、沒有招式進行中時）。
func rollMove(s *State, h *Habit) {
	if h == nil || h.Rng == nil || s.Move != "" || s.Shift > 0 || s.Dodge != nil || s.CoilTwice || s.Moves >= h.Moves.Max || PullsLeft(*s) <= 0 {
		return
	}
	pct := h.Moves.Pct[s.Temper]
	if pct <= 0 || h.Rng()*100 >= float64(pct) {
		return
	}
	s.Moves++
	switch s.Temper {
	case MoveBurrow:
		s.Move, s.MoveLeft = MoveBurrow, BurrowTurns
	case MoveDash:
		s.Move, s.MoveLeft = MoveDash, DashTurns[0]+min(DashTurns[1]-DashTurns[0], int(h.Rng()*float64(DashTurns[1]-DashTurns[0]+1)))
		s.Intent = "surge"
	case MoveJump:
		s.Move, s.MoveLeft = MoveJump, 1
	case MoveInk:
		s.Inked = true
	}
}

// ---------- 浮標判讀 ----------

// BiteNibbles 各咬法的試探次數（最少、最多）。
var BiteNibbles = map[string][2]int{"strike": {0, 0}, "nibble": {1, 3}, "wary": {2, 4}, "drag": {1, 1}}

const (
	DragReactSeconds = 2.0 // 慢慢拖走：反應時間 +2 秒
	NibbleGapSeconds = 1.2 // 兩次試探至少隔幾秒
	MaxScares        = 2   // 同一竿被嚇跑幾次魚就走了
)

// NibbleTimes 試探發生在拋竿後的第幾秒（都在原本的等待時間 wait 之內）。很警戒的魚試探都在前 60%，真咬前會停比較久。
func NibbleTimes(bite string, wait float64, rng RNG) []float64 {
	r, ok := BiteNibbles[bite]
	if !ok || r[1] == 0 || wait < 3 {
		return nil
	}
	n := r[0] + min(r[1]-r[0], int(rng()*float64(r[1]-r[0]+1)))
	low, high := 0.15*wait, 0.85*wait
	if bite == "wary" {
		low, high = 0.1*wait, 0.6*wait
	}
	high = min(high, wait-1.5)
	times := make([]float64, 0, n)
	for range n {
		times = append(times, low+(high-low)*rng())
	}
	slices.Sort(times)
	out := times[:0]
	for _, t := range times { // 太接近的試探合併成一次（畫面才看得出來是新的一次）
		if len(out) == 0 || t-out[len(out)-1] >= NibbleGapSeconds {
			out = append(out, t)
		}
	}
	return out
}

// NibbleText 浮標試探的畫面（浮釣看浮標；底釣、路亞在第 7 批）。
func NibbleText(n int) string {
	if n <= 1 {
		return "🎐 浮標動了一下…（還沒咬住，先別拉！）"
	}
	return "🎐 浮標又動了一下…（還沒咬住，先別拉！）"
}

// BiteText 真的咬了的畫面。
func BiteText(bite string) string {
	if bite == "drag" {
		return "🐢 浮標慢慢被拖走了！"
	}
	return "🔻 浮標沉下去了！"
}

// ---------- 巨物 ----------

// GiantWeight 巨物的重量：最大重量 × pct（pct 在 low～high 之間）。
func GiantWeight(maxG, lowPct, highPct int, rng RNG) int {
	pct := float64(lowPct) + float64(highPct-lowPct)*rng()
	return max(maxG, int(float64(maxG)*pct/100))
}

// GiantText 巨物上鉤的提示。
const GiantText = "🐋 巨物上鉤了！多拉幾下，穩穩收"
