package web

// 動物競賽（Go 版新增，2026-12-10 使用者要求的專屬分頁）：期別一覽（唯讀），管理員排期、改時間、取消、重排自動期別、調整保底基金。

import (
	"net/http"
	"time"

	"farmgm/internal/services"
)

func (a *App) raceRoutes() {
	a.mux.HandleFunc("GET /api/monitor/race/meets", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.monitor.RaceMeets(ctxOf(r), 30)
		respondValue(w, r, v, err)
	})
	a.adminRoute("POST /api/admin/race/meets", a.createRaceMeet)
	a.adminRoute("PUT /api/admin/race/meets/{meet_id}", a.updateRaceMeet)
	a.adminRoute("POST /api/admin/race/meets/{meet_id}/cancel", a.cancelRaceMeet)
	a.adminRoute("POST /api/admin/race/meets/replan", a.replanRaceMeets)
	a.adminRoute("PUT /api/admin/race/fund", a.setRaceFund)
}

func raceMeetFields() []field {
	return []field{
		datetime("starts_at").opt(nil).null(), // null = 現在開放報名
		datetime("entry_close_at"),
		datetime("bet_close_at"),
		datetime("race_at"),
		integer("heat_gap_minutes").rng(3, 60),
		integer("tick_seconds").rng(5, 30),
		enum("distance", "", "short", "mid", "long").opt(""),
		str("reason").opt("").length(0, services.AdminReasonMaxLen),
	}
}

func raceMeetInput(b map[string]any) services.RaceMeetInput {
	in := services.RaceMeetInput{EntryCloseAt: b["entry_close_at"].(time.Time), BetCloseAt: b["bet_close_at"].(time.Time),
		RaceAt: b["race_at"].(time.Time), HeatGapMinutes: b["heat_gap_minutes"].(int), TickSeconds: b["tick_seconds"].(int),
		Distance: b["distance"].(string), Reason: b["reason"].(string)}
	if s, ok := b["starts_at"].(time.Time); ok {
		in.StartsAt = &s
	}
	return in
}

func (a *App) createRaceMeet(w http.ResponseWriter, r *http.Request, actor string) {
	b, ok := parseBody(w, r, raceMeetFields()...)
	if !ok {
		return
	}
	v, err := a.admin.CreateRaceMeet(ctxOf(r), actor, raceMeetInput(b))
	respondCreated(w, r, v, err)
}

func raceMeetID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	p := newParams(w, r)
	id := p.pathID("meet_id")
	return id, p.ok()
}

func (a *App) updateRaceMeet(w http.ResponseWriter, r *http.Request, actor string) {
	id, ok := raceMeetID(w, r)
	if !ok {
		return
	}
	b, ok := parseBody(w, r, raceMeetFields()...)
	if !ok {
		return
	}
	v, err := a.admin.UpdateRaceMeet(ctxOf(r), actor, id, raceMeetInput(b))
	respondValue(w, r, v, err)
}

func (a *App) cancelRaceMeet(w http.ResponseWriter, r *http.Request, actor string) {
	id, ok := raceMeetID(w, r)
	if !ok {
		return
	}
	b, ok := parseBody(w, r, str("reason").length(1, services.AdminReasonMaxLen))
	if !ok {
		return
	}
	v, err := a.admin.CancelRaceMeet(ctxOf(r), actor, id, b["reason"].(string))
	respondValue(w, r, v, err)
}

func (a *App) setRaceFund(w http.ResponseWriter, r *http.Request, actor string) {
	b, ok := parseBody(w, r, integer("balance").rng(0, 1_000_000_000), str("reason").opt("").length(0, services.AdminReasonMaxLen))
	if !ok {
		return
	}
	v, err := a.admin.SetRaceFund(ctxOf(r), actor, int64(b["balance"].(int)), b["reason"].(string))
	respondValue(w, r, v, err)
}

// replanRaceMeets 還沒開放報名的自動期別照目前的自動排程規則重排時間（2026-12-10）。
func (a *App) replanRaceMeets(w http.ResponseWriter, r *http.Request, actor string) {
	b, ok := parseBody(w, r, str("reason").opt("").length(0, services.AdminReasonMaxLen))
	if !ok {
		return
	}
	n, err := a.admin.ReplanRaceMeets(ctxOf(r), actor, b["reason"].(string))
	respondValue(w, r, map[string]int{"replanned": n}, err)
}
