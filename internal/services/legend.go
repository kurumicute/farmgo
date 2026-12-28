package services

// 🌠 傳說海域與深海的魚群動向（Go 版新增，2026-12-28 使用者要求，設計見「傳說海域_流程圖.md」）。
// 規則在 game/fishing/legend.go（引魚、換層、絕招、魚群動向）與 game/boat/legend.go（魚影抽籤、每天 1 次、星海龍骨）；
// 這裡處理拋竿前的畫面、自動換魚餌、抽魚影、引魚，以及釣到之後的共鳴與熟練度。

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/academy"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/numfmt"
	fishrepo "farmgm/internal/repositories/fishing"
)

// PhaseAim 拋竿前選釣法的畫面（FishingView.Phase）：深海、傳說海域出發後先看到這個，不會自動拋第一竿。
const PhaseAim = "aim"

// AimView 拋竿前要看的提示：深海是魚群動向、傳說海域是魚影。正確的釣法不放進來，只有描述。
type AimView struct {
	Spot    int
	Choices []AimChoice
	// 🌀 深海
	School      string // 魚群在哪裡（例如「沉在海底」）
	SchoolUntil time.Time
	// 🌠 傳說海域
	Size, Clue string // 魚影的大小與線索
	Rarity     string
	Resonance  int // 🔮 共鳴幾格
	Combo      int // 滿幾格（0 = 沒有共鳴）
}

// AimChoice 一種釣法的按鈕。
type AimChoice struct {
	Method, Label string
}

// stateKeys fishing.State 的所有 JSON 欄位（mergeState 用來清掉歸零的欄位）。
var stateKeys = func() []string {
	t := reflect.TypeFor[fishing.State]()
	out := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		out = append(out, name)
	}
	return out
}()

// ---------- 拋竿前 ----------

// aimView 現在在深海、傳說海域出航時，拋竿前要看的提示；其他時候是 nil。傳說海域的魚影用完了就在這裡抽下一個。
func (f *FishingService) aimView(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) (*AimView, error) {
	tool, err := settingsTool(ctx, t, farm.ID, boat.ToolCode, false)
	if err != nil {
		return nil, err
	}
	st := boat.Parse(toolSettings(tool))
	spot := st.SpotAt(now)
	if !boat.ChooseMethod(spot) {
		return nil, nil
	}
	v := &AimView{Spot: spot}
	for _, m := range fishing.Methods {
		v.Choices = append(v.Choices, AimChoice{m, fishing.MethodLabel(m, spot)})
	}
	if spot == fishing.SpotAbyss {
		school, until := st.School(now)
		v.School, v.SchoolUntil = fishing.SchoolText[school], until
		return v, nil
	}
	if stale, _, err := shadowStale(ctx, t, farm.ID, st, now); err != nil {
		return nil, err
	} else if stale { // 只鎖漁船這一列（後面不再鎖別的），重新確認一次再抽
		if tool, st, err = lockedBoat(ctx, t, farm.ID); err != nil {
			return nil, err
		}
		if _, err := f.refreshShadow(ctx, t, farm, &st, now); err != nil {
			return nil, err
		}
		if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
			return nil, err
		}
	}
	if st.Shadow == nil {
		return v, nil
	}
	ft, err := fishrepo.GetFishType(ctx, t, st.Shadow.Fish, false)
	if err != nil {
		return nil, err
	}
	layer := ""
	if ft != nil {
		layer = ft.Layer
	}
	v.Rarity, v.Size, v.Clue = st.Shadow.Rarity, fishing.ShadowSizes[st.Shadow.Rarity], fishing.ShadowClue(st.Shadow.Fish, layer)
	v.Resonance, v.Combo = st.Resonance, boat.Current().Legend.Combo
	return v, nil
}

// FishingAim 現在拋竿前要看的提示（深海的魚群換地方時，面板用來更新結算畫面）；不在深海、傳說海域出航時是 nil。
func (f *FishingService) FishingAim(ctx context.Context, playerID int64) (*AimView, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (*AimView, error) {
		farm, err := f.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		return f.aimView(ctx, t, farm, f.now())
	})
}

