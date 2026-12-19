package farmimage

import (
	"bytes"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"farmgm/internal/services"
)

// 小鎮素材都要在：每棟建築 3 種外觀、工地、停工告示牌、三角旗。
func TestTownAssets(t *testing.T) {
	names := []string{"base", "construction", "closed_sign", "pennant"}
	for _, code := range []string{"market", "windmill", "lab", "shrine", "seedlab"} {
		for tier := 1; tier <= 3; tier++ {
			names = append(names, code+"_"+string(rune('0'+tier)))
		}
	}
	for _, n := range names {
		if _, err := fs.Stat(Assets, "town/"+n+".png"); err != nil {
			t.Fatal(n, err)
		}
	}
	if TownTier(1) != 1 || TownTier(3) != 1 || TownTier(4) != 2 || TownTier(7) != 3 || TownTier(10) != 3 {
		t.Fatal("外觀分級")
	}
}

func TestTownPNG(t *testing.T) {
	v := services.TownView{Buildings: []services.TownBuildingView{
		{Code: "market", Plot: 0, Level: 5, State: "active"},
		{Code: "windmill", Plot: 1, Level: 2, State: "stalled"},
		{Code: "lab", Plot: 2, Level: 0, State: "funding", Progress: 35, Target: 100},
		{Code: "shrine", Plot: 3, Level: 0, State: "empty"},
		{Code: "seedlab", Plot: 4, Level: 7, State: "active"},
	}}
	plots := TownPlotsFromView(v)
	if plots[0].Sprite != "market_2" || !plots[1].Stalled || plots[1].Sprite != "windmill_1" || plots[2].Sprite != "construction" ||
		plots[2].Progress != 35 || plots[3].Sprite != "" || plots[3].Progress != -1 || plots[4].Sprite != "seedlab_3" {
		t.Fatalf("%+v", plots)
	}
	data, err := TownPNG(plots, 1)
	if err != nil {
		t.Fatal(err)
	}
	im, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if b := im.Bounds(); b.Dx() != 768 || b.Dy() != 576 {
		t.Fatal(b)
	}
	again, _ := TownPNG(TownPlotsFromView(v), 1)
	if !bytes.Equal(data, again) {
		t.Fatal("相同畫面要用快取")
	}
	// 預覽：FARMGM_STYLE_PREVIEW=輸出資料夾
	if dir := os.Getenv("FARMGM_STYLE_PREVIEW"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, "town_preview.png"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
