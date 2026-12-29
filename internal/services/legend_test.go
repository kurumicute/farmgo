package services

// 🌠 傳說海域與深海的魚群動向（2026-12-28）：出航條件、魚影、星光、共鳴、放棄、道具、熟練度、星海龍骨。

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/internal/game/boat"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

const legendFee = 30_000

// legendCrew n 個可以去傳說海域的玩家（農場 Lv.30、兩種餌都有）；第 1 個有星海方舟。
func (e *env) legendCrew(n int) []int64 {
	e.t.Helper()
	ids := e.crew(n)
	for _, pid := range ids {
		e.ok(e.f.BuyFishingGear(e.ctx, pid, "lure_jig", 50))
		e.ok(e.f.EquipFishingGear(e.ctx, pid, "deep_sea_bait"))
	}
	e.boatOf(ids[0], boat.LevelLegend)
	return ids
}

// legendTrip 一個人出航到傳說海域。
func (e *env) legendTrip() int64 {
	e.t.Helper()
	pid := e.legendCrew(1)[0]
	e.ok(e.f.CreateParty(e.ctx, pid, fishing.SpotLegend))
	if v := e.ready(pid); v.Phase != PhaseAim || v.Aim == nil || v.Aim.Spot != fishing.SpotLegend || v.Aim.Size == "" || len(v.Aim.Choices) != 3 || v.Aim.Choices[2].Bet != boat.BetOf(fishing.MethodLure) {
		e.t.Fatalf("%+v", v)
	}
	return pid
}

// setShadow 把目前的魚影換成指定的稀有度。
func (e *env) setShadow(pid int64, rarity string) {
	e.t.Helper()
	e.exec(`UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{shadow}', jsonb_build_object('rarity', $2::text))::json
		WHERE tool_code = 'fishing_boat' AND farm_id = (SELECT id FROM farms WHERE player_id = $1)`, pid, rarity)
}

