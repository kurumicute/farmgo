package boat

// 魚的習性設定（2026-12-21 釣魚深化 v9，第 6 批）：個性招式機率、巨物、浮標試探被嚇跑。管理網站「釣魚深化」卡片調整。

import (
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

// HabitConfig 魚的習性設定。
type HabitConfig struct {
	MovePct        []int // 招式機率（%）：鑽洞、衝刺、跳躍、噴墨（fishing.MoveTempers 的順序）
	MoveMax        int   // 一場最多出招幾次
	GiantBP        int   // 巨物機率（萬分比）
	GiantBottomBP  int   // 底釣的巨物機率（第 7 批釣法）
	GiantWeightPct []int // 巨物重量：最大重量的 %（最少、最多）
	GiantPricePct  int   // 巨物售價：正常售價的 %
	GiantPulls     int
	GiantDodges    int
	ScareSeconds   []int                // 試探時拉竿被嚇跑：重新等幾秒（最少、最多）
	DragReactMs    int                  // 慢慢拖走的魚：反應時間多幾毫秒
	Method         fishing.MethodConfig // 釣法與潮汐（第 7 批）
}

func habitDefaults() featurecfg.Value {
	return featurecfg.Value{
		"habit_move_pct": []int{20, 20, 15, 20}, "habit_move_max": 2,
		"giant_bp": 100, "giant_bottom_bp": 150, "giant_weight_pct": []int{120, 150}, "giant_price_pct": 200,
		"giant_pulls": 3, "giant_dodges": 1, "scare_seconds": []int{3, 5}, "drag_react_ms": 2_000,
		// 釣法與潮汐（第 7 批）
		"method_layer_weight": 3, "method_predator_weight": 3, "lure_other_pct": 20, "bottom_wait_pct": 20,
		"lure_wait_pct": 30, "lure_pulls": 1, "tide_weight": 3, "tide_rare_bp": 300, "tide_epic_bp": 100, "tide_wait_pct": 15,
	}
}

func parseHabits(merged featurecfg.Value) (HabitConfig, error) {
	var h HabitConfig
	var err error
	if h.MovePct, err = featurecfg.IntList(merged["habit_move_pct"], "招式機率（鑽洞、衝刺、跳躍、噴墨，%）", 0, 100, 4, 4); err != nil {
		return h, err
	}
	if h.GiantWeightPct, err = featurecfg.IntList(merged["giant_weight_pct"], "巨物重量（最大重量的 %，最少與最多）", 100, 1_000, 2, 2); err != nil {
		return h, err
	}
	if h.ScareSeconds, err = featurecfg.IntList(merged["scare_seconds"], "被嚇跑重新等幾秒（最少與最多）", 1, 60, 2, 2); err != nil {
		return h, err
	}
	if h.GiantWeightPct[0] > h.GiantWeightPct[1] || h.ScareSeconds[0] > h.ScareSeconds[1] {
		return h, gameerr.Validationf("巨物重量、被嚇跑秒數的最少不能比最多大。")
	}
	for _, f := range []intField{
		{"habit_move_max", "一場最多出招幾次", 0, 10, &h.MoveMax},
		{"giant_bp", "巨物機率（萬分比）", 0, 10_000, &h.GiantBP},
		{"giant_bottom_bp", "底釣巨物機率（萬分比）", 0, 10_000, &h.GiantBottomBP},
		{"giant_price_pct", "巨物售價（正常售價的 %）", 100, 1_000, &h.GiantPricePct},
		{"giant_pulls", "巨物多拉幾下", 0, 20, &h.GiantPulls},
		{"giant_dodges", "巨物多竄幾次", 0, 10, &h.GiantDodges},
		{"drag_react_ms", "慢慢拖走的魚反應時間多幾毫秒", 0, 10_000, &h.DragReactMs},
		{"method_layer_weight", "浮釣上層魚、底釣底層魚的權重倍數", 1, 20, &h.Method.LayerWeight},
		{"method_predator_weight", "路亞掠食魚的權重倍數", 1, 20, &h.Method.PredatorWeight},
		{"lure_other_pct", "路亞非掠食魚的權重 %", 0, 100, &h.Method.LureOtherPct},
		{"bottom_wait_pct", "底釣上鉤等待 +%", 0, 200, &h.Method.BottomWaitPct},
		{"lure_wait_pct", "路亞上鉤等待 −%", 0, 80, &h.Method.LureWaitPct},
		{"lure_pulls", "路亞多拉幾下", 0, 10, &h.Method.LurePulls},
		{"tide_weight", "漲潮魚、退潮魚的權重倍數", 1, 20, &h.Method.TideWeight},
		{"tide_rare_bp", "漲潮稀有 +（萬分比）", 0, 5_000, &h.Method.RisingRareBP},
		{"tide_epic_bp", "漲潮史詩 +（萬分比）", 0, 5_000, &h.Method.RisingEpicBP},
		{"tide_wait_pct", "退潮上鉤等待 −%", 0, 80, &h.Method.FallingWaitPct},
	} {
		if *f.ptr, err = featurecfg.IntValue(merged[f.key], f.label, f.low, f.high); err != nil {
			return h, err
		}
	}
	return h, nil
}

func encodeHabits(h HabitConfig, out featurecfg.Value) {
	for k, v := range map[string]any{
		"habit_move_pct": h.MovePct, "habit_move_max": h.MoveMax, "giant_bp": h.GiantBP, "giant_bottom_bp": h.GiantBottomBP,
		"giant_weight_pct": h.GiantWeightPct, "giant_price_pct": h.GiantPricePct, "giant_pulls": h.GiantPulls,
		"giant_dodges": h.GiantDodges, "scare_seconds": h.ScareSeconds, "drag_react_ms": h.DragReactMs,
		"method_layer_weight": h.Method.LayerWeight, "method_predator_weight": h.Method.PredatorWeight,
		"lure_other_pct": h.Method.LureOtherPct, "bottom_wait_pct": h.Method.BottomWaitPct, "lure_wait_pct": h.Method.LureWaitPct,
		"lure_pulls": h.Method.LurePulls, "tide_weight": h.Method.TideWeight, "tide_rare_bp": h.Method.RisingRareBP,
		"tide_epic_bp": h.Method.RisingEpicBP, "tide_wait_pct": h.Method.FallingWaitPct,
	} {
		out[k] = v
	}
}

// Moves 拉扯用的招式設定。
func (h HabitConfig) Moves() fishing.MoveConfig {
	m := fishing.MoveConfig{Pct: map[string]int{}, Max: h.MoveMax}
	for i, t := range fishing.MoveTempers {
		if i < len(h.MovePct) {
			m.Pct[t] = h.MovePct[i]
		}
	}
	return m
}