// aimPage 只有拋竿前提示的畫面（剛出發，或還沒選釣法就按了開始釣魚）。
func (f *FishingService) aimPage(ctx context.Context, t *db.Tx, farm *models.Farm, st boat.State, now time.Time) (FishingView, error) {
	v := FishingView{Phase: PhaseAim, Status: PhaseAim, Spot: st.SpotAt(now)}
	var err error
	if v.Aim, err = f.aimView(ctx, t, farm, now); err != nil {
		return FishingView{}, err
	}
	if party := st.OnParty(now); party != 0 {
		v.Crew, err = crewView(ctx, t, party, farm.ID, now)
	}
	return v, err
}

// newTripAim 剛出發、這一趟還沒拋過竿時的畫面：顯示選釣法，不顯示上一趟最後一竿的結果。其他時候是 nil。last 是最近一竿（可能沒有）。
func (f *FishingService) newTripAim(ctx context.Context, t *db.Tx, farm *models.Farm, last *models.FishingSession, now time.Time) (*FishingView, error) {
	tool, err := settingsTool(ctx, t, farm.ID, boat.ToolCode, false)
	if err != nil {
		return nil, err
	}
	st := boat.Parse(toolSettings(tool))
	if !boat.ChooseMethod(st.SpotAt(now)) || (last != nil && !last.StartedAt.Before(st.TripStart)) {
		return nil, nil
	}
	v, err := f.aimPage(ctx, t, farm, st, now)
	return &v, err
}

// pickMethod 按了釣法按鈕：記住釣法，並自動裝上適合的魚餌（路亞用鐵板假餌，浮釣、底釣用深海誘餌或龍涎香餌）。
// 農場與漁船都已鎖定；漁船狀態由呼叫端寫回。
func pickMethod(ctx context.Context, t *db.Tx, farmID int64, st *boat.State, method string) error {
	owned, err := fishrepo.OwnedBaits(ctx, t, farmID)
	if err != nil {
		return err
	}
	have := map[string]fishrepo.Equipped{}
	now := ""
	for _, b := range owned {
		if b.Owned.Equipped {
			now = b.Gear.Code
		}
		if b.Owned.Quantity > 0 {
			have[b.Gear.Code] = b
		}
	}
	try := []string{boat.JigCode}
	if method != fishing.MethodLure { // 先用現在裝的，再用上次用的
		try = []string{now, st.SeaBait}
		for _, code := range boat.SeaBaits {
			if !fishing.IsLure(code) {
				try = append(try, code)
			}
		}
	}
	for _, code := range try {
		b, ok := have[code]
		if !ok || !boat.SeaBait(code) || fishing.IsLure(code) != (method == fishing.MethodLure) {
			continue
		}
		if !b.Owned.Equipped {
			if err := fishrepo.UnequipKind(ctx, t, farmID, "bait"); err != nil {
				return err
			}
			if _, err := db.UpdateByID(ctx, t, "farm_fishing_gear", b.Owned.ID, db.C("equipped", true)); err != nil {
				return err
			}
		}
		if st.Method = method; method != fishing.MethodLure {
			st.SeaBait = code
		}
		return nil
	}
	if method == fishing.MethodLure {
		return gameerr.New(gameerr.InsufficientItems, "🪝 鐵板假餌用完了，請跟「🧭 航海船商」補充，或改用其他釣法。")
	}
	return gameerr.New(gameerr.InsufficientItems, "🦑 深海誘餌、🐉 龍涎香餌都用完了，請跟「🧭 航海船商」補充，或改用 🎣 路亞。")
}

// legendBaits 去傳說海域要帶的兩種餌各有幾個（鐵板假餌；深海誘餌＋龍涎香餌）。
func legendBaits(ctx context.Context, t *db.Tx, farmID int64) (jigs, baits int, err error) {
	owned, err := fishrepo.OwnedBaits(ctx, t, farmID)
	if err != nil {
		return 0, 0, err
	}
	for _, b := range owned {
		switch {
		case b.Gear.Code == boat.JigCode:
			jigs += b.Owned.Quantity
		case boat.SeaBait(b.Gear.Code):
			baits += b.Owned.Quantity
		}
	}
	return jigs, baits, nil
}

