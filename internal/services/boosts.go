package services

// 限時增益道具與新寵物的共用規則（Go 版新增，2026-11-18）：
//   - 雨衣稻草人、灑水器、幸運香包、寵物零食：使用後在 farm_effects 記一筆限時效果（effect_code = 道具代碼），
//     有效期間再次使用會延長；各效果在對應的規則中判斷（暴風、澆水、播種與菇房、寵物加成）。
//   - 寵物加成：等級加成（pets.BonusPct），寵物零食生效時 ×1.5。

import (
	"context"
	"fmt"
	"maps"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/weather"
	"farmgm/internal/repositories/inventory"
	"farmgm/internal/repositories/items"
	"farmgm/internal/repositories/pets"

	eventrules "farmgm/internal/game/events"
	petrules "farmgm/internal/game/pets"
)

// BoostView 增益道具頁的一項。
type BoostView struct {
	Code, Name, Emoji, Desc string
	Have                    int
	Price                   int        // 道具商店的價格；用加工做的為 0
	Recipe                  string     // 用加工做的：在哪裡、用什麼做（商店販售的為空）
	ActiveUntil             *time.Time // 效果中時的結束時間
	Tip                     string     // 看天氣才有用的道具：現在適不適合用（2026-12-22）
}

// boostTip 雨衣稻草人、灑水器只在特定天氣有效：依今天、明天的天氣提示現在適不適合用，避免白白用掉。
func boostTip(ctx context.Context, code string, now time.Time) string {
	today, tomorrow := weather.On(now, 0), weather.On(now, 1)
	switch code {
	case balance.ItemStormGuard:
		switch {
		case today.Code == weather.Storm:
			return txt(ctx, "👍 今天有暴風，現在用正好")
		case tomorrow.Code == weather.Storm:
			return txt(ctx, "👍 明天有暴風，收成前再用")
		}
		return txt(ctx, "💡 今天和明天都沒有暴風，先留著")
	case balance.ItemSprinkler:
		if today.Code == weather.Sunny {
			return txt(ctx, "💡 今天是晴天，本來就有加速，先留著")
		}
		return txt(ctx, "👍 今天不是晴天，現在用正好")
	}
	return ""
}

// Boosts 增益道具的持有數量與效果狀態（只讀取不鎖）。
func (s *GameService) Boosts(ctx context.Context, playerID int64) ([]BoostView, error) {
	now := s.now()
	return inTx(ctx, s, func(t *db.Tx) ([]BoostView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		have, err := boostStacks(ctx, t, farm.ID, balance.BoostOrder...)
		if err != nil {
			return nil, err
		}
		effects, err := items.ListEffects(ctx, t, farm.ID)
		if err != nil {
			return nil, err
		}
		out := make([]BoostView, 0, len(balance.BoostOrder))
		for _, code := range balance.BoostOrder {
			b := balance.Boosts[code]
			v := BoostView{Code: code, Name: balance.BoostName(code), Emoji: b.Emoji, Desc: b.Desc, Have: stackTotal(have[code]), Tip: boostTip(ctx, code, now)}
			if _, ok := balance.Items[code]; ok {
				v.Price = balance.ItemPrice(code)
			} else if rc, ok := balance.Recipes[code]; ok {
				v.Recipe = txf(ctx, "在%s用%s製作", balance.BuildingOf(rc.Building).Name, recipeInputsText(rc))
			}
			for _, e := range effects {
				if e.EffectCode == code && !now.Before(e.StartedAt) && now.Before(e.ExpiresAt) {
					until := e.ExpiresAt
					v.ActiveUntil = &until
				}
			}
			out = append(out, v)
		}
		return out, nil
	})
}

// boostStacks 增益道具的庫存（所有品質，品質低的排前面）。寵物零食、幸運香包是加工做的，2026-12-23 起成品有品質，
// 效果不分品質，使用時先用品質低的（原本只認普通品質，有品質的用不了）。
func boostStacks(ctx context.Context, t *db.Tx, farmID int64, codes ...string) (map[string][]inventory.Stack, error) {
	return itemStacks(ctx, t, farmID, codes, models.QualityCodes, orderMutations)
}

