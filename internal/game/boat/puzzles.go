package boat

// 🧠 傳說海域的謎題（2026-12-28 使用者要求「傳說海域可以動腦選」）：遭遇的一種，只在傳說海域出現。
// 題目由種子產生（每次都不同），每一題都保證只有一個答案；漁船狀態只存種子，畫面和對答案用同一個函式算出來。

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
)

// PuzzleLine 題目的一行：Format 要翻譯，字串參數也要翻譯，數字直接代入。
type PuzzleLine struct {
	Format string
	Args   []any
}

// Puzzle 一題。
type Puzzle struct {
	Lines   []PuzzleLine
	Choices []EncounterChoice
	Answer  string // 正確選項的代碼（只留在後端）
}

// AnswerName 正確選項的名稱（答錯時告訴玩家）。
func (p Puzzle) AnswerName() string {
	for _, c := range p.Choices {
		if c.Code == p.Answer {
			return c.Name
		}
	}
	return ""
}

var puzzleMakers = map[string]func(*rand.Rand) Puzzle{
	EnChests: chestPuzzle, EnGate: gatePuzzle, EnScale: scalePuzzle, EnWhale: whalePuzzle, EnGhost: ghostPuzzle,
}

// IsPuzzle 這種遭遇是謎題。
func IsPuzzle(code string) bool { return puzzleMakers[code] != nil }

// NewPuzzle 用種子產生一題；不是謎題時是空的。
func NewPuzzle(code string, seed uint32) Puzzle {
	mk := puzzleMakers[code]
	if mk == nil {
		return Puzzle{}
	}
	return mk(rand.New(rand.NewPCG(uint64(seed), 1228)))
}

func between(r *rand.Rand, lo, hi int) int { return lo + r.IntN(hi-lo+1) }

// chestPuzzle 🗝️ 會說話的寶箱：三句話只有 1 句是真的（或只有 1 句是假的），推理寶物在哪。
func chestPuzzle(r *rand.Rand) Puzzle {
	codes := []string{"left", "middle", "right"}
	names := []string{"左邊", "中間", "右邊"}
	for {
		var target [3]int
		var deny [3]bool // 「不在」
		for i := range 3 {
			target[i], deny[i] = r.IntN(3), r.IntN(2) == 0
		}
		if target[0] == target[1] && target[1] == target[2] { // 三句都在講同一個箱子：太無聊
			continue
		}
		want, rule := 1, "**只有 1 個寶箱說真話**，寶物在哪裡？"
		if r.IntN(2) == 0 {
			want, rule = 2, "**只有 1 個寶箱說謊**，寶物在哪裡？"
		}
		var at []int // 符合規則的位置
		for loc := range 3 {
			truths := 0
			for i := range 3 {
				if (target[i] == loc) != deny[i] {
					truths++
				}
			}
			if truths == want {
				at = append(at, loc)
			}
		}
		if len(at) != 1 {
			continue
		}
		p := Puzzle{Choices: EncounterChoices(EnCrates), Answer: codes[at[0]]}
		for i, format := range []string{"⬅️ 左邊說「%s」", "⬆️ 中間說「%s」", "➡️ 右邊說「%s」"} {
			say := "寶物在" + names[target[i]]
			switch {
			case target[i] == i && deny[i]:
				say = "寶物不在我這裡"
			case target[i] == i:
				say = "寶物在我這裡"
			case deny[i]:
				say = "寶物不在" + names[target[i]]
			}
			p.Lines = append(p.Lines, PuzzleLine{format, []any{say}})
		}
		p.Lines = append(p.Lines, PuzzleLine{Format: rule})
		return p
	}
}

// gatePuzzle 🗿 石門的密碼：找出數字的規律，選下一個。
func gatePuzzle(r *rand.Rand) Puzzle {
	seq := []int{between(r, 2, 9)}
	last := func() int { return seq[len(seq)-1] }
	var next func(i int) int // 第 i 個數字（從 1 開始）
	switch r.IntN(6) {
	case 0: // 每次加一樣多
		d := between(r, 3, 12)
		next = func(int) int { return last() + d }
	case 1: // 每次乘一樣多
		seq[0] = between(r, 1, 4)
		m := between(r, 2, 3)
		next = func(int) int { return last() * m }
	case 2: // 加的數字越來越大
		d, step := between(r, 1, 4), between(r, 1, 3)
		next = func(i int) int { return last() + d + step*(i-1) }
	case 3: // 前兩個相加
		seq = append(seq, seq[0]+between(r, 1, 5))
		next = func(int) int { return last() + seq[len(seq)-2] }
	case 4: // 加一次、減一次
		up, down := between(r, 6, 12), between(r, 1, 4)
		next = func(i int) int {
			if i%2 == 1 {
				return last() + up
			}
			return last() - down
		}
	default: // 乘 2 再加 1
		next = func(int) int { return last()*2 + 1 }
	}
	for len(seq) < 6 {
		seq = append(seq, next(len(seq)))
	}
	shown, answer := seq[:5], seq[5]
	options := []int{answer}
	for _, wrong := range []int{shown[4]*2 - shown[3], answer + between(r, 1, 3), answer - between(r, 1, 3), answer + 5} { // 第一個是「照最後一次的差」的陷阱
		if len(options) < 3 && wrong > 0 && !slices.Contains(options, wrong) {
			options = append(options, wrong)
		}
	}
	r.Shuffle(len(options), func(i, j int) { options[i], options[j] = options[j], options[i] })
	p := Puzzle{Lines: []PuzzleLine{{"石門上刻著一串數字，下一個是什麼？\n**%s, ❓**", []any{joinInts(shown)}}}}
	for i, n := range options {
		code := string(rune('a' + i))
		p.Choices = append(p.Choices, EncounterChoice{Code: code, Name: strconv.Itoa(n)})
		if n == answer {
			p.Answer = code
		}
	}
	return p
}

