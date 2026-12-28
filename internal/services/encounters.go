package services

// 🎲 遭遇（2026-12-28；規則在 game/boat/encounters.go）：釣到魚之後偶爾出現、要玩家自己選的小事件。
// 下一竿之前有效，選過或拋下一竿就結束。金幣進出寫交易紀錄（item_code 是「event_遭遇代碼」，和隨機事件一起統計）。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/numfmt"
	fishrepo "farmgm/internal/repositories/fishing"
	"farmgm/internal/repositories/inventory"
)

// EncounterView 結算畫面上等玩家選的遭遇。
type EncounterView struct {
	Session     int64
	Label, Text string
	Hint        string // 選之前要知道的規則（"" = 不用說明）
	Choices     []boat.EncounterChoice
}

// meetEncounter 釣到魚時擲遭遇，存進漁船狀態（下一竿前有效）。
func (f *FishingService) meetEncounter(ctx context.Context, t *db.Tx, farm *models.Farm, row *models.FishingSession, spot int, now time.Time) error {
	if !boat.EncountersEnabled {
		return nil
	}
	tool, st, err := lockedBoat(ctx, t, farm.ID)
	if err != nil {
		return err
	}
	bait, err := spareBait(ctx, t, farm.ID)
	if err != nil {
		return err
	}
	can := func(code string) bool {
		switch code {
		case boat.EnOtter:
			return bait >= boat.OtterBait
		case boat.EnDare: // 付不起押金就不會來
			return farm.Gold >= boat.EncounterGold(spot, boat.DareStakePct, func() float64 { return 0.999 })
		case boat.EnGhost:
			return farm.Gold >= boat.EncounterGold(spot, boat.GhostStakePct, func() float64 { return 0.999 })
		case boat.EnScale: // 共鳴關掉時沒有意義
			return boat.Current().Legend.Combo > 0
		}
		return true
	}
	if st.RollEncounter(spot, row.ID, can, f.FishingRng) == nil {
		return nil
	}
	return saveBoat(ctx, t, farm.ID, tool, st, now)
}

// spareBait 裝備中的魚餌還有幾個（假餌不算：很貴，平常也不會用掉）。
func spareBait(ctx context.Context, t *db.Tx, farmID int64) (int, error) {
	equipped, err := fishrepo.EquippedGear(ctx, t, farmID)
	if err != nil {
		return 0, err
	}
	b, ok := equipped["bait"]
	if !ok || fishing.IsLure(b.Gear.Code) {
		return 0, nil
	}
	return b.Owned.Quantity, nil
}

// pendingEncounter 這一竿之後遇到、還沒選的遭遇（只讀，不能用交易內的快取：同一筆交易可能剛寫過）。
func pendingEncounter(ctx context.Context, t *db.Tx, row *models.FishingSession) (*EncounterView, error) {
	if row.Status != "landed" {
		return nil, nil
	}
	tool, err := db.QueryStruct[models.FarmTool](ctx, t,
		"SELECT * FROM farm_tools WHERE farm_id = $1 AND tool_code = $2 ORDER BY id DESC LIMIT 1", row.FarmID, boat.ToolCode)
	if err != nil {
		return nil, err
	}
	e := boat.Parse(toolSettings(tool)).Encounter
	if e == nil || e.Session != row.ID || boat.EncounterLabel(e.Code) == "" {
		return nil, nil
	}
	v := &EncounterView{Session: e.Session, Label: txt(ctx, boat.EncounterLabel(e.Code)), Text: txt(ctx, boat.EncounterText(e.Code)),
		Choices: e.Choices()}
	switch e.Code {
	case boat.EnOctopus:
		v.Text += txt(ctx, e.OctopusCue())
	case boat.EnFog:
		left, right := e.FogCues()
		v.Text += "\n" + txf(ctx, "⬅️ 左邊：%s\n➡️ 右邊：%s", txt(ctx, left), txt(ctx, right))
	case boat.EnDare:
		v.Hint = txf(ctx, "押金 %s 金幣，做到拿回 %s", numfmt.Comma(e.Stake), numfmt.Comma(e.Prize()))
	case boat.EnTurtle:
		v.Hint = txf(ctx, "🤲 接下來 %d 竿上鉤變慢，但牠會送你 1 個道具；✂️ 馬上拿到金幣", boat.TurtleSlow)
	case boat.EnSiren:
		v.Hint = txt(ctx, "可能遇到大魚，也可能迷路掉魚餌")
	case boat.EnMeteor:
		v.Hint = txf(ctx, "🐟 下一竿至少史詩；🎁 有 %d%% 機率拿到 1 個道具", boat.MeteorGiftPct)
	case boat.EnChests:
		v.Hint = txt(ctx, "🪵 一定有一些金幣；🥈 一半機會裝滿銀光；🌟 很難打開，但是裡面最多")
	case boat.EnGate:
		v.Hint = txf(ctx, "現在可以帶走 %s 金幣；再開一道門會變成 %s，但門也可能關上，什麼都拿不到", numfmt.Comma(e.Pot), numfmt.Comma(e.NextPot()))
	case boat.EnScale:
		v.Hint = txf(ctx, "🫧 共鳴 +%d；🌊 一半機會共鳴 +%d；🌌 有機會直接滿格，不然共鳴會歸零", boat.ScaleSmall, boat.ScaleMid)
	case boat.EnWhale:
		v.Hint = txt(ctx, "🎵 魚影至少是稀有；🌊 一半機會變成史詩；🌌 有一點點機會變成傳說。沒跟上的話，魚影會小一號")
	case boat.EnGhost:
		v.Hint = txf(ctx, "猜一次 %s 金幣，找到珍珠拿回 %s", numfmt.Comma(e.Stake), numfmt.Comma(e.GhostPrize()))
	case boat.EnMirror:
		v.Hint = txf(ctx, "照一照，魚可能變得更亮、更值錢，也可能變得黯淡（魚價 ×%s～×%s）", boat.BPText(boat.MirrorDim), boat.BPText(boat.MirrorBright))
	}
	return v, nil
}

