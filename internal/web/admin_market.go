package web

// 玩家市集（Go 版新增，2026-12-18）：賣場、成交紀錄與成交特別多的玩家組合（唯讀監控），
// 管理員關閉／重新開放賣場、重設標題（寫入管理操作紀錄）。

import (
	"net/http"
	"regexp"

	"farmgm/internal/services"
)

var marketActionRe = regexp.MustCompile(`^(close|reopen|reset_title)$`)

func (a *App) marketRoutes() {
	a.mux.HandleFunc("GET /api/monitor/market", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.monitor.Market(ctxOf(r))
		respondValue(w, r, v, err)
	})
	a.adminRoute("POST /api/admin/market/shops/{farm_id}", a.adminMarketShop)
}

type marketShopBody struct {
	Action *string `json:"action"`
	Reason *string `json:"reason"`
}

func (a *App) adminMarketShop(w http.ResponseWriter, r *http.Request, actor string) {
	p := newParams(w, r)
	id := p.pathID("farm_id")
	if !p.ok() {
		return
	}
	var body marketShopBody
	if !decodeBody(w, r, &body) {
		return
	}
	v := newBodyCheck()
	action := v.str("action", body.Action, 1, 20, marketActionRe)
	reason := v.str("reason", body.Reason, 1, services.AdminReasonMaxLen, nil)
	if !v.ok(w) {
		return
	}
	res, err := a.admin.AdminMarketShop(ctxOf(r), actor, id, action, reason)
	respondValue(w, r, res, err)
}
