package services

// 釣魚小遊戲：釣具商店、裝備、拋竿、咬鉤反應、拉扯博弈、魚簍、販售、分享、圖鑑與排行榜
// （對應 Python app/services/fishing_service.py）。
//
// 規則與數值在 game/fishing；這裡負責驗證與交易：
//   - 每個會改變資產或釣魚狀態的方法都先鎖定農場資料列，同一位玩家的操作依序執行。
//   - 拋竿時在同一筆交易扣魚餌並建立 Session（每座農場最多一筆進行中的 Session，部分唯一索引），不會重複扣餌。
//   - 拉扯操作帶入畫面上的回合數（turn），重複點擊或過期畫面送出的操作不會被執行兩次。
//   - 釣起時在同一筆交易把 Session 改為 landed 並新增魚（farm_fish.session_id 唯一），不會重複發魚。
//   - 販售以「鎖定 + sold_at IS NULL」標記，金幣經 record 寫入交易紀錄（fish_sell），不會重複發錢。
//   - 分享只寫分享紀錄，不轉移、不消耗魚；只能分享自己的魚。
//   - 時間到期在下一次讀取或操作時判定，不靠排程；Bot 啟動時另外清理殘留的 Session。
//   - 防腳本：定期或操作時間異常時，StartFishing 回傳人機確認題目（Phase = check）而不拋竿；答錯暫停釣魚。
//
// 與 Python 不同：Session 的 state 在資料庫是 JSON（Python dict），規則套件的 fishing.State 是固定欄位的 struct。
// 寫回時以 mergeState 把 struct 的欄位覆蓋到原始 JSON 上，Python 另外存的未知欄位不會遺失。

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/academy"
	"farmgm/internal/game/autofish"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/seasons"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/game/treasure"
	"farmgm/internal/game/weather"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/groups"
	"farmgm/internal/repositories/players"

	"farmgm/internal/repositories/farms"
	fishrepo "farmgm/internal/repositories/fishing"
)

// FishingService = ExplorationService + 釣魚。
type FishingService struct {
	*ExplorationService
	// FishingRng 釣魚的魚種、重量、脫鉤與魚的動作判定（回傳 [0, 1)）；測試可注入固定序列
	FishingRng func() float64
}

func NewFishingService(d *db.DB, opt Options) *FishingService {
	f := &FishingService{ExplorationService: NewExplorationService(d, opt), FishingRng: opt.FishingRng}
	if f.FishingRng == nil {
		f.FishingRng = rand.Float64
	}
	return f
}

func (f *FishingService) InGroupContext(groupID *int64) *FishingService {
	return &FishingService{f.ExplorationService.InGroupContext(groupID), f.FishingRng}
}

// pickFish 拋竿時挑魚（測試替換點，對應 Python 測試 monkeypatch fishing.pick_fish）。
// 第 7 批起多一個 weigh（釣法、潮汐的權重；nil = 平均抽，亂數用法和以前一樣）。
var pickFish = fishing.PickFishWeighted[models.FishType]

// 防腳本的題目與確認間隔：不可預測，也不影響 FishingRng 的序列
func guardSample(list []string, n int) []string {
	out := slices.Clone(list)
	rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out[:n]
}

func guardShuffle(list []string) {
	rand.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
}

func nextCheckAfter() int {
	lo, hi := fishing.GuardCheckEveryCasts[0], fishing.GuardCheckEveryCasts[1]
	return lo + rand.IntN(hi-lo+1)
}

// secondsDur Python timedelta(seconds=x)：四捨六入五成雙到微秒。
func secondsDur(x float64) time.Duration {
	return time.Duration(math.RoundToEven(x*1e6)) * time.Microsecond
}

// ---------- state JSON ----------

func rawObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	m := map[string]json.RawMessage{}
	if len(raw) == 0 || string(raw) == "null" {
		return m, nil
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// mergeState 把 s 的欄位覆蓋到原始 JSON 上（保留原始 JSON 的其他欄位）。
func mergeState(raw json.RawMessage, s fishing.State) (json.RawMessage, error) {
	m, err := rawObject(raw)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	for _, k := range stateKeys { // 歸零的欄位（omitempty）不會寫出來：要把舊值拿掉，不然招式、絕招次數會一直留著（2026-12-28 修正）
		delete(m, k)
	}
	for k, v := range fields {
		m[k] = v
	}
	return json.Marshal(m)
}

// withLast Python state["last"] = {"text": text}。
func withLast(raw json.RawMessage, text string) (json.RawMessage, error) {
	m, err := rawObject(raw)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(fishing.Last{Text: text})
	if err != nil {
		return nil, err
	}
	m["last"] = data
	return json.Marshal(m)
}

// markUnattended 標記這一竿是沒有人操作而逾時的（關掉視窗、Bot 重啟、網路太慢）：連竿不會因此中斷（2026-12-24，見 castStreak）。
func markUnattended(raw json.RawMessage) (json.RawMessage, error) {
	m, err := rawObject(raw)
	if err != nil {
		return nil, err
	}
	m["unattended"] = json.RawMessage("true")
	return json.Marshal(m)
}

func decodeState(raw json.RawMessage) (fishing.State, map[string]json.RawMessage, error) {
	var s fishing.State
	m, err := rawObject(raw)
	if err != nil {
		return s, nil, err
	}
	if len(m) > 0 {
		err = json.Unmarshal(raw, &s)
	}
	return s, m, err
}

type gearSnap struct {
	Code    string          `json:"code"`
	Name    string          `json:"name"`
	Effects fishing.Effects `json:"effects"`
}

func decodeGear(raw json.RawMessage) map[string]gearSnap {
	out := map[string]gearSnap{}
	_ = json.Unmarshal(raw, &out) // 格式不對時當作沒有釣具（只用於顯示與效果）
	return out
}

func decodeSettings(raw json.RawMessage) (fishing.Settings, error) {
	var s fishing.Settings
	err := json.Unmarshal(raw, &s)
	return s, err
}

// ---------- 回傳資料（Python 以 dict 回傳） ----------

type GearView struct {
	Code          string          `json:"code"`
	Kind          string          `json:"kind"`
	KindName      string          `json:"kind_name"`
	Name          string          `json:"name"`
	Emoji         string          `json:"emoji"`
	Description   string          `json:"description"`
	Price         int             `json:"price"`
	RequiredLevel int             `json:"required_level"`
	Stock         *int            `json:"stock"`
	Effects       fishing.Effects `json:"effects"`
	EffectsText   string          `json:"effects_text"`
	SortOrder     int             `json:"sort_order"`
	Active        bool            `json:"active"`
	Owned         bool            `json:"owned"`
	Quantity      int             `json:"quantity"`
	Equipped      bool            `json:"equipped"`
	Unlocked      bool            `json:"unlocked"`
}

// gearEffectsText 釣具效果；假餌寫牠的用法（2026-12-22：原本顯示「一般魚餌，沒有額外效果」，看不出是路亞用的）。
func gearEffectsText(g models.FishingGear) string {
	if g.Kind == "bait" && fishing.IsLure(g.Code) {
		return "🎣 路亞專用：不會用掉，斷線或魚逃走才掉 1 個"
	}
	return fishing.GearEffectsText(g.Kind, g.Effects)
}

// NewGearView owned 為 nil 表示沒有持有；level 為 nil 表示不判斷等級。
func NewGearView(g models.FishingGear, owned *models.FarmFishingGear, level *int) GearView {
	effects := fishing.Effects{}
	for k, v := range g.Effects {
		effects[k] = v
	}
	v := GearView{Code: g.Code, Kind: g.Kind, KindName: fishing.GearKindNames[g.Kind], Name: g.Name, Emoji: g.Emoji,
		Description: g.Description, Price: g.Price, RequiredLevel: g.RequiredLevel, Stock: g.Stock, Effects: effects,
		EffectsText: gearEffectsText(g), SortOrder: g.SortOrder, Active: g.Active,
		Unlocked: level == nil || *level >= g.RequiredLevel}
	if owned != nil {
		v.Owned = g.Kind != "bait" || owned.Quantity > 0
		v.Quantity, v.Equipped = owned.Quantity, owned.Equipped
	}
	return v
}

type FishTypeView struct {
	ID            int64    `json:"id"`
	Code          string   `json:"code"`
	Name          string   `json:"name"`
	Emoji         string   `json:"emoji"`
	Rarity        string   `json:"rarity"`
	RarityName    string   `json:"rarity_name"`
	RarityEmoji   string   `json:"rarity_emoji"`
	MinPrice      int      `json:"min_price"`
	MaxPrice      int      `json:"max_price"`
	MinWeightG    int      `json:"min_weight_g"`
	MaxWeightG    int      `json:"max_weight_g"`
	Difficulty    int      `json:"difficulty"`
	Description   string   `json:"description"`
	SortOrder     int      `json:"sort_order"`
	Active        bool     `json:"active"`
	RequiredBaits []string `json:"required_baits"`
	Seasons       []string `json:"seasons"`
	HourStart     *int     `json:"hour_start"`
	HourEnd       *int     `json:"hour_end"`
	LimitText     string   `json:"limit_text"`
	// 釣點與習性（2026-12-21）
	Spot     int    `json:"spot"`
	SpotName string `json:"spot_name"`
	Temper   string `json:"temper"`
	Layer    string `json:"layer"`
	Predator bool   `json:"predator"`
	Bite     string `json:"bite"`
	Tide     string `json:"tide"` // "" = 不挑潮汐
}

func NewFishTypeView(f models.FishType) FishTypeView {
	return FishTypeView{f.ID, f.Code, f.Name, f.Emoji, f.Rarity, fishing.RarityNames[f.Rarity], fishing.RarityEmoji[f.Rarity],
		f.MinPrice, f.MaxPrice, f.MinWeightG, f.MaxWeightG, f.Difficulty, f.Description, f.SortOrder, f.Active,
		append([]string{}, f.RequiredBaits...), append([]string{}, f.Seasons...), f.HourStart, f.HourEnd,
		seasons.Describe(f.Seasons, f.HourStart, f.HourEnd), f.Spot, fishing.SpotLabel(f.Spot), f.Temper, f.Layer, f.Predator, f.Bite,
		deref(f.Tide)}
}

type FishView struct {
	ID          int64
	Code        string
	Name        string
	Emoji       string
	Rarity      string
	RarityName  string
	RarityEmoji string
	WeightG     int
	WeightText  string
	Price       int
	CaughtAt    time.Time
	SoldAt      *time.Time
	DonatedAt   *time.Time
	Giant       bool // 🐋 巨物：重量超過這種魚的最大重量（第 6 批）
}

func NewFishView(fish models.FarmFish, t models.FishType) FishView {
	return FishView{fish.ID, fish.FishCode, t.Name, t.Emoji, fish.Rarity, fishing.RarityNames[fish.Rarity],
		fishing.RarityEmoji[fish.Rarity], fish.WeightG, fishing.WeightText(fish.WeightG), fish.Price, fish.CaughtAt,
		fish.SoldAt, fish.DonatedAt, t.MaxWeightG > 0 && fish.WeightG > t.MaxWeightG}
}

// RecordFlags 這隻魚是不是同種魚／全部魚中最重的。
type RecordFlags struct {
	Species bool
	Overall bool
}

type GuardOption struct {
	Code  string
	Emoji string
}

// FishingView 釣魚畫面：一般是 Session 的狀態；人機確認時 Phase = check（Target／Options／ExpiresAt／Note），
// 答錯時 Phase = check_failed（Minutes／LockedUntil）。
type FishingView struct {
	ID              int64
	Status          string
	StatusName      string
	Phase           string // waiting／bite／tease／fighting／ended／aim／check／check_failed
	Turn            int
	StartedAt       time.Time
	BiteAt          time.Time
	ReactDeadline   time.Time
	ActionDeadline  *time.Time
	EndedAt         *time.Time
	Rarity          string
	RarityName      string
	RarityEmoji     string
	Rod, Line, Bait *string
	Stamina         float64
	MaxStamina      float64
	Distance        float64
	EscapeDistance  int
	Tension         float64
	MaxTension      float64
	Intent          string // "" = None
	IntentText      string
	LastText        *string
	Fish            *FishView
	Record          *RecordFlags
	Dodge           string // "" = None
	DodgeText       string
	ReelStreak      float64
	NextReelTension int
	LandStamina     int
	// 結算畫面（Phase "ended"）才有：目前裝備的魚餌還剩多少（nil = 沒有裝備魚餌）、魚簍數量與容量
	Ended          bool
	BaitLeft       *BaitLeft
	Basket         int
	BasketCapacity int
	Need           int            // 要成功拉幾下（舊 Session 為 0）
	Progress       int            // 已成功拉幾下
	PullsLeft      int            // 還要拉幾下
	Stale          bool           // 畫面已經更新過（重複點擊），這次操作沒有執行
	AskGiveUp      bool           // 按了「收竿放棄」，還要再按一次確認（2026-12-24）
	Fragment       string         // 這次釣到魚時撿到的藏寶圖碎片（"" = 沒有，2026-11-20）
	CupNote        string         // 這次釣到的魚算進週末釣魚大賽的成績行（"" = 不算，2026-12-04）
	Academy        string         // 學院特效的說明：拋竿時（惜餌、大漁汛）或釣到時（雙魚上鉤）（2026-12-11）
	Spot           int            // 這一竿的釣點（fishing.Spot*，2026-12-21）
	Boat           string         // 釣到時的連竿、品相與撿到的造船材料（"" = 小溪或沒有，2026-12-21）
	Event          string         // 釣到時發生的隨機事件（"" = 沒有；2026-12-30 從 Boat 分出來，畫面上比較醒目）
	Tourist        int            // 🛥️ 觀光客的出價（隨機事件；0 = 沒有）
	Encounter      *EncounterView // 🎲 結算畫面：等玩家選的遭遇（2026-12-28；nil = 沒有）
	EncounterText  string         // 🎲 剛選完的結果
	Dare           int            // 🧓 這一竿釣出 ⭐⭐⭐ 的獎金（0 = 沒有挑戰，或已經釣到）
	Trip           string         // 剛出航的說明（出航費、暴風）；只有出發那一竿有（2026-12-21）
	Items          string         // 這一竿用到的船上道具（第 3 批；"" = 沒有）
	// 魚的習性（第 6 批）：等上鉤時浮標試探了幾次、下一次畫面變化的時間；咬住時的畫面；拉扯的招式提示；巨物
	Method        string   // 這一竿的釣法（第 7 批）
	FinishOptions []string // 最後 1 下可以怎麼收尾（抄網／魚鉤叉、直接拉起；不能收尾時是空的）
	Nibbles       int
	NibbleText    string
	NextChange    *time.Time
	BiteText      string
	MoveText      string
	Move          string
	Inked         bool
	Giant         bool
	Scares        int
	Crew          *CrewView       // 組隊出航中的隊伍資訊（2026-12-22；nil = 單人）
	Quests        []FishQuestView // 結算畫面：還沒領的漁會委託（2026-12-24）
	// 🌠 傳說海域、深海選釣法（2026-12-28，legend.go）
	Aim        *AimView       // 拋竿前的提示與釣法按鈕（Phase aim、ended；小溪沒有）
	Effects    BoatItemsState // 結算畫面：開著的道具效果（2026-12-30）
	Usable     []BoatItemView // 結算畫面：現在可以直接用的船上道具
	Matched    bool           // 算熟練度（跟對魚群動向、傳說海域）
	SkillsLeft int            // ✨ 絕招還能用幾次、現在能不能用
	SkillReady bool
	Shift      string // 🌀 換層：魚游到哪裡（"" = 沒有換層）；要按提竿、沉竿、抽竿

	// 人機確認
	Note        string
	ExpiresAt   *time.Time
	Target      string
	Options     []GuardOption
	Minutes     int
	LockedUntil *time.Time
}

// PolicyState 畫面上的拉扯狀態（Python {k: view[k] for k in POLICY_KEYS}），供策略函式使用。
func (v FishingView) PolicyState() fishing.State {
	s := fishing.State{Intent: v.Intent, Tension: v.Tension, Distance: v.Distance, Stamina: v.Stamina,
		MaxStamina: v.MaxStamina, MaxTension: v.MaxTension, ReelStreak: v.ReelStreak, Turn: v.Turn, Move: v.Move, Inked: v.Inked}
	if v.Dodge != "" {
		d := v.Dodge
		s.Dodge = &d
	}
	return s
}

type FishingOverview struct {
	PlayerName      string
	Level           int
	Gold            int
	Rod, Line, Bait *GearView
	BaitQuantity    int
	Basket          int
	BasketCapacity  int
	BasketLevel     int
	AutoFish        AutoFishStatus // 自動釣魚機（Go 版新增）：這次打開時補算的結果
	LuckEvent       string         // 提高釣魚稀有度的限時活動名稱（沒有時為空；2026-12-25）
	Active          bool
	Stats           fishrepo.SessionStats
	SettingsVersion int
	BaseSuccessPct  int
	Chances         map[string]float64
	Cup             *CupStatus // 週末釣魚大賽（2026-12-04）；關閉時 nil
	// 漁船與釣點（2026-12-21 釣魚深化）
	BoatLevel int
	BoatLabel string
	Spot      int
	SpotLabel string
	Streak    int // 目前的連竿
	StreakPct int
	// 釣法與潮汐（第 7 批）
	Method        string     // 選的釣法（fishing.Method*）
	MethodLabel   string     // 例如「🎈 浮釣」
	Tide          string     // 海岸的潮汐（只有在海岸時才有）
	TideEnds      *time.Time // 這次潮汐結束的時間
	CoastUnlocked bool       // 已經有漁船，可以切換到海岸
	BoatFarmLevel int        // 買漁船（Lv.1）要的農場等級
	// 出航（第 2 批）
	OnTrip      bool           // 出航中（Spot 是外海或深海）
	TripEndsAt  time.Time      // 出航結束的時間（OnTrip 時才有）
	TripStorm   bool           // 這次出航是暴風天
	NextTripAt  *time.Time     // 冷卻中：下次可以出航的時間
	TripsLeft   int            // 今天還能出航幾次
	TripsPerDay int            // 每天最多幾次
	BasketWarn  int            // 魚簍空位少於這個數字時，出航前先提醒
	StormToday  bool           // 今天是暴風天（出航傳說魚機率提高）
	Trips       []TripOption   // 漁船解鎖的出航釣點（沒有專業漁船時是空的）
	Items       BoatItemsState // 開著的船上道具（第 3 批）
	Usable      []BoatItemView // 現在可以直接用的船上道具（2026-12-30；在小溪時是空的）
	ServiceFee  int            // 🔧 要保養才能出航時的保養費（第 9 批；0 = 不用保養）
	ServiceLeft int            // 再出航幾次要保養（0 = 不用保養）
	// 組隊出航（2026-12-22）
	SailOpen   bool      // 顯示「⛵ 出航」：有專業漁船，或農場等級可以上別人的船，或有出航券
	TicketOnly bool      // 只因為有出航券才顯示（農場等級還不能組隊）
	Crew       *CrewView // 組隊出航中（或等隊友回航結算）的隊伍資訊
	Waiting    bool      // 在船上等出發
	NotReady   bool      // 在船上等出發，但還沒按「準備好了」（船員）
	Missed     string    // 🏝️ 沒上船的說明（留在岸上、隊伍解散；沒有時是 ""）
	ResultNew  bool      // 有還沒看過的組隊結算
	// 📜 漁會委託（第 8 批）
	QuestsDone      int // 今天已領取
	QuestsClaimable int // 完成了還沒領
	QuestsTotal     int
	Quests          []FishQuestView // 還沒領的委託（含教學委託），直接列在釣魚中心（2026-12-24）
	GiveUpConfirm   bool            // 「收竿放棄」要按兩次確認（玩家自己開關，fishing_prefs.go）
	Aim             *AimView        // 海岸以上：拋竿前的提示與釣法按鈕（2026-12-28；2026-12-30 起海岸、外海也有）
}

type FishingShop struct {
	Gold  int
	Level int
	Items []GearView // Price 是岸上的原價；出航中要付的用 Sea.Cost 算
	Sea   SeaShop    // 出航中：🧭 航海船商（2026-12-26）
}

type BasketFish struct {
	FishView
	Record bool // 同種魚中最重
}

type FishBasket struct {
	Fish       []BasketFish
	Capacity   int
	Gold       int
	TotalValue int
	// 魚簍升級（Go 版新增）：下一級的容量與價格（已滿級時 NextCapacity 為 0）
	NextCapacity, NextPrice int
	AutoFish                AutoFishStatus
}

// SharedFish 分享的魚（展示用）。
type SharedFish struct {
	FishView
	PlayerName string
	Record     RecordFlags
}

type FishCodexEntry struct {
	FishTypeView
	Caught     bool
	Count      int
	BestWeight *int // Python max_weight_g（捕獲的最大重量；沒捕獲過時 nil）
	BaitNames  []string
}

type FishCodex struct {
	Entries    []FishCodexEntry
	Discovered int
	Total      int
}

// ---------- 內部工具 ----------

func (f *FishingService) contextGroup(ctx context.Context, t *db.Tx, farm *models.Farm) (*int64, error) {
	c := f.contextGroupID
	if c == nil {
		return nil, nil
	}
	member, err := groups.IsMember(ctx, t, *c, farm.PlayerID)
	if err != nil || !member {
		return nil, err
	}
	return c, nil
}

func finish(row *models.FishingSession, status string, at time.Time) {
	row.Status = status
	row.EndedAt = &at
	row.ActionDeadline = nil
}

func saveSession(ctx context.Context, t *db.Tx, row *models.FishingSession) error {
	_, err := db.UpdateByID(ctx, t, "fishing_sessions", row.ID, db.C("status", row.Status), db.C("state", string(row.State)),
		db.C("turns", row.Turns), db.C("action_deadline", row.ActionDeadline), db.C("ended_at", row.EndedAt))
	return err
}

func grace() time.Duration { return secondsDur(fishing.ReactionGraceSeconds) }

// expire 依時間判定進行中的 Session 是否已失敗（沒有及時拉竿、操作逾時、超過最長時間），有變更時寫回。
// 回傳仍進行中的 Session（已結束時 nil）。
func expire(ctx context.Context, t *db.Tx, row *models.FishingSession, now time.Time) (*models.FishingSession, error) {
	if row == nil || !slices.Contains(fishing.ActiveStatuses, row.Status) {
		return row, nil
	}
	var err error
	changed := true
	switch {
	case now.After(row.StartedAt.Add(fishing.SessionMaxSeconds * time.Second)):
		if row.State, err = markUnattended(row.State); err != nil {
			return nil, err
		}
		finish(row, "abandoned", now)
	case row.Status == "casting" && now.After(row.ReactDeadline.Add(grace())):
		if row.State, err = withLast(row.State, "🐟 你沒有及時拉竿，魚把餌吃掉跑了…"); err != nil {
			return nil, err
		}
		if row.State, err = markUnattended(row.State); err != nil {
			return nil, err
		}
		finish(row, "missed", row.ReactDeadline)
	default:
		changed = false
	}
	if changed {
		if err := saveSession(ctx, t, row); err != nil {
			return nil, err
		}
	}
	if slices.Contains(fishing.ActiveStatuses, row.Status) {
		return row, nil
	}
	return nil, nil
}

func needsExpire(row *models.FishingSession, now time.Time) bool {
	if now.After(row.StartedAt.Add(fishing.SessionMaxSeconds * time.Second)) {
		return true
	}
	// 拉扯中不再因為太久沒操作而失敗（2026-11-17）：互動失敗後重新開啟面板還能接著拉
	return row.Status == "casting" && now.After(row.ReactDeadline.Add(grace()))
}

func (f *FishingService) sessionView(ctx context.Context, t *db.Tx, row *models.FishingSession, now time.Time) (FishingView, error) {
	state, keys, err := decodeState(row.State)
	if err != nil {
		return FishingView{}, err
	}
	phase := "ended"
	switch row.Status {
	case "casting":
		phase = "waiting"
		if !now.Before(row.BiteAt) {
			phase = "bite"
		}
	case "fighting":
		phase = "fighting"
	}
	gear := decodeGear(row.Gear)
	name := func(kind string) *string {
		if g, ok := gear[kind]; ok && g.Name != "" {
			n := g.Name
			return &n
		}
		return nil
	}
	statusName, ok := fishing.StatusNames[row.Status]
	if !ok {
		statusName = row.Status
	}
	v := FishingView{ID: row.ID, Status: row.Status, StatusName: statusName, Phase: phase, Turn: state.Turn,
		StartedAt: row.StartedAt, BiteAt: row.BiteAt, ReactDeadline: row.ReactDeadline, ActionDeadline: row.ActionDeadline,
		EndedAt: row.EndedAt, Rarity: row.Rarity, RarityName: fishing.RarityNames[row.Rarity],
		RarityEmoji: fishing.RarityEmoji[row.Rarity], Rod: name("rod"), Line: name("line"), Bait: name("bait"),
		Stamina: state.Stamina, MaxStamina: state.MaxStamina, Distance: state.Distance, EscapeDistance: fishing.EscapeDistance,
		Tension: state.Tension, MaxTension: fishing.BaseMaxTension, Intent: state.Intent,
		IntentText: fishing.IntentText[state.Intent], Dodge: state.DodgeDir(), DodgeText: fishing.DodgeText[state.DodgeDir()],
		ReelStreak: state.ReelStreak, Need: state.Need, Progress: state.Progress, PullsLeft: fishing.PullsLeft(state),
		Spot: readBoatInfo(row.State).Spot, Move: state.Move, MoveText: state.MoveHint(), Inked: state.Inked,
		Giant: state.Giant, Scares: state.Scares, Method: state.Method}
	if row.Status != "landed" { // 釣到時的輸贏寫在結算說明
		v.Dare = readBoatInfo(row.State).Dare
	}
	if row.Status == "fighting" && fishing.CanFinish(state) && !state.Novice { // 新手期還不能收尾（第 9 批）
		v.FinishOptions = fishing.FinishOptions(row.WeightG)
	}
	habitView(&v, state, row, now)
	legendView(&v, state, row)
	if party := readBoatInfo(row.State).Party; party != 0 { // 組隊出航：隊員、魚艙、這趟的好魚
		if v.Crew, err = crewView(ctx, t, party, row.FarmID, now); err != nil {
			return FishingView{}, err
		}
	}
	if _, ok := keys["max_tension"]; ok {
		v.MaxTension = state.MaxTension
		v.NextReelTension = numfmt.Round(fishing.ReelTension(state))
	}
	if _, ok := keys["max_stamina"]; ok {
		v.LandStamina = fishing.LandStamina(state)
	}
	if state.Last != nil {
		text := state.Last.Text
		v.LastText = &text
	}
	if row.Status == "landed" {
		sf, err := fishrepo.SessionFish(ctx, t, row.ID)
		if err != nil || sf == nil {
			return v, err
		}
		got, err := fishrepo.GetFarmFish(ctx, t, row.FarmID, sf.ID)
		if err != nil || got == nil {
			return v, err
		}
		fv := NewFishView(got.Fish, got.Type)
		v.Fish = &fv
		flags, err := recordFlags(ctx, t, row.FarmID, got.Fish)
		if err != nil {
			return v, err
		}
		v.Record = &flags
	}
	if phase == "ended" { // 結算畫面：目前裝備的魚餌還剩多少、魚簍還有多少空間
		v.Ended = true
		if v.Encounter, err = pendingEncounter(ctx, t, row); err != nil {
			return v, err
		}
		equipped, err := fishrepo.EquippedGear(ctx, t, row.FarmID)
		if err != nil {
			return v, err
		}
		if e, ok := equipped["bait"]; ok {
			v.BaitLeft = &BaitLeft{Name: e.Gear.Name, Quantity: e.Owned.Quantity}
		}
		if v.Basket, err = fishrepo.BasketCount(ctx, t, row.FarmID); err != nil {
			return v, err
		}
		_, raw, err := fishrepo.CurrentSettings(ctx, t)
		if err != nil {
			return v, err
		}
		settings, err := decodeSettings(raw)
		if err != nil {
			return v, err
		}
		v.BasketCapacity = settings.BasketCapacity
		if farm, err := farms.GetByID(ctx, t, row.FarmID, false); err != nil {
			return v, err
		} else if farm != nil {
			v.BasketCapacity = basketCapacity(farm, settings.BasketCapacity)
			if _, _, _, v.Quests, err = f.questSummary(ctx, t, farm, now); err != nil {
				return v, err
			}
			next, err := f.nextCast(ctx, t, farm, now)
			if err != nil {
				return v, err
			}
			v.Aim, v.Effects, v.Usable = next.Aim, next.Effects, next.Usable
		}
	}
	return v, nil
}

// BaitLeft 結算畫面上目前裝備的魚餌（Python view["bait_left"]）。
type BaitLeft struct {
	Name     string `json:"name"`
	Quantity int    `json:"quantity"`
}

func recordFlags(ctx context.Context, t *db.Tx, farmID int64, fish models.FarmFish) (RecordFlags, error) {
	best, err := fishrepo.BestWeights(ctx, t, farmID)
	if err != nil {
		return RecordFlags{}, err
	}
	top := 0
	for _, w := range best {
		top = max(top, w)
	}
	w, ok := best[fish.FishCode]
	return RecordFlags{Species: ok && w == fish.WeightG, Overall: top == fish.WeightG}, nil
}

func (f *FishingService) settings(ctx context.Context, t *db.Tx) (int, json.RawMessage, fishing.Settings, error) {
	version, raw, err := fishrepo.CurrentSettings(ctx, t)
	if err != nil {
		return 0, nil, fishing.Settings{}, err
	}
	s, err := decodeSettings(raw)
	return version, raw, s, err
}

// ---------- 釣魚中心 ----------

func (f *FishingService) FishingOverview(ctx context.Context, playerID int64) (FishingOverview, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (FishingOverview, error) {
		farm, auto, err := f.autoFishFarm(ctx, t, playerID)
		if err != nil {
			return FishingOverview{}, err
		}
		player, err := players.Get(ctx, t, farm.PlayerID, false)
		if err != nil {
			return FishingOverview{}, err
		}
		version, _, settings, err := f.settings(ctx, t)
		if err != nil {
			return FishingOverview{}, err
		}
		equipped, err := fishrepo.EquippedGear(ctx, t, farm.ID)
		if err != nil {
			return FishingOverview{}, err
		}
		active, err := fishrepo.ActiveSession(ctx, t, farm.ID, false)
		if err != nil {
			return FishingOverview{}, err
		}
		expired := false
		if active != nil {
			expired = active.Status == "casting" && now.After(active.ReactDeadline)
		}
		ov := FishingOverview{PlayerName: player.DisplayName, Level: farm.Level, Gold: farm.Gold,
			BasketCapacity: basketCapacity(farm, settings.BasketCapacity), BasketLevel: farm.FishBasketLevel,
			AutoFish: auto, Active: active != nil && !expired, SettingsVersion: version,
			BaseSuccessPct: settings.BaseSuccessPct}
		view := func(kind string) *GearView {
			e, ok := equipped[kind]
			if !ok {
				return nil
			}
			v := NewGearView(e.Gear, &e.Owned, nil)
			return &v
		}
		ov.Rod, ov.Line, ov.Bait = view("rod"), view("line"), view("bait")
		baitEffects := fishing.Effects{}
		if b, ok := equipped["bait"]; ok {
			ov.BaitQuantity, baitEffects = b.Owned.Quantity, b.Gear.Effects
		}
		luck, err := f.eventEffect(ctx, t, "fish_luck_bp", now)
		if err != nil {
			return FishingOverview{}, err
		}
		if len(luck.Applied) > 0 {
			ov.LuckEvent = luck.Applied[0].Name
		}
		boatTool, err := settingsTool(ctx, t, farm.ID, boat.ToolCode, false)
		if err != nil {
			return FishingOverview{}, err
		}
		bst := boat.Parse(toolSettings(boatTool))
		spot := bst.SpotAt(now)
		if b, ok := equipped["bait"]; ok {
			if baitEffects, err = baitAtSpot(ctx, t, b.Gear, spot); err != nil {
				return FishingOverview{}, err
			}
		}
		effects, err := f.fishEffects(ctx, t, farm.ID, now, baitEffects) // 天氣＋小鳥（2026-11-18）
		if err != nil {
			return FishingOverview{}, err
		}
		ov.BoatLevel, ov.BoatLabel, ov.Spot, ov.SpotLabel = bst.Level, boat.Label(bst.Level), spot, fishing.SpotLabel(spot)
		ov.CoastUnlocked, ov.BoatFarmLevel = bst.Level >= boat.LevelCoast, boat.FarmLevel(1)
		if ov.Streak, err = castStreak(ctx, t, farm.ID, bst, spot, now); err != nil {
			return FishingOverview{}, err
		}
		ov.StreakPct = boat.StreakBonusPct(ov.Streak)
		if err := f.ensureQuests(ctx, t, playerID, bst.Level, now); err != nil {
			return FishingOverview{}, err
		}
		if ov.QuestsDone, ov.QuestsClaimable, ov.QuestsTotal, ov.Quests, err = f.questSummary(ctx, t, farm, now); err != nil {
			return FishingOverview{}, err
		}
		if !dailyQuestsOpen(bst.Level) { // 每天的委託要有漁船（第 9 批），之前只有教學委託
			ov.QuestsDone, ov.QuestsTotal = 0, 0
		}
		prefs, err := settingsTool(ctx, t, farm.ID, fishPrefsTool, false)
		if err != nil {
			return FishingOverview{}, err
		}
		ov.GiveUpConfirm = giveUpConfirm(prefs)
		ov.Method = fishing.MethodOrDefault(bst.Method)
		ov.MethodLabel = fishing.MethodLabel(ov.Method, spot)
		if spot == fishing.SpotCoast {
			tide, ends := fishing.TideAt(now)
			ov.Tide, ov.TideEnds = tide, &ends
		}
		// 出航（第 2 批）
		ov.OnTrip, ov.TripStorm, ov.TripsLeft = bst.OnTrip(now), bst.TripStorm, bst.TripsLeft(now)
		ov.TripsPerDay, ov.BasketWarn = boat.Current().TripsPerDay, boat.Current().BasketWarn
		ov.StormToday = weather.Today(now).Code == weather.Storm
		if ov.OnTrip {
			ov.TripEndsAt = bst.TripEnd()
		}
		if end := bst.CooldownEnd(); !end.IsZero() && now.Before(end) {
			ov.NextTripAt = &end
		}
		baitCode := ""
		if b, ok := equipped["bait"]; ok && b.Owned.Quantity > 0 {
			baitCode = b.Gear.Code
		}
		ov.Trips = tripOptions(bst, baitCode, farm.Gold, now)
		ov.SailOpen = len(ov.Trips) > 0 || farm.Level >= boat.CrewFarmLevel(fishing.SpotOffshore)
		for _, spot := range []int{fishing.SpotOffshore, fishing.SpotAbyss, fishing.SpotLegend} { // 有出航券也顯示（等級不夠時出航頁會寫出原因；2026-12-22 使用者要求）
			if ov.SailOpen {
				break
			}
			n, err := ticketCount(ctx, t, farm.ID, spot)
			if err != nil {
				return FishingOverview{}, err
			}
			ov.SailOpen, ov.TicketOnly = n > 0, n > 0
		}
		if ov.SailOpen { // 組隊出航（2026-12-22）
			if ov.OnTrip {
				ov.BoatLabel = boat.Label(bst.ShipLevelNow(now)) // 搭別人的船時顯示那艘船
			}
			p, err := myParty(ctx, t, farm.ID, now)
			if err != nil {
				return FishingOverview{}, err
			}
			if !ov.OnTrip && (p == nil || p.Status == partyRecruiting) {
				seat, err := partySeat(ctx, t, farm.ID, now)
				if err != nil {
					return FishingOverview{}, err
				}
				ov.Missed = missedNote(ctx, seat)
				ov.NotReady = seat != nil && seat.State == SeatWaiting && !seat.Ready && !seat.IsCaptain
			}
			switch {
			case p == nil:
				if _, ov.ResultNew, err = lastResult(ctx, t, farm.ID, now); err != nil {
					return FishingOverview{}, err
				}
			case p.Status == partySailing:
				if ov.Crew, err = crewView(ctx, t, p.ID, farm.ID, now); err != nil {
					return FishingOverview{}, err
				}
			default:
				ov.Waiting = true
			}
		}
		if bst.Level >= boat.LevelOffshore { // 🔧 保養（第 9 批）
			if bst.NeedsService() {
				ov.ServiceFee = bst.ServiceFee()
			}
			ov.ServiceLeft = bst.TripsBeforeService()
		}
		if bst.Level >= boat.LevelCoast { // 船上道具（第 3 批）
			have, err := itemQuantities(ctx, t, farm.ID)
			if err != nil {
				return FishingOverview{}, err
			}
			ov.Items = boatItemsState(bst, have[boat.ItemClip], now)
			if spot != fishing.SpotCreek {
				ov.Usable = usableItems(ctx, bst, perksOf(farm), have, now)
			}
		}
		// 機率表和下一竿實際抽的一樣（2026-12-22；跟對魚群的加成要看按哪個釣法，寫在魚群動向那一行，不算在這裡）：集魚燈、魚群經過、漲潮、大漁汛都算進去（用 bst 的副本試算，不會扣掉次數）
		next := bst
		nextItems := castItems(&next, spot, perksOf(farm), now)
		ov.BaseSuccessPct = 100 - slipPct(settings, nextItems, perksOf(farm))
		rarityBP := boat.RarityBP(spot, settings.RarityBP)
		if tide, err := f.tideCovers(ctx, t, farm, now); err != nil {
			return FishingOverview{}, err
		} else if tide {
			rarityBP = maps.Clone(rarityBP)
			rarityBP["common"] = 0
			next.KeepSchool(&nextItems)
		}
		chanceFx := nextItems.Effects(risingEffects(academyFishEffects(effects, perksOf(farm)), ov.Tide))
		if boat.IsSea(spot) {
			ov.Chances = seaChances(rarityBP, chanceFx, bst.SeaLegendBP(spot))
		} else {
			ov.Chances = fishing.RarityChances(rarityBP, chanceFx)
		}
		if ov.Basket, err = fishrepo.BasketCount(ctx, t, farm.ID); err != nil {
			return FishingOverview{}, err
		}
		if ov.Stats, err = fishrepo.PlayerSessionStats(ctx, t, farm.ID); err != nil {
			return FishingOverview{}, err
		}
		if ov.Cup, err = f.cupStatus(ctx, t, farm, now); err != nil {
			return ov, err
		}
		// 放最後：抽新魚影時會鎖漁船，鎖定順序是農場 → 漁船，之後不能再鎖農場
		ov.Aim, err = f.aimView(ctx, t, farm, now)
		return ov, err
	})
}

