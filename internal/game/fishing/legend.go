package fishing

// 🌠 傳說海域與深海的魚群動向（Go 版新增，2026-12-28 使用者要求，設計見「傳說海域_流程圖.md」）。
//
// - 👁️ 魚影：拋竿前先看到大小（稀有度）。三種釣法沒有對錯，各有 10 種魚，差別在 🌌 星光：釣上來時亮起來賣更貴，
//   暗下去就便宜（機率與倍數在 game/boat 的 Bet）。畫面不寫「賭、中獎」，用星光的說法（2026-12-28 使用者要求）。
// - 🌀 換層：稀有以上的魚拉到一半會游到別的地方，三種跟法都算 1 下，沒有對錯；🎈 穩、⚓ 碰運氣、🎣 最刺激。
// - ✨ 絕招：每條魚 1 次（傳說魚 2 次）：🎈 順浪、⚓ 定錨、🎣 連抽。
// - 🐟 深海的魚群動向：從出發開始每幾分鐘換一次，跟著換釣法比較划算（加成在 game/boat）。

import (
	"slices"
	"time"
)

// ---------- 魚影 ----------

// HomeMethod 傳說海域的魚用哪種釣法釣得到：上層浮釣、底層底釣、中層路亞。
func HomeMethod(layer string) string {
	switch layer {
	case "top":
		return MethodFloat
	case "bottom":
		return MethodBottom
	}
	return MethodLure
}

// ShadowSizes 魚影的大小（看得出稀有度）。
var ShadowSizes = map[string]string{"common": "小型", "rare": "中型", "epic": "大型", "legendary": "巨大"}

var (
	// BetNames 傳說海域的三種釣法（釣法 → 按鈕文字）。
	BetNames = map[string]string{MethodFloat: "🎈 隨波輕漂", MethodBottom: "⚓ 沉入星溝", MethodLure: "🎣 追逐極光"}
	// StarHints 拋竿前的說明，後面接魚價的範圍。
	StarHints = map[string]string{MethodFloat: "星光平穩", MethodBottom: "星光忽明忽暗", MethodLure: "極光難得一見"}
	// StarBright、StarDim 釣上來時星光亮起來、暗下去（%s 是魚價的倍數）。
	StarBright = map[string]string{
		MethodFloat:  "🌟 **星光亮了起來！** 魚價 ×%s",
		MethodBottom: "🌟 **星光亮了起來！** 魚鱗閃閃發亮，魚價 ×%s",
		MethodLure:   "🌌 **極光灑滿海面！** 整條魚都在發光，魚價 ×%s",
	}
	StarDim = map[string]string{
		MethodFloat:  "🌫️ 星光暗了下去，魚價 ×%s",
		MethodBottom: "🌫️ 星光暗了下去，魚價 ×%s",
		MethodLure:   "🌫️ 極光沒有出現，魚價 ×%s",
	}
)

// ---------- 換層 ----------

// 換層的三種跟法：都算拉到 1 下，不會失誤。
const (
	ShiftRise   = "rise"   // 提竿：張力回到最低，接下來 ShiftCalmTurns 回合魚很平靜
	ShiftSink   = "sink"   // 沉竿：有機會品相 +ShiftStars
	ShiftTwitch = "twitch" // 抽竿：有機會一路拉到最後 1 下，不然線緊一點
)

const (
	ShiftCalmTurns = 2  // 提竿之後魚平靜幾回合
	ShiftStarOdds  = 50 // 沉竿：沾到星光的機率 %
	ShiftStars     = 2
	ShiftDashOdds  = 30 // 抽竿：一路拉到最後 1 下的機率 %
	ShiftTense     = 10 // 抽竿沒成功時張力增加（不會因此斷線）
	// shiftKeep 至少還剩幾下才會換層：換完之後一定還留 1 下可以收尾。
	shiftKeep = 3
)

