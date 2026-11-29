package web

import (
	"context"
	"encoding/json"
	"testing"

	"farmgm/internal/db"
	"farmgm/internal/game/town"
	"farmgm/internal/repositories/repotest"
)

// 群組小鎮（2026-11-29）：各群組建築一覽與詳情（唯讀），管理員調整建築要登入、參數要檢查。
func TestTownAdminAPI(t *testing.T) {
	e := setupPlayer(t, 0.2)
	e.setGold(e.pid, 100_000)
	repotest.Tx(t, e.d, func(ctx context.Context, tx *db.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE farms SET level = 5 WHERE player_id = $1", e.pid)
		return err
	})
	e.ok(e.svc.DonateTown(e.ctx, e.pid, town.Market, town.KindUpgrade, 5_000))

	code, raw := e.callRaw("GET", "/api/monitor/towns", nil)
	var list []map[string]any
	if err := json.Unmarshal(raw, &list); code != 200 || err != nil || len(list) != 1 || num(list[0]["group_id"]) != int(e.home) {
		t.Fatal(code, string(raw))
	}
	detail := "/api/monitor/towns/" + itoa(int(e.home))
	code, v := e.call("GET", detail, nil)
	if code != 200 || len(v["records"].([]any)) != 1 || len(v["buildings"].([]any)) != len(town.Defs) {
		t.Fatal(code, v)
	}
	if e.status("GET", "/api/monitor/towns/999999", nil) != 404 || e.status("GET", "/api/monitor/towns/abc", nil) != 422 {
		t.Fatal("群組參數")
	}

	adjust := "/api/admin/towns/" + itoa(int(e.home)) + "/buildings/windmill"
	if e.status("PUT", adjust, map[string]any{"level": 2}) != 401 {
		t.Fatal("未登入應該 401")
	}
	e.login()
	code, v = e.call("PUT", adjust, map[string]any{"level": 2, "run_hours": 24, "reason": "測試"})
	if code != 200 || num(v["level"]) != 2 || v["state"] != "active" {
		t.Fatal(code, v)
	}
	for _, c := range []struct {
		target string
		body   map[string]any
		want   int
	}{
		{adjust, map[string]any{"level": 11}, 422},
		{adjust, map[string]any{"run_hours": -1}, 422},
		{adjust, map[string]any{"run_hours": "abc"}, 422},
		{adjust, map[string]any{}, 400},
		{"/api/admin/towns/" + itoa(int(e.home)) + "/buildings/CASTLE", map[string]any{"level": 1}, 422},
		{"/api/admin/towns/" + itoa(int(e.home)) + "/buildings/castle", map[string]any{"level": 1}, 404},
		{"/api/admin/towns/999999/buildings/market", map[string]any{"level": 1}, 404},
	} {
		if got := e.status("PUT", c.target, c.body); got != c.want {
			t.Fatal(c.target, c.body, got, c.want)
		}
	}
}
