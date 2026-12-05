package services

// 參觀農場＋按讚（Go 版新增，2026-12-04）：門檻、每日上限、同一人每天一次、不能讚自己、關閉參觀、離線摘要與人氣王。

import (
	"strings"
	"sync"
	"testing"

	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/visit"
)

func TestVisitAndLike(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	a, b := e.farmer("阿明", g), e.farmer("小美", g)
	fa, fb := e.status(a).FarmID, e.status(b).FarmID
	_, err := e.s.LikeFarm(e.ctx, g, a, fb, "like")
	wantMsg(t, err, gameerr.Validation, "Lv.5")
	e.exec("UPDATE farms SET level = 5, created_at = '2025-01-01'")

	list := must[VisitList](t)(e.s.VisitList(e.ctx, g, a, 1, ""))
	if len(list.Entries) != 1 || list.Entries[0].FarmID != fb || list.LikesLeft != 5 || list.CanLike != "" {
		t.Fatalf("%+v", list)
	}
	if l := must[VisitList](t)(e.s.VisitList(e.ctx, g, a, 1, "%")); len(l.Entries) != 0 {
		t.Fatal("搜尋字要跳脫 %", l.Entries)
	}
	e.welcome(b) // 記下上線時間
	gold := e.gold(a)
	if r := e.ok(e.s.LikeFarm(e.ctx, g, a, fb, "pretty")); !strings.Contains(r.Message, "金幣 +10") {
		t.Fatal(r.Message)
	}
	if e.gold(a)-gold != 10 || e.gold(b) != must[FarmStatus](t)(e.s.GetFarmStatus(e.ctx, b)).Gold {
		t.Fatal("按讚的人 +10 金")
	}
	_, err = e.s.LikeFarm(e.ctx, g, a, fb, "like")
	wantMsg(t, err, gameerr.AlreadyExists, "按過讚")
	_, err = e.s.LikeFarm(e.ctx, g, a, fa, "like")
	wantMsg(t, err, gameerr.Validation, "自己")
	v := must[VisitView](t)(e.s.VisitFarm(e.ctx, g, a, fb))
	if v.Popularity != 1 || v.LikedKind != "pretty" || v.LikesLeft != 4 || len(v.Status.Plots) == 0 {
		t.Fatalf("%+v", v)
	}
	if e.scalar("SELECT count(*) FROM game_transactions WHERE event_type = 'visit_like'") != 1 {
		t.Fatal("交易類型 visit_like")
	}
	// 離開 30 分鐘以上：摘要顯示新的讚，看過就歸零
	e.clock.Advance(3600)
	if text := e.welcome(b); !strings.Contains(text, "🏡 有人來參觀你的農場：🌸×1") {
		t.Fatal(text)
	}
	e.clock.Advance(3600)
	if strings.Contains(e.welcome(b), "🏡") {
		t.Fatal("看過就歸零")
	}
	// 關閉參觀
	e.ok(e.s.SetVisitHidden(e.ctx, b, true))
	_, err = e.s.VisitFarm(e.ctx, g, a, fb)
	wantMsg(t, err, gameerr.Validation, "不開放參觀")
	if l := must[VisitList](t)(e.s.VisitList(e.ctx, g, a, 1, "")); len(l.Entries) != 0 {
		t.Fatal("清單不列出")
	}
	// 其他伺服器的農場看不到
	other := e.farmer("路人", e.group("別的群組"))
	_, err = e.s.VisitFarm(e.ctx, g, a, e.status(other).FarmID)
	wantMsg(t, err, gameerr.NotFound, "找不到")
	e.invariant()
}

func TestLikeDailyLimitConcurrent(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	a := e.farmer("阿明", g)
	var targets []int64
	for _, n := range []string{"1", "2", "3", "4", "5", "6", "7"} {
		targets = append(targets, e.status(e.farmer("農夫"+n, g)).FarmID)
	}
	e.exec("UPDATE farms SET level = 5, created_at = '2025-01-01'")
	var wg sync.WaitGroup
	for _, id := range append(targets, targets...) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = e.s.LikeFarm(e.ctx, g, a, id, "like")
		}()
	}
	wg.Wait()
	if n := e.scalar("SELECT count(*) FROM farm_likes"); n != 5 {
		t.Fatal("每天最多 5 次（並行也一樣）", n)
	}
	if e.scalar("SELECT sum(total) FROM farm_popularity") != 5 {
		t.Fatal("人氣數要和按讚數相同")
	}
}

func TestPopularityKing(t *testing.T) {
	e := setup(t)
	g := e.group("主群組")
	star := e.farmer("小美", g)
	fans := []int64{e.farmer("甲", g), e.farmer("乙", g), e.farmer("丙", g)}
	e.exec("UPDATE farms SET level = 5, created_at = '2025-01-01'")
	week := visit.WeekStart(e.clock.Now())
	for _, f := range fans[:2] {
		e.ok(e.s.LikeFarm(e.ctx, g, f, e.status(star).FarmID, "strong"))
	}
	if n := must[int](t)(e.s.settlePopularityWeek(e.ctx, week)); n != 0 {
		t.Fatal("不到 3 人不頒發", n)
	}
	e.ok(e.s.LikeFarm(e.ctx, g, fans[2], e.status(star).FarmID, "like"))
	if n := must[int](t)(e.s.settlePopularityWeek(e.ctx, week)); n != 1 {
		t.Fatal(n)
	}
	if n := must[int](t)(e.s.settlePopularityWeek(e.ctx, week)); n != 0 {
		t.Fatal("名牌只給一次", n)
	}
	// 35 天後清除明細，人氣保留
	e.clock.Advance(36 * day)
	must[int](t)(e.s.settlePopularityWeek(e.ctx, visit.WeekStart(e.clock.Now())))
	if e.scalar("SELECT count(*) FROM farm_likes") != 0 || e.scalar("SELECT total FROM farm_popularity") != 3 {
		t.Fatal("清除明細")
	}
}
