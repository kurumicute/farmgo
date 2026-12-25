package services

// 📜 漁會委託（2026-12-21 釣魚深化 v9，第 8 批）：規則在 game/boat/quests.go。
// 只算手動釣到的魚（自動釣魚機、三叉鉤、雙魚上鉤多給的魚不算）；交魚可以交魚簍裡任何一條（包含自動釣到的）。

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/autofish"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/numfmt"
	fishrepo "farmgm/internal/repositories/fishing"
	"farmgm/internal/repositories/inventory"
)

// QuestNPC 漁會代表。
const QuestNPC = "🧓 老漁夫 阿海"

// FishQuestView 一個漁會委託的顯示資料。
type FishQuestView struct {
	ID       int
	Kind     string
	Text     string // 題目，例如「釣到 2 條 1.5 kg 以上的鱸魚」
	Where    string // 去哪裡釣、怎麼釣比較容易，例如「🌊 海岸・⚓ 底釣容易」（"" = 題目已經寫清楚，2026-12-24）
	Have     int    // 交魚委託：魚簍裡這種魚的價值（最多到 Need）
	Need     int    // 交魚委託：要的價值
	Done     bool   // 可以領取（交魚委託：魚簍裡的魚夠了）
	Claimed  bool
	Reward   string // 例如「💰 3,000＋🍾 漂流瓶」
	Expires  string // 巨物委託的期限說明
	InBasket int    // 交魚委託：魚簍裡有幾條
}

// QuestBoard 委託頁。
type QuestBoard struct {
	NPC         string
	Quests      []FishQuestView
	Tutorials   []FishQuestView // 📘 教學委託（第 9 批；領過的不列）
	DailyLocked bool            // 還沒有漁船：每天的委託還沒開放
	RerollCost  int             // 下一次換委託的費用（0 = 免費）
	Claimable   int
	Finished    int // 已領取
	Gold        int
}

func questFishList(ctx context.Context, t *db.Tx) ([]boat.QuestFish, map[string]models.FishType, error) {
	types, err := fishrepo.ListFishTypes(ctx, t, true)
	if err != nil {
		return nil, nil, err
	}
	var out []boat.QuestFish
	byCode := map[string]models.FishType{}
	for _, ft := range types {
		byCode[ft.Code] = ft
		tide := ""
		if ft.Tide != nil {
			tide = *ft.Tide
		}
		out = append(out, boat.QuestFish{Code: ft.Code, Spot: ft.Spot, Rarity: ft.Rarity, Temper: ft.Temper, Layer: ft.Layer, Tide: tide,
			MinG: ft.MinWeightG, MaxG: ft.MaxWeightG,
			Limited: len(ft.Seasons) > 0 || ft.HourStart != nil || len(ft.RequiredBaits) > 0})
	}
	return out, byCode, nil
}

// manualCatches 累計手動釣到幾條魚（賣掉、放魚塘的也算；自動釣魚機、三叉鉤、雙魚上鉤多給的不算）。
func manualCatches(ctx context.Context, t *db.Tx, farmID int64) (int, error) {
	v, _, err := db.QueryValue[int](ctx, t, "SELECT count(*)::int FROM farm_fish WHERE farm_id = $1 AND NOT auto", farmID)
	return v, err
}

// dailyQuestsOpen 每天的委託在買了漁船（海岸）之後開放（新手逐步開放，第 9 批）。
func dailyQuestsOpen(level int) bool { return !boat.NoviceEnabled || level >= boat.LevelCoast }

