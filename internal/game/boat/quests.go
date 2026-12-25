package boat

// 📜 漁會委託（2026-12-21 釣魚深化 v9，第 8 批）：老漁夫 阿海每天台灣時間 00:00 給 3 個委託，
// 依玩家已經解鎖的最遠釣點出題，題目跟魚的習性綁在一起；手動釣到魚時自動算進度，完成後按「領取」。
// 狀態存在 farm_tools（tool_code = fishing_quest）的 settings JSON，不用新增資料表。

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

const (
	QuestToolCode  = "fishing_quest"
	QuestsPerDay   = 3
	QuestGiantDays = 3 // 巨物委託 3 天內有效

	QFish    = "fish"    // 指定魚＋重量
	QMethod  = "method"  // 指定釣法
	QTide    = "tide"    // 指定潮汐（海岸）
	QTemper  = "temper"  // 指定個性
	QStars   = "stars"   // 品相 ⭐⭐⭐（海岸以上）
	QGiant   = "giant"   // 巨物
	QDeliver = "deliver" // 交魚（看價值，見 DeliverValue；收購價 ×DeliverPct%）
)

// QuestBottle 委託獎勵：🍾 漂流瓶（領取時直接打開，開出的道具見 OpenBottle）。
const QuestBottle = "bottle"

func questDay(t time.Time) string { return t.In(clock.TaipeiTZ).Format("2006-01-02") }

// QuestDay 委託用的日期（台灣時間）。
func QuestDay(t time.Time) string { return questDay(t) }

// QuestKinds 委託類型（出題權重見 questWeights）。
var QuestKinds = []string{QFish, QMethod, QTide, QTemper, QStars, QGiant, QDeliver}

var questWeights = map[string]int{QFish: 3, QMethod: 2, QTide: 2, QTemper: 2, QStars: 1, QGiant: 1, QDeliver: 2}

// QuestConfig 委託的獎勵與刷新費（管理網站「釣魚深化」卡片調整）。
type QuestConfig struct {
	GoldCreek  []int // 已解鎖到小溪：金幣（最少、最多）
	GoldCoast  []int // 海岸
	GoldSea    []int // 外海、深海
	ItemPct    []int // 另外給道具或材料的機率 %：小溪、海岸、外海以上
	RerollCost []int // 每天第 1、2、3… 次換委託的費用（超過的照最後一個）
	DeliverPct int   // 交魚的收購價 %
}

func questDefaults() featurecfg.Value {
	return featurecfg.Value{
		"quest_gold_creek": []int{300, 800}, "quest_gold_coast": []int{3_000, 6_000}, "quest_gold_sea": []int{6_000, 12_000},
		"quest_item_pct": []int{10, 20, 30}, "quest_reroll_cost": []int{0, 1_000, 2_000, 4_000, 8_000}, "quest_deliver_pct": 150,
	}
}

func parseQuests(merged featurecfg.Value) (QuestConfig, error) {
	var q QuestConfig
	var err error
	for _, f := range []struct {
		key, label string
		ptr        *[]int
	}{{"quest_gold_creek", "委託金幣：小溪（最少、最多）", &q.GoldCreek}, {"quest_gold_coast", "委託金幣：海岸（最少、最多）", &q.GoldCoast},
		{"quest_gold_sea", "委託金幣：外海以上（最少、最多）", &q.GoldSea}} {
		if *f.ptr, err = featurecfg.IntList(merged[f.key], f.label, 0, 1_000_000, 2, 2); err != nil {
			return q, err
		}
		if (*f.ptr)[0] > (*f.ptr)[1] {
			return q, gameerr.Validationf("%s的最少不能比最多大。", f.label)
		}
	}
	if q.ItemPct, err = featurecfg.IntList(merged["quest_item_pct"], "委託另外給道具的機率 %（小溪、海岸、外海以上）", 0, 100, 3, 3); err != nil {
		return q, err
	}
	if q.RerollCost, err = featurecfg.IntList(merged["quest_reroll_cost"], "換委託的費用（每天第 1、2、3… 次）", 0, 10_000_000, 1, 10); err != nil {
		return q, err
	}
	if q.DeliverPct, err = featurecfg.IntValue(merged["quest_deliver_pct"], "交魚收購價 %", 100, 500); err != nil {
		return q, err
	}
	return q, nil
}

func encodeQuests(q QuestConfig, out featurecfg.Value) {
	out["quest_gold_creek"], out["quest_gold_coast"], out["quest_gold_sea"] = q.GoldCreek, q.GoldCoast, q.GoldSea
	out["quest_item_pct"], out["quest_reroll_cost"], out["quest_deliver_pct"] = q.ItemPct, q.RerollCost, q.DeliverPct
}

