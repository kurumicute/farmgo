package services

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"farmgm/i18n"
	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

// alwaysCommon 固定釣到第一條普通魚（回傳它的代碼與個性）。
func (e *env) alwaysCommon() (string, string) { return e.alwaysRarity("common") }

// alwaysRarity 固定釣到這個稀有度的第一條魚。
func (e *env) alwaysRarity(rarity string) (string, string) {
	e.t.Helper()
	var code, temper string
	pickFish = func(pools map[string][]models.FishType, _ string, _ fishing.RNG, _ func(models.FishType) float64) (models.FishType, bool) {
		f := pools[rarity][0]
		code, temper = f.Code, f.Temper
		return f, true
	}
	e.t.Cleanup(func() { pickFish = fishing.PickFishWeighted[models.FishType] })
	return code, temper
}

// setQuests 直接寫入委託（固定題目，方便測試）。
func (e *env) setQuests(pid int64, qs ...boat.Quest) {
	e.t.Helper()
	must[QuestBoard](e.t)(e.f.FishingQuests(e.ctx, pid)) // 先建立紀錄列
	st := boat.QuestState{Day: boat.QuestDay(e.clock.Now()), Quests: qs, NextID: 100}
	raw, err := json.Marshal(st.Encode())
	if err != nil {
		e.t.Fatal(err)
	}
	e.exec(`UPDATE farm_tools SET settings = $1::json WHERE tool_code = $2 AND farm_id = (SELECT id FROM farms WHERE player_id = $3)`,
		string(raw), boat.QuestToolCode, pid)
}

func TestFishingQuestsDaily(t *testing.T) {
	e := setup(t)
	pid := e.player()
	b := must[QuestBoard](t)(e.f.FishingQuests(e.ctx, pid))
	if len(b.Quests) != boat.QuestsPerDay || b.RerollCost != 0 || b.NPC == "" {
		t.Fatalf("%+v", b)
	}
	for _, q := range b.Quests {
		if q.Text == "" || !strings.HasPrefix(q.Reward, "💰 ") || q.Done || q.Claimed {
			t.Fatalf("%+v", q)
		}
	}
	again := must[QuestBoard](t)(e.f.FishingQuests(e.ctx, pid))
	if again.Quests[0].Text != b.Quests[0].Text {
		t.Fatal("同一天不會換")
	}
	ov := e.fov(pid)
	if ov.QuestsTotal != 3 || ov.QuestsDone != 0 || ov.QuestsClaimable != 0 {
		t.Fatalf("%+v", ov)
	}
	// 換委託：第 1 次免費，第 2 次 1,000
	e.setGold(pid, 5_000)
	gold := e.gold(pid)
	e.ok(e.f.RerollFishingQuest(e.ctx, pid, b.Quests[0].ID))
	if e.gold(pid) != gold {
		t.Fatal("first reroll free")
	}
	b = must[QuestBoard](t)(e.f.FishingQuests(e.ctx, pid))
	e.ok(e.f.RerollFishingQuest(e.ctx, pid, b.Quests[0].ID))
	if e.gold(pid) != gold-b.RerollCost || b.RerollCost != 1_000 {
		t.Fatal(e.gold(pid), b.RerollCost)
	}
	_, err := e.f.ClaimFishingQuest(e.ctx, pid, b.Quests[1].ID)
	wantKind(t, err, gameerr.Validation)
	// 隔天重新出題
	e.clock.Advance(24 * 3600)
	if b2 := must[QuestBoard](t)(e.f.FishingQuests(e.ctx, pid)); b2.RerollCost != 0 {
		t.Fatal(b2.RerollCost)
	}
}

