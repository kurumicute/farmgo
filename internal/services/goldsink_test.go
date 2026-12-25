package services

import (
	"strings"
	"testing"
	"time"

	"farmgm/internal/game/achievements"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/reputation"
	"farmgm/internal/game/specialshop"
)

// 名牌（2026-11-19）：商店名牌買一次就裝備；不販售的買不到；只能裝備擁有的。
func TestBadges(t *testing.T) {
	e := setup(t)
	pid := e.player()
	_, err := e.s.BuyBadge(e.ctx, pid, "clover")
	wantKind(t, err, gameerr.InsufficientGold)
	e.setGoldRecorded(pid, 100_000)
	if r := e.ok(e.s.BuyBadge(e.ctx, pid, "clover")); r.GoldDelta != -30_000 || !strings.Contains(r.Message, "🍀") {
		t.Fatal(r.Message)
	}
	_, err = e.s.BuyBadge(e.ctx, pid, "clover")
	wantKind(t, err, gameerr.AlreadyExists)
	_, err = e.s.BuyBadge(e.ctx, pid, "dragon")
	wantMsg(t, err, gameerr.Validation, "不在商店販售")
	_, err = e.s.EquipBadge(e.ctx, pid, "crown")
	wantMsg(t, err, gameerr.Validation, "還沒有")
	if b := must[map[int64]string](t)(e.s.PlayerBadges(e.ctx, []int64{pid})); b[pid] != "🍀" {
		t.Fatal(b)
	}
	e.ok(e.s.EquipBadge(e.ctx, pid, ""))
	if b := must[map[int64]string](t)(e.s.PlayerBadges(e.ctx, []int64{pid})); len(b) != 0 {
		t.Fatal(b)
	}
	v := must[BadgeView](t)(e.s.Badges(e.ctx, pid))
	if v.Equipped != "" || !v.Items[0].Owned || v.Items[0].Source != "shop" {
		t.Fatalf("%+v", v)
	}
	e.invariant()
}

// 農場聲望（2026-12-25 併進小鎮捐款）：捐給小鎮 1 金 = 1 點、升級發獎勵、不影響淨賺金幣；日報出現升級新聞與名牌。
// 以前捐給農會的聲望保留，從原本的點數繼續累積。
func TestTownDonationReputation(t *testing.T) {
	e := setup(t)
	home := e.group("主群組")
	pid := e.farmer("阿明", home)
	e.exec("UPDATE farms SET level = 10, reputation = 315000 WHERE player_id = $1", pid) // Lv.10 需要 316,228
	e.setGoldRecorded(pid, 2_000_000)
	netBefore := e.scalar("SELECT f.gold - s.non_operating_gold FROM farms f JOIN farm_stats s ON s.farm_id = f.id WHERE f.player_id = $1", pid)
	if v := must[TownView](t)(e.s.Town(e.ctx, pid)).Reputation; v.Level != 9 || v.NextNeed != 316_228 || v.NextReward == nil || v.NextReward.Level != 10 {
		t.Fatalf("%+v", v)
	}
	r := e.ok(e.s.DonateTown(e.ctx, pid, "market", "upgrade", 1_000)) // 還沒升級：不提聲望
	if strings.Contains(r.Message, "聲望") {
		t.Fatal(r.Message)
	}
	r = e.ok(e.s.DonateTown(e.ctx, pid, "market", "upgrade", 1_000))
	if !strings.Contains(r.Message, "聲望升到 **Lv.10**") || !strings.Contains(r.Message, "金穗") {
		t.Fatal(r.Message)
	}
	if n := e.scalar("SELECT f.gold - s.non_operating_gold FROM farms f JOIN farm_stats s ON s.farm_id = f.id WHERE f.player_id = $1", pid); n != netBefore {
		t.Fatal("捐款不應影響淨賺金幣", netBefore, n)
	}
	e.ok(e.s.EquipBadge(e.ctx, pid, "wheat")) // 聲望拿到的名牌可以裝備
	if v := must[TownView](t)(e.s.Town(e.ctx, pid)).Reputation; v.Level != 10 || v.Points != 317_000 || v.NextReward.Level != 15 {
		t.Fatalf("%+v", v)
	}
	// 隔天的日報：升級新聞＋名牌
	e.clock.Advance(24 * 3600)
	d := e.news(home, time.Time{})
	if !strings.Contains(d.Text, "捐款給小鎮，聲望升上 **Lv.10**") || !strings.Contains(d.Text, "🌾 **阿明的農場**") {
		t.Fatal(d.Text)
	}
	e.invariant()
}