// RerollCost 今天第 n+1 次換委託的費用。
func (q QuestConfig) RerollCostAt(n int) int {
	if len(q.RerollCost) == 0 {
		return 0
	}
	return q.RerollCost[min(n, len(q.RerollCost)-1)]
}

// Quest 一個委託。
type Quest struct {
	ID      int    `json:"id"`
	Kind    string `json:"kind"`
	Spot    int    `json:"spot"`
	Fish    string `json:"fish,omitempty"` // 指定的魚（fish_types.code）
	MinG    int    `json:"min_g,omitempty"`
	Method  string `json:"method,omitempty"`
	Tide    string `json:"tide,omitempty"`
	Temper  string `json:"temper,omitempty"`
	Need    int    `json:"need"`
	Have    int    `json:"have"`
	Gold    int    `json:"gold"`
	Item    string `json:"item,omitempty"`    // 另外給的道具或材料代碼
	Expires string `json:"expires,omitempty"` // 最後有效日（台灣日期）；空的 = 當天
	Claimed bool   `json:"claimed,omitempty"`
}

// DeliverValue 交魚委託要的價值：Need 條這種魚最便宜的價錢（minPrice）。2026-12-25 使用者要求從條數改成價值。
func (q Quest) DeliverValue(minPrice int) int { return q.Need * max(1, minPrice) }

// DeliverTake 從最便宜的開始交（prices 由小到大），要交幾條才達到 want、總共算多少價值；不夠時是全部。
// 每條至少算 minPrice，所以不管大小，交滿原本的條數一定夠。
func DeliverTake(prices []int, minPrice, want int) (n, value int) {
	for _, p := range prices {
		if value >= want {
			break
		}
		n, value = n+1, value+max(p, minPrice, 1)
	}
	return n, value
}

// Done 完成了（交魚委託要到領取時才交）。
func (q Quest) Done() bool { return q.Kind != QDeliver && q.Have >= q.Need }

// QuestState 玩家的委託。
type QuestState struct {
	Day     string  `json:"day"`
	Quests  []Quest `json:"quests"`
	Rerolls int     `json:"rerolls"`
	NextID  int     `json:"next_id"`
	// 教學委託（第 9 批新手逐步開放，stages.go）：不算在每天 3 個裡，領完就不再顯示
	Tutorial []Quest `json:"tutorial,omitempty"`
}

// ParseQuests 讀 settings JSON。
func ParseQuests(settings map[string]any) QuestState {
	var s QuestState
	if len(settings) > 0 {
		if data, err := json.Marshal(settings); err == nil {
			_ = json.Unmarshal(data, &s)
		}
	}
	return s
}

// Encode 寫回 settings JSON。
func (s QuestState) Encode() map[string]any {
	data, _ := json.Marshal(s)
	out := map[string]any{}
	_ = json.Unmarshal(data, &out)
	return out
}

// QuestFish 出題用的魚。
type QuestFish struct {
	Code          string
	Spot          int
	Rarity        string
	Temper, Layer string
	Tide          string // "" = 不受潮汐影響
	MinG, MaxG    int
	Limited       bool // 季節、時段、指定魚餌限定（不出題）
}

// QuestCatch 手動釣到的一條魚。
type QuestCatch struct {
	Fish    string
	Spot    int
	Temper  string
	WeightG int
	Method  string
	Tide    string // 釣到時海岸的潮汐（只有海岸）
	Stars   int
	Giant   bool
	Finish  string // 收尾方式（第 7 批）
	Layer   string // 水層
}

// Ensure 換日時重出委託：還有效、沒領的巨物委託留下，其他換新的，補到 3 個；換委託次數歸零。回傳有沒有變。
func (s *QuestState) Ensure(now time.Time, maxSpot int, fish []QuestFish, rng func() float64) bool {
	day := questDay(now)
	if s.Day == day && len(s.Quests) > 0 {
		return false
	}
	var keep []Quest
	for _, q := range s.Quests {
		if q.Kind == QGiant && !q.Claimed && q.Expires >= day {
			keep = append(keep, q)
		}
	}
	s.Day, s.Quests, s.Rerolls = day, keep, 0
	for len(s.Quests) < QuestsPerDay {
		q, ok := s.newQuest(now, maxSpot, fish, rng)
		if !ok {
			break
		}
		s.Quests = append(s.Quests, q)
	}
	return true
}

func (s *QuestState) kindsInUse() []string {
	var out []string
	for _, q := range s.Quests {
		out = append(out, q.Kind)
	}
	return out
}

