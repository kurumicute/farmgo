package race

import "math"

// NPC 選手（2026-12-25 使用者要求：報名的人不夠時補滿，不再整期取消）。
//   - 每組至少補到 NPCFill 隻；沒有人報名時不辦（只有 NPC 沒有意義），那一期取消。
//   - 能力是全服練過的現役選手平均的 70～130%，所以把選手練得比平均好，贏的機會就比較高。
//   - 不付報名費、不拿獎金與訓練券、不會退休；可以下注，派彩和一般選手相同。
//   - 資料庫裡 farm_id 是 NULL 的選手就是 NPC。

// NPC 一隻固定的 NPC 選手。
type NPC struct {
	Name, Kind, Style string
}

// NPCOwner NPC 選手的主人欄位顯示的文字。
const NPCOwner = "NPC"

// AutoEntryRounds 開啟自動報名時，接下來自動報名幾期（之後要再開一次，離開遊戲的人不會一直被扣報名費）。
const AutoEntryRounds = 10

// NPCs 每一期隨機挑選（最多會用到 LaneLimit - 1 隻）。
var NPCs = []NPC{
	{"黑旋風", KindPony, StyleLeader}, {"小閃電", KindPony, StyleStalker}, {"栗子", KindPony, StyleCloser}, {"追風", KindPony, StyleLeader},
	{"麻糬", KindPig, StyleStalker}, {"阿肥", KindPig, StyleCloser}, {"衝衝", KindPig, StyleLeader},
	{"呱呱", KindDuck, StyleStalker}, {"水上飄", KindDuck, StyleLeader}, {"嘎嘎", KindDuck, StyleCloser},
}

// NPCNeed 有 n 隻玩家的選手報名時要補幾隻 NPC（0 = 不補）。
func (c *Config) NPCNeed(n int) int {
	if c.NPCFill <= 0 || n <= 0 {
		return 0
	}
	heats := (n + c.HeatMax - 1) / c.HeatMax
	return min(len(NPCs), max(0, heats*min(max(c.NPCFill, c.HeatMin), c.HeatMax)-n))
}

// NPCStats 一隻 NPC 的能力：每項是平均的 70～130%（至少 1）。rng 回傳 [0, 1)。
func NPCStats(avg [3]float64, rng func() float64) Stats {
	one := func(v float64) int { return max(1, int(math.Round(v*(0.7+0.6*rng())))) }
	return Stats{Speed: one(avg[0]), Stamina: one(avg[1]), Burst: one(avg[2])}
}