func slicesHasTitle(list []TitleInfo, title string) bool {
	for _, x := range list {
		if x.Title == title {
			return true
		}
	}
	return false
}

// 聲望獎勵的稱號不可和成就、商店稱號重複。
func TestReputationTitlesUnique(t *testing.T) {
	used := map[string]bool{}
	for _, o := range specialshop.TitleShop() {
		used[o.Title] = true
	}
	for _, a := range achievements.BaseAchievements {
		used[a.Title] = true
	}
	for _, title := range reputation.Titles() {
		if used[title] || len([]rune(title)) > specialshop.TitleMaxLen {
			t.Fatal(title)
		}
	}
	if reputation.Level(0) != 0 || reputation.Level(10_000) != 1 || reputation.Level(316_228) != 10 || reputation.Level(316_227) != 9 {
		t.Fatal(reputation.Level(316_228))
	}
}

// 農場主題與寵物造型（2026-11-19）：主題買下就套用、可以換回預設；帽子與顏色要先買，每隻寵物各自設定。
func TestThemesAndPetLooks(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.setGoldRecorded(pid, 1_000_000)
	e.ok(e.r.BuyPet(e.ctx, pid, "cat"))
	if r := e.ok(e.s.BuyCosmetic(e.ctx, pid, "theme", "snow")); r.GoldDelta != -100_000 || !strings.Contains(r.Message, "已經套用") {
		t.Fatal(r.Message)
	}
	if st := e.status(pid); st.Theme != "snow" {
		t.Fatal(st.Theme)
	}
	_, err := e.s.SetTheme(e.ctx, pid, "night")
	wantMsg(t, err, gameerr.Validation, "還沒有")
	e.ok(e.s.SetTheme(e.ctx, pid, ""))
	if st := e.status(pid); st.Theme != "" {
		t.Fatal(st.Theme)
	}
	_, err = e.s.SetPetLook(e.ctx, pid, "cat", "hat", "crown")
	wantMsg(t, err, gameerr.Validation, "還沒有")
	_, err = e.s.SetPetLook(e.ctx, pid, "dog", "hat", "")
	wantMsg(t, err, gameerr.Validation, "還沒有狗狗")
	e.ok(e.s.BuyCosmetic(e.ctx, pid, "hat", "crown"))
	e.ok(e.s.BuyCosmetic(e.ctx, pid, "color", "pink"))
	_, err = e.s.BuyCosmetic(e.ctx, pid, "hat", "crown")
	wantKind(t, err, gameerr.AlreadyExists)
	e.ok(e.s.SetPetLook(e.ctx, pid, "cat", "hat", "crown"))
	e.ok(e.s.SetPetLook(e.ctx, pid, "cat", "color", "pink"))
	if st := e.status(pid); st.PetSkins["cat"].Hat != "crown" || st.PetSkins["cat"].Color != "pink" {
		t.Fatalf("%+v", st.PetSkins)
	}
	e.ok(e.s.SetPetLook(e.ctx, pid, "cat", "hat", ""))
	v := must[LooksView](t)(e.s.Looks(e.ctx, pid))
	if len(v.Pets) != 1 || v.Pets[0].Hat != "" || v.Pets[0].Color != "pink" || !v.Themes[0].Owned || v.Hats[5].Code != "crown" || !v.Hats[5].Owned {
		t.Fatalf("%+v", v)
	}
	e.invariant()
}