// newQuest 出一個和現有委託不同類型的題目。
func (s *QuestState) newQuest(now time.Time, maxSpot int, fish []QuestFish, rng func() float64) (Quest, bool) {
	used := s.kindsInUse()
	for range 20 {
		kind := pickKind(used, maxSpot, rng)
		if kind == "" {
			return Quest{}, false
		}
		if q, ok := makeQuest(kind, now, maxSpot, fish, rng); ok {
			s.NextID++
			q.ID = s.NextID
			return q, true
		}
		used = append(used, kind) // 這個類型出不了題（例如沒有合適的魚），換別的
	}
	return Quest{}, false
}

func pickKind(used []string, maxSpot int, rng func() float64) string {
	total := 0
	ok := func(k string) bool {
		if slices.Contains(used, k) {
			return false
		}
		switch k {
		case QTide, QStars:
			return maxSpot >= fishing.SpotCoast
		}
		return true
	}
	for _, k := range QuestKinds {
		if ok(k) {
			total += questWeights[k]
		}
	}
	if total == 0 {
		return ""
	}
	r := rng() * float64(total)
	for _, k := range QuestKinds {
		if !ok(k) {
			continue
		}
		if r < float64(questWeights[k]) {
			return k
		}
		r -= float64(questWeights[k])
	}
	return ""
}

// questSpot 出題的釣點：一半出最遠的釣點，一半出其他已解鎖的釣點（出航次數有限，給一些近的題目）。
// 有漁船之後不再出小溪的題目（2026-12-24 使用者要求：有船還要一直回小溪釣魚很煩）。
func questSpot(maxSpot int, rng func() float64) int {
	if maxSpot <= fishing.SpotCoast || rng() < 0.5 {
		return maxSpot
	}
	return fishing.SpotCoast + int(rng()*float64(maxSpot-fishing.SpotCoast))
}

func pickFish(fish []QuestFish, keep func(QuestFish) bool, rng func() float64) (QuestFish, bool) {
	var pool []QuestFish
	for _, f := range fish {
		if !f.Limited && keep(f) {
			pool = append(pool, f)
		}
	}
	if len(pool) == 0 {
		return QuestFish{}, false
	}
	return pool[min(len(pool)-1, int(rng()*float64(len(pool))))], true
}

func needFor(rarity string) int {
	if rarity == "common" {
		return 2
	}
	return 1
}

func makeQuest(kind string, now time.Time, maxSpot int, fish []QuestFish, rng func() float64) (Quest, bool) {
	spot := questSpot(maxSpot, rng)
	q := Quest{Kind: kind, Spot: spot}
	easy := func(f QuestFish) bool { return f.Spot == spot && (f.Rarity == "common" || f.Rarity == "rare") }
	switch kind {
	case QFish:
		f, ok := pickFish(fish, easy, rng)
		if !ok {
			return q, false
		}
		// 重量門檻：最輕到最重的一半，取到 100 g
		q.Fish, q.Need, q.MinG = f.Code, needFor(f.Rarity), int(math.Round(float64(f.MinG+(f.MaxG-f.MinG)/2)/100))*100
	case QMethod:
		f, ok := pickFish(fish, func(f QuestFish) bool {
			return easy(f) && (f.Layer == "bottom" || (f.Layer == "top" && f.Spot != fishing.SpotAbyss))
		}, rng)
		if !ok {
			return q, false
		}
		q.Fish, q.Need, q.Method = f.Code, needFor(f.Rarity)+1, fishing.MethodFloat
		if f.Layer == "bottom" {
			q.Method = fishing.MethodBottom
		}
	case QTide:
		q.Spot = fishing.SpotCoast
		f, ok := pickFish(fish, func(f QuestFish) bool {
			return f.Spot == fishing.SpotCoast && f.Tide != "" && (f.Rarity == "common" || f.Rarity == "rare")
		}, rng)
		if !ok {
			return q, false
		}
		q.Fish, q.Tide, q.Need = f.Code, f.Tide, needFor(f.Rarity)
	case QTemper:
		f, ok := pickFish(fish, func(f QuestFish) bool { return f.Spot == spot && f.Rarity == "common" }, rng)
		if !ok {
			return q, false
		}
		q.Temper, q.Need = f.Temper, 3
	case QStars:
		q.Spot, q.Need = max(spot, fishing.SpotCoast), 5
	case QGiant:
		q.Need, q.Expires = 1, questDay(now.AddDate(0, 0, QuestGiantDays-1))
	case QDeliver:
		f, ok := pickFish(fish, func(f QuestFish) bool { return f.Spot == spot && f.Rarity == "common" }, rng)
		if !ok {
			return q, false
		}
		q.Fish, q.Need = f.Code, 3
	}
	q.Gold, q.Item = questReward(maxSpot, rng)
	return q, true
}

