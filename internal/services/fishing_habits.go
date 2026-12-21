package services

// 魚的習性（2026-12-21 釣魚深化 v9，第 6 批）：浮標判讀、個性招式、巨物。
// 規則在 game/fishing/habits.go；這裡處理畫面欄位與「拉太早被嚇跑」。

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
)

// habitRng 習性用的亂數（試探、巨物、招式）；和 FishingRng 分開，原本的魚種、重量、拉扯順序不受影響。測試可替換。
var habitRng fishing.RNG = rand.Float64

// fightHabit 拉扯時的招式設定（測試關閉習性時沒有招式）。
func fightHabit() *fishing.Habit {
	if !fishing.HabitsEnabled {
		return nil
	}
	return &fishing.Habit{Rng: habitRng, Moves: boat.Current().Habits.Moves()}
}

// habitView 等上鉤時浮標試探了幾次、下一次畫面變化的時間；咬住時的文字；噴墨時看不到魚的動作。
func habitView(v *FishingView, s fishing.State, row *models.FishingSession, now time.Time) {
	switch v.Phase {
	case "waiting":
		for _, x := range s.Nibbles {
			at := row.StartedAt.Add(secondsDur(x))
			if !at.After(now) {
				v.Nibbles++
				continue
			}
			v.NextChange = &at
			break
		}
		if v.Nibbles > 0 {
			v.NibbleText = fishing.NibbleTextFor(s.Method, v.Nibbles)
		}
	case "bite":
		v.BiteText = fishing.BiteTextFor(s.Method, s.Bite)
	case "fighting":
		if s.Inked {
			v.IntentText = fishing.InkText
		}
	}
}

// loseLure 路亞時斷線、魚逃走：裝備中的假餌少 1 個（不會變負數）。
func (f *FishingService) loseLure(ctx context.Context, t *db.Tx, farmID int64, row *models.FishingSession) error {
	code := decodeGear(row.Gear)["bait"].Code
	if state, _, err := decodeState(row.State); err != nil || state.Method != fishing.MethodLure || !fishing.IsLure(code) {
		return err
	}
	_, err := t.Exec(ctx, `UPDATE farm_fishing_gear SET quantity = quantity - 1 WHERE farm_id = $1 AND gear_code = $2 AND quantity > 0`,
		farmID, code)
	return err
}

// methodBiteSpeed 釣法、潮汐對上鉤速度的影響（正數 = 比較快）：底釣比較慢、路亞與退潮比較快。
func methodBiteSpeed(c fishing.MethodConfig, method, tide string) int {
	pct := 0
	switch method {
	case fishing.MethodBottom:
		pct -= c.BottomWaitPct
	case fishing.MethodLure:
		pct += c.LureWaitPct
	}
	if tide == fishing.TideFalling {
		pct += c.FallingWaitPct
	}
	return pct
}

// scareFish 還沒真的咬住就拉竿：魚被嚇跑，重新等幾秒（魚餌還在、連竿不斷）；同一竿被嚇跑 2 次魚就走了（算沒有及時拉竿）。
func scareFish(ctx context.Context, t *db.Tx, row *models.FishingSession, now time.Time) error {
	state, _, err := decodeState(row.State)
	if err != nil {
		return err
	}
	state.Scares++
	if state.Scares >= fishing.MaxScares {
		if row.State, err = mergeState(row.State, state); err != nil {
			return err
		}
		if row.State, err = withLast(row.State, "🐟 魚被嚇跑兩次，游走了…（下次等浮標沉下去再拉）"); err != nil {
			return err
		}
		finish(row, "missed", now)
		return saveSession(ctx, t, row)
	}
	h := boat.Current().Habits
	wait := float64(h.ScareSeconds[0]) + float64(h.ScareSeconds[1]-h.ScareSeconds[0])*habitRng()
	react := row.ReactDeadline.Sub(row.BiteAt)
	row.BiteAt = now.Add(secondsDur(wait))
	row.ReactDeadline = row.BiteAt.Add(react)
	state.Nibbles = nil // 嚇跑後魚直接回來咬
	if row.State, err = mergeState(row.State, state); err != nil {
		return err
	}
	m, err := rawObject(row.State) // nibbles 是 omitempty：清空時要把舊的欄位拿掉
	if err != nil {
		return err
	}
	delete(m, "nibbles")
	if row.State, err = json.Marshal(m); err != nil {
		return err
	}
	if row.State, err = withLast(row.State, "🐟 拉太早了，魚被嚇跑！牠還會回來，這次等浮標沉下去再拉（再嚇跑一次魚就走了）"); err != nil {
		return err
	}
	if _, err := db.UpdateByID(ctx, t, "fishing_sessions", row.ID, db.C("bite_at", row.BiteAt),
		db.C("react_deadline", row.ReactDeadline)); err != nil { // saveSession 不寫這兩欄
		return err
	}
	return saveSession(ctx, t, row)
}
