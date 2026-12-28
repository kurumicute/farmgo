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
		case boat.EnDare: // 付不起賭金就不會來
			return farm.Gold >= boat.EncounterGold(spot, boat.DareStakePct, func() float64 { return 0.999 })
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
	if boat.IsPuzzle(e.Code) {
		puzzleView(ctx, v, *e)
		return v, nil
	}
	switch e.Code {
	case boat.EnOctopus:
		v.Text += txt(ctx, e.OctopusCue())
	case boat.EnFog:
		left, right := e.FogCues()
		v.Text += "\n" + txf(ctx, "⬅️ 左邊：%s\n➡️ 右邊：%s", txt(ctx, left), txt(ctx, right))
	case boat.EnDare:
		v.Hint = txf(ctx, "賭金 %s 金幣，做到拿回 %s", numfmt.Comma(e.Stake), numfmt.Comma(e.Prize()))
	case boat.EnTurtle:
		v.Hint = txf(ctx, "🤲 接下來 %d 竿上鉤變慢，但牠會送你 1 個道具；✂️ 馬上拿到金幣", boat.TurtleSlow)
	case boat.EnSiren:
		v.Hint = txt(ctx, "可能遇到大魚，也可能迷路掉魚餌")
	case boat.EnMeteor:
		v.Hint = txf(ctx, "🐟 下一竿至少史詩；🎁 有 %d%% 機率拿到 1 個道具", boat.MeteorGiftPct)
	}
	return v, nil
}

// puzzleView 🧠 謎題的題目和獎勵（傳說海域）。
func puzzleView(ctx context.Context, v *EncounterView, e boat.Encounter) {
	for _, l := range boat.NewPuzzle(e.Code, e.Seed).Lines {
		args := make([]any, len(l.Args))
		for i, a := range l.Args {
			if s, ok := a.(string); ok {
				a = txt(ctx, s)
			}
			args[i] = a
		}
		v.Text += "\n" + txf(ctx, l.Format, args...)
	}
	prize := txt(ctx, "拿到金幣")
	switch e.Code {
	case boat.EnChests:
		prize = txt(ctx, "拿到 1 個船上道具")
	case boat.EnScale:
		prize = txf(ctx, "🔮 共鳴 +%d", boat.PuzzleResonance)
	case boat.EnWhale:
		prize = txt(ctx, "魚影至少變成史詩")
	}
	v.Hint = txf(ctx, "答對：%s；答錯：接下來 %d 竿上鉤變慢", prize, boat.EncounterJelly)
}

// AnswerEncounter 選一個做法。回傳那一竿的結算畫面（EncounterText 是結果）。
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
		text, err := f.encounterResult(ctx, t, farm, &st, e, choice, readBoatInfo(row.State).Spot, now)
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
	spot int, now time.Time) (string, error) {
	rng := f.FishingRng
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
	if boat.IsPuzzle(e.Code) && choice != e.Answer { // 答錯：告訴玩家答案
		slow()
		return txf(ctx, "❌ 正確答案是「%s」，接下來 %d 竿上鉤比較慢", txt(ctx, boat.NewPuzzle(e.Code, e.Seed).AnswerName()), boat.EncounterJelly), nil
	}
	switch e.Code {
	case boat.EnChests:
		label, err := gift()
		return txf(ctx, "✅ 答對了！寶箱裡有 %s ×1", label), err
	case boat.EnGate:
		return gold(boat.PuzzleGoldPct, "✅ 答對了！石門後面有 %s 金幣")
	case boat.EnGhost:
		return gold(boat.PuzzleGoldPct, "✅ 答對了！幽靈船長把 %s 金幣送給你")
	case boat.EnScale:
		combo := boat.Current().Legend.Combo
		if combo <= 0 { // 共鳴關掉時改給金幣
			return gold(boat.PuzzleGoldPct, "✅ 答對了！海神送你 %s 金幣")
		}
		st.Resonance = min(combo, st.Resonance+boat.PuzzleResonance)
		return txf(ctx, "✅ 答對了！🔮 共鳴增加到 %d / %d", st.Resonance, combo), nil
	case boat.EnWhale:
		text, err := lucky()
		return txt(ctx, "✅ 答對了！鯨魚幫你找大魚：") + text, err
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
			f.eventGold(ctx, t, farm, -e.Stake, rules.EvFishingBuy, boat.EnDare, fmt.Sprintf("遭遇：老漁夫的挑戰賭金 %d 金幣", e.Stake))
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
		stars = fishing.FinishStars(boat.Stars(state.Mistakes, state.PeakPct), state.Finish)
	}
	if stars < 3 {
		return txf(ctx, "🧓 挑戰失敗：這次只有 %s，老漁夫收下賭金", boat.StarText(stars)), nil
	}
	return txf(ctx, "🧓 挑戰成功！老漁夫給你 %s 金幣", numfmt.Comma(info.Dare)), f.encounterGold(ctx, t, farm, boat.EnDare, info.Dare)
}
