package boat

// 🧠 謎題（2026-12-28）：不看出題程式，只看玩家看到的文字自己解一次，確認每一題都只有一個答案，而且和後端的答案一樣。

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const puzzleSeeds = 5_000

// eachPuzzle 每個種子出一題，檢查共同規則；solve 只能用題目的文字，回傳所有說得通的答案（選項名稱）。
func eachPuzzle(t *testing.T, code string, solve func(p Puzzle) []string) {
	t.Helper()
	position, seen := map[string]int{}, map[string]bool{}
	for seed := range uint32(puzzleSeeds) {
		p := NewPuzzle(code, seed)
		names := []string{}
		for _, c := range p.Choices {
			if c.Code == "" || c.Name == "" || slices.Contains(names, c.Name) {
				t.Fatalf("%s %d：選項重複或空白 %+v", code, seed, p.Choices)
			}
			names = append(names, c.Name)
		}
		if len(names) < 3 || len(names) > 4 || p.AnswerName() == "" {
			t.Fatalf("%s %d：%+v", code, seed, p)
		}
		if got := solve(p); len(got) != 1 || got[0] != p.AnswerName() {
			t.Fatalf("%s %d：自己解出 %v，後端答案 %s\n%+v", code, seed, got, p.AnswerName(), p.Lines)
		}
		if again := NewPuzzle(code, seed); fmt.Sprint(again) != fmt.Sprint(p) {
			t.Fatal("同一個種子要是同一題", code, seed)
		}
		position[p.Answer]++
		seen[fmt.Sprint(p.Lines)] = true
	}
	for c, n := range position { // 不能靠一直按同一顆
		if share := float64(n) / puzzleSeeds; share > 1.35/float64(len(NewPuzzle(code, 0).Choices)) {
			t.Errorf("%s：答案太常是 %s（%.0f%%）", code, c, share*100)
		}
	}
	if len(seen) < 100 {
		t.Errorf("%s：只有 %d 種題目", code, len(seen))
	}
	t.Logf("%s：%d 種題目，答案位置 %v", code, len(seen), position)
}

func text(l PuzzleLine) string { return fmt.Sprintf(l.Format, l.Args...) }

func TestChestPuzzle(t *testing.T) {
	sides := []string{"左邊", "中間", "右邊"}
	eachPuzzle(t, EnChests, func(p Puzzle) (out []string) {
		want := 1
		if strings.Contains(text(p.Lines[3]), "說謊") {
			want = 2
		}
		for loc := range 3 {
			truths := 0
			for i := range 3 {
				say := text(p.Lines[i])
				_, claim, _ := strings.Cut(say, "「")
				at := i // 「在我這裡」
				for j, s := range sides {
					if strings.Contains(claim, s) {
						at = j
					}
				}
				if (at == loc) != strings.Contains(claim, "不在") {
					truths++
				}
			}
			if truths == want {
				out = append(out, sides[loc]+"的箱子")
			}
		}
		return out
	})
}

func TestGatePuzzle(t *testing.T) {
	eachPuzzle(t, EnGate, func(p Puzzle) (out []string) {
		var s [5]int
		numbers := strings.Split(p.Lines[0].Args[0].(string), ", ")
		for i, n := range numbers {
			if _, err := fmt.Sscan(n, &s[i]); err != nil {
				t.Fatal(err)
			}
		}
		d := [4]int{s[1] - s[0], s[2] - s[1], s[3] - s[2], s[4] - s[3]}
		var fits []int // 說得通的下一個數字
		if d[0] == d[1] && d[1] == d[2] && d[2] == d[3] {
			fits = append(fits, s[4]+d[0])
		}
		if s[1]*s[1] == s[0]*s[2] && s[2]*s[2] == s[1]*s[3] && s[3]*s[3] == s[2]*s[4] {
			fits = append(fits, s[4]*s[4]/s[3])
		}
		if d[1]-d[0] == d[2]-d[1] && d[2]-d[1] == d[3]-d[2] {
			fits = append(fits, s[4]+2*d[3]-d[2])
		}
		if s[2] == s[0]+s[1] && s[3] == s[1]+s[2] && s[4] == s[2]+s[3] {
			fits = append(fits, s[3]+s[4])
		}
		if d[0] == d[2] && d[1] == d[3] {
			fits = append(fits, s[4]+d[0])
		}
		if k := s[1] - 2*s[0]; s[2]-2*s[1] == k && s[3]-2*s[2] == k && s[4]-2*s[3] == k {
			fits = append(fits, 2*s[4]+k)
		}
		for _, c := range p.Choices {
			if slices.ContainsFunc(fits, func(n int) bool { return fmt.Sprint(n) == c.Name }) {
				out = append(out, c.Name)
			}
		}
		return out
	})
}