// lockedQuests 鎖定並讀出委託；換日時重新出題並寫回（farm 必須已鎖定）。
func (f *FishingService) lockedQuests(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) (*models.FarmTool,
	boat.QuestState, int, error) {
	tool, err := settingsTool(ctx, t, farm.ID, boat.QuestToolCode, true)
	if err != nil {
		return nil, boat.QuestState{}, 0, err
	}
	st := boat.ParseQuests(toolSettings(tool))
	boatTool, err := settingsTool(ctx, t, farm.ID, boat.ToolCode, false)
	if err != nil {
		return nil, st, 0, err
	}
	level := boat.Parse(toolSettings(boatTool)).Level
	maxSpot := boat.MaxQuestSpot(level)
	changed := false
	if boat.NoviceEnabled {
		catches, err := manualCatches(ctx, t, farm.ID)
		if err != nil {
			return nil, st, 0, err
		}
		changed = st.EnsureTutorials(catches, level)
	}
	if dailyQuestsOpen(level) && (st.Day != boat.QuestDay(now) || len(st.Quests) == 0) {
		fish, _, err := questFishList(ctx, t)
		if err != nil {
			return nil, st, 0, err
		}
		changed = st.Ensure(now, maxSpot, fish, f.FishingRng) || changed
	}
	if changed {
		if err := saveSettingsTool(ctx, t, farm.ID, tool, boat.QuestToolCode, st.Encode(), now); err != nil {
			return nil, st, 0, err
		}
		if tool == nil {
			if tool, err = settingsTool(ctx, t, farm.ID, boat.QuestToolCode, true); err != nil {
				return nil, st, 0, err
			}
		}
	}
	return tool, st, maxSpot, nil
}

func fishNameOf(ctx context.Context, types map[string]models.FishType, code string) string {
	if ft, ok := types[code]; ok {
		return ft.Emoji + " " + txt(ctx, ft.Name)
	}
	return code
}

// questText 委託的題目。
func questText(ctx context.Context, q boat.Quest, types map[string]models.FishType) string {
	name := fishNameOf(ctx, types, q.Fish)
	switch q.Kind {
	case boat.QFish:
		return txf(ctx, "釣到 %d 條 %s 以上的%s", q.Need, fishing.WeightText(q.MinG), name)
	case boat.QMethod:
		return txf(ctx, "用 %s 釣到 %d 條%s", txt(ctx, fishing.MethodNames[q.Method]), q.Need, name)
	case boat.QTide:
		emoji := "🌊"
		if q.Tide == fishing.TideFalling {
			emoji = "🏖️"
		}
		return txf(ctx, "%s %s的時候在海岸釣到 %d 條%s", emoji, txt(ctx, fishing.TideNames[q.Tide]), q.Need, name)
	case boat.QTemper:
		return txf(ctx, "釣到 %d 條 %s %s的魚", q.Need, fishing.TemperEmoji[q.Temper], txt(ctx, fishing.TemperNames[q.Temper]))
	case boat.QStars:
		return txf(ctx, "在海岸以上釣到 %d 條 ⭐⭐⭐ 品相的魚", q.Need)
	case boat.QGiant:
		return txf(ctx, "釣到 %d 條 🐋 巨物", q.Need)
	case boat.QDeliver:
		return txf(ctx, "交價值 %s 的%s給漁會（收購價 ×%s）", numfmt.Comma(q.DeliverValue(types[q.Fish].MinPrice)), name,
			pyG(float64(boat.Current().Quests.DeliverPct)/100))
	case boat.TCatch: // 📘 教學委託（第 9 批）
		return txf(ctx, "📘 看準浮標「沉下去」再按拉竿，釣到 %d 條魚", q.Need)
	case boat.TNet:
		return txf(ctx, "📘 拉到「最後 1 下」時按「🥅 抄網」，用抄網拉起 %d 條魚", q.Need)
	case boat.TBottom:
		return txf(ctx, "📘 用 ⚓ 底釣釣到 %d 條底層的魚（釣法在釣魚中心最下面的選單換）", q.Need)
	case boat.TTide:
		return txf(ctx, "📘 🌊 漲潮的時候在海岸釣到 %d 條魚", q.Need)
	case boat.TTrip:
		return txt(ctx, "📘 完成第一次 ⛵ 出航")
	}
	return q.Kind
}

