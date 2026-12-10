package web

import (
	"encoding/json"
	"testing"
	"time"
)

// 動物競賽專屬分頁（2026-12-10）：期別一覽（唯讀）；排期、修改、取消、保底基金要登入，參數要檢查。
func TestRaceAdminAPI(t *testing.T) {
	e := setupPlayer(t, 0.2)
	now := e.clock.Now()
	at := func(h float64) string { return now.Add(time.Duration(h * float64(time.Hour))).Format(time.RFC3339) }
	body := map[string]any{"starts_at": nil, "entry_close_at": at(2), "bet_close_at": at(3), "race_at": at(4),
		"heat_gap_minutes": 5, "tick_seconds": 10, "distance": "short", "reason": "測試"}

	code, raw := e.callRaw("GET", "/api/monitor/race/meets", nil)
	var list []map[string]any
	if err := json.Unmarshal(raw, &list); code != 200 || err != nil || len(list) != 0 {
		t.Fatal(code, string(raw))
	}
	if e.status("POST", "/api/admin/race/meets", body) != 401 || e.status("PUT", "/api/admin/race/fund", map[string]any{"balance": 1}) != 401 {
		t.Fatal("未登入應該 401")
	}
	e.login()
	code, v := e.call("POST", "/api/admin/race/meets", body)
	if code != 201 || v["phase"] != "entry" || v["distance"] != "short" || num(v["heat_gap_minutes"]) != 5 {
		t.Fatal(code, v)
	}
	id := itoa(num(v["id"]))
	for _, c := range []struct {
		method, target string
		body           map[string]any
		want           int
	}{
		{"POST", "/api/admin/race/meets", body, 400}, // 時間重疊（服務層的驗證錯誤）
		{"POST", "/api/admin/race/meets", map[string]any{"entry_close_at": at(2)}, 422},
		{"PUT", "/api/admin/race/meets/" + id, map[string]any{"entry_close_at": at(2), "bet_close_at": at(3), "race_at": at(4),
			"heat_gap_minutes": 2, "tick_seconds": 10}, 422},
		{"PUT", "/api/admin/race/meets/" + id, map[string]any{"entry_close_at": at(2), "bet_close_at": at(3), "race_at": at(4),
			"heat_gap_minutes": 5, "tick_seconds": 10, "distance": "far"}, 422},
		{"PUT", "/api/admin/race/meets/999999", body, 404},
		{"POST", "/api/admin/race/meets/" + id + "/cancel", map[string]any{"reason": ""}, 422},
		{"PUT", "/api/admin/race/fund", map[string]any{"balance": -1}, 422},
	} {
		if got := e.status(c.method, c.target, c.body); got != c.want {
			t.Fatal(c.method, c.target, c.body, got, c.want)
		}
	}
	body["race_at"] = at(5)
	if code, v := e.call("PUT", "/api/admin/race/meets/"+id, body); code != 200 || v["race_at"] == nil {
		t.Fatal(code, v)
	}
	if code, v := e.call("POST", "/api/admin/race/meets/"+id+"/cancel", map[string]any{"reason": "測試取消"}); code != 200 ||
		v["status"] != "canceled" || v["canceled_by"] == "" {
		t.Fatal(code, v)
	}
	if code, v := e.call("PUT", "/api/admin/race/fund", map[string]any{"balance": 1234, "reason": "補"}); code != 200 || num(v["balance"]) != 1234 {
		t.Fatal(code, v)
	}
	if code, v := e.call("GET", "/api/monitor/race", nil); code != 200 || num(v["fund"]) != 1234 || v["auto_schedule"] != true {
		t.Fatal(code, v)
	}
	if code, v := e.call("POST", "/api/admin/race/meets/replan", map[string]any{"reason": "重排"}); code != 200 || v["replanned"] == nil {
		t.Fatal(code, v)
	}
}