// ---------- 釣具商店與裝備 ----------

func (f *FishingService) FishingShop(ctx context.Context, playerID int64) (FishingShop, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (FishingShop, error) {
		farm, err := f.farmOf(ctx, t, playerID)
		if err != nil {
			return FishingShop{}, err
		}
		ownedList, err := fishrepo.OwnedGear(ctx, t, farm.ID)
		if err != nil {
			return FishingShop{}, err
		}
		owned := map[string]*models.FarmFishingGear{}
		for i := range ownedList {
			owned[ownedList[i].GearCode] = &ownedList[i]
		}
		gear, err := fishrepo.ListGear(ctx, t, false)
		if err != nil {
			return FishingShop{}, err
		}
		shop := FishingShop{Gold: farm.Gold, Level: farm.Level, Items: []GearView{}}
		if shop.Sea, err = seaShop(ctx, t, farm.ID, f.now()); err != nil {
			return FishingShop{}, err
		}
		for _, g := range gear {
			if o := owned[g.Code]; g.Active || o != nil {
				shop.Items = append(shop.Items, NewGearView(g, o, &farm.Level))
			}
		}
		return shop, nil
	})
}

func validInt(value int, label string, low, high int) (int, error) {
	if value < low || value > high {
		return 0, gameerr.Validationf("%s必須是 %d–%d 的整數。", label, low, high)
	}
	return value, nil
}