var (
	ShiftActions = []string{ShiftRise, ShiftSink, ShiftTwitch}
	ShiftNames   = map[string]string{ShiftRise: "提竿", ShiftSink: "沉竿", ShiftTwitch: "抽竿"}
	ShiftEmoji   = map[string]string{ShiftRise: "🎈", ShiftSink: "⚓", ShiftTwitch: "🎣"}
	ShiftHints   = map[string]string{ShiftRise: "線放鬆，魚安靜 2 回合", ShiftSink: "一半機會品相 +2 ⭐", ShiftTwitch: "有機會一路拉到最後 1 下，不然線會緊一點"}
	// ShiftResult 跟上去的結果；ShiftMiss 沒碰上好運時（一樣算拉到 1 下）。
	ShiftResult = map[string]string{
		ShiftRise:   "🎈 你把竿子輕輕提起，線鬆了，魚也跟著安靜下來。",
		ShiftSink:   "⚓ 線沉進星光裡，魚鱗沾得閃閃發亮！品相 +2 ⭐",
		ShiftTwitch: "🎣 你順著牠的方向一抽，一路拉到船邊！",
	}
	ShiftMiss = map[string]string{
		ShiftSink:   "⚓ 線慢慢沉下去，這次沒有沾到星光。",
		ShiftTwitch: "🎣 牠猛地一甩，線繃緊了一點。",
	}
	// ShiftScenes 魚游到哪裡：只是風景，和選哪一種跟法無關；同一條魚不會連續兩次一樣。
	ShiftScenes = []string{
		"牠衝破海面，船的四周全是倒映的星星",
		"牠鑽進發光的海溝，線軸轉個不停",
		"牠繞進會發亮的珊瑚林，光點一顆顆亮起來",
		"牠混進一大群銀色小魚，整片海都在閃",
		"牠游進緩緩轉動的星渦，船也跟著轉了一圈",
		"牠順著月光的水道，越游越遠",
		"牠從沉船的桅杆中間穿過去，船艙的燈還亮著",
		"牠躲進一長串往上冒的泡泡裡，只看得到影子",
	}
	// ShiftCount 各稀有度換幾次地方。
	ShiftCount = map[string]int{"common": 0, "rare": 1, "epic": 1, "legendary": 2}
)

// pickShifts 決定拉到第幾下時換層（n <= 0 時不用亂數，其他釣點的結果和以前一樣）。
func pickShifts(need, n int, rng RNG) []int {
	var spots, out []int
	for i := 1; n > 0 && i <= need-shiftKeep; i++ {
		spots = append(spots, i)
	}
	for ; n > 0 && len(spots) > 0; n-- {
		i := min(len(spots)-1, int(rng()*float64(len(spots))))
		out = append(out, spots[i])
		spots = slices.Delete(spots, i, i+1)
	}
	slices.Sort(out)
	return out
}

// startShift 拉到該換層的進度時換地方，回傳有沒有換；纏線、出招時等結束再換，快拉完了就不換。
func (s *State) startShift(rng RNG) bool {
	if len(s.ShiftAt) == 0 || s.ShiftAt[0] > s.Progress || s.CoilTwice || s.Move != "" {
		return false
	}
	s.ShiftAt = s.ShiftAt[1:]
	if PullsLeft(*s) < shiftKeep {
		return false
	}
	n := len(ShiftScenes)
	if s.LastShift == 0 {
		s.Shift = 1 + min(n-1, int(rng()*float64(n)))
	} else { // 跳過上一個地方
		s.Shift = 1 + (s.LastShift+min(n-2, int(rng()*float64(n-1))))%n
	}
	s.LastShift = s.Shift
	return true
}

// follow 跟著魚換地方：三種跟法都算 1 下，不會失誤也不會斷線。
func (s *State) follow(action string, rng RNG) string {
	s.Shift, s.ReelStreak = 0, 0
	s.Progress++
	switch {
	case action == ShiftRise:
		s.Tension, s.CalmLeft = min(s.Tension, StartTension), max(s.CalmLeft, ShiftCalmTurns)
	case action == ShiftSink && rng()*100 < ShiftStarOdds:
		s.Gift += ShiftStars
	case action == ShiftTwitch && rng()*100 < ShiftDashOdds: // 剩下的竄動也一起跳過
		s.Progress, s.DodgeAt = max(s.Progress, s.Need-1), []int{}
	case action == ShiftTwitch:
		s.Tension = max(s.Tension, min(s.Tension+ShiftTense, s.MaxTension-ShiftTense))
		return ShiftMiss[action]
	default:
		return ShiftMiss[action]
	}
	return ShiftResult[action]
}

