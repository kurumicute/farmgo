package race

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"unicode/utf8"

	"farmgm/internal/game/news"
	"farmgm/internal/game/weather"
	"farmgm/internal/numfmt"
)

// ---------- 直播畫面（官方頻道只有一個，旁白用中文） ----------

// Screen 一個直播畫面（Discord 嵌入訊息的標題、說明、頁尾）。
type Screen struct {
	Title, Desc, Footer string
	Image               string       // "podium"（頒獎圖）或空字串（沒有圖）；出閘圖使用者決定不做（2026-12-10）
	Podium              []PodiumSpot // 頒獎圖的前三名（依名次；只有公布畫面有）
}

// PodiumSpot 頒獎圖上的一個名次：選手種類（決定貼哪一隻）與主人的農場名稱（原始文字，寫在上方木牌）。
type PodiumSpot struct {
	Kind, Owner string
}

// HeatInfo 標題需要的資料。
type HeatInfo struct {
	MeetID      int64
	HeatNo      int
	TickSeconds int
	PoolTotal   int64
}

// ResultInfo 公布時的派彩總覽。
type ResultInfo struct {
	Winners int   // 押中前三名的人數（同一人押多筆算一次）
	Paid    int64 // 派出的金幣
	Burned  int64 // 這一組銷毀的金幣
}

const barCells = 20

var circled = []string{"⓪", "①", "②", "③", "④", "⑤", "⑥", "⑦", "⑧", "⑨", "⑩", "⑪", "⑫"}

// LaneMark 編號 ①～⑫（1 起算）。
func LaneMark(lane int) string {
	if lane >= 0 && lane < len(circled) {
		return circled[lane]
	}
	return strconv.Itoa(lane)
}

// HeatLetter 第 n 組的代號 A、B、C……
func HeatLetter(n int) string {
	if n >= 1 && n <= 26 {
		return string(rune('A' + n - 1))
	}
	return strconv.Itoa(n)
}

// PhaseName 回合所在的階段。
func PhaseName(t int) string {
	switch {
	case t <= FrameIntro:
		return "🎺 入場"
	case t == 0:
		return "🚪 出閘"
	case t <= 4:
		return "序盤"
	case t <= 9:
		return "中盤"
	case t <= 13:
		return "最終彎道"
	case t < Ticks:
		return "最後直線！"
	case t == Ticks:
		return "🏁 衝線！"
	case t == FrameJudge:
		return "📸 判定中"
	}
	return "🏆 成績確定！"
}