// BuyFishingGear quantity 預設 1。
func (f *FishingService) BuyFishingGear(ctx context.Context, playerID int64, code string, quantity int) (ActionResult, error) {
	quantity, err := validInt(quantity, "購買數量", 1, fishing.BaitMaxBuy)
	if err != nil {
		return ActionResult{}, err
	}
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if _, err := f.settleAutoFish(ctx, t, farm); err != nil { // 自動釣魚機先用原本的魚餌、魚簍結算到現在
			return ActionResult{}, err
		}
		gear, err := fishrepo.GetGear(ctx, t, code, true) // 鎖定商品列，庫存不會被超賣
		if err != nil {
			return ActionResult{}, err
		}
		if gear == nil || !gear.Active {
			return ActionResult{}, gameerr.NotFoundf("釣具商店沒有這個商品。")
		}
		sea, err := seaShop(ctx, t, farm.ID, f.now()) // 出航中只能跟 🧭 航海船商買，貴一點（sea.go）
		if err != nil {
			return ActionResult{}, err
		}
		if err := sea.buyError(); err != nil {
			return ActionResult{}, err
		}
		if farm.Level < gear.RequiredLevel {
			return ActionResult{}, gameerr.Validationf("%s需要農場 Lv.%d 才能購買（目前 Lv.%d）。", gear.Name, gear.RequiredLevel, farm.Level)
		}
		owned, err := fishrepo.GetOwned(ctx, t, farm.ID, gear.Code, true)
		if err != nil {
			return ActionResult{}, err
		}
		if gear.Kind != "bait" {
			if quantity != 1 {
				return ActionResult{}, gameerr.Validationf("%s一次只能買 1 個。", gear.Name)
			}
			if owned != nil {
				return ActionResult{}, gameerr.New(gameerr.AlreadyExists, "你已經有%s了。", gear.Name)
			}
		} else {
			have := 0
			if owned != nil {
				have = owned.Quantity
			}
			if have+quantity > fishing.BaitMaxHold {
				return ActionResult{}, gameerr.Validationf("魚餌最多持有 %d 個。", fishing.BaitMaxHold)
			}
		}
		if gear.Stock != nil && *gear.Stock < quantity {
			return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "%s庫存不足（剩 %d 個）。", gear.Name, *gear.Stock)
		}
		cost := sea.Cost(gear.Price * quantity)
		if farm.Gold < cost {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：需要 %d，目前只有 %d。", cost, farm.Gold)
		}
		farm.Gold -= cost
		if err := f.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		if gear.Stock != nil {
			stock := *gear.Stock - quantity
			gear.Stock = &stock
			if _, err := db.UpdateByID(ctx, t, "fishing_gear", gear.ID, db.C("stock", stock)); err != nil {
				return ActionResult{}, err
			}
		}
		now := f.now()
		equipped, err := fishrepo.EquippedGear(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		_, has := equipped[gear.Kind]
		autoEquip := !has
		if owned == nil {
			if _, err := fishrepo.AddOwned(ctx, t, farm.ID, *gear, quantity, now, autoEquip); err != nil {
				return ActionResult{}, err
			}
		} else {
			owned.Quantity += quantity
			owned.Equipped = owned.Equipped || autoEquip
			if _, err := db.UpdateByID(ctx, t, "farm_fishing_gear", owned.ID, db.C("quantity", owned.Quantity),
				db.C("equipped", owned.Equipped)); err != nil {
				return ActionResult{}, err
			}
		}
		price, from := gear.Price, ""
		if sea.AtSea() {
			price, from = sea.Cost(gear.Price), "（航海船商）"
		}
		if err := f.record(ctx, t, farm, rules.EvFishingBuy, fmt.Sprintf("購買%s ×%d，花費 %d 金幣%s", gear.Name, quantity, cost, from),
			rec{ItemCode: gear.Code, Quantity: quantity, GoldDelta: -cost, UnitPrice: &price}); err != nil {
			return ActionResult{}, err
		}
		note := ""
		if autoEquip {
			note = txt(ctx, "，已自動裝備")
		}
		return result(txf(ctx, "%s 買了 %s ×%d，花費 %d 金幣%s。", gear.Emoji, gear.Name, quantity, cost, note),
			farm.Gold, -cost, gear.Code, quantity), nil
	})
}

func (f *FishingService) EquipFishingGear(ctx context.Context, playerID int64, code string) (ActionResult, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if _, err := f.settleAutoFish(ctx, t, farm); err != nil { // 自動釣魚機先用原本的魚餌、魚簍結算到現在
			return ActionResult{}, err
		}
		owned, err := fishrepo.GetOwned(ctx, t, farm.ID, code, true)
		if err != nil {
			return ActionResult{}, err
		}
		gear, err := fishrepo.GetGear(ctx, t, code, false)
		if err != nil {
			return ActionResult{}, err
		}
		if owned == nil || gear == nil {
			return ActionResult{}, gameerr.NotFoundf("你沒有這個釣具，請先到釣具商店購買。")
		}
		if gear.Kind == "bait" && owned.Quantity <= 0 {
			return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "%s已經用完了，請先購買。", gear.Name)
		}
		if owned.Equipped {
			return result(txf(ctx, "%s已經裝備中。", gear.Name), farm.Gold, 0, "", 0), nil
		}
		if err := fishrepo.UnequipKind(ctx, t, farm.ID, gear.Kind); err != nil {
			return ActionResult{}, err
		}
		if _, err := db.UpdateByID(ctx, t, "farm_fishing_gear", owned.ID, db.C("equipped", true)); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "%s 已裝備%s：%s。", gear.Emoji, fishing.GearKindNames[gear.Kind], gear.Name), farm.Gold, 0, "", 0), nil
	})
}

// GearSellValue 賣掉持有的釣具拿回的金幣：目前商店價格 × GearSellPct%（無條件捨去）；魚餌、假餌一次賣掉全部。
func GearSellValue(price, quantity int) int {
	return price * quantity * fishing.GearSellPct / 100
}

// SellFishingGear 賣掉不要的釣具（2026-12-21 使用者要求，Go 版新增）：過渡用的魚竿、魚線、剩下的魚餌太多，
// 更換裝備的選單很擠。裝備中的不能賣；魚竿、魚線賣 1 個，魚餌、假餌一次賣掉全部；退回目前商店價格的 GearSellPct%，
// 交易紀錄沿用 fishing_buy（金幣為正，釣魚經濟儀表板算成釣具支出的退款）。
func (f *FishingService) SellFishingGear(ctx context.Context, playerID int64, code string) (ActionResult, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		owned, err := fishrepo.GetOwned(ctx, t, farm.ID, code, true)
		if err != nil {
			return ActionResult{}, err
		}
		gear, err := fishrepo.GetGear(ctx, t, code, false)
		if err != nil {
			return ActionResult{}, err
		}
		if owned == nil || gear == nil {
			return ActionResult{}, gameerr.NotFoundf("你沒有這個釣具。")
		}
		if owned.Equipped {
			return ActionResult{}, gameerr.Validationf("%s正在裝備中，不能賣掉；先換上別的%s。", gear.Name, fishing.GearKindNames[gear.Kind])
		}
		quantity := 1
		if gear.Kind == "bait" {
			quantity = max(0, owned.Quantity)
		}
		gold := GearSellValue(gear.Price, quantity)
		if _, err := t.Exec(ctx, "DELETE FROM farm_fishing_gear WHERE id = $1", owned.ID); err != nil {
			return ActionResult{}, err
		}
		if gold > 0 {
			farm.Gold += gold
			if err := f.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
				return ActionResult{}, err
			}
		}
		if err := f.record(ctx, t, farm, rules.EvFishingBuy, fmt.Sprintf("賣掉%s ×%d，獲得 %d 金幣", gear.Name, quantity, gold),
			rec{ItemCode: gear.Code, Quantity: quantity, GoldDelta: gold}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "%s 賣掉了 %s ×%d，拿回 %d 金幣。", gear.Emoji, gear.Name, quantity, gold),
			farm.Gold, gold, gear.Code, quantity), nil
	})
}

// ---------- 釣魚 ----------

// FishingState 目前進行中的釣魚，或最近一次釣魚的結果；先依時間判定逾時。沒有任何紀錄時回傳 nil。
func (f *FishingService) FishingState(ctx context.Context, playerID int64) (*FishingView, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (*FishingView, error) {
		farm, err := f.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		row, err := fishrepo.ActiveSession(ctx, t, farm.ID, false)
		if err != nil {
			return nil, err
		}
		if row != nil {
			if needsExpire(row, now) {
				if farm, err = f.lockedFarm(ctx, t, playerID); err != nil {
					return nil, err
				}
				if row, err = fishrepo.ActiveSession(ctx, t, farm.ID, true); err != nil {
					return nil, err
				}
				if row != nil {
					if _, err := expire(ctx, t, row, now); err != nil {
						return nil, err
					}
				}
			}
		}
		if row == nil {
			if row, err = fishrepo.LastSession(ctx, t, farm.ID); err != nil {
				return nil, err
			}
			if v, err := f.newTripAim(ctx, t, farm, row, now); err != nil || v != nil || row == nil {
				return v, err
			}
		}
		v, err := f.sessionView(ctx, t, row, now)
		return &v, err
	})
}

// StartFishing 拋竿：檢查裝備、魚餌與魚簍空間，扣 1 個魚餌，決定魚種與上鉤時間。
// 需要人機確認時不拋竿，回傳題目（Phase = check），由 AnswerFishingCheck 作答。
func (f *FishingService) StartFishing(ctx context.Context, playerID int64) (FishingView, error) {
	return f.StartFishingWith(ctx, playerID, "")
}

// StartFishingWith 同 StartFishing，並指定這一竿的釣法（海岸以上的釣法按鈕，會自動換魚餌）；"" 用目前的釣法。
// 傳說海域一定要選釣法：沒選時不拋竿，只回傳魚影（Phase = aim）。
func (f *FishingService) StartFishingWith(ctx context.Context, playerID int64, method string) (FishingView, error) {
	if method != "" && !slices.Contains(fishing.Methods, method) {
		return FishingView{}, gameerr.Validationf("沒有這種釣法。")
	}
	return f.startFishing(ctx, playerID, method, anySpot, false)
}

// StartFishingAt 按了畫面上的釣法按鈕：spot 是那個畫面的釣點，已經換地方（出航、回航、切換釣點）時不拋竿。
func (f *FishingService) StartFishingAt(ctx context.Context, playerID int64, spot int, method string) (FishingView, error) {
	if !slices.Contains(fishing.Methods, method) {
		return FishingView{}, gameerr.Validationf("沒有這種釣法。")
	}
	return f.startFishing(ctx, playerID, method, spot, false)
}

// anySpot startFishing 不檢查釣點。
const anySpot = -1

// GoFishing 從別的頁面（魚塘）直接去釣魚（2026-12-29）：還在釣就回到那一竿；深海、傳說海域先選釣法（Phase = aim）；其他釣點直接拋竿。
func (f *FishingService) GoFishing(ctx context.Context, playerID int64) (FishingView, error) {
	return f.startFishing(ctx, playerID, "", anySpot, true)
}