// questWhere 委託的魚在哪裡釣、用什麼釣法比較容易（2026-12-24 使用者要求：不用再去翻圖鑑）。
func questWhere(ctx context.Context, q boat.Quest, types map[string]models.FishType) string {
	switch q.Kind {
	case boat.QFish, boat.QMethod, boat.QTide, boat.QDeliver:
		ft, ok := types[q.Fish]
		if !ok {
			return ""
		}
		parts := []string{txt(ctx, fishing.SpotLabel(ft.Spot))}
		if q.Kind != boat.QMethod { // 釣法委託的題目已經寫了釣法
			switch {
			case ft.Predator:
				parts = append(parts, txt(ctx, "🎣 路亞容易"))
			case ft.Layer == "bottom":
				parts = append(parts, txt(ctx, "⚓ 底釣容易"))
			case ft.Layer == "top" && ft.Spot != fishing.SpotAbyss:
				parts = append(parts, txt(ctx, "🎈 浮釣容易"))
			}
		}
		if ft.Tide != nil && *ft.Tide != "" && q.Kind != boat.QTide {
			parts = append(parts, txf(ctx, "%s比較多", txt(ctx, fishing.TideLabel(*ft.Tide))))
		}
		return strings.Join(parts, "・")
	case boat.QTemper: // 不限釣點：列出有這種個性的普通魚的釣點
		var spots []string
		for _, spot := range fishing.Spots {
			for _, ft := range types {
				if ft.Spot == spot && ft.Temper == q.Temper && ft.Rarity == "common" {
					spots = append(spots, txt(ctx, fishing.SpotLabel(spot)))
					break
				}
			}
		}
		return strings.Join(spots, "・")
	case boat.QGiant:
		return txt(ctx, "任何釣點・⚓ 底釣容易")
	}
	return ""
}

func questItemLabel(ctx context.Context, code string) string {
	switch code {
	case "":
		return ""
	case boat.QuestBottle:
		return txt(ctx, "🍾 漂流瓶")
	case exploration.FishPlank, exploration.FishHull:
		return txt(ctx, boat.MaterialLabel(code))
	}
	return txt(ctx, autofish.PartLabel(code))
}

func questReward(ctx context.Context, q boat.Quest) string {
	out := "💰 " + numfmt.Comma(q.Gold)
	if q.Kind == boat.QDeliver {
		out += txt(ctx, "＋交魚收購")
	}
	if l := questItemLabel(ctx, q.Item); l != "" { // 道具是出題時就擲好的，領取時一定給
		out += "＋" + l
	}
	return out
}

// basketPrices 魚簍裡某種魚每一條的價錢（由小到大）。
func basketPrices(ctx context.Context, t *db.Tx, farmID int64, code string) ([]int, error) {
	return db.QueryValues[int](ctx, t, "SELECT price FROM farm_fish WHERE farm_id = $1 AND fish_code = $2 AND "+
		fishrepo.InBasket("")+" ORDER BY price, id", farmID, code)
}

func (f *FishingService) questBoard(ctx context.Context, t *db.Tx, farm *models.Farm, st boat.QuestState) (QuestBoard, error) {
	_, types, err := questFishList(ctx, t)
	if err != nil {
		return QuestBoard{}, err
	}
	b := QuestBoard{NPC: txt(ctx, QuestNPC), RerollCost: boat.Current().Quests.RerollCostAt(st.Rerolls), Gold: farm.Gold}
	boatTool, err := settingsTool(ctx, t, farm.ID, boat.ToolCode, false)
	if err != nil {
		return b, err
	}
	b.DailyLocked = !dailyQuestsOpen(boat.Parse(toolSettings(boatTool)).Level)
	for _, q := range st.Tutorial {
		if !q.Claimed {
			v := FishQuestView{ID: q.ID, Kind: q.Kind, Text: questText(ctx, q, types), Have: min(q.Have, q.Need), Need: q.Need,
				Reward: questReward(ctx, q), Done: q.Done()}
			if q.Gold == 0 {
				v.Reward = questItemLabel(ctx, q.Item)
			}
			if v.Done {
				b.Claimable++
			}
			b.Tutorials = append(b.Tutorials, v)
		}
	}
	for _, q := range st.Quests {
		v := FishQuestView{ID: q.ID, Kind: q.Kind, Text: questText(ctx, q, types), Where: questWhere(ctx, q, types),
			Have: min(q.Have, q.Need), Need: q.Need, Claimed: q.Claimed, Reward: questReward(ctx, q), Done: q.Done()}
		if q.Expires != "" {
			v.Expires = txf(ctx, "%s 前有效", q.Expires[5:])
		}
		if q.Kind == boat.QDeliver && !q.Claimed {
			prices, err := basketPrices(ctx, t, farm.ID, q.Fish)
			if err != nil {
				return b, err
			}
			low := types[q.Fish].MinPrice
			v.InBasket, v.Need = len(prices), q.DeliverValue(low)
			_, value := boat.DeliverTake(prices, low, v.Need)
			v.Have, v.Done = min(value, v.Need), value >= v.Need
		}
		switch {
		case v.Claimed:
			b.Finished++
		case v.Done:
			b.Claimable++
		}
		b.Quests = append(b.Quests, v)
	}
	return b, nil
}

