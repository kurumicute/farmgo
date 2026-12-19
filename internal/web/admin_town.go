package web

// 群組小鎮（Go 版新增，2026-11-29）：各群組建築一覽與詳情（唯讀），管理員調整建築（寫入管理操作紀錄）。

import (
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"

	"farmgm/internal/game/town"
	"farmgm/internal/services"
)

var townCodeRe = regexp.MustCompile(`^[a-z]{2,20}$`)

func (a *App) townRoutes() {
	a.mux.HandleFunc("GET /api/monitor/towns", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.monitor.Towns(ctxOf(r))
		respondValue(w, r, v, err)
	})
	a.mux.HandleFunc("GET /api/monitor/towns/{group_id}", func(w http.ResponseWriter, r *http.Request) {
		p := newParams(w, r)
		id := p.pathID("group_id")
		if !p.ok() {
			return
		}
		v, err := a.monitor.TownDetail(ctxOf(r), id)
		respond(w, r, v, err, "找不到這個群組。")
	})
	a.adminRoute("PUT /api/admin/towns/{group_id}/buildings/{code}", a.adjustTownBuilding)
}

type townAdjustBody struct {
	Level    json.Number `json:"level"`
	RunHours json.Number `json:"run_hours"`
	Fund     json.Number `json:"fund"`
	Progress json.Number `json:"progress"`
	Paused   *bool       `json:"paused"` // false = 取消投票暫停（2026-12-19）；true = 直接暫停
	Reason   *string     `json:"reason"`
}

func (a *App) adjustTownBuilding(w http.ResponseWriter, r *http.Request, actor string) {
	p := newParams(w, r)
	id := p.pathID("group_id")
	code := r.PathValue("code")
	if !townCodeRe.MatchString(code) {
		p.fail(badParam("參數 code 必須是建築代碼（%s）。", "market、windmill、lab、shrine、seedlab"))
	}
	if !p.ok() {
		return
	}
	var body townAdjustBody
	if !decodeBody(w, r, &body) {
		return
	}
	v := newBodyCheck()
	in := services.TownAdjust{
		Level:    intPtr(v.optInt("level", body.Level, 0, town.MaxLevel)),
		Fund:     intPtr(v.optInt("fund", body.Fund, 0, 1_000_000_000_000)),
		Progress: intPtr(v.optInt("progress", body.Progress, 0, 1_000_000_000_000)),
		Paused:   body.Paused,
		Reason:   v.optStr("reason", body.Reason, "", 0, services.AdminReasonMaxLen, nil),
	}
	if body.RunHours != "" {
		h, err := strconv.ParseFloat(string(body.RunHours), 64)
		if err != nil || math.IsNaN(h) || h < 0 || h > 24*365 {
			v.fail("run_hours 必須是 0～8760 的數字。")
		} else {
			in.RunHours = &h
		}
	}
	if !v.ok(w) {
		return
	}
	res, err := a.admin.AdjustTownBuilding(ctxOf(r), actor, id, code, in)
	respondValue(w, r, res, err)
}
