package farmimage

// 動物競賽頒獎圖（2026-12-10 使用者提供素材）：
//   - 底圖 race/podium.jpg（1672×941，使用者提供的 3.png 轉成 JPEG）。
//   - 前三名的慶祝姿勢 race/<種類>_cheer.png（從使用者提供的素材表 1.png 下排去背、裁切，高 320）。
//   - 農場主名稱寫在每一階正上方的木牌，名稱不在素材裡，由這裡畫上去；太長時縮小字級，最小字級還放不下就截斷加「…」。
//   - 字型 fonts/NotoSansTC-Bold.otf（Noto Sans CJK TC Bold，SIL Open Font License 1.1，授權全文見 fonts/OFL.txt）；
//     字型沒有的字（例如 emoji）略過，不畫成方框。
// 出閘圖使用者決定不做（參賽不只 3 隻，直播用文字進度條）。

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io/fs"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	racing "farmgm/internal/game/race"
)

const (
	podiumBG   = "race/podium.jpg"
	podiumFont = "fonts/NotoSansTC-Bold.otf"
	// PodiumFile 頒獎圖附件的檔名（embed 用 attachment://PodiumFile 引用）。
	PodiumFile = "race_podium.jpg"
	// nameMinSize 名字最小字級；再小在手機上看不清楚，改成截斷。
	nameMinSize = 22
)

// podiumSlot 一個名次在底圖上的位置（量自 podium.jpg）。
type podiumSlot struct {
	cx, feet, height int             // 動物：水平中心、腳踩的高度、縮放後的高度
	plate            image.Rectangle // 木牌內框（名字置中寫在這裡）
	maxSize          float64         // 名字的最大字級
}

// podiumSlots 依名次：第 1 名中間最高、第 2 名左邊、第 3 名右邊。
var podiumSlots = [3]podiumSlot{
	{cx: 838, feet: 560, height: 270, plate: image.Rect(615, 122, 1060, 243), maxSize: 64},
	{cx: 470, feet: 625, height: 250, plate: image.Rect(180, 222, 505, 328), maxSize: 52},
	{cx: 1205, feet: 668, height: 240, plate: image.Rect(1185, 252, 1490, 343), maxSize: 48},
}

var nameColor = color.RGBA{0x5B, 0x34, 0x13, 0xFF} // 深咖啡色，配淺色木牌

var (
	podiumOnce sync.Once
	podiumBase *image.RGBA
	podiumFace *opentype.Font
	podiumErr  error
)

// loadPodium 底圖與字型只讀一次。
func loadPodium() (*image.RGBA, *opentype.Font, error) {
	podiumOnce.Do(func() {
		raw, err := fs.ReadFile(Assets, podiumBG)
		if err != nil {
			podiumErr = err
			return
		}
		src, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil {
			podiumErr = fmt.Errorf("素材 %s：%w", podiumBG, err)
			return
		}
		base := image.NewRGBA(src.Bounds())
		draw.Draw(base, base.Bounds(), src, src.Bounds().Min, draw.Src)
		data, err := fs.ReadFile(Assets, podiumFont)
		if err != nil {
			podiumErr = err
			return
		}
		f, err := opentype.Parse(data)
		if err != nil {
			podiumErr = fmt.Errorf("字型 %s：%w", podiumFont, err)
			return
		}
		podiumBase, podiumFace = base, f
	})
	return podiumBase, podiumFace, podiumErr
}