func shortName(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// label 「③ 🦆 小黃」（名字已跳脫 Markdown 與 @）。
func (s *Script) label(i int) string {
	l := s.Lanes[i]
	return LaneMark(i+1) + " " + Kinds[l.Kind].Emoji + " " + news.SafeName(l.Name)
}

func weatherLabel(code string) string {
	if k, ok := weather.Kinds[code]; ok {
		return k.Label()
	}
	return ""
}

func (s *Script) title(h HeatInfo, t int) string {
	d := Distances[s.Distance]
	head := fmt.Sprintf("🏇 第 %d 期・%s 組　%s %sm　%s", h.MeetID, HeatLetter(h.HeatNo), d.Name, numfmt.Comma(d.Meters),
		weatherLabel(s.Weather))
	switch {
	case t >= 0 && t < Ticks:
		return head + fmt.Sprintf("　── %s（第 %d/%d 回合）", PhaseName(t), t, Ticks)
	case t >= Ticks:
		return head + "　── " + PhaseName(t)
	}
	return head + "　── " + PhaseName(t)
}

func pct(bp int) string { return fmt.Sprintf("%.1f%%", float64(bp)/100) }

func bar(pos, meters int) string {
	n := min(max(pos*barCells/max(meters, 1), 0), barCells)
	return strings.Repeat("▰", n) + strings.Repeat("▱", barCells-n)
}

// Render 第 frame 個畫面（FrameIntro、0～Ticks、FrameJudge）。公布畫面用 RenderResult。
func (s *Script) Render(h HeatInfo, frame int) Screen {
	if frame <= FrameIntro {
		return s.renderIntro(h)
	}
	frame = min(frame, FrameJudge)
	sc := Screen{Title: s.title(h, frame)}
	var b strings.Builder
	if frame >= Ticks { // 衝線、判定：照編號排列，不透露先後
		for i := range s.Lanes {
			fmt.Fprintf(&b, "%s　%s\n", s.label(i), strings.Repeat("🏁", 1))
		}
		b.WriteString("\n")
		close := len(s.Margins) > 0 && s.Margins[0] == "nose"
		if frame == Ticks {
			b.WriteString("📣 全員衝過終點！\n")
			if close {
				b.WriteString(TextPhotoFinish + "\n")
			}
		} else if close {
			b.WriteString("📸 照片判定中……\n")
		} else {
			b.WriteString("⏳ 成績確定中……\n")
		}
		sc.Desc = b.String()
		sc.Footer = s.footer(h, true)
		return sc
	}
	rank := s.RankAt(frame)
	prevPlace := map[int]int{}
	if frame > 0 {
		for p, i := range s.RankAt(frame - 1) {
			prevPlace[i] = p
		}
	}
	for p, i := range rank {
		pos := s.Pos[frame][i]
		fmt.Fprintf(&b, "%s　%s　剩 %sm", s.label(i), bar(pos, s.Meters), numfmt.Comma(s.Meters-pos))
		if frame > 0 {
			if diff := prevPlace[i] - p; diff > 0 {
				fmt.Fprintf(&b, "　▲%d", diff)
			} else if diff < 0 {
				fmt.Fprintf(&b, "　▼%d", -diff)
			}
		}
		b.WriteString("\n")
	}
	lines := s.lines(frame, rank, prevPlace)
	if len(lines) > 0 {
		b.WriteString("\n" + strings.Join(lines, "\n") + "\n")
	}
	sc.Desc = b.String()
	sc.Footer = s.footer(h, false)
	return sc
}

func (s *Script) footer(h HeatInfo, final bool) string {
	f := fmt.Sprintf("📊 總下注 %s 金", numfmt.Comma(int(h.PoolTotal)))
	if final {
		return f + "　｜　稍後公布成績"
	}
	return f + fmt.Sprintf("　｜　%d 秒後更新", h.TickSeconds)
}

var phaseLines = [][]string{
	{"🚪 閘門打開！各選手一齊衝了出去！", "🚪 比賽開始！大家起跑了！", "🚪 出閘！觀眾席一片歡呼！"},
	{"🏁 序盤，各選手開始搶位置", "🏁 %s 暫時領先，集團緊跟在後", "🏁 前段的位置爭奪很激烈！"},
	{"🏟️ 進入中盤，集團慢慢拉長", "🏟️ 中盤，%s 還在最前面", "🏟️ 大家都在保留體力，等待時機"},
	{"🌀 進入最終彎道！", "🌀 最終彎道，後面的選手開始加速！", "🌀 彎道上 %s 守住了內側"},
	{"🔥 最後直線！", "🔥 剩下最後一段，大家全力衝刺！", "🔥 %s 還能撐住嗎！？"},
}

func phaseIndex(t int) int {
	switch {
	case t == 0:
		return 0
	case t <= 4:
		return 1
	case t <= 9:
		return 2
	case t <= 13:
		return 3
	}
	return 4
}

// lines 這一回合的旁白（最多 3 行）：事件優先，再補領先換人、大幅超越，都沒有時用階段的固定說法。
func (s *Script) lines(t int, rank []int, prevPlace map[int]int) []string {
	rng := rand.New(rand.NewPCG(s.Seed, uint64(t)+1))
	var out []string
	for _, ev := range s.Events {
		if ev.Tick != t || len(out) >= 3 {
			continue
		}
		def := EventByCode(ev.Code)
		if def == nil {
			continue
		}
		switch {
		case ev.Lane < 0:
			out = append(out, "📣 "+def.Text)
		case ev.Other >= 0:
			out = append(out, "📣 "+fmt.Sprintf(def.Text, s.label(ev.Lane), s.label(ev.Other)))
		default:
			out = append(out, "📣 "+fmt.Sprintf(def.Text, s.label(ev.Lane)))
		}
	}
	if t > 0 && len(out) < 3 && prevPlace[rank[0]] != 0 {
		out = append(out, fmt.Sprintf("👑 %s 搶下領先！", s.label(rank[0])))
	}
	for p, i := range rank {
		if t == 0 || len(out) >= 3 || p == 0 {
			continue
		}
		if up := prevPlace[i] - p; up >= 2 {
			out = append(out, fmt.Sprintf("💨 %s 一口氣超越 %d 隻，升到第 %d！", s.label(i), up, p+1))
		}
	}
	if len(out) == 0 {
		opts := phaseLines[phaseIndex(t)]
		line := opts[rng.IntN(len(opts))]
		if strings.Contains(line, "%s") {
			line = fmt.Sprintf(line, s.label(rank[0]))
		}
		out = append(out, line)
	}
	return out
}

func (s *Script) renderIntro(h HeatInfo) Screen {
	var b strings.Builder
	pop := -1
	var best int64
	for i, l := range s.Lanes {
		if l.Bets > best {
			best, pop = l.Bets, i
		}
	}
	for i, l := range s.Lanes {
		st := Styles[l.Style]
		fmt.Fprintf(&b, "%s（%s）　%s %s　勝率 %s　被押 %s 金", s.label(i), news.SafeName(shortName(l.Owner, 12)),
			st.Emoji, st.Name, pct(l.WinBP), numfmt.Comma(int(l.Bets)))
		if i == pop {
			b.WriteString("　⭐ 人氣第 1")
		}
		b.WriteString("\n")
	}
	b.WriteString("\n🎺 選手入場！再過一分鐘就要出閘了！\n")
	return Screen{Title: s.title(h, FrameIntro), Desc: b.String(), Footer: s.footer(h, false)}
}

// MarginText 差距的說法（鼻差、頭差、半身、3 身……）。
func MarginText(code string) string {
	switch code {
	case "nose":
		return "鼻差"
	case "head":
		return "頭差"
	case "neck":
		return "頸差"
	case "half":
		return "半身"
	case "":
		return ""
	}
	return code + " 身"
}

func winText(code string) string {
	switch code {
	case "nose", "head", "neck":
		return "以" + MarginText(code) + "險勝！"
	case "half", "1":
		return "領先" + MarginText(code) + "衝線！"
	case "":
		return ""
	}
	return "大差距獨走！領先 " + code + " 身！"
}

// RenderResult 公布畫面。
func (s *Script) RenderResult(h HeatInfo, r ResultInfo) Screen {
	var b strings.Builder
	medals := []string{"🥇", "🥈", "🥉"}
	for p, i := range s.Order {
		l := s.Lanes[i]
		if p < 3 {
			fmt.Fprintf(&b, "%s %s（%s）", medals[p], s.label(i), news.SafeName(shortName(l.Owner, 12)))
			if p == 0 && len(s.Margins) > 0 {
				b.WriteString(" ── " + winText(s.Margins[0]))
			}
		} else {
			fmt.Fprintf(&b, "%d. %s", p+1, s.label(i))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
	if len(s.Margins) > 0 && s.Margins[0] == "nose" {
		b.WriteString(TextFeather + "\n")
	}
	for p := len(s.Order) - 1; p >= 0; p-- { // 最後一名的賽豬最有戲
		if i := s.Order[p]; s.Lanes[i].Kind == KindPig {
			b.WriteString(fmt.Sprintf(TextPigRest, s.label(i)) + "\n")
			break
		}
	}
	fmt.Fprintf(&b, "\n💰 押中前三名的人共 %d 位，派出 %s 金\n", r.Winners, numfmt.Comma(int(r.Paid)))
	fmt.Fprintf(&b, "🔥 本場銷毀 %s 金\n", numfmt.Comma(int(r.Burned)))
	var podium []PodiumSpot
	for _, i := range s.Order[:min(3, len(s.Order))] {
		podium = append(podium, PodiumSpot{Kind: s.Lanes[i].Kind, Owner: s.Lanes[i].Owner})
	}
	return Screen{Title: s.title(h, FrameResult), Desc: b.String(), Footer: fmt.Sprintf("📊 總下注 %s 金", numfmt.Comma(int(h.PoolTotal))),
		Image: "podium", Podium: podium}
}