// questReward 依已解鎖的最遠釣點給獎勵（第 18 節表格）。
func questReward(maxSpot int, rng func() float64) (int, string) {
	c := Current().Quests
	band, idx := c.GoldCreek, 0
	switch {
	case IsSea(maxSpot):
		band, idx = c.GoldSea, 2
	case maxSpot == fishing.SpotCoast:
		band, idx = c.GoldCoast, 1
	}
	gold := band[0] + int(rng()*float64(band[1]-band[0]+1))
	gold = gold / 100 * 100
	if rng()*100 >= float64(c.ItemPct[idx]) {
		return gold, ""
	}
	half := rng() < 0.5
	switch {
	case idx == 0 || half:
		return gold, QuestBottle
	case idx == 1:
		return gold, exploration.FishPlank
	}
	parts := []string{exploration.FishHull, exploration.FishMotor}
	if maxSpot >= fishing.SpotAbyss {
		parts = append(parts, exploration.FishCore)
	}
	return gold, parts[min(len(parts)-1, int(rng()*float64(len(parts))))]
}

// Record 手動釣到一條魚：更新符合的委託進度，回傳有進展的委託。
func (s *QuestState) Record(c QuestCatch, now time.Time) []Quest {
	day := questDay(now)
	var out []Quest
	for i := range s.Quests {
		q := &s.Quests[i]
		if q.Claimed || q.Kind == QDeliver || q.Have >= q.Need || (q.Expires == "" && s.Day != day) || (q.Expires != "" && q.Expires < day) {
			continue
		}
		hit := false
		switch q.Kind {
		case QFish:
			hit = c.Fish == q.Fish && c.WeightG >= q.MinG
		case QMethod:
			hit = c.Fish == q.Fish && fishing.MethodOrDefault(c.Method) == q.Method
		case QTide:
			hit = c.Fish == q.Fish && c.Spot == fishing.SpotCoast && c.Tide == q.Tide
		case QTemper:
			hit = c.Temper == q.Temper
		case QStars:
			hit = c.Stars >= 3
		case QGiant:
			hit = c.Giant
		}
		if hit {
			q.Have++
			out = append(out, *q)
		}
	}
	return append(out, s.recordTutorials(c)...)
}

// Find 找委託（包含教學委託）。
func (s *QuestState) Find(id int) (*Quest, error) {
	for i := range s.Quests {
		if s.Quests[i].ID == id {
			return &s.Quests[i], nil
		}
	}
	for i := range s.Tutorial {
		if s.Tutorial[i].ID == id {
			return &s.Tutorial[i], nil
		}
	}
	return nil, gameerr.Validationf("找不到這個委託，請重新開啟委託頁。")
}

// Reroll 換掉一個沒領的委託（換成不同類型）；回傳費用。
func (s *QuestState) Reroll(id int, now time.Time, maxSpot int, fish []QuestFish, rng func() float64) (int, error) {
	q, err := s.Find(id)
	if err != nil {
		return 0, err
	}
	if q.Claimed {
		return 0, gameerr.Validationf("已經領過的委託不能換。")
	}
	if IsTutorial(q.Kind) {
		return 0, gameerr.Validationf("教學委託不能換。")
	}
	cost := Current().Quests.RerollCostAt(s.Rerolls)
	old := *q
	q.Kind = "" // 讓新題目避開其他委託的類型，也避開原本的類型
	used := append(s.kindsInUse(), old.Kind)
	for range 20 {
		kind := pickKind(used, maxSpot, rng)
		if kind == "" {
			break
		}
		if nq, ok := makeQuest(kind, now, maxSpot, fish, rng); ok {
			s.NextID++
			nq.ID = s.NextID
			*q = nq
			s.Rerolls++
			return cost, nil
		}
		used = append(used, kind)
	}
	*q = old
	return 0, gameerr.Validationf("現在沒有別的委託可以換。")
}

// MaxQuestSpot 玩家已經解鎖的最遠釣點。
func MaxQuestSpot(level int) int {
	for _, spot := range []int{fishing.SpotAbyss, fishing.SpotOffshore, fishing.SpotCoast} {
		if SpotUnlocked(level, spot) {
			return spot
		}
	}
	return fishing.SpotCreek
}

// QuestLeft 委託到期前的說明用：巨物委託最後一天。
func QuestExpiresText(q Quest) string {
	if q.Expires == "" {
		return ""
	}
	return fmt.Sprintf("%s 前有效", q.Expires[5:])
}
