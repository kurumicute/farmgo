package services

// 🌠 傳說海域與深海的魚群動向（Go 版新增，2026-12-28 使用者要求，設計見「傳說海域_流程圖.md」）。
// 規則在 game/fishing/legend.go（絕招、魚群動向）與 game/boat/legend.go（魚影抽籤、星光、每天 1 次、星海龍骨）；
// 這裡處理拋竿前的畫面、自動換魚餌、抽魚影、星光亮不亮，以及釣到之後的共鳴與熟練度。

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

// PhaseAim 拋竿前選釣法的畫面（FishingView.Phase）：深海、傳說海域出發後先看到這個，不會自動拋第一竿（海岸、外海第一竿直接拋）。
const PhaseAim = "aim"

// AimView 拋竿前要看的提示：海岸、外海、深海是魚群動向（2026-12-30 起海岸、外海也有），傳說海域是魚影和賠率。
type AimView struct {
	Spot    int
	Choices []AimChoice
	// 🧭 魚群動向
	School         string // 魚群在哪裡（例如「沉在海底」）
	SchoolUntil    time.Time
	RareBP, EpicBP int // 跟對釣法時稀有、史詩多多少（萬分比）
	// 🌠 傳說海域
	Size      string // 魚影的大小
	Rarity    string
	Resonance int // 🔮 共鳴幾格
	Combo     int // 滿幾格（0 = 沒有共鳴）
}

// AimChoice 一種釣法的按鈕；傳說海域另外有賠率。
type AimChoice struct {
	Method, Label string
	Bet           boat.Bet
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

// aimView 拋竿前要看的提示（海岸以上）；在小溪時是 nil。傳說海域的魚影用完了就在這裡抽下一個。
func (f *FishingService) aimView(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) (*AimView, error) {
	v, _, err := f.aimState(ctx, t, farm, now)
	return v, err
}

// aimState 同 aimView，並回傳漁船狀態。
func (f *FishingService) aimState(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) (*AimView, boat.State, error) {
	tool, err := settingsTool(ctx, t, farm.ID, boat.ToolCode, false)
	if err != nil {
		return nil, boat.State{}, err
	}
	st := boat.Parse(toolSettings(tool))
	spot := st.SpotAt(now)
	if !boat.AimAt(spot) {
		return nil, st, nil
	}
	v := &AimView{Spot: spot}
	for _, m := range fishing.Methods {
		c := AimChoice{Method: m, Label: fishing.MethodLabel(m, spot)}
		if spot == fishing.SpotLegend {
			c.Bet = boat.BetOf(m)
		}
		v.Choices = append(v.Choices, c)
	}
	if c, ok := boat.SchoolOf(spot); ok {
		school, until := st.School(now)
		v.School, v.SchoolUntil, v.RareBP, v.EpicBP = fishing.SchoolWhere(spot, school), until, c.RareBP, c.EpicBP
		return v, st, nil
	}
	if stale, _, err := shadowStale(ctx, t, farm.ID, st, now); err != nil {
		return nil, st, err
	} else if stale { // 只鎖漁船這一列（後面不再鎖別的），重新確認一次再抽
		if tool, st, err = lockedBoat(ctx, t, farm.ID); err != nil {
			return nil, st, err
		}
		if _, err := f.refreshShadow(ctx, t, farm, &st, now); err != nil {
			return nil, st, err
		}
		if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
			return nil, st, err
		}
	}
	if st.Shadow == nil {
		return v, st, nil
	}
	v.Rarity, v.Size = st.Shadow.Rarity, fishing.ShadowSizes[st.Shadow.Rarity]
	v.Resonance, v.Combo = st.Resonance, boat.Current().Legend.Combo
	return v, st, nil
}

// NextCast 結算畫面上和下一竿有關的東西：拋竿前的提示、開著的道具效果、現在可以直接用的道具
// （2026-12-30 使用者要求「直接在釣魚界面使用道具」）。
type NextCast struct {
	Aim     *AimView
	Effects BoatItemsState
	Usable  []BoatItemView // 有、而且現在可以按「使用」的船上道具（小溪用不到，是空的）
}

