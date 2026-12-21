package boat

// 🪜 新手逐步開放（2026-12-21 釣魚深化 v10，第 9 批，設計第 20 節）：依進度一個一個開放，每開放一個，
// 老漁夫 阿海就給一個教學委託（不算在每天 3 個委託裡，存在 QuestState.Tutorial）。
//
//	一開始（小溪）      浮標判讀；只有 🐟 群游、🪨 鑽洞會出招      教學：看準浮標沉下去，釣到 3 條魚（500 金）
//	累計釣到 20 條      其他 6 種個性、🥅 收尾                    教學：用抄網拉起 1 條魚（1,000 金）
//	漁船 Lv.1（海岸）   🎯 釣法、🌊 潮汐、📜 每天 3 個委託         教學：底釣釣到底層魚、漲潮時釣到魚（各 3,000 金）
//	漁船 Lv.3（外海）   ⛵ 出航                                    教學：完成第一次出航（🍾 漂流瓶）
//
// 已經釣過 20 條以上的老玩家依累計條數直接開放，教學委託照樣可以領。

import (
	"slices"

	"farmgm/internal/game/fishing"
)

// NoviceCatches 累計釣到幾條後開放其他個性與收尾。
const NoviceCatches = 20

// NoviceEnabled 新手逐步開放（測試預設關閉，見 svctest）。
var NoviceEnabled = true

// NoviceTempers 新手期會出招的個性（其他個性的魚照樣出現，只是當成群游、不出招）。
var NoviceTempers = []string{"school", "burrow"}

// Novice 累計釣到的條數還在新手期。
func Novice(catches int) bool { return NoviceEnabled && catches < NoviceCatches }

// NoviceTemper 新手期的拉扯個性。
func NoviceTemper(temper string, catches int) string {
	if Novice(catches) && !slices.Contains(NoviceTempers, temper) {
		return "school"
	}
	return temper
}

// 教學委託的類型。
const (
	TCatch  = "t_catch"  // 釣到 3 條魚
	TNet    = "t_net"    // 用抄網拉起 1 條魚
	TBottom = "t_bottom" // 用底釣釣到 1 條底層魚
	TTide   = "t_tide"   // 漲潮時在海岸釣到 1 條魚
	TTrip   = "t_trip"   // 完成第一次出航
)

// TutorialID 教學委託的編號從這裡開始（每天的委託編號不會到這麼大）。
const TutorialID = 1_000_000

type tutorial struct {
	kind       string
	need, gold int
	item       string
}

var tutorials = []tutorial{
	{TCatch, 3, 500, ""}, {TNet, 1, 1_000, ""}, {TBottom, 1, 3_000, ""}, {TTide, 1, 3_000, ""}, {TTrip, 1, 0, QuestBottle},
}

// IsTutorial 是不是教學委託。
func IsTutorial(kind string) bool {
	for _, t := range tutorials {
		if t.kind == kind {
			return true
		}
	}
	return false
}

func tutorialOpen(kind string, catches, level int) bool {
	switch kind {
	case TNet:
		return catches >= NoviceCatches
	case TBottom, TTide:
		return level >= LevelCoast
	case TTrip:
		return level >= LevelOffshore
	}
	return true
}

// EnsureTutorials 補上已經開放、還沒給過的教學委託；回傳有沒有新增。
func (s *QuestState) EnsureTutorials(catches, level int) bool {
	if !NoviceEnabled {
		return false
	}
	added := false
	for i, t := range tutorials {
		if !tutorialOpen(t.kind, catches, level) || slices.ContainsFunc(s.Tutorial, func(q Quest) bool { return q.Kind == t.kind }) {
			continue
		}
		s.Tutorial = append(s.Tutorial, Quest{ID: TutorialID + i, Kind: t.kind, Need: t.need, Gold: t.gold, Item: t.item})
		added = true
	}
	return added
}

// recordTutorials 釣到魚時更新教學委託。
func (s *QuestState) recordTutorials(c QuestCatch) []Quest {
	var out []Quest
	for i := range s.Tutorial {
		q := &s.Tutorial[i]
		if q.Claimed || q.Have >= q.Need {
			continue
		}
		hit := false
		switch q.Kind {
		case TCatch:
			hit = true
		case TNet:
			hit = c.Finish == fishing.FinishNet
		case TBottom:
			hit = fishing.MethodOrDefault(c.Method) == fishing.MethodBottom && c.Layer == "bottom"
		case TTide:
			hit = c.Spot == fishing.SpotCoast && c.Tide == fishing.TideRising
		}
		if hit {
			q.Have++
			out = append(out, *q)
		}
	}
	return out
}

// RecordTrip 出航一次（教學委託：完成第一次出航）；回傳有沒有進度。
func (s *QuestState) RecordTrip() bool {
	for i := range s.Tutorial {
		if q := &s.Tutorial[i]; q.Kind == TTrip && !q.Claimed && q.Have < q.Need {
			q.Have++
			return true
		}
	}
	return false
}