// startFishing 拋竿。want 是按鈕所在畫面的釣點（anySpot = 不檢查）。direct = true（GoFishing）：還在釣時回到那一竿，要選釣法的釣點先看提示、不拋竿。
func (f *FishingService) startFishing(ctx context.Context, playerID int64, method string, want int, direct bool) (FishingView, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (FishingView, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return FishingView{}, err
		}
		if direct {
			row, err := f.activeSession(ctx, t, farm, now)
			if err != nil {
				return FishingView{}, err
			}
			if row != nil {
				return f.sessionView(ctx, t, row, now)
			}
		} else if err := f.ensureNotFishing(ctx, t, farm, now); err != nil {
			return FishingView{}, err
		}
		if _, err := f.settleAutoFish(ctx, t, farm); err != nil { // 先補算自動釣魚機，魚簍空間才是最新的
			return FishingView{}, err
		}
		// 出航（第 2 批）：按了出航、還沒答人機確認就改按「開始釣魚」時，取消那次出航；出航中只看操作節奏抽查
		boatTool, bst, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return FishingView{}, err
		}
		if bst.PendingTrip != 0 || bst.PendingParty != 0 {
			bst.PendingTrip, bst.PendingParty = 0, 0
			if err := saveBoat(ctx, t, farm.ID, boatTool, bst, now); err != nil {
				return FishingView{}, err
			}
		}
		switch spot := bst.SpotAt(now); {
		case method != "" && (!boat.AimAt(spot) || want != anySpot && want != spot): // 按下按鈕前剛好回航，或換了釣點
			if boat.IsSea(want) || want == anySpot {
				return FishingView{}, gameerr.Validationf("這趟出航已經結束了，請回釣魚中心。")
			}
			return FishingView{}, gameerr.Validationf("你已經不在%s了，請回釣魚中心。", fishing.SpotLabel(want))
		case method != "":
			if err := pickMethod(ctx, t, farm.ID, &bst, spot, method); err != nil {
				return FishingView{}, err
			}
			if err := saveBoat(ctx, t, farm.ID, boatTool, bst, now); err != nil {
				return FishingView{}, err
			}
		case spot == fishing.SpotLegend, direct && boat.ChooseMethod(spot):
			return f.aimPage(ctx, t, farm, bst, now)
		}
		if fishing.GuardEnabled {
			guard, err := f.guardRow(ctx, t, farm)
			if err != nil {
				return FishingView{}, err
			}
			if guard.LockedUntil != nil && now.Before(*guard.LockedUntil) {
				left := max(1, int(math.Floor(guard.LockedUntil.Sub(now).Seconds()/60))+1)
				return FishingView{}, gameerr.Validationf("人機確認沒有通過，釣魚暫停中，約 %d 分鐘後才能再拋竿。", left)
			}
			needs := guardNeedsCheck(guard)
			if bst.OnTrip(now) { // 出發時已經確認過：出航中不定期抽查，只有節奏異常才抽查
				needs = guardChallenge(guard) != nil || guard.Suspicion >= fishing.GuardSuspicionLimit
			}
			if needs {
				return guardCheckView(ctx, t, guard, now, "")
			}
			guard.CastsSinceCheck++
			if err := saveGuard(ctx, t, guard); err != nil {
				return FishingView{}, err
			}
		}
		return f.cast(ctx, t, farm, now)
	})
}

// activeSession 還在釣的那一竿（逾時的先結算；沒有時 nil）。農場必須已鎖定。
func (f *FishingService) activeSession(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) (*models.FishingSession, error) {
	row, err := fishrepo.ActiveSession(ctx, t, farm.ID, true)
	if err != nil {
		return nil, err
	}
	return expire(ctx, t, row, now)
}

func (f *FishingService) ensureNotFishing(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) error {
	row, err := f.activeSession(ctx, t, farm, now)
	if err != nil {
		return err
	}
	if row != nil {
		return gameerr.Validationf("你已經在釣魚了，請先完成這一次。")
	}
	return nil
}

// castGear 拋竿要的裝備：魚竿、魚線、魚餌都要有，魚餌還沒用完。
func castGear(ctx context.Context, t *db.Tx, farmID int64, bst boat.State, now time.Time) (map[string]fishrepo.Equipped, error) {
	equipped, err := fishrepo.EquippedGear(ctx, t, farmID)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, k := range fishing.GearKinds {
		if _, ok := equipped[k]; !ok {
			missing = append(missing, fishing.GearKindNames[k])
		}
	}
	if len(missing) > 0 {
		return nil, gameerr.Validationf("還沒有裝備%s，請先到「🛒 釣具商店」購買並裝備。", strings.Join(missing, "、"))
	}
	bait := equipped["bait"]
	if bait.Owned.Quantity <= 0 {
		if bst.OnTrip(now) {
			return nil, gameerr.New(gameerr.InsufficientItems, "%s用完了，請跟「🧭 航海船商」補充魚餌。", bait.Gear.Name)
		}
		return nil, gameerr.New(gameerr.InsufficientItems, "%s用完了，請到釣具商店補充魚餌。", bait.Gear.Name)
	}
	return equipped, nil
}

// castRoom 拋竿要有空位：組隊出航看共用魚艙（回傳那個魚艙），其他時候看自己的魚簍（回傳 nil）。
func (f *FishingService) castRoom(ctx context.Context, t *db.Tx, farm *models.Farm, bst boat.State, now time.Time) (*holdInfo, error) {
	hold, err := sailingHold(ctx, t, bst.OnParty(now)) // 組隊出航（2026-12-22）：魚進共用魚艙，看魚艙有沒有空位
	if err != nil {
		return nil, err
	}
	if hold != nil {
		if hold.full() {
			return nil, gameerr.Validationf("📦 魚艙滿了（%d 格），這趟不能再拋竿，回航後就會結算。", hold.Capacity)
		}
		return hold, nil
	}
	capacity, err := f.fishBasketCapacity(ctx, t, farm)
	if err != nil {
		return nil, err
	}
	n, err := fishrepo.BasketCount(ctx, t, farm.ID)
	if err != nil {
		return nil, err
	}
	if n >= capacity {
		return nil, gameerr.Validationf("魚簍已滿（%d 隻），請先賣掉一些魚再來釣。", capacity)
	}
	return nil, nil
}

func (f *FishingService) cast(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) (FishingView, error) {
	rng := fishing.RNG(f.FishingRng)
	version, rawSettings, settings, err := f.settings(ctx, t)
	if err != nil {
		return FishingView{}, err
	}
	// 漁船與釣點（2026-12-21 釣魚深化）：只從目前釣點的魚抽，稀有度與拉扯難度依釣點
	boatTool, bst, err := lockedBoat(ctx, t, farm.ID)
	if err != nil {
		return FishingView{}, err
	}
	equipped, err := castGear(ctx, t, farm.ID, bst, now)
	if err != nil {
		return FishingView{}, err
	}
	bait := equipped["bait"]
	hold, err := f.castRoom(ctx, t, farm, bst, now)
	if err != nil {
		return FishingView{}, err
	}
	ship := bst.ShipLevelNow(now) // 組隊時是自己的船和這艘船較高的那個
	spot := bst.SpotAt(now)       // 出航中是外海、深海（第 2 批）
	sea := boat.IsSea(spot)
	if sea && !boat.SeaBait(bait.Gear.Code) {
		return FishingView{}, gameerr.Validationf("出航中要裝 🦑 深海誘餌、🐉 龍涎香餌或鐵板假餌才釣得到魚。")
	}
	// 🎯 釣法（第 7 批）：浮釣、底釣、路亞；路亞要裝假餌、不消耗魚餌。
	// 新手逐步開放（第 9 批）：買漁船之前不能選釣法，裝假餌就是路亞、其他都是浮釣
	method := castMethod(bst, ship, bait.Gear.Code)
	catches, err := manualCatches(ctx, t, farm.ID)
	if err != nil {
		return FishingView{}, err
	}
	if msg := fishing.MethodError(method, spot, bait.Gear.Code); msg != "" {
		return FishingView{}, gameerr.Validationf("%s", msg)
	}
	legend := spot == fishing.SpotLegend
	if legend { // 🌠 魚影不是玩家剛才看到的那個（例如資料剛更新過）：先給新的魚影，不拋竿
		changed, err := f.refreshShadow(ctx, t, farm, &bst, now)
		if err != nil {
			return FishingView{}, err
		}
		if changed {
			if err := saveBoat(ctx, t, farm.ID, boatTool, bst, now); err != nil {
				return FishingView{}, err
			}
			return f.aimPage(ctx, t, farm, bst, now)
		}
	}
	matched, schoolBite := schoolMatched(bst, method, now) // 🌀 深海的魚群動向
	baitFx, err := baitAtSpot(ctx, t, bait.Gear, spot)
	if err != nil {
		return FishingView{}, err
	}
	mc := boat.Current().Habits.Method
	coastTide := ""
	if spot == fishing.SpotCoast { // 🌊 潮汐只有海岸
		coastTide, _ = fishing.TideAt(now)
	}
	types, err := fishrepo.ListFishTypes(ctx, t, true)
	if err != nil {
		return FishingView{}, err
	}
	pools := map[string][]models.FishType{}
	for _, ft := range types { // 只放這個釣點、目前魚餌、季節與時段釣得到的魚
		if ft.Spot == spot && (fishing.BaitAllows(ft.RequiredBaits, bait.Gear.Code) ||
			bait.Gear.Code == "lure_jig" && fishing.BaitAllows(ft.RequiredBaits, "deep_sea_bait")) && // 鐵板假餌等於深海誘餌
			seasons.Available(ft.Seasons, ft.HourStart, ft.HourEnd, now) {
			pools[ft.Rarity] = append(pools[ft.Rarity], ft)
		}
	}
	effects, err := f.fishEffects(ctx, t, farm.ID, now, baitFx) // 雨天、小鳥：稀有魚機率提高
	if err != nil {
		return FishingView{}, err
	}
	// 農業學院・釣魚（2026-12-11，只有手動釣魚）：稀有度加成、快速上鉤、惜餌；大漁汛期間不出現普通魚
	perks := perksOf(farm)
	effects = academyFishEffects(effects, perks)
	rarityBP := boat.RarityBP(spot, settings.RarityBP)
	tide, err := f.tideCovers(ctx, t, farm, now)
	if err != nil {
		return FishingView{}, err
	}
	if tide && len(pools["rare"])+len(pools["epic"])+len(pools["legendary"]) > 0 { // 只剩普通魚可釣時照常出普通魚
		delete(pools, "common") // PickFish 找不到魚時會先往低稀有度找，所以普通魚也要從名單拿掉
		rarityBP = maps.Clone(rarityBP)
		rarityBP["common"] = 0
	}
	effects = risingEffects(effects, coastTide) // 🌊 漲潮：稀有、史詩比較多
	items := castItems(&bst, spot, perks, now)  // 船上道具（第 3 批，海岸以上）：誘魚粉、集魚燈、冰鮮箱、三叉鉤、幸運浮標、師傅支援
	if tide && items.Gull {                     // 大漁汛本來就不會出現普通魚：海鷗指路（至少稀有）留到之後（2026-12-22）
		bst.GullNext, items.Gull = true, false
	}
	if tide { // 沒有普通魚可以換掉：魚群經過只會擠掉史詩、傳說，也留到之後（2026-12-28）
		bst.KeepSchool(&items)
	}
	effects = boat.SchoolEffects(spot, items.Effects(effects), matched)
	var rarity string
	if legend { // 🌠 稀有度在抽魚影時就決定了
		rarity = bst.Shadow.Rarity
	} else if sea { // 海上的傳說魚固定機率，魚餌、天氣、學院、集魚燈的傳說加成改加到史詩
		rarity = boat.RollSeaRarity(rarityBP, effects, bst.SeaLegendBP(spot), len(pools["legendary"]) > 0, rng)
	} else {
		rarity = fishing.RollRarity(rarityBP, effects, rng)
	}
	if items.Float {
		rarity = boat.FloatRarity(rarity)
	}
	if items.Gull { // 🐦 海鷗指路（隨機事件）：至少稀有
		rarity = boat.GullRarity(rarity)
	}
	ftype, ok := pickFish(pools, rarity, rng, func(ft models.FishType) float64 { // 釣法、潮汐只改同一個稀有度裡抽到哪種魚
		return fishing.FishWeight(mc, spot, method, coastTide, ft.Layer, ft.Predator, ft.Tide)
	})
	if legend { // 魚影決定稀有度，釣法決定哪一種（上面抽的不算）；沒有對錯，都算熟練度
		ftype, ok = legendFish(pools, bst.Shadow, method, rng)
		matched = true
	}
	if !ok {
		return FishingView{}, gameerr.Validationf("目前沒有可以釣的魚，請稍後再試。")
	}
	plan, err := f.fightPlan(ftype, spot, method, matched, bst.TripStorm, catches, equipped["line"].Gear.Effects, settings, rawSettings, items, perks)
	if err != nil {
		return FishingView{}, err
	}
	weight, price, state := plan.WeightG, plan.Price, plan.State
	rawSettings = plan.Settings
	stew, err := f.stewActiveBuff(ctx, t, farm.ID, stewpot.EffectSeafood, now) // 大鍋菜・海鮮鍋（2026-12-22）
	if err != nil {
		return FishingView{}, err
	}
	biteFx := castBiteEffects(baitFx, perks, boat.BiteSpeedPct(ship, spot), items.BitePct, methodBiteSpeed(mc, method, coastTide)+schoolBite, stew)
	wait := fishing.BiteWaitSeconds(settings, biteFx, rng)
	biteAt := now.Add(secondsDur(wait))
	reactDeadline := biteAt.Add(secondsDur(fishing.ReactionSeconds(settings, equipped["rod"].Gear.Effects)))
	// 🎐 浮標判讀（第 6 批）：真咬之前的試探都在原本的等待時間裡；慢慢拖走的魚反應時間比較長
	if fishing.HabitsEnabled && method != fishing.MethodLure { // 路亞沒有試探（直接猛咬）
		state.Nibbles = fishing.NibbleTimes(ftype.Bite, wait, habitRng)
	}
	if ftype.Bite == "drag" {
		reactDeadline = reactDeadline.Add(time.Duration(boat.Current().Habits.DragReactMs) * time.Millisecond)
	}
	// 扣魚餌與建立 Session 在同一筆交易
	lure := method == fishing.MethodLure // 假餌不會用掉（斷線、魚逃走才會掉 1 個）
	baitSaved := !lure && f.academyHit(perks.BaitPct)
	if !baitSaved && !lure {
		if _, err := db.UpdateByID(ctx, t, "farm_fishing_gear", bait.Owned.ID, db.C("quantity", bait.Owned.Quantity-1)); err != nil {
			return FishingView{}, err
		}
	}
	snap := map[string]gearSnap{}
	for k, e := range equipped {
		snap[k] = gearSnap{e.Gear.Code, e.Gear.Name, e.Gear.Effects}
	}
	gearJSON, err := json.Marshal(snap)
	if err != nil {
		return FishingView{}, err
	}
	stateJSON, err := json.Marshal(state)
	if err != nil {
		return FishingView{}, err
	}
	// 連竿：上一次釣魚沒有釣到、或太久沒拋竿就歸零；釣點與連竿記在這一竿的 state，釣到時計算售價加成
	streak, err := castStreak(ctx, t, farm.ID, bst, spot, now)
	if err != nil {
		return FishingView{}, err
	}
	party := int64(0)
	if hold != nil {
		party = hold.ID
	}
	if stateJSON, err = withBoatInfo(stateJSON, boatInfo{Spot: spot, Level: ship, Streak: streak, IcePct: items.IcePct,
		Trident: items.Trident, Rainbow: items.Rainbow, Party: party, Dare: bst.EndEncounter()}); err != nil {
		return FishingView{}, err
	}
	bst.Streak, bst.StreakSpot, bst.LastCast = streak, spot, now
	if err := saveBoat(ctx, t, farm.ID, boatTool, bst, now); err != nil {
		return FishingView{}, err
	}
	groupID, err := f.contextGroup(ctx, t, farm)
	if err != nil {
		return FishingView{}, err
	}
	// 部分唯一索引：並行拋竿時第二筆在這裡失敗並回滾（魚餌也不會被扣）
	var id int64
	if err := t.QueryRow(ctx, `INSERT INTO fishing_sessions (farm_id, status, settings_version, settings, gear, fish_code, rarity,
		weight_g, price, state, turns, started_at, bite_at, react_deadline, context_group_id)
		VALUES ($1, 'casting', $2, $3::json, $4::json, $5, $6, $7, $8, $9::json, 0, $10, $11, $12, $13) RETURNING id`,
		farm.ID, version, string(rawSettings), string(gearJSON), ftype.Code, ftype.Rarity, weight, price, string(stateJSON),
		now, biteAt, reactDeadline, groupID).Scan(&id); err != nil {
		return FishingView{}, err
	}
	row := &models.FishingSession{ID: id, FarmID: farm.ID, Status: "casting", SettingsVersion: version, Settings: rawSettings,
		Gear: gearJSON, FishCode: ftype.Code, Rarity: ftype.Rarity, WeightG: weight, Price: price, State: stateJSON,
		StartedAt: now, BiteAt: biteAt, ReactDeadline: reactDeadline, ContextGroupID: groupID}
	v, err := f.sessionView(ctx, t, row, now)
	if baitSaved {
		v.Academy = txt(ctx, "🪱 惜餌：這次沒有消耗魚餌！")
	}
	if tide {
		v.Academy = strings.TrimSpace(v.Academy + "\n" + txt(ctx, "🌊 大漁汛中：不會出現普通魚"))
	}
	v.Items = castItemsNote(ctx, items, bst)
	return v, err
}