// FishingQuests 委託頁（換日時順便出新的委託）。
func (f *FishingService) FishingQuests(ctx context.Context, playerID int64) (QuestBoard, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (QuestBoard, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return QuestBoard{}, err
		}
		_, st, _, err := f.lockedQuests(ctx, t, farm, now)
		if err != nil {
			return QuestBoard{}, err
		}
		return f.questBoard(ctx, t, farm, st)
	})
}

// ClaimFishingQuest 領取完成的委託；交魚委託這時才從魚簍扣魚。
func (f *FishingService) ClaimFishingQuest(ctx context.Context, playerID int64, id int) (ActionResult, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, st, _, err := f.lockedQuests(ctx, t, farm, now)
		if err != nil {
			return ActionResult{}, err
		}
		q, err := st.Find(id)
		if err != nil {
			return ActionResult{}, err
		}
		if q.Claimed {
			return ActionResult{}, gameerr.Validationf("這個委託已經領過了。")
		}
		_, types, err := questFishList(ctx, t)
		if err != nil {
			return ActionResult{}, err
		}
		gold, extra := q.Gold, ""
		if q.Kind == boat.QDeliver { // 交魚：從魚簍挑最便宜的，交到價值夠為止，用收購價 ×DeliverPct% 買下
			low := types[q.Fish].MinPrice
			want := q.DeliverValue(low)
			rows, err := db.QueryStructs[models.FarmFish](ctx, t, "SELECT * FROM farm_fish WHERE farm_id = $1 AND fish_code = $2 AND "+
				fishrepo.InBasket("")+" ORDER BY price, id LIMIT $3 FOR UPDATE", farm.ID, q.Fish, q.Need) // 每條至少算最低價，最多就是 Need 條
			if err != nil {
				return ActionResult{}, err
			}
			prices := make([]int, len(rows))
			for i, r := range rows {
				prices[i] = r.Price
			}
			take, value := boat.DeliverTake(prices, low, want)
			if value < want {
				return ActionResult{}, gameerr.New(gameerr.Validation, "魚簍裡的%s不夠：要價值 %s，現在 %d 條共 %s。",
					fishNameOf(ctx, types, q.Fish), numfmt.Comma(want), len(rows), numfmt.Comma(value))
			}
			pay := 0
			for _, r := range rows[:take] { // 每條魚記收購價（×DeliverPct%），魚簍與賣魚紀錄都看得到
				each := r.Price * boat.Current().Quests.DeliverPct / 100
				pay += each
				if _, err := db.UpdateByID(ctx, t, "farm_fish", r.ID, db.C("sold_at", now), db.C("sold_price", each)); err != nil {
					return ActionResult{}, err
				}
			}
			gold += pay
			extra = txf(ctx, "（交出 %d 條，收購 💰 %s）", take, numfmt.Comma(pay))
		} else if !q.Done() {
			return ActionResult{}, gameerr.New(gameerr.Validation, "委託還沒完成（%d / %d）。", q.Have, q.Need)
		}
		item := q.Item
		if item == boat.QuestBottle {
			item = boat.OpenBottle(f.FishingRng)
		}
		itemText := ""
		if item != "" {
			if err := inventory.Add(ctx, t, farm.ID, item, 1, "normal", "none"); err != nil {
				return ActionResult{}, err
			}
			label := questItemLabel(ctx, item)
			if q.Item == boat.QuestBottle {
				label = txf(ctx, "🍾 漂流瓶開出 %s", txt(ctx, boat.ItemLabel(item)))
			}
			itemText = txf(ctx, "，另外拿到 %s ×1", label)
		}
		q.Claimed = true
		farm.Gold += gold
		if err := f.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		desc := fmt.Sprintf("漁會委託完成獎勵，金幣 +%d", gold)
		if err := f.record(ctx, t, farm, rules.EvQuestReward, desc, rec{ItemCode: "fishing_quest", Quantity: 1, GoldDelta: gold}); err != nil {
			return ActionResult{}, err
		}
		if err := saveSettingsTool(ctx, t, farm.ID, tool, boat.QuestToolCode, st.Encode(), now); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "📜 委託完成！拿到 💰 %s 金幣%s%s", numfmt.Comma(gold), extra, itemText)
		return result(msg, farm.Gold, gold, "", 0), nil
	})
}