// 委託直接寫出去哪裡釣，釣魚中心就看得到今天的委託（不用先打開委託頁，2026-12-24）。
func TestFishingQuestWhereAndOnFishingPage(t *testing.T) {
	e := setup(t)
	pid := e.sailor(1, "worm_bait")
	ov := e.fov(pid) // 還沒進過委託頁：打開釣魚中心就出題
	if len(ov.Quests) != boat.QuestsPerDay || ov.QuestsTotal != boat.QuestsPerDay {
		t.Fatalf("%+v", ov.Quests)
	}
	b := must[QuestBoard](t)(e.f.FishingQuests(e.ctx, pid))
	for i, q := range b.Quests {
		if q.Text != ov.Quests[i].Text || q.Where != ov.Quests[i].Where {
			t.Fatalf("%+v %+v", q, ov.Quests[i])
		}
	}
	types := must[map[string]models.FishType](t)(inTx(e.ctx, e.f.GameService, func(tx *db.Tx) (map[string]models.FishType, error) {
		_, m, err := questFishList(e.ctx, tx)
		return m, err
	}))
	var creek, bottom, tide string
	for code, ft := range types {
		switch {
		case ft.Spot == fishing.SpotCreek && ft.Predator:
			creek = code
		case ft.Spot == fishing.SpotCoast && ft.Layer == "bottom" && !ft.Predator:
			bottom = code
		}
		if ft.Tide != nil && *ft.Tide == fishing.TideRising {
			tide = code
		}
	}
	for _, c := range []struct {
		q    boat.Quest
		want []string
	}{
		{boat.Quest{Kind: boat.QFish, Fish: creek}, []string{"🏞️ 小溪・🎣 路亞容易"}},
		{boat.Quest{Kind: boat.QDeliver, Fish: bottom}, []string{"🌊 海岸・⚓ 底釣容易"}},
		{boat.Quest{Kind: boat.QMethod, Fish: bottom, Method: fishing.MethodBottom}, []string{"🌊 海岸"}},
		{boat.Quest{Kind: boat.QFish, Fish: tide}, []string{"🌊 海岸", "🌊 漲潮比較多"}},
		{boat.Quest{Kind: boat.QTemper, Temper: "school"}, []string{"🏞️ 小溪・"}},
		{boat.Quest{Kind: boat.QGiant}, []string{"任何釣點"}},
	} {
		got := questWhere(e.ctx, c.q, types)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%+v → %q，要有 %q", c.q, got, w)
			}
		}
		if c.q.Kind == boat.QMethod && strings.Contains(got, "底釣") {
			t.Errorf("釣法委託不重複寫釣法：%q", got)
		}
	}
}

func TestFishingQuestProgressAndClaim(t *testing.T) {
	e := setup(t)
	e.fisher(5)
	pid := e.player()
	e.equipStarter(pid, 20)
	e.setFishingSettings(successPct(100))
	e.alwaysCommon()
	if r := e.fight(pid, e.castAndHook(pid)); r.Status != "landed" {
		t.Fatal(r.Status)
	}
	code := e.text(`SELECT f.fish_code FROM farm_fish f JOIN farms m ON m.id = f.farm_id WHERE m.player_id = $1 LIMIT 1`, pid)
	temper := e.text(`SELECT temper FROM fish_types WHERE code = $1`, code)
	other := e.text(`SELECT code FROM fish_types WHERE rarity = 'legendary' AND code <> $1 LIMIT 1`, code) // 不會釣到的魚：進度不動
	e.setQuests(pid, boat.Quest{ID: 1, Kind: boat.QTemper, Temper: temper, Need: 2, Gold: 500},
		boat.Quest{ID: 2, Kind: boat.QFish, Fish: other, Need: 1, Gold: 500},
		boat.Quest{ID: 3, Kind: boat.QGiant, Need: 1, Gold: 700, Item: boat.QuestBottle})
	r := e.fight(pid, e.castAndHook(pid))
	if !strings.Contains(r.Boat, "📜 委託進度 1 / 2") {
		t.Fatalf("%q", r.Boat)
	}
	r = e.fight(pid, e.castAndHook(pid))
	if r.Boat == "" || !strings.Contains(r.Boat, "📜 委託完成") {
		t.Fatalf("%q", r.Boat)
	}
	if ov := e.fov(pid); ov.QuestsClaimable != 1 {
		t.Fatalf("%+v", ov)
	}
	gold := e.gold(pid)
	e.ok(e.f.ClaimFishingQuest(e.ctx, pid, 1))
	if e.gold(pid) != gold+500 || e.scalar(`SELECT count(*) FROM game_transactions WHERE event_type = 'quest_reward' AND item_code = 'fishing_quest'`) != 1 {
		t.Fatal(e.gold(pid))
	}
	_, err := e.f.ClaimFishingQuest(e.ctx, pid, 1)
	wantMsg(t, err, gameerr.Validation, "已經領過")
	if ov := e.fov(pid); ov.QuestsDone != 1 || ov.QuestsClaimable != 0 {
		t.Fatalf("%+v", ov)
	}
	// 指定魚的題目不寫重量（2026-12-26）
	for _, q := range must[QuestBoard](t)(e.f.FishingQuests(e.ctx, pid)).Quests {
		if q.Kind == boat.QFish && (!strings.HasPrefix(q.Text, "釣到 1 條") || strings.Contains(q.Text, "以上") || strings.Contains(q.Text, "kg")) {
			t.Fatal(q.Text)
		}
	}
}

