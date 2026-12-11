package farmimage

// 商隊貿易的畫面（2026-12-11 使用者提供素材 1.png，裁成 caravan/ 底下的 6 張）：地點圖（500×500）當底，
// 依狀態把馬車、戰利品、浣熊強盜疊在下方的空路面。組合只有 3 條路線 × 4 種狀態，產生後留在記憶體。

import (
	"fmt"
	"image"
	"image/draw"
	"slices"
	"sync"

	"farmgm/internal/game/caravan"
)

// 商隊畫面的狀態。
const (
	CaravanPlace  = "place"  // 只有地點（選路線）
	CaravanTravel = "travel" // 在路上、或回來了還沒領取
	CaravanSafe   = "safe"   // 平安回來
	CaravanRobbed = "robbed" // 遇到盜賊
)

type caravanSprite struct {
	file      string
	x, bottom int // 左邊與底部的位置（量自 500×500 的底圖）
}

var caravanSprites = map[string][]caravanSprite{
	CaravanPlace:  nil,
	CaravanTravel: {{"wagon", 100, 478}},
	CaravanSafe:   {{"wagon", 20, 478}, {"loot", 322, 482}},
	CaravanRobbed: {{"wagon", 190, 478}, {"bandit", 10, 482}},
}

var caravanMemo sync.Map // "路線/狀態" → []byte

// CaravanPNG 一條路線在某個狀態的畫面；回傳的內容是共用的，呼叫端不可修改。
func CaravanPNG(route, state string) ([]byte, error) {
	sprites, ok := caravanSprites[state]
	if !ok || !slices.Contains(caravan.RouteOrder, route) {
		return nil, fmt.Errorf("沒有商隊畫面 %q／%q", route, state)
	}
	key := route + "/" + state
	if v, ok := caravanMemo.Load(key); ok {
		return v.([]byte), nil
	}
	base, err := img("caravan/" + route + ".png")
	if err != nil {
		return nil, err
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, base.Bounds().Dx(), base.Bounds().Dy()))
	draw.Draw(canvas, canvas.Bounds(), base, base.Bounds().Min, draw.Src)
	for _, s := range sprites {
		sp, err := img("caravan/" + s.file + ".png")
		if err != nil {
			return nil, err
		}
		b := sp.Bounds()
		draw.Draw(canvas, image.Rect(s.x, s.bottom-b.Dy(), s.x+b.Dx(), s.bottom), sp, b.Min, draw.Over)
	}
	out, err := encodePalette(canvas, 256)
	if err != nil {
		return nil, err
	}
	caravanMemo.Store(key, out)
	return out, nil
}
