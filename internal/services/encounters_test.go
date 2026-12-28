package services

// 🎲 遭遇（2026-12-28）：每個選項的結果、只能選一次、只能選自己的、拋下一竿就結束、答案不會傳到畫面。

import (
	"context"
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
	"farmgm/internal/numfmt"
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
				if legendOnly(code) { // 要在傳說海域，剛釣到的魚還在魚艙
					continue
				}
				if code == boat.EnOctopus {
					en.Cue = cue % 2
				}
				if code == boat.EnGate {
					en.Pot, en.Door = 3_000, cue+1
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

// 老漁夫的挑戰：先付押金，下一竿 ⭐⭐⭐ 拿回 3 倍；有失誤或沒釣到就沒了，只算一竿。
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
			t.Fatal("押金", e.gold(pid)-before)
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
	// 沒釣到：押金就沒了，畫面會說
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

// 沒有漁船在小溪也會遇到；裝假餌或魚餌不夠時不會遇到水獺，付不起押金時不會遇到老漁夫；新手期不會出現。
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
		t.Fatal("付不起押金")
	}
	e.setGold(pid, 5_000)
	if r = e.landed(pid); r.Encounter == nil || !strings.Contains(r.Encounter.Hint, "押金") {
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

func legendOnly(code string) bool {
	return boat.EncounterAt(code, fishing.SpotLegend) && !boat.EncounterAt(code, fishing.SpotCoast)
}

// 🌠 傳說海域的遭遇：每個選項、好運和沒那麼好運的結果；中英文都有。
func TestLegendEncounters(t *testing.T) {
	e := setup(t)
	pid := e.legendTrip()
	e.onlyEncounter(boat.EnWhale)
	e.setShadow(pid, "common")
	r := e.legendFight(pid, e.hookWith(pid, fishing.MethodLure))
	if r.Status != "landed" || r.Encounter == nil || r.Aim == nil || len(r.Encounter.Choices) != 3 || !strings.Contains(r.Encounter.Hint, "魚影") {
		t.Fatalf("%s %+v", r.Status, r.Encounter)
	}
	g := boat.Current().Events.EncounterGold
	at := func(r float64, pct int) int { return (g[6] + int(r*float64(g[7]-g[6]+1))) * pct / 100 }
	chest, scale, whale := boat.Encounter{Code: boat.EnChests}, boat.Encounter{Code: boat.EnScale}, boat.Encounter{Code: boat.EnWhale}
	ghost, mirror := boat.Encounter{Code: boat.EnGhost, Stake: 4_000}, boat.Encounter{Code: boat.EnMirror}
	gate := boat.Encounter{Code: boat.EnGate, Pot: 3_000}
	last := boat.Encounter{Code: boat.EnGate, Pot: 10_000, Door: boat.GateDoors - 1}
	base := e.scalar("SELECT price FROM farm_fish WHERE session_id = $1", r.ID)
	en, cjk := i18n.WithLang(e.ctx, "en"), regexp.MustCompile(`\p{Han}`)
	gap := e.goldGap()
	for _, tt := range []struct {
		name          string
		en            boat.Encounter
		choice        string
		rng           float64
		shadow, after string // 眼前的魚影（"" = 史詩，不變）
		gold, combo   int    // 金幣；共鳴（原本 2 格）
		price         int    // 魚價變成幾 %（0 = 不變）
		text          string
	}{
		{"木箱", chest, "wood", 0.9, "", "", at(0.9, boat.ChestWoodPct), 2, 0, "裡面有"},
		{"銀箱", chest, "silver", 0.4, "", "", at(0.4, boat.ChestSilverPct), 2, 0, "銀光灑了出來"},
		{"銀箱空的", chest, "silver", 0.6, "", "", 0, 2, 0, "只剩下海水"},
		{"星光箱", chest, "star", 0.1, "", "", at(0.1, boat.ChestStarPct), 2, 0, "衝上天空"},
		{"星光箱打不開", chest, "star", 0.2, "", "", 0, 2, 0, "打不開"},
		{"石門拿了就走", gate, "take0", 0.1, "", "", 3_000, 2, 0, "離開了"},
		{"石門關上", gate, "go0", 0.7, "", "", 0, 2, 0, "空著手"},
		{"石門最後一道", last, "go3", 0.1, "", "", 17_000, 2, 0, "走到最裡面"},
		{"小小的願望", scale, "small", 0.9, "", "", 0, 3, 0, "3 / 5"},
		{"大大的願望", scale, "mid", 0.4, "", "", 0, 5, 0, "5 / 5"},
		{"大大的願望沒成", scale, "mid", 0.6, "", "", 0, 2, 0, "什麼都沒發生"},
		{"整片星空", scale, "big", 0.2, "", "", 0, 5, 0, "5 / 5"},
		{"整片星空沒成", scale, "big", 0.4, "", "", 0, 0, 0, "歸零"},
		{"聽歌", whale, "near", 0.9, "common", "rare", 0, 2, 0, "變成中型"},
		{"聽歌不變", whale, "near", 0.9, "epic", "epic", 0, 2, 0, "沒有變"},
		{"下潛", whale, "dive", 0.5, "common", "epic", 0, 2, 0, "變成大型"},
		{"下潛沒跟上", whale, "dive", 0.6, "epic", "rare", 0, 2, 0, "變成中型"},
		{"鯨背", whale, "ride", 0.05, "rare", "legendary", 0, 2, 0, "變成巨大"},
		{"鯨背沒跟上", whale, "ride", 0.5, "common", "common", 0, 2, 0, "魚影還在"},
		{"貝殼不玩", ghost, "no", 0.1, "", "", 0, 2, 0, "消失在霧裡"},
		{"貝殼猜中", ghost, "left", 0.3, "", "", 14_400 - 4_000, 2, 0, "14,400"},
		{"貝殼沒中", ghost, "right", 0.5, "", "", -4_000, 2, 0, "空的"},
		{"鏡子不照", mirror, "keep", 0.1, "", "", 0, 2, 0, "收好"},
		{"鏡子變亮", mirror, "show", 0.4, "", "", 0, 2, boat.MirrorBright, "亮了起來"},
		{"鏡子變暗", mirror, "show", 0.6, "", "", 0, 2, boat.MirrorDim, "變淡"},
	} {
		for _, ctx := range []context.Context{e.ctx, en} {
			if tt.shadow == "" {
				tt.shadow, tt.after = "epic", "epic"
			}
			e.setShadow(pid, tt.shadow)
			e.exec(`UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{resonance}', '2')::json WHERE tool_code = $1`, boat.ToolCode)
			e.exec("UPDATE farm_fish SET price = $2 WHERE session_id = $1", r.ID, base)
			e.meet(pid, r, tt.en)
			shown := must[*FishingView](t)(e.f.FishingState(ctx, pid)).Encounter
			gold := e.gold(pid)
			e.roll(tt.rng)
			v := e.view(e.f.AnswerEncounter(ctx, pid, r.ID, tt.choice))
			st := e.boatState(pid)
			want := base
			if tt.price > 0 {
				want = numfmt.Round(float64(base*tt.price) / 100)
			}
			if d := e.gold(pid) - gold; d != tt.gold || st.Resonance != tt.combo || st.Shadow.Rarity != tt.after || v.Aim.Rarity != tt.after ||
				v.Fish.Price != want || st.Encounter != nil || v.Encounter != nil {
				t.Errorf("%s：金幣 %d、共鳴 %d、魚影 %s、魚價 %d（應該 %d） %s", tt.name, d, st.Resonance, st.Shadow.Rarity, v.Fish.Price, want, v.EncounterText)
			}
			if ctx == e.ctx {
				if !strings.Contains(v.EncounterText, tt.text) {
					t.Errorf("%s：%q", tt.name, v.EncounterText)
				}
				continue
			}
			text := strings.Join([]string{shown.Label, shown.Text, shown.Hint, v.EncounterText}, " / ")
			for _, c := range shown.Choices {
				text += " / " + i18n.Text("en", c.Name)
			}
			if cjk.MatchString(text) || strings.Contains(text, "%!") {
				t.Errorf("%s 英文：%s", tt.name, text)
			}
		}
	}
	// 🗿 石門一道一道開：開了留在原地繼續選，同一顆按鈕連點兩下只算一次，拿了就走才拿到金幣
	e.meet(pid, r, gate)
	e.roll(0.1)
	gold := e.gold(pid)
	v := e.view(e.f.AnswerEncounter(e.ctx, pid, r.ID, "go0"))
	if v.Encounter == nil || !strings.Contains(v.EncounterText, "第 1 道門開了") || !strings.Contains(v.Encounter.Hint, "5,100") || e.gold(pid) != gold {
		t.Fatalf("%+v %q", v.Encounter, v.EncounterText)
	}
	_, err := e.f.AnswerEncounter(e.ctx, pid, r.ID, "go0")
	wantMsg(t, err, gameerr.Validation, "沒有這個選項")
	if v = e.view(e.f.AnswerEncounter(en, pid, r.ID, "go1")); v.Encounter == nil || cjk.MatchString(v.EncounterText+v.Encounter.Hint) {
		t.Fatalf("%+v %q", v.Encounter, v.EncounterText)
	}
	v = e.view(e.f.AnswerEncounter(e.ctx, pid, r.ID, "take2"))
	if d := e.gold(pid) - gold; d != 8_670 || v.Encounter != nil {
		t.Fatal(d, v.EncounterText)
	}
	_, err = e.f.AnswerEncounter(e.ctx, pid, r.ID, "take2")
	wantMsg(t, err, gameerr.Validation, "結束")
	if e.goldGap() != gap {
		t.Fatal("金幣與交易紀錄不一致")
	}
	// 付不起、已經賣掉、已經回航
	e.meet(pid, r, ghost)
	e.exec("UPDATE farms SET gold = 3999 WHERE player_id = $1", pid)
	_, err = e.f.AnswerEncounter(e.ctx, pid, r.ID, "left")
	wantKind(t, err, gameerr.InsufficientGold)
	e.meet(pid, r, mirror)
	e.exec("UPDATE farm_fish SET sold_at = now(), sold_price = price WHERE session_id = $1", r.ID)
	_, err = e.f.AnswerEncounter(e.ctx, pid, r.ID, "show")
	wantMsg(t, err, gameerr.Validation, "結束")
	e.meet(pid, r, whale)
	e.clock.Advance(2 * 3600)
	_, err = e.f.AnswerEncounter(e.ctx, pid, r.ID, "near")
	wantMsg(t, err, gameerr.Validation, "結束")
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