func TestFishingQuestDeliver(t *testing.T) {
	e := setup(t)
	e.fisher(5)
	pid := e.player()
	e.equipStarter(pid, 20)
	e.setFishingSettings(successPct(100))
	e.alwaysCommon()
	for range 3 {
		if r := e.fight(pid, e.castAndHook(pid)); r.Status != "landed" {
			t.Fatal(r.Status)
		}
	}
	code := e.text(`SELECT f.fish_code FROM farm_fish f JOIN farms m ON m.id = f.farm_id WHERE m.player_id = $1
		GROUP BY f.fish_code ORDER BY count(*) DESC LIMIT 1`, pid)
	have := e.scalar(`SELECT count(*) FROM farm_fish f JOIN farms m ON m.id = f.farm_id WHERE m.player_id = $1 AND f.fish_code = $2`, pid, code)
	low := e.scalar("SELECT min_price FROM fish_types WHERE code = $1", code)
	e.exec("UPDATE farm_fish SET price = $2 WHERE fish_code = $1", code, low) // 都是最便宜的：剛好 have 條才夠
	e.setQuests(pid, boat.Quest{ID: 1, Kind: boat.QDeliver, Fish: code, Need: have, Gold: 300},
		boat.Quest{ID: 2, Kind: boat.QDeliver, Fish: code, Need: have + 1, Gold: 300})
	b := must[QuestBoard](t)(e.f.FishingQuests(e.ctx, pid))
	if !b.Quests[0].Done || b.Quests[1].Done || b.Claimable != 1 || b.Quests[0].InBasket != have ||
		b.Quests[0].Need != have*low || b.Quests[1].Have != have*low || b.Quests[1].Need != (have+1)*low {
		t.Fatalf("%+v", b)
	}
	_, err := e.f.ClaimFishingQuest(e.ctx, pid, 2)
	wantMsg(t, err, gameerr.Validation, "不夠")
	price := e.scalar(`SELECT COALESCE(SUM(f.price), 0) FROM farm_fish f JOIN farms m ON m.id = f.farm_id
		WHERE m.player_id = $1 AND f.fish_code = $2`, pid, code)
	pay := e.scalar(`SELECT COALESCE(SUM(f.price * $3 / 100), 0) FROM farm_fish f JOIN farms m ON m.id = f.farm_id
		WHERE m.player_id = $1 AND f.fish_code = $2`, pid, code, boat.Current().Quests.DeliverPct)
	gold := e.gold(pid)
	e.ok(e.f.ClaimFishingQuest(e.ctx, pid, 1))
	if e.gold(pid) != gold+300+pay || pay < price {
		t.Fatal(e.gold(pid)-gold, price)
	}
	if n := e.scalar(`SELECT count(*) FROM farm_fish f JOIN farms m ON m.id = f.farm_id WHERE m.player_id = $1 AND f.fish_code = $2
		AND f.sold_at IS NULL`, pid, code); n != 0 {
		t.Fatal(n)
	}
}