// RerollFishingQuest 換掉一個委託：每天第 1 次免費，之後越換越貴（第 22 節）。
func (f *FishingService) RerollFishingQuest(ctx context.Context, playerID int64, id int) (ActionResult, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, st, maxSpot, err := f.lockedQuests(ctx, t, farm, now)
		if err != nil {
			return ActionResult{}, err
		}
		cost := boat.Current().Quests.RerollCostAt(st.Rerolls)
		if farm.Gold < cost {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：換委託要 %s，目前只有 %s。", numfmt.Comma(cost),
				numfmt.Comma(farm.Gold))
		}
		fish, _, err := questFishList(ctx, t)
		if err != nil {
			return ActionResult{}, err
		}
		if cost, err = st.Reroll(id, now, maxSpot, fish, f.FishingRng); err != nil {
			return ActionResult{}, err
		}
		if cost > 0 {
			farm.Gold -= cost
			if err := f.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
				return ActionResult{}, err
			}
			if err := f.record(ctx, t, farm, rules.EvBuyItem, fmt.Sprintf("換漁會委託，金幣 -%d", cost),
				rec{ItemCode: "fishing_quest", Quantity: 1, GoldDelta: -cost}); err != nil {
				return ActionResult{}, err
			}
		}
		if err := saveSettingsTool(ctx, t, farm.ID, tool, boat.QuestToolCode, st.Encode(), now); err != nil {
			return ActionResult{}, err
		}
		msg := txt(ctx, "🔄 換了一個新的委託（這次免費）。")
		if cost > 0 {
			msg = txf(ctx, "🔄 換了一個新的委託（花了 💰 %s）。", numfmt.Comma(cost))
		}
		return result(msg, farm.Gold, -cost, "", 0), nil
	})
}