// ---------- 防腳本（呼叫端都已鎖定農場列） ----------

func (f *FishingService) guardRow(ctx context.Context, t *db.Tx, farm *models.Farm) (*models.FishingGuard, error) {
	g, err := fishrepo.GetGuard(ctx, t, farm.ID)
	if err != nil || g != nil {
		return g, err
	}
	g = &models.FishingGuard{FarmID: farm.ID, CheckAfter: nextCheckAfter()}
	err = db.Insert(ctx, t, "fishing_guards", db.C("farm_id", g.FarmID), db.C("casts_since_check", 0),
		db.C("check_after", g.CheckAfter), db.C("suspicion", 0), db.C("consecutive_failures", 0), db.C("failed_total", 0),
		db.C("passed_total", 0))
	return g, err
}

func saveGuard(ctx context.Context, t *db.Tx, g *models.FishingGuard) error {
	var challenge any // NULL
	if len(g.Challenge) > 0 && string(g.Challenge) != "null" {
		challenge = string(g.Challenge)
	}
	_, err := t.Exec(ctx, `UPDATE fishing_guards SET casts_since_check = $2, check_after = $3, suspicion = $4,
		challenge = $5::json, challenge_expires_at = $6, locked_until = $7, consecutive_failures = $8, failed_total = $9,
		passed_total = $10 WHERE farm_id = $1`, g.FarmID, g.CastsSinceCheck, g.CheckAfter, g.Suspicion, challenge,
		g.ChallengeExpiresAt, g.LockedUntil, g.ConsecutiveFailures, g.FailedTotal, g.PassedTotal)
	return err
}

func guardChallenge(g *models.FishingGuard) *fishing.GuardChallenge {
	if len(g.Challenge) == 0 || string(g.Challenge) == "null" {
		return nil
	}
	var c fishing.GuardChallenge
	if json.Unmarshal(g.Challenge, &c) != nil {
		return nil
	}
	return &c
}

func guardNeedsCheck(g *models.FishingGuard) bool {
	return guardChallenge(g) != nil || g.CastsSinceCheck >= g.CheckAfter || g.Suspicion >= fishing.GuardSuspicionLimit
}

// guardCheckView 出題或沿用還沒過期的題目（寫回資料庫）；回傳的內容只有題目名稱與選項 emoji。
func guardCheckView(ctx context.Context, t *db.Tx, g *models.FishingGuard, now time.Time, note string) (FishingView, error) {
	c := guardChallenge(g)
	if c == nil || g.ChallengeExpiresAt == nil || !now.Before(*g.ChallengeExpiresAt) {
		nc := fishing.NewGuardChallenge(guardSample, guardShuffle)
		c = &nc
		data, err := json.Marshal(nc)
		if err != nil {
			return FishingView{}, err
		}
		expires := now.Add(fishing.GuardChallengeSeconds * time.Second)
		g.Challenge, g.ChallengeExpiresAt = data, &expires
		if err := saveGuard(ctx, t, g); err != nil {
			return FishingView{}, err
		}
	}
	v := FishingView{Phase: "check", Status: "check", Note: note, ExpiresAt: g.ChallengeExpiresAt,
		Target: fishing.GuardCreatures[c.Answer].Name}
	for _, code := range c.Options {
		v.Options = append(v.Options, GuardOption{code, fishing.GuardCreatures[code].Emoji})
	}
	return v, nil
}

// AnswerFishingCheck 回答人機確認：答對接著拋竿；答錯暫停釣魚（連續答錯加倍）；題目過期換一題、不算答錯。
func (f *FishingService) AnswerFishingCheck(ctx context.Context, playerID int64, code string) (FishingView, error) {
	now := f.now()
	v, err := inTx(ctx, f.GameService, func(t *db.Tx) (FishingView, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return FishingView{}, err
		}
		if err := f.ensureNotFishing(ctx, t, farm, now); err != nil {
			return FishingView{}, err
		}
		g, err := f.guardRow(ctx, t, farm)
		if err != nil {
			return FishingView{}, err
		}
		c := guardChallenge(g)
		if c == nil { // 重複點擊：題目已經答過，照一般拋竿流程走（暫停中會被擋下）
			if g.LockedUntil != nil && now.Before(*g.LockedUntil) {
				return FishingView{}, gameerr.Validationf("人機確認沒有通過，釣魚暫停中，請稍後再試。")
			}
			g.CastsSinceCheck++
			if err := saveGuard(ctx, t, g); err != nil {
				return FishingView{}, err
			}
			return f.cast(ctx, t, farm, now)
		}
		if g.ChallengeExpiresAt == nil || !now.Before(*g.ChallengeExpiresAt) {
			return guardCheckView(ctx, t, g, now, "⌛ 題目過期了，換一題。")
		}
		passed := code == c.Answer
		g.Challenge, g.ChallengeExpiresAt = nil, nil
		boatTool, bst, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return FishingView{}, err
		}
		trip, party := bst.PendingTrip, bst.PendingParty // 出航前的人機確認：答對才出發；答錯不出發、不扣出航費
		if trip != 0 || party != 0 {
			bst.PendingTrip, bst.PendingParty = 0, 0
			if err := saveBoat(ctx, t, farm.ID, boatTool, bst, now); err != nil {
				return FishingView{}, err
			}
		}
		if !passed {
			g.ConsecutiveFailures++
			g.FailedTotal++
			minutes := fishing.GuardLockMinutesFor(g.ConsecutiveFailures)
			until := now.Add(time.Duration(minutes) * time.Minute)
			g.LockedUntil = &until
			if err := saveGuard(ctx, t, g); err != nil {
				return FishingView{}, err
			}
			slog.Warn("釣魚人機確認答錯", "farm_id", farm.ID, "consecutive", g.ConsecutiveFailures, "total", g.FailedTotal,
				"minutes", minutes)
			failed := FishingView{Phase: "check_failed", Status: "check_failed", Minutes: minutes, LockedUntil: g.LockedUntil}
			if party != 0 { // 組隊出航：離開隊伍（船長答錯就解散）
				left, err := f.answerParty(ctx, t, farm, party, false, now)
				if err != nil {
					return FishingView{}, err
				}
				failed.Note = left.Note
			}
			return failed, nil
		}
		g.ConsecutiveFailures = 0
		g.PassedTotal++
		g.CastsSinceCheck = 1 // 這次答對後的拋竿也算一次
		g.CheckAfter = nextCheckAfter()
		g.Suspicion = 0
		g.LockedUntil = nil
		if err := saveGuard(ctx, t, g); err != nil {
			return FishingView{}, err
		}
		if trip != 0 {
			return f.departAndCast(ctx, t, farm, boatTool, bst, trip, now)
		}
		if party != 0 {
			return f.answerParty(ctx, t, farm, party, true, now)
		}
		return f.cast(ctx, t, farm, now)
	})
	return f.afterReady(ctx, playerID, v, err) // 組隊的船長：確認完再用新的交易出發
}

// guardFlag 累積可疑分數：只會讓下一次拋竿要確認，誤判的代價只有多按一題。
func (f *FishingService) guardFlag(ctx context.Context, t *db.Tx, farm *models.Farm, reason string) error {
	g, err := f.guardRow(ctx, t, farm)
	if err != nil {
		return err
	}
	g.Suspicion += fishing.GuardScore[reason]
	if g.Suspicion >= fishing.GuardSuspicionLimit {
		slog.Info("釣魚操作時間異常", "farm_id", farm.ID, "reason", reason, "suspicion", g.Suspicion)
	}
	return saveGuard(ctx, t, g)
}

// activeForAction 進行中的 Session；這次釣魚已經結束（例如重複點擊）時回傳 nil（呼叫端回傳最新狀態）。
func (f *FishingService) activeForAction(ctx context.Context, t *db.Tx, farm *models.Farm, sessionID int64) (*models.FishingSession, error) {
	row, err := fishrepo.ActiveSession(ctx, t, farm.ID, true)
	if err != nil {
		return nil, err
	}
	if row == nil || row.ID != sessionID {
		last, err := fishrepo.LastSession(ctx, t, farm.ID)
		if err != nil {
			return nil, err
		}
		if last != nil && last.ID == sessionID {
			return nil, nil
		}
		return nil, gameerr.NotFoundf("找不到這次釣魚，請重新開始。")
	}
	return row, nil
}

// target Python `row or last_session(...)`。
func (f *FishingService) target(ctx context.Context, t *db.Tx, farm *models.Farm, row *models.FishingSession, now time.Time) (FishingView, error) {
	if row == nil {
		var err error
		if row, err = fishrepo.LastSession(ctx, t, farm.ID); err != nil {
			return FishingView{}, err
		}
	}
	return f.sessionView(ctx, t, row, now)
}

// HookFish 拉竿：魚上鉤後、反應時間內拉竿才會進入拉扯；太早拉竿不會有任何效果。
func (f *FishingService) HookFish(ctx context.Context, playerID, sessionID int64) (FishingView, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (FishingView, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return FishingView{}, err
		}
		row, err := f.activeForAction(ctx, t, farm, sessionID)
		if err != nil {
			return FishingView{}, err
		}
		if row != nil {
			active, err := expire(ctx, t, row, now)
			if err != nil {
				return FishingView{}, err
			}
			if active != nil && row.Status == "casting" { // 已經在拉扯中（重複點擊拉竿）時不做任何事
				if now.Before(row.BiteAt) { // 🎐 還沒真的咬住就拉竿：魚被嚇跑（第 6 批）
					if err := scareFish(ctx, t, row, now); err != nil {
						return FishingView{}, err
					}
					return f.target(ctx, t, farm, row, now)
				}
				if fishing.GuardEnabled && now.Sub(row.BiteAt).Seconds() < fishing.GuardFastHookSeconds {
					if err := f.guardFlag(ctx, t, farm, "fast_hook"); err != nil {
						return FishingView{}, err
					}
				}
				settings, err := decodeSettings(row.Settings)
				if err != nil {
					return FishingView{}, err
				}
				row.Status = "fighting"
				deadline := now.Add(time.Duration(settings.ActionTimeoutSeconds) * time.Second)
				row.ActionDeadline = &deadline
				st, _, err := decodeState(row.State)
				if err != nil {
					return FishingView{}, err
				}
				st.Hooked = true
				if row.State, err = mergeState(row.State, st); err != nil {
					return FishingView{}, err
				}
				hooked := "‼️ 拉竿成功，魚上鉤了！開始拉扯！"
				if readBoatInfo(row.State).Spot == fishing.SpotLegend { // 🌠 提醒釣上來才知道星光亮不亮
					hooked = legendHooked(st.Method)
				}
				if st.Giant {
					hooked += "\n" + fishing.GiantText
				}
				if row.Rarity == "legendary" && boat.IsSea(readBoatInfo(row.State).Spot) { // 海上傳說魚不會無故脫鉤
					hooked += "\n🟡 傳說魚！不會脫鉤，穩穩拉"
				}
				if row.State, err = withLast(row.State, hooked); err != nil {
					return FishingView{}, err
				}
				if err := saveSession(ctx, t, row); err != nil {
					return FishingView{}, err
				}
			}
		}
		return f.target(ctx, t, farm, row, now)
	})
}