// ShiftText 魚換到哪裡（沒有換層時是 ""）。
func (s State) ShiftText() string {
	if s.Shift < 1 || s.Shift > len(ShiftScenes) {
		return ""
	}
	return ShiftScenes[s.Shift-1]
}

// FinalStars 釣上來的品相：失誤與張力算出來的 stars，加上收尾和換層時沉竿的加成。
func (s State) FinalStars(stars int) int {
	return min(3, FinishStars(stars, s.Finish)+s.Gift)
}

// ---------- 絕招 ----------

// ActionSkill 拉扯時使用絕招。
const ActionSkill = "skill"

// AnchorTurns 定錨：這回合之外，接下來幾回合魚也很平靜。
const AnchorTurns = 2

var (
	SkillNames = map[string]string{MethodFloat: "順浪", MethodBottom: "定錨", MethodLure: "連抽"}
	SkillHints = map[string]string{
		MethodFloat:  "張力回到最低，再收 1 下",
		MethodBottom: "接下來 3 回合魚都很平靜",
		MethodLure:   "收線 1 次算 2 下",
	}
	// SkillResult 用了絕招的結果。
	SkillResult = map[string]string{
		MethodFloat:  "🌊 順浪！線一鬆，順勢收了 1 下。",
		MethodBottom: "⚓ 定錨！接下來 3 回合魚都很平靜。",
		MethodLure:   "🎣 連抽！一口氣收了 2 下。",
	}
)

// SkillUses 這條魚能用幾次絕招：傳說魚 2 次，其他 1 次。
func SkillUses(rarity string) int {
	if rarity == "legendary" {
		return 2
	}
	return 1
}

// CanSkill 現在能不能用絕招：魚正在竄動、換層、出招，或只剩最後 1 下時不行（連抽會留下最後 1 下，照樣可以收尾）。
func (s State) CanSkill() bool {
	keep := 1
	if s.Method == MethodLure {
		keep = 2
	}
	return s.Skills > 0 && s.Shift == 0 && s.CalmLeft == 0 && s.Dodge == nil && s.Move == "" && !s.CoilTwice && PullsLeft(s) > keep
}

// anchor 定錨：不花回合（無故脫鉤的回合跟著往後延），魚平靜下來。
func (s *State) anchor() {
	s.Intent, s.CalmLeft, s.Inked = "calm", AnchorTurns, false
	s.delaySlip()
	s.Last = &Last{Action: ActionSkill, Intent: "calm", Text: SkillResult[MethodBottom]}
}

// delaySlip 這回合不算在無故脫鉤的回合裡（定錨、換層）。
func (s *State) delaySlip() {
	if s.SlipTurn != nil {
		t := *s.SlipTurn + 1
		s.SlipTurn = &t
	}
}

// ---------- 魚群動向（海岸、外海、深海；數值在 game/boat/school.go） ----------

// SchoolText 魚群在哪裡（適合的釣法 → 畫面文字）；深海沒有上層的魚，浮釣是懸在中層（SchoolWhere）。
var SchoolText = map[string]string{MethodFloat: "浮在水面附近", MethodBottom: "沉在海底", MethodLure: "正在追獵物"}

// abyssMid 深海適合懸浮釣的魚群。
const abyssMid = "懸在中層"

// SchoolWhere 這個釣點的魚群在哪裡。
func SchoolWhere(spot int, method string) string {
	if spot == SpotAbyss && method == MethodFloat {
		return abyssMid
	}
	return SchoolText[method]
}

// SchoolAt 現在的魚群動向（適合的釣法）和下一次換地方的時間。只看 start（出航是出發時間、海岸是當天 00:00），所以大家看到的都一樣；不會連續兩次相同。
func SchoolAt(start, now time.Time, every time.Duration) (string, time.Time) {
	n := 0
	if every > 0 && now.After(start) {
		n = int(now.Sub(start) / every)
	}
	seed := uint64(start.UnixMilli())
	at := int(mix(seed) % uint64(len(Methods)))
	for i := 1; i <= n; i++ {
		at = (at + 1 + int(mix(seed+uint64(i))%uint64(len(Methods)-1))) % len(Methods)
	}
	return Methods[at], start.Add(time.Duration(n+1) * every)
}

// mix 把種子打散（splitmix64）。
func mix(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}