func joinInts(ns []int) string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = strconv.Itoa(n)
	}
	return strings.Join(out, ", ")
}

// scaleItems 天秤上的東西。
var scaleItems = []string{"🦀 螃蟹", "⭐ 海星", "🐚 貝殼", "🐡 河豚", "🦐 蝦子"}

// scalePuzzle ⚖️ 海神的天秤：4 樣東西、3 個比較，排出順序。
func scalePuzzle(r *rand.Rand) Puzzle {
	var order []string // 由重到輕
	for _, i := range r.Perm(len(scaleItems))[:4] {
		order = append(order, scaleItems[i])
	}
	var p Puzzle
	for _, i := range r.Perm(3) {
		if r.IntN(2) == 0 {
			p.Lines = append(p.Lines, PuzzleLine{"⚖️ %s 比 %s 重", []any{order[i], order[i+1]}})
		} else {
			p.Lines = append(p.Lines, PuzzleLine{"⚖️ %s 比 %s 輕", []any{order[i+1], order[i]}})
		}
	}
	at := r.IntN(4)
	p.Lines = append(p.Lines, PuzzleLine{Format: []string{"**哪一個最重？**", "**哪一個第二重？**", "**哪一個第二輕？**", "**哪一個最輕？**"}[at]})
	for n, i := range r.Perm(4) {
		code := string(rune('a' + n))
		p.Choices = append(p.Choices, EncounterChoice{Code: code, Name: order[i]})
		if i == at {
			p.Answer = code
		}
	}
	return p
}

var whaleNotes = []string{"🔴", "🟡", "🔵"}

// whalePuzzle 🐋 鯨魚的歌：同一段一直重複，找出下一個音。
func whalePuzzle(r *rand.Rand) Puzzle {
	for {
		period := between(r, 3, 5)
		song := make([]int, period)
		for i := range song {
			song[i] = r.IntN(3)
		}
		shown := make([]int, 2*period+r.IntN(period))
		for i := range shown {
			shown[i] = song[i%period]
		}
		next, ok := repeatNext(shown)
		if !ok || next != song[len(shown)%period] {
			continue
		}
		var b strings.Builder
		for _, n := range shown {
			b.WriteString(whaleNotes[n])
		}
		return Puzzle{Lines: []PuzzleLine{{"鯨魚一直重複同一段歌，下一個音是什麼？\n%s❓", []any{b.String()}}}, Answer: string(rune('a' + next)),
			Choices: []EncounterChoice{{"a", "🔴", "紅色的音"}, {"b", "🟡", "黃色的音"}, {"c", "🔵", "藍色的音"}}}
	}
}

// repeatNext 所有說得通的重複長度（至少重複 2 次）都指向同一個音時，回傳那個音；整首同一個音、或有兩種答案時是 false。
func repeatNext(shown []int) (int, bool) {
	next := -1
	for p := 1; p <= len(shown)/2; p++ {
		same := true
		for i := p; i < len(shown); i++ {
			same = same && shown[i] == shown[i-p]
		}
		if !same {
			continue
		}
		if p < 3 { // 太簡單
			return 0, false
		}
		if n := shown[len(shown)-p]; next >= 0 && n != next {
			return 0, false
		} else {
			next = n
		}
	}
	return next, next >= 0
}

// ghostPuzzle 👻 幽靈船長的珍珠：三袋裡挑單價最低的；總價最便宜的那袋一定不是答案。
func ghostPuzzle(r *rand.Rand) Puzzle {
	for {
		var count, unit, price [3]int
		best, cheap := 0, 0
		for i := range 3 {
			count[i], unit[i] = between(r, 2, 9), 5*between(r, 8, 24)
			price[i] = count[i] * unit[i]
			if unit[i] < unit[best] {
				best = i
			}
			if price[i] < price[cheap] {
				cheap = i
			}
		}
		if best == cheap || count[0] == count[1] || count[1] == count[2] || count[0] == count[2] ||
			unit[0] == unit[1] || unit[1] == unit[2] || unit[0] == unit[2] {
			continue
		}
		p := Puzzle{Answer: string(rune('a' + best)),
			Choices: []EncounterChoice{{"a", "1️⃣", "第 1 袋"}, {"b", "2️⃣", "第 2 袋"}, {"c", "3️⃣", "第 3 袋"}}}
		for i, format := range []string{"1️⃣ %d 顆珍珠賣 %d 金幣", "2️⃣ %d 顆珍珠賣 %d 金幣", "3️⃣ %d 顆珍珠賣 %d 金幣"} {
			p.Lines = append(p.Lines, PuzzleLine{format, []any{count[i], price[i]}})
		}
		p.Lines = append(p.Lines, PuzzleLine{Format: "**每顆算起來，哪一袋最便宜？**"})
		return p
	}
}
