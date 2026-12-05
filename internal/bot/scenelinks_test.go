package bot

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"farmgm/internal/bot/farmimage"
)

// sceneServer 模擬介紹網站的 /img/scene/（與 site.serveSceneImage 相同的檢查）；down 為 true 時回 503。
func sceneServer(t *testing.T, down *atomic.Bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := strings.CutPrefix(r.URL.Path, "/img/scene/")
		name, ok2 := strings.CutSuffix(name, ".png")
		data, ok3 := farmimage.SceneFile(name, r.URL.Query().Get("v"))
		if down.Load() || !ok || !ok2 || !ok3 {
			http.Error(w, "x", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSceneLinksCheckAndFallback(t *testing.T) {
	var down atomic.Bool
	srv := sceneServer(t, &down)
	shop, err := farmimage.ShopPNG()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(shop)
	var nilLinks *SceneLinks
	if nilLinks.URL(sum) != "" { // 沒有設定：一律上傳
		t.Fatal("nil")
	}
	s := NewSceneLinks(srv.URL)
	if s.URL(sum) != "" { // 還沒確認過網站：先上傳
		t.Fatal("未確認就使用網址")
	}
	if err := s.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if u := s.URL(sum); u != srv.URL+farmimage.SceneOf(sum) || !strings.Contains(u, "/img/scene/shop.png?v=") {
		t.Fatal(u)
	}
	farm, err := farmimage.FarmPNG(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if u := s.URL(sha256.Sum256(farm)); u != "" { // 動態圖照舊上傳
		t.Fatal(u)
	}
	down.Store(true) // 網站停了：改回上傳，恢復後再用網址
	if err := s.Check(context.Background()); err == nil || s.URL(sum) != "" {
		t.Fatal("網站停止時應改回上傳")
	}
	down.Store(false)
	if err := s.Check(context.Background()); err != nil || s.URL(sum) == "" {
		t.Fatal("網站恢復後應再用網址", err)
	}
	if err := NewSceneLinks(srv.URL + "/wrong").Check(context.Background()); err == nil { // 網址設錯
		t.Fatal("錯誤的網址應確認失敗")
	}
}

// 面板：固定場景圖放網址、不上傳；換到沒有圖的頁面留成縮圖；回總覽時農田圖照舊上傳。
func TestPanelSceneImageUsesURL(t *testing.T) {
	e := setup(t)
	var down atomic.Bool
	srv := sceneServer(t, &down)
	e.cmds.Scenes = NewSceneLinks(srv.URL)
	if err := e.cmds.Scenes.Check(e.ctx); err != nil {
		t.Fatal(err)
	}
	p := e.makePlayer(alice, guildA, "玩家")
	onMessage := []string{FarmImage}
	en := lastEdit(t, p.goWith("shop", onMessage))
	shopURL := en.Message.Embed.Image
	if !strings.HasPrefix(shopURL, srv.URL+"/img/scene/shop.png?v=") || en.Message.Attachments == nil ||
		en.Message.Attachments.Keep || len(en.Message.Attachments.Files) != 0 { // 不上傳，並移除訊息上的農田圖
		t.Fatalf("%q %+v", shopURL, en.Message.Attachments)
	}
	en = lastEdit(t, p.goWith("backpack", nil))
	if en.Message.Embed.Thumbnail != shopURL || len(en.Message.Attachments.Files) != 0 { // 沒有圖的頁面：網址留成縮圖
		t.Fatalf("%q %+v", en.Message.Embed.Thumbnail, en.Message.Attachments)
	}
	en = lastEdit(t, p.goWith("main", nil))
	if en.Message.Embed.Image != "attachment://"+FarmImage || len(en.Message.Attachments.Files) != 1 { // 農田圖照舊上傳
		t.Fatalf("%q %+v", en.Message.Embed.Image, en.Message.Attachments)
	}
	down.Store(true) // 網站停了：場景圖改回上傳
	_ = e.cmds.Scenes.Check(e.ctx)
	en = lastEdit(t, p.goWith("shop", nil))
	if en.Message.Embed.Image != "attachment://"+FarmImage || len(en.Message.Attachments.Files) != 1 {
		t.Fatalf("%q %+v", en.Message.Embed.Image, en.Message.Attachments)
	}
}