// AnswerEncounter 選一個做法。回傳那一竿的結算畫面（EncounterText 是結果；石門開了之後 Encounter 是下一道門）。
func (f *FishingService) AnswerEncounter(ctx context.Context, playerID, sessionID int64, choice string) (FishingView, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (FishingView, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return FishingView{}, err
		}
		tool, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return FishingView{}, err
		}
		if st.Encounter == nil || st.Encounter.Session != sessionID { // 重複點擊、或已經釣下一竿
			return FishingView{}, gameerr.Validationf("這個事件已經結束了。")
		}
		e := *st.Encounter
		if !e.Has(choice) {
			return FishingView{}, gameerr.Validationf("沒有這個選項。")
		}
		row, err := fishrepo.LastSession(ctx, t, farm.ID)
		if err != nil {
			return FishingView{}, err
		}
		if row == nil || row.ID != sessionID {
			return FishingView{}, gameerr.Validationf("這個事件已經結束了。")
		}
		st.Encounter = nil
		text, err := f.encounterResult(ctx, t, farm, &st, e, choice, row, now)
		if err != nil {
			return FishingView{}, err
		}
		if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
			return FishingView{}, err
		}
		v, err := f.sessionView(ctx, t, row, now)
		v.EncounterText = txt(ctx, boat.EncounterLabel(e.Code)) + "｜" + text
		return v, err
	})
}