// 交魚看價值（2026-12-25）：大條的算比較多，交到夠為止，從最便宜的開始收；比最低價還便宜的魚照最低價算，所以交滿條數一定夠。
func TestFishingQuestDeliverByValue(t *testing.T) {
	e := setup(t)
	pid := e.player()
	low := e.scalar("SELECT min_price FROM fish_types WHERE code = 'loach'")
	quest := func() { e.setQuests(pid, boat.Quest{ID: 1, Kind: boat.QDeliver, Fish: "loach", Need: 3, Gold: 300}) }
	left := func() int {
		return e.scalar("SELECT count(*) FROM farm_fish WHERE fish_code = 'loach' AND sold_at IS NULL")
	}
	quest()
	e.addFish(pid, "loach", "common", 100, low*2-1)
	if q := must[QuestBoard](t)(e.f.FishingQuests(e.ctx, pid)).Quests[0]; q.Done || q.Need != low*3 || q.Have != low*2-1 || q.InBasket != 1 {
		t.Fatalf("%+v", q)
	}
	_, err := e.f.ClaimFishingQuest(e.ctx, pid, 1)
	wantMsg(t, err, gameerr.Validation, "要價值")
	e.addFish(pid, "loach", "common", 100, low+1)
	e.addFish(pid, "loach", "common", 100, low*9) // 最貴的留著
	gold, pct := e.gold(pid), boat.Current().Quests.DeliverPct
	r := e.ok(e.f.ClaimFishingQuest(e.ctx, pid, 1))
	if want := 300 + (low+1)*pct/100 + (low*2-1)*pct/100; e.gold(pid) != gold+want || left() != 1 || !strings.Contains(r.Message, "交出 2 條") {
		t.Fatal(r.Message, e.gold(pid)-gold, want, left())
	}
	// 都是很便宜的魚：交滿 3 條就夠
	e.exec("DELETE FROM farm_fish")
	quest()
	for range 4 {
		e.addFish(pid, "loach", "common", 100, 1)
	}
	e.ok(e.f.ClaimFishingQuest(e.ctx, pid, 1))
	if left() != 1 {
		t.Fatal(left())
	}
}

// 委託的題目、獎勵、訊息：英文不留中文（各種題目、各個釣點都出一次）。
func TestFishingQuestsEnglish(t *testing.T) {
	e := setup(t)
	pid := e.player()
	en := i18n.WithLang(e.ctx, "en")
	han := regexp.MustCompile(`\p{Han}`)
	seen := map[string]bool{}
	for level := range boat.MaxLevel + 1 {
		e.exec(`DELETE FROM farm_tools WHERE tool_code = $1`, boat.QuestToolCode)
		e.exec(`DELETE FROM farm_tools WHERE tool_code = $1`, boat.ToolCode)
		if level > 0 {
			e.exec(`INSERT INTO farm_tools (farm_id, tool_code, settings, acquired_at) SELECT id, $2, json_build_object('level', $3::int), now()
				FROM farms WHERE player_id = $1`, pid, boat.ToolCode, level)
		}
		for seed := range uint64(15) {
			e.fisher(seed)
			e.clock.Advance(24 * 3600)
			b := must[QuestBoard](t)(e.f.FishingQuests(en, pid))
			for _, q := range b.Quests {
				seen[q.Kind] = true
				for _, s := range []string{q.Text, q.Reward, q.Expires, b.NPC} {
					if han.MatchString(s) || strings.Contains(s, "%!") {
						t.Fatalf("%s: %q", q.Kind, s)
					}
				}
			}
		}
	}
	if len(seen) != len(boat.QuestKinds) {
		t.Fatal(seen)
	}
}

func noviceOn(t *testing.T) {
	old := boat.NoviceEnabled
	boat.NoviceEnabled = true
	t.Cleanup(func() { boat.NoviceEnabled = old })
}

