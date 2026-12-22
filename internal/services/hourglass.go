package services

// 加速沙漏（Go 版新增，2026-11-15；規則與數值在 game/hourglass）：消耗品，在地下菇房或農業學院的研究使用，
// 剩餘時間減少 CutPct%（預設減半）。剩餘時間太短（MinSeconds）時不能用，沙漏不扣。
// 2026-12-23（使用者要求）起不能用在農作物上：種子實驗室的研究槽（雜交、突變研究、育苗）都不能用。

import (
	"context"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/game/academy"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/hourglass"
	"farmgm/internal/game/mushroom"
	"farmgm/internal/game/rules"
	"farmgm/internal/repositories/inventory"
)

// HourglassTarget 可以使用沙漏的工作（Key：cellar、academy）。
type HourglassTarget struct {
	Key       string
	Label     string
	Remaining time.Duration
}

// HourglassTargets 正在計時、可以用沙漏的工作，與持有的沙漏數量。
func (s *GameService) HourglassTargets(ctx context.Context, playerID int64) ([]HourglassTarget, int, error) {
	type out struct {
		targets []HourglassTarget
		have    int
	}
	o, err := inTx(ctx, s, func(t *db.Tx) (out, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return out{}, err
		}
		have, err := inventory.GetQuantity(ctx, t, farm.ID, balance.ItemHourglass, "normal", "none")
		if err != nil {
			return out{}, err
		}
		targets, err := s.hourglassTargets(ctx, t, farm.ID, s.now(), false)
		return out{targets, have}, err
	})
	return o.targets, o.have, err
}

func (s *GameService) hourglassTargets(ctx context.Context, t *db.Tx, farmID int64, now time.Time, lock bool) ([]HourglassTarget, error) {
	var out []HourglassTarget
	// 農業學院的研究（2026-12-11）
	job, err := academyResearch(ctx, t, farmID, lock)
	if err != nil {
		return nil, err
	}
	if job != nil {
		if left := job.ReadyAt.Sub(now); hourglass.Usable(left) {
			out = append(out, HourglassTarget{Key: "academy", Label: txf(ctx, "🎓 學院研究 %s Lv.%d", txt(ctx, academy.Branches[job.Branch].Name), job.TargetLevel),
				Remaining: left})
		}
	}
	tool, err := cellarTool(ctx, t, farmID, lock)
	if err != nil {
		return nil, err
	}
	if tool != nil {
		beds, _ := mushroom.ParseBeds(tool.Settings, now)
		var longest time.Duration
		for _, b := range beds {
			if left := b.ReadyAt().Sub(now); hourglass.Usable(left) {
				longest = max(longest, left)
			}
		}
		if longest > 0 {
			out = append(out, HourglassTarget{Key: "cellar", Label: txt(ctx, "🍄 地下菇房（所有生長中的菇床）"), Remaining: longest})
		}
	}
	return out, nil
}

// UseHourglass 對一個工作使用 1 個加速沙漏：剩餘時間減少 CutPct%。
func (s *GameService) UseHourglass(ctx context.Context, playerID int64, key string) (ActionResult, error) {
	name := balance.Items[balance.ItemHourglass].Name
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		now := s.now()
		var line string
		switch {
		case strings.HasPrefix(key, "lab:"): // 舊面板還留著的選單
			return ActionResult{}, gameerr.Validationf("%s不能用在農作物上（種子實驗室的雜交、突變研究、育苗），只能用在地下菇房和農業學院。", name)
		case key == "cellar":
			tool, err := cellarTool(ctx, t, farm.ID, true)
			if err != nil {
				return ActionResult{}, err
			}
			if tool == nil {
				return ActionResult{}, gameerr.Validationf("還沒有地下菇房。")
			}
			beds, _ := mushroom.ParseBeds(tool.Settings, now)
			n, longest, longestAfter := 0, time.Duration(0), time.Duration(0)
			for i, b := range beds {
				left := b.ReadyAt().Sub(now)
				if !hourglass.Usable(left) {
					continue
				}
				after := hourglass.Cut(left)
				beds[i].StartedAt = b.StartedAt.Add(-(left - after)) // 完成時間 = 開始時間 + 生長時間：開始時間往前移
				n++
				if left > longest {
					longest, longestAfter = left, after
				}
			}
			if n == 0 {
				return ActionResult{}, gameerr.Validationf("菇床都已經長好或快長好了，不需要%s。", name)
			}
			if err := saveBeds(ctx, t, tool, beds); err != nil {
				return ActionResult{}, err
			}
			line = txf(ctx, "地下菇房 %d 個菇床：最久的剩餘 %s → %s", n,
				rules.FormatDuration(int(longest.Seconds())), rules.FormatDuration(int(longestAfter.Seconds())))
		case key == "academy":
			job, err := academyResearch(ctx, t, farm.ID, true)
			if err != nil {
				return ActionResult{}, err
			}
			if job == nil {
				return ActionResult{}, gameerr.Validationf("學院目前沒有研究。")
			}
			left := job.ReadyAt.Sub(now)
			if !hourglass.Usable(left) {
				return ActionResult{}, gameerr.Validationf("學院的研究已經完成或快完成了，不需要%s。", name)
			}
			after := hourglass.Cut(left)
			if _, err := t.Exec(ctx, "UPDATE academy_research SET ready_at = $2 WHERE farm_id = $1", farm.ID, now.Add(after)); err != nil {
				return ActionResult{}, err
			}
			line = txf(ctx, "學院研究 %s Lv.%d：剩餘 %s → %s", txt(ctx, academy.Branches[job.Branch].Name), job.TargetLevel,
				rules.FormatDuration(int(left.Seconds())), rules.FormatDuration(int(after.Seconds())))
		default:
			return ActionResult{}, gameerr.Validationf("沒有這個工作。")
		}
		ok, err := inventory.Remove(ctx, t, farm.ID, balance.ItemHourglass, 1, "normal", "none")
		if err != nil {
			return ActionResult{}, err
		}
		if !ok {
			return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "沒有%s，請先到商店購買。", name)
		}
		if err := s.record(ctx, t, farm, rules.EvUseItem, truncRunes("使用"+name+"："+line, 200),
			rec{ItemCode: balance.ItemHourglass, Quantity: 1}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "⏳ 使用%s，%s。", name, line), farm.Gold, 0, balance.ItemHourglass, 1), nil
	})
}