// encounterResult 套用選擇的結果（農場、漁船都已鎖定；漁船狀態由呼叫端存回）；回傳畫面文字。
func (f *FishingService) encounterResult(ctx context.Context, t *db.Tx, farm *models.Farm, st *boat.State, e boat.Encounter, choice string,
	row *models.FishingSession, now time.Time) (string, error) {
	rng, spot := f.FishingRng, readBoatInfo(row.State).Spot
	lucky100 := func(pct int) bool { return rng()*100 < float64(pct) }
	gold := func(pct int, format string) (string, error) { // 給金幣並回傳說明（format 有一個 %s：金額）
		n := boat.EncounterGold(spot, pct, rng)
		return txf(ctx, format, numfmt.Comma(n)), f.encounterGold(ctx, t, farm, e.Code, n)
	}
	slow := func() { st.JellyLeft += boat.EncounterJelly }
	lucky := func() (string, error) { // 下一竿至少史詩；傳說海域的魚影已經在眼前，直接換掉
		st.LuckyFloat = true
		if st.SpotAt(now) == fishing.SpotLegend && st.Shadow != nil {
			if boat.FloatRarity(st.Shadow.Rarity) == st.Shadow.Rarity { // 已經是史詩以上：留給再下一個
				return txt(ctx, "再下一個魚影至少是史詩！"), nil
			}
			_, err := f.floatShadow(ctx, t, farm, st, now)
			return txt(ctx, "眼前的魚影變大了，現在是史詩！"), err
		}
		return txt(ctx, "下一竿至少是史詩魚！"), nil
	}
	gift := func() (string, error) { // 漂流瓶裡的道具
		code := boat.OpenBottle(rng)
		emoji, name, _ := strings.Cut(boat.ItemLabel(code), " ")
		return emoji + " " + txt(ctx, name), inventory.Add(ctx, t, farm.ID, code, 1, "normal", "none")
	}
	switch e.Code {
	case boat.EnChests:
		switch {
		case choice == "wood":
			return gold(boat.ChestWoodPct, "🪵 裡面有 %s 金幣")
		case choice == "silver" && lucky100(boat.ChestSilverOdds):
			return gold(boat.ChestSilverPct, "🥈 銀光灑了出來！+%s 金幣")
		case choice == "silver":
			return txt(ctx, "🥈 裡面只剩下海水"), nil
		case lucky100(boat.ChestStarOdds):
			return gold(boat.ChestStarPct, "🌟 星光衝上天空！+%s 金幣")
		}
		return txt(ctx, "🌟 箱子打不開，慢慢沉回海底了"), nil
	case boat.EnGate:
		if strings.HasPrefix(choice, boat.GateGo) {
			if !e.OpenDoor(rng) {
				return txt(ctx, "🚪 門突然關上，你空著手跑出來"), nil
			}
			if e.Door < boat.GateDoors { // 還有下一道：遭遇留著繼續選
				st.Encounter = &e
				return txf(ctx, "🚪 第 %d 道門開了，裡面更亮！", e.Door), nil
			}
			return txf(ctx, "👑 你走到最裡面了！帶走 %s 金幣", numfmt.Comma(e.Pot)), f.encounterGold(ctx, t, farm, e.Code, e.Pot)
		}
		return txf(ctx, "🎒 你帶著 %s 金幣離開了", numfmt.Comma(e.Pot)), f.encounterGold(ctx, t, farm, e.Code, e.Pot)
	case boat.EnScale:
		combo := boat.Current().Legend.Combo
		switch {
		case choice == "small":
			st.Resonance = min(combo, st.Resonance+boat.ScaleSmall)
		case choice == "mid" && lucky100(boat.ScaleMidOdds):
			st.Resonance = min(combo, st.Resonance+boat.ScaleMid)
		case choice == "mid":
			return txt(ctx, "⚖️ 天秤晃了一下，什麼都沒發生"), nil
		case lucky100(boat.ScaleBigOdds):
			st.Resonance = combo
		default:
			st.Resonance = 0
			return txt(ctx, "🌌 願望太重了，共鳴歸零"), nil
		}
		return txf(ctx, "🔮 海神答應了！共鳴增加到 %d / %d", st.Resonance, combo), nil
	case boat.EnWhale:
		if st.SpotAt(now) != fishing.SpotLegend || st.Shadow == nil { // 已經回航
			return "", gameerr.Validationf("這個事件已經結束了。")
		}
		old, ok := st.Shadow.Rarity, true
		next := boat.ShadowUp(old, "rare")
		switch choice {
		case "dive":
			ok, next = lucky100(boat.WhaleDiveOdds), boat.ShadowUp(old, "epic")
		case "ride":
			ok, next = lucky100(boat.WhaleRideOdds), "legendary"
		}
		if !ok {
			next = boat.ShadowDown(old)
		}
		st.Shadow = &boat.Shadow{Rarity: next}
		size := txt(ctx, fishing.ShadowSizes[next])
		switch {
		case !ok && next == old:
			return txt(ctx, "🫧 你沒跟上，幸好魚影還在"), nil
		case !ok:
			return txf(ctx, "🫧 你沒跟上，魚影變成%s的了", size), nil
		case next == old:
			return txt(ctx, "🎵 歌聲真好聽，魚影沒有變"), nil
		}
		return txf(ctx, "🐋 牠帶你找到大魚了！眼前的魚影變成%s的", size), nil
	case boat.EnGhost:
		if choice == "no" {
			return txt(ctx, "船長揮揮帽子，消失在霧裡"), nil
		}
		if farm.Gold < e.Stake {
			return "", gameerr.New(gameerr.InsufficientGold, "金幣不足：需要 %s，目前只有 %s。", numfmt.Comma(e.Stake), numfmt.Comma(farm.Gold))
		}
		if rng()*3 < 1 { // 三個貝殼機會一樣；交易紀錄只記差額
			return txf(ctx, "⚪ 找到珍珠了！拿回 %s 金幣", numfmt.Comma(e.GhostPrize())), f.encounterGold(ctx, t, farm, e.Code, e.GhostPrize()-e.Stake)
		}
		return txf(ctx, "🐚 裡面是空的，船長收下 %s 金幣", numfmt.Comma(e.Stake)),
			f.eventGold(ctx, t, farm, -e.Stake, rules.EvFishingBuy, e.Code, fmt.Sprintf("遭遇：幽靈船長的貝殼 −%d 金幣", e.Stake))
	case boat.EnMirror:
		fish, err := fishrepo.SessionFish(ctx, t, row.ID)
		if err != nil {
			return "", err
		}
		if fish == nil || fish.SoldAt != nil { // 已經回航結算
			return "", gameerr.Validationf("這個事件已經結束了。")
		}
		if choice == "keep" {
			return txt(ctx, "🧺 你把魚收好，鏡子散成一片水花"), nil
		}
		pct, text := boat.MirrorDim, "🌫️ 魚的光芒變淡了，現在值 %s 金幣"
		if lucky100(boat.MirrorOdds) {
			pct, text = boat.MirrorBright, "🌟 魚全身亮了起來！現在值 %s 金幣"
		}
		price := max(1, numfmt.Round(float64(fish.Price)*float64(pct)/100))
		_, err = db.UpdateByID(ctx, t, "farm_fish", fish.ID, db.C("price", price))
		return txf(ctx, text, numfmt.Comma(price)), err
	case boat.EnCrates: // 三個箱子一樣機會：大獎、小獎、空的
		switch r := rng() * 3; {
		case r < 1:
			return gold(100, "🎉 裡面裝滿金幣！+%s 金幣")
		case r < 2:
			return gold(boat.CrateSmallPct, "有一點零錢，+%s 金幣")
		case spot == fishing.SpotCreek:
			return txt(ctx, "是空的，只有一隻寄居蟹跟你揮揮手"), nil
		}
		slow()
		return txf(ctx, "🪼 裡面跑出一群水母！接下來 %d 竿上鉤比較慢", boat.EncounterJelly), nil
	case boat.EnOctopus:
		said := txf(ctx, "牠出的是 %s！", txt(ctx, boat.OctopusName[e.OctopusHand()]))
		switch choice {
		case e.Answer:
			text, err := gold(boat.OctopusGoldPct, "你贏了！牠吐出 %s 金幣就溜走了")
			return said + text, err
		case e.OctopusHand():
			return said + txt(ctx, "平手！牠握握你的手就走了"), nil
		}
		lost, err := f.loseBait(ctx, t, farm.ID, boat.OctopusBait)
		if err != nil {
			return "", err
		}
		if lost == 0 {
			return said + txt(ctx, "你輸了，牠得意地揮揮腳走了"), nil
		}
		return said + txf(ctx, "你輸了，牠抱走 %d 個魚餌", lost), nil
	case boat.EnOtter:
		if choice == "no" {
			return txt(ctx, "水獺抱著石頭游走了"), nil
		}
		if n, err := spareBait(ctx, t, farm.ID); err != nil {
			return "", err
		} else if n < boat.OtterBait {
			return "", gameerr.Validationf("裝備中的魚餌不夠 %d 個。", boat.OtterBait)
		}
		if _, err := f.loseBait(ctx, t, farm.ID, boat.OtterBait); err != nil {
			return "", err
		}
		if rng()*100 < boat.OtterWinPct {
			return gold(boat.OtterGoldPct, "💎 是真的寶石！賣了 %s 金幣")
		}
		return txt(ctx, "🪨 只是一顆很亮的石頭，水獺笑得好開心"), nil
	case boat.EnDare:
		if choice == "no" {
			return txt(ctx, "老漁夫聳聳肩，划著船走了"), nil
		}
		if farm.Gold < e.Stake {
			return "", gameerr.New(gameerr.InsufficientGold, "金幣不足：需要 %s，目前只有 %s。", numfmt.Comma(e.Stake), numfmt.Comma(farm.Gold))
		}
		st.Dare = e.Prize()
		return txf(ctx, "付了 %s 金幣，下一竿釣出 ⭐⭐⭐ 就能拿回 %s！", numfmt.Comma(e.Stake), numfmt.Comma(st.Dare)),
			f.eventGold(ctx, t, farm, -e.Stake, rules.EvFishingBuy, boat.EnDare, fmt.Sprintf("遭遇：老漁夫的挑戰押金 %d 金幣", e.Stake))
	case boat.EnFog:
		switch choice {
		case e.Answer:
			st.ApplyEvent(boat.EvSchool, now)
			return txf(ctx, "🐟 找到魚群了！接下來 %d 竿稀有、史詩魚比較多", st.SchoolLeft), nil
		case "wait":
			return txt(ctx, "霧散了，什麼事都沒發生"), nil
		}
		slow()
		return txf(ctx, "🪼 走進水母群了，接下來 %d 竿上鉤比較慢", boat.EncounterJelly), nil
	case boat.EnTurtle:
		if choice == "cut" {
			return gold(boat.TurtleGoldPct, "海龜自由了！牠留下 %s 金幣")
		}
		st.JellyLeft += boat.TurtleSlow
		label, err := gift()
		return txf(ctx, "海龜很感謝你，送你 %s ×1", label), err
	case boat.EnSiren:
		if choice == "leave" {
			return txt(ctx, "你摀著耳朵離開，平安無事"), nil
		}
		if rng()*100 < boat.SirenWinPct {
			text, err := lucky()
			return txt(ctx, "🧜 人魚幫你把大魚趕過來了！") + text, err
		}
		slow()
		lost, err := f.loseBait(ctx, t, farm.ID, boat.SirenBait)
		if lost == 0 {
			return txf(ctx, "🌀 你迷路了！接下來 %d 竿上鉤比較慢", boat.EncounterJelly), err
		}
		return txf(ctx, "🌀 你迷路了！掉了 %d 個魚餌，接下來 %d 竿上鉤比較慢", lost, boat.EncounterJelly), err
	case boat.EnMeteor:
		switch choice {
		case "gold":
			return gold(boat.MeteorGoldPct, "✨ 天上掉下 %s 金幣")
		case "fish":
			text, err := lucky()
			return "✨ " + text, err
		}
		if rng()*100 >= boat.MeteorGiftPct {
			return txt(ctx, "流星太快了，願望沒有趕上"), nil
		}
		label, err := gift()
		return txf(ctx, "✨ 掉下來 %s ×1", label), err
	}
	return "", gameerr.Validationf("這個事件已經結束了。")
}