// FishingAction 拉扯操作（收線／放線／等待／左壓／右壓）。turn 必須等於畫面上的回合數，避免重複點擊或過期畫面重複執行。
func (f *FishingService) FishingAction(ctx context.Context, playerID, sessionID int64, action string, turn int) (FishingView, error) {
	if !slices.Contains(fishing.Actions, action) && !slices.Contains(fishing.FinishActions, action) && // 收尾（第 7 批）
		action != fishing.ActionSkill && !slices.Contains(fishing.ShiftActions, action) { // ✨ 絕招、🌀 換層（傳說海域）
		return FishingView{}, gameerr.Validationf("沒有這個操作。")
	}
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (FishingView, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return FishingView{}, err
		}
		row, err := f.activeForAction(ctx, t, farm, sessionID)
		if err != nil {
			return FishingView{}, err
		}
		stale, fragment, cup, twin, boatNote, event := false, "", "", "", "", ""
		if row != nil {
			active, err := expire(ctx, t, row, now)
			if err != nil {
				return FishingView{}, err
			}
			if active != nil {
				if row.Status != "fighting" {
					return FishingView{}, gameerr.Validationf("請先拉竿讓魚上鉤。")
				}
				state, _, err := decodeState(row.State)
				if err != nil {
					return FishingView{}, err
				}
				if state.Turn != turn {
					stale = true // 畫面已經更新過（重複點擊），不重複執行
				} else if fragment, err = f.applyAction(ctx, t, farm, row, state, action, now, &cup, &boatNote, &event); err != nil {
					return FishingView{}, err
				} else if row.Status == "landed" { // 學院「雙魚上鉤」（2026-12-11）
					if twin, err = f.twinFish(ctx, t, farm, row, now); err != nil {
						return FishingView{}, err
					}
				}
			}
		}
		v, err := f.target(ctx, t, farm, row, now)
		v.Stale, v.Fragment, v.CupNote, v.Academy, v.Boat, v.Event = stale, fragment, cup, twin, boatNote, event
		if err == nil && row != nil && row.Status == "landed" && boatNote != "" { // 🛥️ 觀光客（隨機事件）
			_, st, err := lockedBoat(ctx, t, farm.ID)
			if err != nil {
				return v, err
			}
			if st.TouristFish != 0 {
				v.Tourist = st.TouristPrice
			}
		}
		return v, err
	})
}

// applyAction 回傳釣到魚時撿到的藏寶圖碎片文字（"" = 沒有）；cup 填入釣魚大賽的成績行，eventNote 填入隨機事件。
func (f *FishingService) applyAction(ctx context.Context, t *db.Tx, farm *models.Farm, row *models.FishingSession,
	state fishing.State, action string, now time.Time, cup, boatNote, eventNote *string) (string, error) {
	settings, err := decodeSettings(row.Settings)
	if err != nil {
		return "", err
	}
	diff := settings.Difficulty[row.Rarity]
	rod := decodeGear(row.Gear)["rod"].Effects
	if rod == nil {
		rod = fishing.Effects{}
	}
	var next fishing.State
	var res string
	if slices.Contains(fishing.FinishActions, action) { // 🥅 收尾（第 7 批）：抄網、魚鉤叉、直接拉起
		if state.Novice {
			return "", gameerr.Validationf("累計釣到 %d 條魚之後才會開放收尾。", boat.NoviceCatches)
		}
		next, res, err = fishing.Finish(state, action, row.WeightG, habitRng)
	} else {
		next, res, err = fishing.StepWith(state, action, diff, rod, fishing.RNG(f.FishingRng), fightHabit())
	}
	if err != nil {
		return "", err
	}
	timeout := time.Duration(settings.ActionTimeoutSeconds) * time.Second
	if fishing.GuardEnabled && row.ActionDeadline != nil {
		// 記錄這次操作距離上一步多久：太快或整場節奏規律得不像人時累積可疑分數
		gap := now.Sub(row.ActionDeadline.Add(-timeout)).Seconds()
		if gap < fishing.GuardFastActionSeconds {
			if err := f.guardFlag(ctx, t, farm, "fast_action"); err != nil {
				return "", err
			}
		}
		gaps := append(slices.Clone(next.Gaps), numfmt.RoundN(gap, 3))
		if len(gaps) > fishing.GuardGapsKept {
			gaps = gaps[len(gaps)-fishing.GuardGapsKept:]
		}
		next.Gaps = gaps
		if res != "" && fishing.RegularRhythm(gaps) {
			if err := f.guardFlag(ctx, t, farm, "regular"); err != nil {
				return "", err
			}
		}
	}
	if row.State, err = mergeState(row.State, next); err != nil {
		return "", err
	}
	row.Turns = next.Turn
	info := readBoatInfo(row.State)
	hold, err := sailingHold(ctx, t, info.Party) // 組隊出航：魚進魚艙；已經結算的話進自己的魚簍
	if err != nil {
		return "", err
	}
	if hold == nil {
		info.Party = 0
	}
	if res == "line_broken" || res == "escaped" { // 🎣 路亞：斷線、魚逃走時假餌掉 1 個（保險扣救回魚也一樣）
		if err := f.loseLure(ctx, t, farm.ID, row); err != nil {
			return "", err
		}
	}
	if next.Finish == fishing.FinishHaul { // 💪 直接拉起：連竿 +2（一般 +1）；下面的售價與漁船狀態都用 info.Streak+1
		info.Streak++
	}
	rescued, err := rescueWithClip(ctx, t, farm.ID, info.Spot, row.Rarity, res) // 🛟 保險扣（第 3 批）：選好的稀有度斷線、逃走、脫鉤改成釣到
	if err != nil {
		return "", err
	}
	if rescued {
		res = "landed"
	}
	if res == "" {
		deadline := now.Add(timeout)
		row.ActionDeadline = &deadline
	} else {
		finish(row, res, now)
	}
	stars, event, bet := 0, "", ""
	if res == "landed" && info.Spot != fishing.SpotCreek { // 海岸以上：連竿、品相、冷藏艙、冰鮮箱的售價加成
		stars = next.FinalStars(boat.Stars(next.Mistakes, next.PeakPct)) // 抄網 +1、魚鉤叉 −1、換層沉竿 +2
		if info.Rainbow {                                                // 🌈 彩虹（隨機事件）
			stars = 3
		}
		if info.Spot == fishing.SpotLegend { // 🌌 星光：倍數和連竿、品相等加成相乘
			pct := 100
			pct, bet = f.openBet(ctx, next.Method)
			row.Price = max(1, numfmt.Round(float64(row.Price)*float64(pct)/100))
		}
		row.Price = boat.ApplyBonus(row.Price, boat.Bonus(info.Level, info.Spot, info.Streak+1, stars)+info.IcePct)
		// 🎲 隨機事件（第 5-1 批，只有手動釣魚）：海獅搶魚要在寫入魚之前改售價
		_, bst, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return "", err
		}
		if event = bst.RollEvent(info.Spot, f.FishingRng); event == boat.EvSeaLion {
			row.Price = boat.SeaLionPrice(row.Price)
		}
		if info.Party != 0 && event == boat.EvTourist { // 組隊的魚要先分帳，觀光客不會來
			event = ""
		}
	}
	if err := saveSession(ctx, t, row); err != nil {
		return "", err
	}
	if res == "landed" { // session_id 唯一：同一次釣魚不會發兩隻魚
		sql, args := db.InsertSQL("farm_fish", []db.Col{db.C("farm_id", farm.ID), db.C("session_id", row.ID),
			db.C("fish_code", row.FishCode), db.C("rarity", row.Rarity), db.C("weight_g", row.WeightG),
			db.C("price", row.Price), db.C("caught_at", now), db.C("party_id", hold.partyID())}, "id")
		var fishID int64
		if err := t.QueryRow(ctx, sql, args...).Scan(&fishID); err != nil {
			return "", err
		}
		if *cup, err = f.cupCatch(ctx, t, farm, row, fishID, now); err != nil { // 週末釣魚大賽（2026-12-04）
			return "", err
		}
		if *boatNote, *eventNote, err = f.boatLanded(ctx, t, farm, info, stars, landedFish{fishID, row}, event, now); err != nil {
			return "", err
		}
		if bet != "" { // 星光的結果放在最前面
			*boatNote = strings.TrimSpace(bet + "\n" + *boatNote)
		}
		var notes []string
		if rescued {
			notes = append(notes, txt(ctx, "🛟 保險扣把魚救回來了！（用掉 1 個）"))
		}
		if info.Trident { // 🪝 三叉鉤
			note, err := f.tridentFish(ctx, t, farm, row, now)
			if err != nil {
				return "", err
			}
			notes = append(notes, note)
		}
		if note, err := f.boatBottle(ctx, t, farm.ID, info.Spot); err != nil { // 🍾 漂流瓶
			return "", err
		} else {
			notes = append(notes, note)
		}
		if note, err := f.dareResult(ctx, t, farm, info, next, stars); err != nil { // 🧓 老漁夫的挑戰
			return "", err
		} else {
			notes = append(notes, note)
		}
		if note, err := f.questCatch(ctx, t, farm, row, info, next.Method, next.Finish, stars, now); err != nil { // 📜 漁會委託（第 8 批）
			return "", err
		} else {
			notes = append(notes, note)
		}
		for _, n := range notes {
			if n != "" {
				*boatNote = strings.TrimSpace(*boatNote + "\n" + n)
			}
		}
		if event == "" && !next.Novice { // 🎲 遭遇（2026-12-28）：這條魚沒有發生隨機事件時才擲
			if err := f.meetEncounter(ctx, t, farm, row, info.Spot, now); err != nil {
				return "", err
			}
		}
		return f.grantFragment(ctx, t, farm, treasure.SourceFish) // 藏寶圖碎片（2026-11-20；自動釣魚機不掉）
	}
	return "", nil
}

// twinFish 學院「雙魚上鉤」（2026-12-11）：多給 1 條一樣的魚。session_id 留空、auto = true（比照自動釣魚機的魚）：
// 不算週末釣魚大賽、不進釣魚排行榜；魚簍滿了就不給。
func (f *FishingService) twinFish(ctx context.Context, t *db.Tx, farm *models.Farm, row *models.FishingSession, now time.Time) (string, error) {
	if !f.academyHit(perksOf(farm).TwinPct) {
		return "", nil
	}
	ok, err := f.extraFish(ctx, t, farm, row, now)
	if err != nil || !ok {
		return "", err
	}
	return txt(ctx, "🐟 雙魚上鉤！多得 1 條一樣的魚。"), nil
}

// extraFish 多給 1 條和這一竿一樣的魚（雙魚上鉤、三叉鉤）；魚簍（組隊時是魚艙）滿了不給（回傳 false）。
func (f *FishingService) extraFish(ctx context.Context, t *db.Tx, farm *models.Farm, row *models.FishingSession, now time.Time) (bool, error) {
	hold, err := sailingHold(ctx, t, readBoatInfo(row.State).Party)
	if err != nil {
		return false, err
	}
	if hold != nil {
		if hold.full() {
			return false, nil
		}
	} else {
		capacity, err := f.fishBasketCapacity(ctx, t, farm)
		if err != nil {
			return false, err
		}
		if n, err := fishrepo.BasketCount(ctx, t, farm.ID); err != nil || n >= capacity {
			return false, err
		}
	}
	err = db.Insert(ctx, t, "farm_fish", db.C("farm_id", farm.ID), db.C("fish_code", row.FishCode), db.C("rarity", row.Rarity),
		db.C("weight_g", row.WeightG), db.C("price", row.Price), db.C("caught_at", now), db.C("auto", true), db.C("party_id", hold.partyID()))
	return err == nil, err
}

// risingEffects 海岸漲潮的稀有度加成（回傳新的 map；不是漲潮時原樣回傳）。
func risingEffects(effects fishing.Effects, tide string) fishing.Effects {
	if tide != fishing.TideRising {
		return effects
	}
	mc := boat.Current().Habits.Method
	out := maps.Clone(effects)
	if out == nil {
		out = fishing.Effects{}
	}
	out["rare_bp"] += mc.RisingRareBP
	out["epic_bp"] += mc.RisingEpicBP
	return out
}

// academyFishEffects 學院・釣魚每級的稀有度加成（回傳新的 map，不改動傳入的效果）。
func academyFishEffects(effects fishing.Effects, p academy.Perks) fishing.Effects {
	if len(p.FishBP) == 0 {
		return effects
	}
	out := maps.Clone(effects)
	if out == nil {
		out = fishing.Effects{}
	}
	for r, bp := range p.FishBP {
		out[r+"_bp"] += bp
	}
	return out
}