// RacePodium 頒獎圖（JPEG）：spots 依名次，最多取 3 個；種類沒有對應素材時只寫名字。
// 每次呼叫重新畫（每組只在公布時畫一次），可同時被多個 goroutine 使用。
func RacePodium(spots []racing.PodiumSpot) ([]byte, error) {
	base, f, err := loadPodium()
	if err != nil {
		return nil, err
	}
	canvas := image.NewRGBA(base.Bounds())
	copy(canvas.Pix, base.Pix)
	for i, spot := range spots[:min(len(spots), len(podiumSlots))] {
		slot := podiumSlots[i]
		if sprite, err := img("race/" + spot.Kind + "_cheer.png"); err == nil {
			sb := sprite.Bounds()
			w := sb.Dx() * slot.height / sb.Dy()
			dst := image.Rect(slot.cx-w/2, slot.feet-slot.height, slot.cx-w/2+w, slot.feet)
			draw.CatmullRom.Scale(canvas, dst, sprite, sb, draw.Over, nil)
		}
		if err := drawName(canvas, f, spot.Owner, slot); err != nil {
			return nil, err
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, canvas, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// drawName 名字置中寫在木牌內框（農場名稱最多 40 字）：
//  1. 一行：從最大字級往下縮，縮到最大字級的 65% 還放得下就用一行。
//  2. 兩行：從兩行寬度最平均的地方拆開（附近有空白時在空白拆），兩行都放得下、高度也放得下的最大字級。
//  3. 最小字級的兩行還放不下：第二行截斷加「…」。
func drawName(dst *image.RGBA, f *opentype.Font, name string, slot podiumSlot) error {
	runes := printable(f, name)
	if len(runes) == 0 {
		return nil
	}
	width, height := fixed.I(slot.plate.Dx()), fixed.I(slot.plate.Dy())
	faceAt := func(size float64) (font.Face, error) {
		return opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	}
	text := string(runes)
	for size := slot.maxSize; size >= slot.maxSize*0.65; size -= 2 {
		face, err := faceAt(size)
		if err != nil {
			return err
		}
		if font.MeasureString(face, text) <= width {
			defer face.Close()
			drawLines(dst, face, slot.plate, []string{text})
			return nil
		}
		_ = face.Close()
	}
	for size := slot.maxSize * 0.75; ; size -= 2 {
		size = max(size, nameMinSize)
		face, err := faceAt(size)
		if err != nil {
			return err
		}
		lines := splitTwo(face, runes)
		lineH := face.Metrics().Height
		fits := lineH*2 <= height && font.MeasureString(face, lines[0]) <= width && font.MeasureString(face, lines[1]) <= width
		if fits || size <= nameMinSize {
			defer face.Close()
			if !fits { // 最小字級：第一行盡量放滿，剩下的放第二行，放不下就截斷
				first := fitPrefix(face, runes, width, "")
				lines = []string{string(runes[:first]), string(runes[first:])}
				if rest := []rune(lines[1]); font.MeasureString(face, lines[1]) > width {
					lines[1] = string(rest[:fitPrefix(face, rest, width, "…")]) + "…"
				}
			}
			drawLines(dst, face, slot.plate, lines)
			return nil
		}
		_ = face.Close()
	}
}

// splitTwo 拆成寬度最平均的兩行；拆點附近（前後 3 個字內）有空白時在空白拆，英文單字不會被切開。
func splitTwo(face font.Face, runes []rune) []string {
	best, bestW := 1, fixed.Int26_6(-1)
	for i := 1; i < len(runes); i++ {
		w := max(font.MeasureString(face, string(runes[:i])), font.MeasureString(face, string(runes[i:])))
		if bestW < 0 || w < bestW {
			best, bestW = i, w
		}
	}
	for d := 0; d <= 3; d++ {
		for _, i := range []int{best - d, best + d} {
			if i > 0 && i < len(runes) && runes[i] == ' ' {
				return []string{strings.TrimSpace(string(runes[:i])), strings.TrimSpace(string(runes[i:]))}
			}
		}
	}
	return []string{string(runes[:best]), string(runes[best:])}
}

// fitPrefix 前幾個字（加上 tail）放得進 width；至少 1 個字。
func fitPrefix(face font.Face, runes []rune, width fixed.Int26_6, tail string) int {
	n := len(runes)
	for n > 1 && font.MeasureString(face, string(runes[:n])+tail) > width {
		n--
	}
	return n
}

// drawLines 每一行水平置中，整段垂直置中在 box 內。
func drawLines(dst *image.RGBA, face font.Face, box image.Rectangle, lines []string) {
	m := face.Metrics()
	lineH := m.Height
	total := lineH * fixed.Int26_6(len(lines))
	top := fixed.I(box.Min.Y) + (fixed.I(box.Dy())-total)/2
	for i, line := range lines {
		adv := font.MeasureString(face, line)
		x := fixed.I(box.Min.X) + (fixed.I(box.Dx())-adv)/2
		// 每一行在自己的行高內垂直置中：基線 = 行的中線 + (Ascent - Descent) / 2
		mid := top + lineH*fixed.Int26_6(i) + lineH/2
		d := font.Drawer{Dst: dst, Src: image.NewUniform(nameColor), Face: face,
			Dot: fixed.Point26_6{X: x, Y: mid + (m.Ascent-m.Descent)/2}}
		d.DrawString(line)
	}
}

// printable 字型裡有的可見字元（去掉控制字元與字型沒有的字，例如 emoji），前後空白去掉。
func printable(f *opentype.Font, s string) []rune {
	var buf sfnt.Buffer
	var out []rune
	for _, r := range strings.TrimSpace(s) {
		if !unicode.IsPrint(r) {
			continue
		}
		if r != ' ' {
			if g, err := f.GlyphIndex(&buf, r); err != nil || g == 0 {
				continue
			}
		}
		out = append(out, r)
	}
	return []rune(strings.TrimSpace(string(out)))
}