func (f *FishingService) encounterGold(ctx context.Context, t *db.Tx, farm *models.Farm, code string, gold int) error {
	return f.eventGold(ctx, t, farm, gold, rules.EvFishSell, code, fmt.Sprintf("遭遇：%s +%d 金幣", boat.EncounterLabel(code), gold))
}

// loseBait 裝備中的魚餌少 n 個（不夠就少剩下的；假餌不會少）；回傳少了幾個。
func (f *FishingService) loseBait(ctx context.Context, t *db.Tx, farmID int64, n int) (int, error) {
	equipped, err := fishrepo.EquippedGear(ctx, t, farmID)
	if err != nil {
		return 0, err
	}
	b, ok := equipped["bait"]
	if !ok || fishing.IsLure(b.Gear.Code) {
		return 0, nil
	}
	if n = min(n, b.Owned.Quantity); n <= 0 {
		return 0, nil
	}
	_, err = db.UpdateByID(ctx, t, "farm_fishing_gear", b.Owned.ID, db.C("quantity", b.Owned.Quantity-n))
	return n, err
}

// dareResult 🧓 老漁夫的挑戰：這一竿釣到時看品相（小溪沒有品相加成，但一樣看有沒有失誤）；沒接受挑戰是 ""。
func (f *FishingService) dareResult(ctx context.Context, t *db.Tx, farm *models.Farm, info boatInfo, state fishing.State, stars int) (string, error) {
	if info.Dare <= 0 {
		return "", nil
	}
	if info.Spot == fishing.SpotCreek {
		stars = state.FinalStars(boat.Stars(state.Mistakes, state.PeakPct))
	}
	if stars < 3 {
		return txf(ctx, "🧓 挑戰失敗：這次只有 %s，老漁夫收下押金", boat.StarText(stars)), nil
	}
	return txf(ctx, "🧓 挑戰成功！老漁夫給你 %s 金幣", numfmt.Comma(info.Dare)), f.encounterGold(ctx, t, farm, boat.EnDare, info.Dare)
}