func recipeInputsText(rc balance.Recipe) string {
	text := ""
	for i, c := range rc.InputOrder {
		if i > 0 {
			text += "＋"
		}
		text += fmt.Sprintf("%s ×%d", ItemName(c, nil), rc.Inputs[c])
	}
	return text
}

// UseBoost 使用一個增益道具：扣 1 個，開始或延長效果。
func (s *GameService) UseBoost(ctx context.Context, playerID int64, code string) (ActionResult, error) {
	b, ok := balance.Boosts[code]
	if !ok {
		return ActionResult{}, gameerr.NotFoundf("沒有「%s」這種增益道具。", code)
	}
	name := balance.BoostName(code)
	duration := time.Duration(b.Hours) * time.Hour
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		stacks, err := boostStacks(ctx, t, farm.ID, code)
		if err != nil {
			return ActionResult{}, err
		}
		_, ok, err := removeStacks(ctx, t, farm.ID, stacks[code], 1)
		if err != nil {
			return ActionResult{}, err
		}
		if !ok {
			return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "沒有%s。", name)
		}
		now, note := s.now(), ""
		if code == balance.ItemPetTreat { // 重新開始會蓋掉上一次的生效時間：自動釣魚機先結算到現在（2026-12-28）
			st, err := s.settleAutoFish(ctx, t, farm)
			if err != nil {
				return ActionResult{}, err
			}
			if n := st.Note(); n != "" {
				note = "\n" + n
			}
		}
		e, action, err := extendEffect(ctx, t, farm.ID, code, duration, now)
		if err != nil {
			return ActionResult{}, err
		}
		until := taipeiFmt(e.ExpiresAt, "01-02 15:04")
		if err := s.record(ctx, t, farm, rules.EvUseItem, fmt.Sprintf("使用%s（%s），效果到 %s", name, action, until),
			rec{ItemCode: code, Quantity: 1}); err != nil {
			return ActionResult{}, err
		}
		left := LongDuration(rules.RemainingSeconds(&e.ExpiresAt, now))
		return result(txf(ctx, "已%s%s：%s。效果剩餘 %s（到 %s）。", action, name, b.Desc, left, until)+note, farm.Gold, 0, code, 1), nil
	})
}

// extendEffect 啟用限時效果：生效中時延長 duration，否則從現在起算（UseBoost 與回歸禮包共用；farm 必須已鎖定）。
// 回傳效果與動作（「啟用」或「延長」）。
func extendEffect(ctx context.Context, t *db.Tx, farmID int64, code string, duration time.Duration, now time.Time) (*models.FarmEffect, string, error) {
	e, err := items.GetEffect(ctx, t, farmID, code)
	if err != nil {
		return nil, "", err
	}
	action := "啟用"
	switch {
	case e != nil && !now.Before(e.StartedAt) && now.Before(e.ExpiresAt):
		e.ExpiresAt = e.ExpiresAt.Add(duration)
		action = "延長"
		_, err = db.UpdateByID(ctx, t, models.TableFarmEffect, e.ID, db.C("expires_at", e.ExpiresAt))
	case e != nil:
		e.StartedAt, e.ExpiresAt = now, now.Add(duration)
		_, err = db.UpdateByID(ctx, t, models.TableFarmEffect, e.ID, db.C("started_at", e.StartedAt), db.C("expires_at", e.ExpiresAt))
	default:
		e = &models.FarmEffect{FarmID: farmID, EffectCode: code, Multiplier: 1, StartedAt: now, ExpiresAt: now.Add(duration)}
		e.ID, err = db.InsertReturningID(ctx, t, models.TableFarmEffect, db.C("farm_id", e.FarmID), db.C("effect_code", e.EffectCode),
			db.C("multiplier", e.Multiplier), db.C("started_at", e.StartedAt), db.C("expires_at", e.ExpiresAt))
	}
	return e, action, err
}