// lastState 最近一竿存在資料庫的狀態。
func (e *env) lastState(pid int64) fishing.State {
	e.t.Helper()
	var s fishing.State
	raw := e.text("SELECT state::text FROM fishing_sessions s JOIN farms f ON f.id = s.farm_id WHERE f.player_id = $1 ORDER BY s.id DESC LIMIT 1", pid)
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

// hookWith 選釣法拋竿、等到上鉤、拉竿。
func (e *env) hookWith(pid int64, method string) FishingView {
	e.t.Helper()
	v := e.view(e.f.StartFishingWith(e.ctx, pid, method))
	if v.Phase != "waiting" {
		e.t.Fatalf("%+v", v)
	}
	e.clock.Set(v.BiteAt)
	return e.view(e.f.HookFish(e.ctx, pid, v.ID))
}

// legendFight 拉到結束：竄動照正確的方向（從資料庫讀），換層一律提竿，其他照提示。
func (e *env) legendFight(pid int64, v FishingView) FishingView {
	e.t.Helper()
	for range 300 {
		if v.Phase != "fighting" {
			return v
		}
		action := ""
		if s := e.lastState(pid); s.Dodge != nil {
			action = *s.Dodge
		} else if v.Shift != "" {
			action = fishing.ShiftRise
		} else {
			action = fishing.SmartAction(v.PolicyState(), fishing.Difficulty{}, bamboo)
		}
		v = e.view(e.f.FishingAction(e.ctx, pid, v.ID, action, v.Turn))
	}
	e.t.Fatal("拉扯沒有結束")
	return v
}

// 出航條件：船長農場 Lv.16＋Lv.6 漁船（或出航券）、船員 Lv.13、兩種餌都要帶、最多 4 人、每人每天 1 次。
func TestLegendPartyRules(t *testing.T) {
	e := setup(t)
	ids := e.legendCrew(6)
	cap1 := ids[0]
	sea := fishing.SpotLegend
	e.farmLevel(cap1, 15, 1_000_000)
	_, err := e.f.CreateParty(e.ctx, cap1, sea)
	wantMsg(t, err, gameerr.Validation, "Lv.16")
	e.farmLevel(cap1, 16, 1_000_000)
	_, err = e.f.DepartFishing(e.ctx, cap1, sea)
	wantKind(t, err, gameerr.Validation) // 只能組隊去
	_, err = e.f.CreateParty(e.ctx, ids[5], sea)
	wantKind(t, err, gameerr.Validation) // 沒有船也沒有券
	e.ok(e.f.CreateParty(e.ctx, cap1, sea))
	room := e.sail(cap1).Room
	if room.MaxCrew != 4 || room.Fee != legendFee {
		t.Fatalf("%+v", room)
	}
	e.farmLevel(ids[1], 12, 1_000_000)
	_, err = e.f.JoinParty(e.ctx, ids[1], room.ID)
	wantMsg(t, err, gameerr.Validation, "Lv.13")
	e.farmLevel(ids[1], 13, 1_000_000)
	e.exec("UPDATE farm_fishing_gear SET quantity = 0 WHERE gear_code = 'lure_jig' AND farm_id = (SELECT id FROM farms WHERE player_id = $1)", ids[1])
	_, err = e.f.JoinParty(e.ctx, ids[1], room.ID)
	wantMsg(t, err, gameerr.Validation, "鐵板假餌")
	e.ok(e.f.BuyFishingGear(e.ctx, ids[1], "lure_jig", 5))
	for _, pid := range ids[1:4] {
		e.ok(e.f.JoinParty(e.ctx, pid, room.ID))
		e.ready(pid)
	}
	_, err = e.f.JoinParty(e.ctx, ids[4], room.ID)
	wantMsg(t, err, gameerr.Validation, "滿了")
	v := e.ready(cap1)
	if v.Phase != PhaseAim || len(v.Crew.Members) != 4 {
		t.Fatalf("%+v", v)
	}
	if st := e.boatState(ids[1]); st.SpotAt(e.clock.Now()) != sea || st.Shadow != nil && st.Shadow.Rarity == "" || !st.LegendVisited(e.clock.Now()) {
		t.Fatalf("%+v", st)
	}
	if ov := e.fov(ids[1]); ov.Aim == nil || ov.Aim.Size == "" {
		t.Fatalf("船員也有自己的魚影：%+v", ov.Aim)
	}
	// 同一天不能再去，有券也一樣；還是可以去深海
	for _, pid := range ids[:4] {
		e.ok(e.f.LeaveParty(e.ctx, pid))
	}
	e.clock.Advance(4 * 3600)
	e.settleMine(cap1)
	e.farmLevel(cap1, 16, 1_000_000)
	e.give(cap1, boat.ItemTicketLegend, 1)
	_, err = e.f.CreateParty(e.ctx, cap1, sea)
	wantMsg(t, err, gameerr.Validation, "今天已經去過")
	if s := e.sail(cap1); !s.LegendVisited || s.Party[2].Ready || !s.Party[1].Ready {
		t.Fatalf("%+v", s.Party)
	}
	e.clock.Advance(24 * 3600)
	if s := e.sail(cap1); s.LegendVisited || !s.Party[2].Ready {
		t.Fatalf("隔天重置：%+v", s.Party)
	}
}

// 🎫 出航券：沒有星海方舟也能當船長，出發才用掉。
func TestLegendTicket(t *testing.T) {
	e := setup(t)
	pid := e.legendCrew(2)[1]
	e.give(pid, boat.ItemTicketLegend, 2)
	e.ok(e.f.CreateParty(e.ctx, pid, fishing.SpotLegend))
	if v := e.ready(pid); v.Phase != PhaseAim || e.itemQty(pid, boat.ItemTicketLegend) != 1 || e.gold(pid) >= 1_000_000 {
		t.Fatalf("%+v", v)
	}
	if st := e.boatState(pid); st.ShipLevel != boat.LevelLegend || st.Level != 0 {
		t.Fatalf("%+v", st)
	}
}

// 釣法沒有對錯：自動換魚餌、魚影決定稀有度、釣法決定魚種；沒有引魚；絕招用完就沒有；熟練度、共鳴 +1；換下一個魚影。
func TestLegendAnyMethod(t *testing.T) {
	e := setup(t)
	pid := e.legendTrip()
	e.setShadow(pid, "legendary")
	if v := e.view(e.f.StartFishing(e.ctx, pid)); v.Phase != PhaseAim || e.gearQty(pid, "deep_sea_bait") != 50 {
		t.Fatalf("沒選釣法不拋竿、不扣魚餌：%+v", v)
	}
	v := e.hookWith(pid, fishing.MethodLure)
	if ov := e.fov(pid); ov.Bait.Code != boat.JigCode {
		t.Fatal("要自動換成鐵板假餌", ov.Bait.Code)
	}
	if v.Phase != "fighting" || !v.Matched || v.SkillsLeft != 2 || !strings.Contains(*v.LastText, "魚鱗透著微光") {
		t.Fatalf("%+v", v)
	}
	used := 0
	for v.Phase == "fighting" && used < 2 { // 絕招用 2 次之後就沒有了（歸零的欄位要真的清掉）
		if !v.SkillReady {
			s := e.lastState(pid)
			action := fishing.SmartAction(v.PolicyState(), fishing.Difficulty{}, bamboo)
			if s.Dodge != nil {
				action = *s.Dodge
			} else if v.Shift != "" {
				action = fishing.ShiftTwitch
			}
			v = e.view(e.f.FishingAction(e.ctx, pid, v.ID, action, v.Turn))
			continue
		}
		v = e.view(e.f.FishingAction(e.ctx, pid, v.ID, fishing.ActionSkill, v.Turn))
		used++
		if v.SkillsLeft != 2-used || e.lastState(pid).Skills != 2-used {
			t.Fatalf("用了 %d 次：%+v", used, v)
		}
	}
	if v.Phase == "fighting" {
		if _, err := e.f.FishingAction(e.ctx, pid, v.ID, fishing.ActionSkill, v.Turn); err == nil {
			t.Fatal("絕招用完了")
		}
	}
	v = e.legendFight(pid, v)
	if v.Status != "landed" || !slices.Contains([]string{"leviathan", "star_eater_shark"}, v.Fish.Code) || v.Aim == nil || v.Aim.Resonance != 1 || v.Aim.Size == "" {
		t.Fatalf("%+v", v)
	}
	st := e.boatState(pid)
	if st.Resonance != 1 || st.Mastery[fishing.MethodLure] != 1 || st.ShadowSession != v.ID {
		t.Fatalf("%+v", st)
	}
	if n := e.scalar("SELECT count(*) FROM farm_fish WHERE party_id IS NOT NULL AND rarity = 'legendary'"); n != 1 {
		t.Fatal("要進共用魚艙", n)
	}
	// 再看一次畫面不會重抽魚影
	e.setShadow(pid, "epic")
	if again := e.fov(pid).Aim; again.Rarity != "epic" || e.boatState(pid).Shadow.Rarity != "epic" {
		t.Fatal(again)
	}
	// 換回底釣：自動換回深海誘餌，釣到的是底釣的史詩魚
	if v = e.hookWith(pid, fishing.MethodBottom); v.Phase != "fighting" || v.Rarity != "epic" || e.fov(pid).Bait.Code != "deep_sea_bait" || v.SkillsLeft != 1 {
		t.Fatalf("%+v", v)
	}
}

// 🌌 星光：隨波輕漂是原價；亮起來、暗下去時售價照倍數變，畫面寫出結果，進魚艙的價錢也一樣。
func TestLegendBetPrice(t *testing.T) {
	land := func(method string, pct ...int) (int, string) {
		e := setup(t)
		pid := e.legendTrip()
		e.mustFeature(boat.ConfigKey, featurecfg.Value{"legend_bet_pct": pct, "event_trip_bp": 0}) // 100 = 一定亮，0 = 一定暗；關掉隨機事件
		e.setShadow(pid, "epic")
		v := e.legendFight(pid, e.hookWith(pid, method))
		if v.Status != "landed" {
			t.Fatalf("%+v", v)
		}
		if n := e.scalar("SELECT price FROM farm_fish ORDER BY id DESC LIMIT 1"); n != v.Fish.Price {
			t.Fatal("魚艙的價錢", n, v.Fish.Price)
		}
		return v.Fish.Price, v.Boat
	}
	if _, note := land(fishing.MethodFloat, 100, 50, 20); strings.Contains(note, "魚價 ×") {
		t.Error("隨波輕漂不用說明星光", note)
	}
	for _, m := range []string{fishing.MethodBottom, fishing.MethodLure} {
		b := boat.BetOf(m)
		win, won := land(m, 100, 100, 100)
		lose, lost := land(m, 100, 0, 0)
		featurecfg.Reset()
		if !strings.HasPrefix(won, strings.TrimSuffix(fishing.StarBright[m], "%s")) || !strings.HasPrefix(lost, strings.TrimSuffix(fishing.StarDim[m], "%s")) {
			t.Error(m, won, lost)
		}
		if ratio, want := float64(win)/float64(lose), float64(b.Win)/float64(b.Lose); ratio < want*0.99 || ratio > want*1.01 {
			t.Errorf("%s 亮 %d、暗 %d，差 %.2f 倍，應該是 %.2f 倍", m, win, lose, ratio, want)
		}
	}
}

// 魚影什麼時候換：還沒上鉤就收竿、沒及時拉竿都不換；上鉤後放棄，下一個一定是普通魚。
func TestLegendShadowKeptOrReplaced(t *testing.T) {
	e := setup(t)
	pid := e.legendTrip()
	e.setShadow(pid, "legendary")
	v := e.view(e.f.StartFishingWith(e.ctx, pid, fishing.MethodLure))
	e.giveUp(pid, v)
	if st := e.boatState(pid); st.Shadow.Rarity != "legendary" {
		t.Fatal("還沒上鉤就收竿", st.Shadow)
	}
	v = e.view(e.f.StartFishingWith(e.ctx, pid, fishing.MethodLure))
	e.clock.Set(v.ReactDeadline.Add(time.Minute))
	if v = *must[*FishingView](t)(e.f.FishingState(e.ctx, pid)); v.Status != "missed" || v.Aim == nil || e.boatState(pid).Shadow.Rarity != "legendary" {
		t.Fatalf("沒及時拉竿：%+v", v)
	}
	for range 5 { // 上鉤後放棄：傳說魚影換成普通魚影，共鳴不會用掉
		e.setShadow(pid, "legendary")
		e.exec("UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{resonance}', '5')::json WHERE tool_code = 'fishing_boat'")
		e.giveUp(pid, e.hookWith(pid, fishing.MethodLure))
		if ov := e.fov(pid); ov.Aim.Rarity != "common" || ov.Aim.Resonance != 5 || e.boatState(pid).Shadow.Rarity != "common" {
			t.Fatalf("%+v", ov.Aim)
		}
	}
}

// 魚餌用完：沒有鐵板假餌時不能選路亞（提示去補充），釣法和裝備都不變；沒有這種釣法時擋下。
func TestLegendBaits(t *testing.T) {
	e := setup(t)
	pid := e.legendTrip()
	e.exec("UPDATE farm_fishing_gear SET quantity = 0 WHERE gear_code = 'lure_jig'")
	_, err := e.f.StartFishingWith(e.ctx, pid, fishing.MethodLure)
	wantMsg(t, err, gameerr.InsufficientItems, "鐵板假餌")
	if ov := e.fov(pid); ov.Bait.Code != "deep_sea_bait" || ov.Active {
		t.Fatalf("%+v", ov.Bait)
	}
	_, err = e.f.StartFishingWith(e.ctx, pid, "dynamite")
	wantKind(t, err, gameerr.Validation)
	e.clock.Advance(3 * 3600) // 回航後按舊的按鈕
	_, err = e.f.StartFishingWith(e.ctx, pid, fishing.MethodBottom)
	wantMsg(t, err, gameerr.Validation, "結束")
}

// 🌟 幸運浮標：魚影立刻變成史詩；已經是史詩以上不能用；正在釣魚時留到下一個魚影。
func TestLegendLuckyFloat(t *testing.T) {
	e := setup(t)
	pid := e.legendTrip()
	e.give(pid, boat.ItemFloat, 3)
	e.setShadow(pid, "common")
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemFloat, true))
	if st := e.boatState(pid); st.Shadow.Rarity != "epic" || st.LuckyFloat || e.itemQty(pid, boat.ItemFloat) != 2 {
		t.Fatalf("%+v", st)
	}
	_, err := e.f.UseBoatItem(e.ctx, pid, boat.ItemFloat, true)
	wantKind(t, err, gameerr.Validation)
	e.setShadow(pid, "common")
	v := e.hookWith(pid, fishing.MethodLure)
	e.ok(e.f.UseBoatItem(e.ctx, pid, boat.ItemFloat, true))
	if st := e.boatState(pid); st.Shadow.Rarity != "common" || !st.LuckyFloat {
		t.Fatalf("%+v", st)
	}
	e.legendFight(pid, v)
	if st := e.boatState(pid); st.LuckyFloat || (st.Shadow.Rarity != "epic" && st.Shadow.Rarity != "legendary") {
		t.Fatalf("%+v", st)
	}
}

