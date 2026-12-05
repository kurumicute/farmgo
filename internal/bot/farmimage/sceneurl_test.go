package farmimage

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"testing"
)

// 固定場景圖改用網址（2026-12-04）：ScenePNG 產生過的圖才有路徑，網站只送出名稱與版本都對的圖。
func TestSceneOfAndSceneFile(t *testing.T) {
	shop := must(t)(ShopPNG())
	sum := sha256.Sum256(shop)
	path := SceneOf(sum)
	ver := SceneVersion(sum)
	if path != "/img/scene/shop.png?v="+ver || len(ver) != 16 {
		t.Fatal(path)
	}
	if got, ok := SceneFile("shop", ver); !ok || !bytes.Equal(got, shop) {
		t.Fatal("SceneFile shop")
	}
	if p := SceneOf(sha256.Sum256(must(t)(ExplorePNG("forest")))); !strings.HasPrefix(p, "/img/scene/explore_forest.png?v=") {
		t.Fatal(p)
	}
	// 動態圖（農田）不是場景圖
	if p := SceneOf(sha256.Sum256(must(t)(FarmPNG(mixedPlots(), nil)))); p != "" {
		t.Fatal(p)
	}
	for _, c := range [][2]string{
		{"shop", "0000000000000000"}, // 版本不同（網站與 Bot 的美術不一致）
		{"shop", ""},
		{"../farm/manifest", ver},
		{"SHOP", ver},
		{"no_such_scene", ver},
		{"", ver},
	} {
		if _, ok := SceneFile(c[0], c[1]); ok {
			t.Fatal(c)
		}
	}
	ResetCache() // 清除快取後要重新產生才有路徑
	if SceneOf(sum) != "" {
		t.Fatal("ResetCache 後應沒有路徑")
	}
}
