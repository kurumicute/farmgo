package web

import (
	"context"
	"encoding/json"
	"testing"

	"farmgm/internal/db"
	"farmgm/internal/repositories/repotest"
	"farmgm/internal/services"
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
	// 收購單（2026-12-25）：開著的玩家收購單、今天的官方收購（收滿了也列）與已付出的金幣；過期的不列
	repotest.Tx(t, e.d, func(ctx context.Context, tx *db.Tx) error {
		_, err := tx.Exec(ctx, `WITH o AS (INSERT INTO market_buy_orders (farm_id, kind, item_code, quality, qty_total, qty_left, unit_price, status,
				official_day, official_slot, created_at, expires_at)
			VALUES (NULL, 'crop', 'wheat', 'normal', 8, 0, 24, 'filled', '2026-01-01', 0, now(), '2099-01-01'),
				($1, 'material', 'wood', 'normal', 5, 5, 10, 'open', NULL, NULL, now(), '2099-01-01'),
				($1, 'material', 'wood', 'normal', 5, 5, 10, 'open', NULL, NULL, now(), '2000-01-01') RETURNING id, farm_id)
			INSERT INTO market_official_fills (order_id, farm_id, qty, total) SELECT id, $1, 2, 48 FROM o WHERE farm_id IS NULL`, farmID)
		return err
	})
	_, raw = e.callRaw("GET", "/api/monitor/market", nil)
	var orders struct {
		Orders []services.MarketOrderJSON `json:"orders"`
	}
	if err := json.Unmarshal(raw, &orders); err != nil || len(orders.Orders) != 2 {
		t.Fatal(err, string(raw))
	}
	if o := orders.Orders[0]; o.FarmID != nil || o.Paid != 48 || o.ItemName == "" || o.ItemName == "wheat" {
		t.Fatalf("%+v", o)
	}
	if o := orders.Orders[1]; o.FarmID == nil || *o.FarmID != farmID || o.Paid != 0 || o.QtyLeft != 5 {
		t.Fatalf("%+v", o)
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