// 共鳴滿 5 格：下一個魚影至少史詩，共鳴重新累積。
func TestLegendResonance(t *testing.T) {
	e := setup(t)
	pid := e.legendTrip()
	e.exec("UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{resonance}', '4')::json WHERE tool_code = 'fishing_boat'")
	e.setShadow(pid, "common")
	v := e.legendFight(pid, e.hookWith(pid, fishing.MethodLure))
	if v.Status != "landed" || !strings.Contains(v.Boat, "共鳴滿") || (v.Aim.Rarity != "epic" && v.Aim.Rarity != "legendary") || v.Aim.Resonance != 0 {
		t.Fatalf("%+v %+v", v, v.Aim)
	}
}

// 🌀 深海：魚群動向、跟對釣法的熟練度、星海龍骨（保底、每天上限）、鐵板假餌等於深海誘餌。
func TestAbyssSchoolAndKeel(t *testing.T) {
	e := setup(t)
	pid := e.legendCrew(1)[0]
	e.exec("UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{level}', '5')::json WHERE tool_code = 'fishing_boat'")
	e.mustFeature(boat.ConfigKey, featurecfg.Value{"event_coast_bp": 0, "event_trip_bp": 0, "bottle_coast_bp": 0, "bottle_trip_bp": 0, "keel_pity": 1})
	v := e.view(e.f.DepartFishing(e.ctx, pid, fishing.SpotAbyss))
	if v.Phase != PhaseAim || v.Aim.School == "" || v.Aim.Choices[0].Label != "🎈 懸浮釣" || v.Aim.Size != "" || v.Aim.Choices[2].Bet != (boat.Bet{}) || !strings.Contains(v.Trip, "出航") {
		t.Fatalf("%+v", v)
	}
	if v = *must[*FishingView](t)(e.f.FishingState(e.ctx, pid)); v.Phase != PhaseAim {
		t.Fatalf("重新整理還是選釣法：%+v", v)
	}
	if v = e.view(e.f.GoFishing(e.ctx, pid)); v.Phase != PhaseAim || v.Aim.School == "" { // 從魚塘按「開始釣魚」（2026-12-29）：先選釣法，不直接拋竿
		t.Fatalf("%+v", v)
	}
	st := e.boatState(pid)
	school, _ := st.School(e.clock.Now())
	odds := map[string]float64{}
	for _, m := range fishing.Methods { // 只有跟對的那一種機率比較高；鐵板假餌和深海誘餌一樣
		v = e.view(e.f.StartFishingWith(e.ctx, pid, m))
		if e.lastState(pid).Matched != (m == school) {
			t.Fatal(m, school)
		}
		e.giveUp(pid, v)
		odds[m] = e.fov(pid).Chances["epic"]
	}
	for _, m := range fishing.Methods {
		if m != school && odds[m] >= odds[school] {
			t.Fatal(school, odds)
		}
	}
	other := []float64{}
	for _, m := range fishing.Methods {
		if m != school {
			other = append(other, odds[m])
		}
	}
	if other[0] != other[1] {
		t.Fatal("沒跟對的兩種機率要一樣", odds)
	}
	for i := range 3 {
		school, _ = e.boatState(pid).School(e.clock.Now())
		v = e.legendFight(pid, e.hookWith(pid, school))
		if v.Status != "landed" || v.Aim == nil || v.Aim.School == "" {
			t.Fatalf("%+v", v)
		}
		if got := e.itemQty(pid, exploration.FishKeel); got != min(2, i+1) || strings.Contains(v.Boat, "星海龍骨") != (i < 2) {
			t.Fatal(i, got, v.Boat)
		}
	}
	total := 0
	for _, n := range e.boatState(pid).Mastery {
		total += n
	}
	if total != 3 {
		t.Fatal(e.boatState(pid).Mastery)
	}
}