// seaBaitEffects 這個魚餌在這個釣點的加成：🪝 鐵板假餌在深海、傳說海域等於深海誘餌（不然只有底釣划算）。
func seaBaitEffects(ctx context.Context, t *db.Tx, gear models.FishingGear, spot int) (fishing.Effects, error) {
	if gear.Code != boat.JigCode || !boat.ChooseMethod(spot) {
		return gear.Effects, nil
	}
	deep, err := fishrepo.GetGear(ctx, t, "deep_sea_bait", false)
	if err != nil || deep == nil {
		return gear.Effects, err
	}
	return deep.Effects, nil
}

// schoolMatched 在深海有沒有跟對魚群動向的釣法；bite 是上鉤加速 %（其他釣點都是 false、0）。
func schoolMatched(st boat.State, method string, now time.Time) (matched bool, bite int) {
	school, _ := st.School(now)
	if school == "" {
		return false, 0
	}
	return method == school, boat.SchoolBitePct(method == school)
}

// ---------- 魚影 ----------

// shadowStale 要不要抽新的魚影：還沒有魚影，或上一竿已經把這個魚影用掉（拉竿成功之後釣到、跑掉、放棄）。
// 還沒上鉤就收竿、沒有及時拉竿時魚影不變。used 是用掉魚影的那一竿（沒有時是 nil）。
func shadowStale(ctx context.Context, t *db.Tx, farmID int64, st boat.State, now time.Time) (bool, *models.FishingSession, error) {
	if st.SpotAt(now) != fishing.SpotLegend {
		return false, nil, nil
	}
	last, err := fishrepo.LastSession(ctx, t, farmID)
	if err != nil {
		return false, nil, err
	}
	if last == nil || last.EndedAt == nil || last.ID <= st.ShadowSession || last.StartedAt.Before(st.TripStart) ||
		readBoatInfo(last.State).Spot != fishing.SpotLegend {
		return st.Shadow == nil, nil, nil
	}
	if state, _, err := decodeState(last.State); err != nil {
		return false, nil, err
	} else if !state.Hooked {
		return st.Shadow == nil, nil, nil
	}
	return true, last, nil
}

// refreshShadow 魚影用掉了就抽下一個（漁船已鎖定；狀態由呼叫端寫回）。回傳魚影有沒有換。
func (f *FishingService) refreshShadow(ctx context.Context, t *db.Tx, farm *models.Farm, st *boat.State, now time.Time) (bool, error) {
	stale, used, err := shadowStale(ctx, t, farm.ID, *st, now)
	if err != nil || !stale {
		return false, err
	}
	roll := boat.ShadowRoll{}
	if used != nil {
		st.ShadowSession = used.ID
		roll.GaveUp = used.Status == "abandoned" // 上鉤後自己放棄（或放著不管）：不能靠放棄來挑魚
	}
	return true, f.rollShadow(ctx, t, farm, st, roll, now)
}

// rollShadow 抽一個魚影存進漁船狀態。
func (f *FishingService) rollShadow(ctx context.Context, t *db.Tx, farm *models.Farm, st *boat.State, roll boat.ShadowRoll, now time.Time) error {
	pools, err := legendPools(ctx, t)
	if err != nil {
		return err
	}
	owned, err := fishrepo.OwnedBaits(ctx, t, farm.ID)
	if err != nil {
		return err
	}
	bait := fishing.Effects{} // 稀有度加成看浮釣、底釣用的那種魚餌（用路亞時也一樣，換釣法不會改變魚影）
	want := st.SeaBait
	if want == "" {
		want = "deep_sea_bait"
	}
	for _, b := range owned {
		if b.Gear.Code == want {
			bait = b.Gear.Effects
		}
	}
	effects, err := f.fishEffects(ctx, t, farm.ID, now, bait)
	if err != nil {
		return err
	}
	roll.Effects = academyFishEffects(effects, perksOf(farm))
	roll.HasLegend = len(pools["legendary"]) > 0
	if roll.BigTide, err = f.tideCovers(ctx, t, farm, now); err != nil {
		return err
	}
	rng := fishing.RNG(f.FishingRng)
	ft, ok := fishing.PickFish(pools, st.RollShadowRarity(roll, now, rng), rng)
	if !ok {
		return gameerr.Validationf("目前沒有可以釣的魚，請稍後再試。")
	}
	st.Shadow = &boat.Shadow{Fish: ft.Code, Rarity: ft.Rarity}
	return nil
}

