package farmimage

// 群組小鎮畫面（Go 版新增，2026-11-29）：底圖 town/base.png（768×576，6 塊地皮），依建築的狀態在地皮上畫建築：
// 空地不畫、募集中畫工地（上方加募集進度條）、Lv.1～3／4～6／7～10 各一種外觀、停工時建築轉灰並插上停工告示牌；
// 上週繁榮榜前 3 名在左下角插一支三角旗（白旗染成金、銀、銅色）。圖上不放文字，英文介面共用。

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"farmgm/internal/services"
)

const townBase = "town/base.png"

// townPlots 6 塊地皮的範圍（底圖座標 x0, y0, x1, y1），左上起由左到右；建築底部中央對齊地皮底部中央。
var townPlots = [6]rect{
	{88, 72, 238, 194}, {312, 72, 460, 194}, {531, 72, 677, 194},
	{91, 329, 238, 449}, {312, 329, 460, 449}, {531, 329, 677, 449},
}

// townFlag 三角旗底部中央的位置（左下角的草地）。
var townFlag = [2]int{56, 552}

// 獎牌顏色（染白旗用）：金、銀、銅。
var townMedalTint = map[int]color.NRGBA{1: {255, 200, 40, 255}, 2: {205, 212, 222, 255}, 3: {214, 130, 62, 255}}

// TownPlot 一塊地皮要畫的內容。
type TownPlot struct {
	Plot     int    // 地皮（0～5）
	Sprite   string // town/ 下的檔名（不含 .png）；"" = 空地
	Stalled  bool   // 停工：建築轉灰、插停工告示牌
	Progress int    // 募集進度條（0～100；-1 = 不畫）
}

// TownTier 等級對應的外觀（1：Lv.1～3、2：Lv.4～6、3：Lv.7～10）。
func TownTier(level int) int {
	switch {
	case level >= 7:
		return 3
	case level >= 4:
		return 2
	}
	return 1
}

// TownPlotsFromView 由小鎮頁的資料決定每塊地皮要畫什麼。
func TownPlotsFromView(v services.TownView) []TownPlot {
	out := make([]TownPlot, 0, len(v.Buildings))
	for _, b := range v.Buildings {
		p := TownPlot{Plot: b.Plot, Progress: -1}
		switch b.State {
		case "funding":
			p.Sprite = "construction"
			if b.Target > 0 {
				p.Progress = min(100, b.Progress*100/b.Target)
			}
		case "active", "stalled", "paused": // 投票暫停（2026-12-19）和停工一樣畫成灰色
			p.Sprite = fmt.Sprintf("%s_%d", b.Code, TownTier(b.Level))
			p.Stalled = b.State != "active"
		}
		out = append(out, p)
	}
	return out
}

func townKey(plots []TownPlot, medal int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%d|", medal)
	for _, p := range plots {
		progress := p.Progress
		if progress >= 0 {
			progress = progress / 10 * 10 // 進度條每 10% 一段，讓相同畫面能共用快取
		}
		fmt.Fprintf(&sb, "%d/%s/%t/%d;", p.Plot, p.Sprite, p.Stalled, progress)
	}
	return sb.String()
}

var townMemo = map[string][]byte{}

const townMemoMax = 256

// townColors 小鎮圖的色數。原本 192 色（約 220 KB，因為 64 色時有明顯色塊）；2026-12-04 改成 48 色（約 113 KB）：
// 實際比對畫面只有角落的光暈多一點色階，檔案小一半，上傳快很多。
const townColors = 48

