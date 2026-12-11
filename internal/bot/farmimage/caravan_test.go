package farmimage

import (
	"bytes"
	"image/png"
	"testing"

	"farmgm/internal/game/caravan"
)

// 每條路線的 4 種狀態都畫得出來、彼此不同，而且檔案不會太大（每次換頁都要上傳）。
func TestCaravanPNG(t *testing.T) {
	seen := map[string]string{}
	for _, route := range caravan.RouteOrder {
		for _, state := range []string{CaravanPlace, CaravanTravel, CaravanSafe, CaravanRobbed} {
			raw, err := CaravanPNG(route, state)
			if err != nil {
				t.Fatalf("%s／%s：%v", route, state, err)
			}
			im, err := png.Decode(bytes.NewReader(raw))
			if err != nil || im.Bounds().Dx() != 500 || im.Bounds().Dy() != 500 {
				t.Fatalf("%s／%s：尺寸不對 %v", route, state, err)
			}
			if len(raw) > 400<<10 {
				t.Errorf("%s／%s：%d bytes 太大", route, state, len(raw))
			}
			if prev, ok := seen[string(raw)]; ok {
				t.Errorf("%s／%s 和 %s 的畫面一樣", route, state, prev)
			}
			seen[string(raw)] = route + "／" + state
		}
	}
	if _, err := CaravanPNG("moon", CaravanPlace); err == nil {
		t.Error("不存在的路線應該回傳錯誤")
	}
}