// legendPools 傳說海域的魚，依稀有度分組。
func legendPools(ctx context.Context, t *db.Tx) (map[string][]models.FishType, error) {
	types, err := fishrepo.ListFishTypes(ctx, t, true)
	if err != nil {
		return nil, err
	}
	pools := map[string][]models.FishType{}
	for _, ft := range types {
		if ft.Spot == fishing.SpotLegend {
			pools[ft.Rarity] = append(pools[ft.Rarity], ft)
		}
	}
	return pools, nil
}

// legendFish 這一竿釣到的魚：選對釣法就是魚影那條；選錯時是那種釣法的普通魚（大漁汛時是稀有魚）。
func legendFish(pools map[string][]models.FishType, shadow *boat.Shadow, method string, bigTide bool, rng fishing.RNG) (fish models.FishType, matched, ok bool) {
	for _, ft := range pools[shadow.Rarity] {
		if ft.Code == shadow.Fish && fishing.HomeMethod(ft.Layer) == method {
			return ft, true, true
		}
	}
	fish, ok = wrongFish(pools, method, bigTide, rng)
	return fish, false, ok
}

func wrongFish(pools map[string][]models.FishType, method string, bigTide bool, rng fishing.RNG) (models.FishType, bool) {
	low := "common"
	if bigTide {
		low = "rare"
	}
	mine := map[string][]models.FishType{}
	for r, list := range pools {
		for _, ft := range list {
			if fishing.HomeMethod(ft.Layer) == method && (!bigTide || r != "common") {
				mine[r] = append(mine[r], ft)
			}
		}
	}
	return fishing.PickFish(mine, low, rng)
}

// floatShadow 🌟 幸運浮標在傳說海域：立刻把現在的魚影換成史詩；正在釣魚時留到下一個魚影。回傳畫面文字（漁船已鎖定）。
func (f *FishingService) floatShadow(ctx context.Context, t *db.Tx, farm *models.Farm, st *boat.State, now time.Time) (string, error) {
	active, err := fishrepo.ActiveSession(ctx, t, farm.ID, false)
	if err != nil {
		return "", err
	}
	if active != nil && !needsExpire(active, now) {
		return txt(ctx, "🌟 裝上幸運浮標：下一個魚影至少是史詩！"), nil
	}
	pools, err := legendPools(ctx, t)
	if err != nil {
		return "", err
	}
	rng := fishing.RNG(f.FishingRng)
	ft, ok := fishing.PickFish(pools, "epic", rng)
	if !ok {
		return "", gameerr.Validationf("目前沒有可以釣的魚，請稍後再試。")
	}
	st.LuckyFloat, st.Shadow = false, &boat.Shadow{Fish: ft.Code, Rarity: ft.Rarity}
	return txt(ctx, "🌟 裝上幸運浮標：魚影變大了，現在是史詩！"), nil
}

// ---------- 這一竿的魚與拉扯 ----------

// catchPlan 這一竿的魚、重量、售價與拉扯條件。
type catchPlan struct {
	Fish     models.FishType
	WeightG  int
	Price    int
	Settings json.RawMessage // 這一竿的拉扯設定（含暴風、海上傳說魚的加成）
	State    fishing.State
}