// TownPNG 群組小鎮圖片（medal：上週繁榮榜名次，1～3 時插旗）。相同畫面只產生一次。
func TownPNG(plots []TownPlot, medal int) ([]byte, error) {
	mu.Lock()
	if len(townMemo) >= townMemoMax {
		townMemo = map[string][]byte{}
	}
	mu.Unlock()
	return memo(&townMemo, townKey(plots, medal), func() ([]byte, error) {
		base, err := img(townBase)
		if err != nil {
			return nil, err
		}
		canvas := clone(base)
		for _, p := range plots {
			if p.Plot < 0 || p.Plot >= len(townPlots) {
				continue
			}
			r := townPlots[p.Plot]
			cx, bottom := (r[0]+r[2])/2, r[3]-3
			if p.Sprite != "" {
				src, err := img("town/" + p.Sprite + ".png")
				if err != nil {
					return nil, err
				}
				if p.Stalled {
					src = grayed(src)
				}
				drawBottomCenter(canvas, src, cx, bottom)
			}
			if p.Stalled {
				sign, err := img("town/closed_sign.png")
				if err != nil {
					return nil, err
				}
				drawBottomCenter(canvas, sign, r[2]-19, r[3]+5)
			}
			if p.Progress >= 0 {
				drawProgress(canvas, r[0]+14, r[1]+6, r[2]-r[0]-28, 9, p.Progress)
			}
		}
		if tint, ok := townMedalTint[medal]; ok {
			flag, err := img("town/pennant.png")
			if err != nil {
				return nil, err
			}
			drawBottomCenter(canvas, tinted(flag, tint), townFlag[0], townFlag[1])
		}
		return encodePaletteDynamic(canvas, townColors)
	})
}

func drawBottomCenter(dst, src *image.NRGBA, cx, bottom int) {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	alphaComposite(dst, src, cx-w/2, bottom-h)
}

// grayed 停工的建築：轉成偏暗的灰階（保留透明度）。
func grayed(src *image.NRGBA) *image.NRGBA {
	out := clone(src)
	for i := 0; i < len(out.Pix); i += 4 {
		l := (int(out.Pix[i])*30 + int(out.Pix[i+1])*59 + int(out.Pix[i+2])*11) / 100 * 72 / 100
		out.Pix[i], out.Pix[i+1], out.Pix[i+2] = uint8(l), uint8(l), uint8(l)
	}
	return out
}

// tinted 把接近白色（低彩度、高亮度）的像素乘上 tint，保留明暗；旗桿等其他顏色不變。
func tinted(src *image.NRGBA, tint color.NRGBA) *image.NRGBA {
	out := clone(src)
	for i := 0; i < len(out.Pix); i += 4 {
		r, g, b := int(out.Pix[i]), int(out.Pix[i+1]), int(out.Pix[i+2])
		hi, lo := max(r, g, b), min(r, g, b)
		if out.Pix[i+3] == 0 || hi < 150 || hi-lo > 40 {
			continue
		}
		out.Pix[i] = uint8(r * int(tint.R) / 255)
		out.Pix[i+1] = uint8(g * int(tint.G) / 255)
		out.Pix[i+2] = uint8(b * int(tint.B) / 255)
	}
	return out
}

// drawProgress 募集進度條：深色外框、深底、綠色進度。
func drawProgress(dst *image.NRGBA, x, y, w, h, pct int) {
	fill := func(x0, y0, x1, y1 int, c color.NRGBA) {
		for yy := max(y0, 0); yy < min(y1, dst.Bounds().Dy()); yy++ {
			for xx := max(x0, 0); xx < min(x1, dst.Bounds().Dx()); xx++ {
				dst.SetNRGBA(xx, yy, c)
			}
		}
	}
	fill(x, y, x+w, y+h, color.NRGBA{45, 30, 20, 255})
	fill(x+2, y+2, x+w-2, y+h-2, color.NRGBA{90, 70, 50, 255})
	if done := (w - 4) * min(max(pct, 0), 100) / 100; done > 0 {
		fill(x+2, y+2, x+2+done, y+h-2, color.NRGBA{98, 196, 80, 255})
		fill(x+2, y+2, x+2+done, y+4, color.NRGBA{150, 228, 120, 255})
	}
}