// boostActive 增益道具的效果是否生效中（同一筆交易的逐格迴圈中只查一次）。
func (s *GameService) boostActive(ctx context.Context, t *db.Tx, farmID int64, code string, now time.Time) (bool, error) {
	return db.Memo(t, effectKey{farmID, code}, func() (bool, error) {
		return items.EffectActive(ctx, t, farmID, code, now)
	})
}

// petPct 寵物目前的加成 %（沒有這隻寵物時為 0）：等級加成，寵物零食生效時 ×1.5（最多 100%）。
func (s *GameService) petPct(ctx context.Context, t *db.Tx, farmID int64, code string) (int, error) {
	level, err := db.Memo(t, petKey{farmID, code}, func() (*int, error) { return pets.Level(ctx, t, farmID, code) })
	if err != nil || level == nil {
		return 0, err
	}
	pct := petrules.BonusPct(code, level)
	treat, err := s.boostActive(ctx, t, farmID, balance.ItemPetTreat, s.now())
	if err != nil {
		return 0, err
	}
	if treat {
		pct = balance.PetTreatBoost(pct)
	}
	return pct, nil
}

// petPctAt 同 petPct，但寵物零食看 at 這個時間有沒有生效（自動釣魚機補算用，2026-12-28）：之前累積的魚不會跟著加成，
// 零食過期後才結算時，生效期間釣到的也照樣有。
func (s *GameService) petPctAt(ctx context.Context, t *db.Tx, farmID int64, code string) (func(at time.Time) int, error) {
	level, err := db.Memo(t, petKey{farmID, code}, func() (*int, error) { return pets.Level(ctx, t, farmID, code) })
	if err != nil || level == nil {
		return func(time.Time) int { return 0 }, err
	}
	treat, err := items.GetEffect(ctx, t, farmID, balance.ItemPetTreat)
	if err != nil {
		return nil, err
	}
	pct := petrules.BonusPct(code, level)
	return func(at time.Time) int {
		if treat != nil && !at.Before(treat.StartedAt) && at.Before(treat.ExpiresAt) {
			return balance.PetTreatBoost(pct)
		}
		return pct
	}, nil
}

// fishEffects 魚餌效果加上當天天氣與小鳥的稀有度加成（2026-11-18；小鳥加成受寵物零食影響）。
func (s *GameService) fishEffects(ctx context.Context, t *db.Tx, farmID int64, at time.Time, bait fishing.Effects) (fishing.Effects, error) {
	pct, err := s.petPct(ctx, t, farmID, petrules.Bird)
	if err != nil {
		return nil, err
	}
	luck, err := s.eventEffect(ctx, t, "fish_luck_bp", at)
	if err != nil {
		return nil, err
	}
	return withBird(withEventLuck(weather.Today(at).FishEffects(bait), luck.Value), pct), nil
}

// withEventLuck 加上限時活動的釣魚稀有度（回傳新的 map；bp 為 0 時原樣回傳；2026-12-25）。
func withEventLuck(effects fishing.Effects, bp int) fishing.Effects {
	if bp <= 0 {
		return effects
	}
	out := maps.Clone(effects)
	if out == nil {
		out = fishing.Effects{}
	}
	rare, epic, legendary := eventrules.FishLuck(bp)
	out["rare_bp"] += rare
	out["epic_bp"] += epic
	out["legendary_bp"] += legendary
	return out
}

// withBird 加上小鳥的稀有度加成（回傳新的 map；pct 為 0 時原樣回傳）。
func withBird(effects fishing.Effects, pct int) fishing.Effects {
	if pct <= 0 {
		return effects
	}
	out := make(fishing.Effects, len(effects)+3)
	for k, v := range effects {
		out[k] = v
	}
	for r, bp := range petrules.BirdFishBP(pct) {
		out[r+"_bp"] += bp
	}
	return out
}