// fightPlan 決定這條魚的重量、售價（含巨物）與拉扯的初始狀態。拋竿時用；傳說海域引魚全錯、換成普通魚時也用。
func (f *FishingService) fightPlan(ft models.FishType, spot int, method string, matched, storm bool, catches int, line fishing.Effects,
	settings fishing.Settings, raw json.RawMessage, items boat.CastItems, perks academy.Perks) (catchPlan, error) {
	rng := fishing.RNG(f.FishingRng)
	p := catchPlan{Fish: ft, Settings: raw, WeightG: fishing.RollWeight(ft.MinWeightG, ft.MaxWeightG, rng)}
	p.Price = fishing.FishPrice(ft.MinPrice, ft.MaxPrice, ft.MinWeightG, ft.MaxWeightG, p.WeightG)
	extraPulls, extraDodges := boat.ExtraPulls(spot)
	// 新手期只有群游、鑽洞會出招（第 9 批）
	opts := fishing.FightOpts{ExtraPulls: extraPulls, ExtraDodges: extraDodges, Temper: boat.NoviceTemper(ft.Temper, catches)}
	if spot == fishing.SpotLegend { // 🌠 換層：有幾次竄動改成換位置
		opts.Shifts = fishing.ShiftCount[ft.Rarity]
	}
	if fishing.HabitsEnabled { // 🐋 巨物（第 6 批）：重量超過最大重量，售價 ×2，多拉、多竄；習性亂數不影響原本的亂數順序
		h := boat.Current().Habits
		giantBP := h.GiantBP
		if method == fishing.MethodBottom { // 底釣：大魚多在底層
			giantBP = h.GiantBottomBP
		}
		if habitRng()*10000 < float64(giantBP) {
			p.WeightG = fishing.GiantWeight(ft.MaxWeightG, h.GiantWeightPct[0], h.GiantWeightPct[1], habitRng)
			p.Price = numfmt.Round(float64(fishing.FishPrice(ft.MinPrice, ft.MaxPrice, ft.MinWeightG, ft.MaxWeightG, p.WeightG)) *
				float64(h.GiantPricePct) / 100)
			opts.Giant = true
			opts.ExtraPulls += h.GiantPulls
			opts.ExtraDodges += h.GiantDodges
		}
	}
	fight := settings
	if boat.IsSea(spot) { // 暴風天出航、海上傳說魚：拉扯更難，傳說魚不會無故脫鉤；加成寫進這一竿保存的設定
		c := boat.Current()
		staminaPct, strongPct := 0, 0
		if storm {
			strongPct += c.StormStrongPct
		}
		if ft.Rarity == "legendary" {
			opts.ExtraPulls += c.SeaLegendPulls
			opts.ExtraDodges += c.SeaLegendDodges
			opts.NoSlip = true
			staminaPct += c.SeaLegendStamina
			strongPct += c.SeaLegendStrong
		}
		var err error
		if p.Settings, err = seaFightSettings(raw, ft.Rarity, staminaPct, strongPct); err != nil {
			return p, err
		}
		if fight, err = decodeSettings(p.Settings); err != nil {
			return p, err
		}
	}
	if method == fishing.MethodLure { // 路亞：拉扯多 1 下
		opts.ExtraPulls += boat.Current().Habits.Method.LurePulls
	}
	fight.BaseSuccessPct = 100 - slipPct(settings, items, perks) // 無故脫鉤的機率：師傅支援、真正的釣魚大師
	p.State = fishing.NewFightWith(fight, ft.Rarity, ft.Difficulty, line, rng, opts)
	p.State.Method, p.State.Novice, p.State.Bite, p.State.Matched = method, boat.Novice(catches), ft.Bite, matched
	if matched && spot == fishing.SpotLegend { // 選對釣法：先引魚，拉扯時可以用絕招
		p.State.StartTease(ft.Rarity, rng)
		p.State.Skills = fishing.SkillUses(ft.Rarity)
	}
	return p, nil
}

// ---------- 拉竿、引魚、釣到 ----------

// legendHooked 傳說海域拉竿成功時的說明；選錯釣法時共鳴歸零。
func (f *FishingService) legendHooked(ctx context.Context, t *db.Tx, farmID int64, state fishing.State, now time.Time) (string, error) {
	if state.Matched {
		return "🎯 選對了！魚影靠過來了", nil
	}
	return "💨 選錯釣法，魚影跑掉了，只有小魚上鉤", f.resetResonance(ctx, t, farmID, now)
}

func (f *FishingService) resetResonance(ctx context.Context, t *db.Tx, farmID int64, now time.Time) error {
	tool, st, err := lockedBoat(ctx, t, farmID)
	if err != nil || st.Resonance == 0 {
		return err
	}
	st.Resonance = 0
	return saveBoat(ctx, t, farmID, tool, st, now)
}

