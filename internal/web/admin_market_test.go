package web

import (
	"context"
	"encoding/json"
	"testing"

	"farmgm/internal/db"
	"farmgm/internal/repositories/repotest"
)

// 玩家市集（2026-12-18）：監控頁唯讀；管理員關閉／重新開放賣場與重設標題要登入、參數要檢查。
func TestMarketAdminAPI(t *testing.T) {
	e := setupPlayer(t, 0.2)
	var farmID int64
	repotest.Tx(t, e.d, func(ctx context.Context, tx *db.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT id FROM farms WHERE player_id = $1", e.pid).Scan(&farmID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO market_shops (farm_id, title, level, is_open, created_at, updated_at) VALUES ($1, '亂取的標題', 1, true, now(), now())", farmID)
		return err
	})
	code, raw := e.callRaw("GET", "/api/monitor/market", nil)
	var v map[string]any
	if err := json.Unmarshal(raw, &v); code != 200 || err != nil || len(v["shops"].([]any)) != 1 || len(v["trades"].([]any)) != 0 {
		t.Fatal(code, string(raw))
	}
	target := "/api/admin/market/shops/" + itoa(int(farmID))
	if e.status("POST", target, map[string]any{"action": "close", "reason": "違規"}) != 401 {
		t.Fatal("未登入應該 401")
	}
	e.login()
	code, v = e.call("POST", target, map[string]any{"action": "close", "reason": "違規"})
	if code != 200 || v["admin_closed"] != true || v["is_open"] != false {
		t.Fatal(code, v)
	}
	code, v = e.call("POST", target, map[string]any{"action": "reset_title", "reason": "標題不當"})
	if code != 200 || v["title"] == "亂取的標題" {
		t.Fatal(code, v)
	}
	code, v = e.call("POST", target, map[string]any{"action": "reopen", "reason": "申訴通過"})
	if code != 200 || v["admin_closed"] != false {
		t.Fatal(code, v)
	}
	for _, c := range []struct {
		target string
		body   map[string]any
		want   int
	}{
		{target, map[string]any{"action": "delete", "reason": "x"}, 422},
		{target, map[string]any{"action": "close"}, 422},
		{target, map[string]any{"action": "close", "reason": ""}, 422},
		{"/api/admin/market/shops/abc", map[string]any{"action": "close", "reason": "x"}, 422},
		{"/api/admin/market/shops/999999", map[string]any{"action": "close", "reason": "x"}, 404},
	} {
		if got := e.status("POST", c.target, c.body); got != c.want {
			t.Fatal(c.target, c.body, got, c.want)
		}
	}
}
