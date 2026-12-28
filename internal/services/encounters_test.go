package services

// 🎲 遭遇（2026-12-28）：每個選項的結果、只能選一次、只能選自己的、拋下一竿就結束、答案不會傳到畫面。

import (
	"encoding/json"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"

	"farmgm/i18n"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

// onlyEncounter 只開 code 這種遭遇，每條魚都遇到；隨機事件與漂流瓶關掉。
func (e *env) onlyEncounter(code string) {
	e.t.Helper()
	weights := make([]int, len(boat.EncounterOrder))
	for i, c := range boat.EncounterOrder {
		if c == code {
			weights[i] = 1
		}
	}
	boat.EncountersEnabled = true // svctest 結束時還原
	e.mustFeature(boat.ConfigKey, featurecfg.Value{"encounter_bp": []int{10_000, 10_000, 10_000, 10_000}, "encounter_weights": weights,
		"event_coast_bp": 0, "event_trip_bp": 0, "bottle_coast_bp": 0, "bottle_trip_bp": 0})
}

// meet 把漁船狀態換成指定的遭遇（在 v 這一竿之後遇到的）。
func (e *env) meet(pid int64, v FishingView, en boat.Encounter) {
	e.t.Helper()
	en.Session = v.ID
	raw, err := json.Marshal(en)
	if err != nil {
		e.t.Fatal(err)
	}
	e.exec(`UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{encounter}', $2::jsonb)::json
		WHERE tool_code = $3 AND farm_id = (SELECT id FROM farms WHERE player_id = $1)`, pid, string(raw), boat.ToolCode)
}

// roll 之後的亂數固定是 r。
func (e *env) roll(r float64) { e.f.FishingRng = func() float64 { return r } }

func (e *env) landed(pid int64) FishingView {
	e.t.Helper()
	e.fisher(9)
	return e.coastCatch(pid)
}

func TestEncounterMeetAndAnswerOnce(t *testing.T) {
	e := setup(t)
	pid := e.coastSailor()
	e.onlyEncounter(boat.EnOctopus)
	r := e.coastCatch(pid)
	en := r.Encounter
	if en == nil || en.Session != r.ID || en.Label != boat.EncounterLabel(boat.EnOctopus) || len(en.Choices) != 3 {
		t.Fatalf("%+v", en)
	}
	st := e.boatState(pid)
	if !strings.Contains(en.Text, st.Encounter.OctopusCue()) {
		t.Fatal("看不到牠的樣子", en.Text)
	}
	if raw, _ := json.Marshal(r); strings.Contains(string(raw), "nswer\"") { // 正確答案只留在後端
		t.Fatal("答案傳到畫面了")
	}
	// 重新打開畫面還在
	if v := must[*FishingView](t)(e.f.FishingState(e.ctx, pid)); v.Encounter == nil || v.Encounter.Text != en.Text {
		t.Fatalf("%+v", v.Encounter)
	}
	// 別人不能選、不能選沒有的選項
	other := e.sailor(1, "worm_bait")
	_, err := e.f.AnswerEncounter(e.ctx, other, r.ID, "rock")
	wantMsg(t, err, gameerr.Validation, "結束")
	_, err = e.f.AnswerEncounter(e.ctx, pid, r.ID, "left")
	wantMsg(t, err, gameerr.Validation, "沒有這個選項")
	_, err = e.f.AnswerEncounter(e.ctx, pid, r.ID+1, st.Encounter.Answer)
	wantMsg(t, err, gameerr.Validation, "結束")

	gap, before := e.goldGap(), e.gold(pid)
	v := e.view(e.f.AnswerEncounter(e.ctx, pid, r.ID, st.Encounter.Answer))
	g := boat.Current().Events.EncounterGold
	if d := e.gold(pid) - before; d < g[2]*boat.OctopusGoldPct/100 || d > g[3]*boat.OctopusGoldPct/100 || !strings.Contains(v.EncounterText, "你贏了") {
		t.Fatal(d, v.EncounterText)
	}
	if v.Encounter != nil || v.Status != "landed" || v.Fish == nil || v.Fish.ID != r.Fish.ID {
		t.Fatalf("要留在同一條魚的結算畫面 %+v", v)
	}
	if e.goldGap() != gap {
		t.Fatal("金幣與交易紀錄不一致")
	}
	before = e.gold(pid)
	_, err = e.f.AnswerEncounter(e.ctx, pid, r.ID, st.Encounter.Answer) // 重複點擊
	wantMsg(t, err, gameerr.Validation, "結束")
	if e.gold(pid) != before {
		t.Fatal("重複拿到金幣")
	}
	// 不會連續兩次一樣；拋下一竿就結束
	if r = e.coastCatch(pid); r.Encounter != nil {
		t.Fatal("連續兩次一樣")
	}
	e.onlyEncounter(boat.EnFog)
	r = e.coastCatch(pid)
	if r.Encounter == nil || !strings.Contains(r.Encounter.Text, "左邊：") {
		t.Fatalf("%+v", r.Encounter)
	}
	e.view(e.f.StartFishing(e.ctx, pid))
	_, err = e.f.AnswerEncounter(e.ctx, pid, r.ID, "wait")
	wantMsg(t, err, gameerr.Validation, "結束")
	if st := e.boatState(pid); st.Encounter != nil {
		t.Fatalf("%+v", st.Encounter)
	}
}

func TestEncounterResults(t *testing.T) {
	e := setup(t)
	pid := e.coastSailor()
	g := boat.Current().Events.EncounterGold
	mid := func(r float64, pct int) int { return (g[2] + int(r*float64(g[3]-g[2]+1))) * pct / 100 }
	octopus := boat.Encounter{Code: boat.EnOctopus, Answer: "paper"} // 牠出石頭
	fog := boat.Encounter{Code: boat.EnFog, Answer: "right"}
	tests := []struct {
		name   string
		en     boat.Encounter
		choice string
		rng    float64
		gold   int
		bait   int // 少幾個魚餌
		text   string
		check  func(before, after boat.State) bool
	}{
		{"箱子大獎", boat.Encounter{Code: boat.EnCrates}, "left", 0.1, mid(0.1, 100), 0, "裝滿金幣", nil},
		{"箱子小獎", boat.Encounter{Code: boat.EnCrates}, "middle", 0.5, mid(0.5, boat.CrateSmallPct), 0, "零錢", nil},
		{"箱子水母", boat.Encounter{Code: boat.EnCrates}, "right", 0.9, 0, 0, "水母", func(b, a boat.State) bool { return a.JellyLeft == b.JellyLeft+boat.EncounterJelly }},
		{"猜拳贏", octopus, "paper", 0.5, mid(0.5, boat.OctopusGoldPct), 0, "你贏了", nil},
		{"猜拳平手", octopus, "rock", 0.5, 0, 0, "平手", nil},
		{"猜拳輸", octopus, "scissors", 0.5, 0, boat.OctopusBait, "抱走 2 個魚餌", nil},
		{"水獺寶石", boat.Encounter{Code: boat.EnOtter}, "trade", 0.2, mid(0.2, boat.OtterGoldPct), boat.OtterBait, "寶石", nil},
		{"水獺石頭", boat.Encounter{Code: boat.EnOtter}, "trade", 0.8, 0, boat.OtterBait, "很亮的石頭", nil},
		{"水獺不換", boat.Encounter{Code: boat.EnOtter}, "no", 0.2, 0, 0, "游走", nil},
		{"挑戰不接", boat.Encounter{Code: boat.EnDare, Stake: 500}, "no", 0.2, 0, 0, "聳聳肩", func(_, a boat.State) bool { return a.Dare == 0 }},
		{"起霧選對", fog, "right", 0.2, 0, 0, "魚群", func(b, a boat.State) bool { return a.SchoolLeft > b.SchoolLeft && a.JellyLeft == b.JellyLeft }},
		{"起霧選錯", fog, "left", 0.2, 0, 0, "水母", func(b, a boat.State) bool {
			return a.JellyLeft == b.JellyLeft+boat.EncounterJelly && a.SchoolLeft == b.SchoolLeft
		}},
		{"起霧等待", fog, "wait", 0.2, 0, 0, "霧散了", func(b, a boat.State) bool { return a.JellyLeft == b.JellyLeft && a.SchoolLeft == b.SchoolLeft }},
		{"海龜剪斷", boat.Encounter{Code: boat.EnTurtle}, "cut", 0.5, mid(0.5, boat.TurtleGoldPct), 0, "自由了", nil},
		{"海龜解開", boat.Encounter{Code: boat.EnTurtle}, "untie", 0.1, 0, 0, "感謝你", func(b, a boat.State) bool { return a.JellyLeft == b.JellyLeft+boat.TurtleSlow }},
		{"歌聲迷路", boat.Encounter{Code: boat.EnSiren}, "follow", 0.9, 0, boat.SirenBait, "迷路", func(b, a boat.State) bool { return a.JellyLeft == b.JellyLeft+boat.EncounterJelly && !a.LuckyFloat }},
		{"歌聲離開", boat.Encounter{Code: boat.EnSiren}, "leave", 0.1, 0, 0, "平安", nil},
		{"流星金幣", boat.Encounter{Code: boat.EnMeteor}, "gold", 0.5, mid(0.5, boat.MeteorGoldPct), 0, "掉下", nil},
		{"流星沒趕上", boat.Encounter{Code: boat.EnMeteor}, "gift", 0.9, 0, 0, "沒有趕上", nil},
		{"流星大魚", boat.Encounter{Code: boat.EnMeteor}, "fish", 0.5, 0, 0, "至少是史詩", func(_, a boat.State) bool { return a.LuckyFloat }},
		{"歌聲大魚", boat.Encounter{Code: boat.EnSiren}, "follow", 0.1, 0, 0, "至少是史詩", func(_, a boat.State) bool { return a.LuckyFloat }},
	}
	r := e.landed(pid)
	gap := e.goldGap()
	for _, tt := range tests {
		e.meet(pid, r, tt.en)
		before, gold, bait := e.boatState(pid), e.gold(pid), e.baitLeft(pid)
		e.roll(tt.rng)
		v := e.view(e.f.AnswerEncounter(e.ctx, pid, r.ID, tt.choice))
		after := e.boatState(pid)
		if d := e.gold(pid) - gold; d != tt.gold {
			t.Errorf("%s：金幣 %d，應該是 %d", tt.name, d, tt.gold)
		}
		if d := bait - e.baitLeft(pid); d != tt.bait {
			t.Errorf("%s：魚餌少 %d，應該少 %d", tt.name, d, tt.bait)
		}
		if !strings.Contains(v.EncounterText, tt.text) || after.Encounter != nil {
			t.Errorf("%s：%q", tt.name, v.EncounterText)
		}
		if tt.check != nil && !tt.check(before, after) {
			t.Errorf("%s：%+v → %+v", tt.name, before, after)
		}
	}
	if e.goldGap() != gap {
		t.Fatal("金幣與交易紀錄不一致")
	}
	// 送的道具進倉庫
	n := 0
	for _, code := range boat.BottleItems {
		n += e.itemQty(pid, code)
	}
	if n != 1 {
		t.Fatal("海龜送的道具", n)
	}
	// 歌聲、流星的大魚：下一竿至少史詩
	e.fisher(9)
	v := e.view(e.f.StartFishing(e.ctx, pid))
	if got := e.text("SELECT rarity FROM fishing_sessions WHERE id = $1", v.ID); got != "epic" && got != "legendary" {
		t.Fatal(got)
	}
}

// 英文：說明、提示、選項、每個結果都不能有中文。
func TestEncounterEnglish(t *testing.T) {
	e := setup(t)
	pid := e.coastSailor()
	r := e.landed(pid)
	ctx := i18n.WithLang(e.ctx, "en")
	cjk := regexp.MustCompile(`\p{Han}`)
	for _, code := range boat.EncounterOrder {
		answers := []string{""}
		switch code {
		case boat.EnOctopus:
			answers = []string{"rock", "scissors", "paper"}
		case boat.EnFog:
			answers = []string{"left", "right"}
		}
		for _, answer := range answers {
			for cue := range 3 {
				en := boat.Encounter{Code: code, Answer: answer, Cue: cue, Cue2: cue, Stake: 500}
				if code == boat.EnOctopus {
					en.Cue = cue % 2
				}
				if boat.IsPuzzle(code) {
					en.Seed = uint32(cue)
					en.Answer = boat.NewPuzzle(code, en.Seed).Answer
				}
				for _, choice := range en.Choices() {
					for _, roll := range []float64{0.05, 0.5, 0.95} {
						e.exec("UPDATE farm_fishing_gear SET quantity = 30 WHERE kind = 'bait'")
						e.meet(pid, r, en)
						shown := must[*FishingView](t)(e.f.FishingState(ctx, pid)).Encounter
						e.roll(roll)
						v := e.view(e.f.AnswerEncounter(ctx, pid, r.ID, choice.Code))
						text := strings.Join([]string{shown.Label, shown.Text, shown.Hint, i18n.Text("en", choice.Name), v.EncounterText}, " / ")
						if cjk.MatchString(text) || strings.Contains(text, "%!") {
							t.Errorf("%s %s：%s", code, choice.Code, text)
						}
						if cue == 0 {
							t.Log(text)
						}
					}
				}
			}
		}
	}
}

// 老漁夫的挑戰：先付賭金，下一竿 ⭐⭐⭐ 拿回 3 倍；有失誤或沒釣到就沒了，只算一竿。
func TestEncounterDare(t *testing.T) {
	e := setup(t)
	pid := e.coastSailor()
	dare := boat.Encounter{Code: boat.EnDare, Stake: 500}
	r := e.landed(pid)
	gap := e.goldGap()

	e.meet(pid, r, dare)
	e.exec("UPDATE farms SET gold = 499 WHERE player_id = $1", pid)
	_, err := e.f.AnswerEncounter(e.ctx, pid, r.ID, "accept")
	wantKind(t, err, gameerr.InsufficientGold)
	if st := e.boatState(pid); st.Encounter == nil || st.Dare != 0 {
		t.Fatal("金幣不夠時遭遇還在")
	}
	e.exec("UPDATE farms SET gold = 1000000 WHERE player_id = $1", pid)
	gap = e.goldGap()

	// play 接受挑戰後釣一竿；stars 是強制的失誤次數
	play := func(mistakes int) (FishingView, int) {
		e.meet(pid, r, dare)
		before := e.gold(pid)
		e.view(e.f.AnswerEncounter(e.ctx, pid, r.ID, "accept"))
		if e.gold(pid) != before-500 || e.boatState(pid).Dare != 1_500 {
			t.Fatal("賭金", e.gold(pid)-before)
		}
		v := e.castAndHook(pid)
		if v.Dare != 1_500 || e.boatState(pid).Dare != 0 {
			t.Fatal("挑戰只算這一竿", v.Dare)
		}
		e.exec("UPDATE fishing_sessions SET state = jsonb_set(state::jsonb, '{mistakes}', to_jsonb($2::int))::json WHERE id = $1", v.ID, mistakes)
		r = e.fight(pid, v)
		if r.Status != "landed" {
			t.Fatal(r.Status)
		}
		return r, e.gold(pid) - before
	}
	if v, d := play(5); d != -500 || !strings.Contains(v.Boat, "挑戰失敗") || v.Dare != 0 {
		t.Fatal(d, v.Boat)
	}
	won := false
	for range 12 { // 張力有時會超過 80%：釣到有一次 ⭐⭐⭐ 為止
		v, d := play(0)
		if strings.Contains(v.Boat, "挑戰成功") != (d == 1_000) || strings.Contains(v.Boat, "挑戰成功") != strings.Contains(v.Boat, "⭐⭐⭐") {
			t.Fatal(d, v.Boat)
		}
		if won = d == 1_000; won {
			break
		}
	}
	if !won {
		t.Fatal("一直沒有 ⭐⭐⭐")
	}
	// 沒釣到：賭金就沒了，畫面會說
	e.meet(pid, r, dare)
	e.view(e.f.AnswerEncounter(e.ctx, pid, r.ID, "accept"))
	v := e.castAndHook(pid)
	if v = e.view(e.f.GiveUpFishing(e.ctx, pid, v.ID)); v.Status == "landed" || v.Dare != 1_500 {
		t.Fatalf("%s %d", v.Status, v.Dare)
	}
	if v = e.castAndHook(pid); v.Dare != 0 {
		t.Fatal("下一竿還有挑戰")
	}
	if e.goldGap() != gap {
		t.Fatal("金幣與交易紀錄不一致")
	}
}

// 沒有漁船在小溪也會遇到；裝假餌或魚餌不夠時不會遇到水獺，付不起賭金時不會遇到老漁夫；新手期不會出現。
func TestEncounterCreekAndConditions(t *testing.T) {
	e := setup(t)
	pid := e.player()
	e.fisherWith(pid, "worm_bait", 30)
	e.setFishingSettings(successPct(100))
	e.onlyEncounter(boat.EnCrates)
	r := e.landed(pid)
	if r.Encounter == nil {
		t.Fatal("小溪沒遇到")
	}
	e.roll(0.9)
	if v := e.view(e.f.AnswerEncounter(e.ctx, pid, r.ID, "left")); !strings.Contains(v.EncounterText, "寄居蟹") || e.boatState(pid).JellyLeft != 0 {
		t.Fatal(v.EncounterText)
	}
	e.onlyEncounter(boat.EnFog)
	if r = e.landed(pid); r.Encounter != nil {
		t.Fatal("小溪不會起霧")
	}
	setBait := func(n int) {
		e.exec("UPDATE farm_fishing_gear SET quantity = $2 WHERE kind = 'bait' AND farm_id = (SELECT id FROM farms WHERE player_id = $1)", pid, n)
	}
	e.onlyEncounter(boat.EnOtter)
	setBait(2) // 這一竿用掉 1 個，剩 1 個
	if r = e.landed(pid); r.Encounter != nil {
		t.Fatal("魚餌不夠還遇到水獺")
	}
	setBait(30)
	if r = e.landed(pid); r.Encounter == nil {
		t.Fatal("魚餌夠了")
	}
	setBait(1)
	_, err := e.f.AnswerEncounter(e.ctx, pid, r.ID, "trade")
	wantMsg(t, err, gameerr.Validation, "不夠")
	setBait(30)
	e.onlyEncounter(boat.EnDare)
	e.setGold(pid, 20)
	if r = e.landed(pid); r.Encounter != nil {
		t.Fatal("付不起賭金")
	}
	e.setGold(pid, 5_000)
	if r = e.landed(pid); r.Encounter == nil || !strings.Contains(r.Encounter.Hint, "賭金") {
		t.Fatalf("%+v", r.Encounter)
	}
	// 小溪的挑戰也看品相
	e.view(e.f.AnswerEncounter(e.ctx, pid, r.ID, "accept"))
	if r = e.landed(pid); !strings.Contains(r.Boat, "🧓 挑戰") {
		t.Fatalf("%q", r.Boat)
	}
	// 新手期不出現
	boat.NoviceEnabled = true
	e.onlyEncounter(boat.EnCrates)
	rookie := e.player()
	e.fisherWith(rookie, "worm_bait", 30)
	if r = e.landed(rookie); r.Encounter != nil {
		t.Fatal("新手期不該出現")
	}
}

// 隨機事件和遭遇不會同時出現。
func TestEncounterNotWithEvent(t *testing.T) {
	e := setup(t)
	pid := e.coastSailor()
	e.onlyEncounter(boat.EnCrates)
	e.mustFeature(boat.ConfigKey, featurecfg.Value{"event_coast_bp": 10_000, "encounter_bp": []int{10_000, 10_000, 10_000, 10_000}})
	if r := e.landed(pid); r.Encounter != nil || r.Boat == "" {
		t.Fatalf("%+v %q", r.Encounter, r.Boat)
	}
}

// 傳說海域的謎題：答對、答錯的結果；大魚直接換掉眼前的魚影，選項和釣法按鈕同時在；答案不會傳到畫面。
func TestLegendPuzzles(t *testing.T) {
	e := setup(t)
	pid := e.legendTrip()
	e.onlyEncounter(boat.EnWhale)
	e.setShadow(pid, "shadow_mackerel", "common")
	r := e.legendFight(pid, e.tease(pid, e.hookWith(pid, fishing.MethodLure), 2))
	if r.Status != "landed" || r.Encounter == nil || r.Aim == nil || !strings.Contains(r.Encounter.Text, "❓") {
		t.Fatalf("%s %+v", r.Status, r.Encounter)
	}
	if raw, _ := json.Marshal(r.Encounter); strings.Contains(strings.ToLower(string(raw)), "answer") || strings.Contains(strings.ToLower(string(raw)), "seed") {
		t.Fatal("答案或種子傳到畫面了")
	}
	e.setShadow(pid, "shadow_mackerel", "common")
	v := e.view(e.f.AnswerEncounter(e.ctx, pid, r.ID, e.boatState(pid).Encounter.Answer))
	if st := e.boatState(pid); st.Shadow.Rarity != "epic" || st.LuckyFloat || !strings.Contains(v.EncounterText, "魚影變大了") {
		t.Fatalf("%+v %q", st.Shadow, v.EncounterText)
	}
	if v.Aim == nil || v.Aim.Rarity != "epic" {
		t.Fatal("畫面要換成新的魚影")
	}

	puzzle := func(code string, seed uint32) boat.Encounter {
		return boat.Encounter{Code: code, Seed: seed, Answer: boat.NewPuzzle(code, seed).Answer}
	}
	// 已經是史詩以上：留給再下一個
	e.meet(pid, r, puzzle(boat.EnWhale, 3))
	v = e.view(e.f.AnswerEncounter(e.ctx, pid, r.ID, puzzle(boat.EnWhale, 3).Answer))
	if st := e.boatState(pid); st.Shadow.Rarity != "epic" || !st.LuckyFloat || !strings.Contains(v.EncounterText, "再下一個") {
		t.Fatalf("%+v %q", st.Shadow, v.EncounterText)
	}

	g, gap := boat.Current().Events.EncounterGold, e.goldGap()
	gifts := func() (n int) {
		for _, code := range boat.BottleItems {
			n += e.itemQty(pid, code)
		}
		return n
	}
	for _, code := range []string{boat.EnChests, boat.EnGate, boat.EnScale, boat.EnGhost} {
		for seed := range uint32(12) {
			en := puzzle(code, seed)
			for _, c := range en.Choices() {
				e.exec(`UPDATE farm_tools SET settings = (settings::jsonb - 'resonance' - 'jelly_left')::json WHERE tool_code = $1`, boat.ToolCode)
				e.meet(pid, r, en)
				gold, items := e.gold(pid), gifts()
				v := e.view(e.f.AnswerEncounter(e.ctx, pid, r.ID, c.Code))
				gold, items = e.gold(pid)-gold, gifts()-items
				st := e.boatState(pid)
				right := c.Code == en.Answer
				if right != strings.Contains(v.EncounterText, "✅ 答對了") || right != (st.JellyLeft == 0) {
					t.Fatalf("%s %s：%q", code, c.Code, v.EncounterText)
				}
				want := map[string]bool{"gold": right && (code == boat.EnGate || code == boat.EnGhost), "item": right && code == boat.EnChests, "resonance": right && code == boat.EnScale}
				if want["gold"] != (gold >= g[6]*boat.PuzzleGoldPct/100 && gold <= g[7]*boat.PuzzleGoldPct/100) || (!want["gold"] && gold != 0) ||
					want["item"] != (items == 1) || want["resonance"] != (st.Resonance == boat.PuzzleResonance) {
					t.Fatalf("%s %s：金幣 %d、道具 %d、共鳴 %d", code, c.Code, gold, items, st.Resonance)
				}
				if name := boat.NewPuzzle(code, seed).AnswerName(); !right && !strings.Contains(v.EncounterText, "正確答案是「"+name+"」") {
					t.Fatal("答錯要告訴玩家答案", v.EncounterText)
				}
			}
		}
	}
	if e.goldGap() != gap {
		t.Fatal("金幣與交易紀錄不一致")
	}
	// 共鳴不會超過上限
	e.exec(`UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{resonance}', '4')::json WHERE tool_code = $1`, boat.ToolCode)
	e.meet(pid, r, puzzle(boat.EnScale, 1))
	v = e.view(e.f.AnswerEncounter(e.ctx, pid, r.ID, puzzle(boat.EnScale, 1).Answer))
	if combo := boat.Current().Legend.Combo; e.boatState(pid).Resonance != combo || !strings.Contains(v.EncounterText, "5 / 5") {
		t.Fatal(v.EncounterText)
	}
}

// 預設設定下，照提示選的平均收穫（以每個釣點的遭遇金幣平均值為 1）：不能太多，也不能變成常常虧。
func TestEncounterAverageGold(t *testing.T) {
	e := setup(t)
	pid := e.coastSailor()
	r := e.landed(pid)
	e.f.FishingRng = rand.New(rand.NewPCG(11, 12)).Float64
	g := boat.Current().Events.EncounterGold
	avg := float64(g[2]+g[3]) / 2
	for _, tt := range []struct {
		en     boat.Encounter
		choice string
		want   float64
	}{
		{boat.Encounter{Code: boat.EnCrates}, "left", 0.467}, {boat.Encounter{Code: boat.EnOctopus, Answer: "paper"}, "paper", 0.6},
		{boat.Encounter{Code: boat.EnOtter}, "trade", 0.72}, {boat.Encounter{Code: boat.EnTurtle}, "cut", 0.4}, {boat.Encounter{Code: boat.EnMeteor}, "gold", 0.5},
	} {
		const n = 150
		before := e.gold(pid)
		for range n {
			e.exec("UPDATE farm_fishing_gear SET quantity = 30 WHERE kind = 'bait'")
			e.meet(pid, r, tt.en)
			e.view(e.f.AnswerEncounter(e.ctx, pid, r.ID, tt.choice))
		}
		if got := float64(e.gold(pid)-before) / n / avg; got < tt.want*0.7 || got > tt.want*1.3 {
			t.Errorf("%s：平均 %.2f，應該約 %.2f", tt.en.Code, got, tt.want)
		}
	}
}