// teaseFish 引魚 1 次（applyAction 已經讀好狀態）：全部選錯時魚影跑掉，換成那種釣法的普通魚，共鳴歸零。
func (f *FishingService) teaseFish(ctx context.Context, t *db.Tx, farm *models.Farm, row *models.FishingSession, state fishing.State,
	action string, now time.Time) (fishing.State, error) {
	next, lost, err := fishing.TeaseStep(state, action, fishing.RNG(f.FishingRng))
	if err != nil || !lost {
		return next, err
	}
	pools, err := legendPools(ctx, t)
	if err != nil {
		return next, err
	}
	bigTide, err := f.tideCovers(ctx, t, farm, now)
	if err != nil {
		return next, err
	}
	ft, ok := wrongFish(pools, state.Method, bigTide, fishing.RNG(f.FishingRng))
	if !ok {
		return next, gameerr.Validationf("目前沒有可以釣的魚，請稍後再試。")
	}
	_, raw, settings, err := f.settings(ctx, t)
	if err != nil {
		return next, err
	}
	catches, err := manualCatches(ctx, t, farm.ID)
	if err != nil {
		return next, err
	}
	_, st, err := lockedBoat(ctx, t, farm.ID)
	if err != nil {
		return next, err
	}
	line := decodeGear(row.Gear)["line"].Effects
	p, err := f.fightPlan(ft, fishing.SpotLegend, state.Method, false, st.TripStorm, catches, line, settings, raw,
		boat.CastItems{Master: readBoatInfo(row.State).Master}, perksOf(farm))
	if err != nil {
		return next, err
	}
	p.State.Turn, p.State.Hooked, p.State.Gaps, p.State.Tease, p.State.TeaseDone = next.Turn, true, next.Gaps, next.Tease, next.TeaseDone
	if p.State.SlipTurn != nil { // 引魚的回合不算在脫鉤裡
		at := *p.State.SlipTurn + next.Turn
		p.State.SlipTurn = &at
	}
	p.State.Last = &fishing.Last{Action: action, Text: "💨 全都不對，魚影跑掉了，只有小魚上鉤"}
	row.FishCode, row.Rarity, row.WeightG, row.Price, row.Settings = ft.Code, ft.Rarity, p.WeightG, p.Price, p.Settings
	if _, err := db.UpdateByID(ctx, t, "fishing_sessions", row.ID, db.C("fish_code", row.FishCode), db.C("rarity", row.Rarity),
		db.C("weight_g", row.WeightG), db.C("price", row.Price), db.C("settings", string(row.Settings))); err != nil { // saveSession 不寫這些欄位
		return next, err
	}
	return p.State, f.resetResonance(ctx, t, farm.ID, now)
}

// matchedLanded 選對釣法而且釣上來：🎖️ 熟練度 +1；傳說海域另外 🔮 共鳴 +1。回傳結算畫面的說明（呼叫端寫回漁船狀態）。
func matchedLanded(ctx context.Context, st *boat.State, spot int, state fishing.State) string {
	if !state.Matched {
		return ""
	}
	n := st.AddMastery(state.Method)
	combo := boat.Current().Legend.Combo
	var lines []string
	if spot == fishing.SpotLegend && combo > 0 {
		st.Resonance = min(combo, st.Resonance+1)
		if st.ComboFull() {
			lines = append(lines, txf(ctx, "🔮 共鳴滿 %d 格：下一個魚影至少是史詩！", combo))
		}
	}
	if slices.Contains(masteryMarks, n) {
		lines = append(lines, txf(ctx, "🎖️ %s 熟練度 %s 次！到「🏆 成就」領稱號", txt(ctx, fishing.MethodNames[state.Method]), numfmt.Comma(n)))
	}
	return strings.Join(lines, "\n")
}

// masteryMarks 熟練度給稱號的次數（成就 mastery_*）。
var masteryMarks = []int{100, 300, 1000}

// legendView 引魚、換層、絕招的畫面欄位（不含答案）。
func legendView(v *FishingView, s fishing.State, row *models.FishingSession) {
	v.Matched = s.Matched
	if row.Status != "fighting" {
		return
	}
	if s.Teasing() {
		v.Phase, v.Tease, v.TeaseDone, v.TeaseGood, v.TeaseText = PhaseTease, s.Tease, s.TeaseDone, s.TeaseGood, s.TeaseText()
		return
	}
	if s.Shifting() { // 只給描述：方向留在後端
		v.Dodge, v.Shift, v.DodgeText = PhaseShift, true, s.ShiftText()
	}
	if s.Skills > 0 {
		v.SkillsLeft, v.SkillReady = s.Skills, s.CanSkill()
	}
}

// PhaseTease 引魚中（FishingView.Phase）；PhaseShift 換層時 FishingView.Dodge 的值（不是方向）。
const (
	PhaseTease = "tease"
	PhaseShift = "shift"
)
