package bot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"farmgm/internal/bot/farmimage"
)

// 固定場景圖改用網址（2026-12-04）：山洞、商店、賭場、世界 Boss、寶藏這些每個玩家都一樣的圖，原本每次換頁都要跟著訊息上傳
// （200 KB 左右，Discord 要 1.5～2 秒才回應）。設定 PANEL_IMAGE_BASE_URL 後改成在 Embed 放介紹網站的網址
// 「/img/scene/名稱.png?v=版本」，Discord 抓一次就快取，訊息本身只剩文字。
//
// 網站掛掉時 Discord 會顯示破圖，所以 Bot 定期向網站要一張場景圖確認：內容和自己產生的一樣才使用網址，
// 否則（網站停了、版本不同、Cloudflare 擋下）自動改回上傳，恢復後再切回網址。

// SceneCheckInterval 網址正常時多久確認一次；SceneRetryInterval 不正常時多久重試。
var (
	SceneCheckInterval = 5 * time.Minute
	SceneRetryInterval = time.Minute
)

// sceneCheckTimeout 一次確認最多等多久；sceneMaxBytes 確認時最多讀多少（場景圖約 100～300 KB）。
const (
	sceneCheckTimeout = 10 * time.Second
	sceneMaxBytes     = 4 << 20
)

// SceneLinks 固定場景圖的網址與網站狀態。nil 時一律上傳（URL 回傳 ""）。
type SceneLinks struct {
	base    string
	client  *http.Client
	ok      atomic.Bool
	checked atomic.Bool // 確認過至少一次（第一次的結果一定記錄）
	log     *slog.Logger
}

// NewSceneLinks base = 介紹網站對外的網址（https://…，結尾沒有 /）。建立後要先 Check 成功（或 Run）才會使用網址。
func NewSceneLinks(base string) *SceneLinks {
	return &SceneLinks{base: base, client: &http.Client{Timeout: sceneCheckTimeout}, log: slog.Default()}
}

// URL 這張圖（sum = 整個 PNG 的 SHA-256）是固定場景圖、而且網站最近一次確認正常時回傳完整網址，否則回傳 ""（照舊上傳）。
func (s *SceneLinks) URL(sum [32]byte) string {
	if s == nil || !s.ok.Load() {
		return ""
	}
	p := farmimage.SceneOf(sum)
	if p == "" {
		return ""
	}
	return s.base + p
}

// Check 向網站要商店的場景圖，內容和自己產生的一樣才算正常（同時確認網站與 Bot 的美術版本一致），並更新狀態。
func (s *SceneLinks) Check(ctx context.Context) error {
	err := s.check(ctx)
	first := !s.checked.Swap(true)
	if was := s.ok.Swap(err == nil); first || was != (err == nil) {
		if err == nil {
			s.log.Info("面板固定場景圖改用網址", "base", s.base)
		} else {
			s.log.Warn("面板固定場景圖的網址無法使用，暫時改回上傳", "base", s.base, "error", err.Error())
		}
	}
	return err
}

func (s *SceneLinks) check(ctx context.Context) error {
	data, err := farmimage.ShopPNG()
	if err != nil {
		return err
	}
	path := farmimage.SceneOf(sha256.Sum256(data))
	if path == "" {
		return errors.New("商店圖不是場景圖")
	}
	ctx, cancel := context.WithTimeout(ctx, sceneCheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "farmgm-bot (scene check)")
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("連線失敗（%T）", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, sceneMaxBytes))
	if err != nil {
		return fmt.Errorf("讀取失敗（%T）", err)
	}
	if !bytes.Equal(body, data) {
		return errors.New("網站的圖和 Bot 的不同（版本不一致？）")
	}
	return nil
}

// Run 啟動時確認一次，之後正常時每 SceneCheckInterval、不正常時每 SceneRetryInterval 再確認，直到 ctx 結束。
func (s *SceneLinks) Run(ctx context.Context) {
	for {
		wait := SceneCheckInterval
		if s.Check(ctx) != nil {
			wait = SceneRetryInterval
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