func TestScalePuzzle(t *testing.T) {
	eachPuzzle(t, EnScale, func(p Puzzle) (out []string) {
		var names []string
		for _, c := range p.Choices {
			names = append(names, c.Name)
		}
		rank := map[string]int{"最重": 0, "第二重": 1, "第二輕": 2, "最輕": 3}
		ask := strings.Trim(strings.TrimPrefix(text(p.Lines[3]), "**哪一個"), "？*")
		at, ok := rank[ask]
		if !ok {
			t.Fatal(ask)
		}
		var walk func(order, rest []string)
		walk = func(order, rest []string) {
			if len(rest) == 0 {
				for _, l := range p.Lines[:3] {
					a, b := slices.Index(order, l.Args[0].(string)), slices.Index(order, l.Args[1].(string))
					if strings.HasSuffix(text(l), "重") != (a < b) {
						return
					}
				}
				if !slices.Contains(out, order[at]) {
					out = append(out, order[at])
				}
				return
			}
			for i, n := range rest {
				walk(append(slices.Clone(order), n), append(slices.Clone(rest[:i]), rest[i+1:]...))
			}
		}
		walk(nil, names)
		return out
	})
}

func TestWhalePuzzle(t *testing.T) {
	eachPuzzle(t, EnWhale, func(p Puzzle) (out []string) {
		song := []rune(p.Lines[0].Args[0].(string))
		for period := 1; period <= len(song)/2; period++ {
			ok := true
			for i := period; i < len(song); i++ {
				ok = ok && song[i] == song[i-period]
			}
			if !ok {
				continue
			}
			for _, c := range p.Choices {
				if c.Emoji == string(song[len(song)-period]) && !slices.Contains(out, c.Name) {
					out = append(out, c.Name)
				}
			}
		}
		return out
	})
}

func TestGhostPuzzle(t *testing.T) {
	eachPuzzle(t, EnGhost, func(p Puzzle) (out []string) {
		best, cheapest, total := 1e9, "", 1<<30
		for i, l := range p.Lines[:3] {
			n, price := l.Args[0].(int), l.Args[1].(int)
			name := p.Choices[i].Name
			switch each := float64(price) / float64(n); {
			case each < best:
				best, out = each, []string{name}
			case each == best:
				out = append(out, name)
			}
			if price < total {
				total, cheapest = price, name
			}
		}
		if cheapest == out[0] {
			t.Fatal("總價最低的不能剛好是答案", p.Lines)
		}
		return out
	})
}

// 謎題只在傳說海域；傳說海域不會遇到碰運氣的。
func TestPuzzlesOnlyInLegend(t *testing.T) {
	luck := []string{EnCrates, EnOtter, EnTurtle, EnSiren, EnMeteor}
	for _, code := range EncounterOrder {
		if IsPuzzle(code) != (NewPuzzle(code, 1).Answer != "") || (IsPuzzle(code) && EncounterAt(code, 3)) {
			t.Error(code)
		}
		if EncounterAt(code, 4) == slices.Contains(luck, code) {
			t.Error("傳說海域", code)
		}
	}
	if NewPuzzle("nope", 1).AnswerName() != "" {
		t.Error("不認得的謎題")
	}
}