// 🪜 新手逐步開放（第 9 批）：一開始只有教學委託、只有群游和鑽洞會出招、不能收尾、不能換釣法；
// 釣到 20 條開放其他個性與收尾；買漁船後開放每天的委託與釣法。
func TestNoviceStagesAndTutorials(t *testing.T) {
	e := setup(t)
	noviceOn(t)
	e.fisher(5)
	pid := e.player()
	e.equipStarter(pid, 50)
	e.setFishingSettings(successPct(100))
	b := must[QuestBoard](t)(e.f.FishingQuests(e.ctx, pid))
	if !b.DailyLocked || len(b.Quests) != 0 || len(b.Tutorials) != 1 || b.Tutorials[0].Kind != boat.TCatch {
		t.Fatalf("%+v", b)
	}
	if ov := e.fov(pid); ov.QuestsTotal != 0 {
		t.Fatalf("%+v", ov)
	}
	_, err := e.f.SetFishingMethod(e.ctx, pid, fishing.MethodBottom)
	wantMsg(t, err, gameerr.Validation, "漁船")
	// 新手期：跳躍的魚當成群游，不能收尾
	pickFish = func(pools map[string][]models.FishType, _ string, _ fishing.RNG, _ func(models.FishType) float64) (models.FishType, bool) {
		for _, pool := range pools {
			for _, f := range pool {
				if !slices.Contains(boat.NoviceTempers, f.Temper) {
					return f, true
				}
			}
		}
		t.Fatal("沒有新手期不出招的魚")
		return models.FishType{}, false
	}
	t.Cleanup(func() { pickFish = fishing.PickFishWeighted[models.FishType] })
	v := e.castAndHook(pid)
	if temper := e.text(`SELECT state::json->>'temper' FROM fishing_sessions WHERE id = $1`, v.ID); temper != "school" {
		t.Fatal(temper)
	}
	for v.Phase == "fighting" {
		if len(v.FinishOptions) > 0 {
			t.Fatal("新手期不能收尾")
		}
		v = e.view(e.f.FishingAction(e.ctx, pid, v.ID, fishing.SmartAction(v.PolicyState(), fishing.Difficulty{}, bamboo), v.Turn))
	}
	for range 2 {
		e.fight(pid, e.castAndHook(pid))
	}
	b = must[QuestBoard](t)(e.f.FishingQuests(e.ctx, pid))
	if !b.Tutorials[0].Done || b.Claimable != 1 {
		t.Fatalf("%+v", b.Tutorials)
	}
	gold := e.gold(pid)
	e.ok(e.f.ClaimFishingQuest(e.ctx, pid, b.Tutorials[0].ID))
	if e.gold(pid) != gold+500 {
		t.Fatal(e.gold(pid) - gold)
	}
	if b = must[QuestBoard](t)(e.f.FishingQuests(e.ctx, pid)); len(b.Tutorials) != 0 {
		t.Fatal("領過的教學委託不列")
	}
	// 第 20 條：開放其他個性、收尾，多一個抄網教學委託
	have := e.scalar(`SELECT count(*) FROM farm_fish f JOIN farms m ON m.id = f.farm_id WHERE m.player_id = $1`, pid)
	e.exec(`INSERT INTO farm_fish (farm_id, fish_code, rarity, weight_g, price, caught_at)
		SELECT f.farm_id, f.fish_code, f.rarity, f.weight_g, f.price, f.caught_at FROM farm_fish f JOIN farms m ON m.id = f.farm_id,
		generate_series(1, $2) WHERE m.player_id = $1 AND f.id = (SELECT min(id) FROM farm_fish)`, pid, boat.NoviceCatches-1-have)
	e.exec(`UPDATE farm_fish SET sold_at = now(), sold_price = price WHERE sold_at IS NULL`) // 賣掉的魚也算累計條數；騰出魚簍
	r := e.fight(pid, e.castAndHook(pid))
	if !strings.Contains(r.Boat, "🆕 解鎖了") {
		t.Fatalf("%q", r.Boat)
	}
	v = e.castAndHook(pid)
	if temper := e.text(`SELECT state::json->>'temper' FROM fishing_sessions WHERE id = $1`, v.ID); temper == "school" {
		t.Fatal("第 20 條之後照魚的個性")
	}
	e.giveUp(pid, v)
	b = must[QuestBoard](t)(e.f.FishingQuests(e.ctx, pid))
	if len(b.Tutorials) != 1 || b.Tutorials[0].Kind != boat.TNet || !b.DailyLocked {
		t.Fatalf("%+v", b)
	}
	// 買漁船：每天的委託、底釣與漲潮教學
	e.farmLevel(pid, 30, 10_000_000)
	res := e.ok(e.f.UpgradeBoat(e.ctx, pid))
	if !strings.Contains(res.Message, "🆕 解鎖了") {
		t.Fatal(res.Message)
	}
	b = must[QuestBoard](t)(e.f.FishingQuests(e.ctx, pid))
	if b.DailyLocked || len(b.Quests) != boat.QuestsPerDay || len(b.Tutorials) != 3 {
		t.Fatalf("%+v", b)
	}
	e.ok(e.f.SetFishingMethod(e.ctx, pid, fishing.MethodBottom))
	if ov := e.fov(pid); ov.QuestsTotal != 3 {
		t.Fatalf("%+v", ov)
	}
}