// 升到星海方舟：300 萬＋星海龍骨 ×25＋農場 Lv.16。
func TestUpgradeToLegendBoat(t *testing.T) {
	e := setup(t)
	pid := e.legendCrew(1)[0]
	e.exec("UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{level}', '5')::json WHERE tool_code = 'fishing_boat'")
	e.give(pid, exploration.FishKeel, 25)
	e.farmLevel(pid, 15, 3_500_000)
	_, err := e.f.UpgradeBoat(e.ctx, pid)
	wantMsg(t, err, gameerr.Validation, "Lv.16")
	e.farmLevel(pid, 16, 3_500_000)
	if r := e.ok(e.f.UpgradeBoat(e.ctx, pid)); r.GoldDelta != -3_000_000 || e.boatState(pid).Level != 6 || e.itemQty(pid, exploration.FishKeel) != 0 {
		t.Fatalf("%+v", r)
	}
	if b := must[BoatView](t)(e.f.FishingBoat(e.ctx, pid)); b.Next != nil || b.Label != boat.Label(6) {
		t.Fatalf("%+v", b)
	}
}

// 幻想魚不能放魚塘；不算進「魚類圖鑑」「全部圖鑑」的成就，另外有自己的成就。
func TestLegendFishPondAndCodex(t *testing.T) {
	e := setup(t)
	pid := e.legendCrew(1)[0]
	farmID := e.scalar("SELECT id FROM farms WHERE player_id = $1", pid)
	before := e.scalar("SELECT count(*) FROM fish_types WHERE spot < 4")
	metrics := func() map[string]int {
		out := map[string]int{}
		for _, a := range must[AchievementView](t)(e.p.Achievements(e.ctx, pid)).Rows {
			out[a.Code] = a.Value
		}
		return out
	}
	m0 := metrics()
	e.exec("INSERT INTO farm_fish (farm_id, fish_code, rarity, weight_g, price, caught_at) VALUES ($1, 'sky_whale', 'legendary', 300000, 90000, $2)", farmID, e.clock.Now())
	id := int64(e.scalar("SELECT id FROM farm_fish WHERE farm_id = $1", farmID))
	e.ok(e.f.BuildPond(e.ctx, pid))
	e.exec("UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{level}', '8')::json WHERE farm_id = $1 AND tool_code = 'fish_pond'", farmID)
	_, err := e.f.PutFishInPond(e.ctx, pid, []int64{id})
	wantMsg(t, err, gameerr.Validation, "傳說海域")
	c := must[FishCodex](t)(e.f.FishCodex(e.ctx, pid))
	if c.Discovered != 1 || c.Total != before+30 {
		t.Fatal(c.Discovered, c.Total)
	}
	m1 := metrics()
	if m1["dream_fish_1"] != 1 || m1["dream_fish_all"] != 1 || m1["codex_fish_all"] != m0["codex_fish_all"] || m1["codex_fish_master"] != m0["codex_fish_master"] {
		t.Fatal(m1)
	}
}