// biteEffects 學院「快速上鉤」：和魚餌的上鉤速度相加。
func biteEffects(bait fishing.Effects, p academy.Perks) fishing.Effects {
	if p.BitePct == 0 {
		return bait
	}
	out := maps.Clone(bait)
	if out == nil {
		out = fishing.Effects{}
	}
	out["bite_speed_pct"] += p.BitePct
	return out
}

// castBiteEffects 這一竿的上鉤速度：魚餌、學院，再加上漁船、船上道具、釣法與潮汐、大鍋菜（增益總表也用這裡）。
func castBiteEffects(bait fishing.Effects, p academy.Perks, ship, items, method, stew int) fishing.Effects {
	return withBiteSpeed(biteEffects(bait, p), ship+items+method+stew)
}

// castMethod 這一竿的釣法。新手逐步開放（第 9 批）：買漁船之前不能選釣法，裝假餌就是路亞、其他都是浮釣。
func castMethod(bst boat.State, ship int, baitCode string) string {
	if !boat.NoviceEnabled || ship >= boat.LevelCoast {
		return fishing.MethodOrDefault(bst.Method)
	}
	if fishing.IsLure(baitCode) {
		return fishing.MethodLure
	}
	return fishing.MethodFloat
}

// GiveUpFishing 收竿放棄（已扣的魚餌不退還）。
func (f *FishingService) GiveUpFishing(ctx context.Context, playerID, sessionID int64) (FishingView, error) {
	return f.giveUp(ctx, playerID, sessionID, false)
}

// AskGiveUpFishing 第一次按「收竿放棄」：玩家的設定要確認時不放棄，只回傳目前的畫面（AskGiveUp = true）；
// 關掉確認時和 GiveUpFishing 一樣直接放棄。
func (f *FishingService) AskGiveUpFishing(ctx context.Context, playerID, sessionID int64) (FishingView, error) {
	return f.giveUp(ctx, playerID, sessionID, true)
}

func (f *FishingService) giveUp(ctx context.Context, playerID, sessionID int64, ask bool) (FishingView, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (FishingView, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return FishingView{}, err
		}
		row, err := f.activeForAction(ctx, t, farm, sessionID)
		if err != nil {
			return FishingView{}, err
		}
		if row != nil {
			active, err := expire(ctx, t, row, now)
			if err != nil {
				return FishingView{}, err
			}
			if active != nil && ask {
				prefs, err := settingsTool(ctx, t, farm.ID, fishPrefsTool, false)
				if err != nil {
					return FishingView{}, err
				}
				if giveUpConfirm(prefs) {
					v, err := f.target(ctx, t, farm, row, now)
					v.AskGiveUp = true
					return v, err
				}
			}
			if active != nil {
				if row.State, err = withLast(row.State, "🎣 你收起魚竿，這次先不釣了。"); err != nil {
					return FishingView{}, err
				}
				finish(row, "abandoned", now)
				if err := saveSession(ctx, t, row); err != nil {
					return FishingView{}, err
				}
			}
		}
		return f.target(ctx, t, farm, row, now)
	})
}

// CleanupFishingSessions 把已超過期限仍標記為進行中的 Session 判定為失敗（Bot 啟動時呼叫）；回傳處理筆數。
func (f *FishingService) CleanupFishingSessions(ctx context.Context) (int, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (int, error) {
		rows, err := fishrepo.StaleActiveSessions(ctx, t, now.Add(-grace()), 500)
		if err != nil {
			return 0, err
		}
		for i := range rows {
			if _, err := expire(ctx, t, &rows[i], now); err != nil {
				return 0, err
			}
		}
		return len(rows), nil
	})
}

// ---------- 魚簍與販售 ----------

func (f *FishingService) FishBasket(ctx context.Context, playerID int64) (FishBasket, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (FishBasket, error) {
		farm, auto, err := f.autoFishFarm(ctx, t, playerID)
		if err != nil {
			return FishBasket{}, err
		}
		_, _, settings, err := f.settings(ctx, t)
		if err != nil {
			return FishBasket{}, err
		}
		best, err := fishrepo.BestWeights(ctx, t, farm.ID)
		if err != nil {
			return FishBasket{}, err
		}
		rows, err := fishrepo.Basket(ctx, t, farm.ID)
		if err != nil {
			return FishBasket{}, err
		}
		out := FishBasket{Fish: []BasketFish{}, Capacity: basketCapacity(farm, settings.BasketCapacity),
			Gold: farm.Gold, AutoFish: auto}
		var ok bool
		if out.NextCapacity, out.NextPrice, ok = autofish.NextBasket(farm.FishBasketLevel); ok {
			out.NextCapacity += perksOf(farm).BasketPlus // 學院「大魚簍」另外加
		}
		for _, r := range rows {
			w, ok := best[r.Fish.FishCode]
			out.Fish = append(out.Fish, BasketFish{NewFishView(r.Fish, r.Type), ok && w == r.Fish.WeightG})
			out.TotalValue += r.Fish.Price
		}
		return out, nil
	})
}

// SellFish 販售指定的魚（fishIDs 為 nil 表示全部）。只能賣自己魚簍中尚未賣出的魚。
func (f *FishingService) SellFish(ctx context.Context, playerID int64, fishIDs []int64) (ActionResult, error) {
	if fishIDs != nil {
		if len(fishIDs) == 0 {
			return ActionResult{}, gameerr.Validationf("請選擇要賣的魚。")
		}
		if len(fishIDs) > fishing.SellMaxPerAction {
			return ActionResult{}, gameerr.Validationf("一次最多賣 %d 隻魚。", fishing.SellMaxPerAction)
		}
		for _, id := range fishIDs {
			if id <= 0 {
				return ActionResult{}, gameerr.Validationf("魚的編號不正確。")
			}
		}
		fishIDs = slices.Compact(slices.Sorted(slices.Values(fishIDs)))
	}
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if _, err := f.settleAutoFish(ctx, t, farm); err != nil { // 自動釣魚機先用原本的魚餌、魚簍結算到現在
			return ActionResult{}, err
		}
		rows, err := fishrepo.LockUnsold(ctx, t, farm.ID, fishIDs)
		if err != nil {
			return ActionResult{}, err
		}
		if len(rows) == 0 {
			return ActionResult{}, gameerr.Validationf("魚簍裡沒有可以賣的魚。")
		}
		if fishIDs != nil && len(rows) != len(fishIDs) {
			return ActionResult{}, gameerr.Validationf("有些魚已經賣掉或不在你的魚簍裡，請重新整理後再試。")
		}
		now := f.now()
		total := 0
		ids := make([]int64, len(rows))
		codes := map[string]bool{}
		for i, r := range rows {
			ids[i] = r.ID
			total += r.Price
			codes[r.FishCode] = true
		}
		if _, err := t.Exec(ctx, "UPDATE farm_fish SET sold_at = $2, sold_price = price WHERE id = ANY($1)", ids, now); err != nil {
			return ActionResult{}, err
		}
		farm.Gold += total
		if err := f.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		types, err := fishrepo.ListFishTypes(ctx, t, false)
		if err != nil {
			return ActionResult{}, err
		}
		names := map[string]string{}
		for _, ft := range types {
			if codes[ft.Code] {
				names[ft.Code] = ft.Name
			}
		}
		seen := map[string]bool{}
		var detail []string
		for _, r := range rows {
			n, ok := names[r.FishCode]
			if !ok {
				n = r.FishCode
			}
			if !seen[n] {
				seen[n] = true
				detail = append(detail, n)
			}
		}
		sort.Strings(detail)
		r := rec{Quantity: len(rows), GoldDelta: total}
		if len(codes) == 1 {
			r.ItemCode = rows[0].FishCode
		}
		if len(rows) == 1 {
			price := rows[0].Price
			r.UnitPrice = &price
		}
		if err := f.record(ctx, t, farm, rules.EvFishSell,
			truncRunes(fmt.Sprintf("販售 %d 隻魚（%s），獲得 %d 金幣", len(rows), strings.Join(detail, "、"), total), 200), r); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "💰 賣出 %d 隻魚，獲得 %d 金幣。", len(rows), total), farm.Gold, total, "", len(rows)), nil
	})
}

// ---------- 分享與展示 ----------

// ShareFish 記錄分享並回傳展示用資料。分享不消耗、不轉移魚，也沒有獎勵；只能分享自己魚簍中的魚。
func (f *FishingService) ShareFish(ctx context.Context, playerID, fishID int64) (SharedFish, error) {
	if fishID <= 0 {
		return SharedFish{}, gameerr.Validationf("魚的編號不正確。")
	}
	return inTx(ctx, f.GameService, func(t *db.Tx) (SharedFish, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return SharedFish{}, err
		}
		groupID, err := f.contextGroup(ctx, t, farm)
		if err != nil {
			return SharedFish{}, err
		}
		if groupID == nil {
			return SharedFish{}, gameerr.Validationf("分享魚類需要在你所在的 Discord 伺服器中操作。")
		}
		got, err := fishrepo.GetFarmFish(ctx, t, farm.ID, fishID)
		if err != nil {
			return SharedFish{}, err
		}
		if got == nil || got.Fish.SoldAt != nil || got.Fish.DonatedAt != nil {
			return SharedFish{}, gameerr.NotFoundf("找不到這隻魚（可能已經賣掉了）。")
		}
		now := f.now()
		last, err := fishrepo.LastShareAt(ctx, t, got.Fish.ID)
		if err != nil {
			return SharedFish{}, err
		}
		if last != nil && now.Sub(*last).Seconds() < fishing.ShareCooldownSeconds {
			return SharedFish{}, gameerr.Validationf("剛剛已經分享過這隻魚了，稍等一下再分享。")
		}
		if _, err := fishrepo.AddShare(ctx, t, got.Fish.ID, farm.ID, groupID, now); err != nil {
			return SharedFish{}, err
		}
		flags, err := recordFlags(ctx, t, farm.ID, got.Fish)
		return SharedFish{NewFishView(got.Fish, got.Type), farm.Name, flags}, err
	})
}

// BestFish 魚簍中最珍貴的魚（價值最高，同價取最重）；魚簍是空的時回傳 nil。
func (f *FishingService) BestFish(ctx context.Context, playerID int64) (*FishView, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (*FishView, error) {
		farm, err := f.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		rows, err := fishrepo.Basket(ctx, t, farm.ID)
		if err != nil || len(rows) == 0 {
			return nil, err
		}
		v := NewFishView(rows[0].Fish, rows[0].Type)
		return &v, nil
	})
}

// ---------- 圖鑑與排行榜 ----------

func (f *FishingService) FishCodex(ctx context.Context, playerID int64) (FishCodex, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (FishCodex, error) {
		farm, err := f.farmOf(ctx, t, playerID)
		if err != nil {
			return FishCodex{}, err
		}
		caught, err := fishrepo.Codex(ctx, t, farm.ID)
		if err != nil {
			return FishCodex{}, err
		}
		gear, err := fishrepo.ListGear(ctx, t, false)
		if err != nil {
			return FishCodex{}, err
		}
		gearNames := map[string]string{}
		for _, g := range gear {
			gearNames[g.Code] = g.Name
		}
		types, err := fishrepo.ListFishTypes(ctx, t, false)
		if err != nil {
			return FishCodex{}, err
		}
		out := FishCodex{Entries: []FishCodexEntry{}}
		for _, ft := range types {
			c, ok := caught[ft.Code]
			if !ft.Active && !ok {
				continue
			}
			e := FishCodexEntry{FishTypeView: NewFishTypeView(ft), Caught: ok, BaitNames: []string{}}
			if ok {
				e.Count = c.Count
				w := c.MaxWeightG
				e.BestWeight = &w
				out.Discovered++
			}
			for _, b := range ft.RequiredBaits {
				n, ok := gearNames[b]
				if !ok {
					n = b
				}
				e.BaitNames = append(e.BaitNames, n)
			}
			out.Entries = append(out.Entries, e)
		}
		out.Total = len(out.Entries)
		return out, nil
	})
}

// FishingLeaderboard groupID 為 nil 時是全服排行（所有釣點一起算）。
func (f *FishingService) FishingLeaderboard(ctx context.Context, groupID *int64) (fishrepo.Leaderboard, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (fishrepo.Leaderboard, error) {
		return fishrepo.LeaderboardOf(ctx, t, groupID, 10, -1)
	})
}

// SpotLeaderboard 依釣點分頁的排行榜（2026-12-21 釣魚深化）。spot < 0 時用玩家目前所在的釣點；回傳實際用的釣點。
func (f *FishingService) SpotLeaderboard(ctx context.Context, playerID int64, groupID *int64, spot int) (fishrepo.Leaderboard, int, error) {
	type res struct {
		b    fishrepo.Leaderboard
		spot int
	}
	r, err := inTx(ctx, f.GameService, func(t *db.Tx) (res, error) {
		if spot < 0 || spot > fishing.SpotLegend {
			spot = fishing.SpotCreek
			if farm, err := f.farmOf(ctx, t, playerID); err == nil {
				tool, err := settingsTool(ctx, t, farm.ID, boat.ToolCode, false)
				if err != nil {
					return res{}, err
				}
				spot = boat.Parse(toolSettings(tool)).SpotAt(f.now())
			}
		}
		b, err := fishrepo.LeaderboardOf(ctx, t, groupID, 10, spot)
		return res{b, spot}, err
	})
	return r.b, r.spot, err
}