// questCatch 手動釣到魚：更新委託進度，回傳結算畫面的說明（沒有進度時為空）。
func (f *FishingService) questCatch(ctx context.Context, t *db.Tx, farm *models.Farm, row *models.FishingSession, info boatInfo,
	method, finishBy string, stars int, now time.Time) (string, error) {
	ft, err := fishrepo.GetFishType(ctx, t, row.FishCode, false)
	if err != nil || ft == nil {
		return "", err
	}
	tool, st, _, err := f.lockedQuests(ctx, t, farm, now)
	if err != nil {
		return "", err
	}
	c := boat.QuestCatch{Fish: row.FishCode, Spot: info.Spot, Temper: ft.Temper, WeightG: row.WeightG, Method: method, Stars: stars,
		Giant: row.WeightG > ft.MaxWeightG, Finish: finishBy, Layer: ft.Layer}
	if info.Spot == fishing.SpotCoast {
		c.Tide, _ = fishing.TideAt(now)
	}
	var notes []string
	if boat.NoviceEnabled { // 🆕 新手逐步開放（第 9 批）：剛好釣到第 20 條時開放其他個性與收尾
		if n, err := manualCatches(ctx, t, farm.ID); err != nil {
			return "", err
		} else if n == boat.NoviceCatches {
			notes = append(notes, txt(ctx, "🆕 解鎖了：其他 6 種魚的個性（會出招）、🥅 收尾（抄網、魚鉤叉、直接拉起）。到「📜 委託」看阿海的教學委託！"))
		}
	}
	hits := st.Record(c, now)
	if len(hits) == 0 {
		return strings.Join(notes, "\n"), nil
	}
	if err := saveSettingsTool(ctx, t, farm.ID, tool, boat.QuestToolCode, st.Encode(), now); err != nil {
		return "", err
	}
	for _, q := range hits {
		if q.Done() {
			notes = append(notes, txt(ctx, "📜 委託完成！到「📜 委託」領取獎勵"))
		} else {
			notes = append(notes, txf(ctx, "📜 委託進度 %d / %d", q.Have, q.Need))
		}
	}
	return strings.Join(notes, "\n"), nil
}

// questTrip 出航一次：教學委託「完成第一次出航」（第 9 批）。
func (f *FishingService) questTrip(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) error {
	tool, st, _, err := f.lockedQuests(ctx, t, farm, now)
	if err != nil || !st.RecordTrip() {
		return err
	}
	return saveSettingsTool(ctx, t, farm.ID, tool, boat.QuestToolCode, st.Encode(), now)
}

// questSummary 釣魚畫面用：已領取、可以領、全部，以及還沒領的委託（直接列在釣魚中心與結算畫面，2026-12-24）。
// 不寫入：換日後還沒出題時算 0 個（呼叫端要列出今天的委託時先用 ensureQuests 出題）。
func (f *FishingService) questSummary(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) (finished, claimable, total int,
	open []FishQuestView, err error) {
	tool, err := settingsTool(ctx, t, farm.ID, boat.QuestToolCode, false)
	if err != nil {
		return 0, 0, 0, nil, err
	}
	st := boat.ParseQuests(toolSettings(tool))
	total = len(st.Quests)
	if st.Day != boat.QuestDay(now) { // 昨天的委託不列；教學委託不會過期
		st.Quests, total = nil, boat.QuestsPerDay
	}
	pending := false
	for _, q := range slices.Concat(st.Tutorial, st.Quests) {
		pending = pending || !q.Claimed
	}
	if !pending {
		return len(st.Quests), 0, total, nil, nil
	}
	b, err := f.questBoard(ctx, t, farm, st)
	if err != nil {
		return 0, 0, 0, nil, err
	}
	for _, q := range slices.Concat(b.Tutorials, b.Quests) {
		if !q.Claimed {
			open = append(open, q)
		}
	}
	return b.Finished, b.Claimable, total, open, nil
}

// ensureQuests 今天的委託還沒出題時先出題（打開釣魚中心就看得到，不用先進委託頁）；平常不鎖定、不寫入。
func (f *FishingService) ensureQuests(ctx context.Context, t *db.Tx, playerID int64, level int, now time.Time) error {
	if !dailyQuestsOpen(level) {
		return nil
	}
	farm, err := f.farmOf(ctx, t, playerID)
	if err != nil {
		return err
	}
	tool, err := settingsTool(ctx, t, farm.ID, boat.QuestToolCode, false)
	if err != nil || boat.ParseQuests(toolSettings(tool)).Day == boat.QuestDay(now) {
		return err
	}
	if farm, err = f.lockedFarm(ctx, t, playerID); err != nil {
		return err
	}
	_, _, _, err = f.lockedQuests(ctx, t, farm, now)
	return err
}