func (f *FishingService) nextCast(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) (NextCast, error) {
	aim, st, err := f.aimState(ctx, t, farm, now)
	if err != nil || st.SpotAt(now) == fishing.SpotCreek {
		return NextCast{Aim: aim}, err
	}
	have, err := itemQuantities(ctx, t, farm.ID)
	return NextCast{Aim: aim, Effects: boatItemsState(st, have[boat.ItemClip], now), Usable: usableItems(ctx, st, perksOf(farm), have, now)}, err
}

// FishingNext 下一竿的提示與道具（魚群換地方、用了道具時，面板用來更新結算畫面）。
func (f *FishingService) FishingNext(ctx context.Context, playerID int64) (NextCast, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (NextCast, error) {
		farm, err := f.farmOf(ctx, t, playerID)
		if err != nil {
			return NextCast{}, err
		}
		return f.nextCast(ctx, t, farm, f.now())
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

// methodBaits 用這種釣法在這個釣點可以裝的魚餌，依優先順序：現在裝的 → 上次用的 → 便宜好用的。
func methodBaits(st boat.State, spot int, method, now string) []string {
	if boat.IsSea(spot) {
		if method == fishing.MethodLure {
			return []string{boat.JigCode}
		}
		return append([]string{now, st.SeaBait}, boat.SeaBaits...)
	}
	if method == fishing.MethodLure {
		return []string{now, st.CoastLure, "lure_minnow", boat.JigCode}
	}
	return []string{now, st.CoastBait, "special_bait", "premium_bait", "worm_bait", "deep_sea_bait", "dragon_bait"}
}

// pickMethod 按了釣法按鈕：記住釣法，並自動裝上適合的魚餌（出航：路亞用鐵板假餌，浮釣、底釣用深海誘餌或龍涎香餌；海岸什麼餌都可以）。
// 農場與漁船都已鎖定；漁船狀態由呼叫端寫回。
func pickMethod(ctx context.Context, t *db.Tx, farmID int64, st *boat.State, spot int, method string) error {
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
	sea, lure := boat.IsSea(spot), method == fishing.MethodLure
	for _, code := range methodBaits(*st, spot, method, now) {
		b, ok := have[code]
		if !ok || sea && !boat.SeaBait(code) || fishing.IsLure(code) != lure {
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
		st.Method = method
		switch {
		case !sea && lure:
			st.CoastLure = code
		case !sea:
			st.CoastBait = code
		case !lure:
			st.SeaBait = code
		}
		return nil
	}
	switch {
	case !sea && lure:
		return gameerr.New(gameerr.InsufficientItems, "🎣 路亞要用假餌，請到「🛒 釣具商店」買 🐟 路亞假餌（不會用掉，斷線或魚逃走才會掉 1 個），或改用其他釣法。")
	case !sea:
		return gameerr.New(gameerr.InsufficientItems, "🪱 魚餌都用完了，請到「🛒 釣具商店」補充。")
	case lure:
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

// baitAtSpot 這個魚餌在這個釣點的加成：假餌本身沒有稀有度加成，路亞在有魚群動向的釣點就永遠不划算，所以
// 🪝 鐵板假餌出航時等於深海誘餌；在海岸，假餌等於特殊魚餌（2026-12-30；以前只有深海、傳說海域）。
func baitAtSpot(ctx context.Context, t *db.Tx, gear models.FishingGear, spot int) (fishing.Effects, error) {
	if !fishing.IsLure(gear.Code) || !boat.AimAt(spot) {
		return gear.Effects, nil
	}
	same := "special_bait"
	if boat.IsSea(spot) {
		same = "deep_sea_bait"
	}
	bait, err := fishrepo.GetGear(ctx, t, same, false)
	if err != nil || bait == nil {
		return gear.Effects, err
	}
	return bait.Effects, nil
}

// schoolMatched 有沒有跟對魚群動向的釣法；bite 是上鉤加速 %（小溪、傳說海域都是 false、0）。
func schoolMatched(st boat.State, method string, now time.Time) (matched bool, bite int) {
	school, _ := st.School(now)
	if school == "" {
		return false, 0
	}
	return method == school, boat.SchoolBitePct(st.SpotAt(now), method == school)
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
	st.Shadow = &boat.Shadow{Rarity: st.RollShadowRarity(roll, now, f.FishingRng)}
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

// legendFish 這一竿釣到的魚：魚影決定稀有度，釣法決定是哪一種（每種釣法各有 10 種）。
func legendFish(pools map[string][]models.FishType, shadow *boat.Shadow, method string, rng fishing.RNG) (models.FishType, bool) {
	mine := map[string][]models.FishType{}
	for r, list := range pools {
		for _, ft := range list {
			if fishing.HomeMethod(ft.Layer) == method {
				mine[r] = append(mine[r], ft)
			}
		}
	}
	if len(mine[shadow.Rarity]) == 0 { // 管理員把這種釣法、這個稀有度的魚都關掉了：不看釣法
		mine = pools
	}
	return fishing.PickFish(mine, shadow.Rarity, rng)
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
	st.LuckyFloat, st.Shadow = false, &boat.Shadow{Rarity: "epic"}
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

// fightPlan 決定這條魚的重量、售價（含巨物）與拉扯的初始狀態。
func (f *FishingService) fightPlan(ft models.FishType, spot int, method string, matched, storm bool, catches int, line fishing.Effects,
	settings fishing.Settings, raw json.RawMessage, items boat.CastItems, perks academy.Perks) (catchPlan, error) {
	rng := fishing.RNG(f.FishingRng)
	p := catchPlan{Fish: ft, Settings: raw, WeightG: fishing.RollWeight(ft.MinWeightG, ft.MaxWeightG, rng)}
	p.Price = fishing.FishPrice(ft.MinPrice, ft.MaxPrice, ft.MinWeightG, ft.MaxWeightG, p.WeightG)
	extraPulls, extraDodges := boat.ExtraPulls(spot)
	// 新手期只有群游、鑽洞會出招（第 9 批）
	opts := fishing.FightOpts{ExtraPulls: extraPulls, ExtraDodges: extraDodges, Temper: boat.NoviceTemper(ft.Temper, catches)}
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
	if spot == fishing.SpotLegend {                              // 🌀 換層
		opts.Shifts = fishing.ShiftCount[ft.Rarity]
	}
	p.State = fishing.NewFightWith(fight, ft.Rarity, ft.Difficulty, line, rng, opts)
	p.State.Method, p.State.Novice, p.State.Bite, p.State.Matched = method, boat.Novice(catches), ft.Bite, matched
	switch { // ✨ 絕招
	case spot == fishing.SpotLegend:
		p.State.Skills = fishing.SkillUses(ft.Rarity)
	case matched: // 🧭 跟對魚群（2026-12-30）
		p.State.Skills = boat.Current().Legend.SchoolSkills
	}
	return p, nil
}

// ---------- 拉竿、星光、釣到 ----------

// legendHooked 傳說海域拉竿成功時的說明。
func legendHooked(method string) string {
	if boat.BetOf(method).Sure() {
		return "🎣 魚上鉤了！順著浪慢慢拉上來吧"
	}
	return "🌌 上鉤了！魚鱗透著微光，拉上來才看得清楚"
}

// openBet 🌌 傳說海域釣上來時看星光亮不亮：回傳售價變成幾 % 和結算畫面的說明（隨波輕漂固定是原價，不用說明）。
func (f *FishingService) openBet(ctx context.Context, method string) (int, string) {
	b := boat.BetOf(method)
	if b.Sure() {
		return 100, ""
	}
	bright, pct := b.Roll(f.FishingRng)
	text := fishing.StarDim[method]
	if bright {
		text = fishing.StarBright[method]
	}
	return pct, txf(ctx, text, boat.BPText(pct))
}

// matchedLanded 傳說海域釣上來、或跟對魚群動向釣上來（2026-12-30 起海岸、外海也算）：🎖️ 熟練度 +1；傳說海域另外 🔮 共鳴 +1。回傳結算畫面的說明（呼叫端寫回漁船狀態）。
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

// legendView 絕招、換層的畫面欄位。
func legendView(v *FishingView, s fishing.State, row *models.FishingSession) {
	v.Matched = s.Matched
	if row.Status != "fighting" {
		return
	}
	v.Shift = s.ShiftText()
	if s.Skills > 0 {
		v.SkillsLeft, v.SkillReady = s.Skills, s.CanSkill()
	}
}
