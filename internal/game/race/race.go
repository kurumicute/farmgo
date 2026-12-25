// Package race 動物競賽（Go 版新增，2026-12-10，Migration 0055；設計見專案根目錄「金幣回收第三波_新玩法四項_流程圖.md」第 2 節）。
//
// 純規則，不碰資料庫：
//   - race.go：設定（管理網站「新功能設定」的 race，featurecfg key = ConfigKey）。
//   - racer.go：選手的種類、能力、潛力、訓練費、狀態、裝備。
//   - schedule.go：一期的時間點、各組的開跑與公布時間。
//   - odds.go：實力分數、勝率（保底勝率）、進前三機率、照勝率抽名次、分組。
//   - payout.go：派彩（押中前三名一定拿回比本金多）、下注當下的檢查與最多可押金額。
//   - script.go、events.go、commentary.go：直播劇本（名次不變，過程一步一步演出）、57 個事件、旁白與畫面文字。
package race

import (
	"strings"
	"sync"
	"unicode/utf8"

	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/gameerr"
)

const (
	ConfigKey = "race"
	BadgeCode = "race_champion" // 冠軍名牌（cosmetics.Badges）

	// IntroSeconds 開跑前多久在官方頻道發出直播訊息（入場介紹）。
	IntroSeconds = 60
	// Ticks 直播的回合數：第 0 回合出閘、第 1～16 回合比賽中、第 Ticks 回合衝線；之後一回合判定、再一回合公布。
	Ticks = 17
	// RevealTicks 從出閘到公布經過幾個回合（衝線 → 判定 → 公布）。
	RevealTicks = Ticks + 2
	// LaneLimit 一組最多幾隻（資料庫 lane 與畫面的編號 ①～⑫）。
	LaneLimit = 12
)

// Config 目前生效的設定。
type Config struct {
	Enabled  bool
	MinLevel int // 農場幾級以上可以養選手、下注

	// 賽程
	CycleDays       int // 一期幾天
	EntryCloseHours int // 期初後幾小時報名截止
	RaceHour        int // 最後一天幾點開跑（台灣時間）
	HeatGapMinutes  int // 各組間隔
	TickSeconds     int // 直播每回合秒數
	BetCloseMinutes int // 開跑前幾分鐘停止下注

	// 選手
	RacerPrice  int
	RenamePrice int
	TrainBase   int // 訓練費 = TrainBase × (1 + TrainGrowthBP/10000)^(能力合計)；預設 500 → 250（2026-12-10 使用者要求訓練費少 50%）
	TrainGrowth int // 萬分比
	TrainFree   int // 每天前幾次照原價，之後每次 ×2
	GearPrice   int
	GearUses    int
	GearPct     int // 裝備加成 %
	FeedGain    int // 每個作物加多少狀態
	FeedMax     int // 一次最多餵幾個
	DecayPerDay int // 狀態每天自然下降
	RetireRaces int // 跑幾場退休
	LegacyPct   int // 每隻跑滿退休的選手，讓下一隻的潛力 +LegacyPct
	LegacyMax   int

	// 報名與分組
	EntryFee     int
	EntryFundPct int // 報名費放進保底基金的比例（其餘銷毀）
	HeatMin      int
	NPCFill      int // 報名不夠時每組用 NPC 選手補到幾隻（2026-12-25；0 = 不補）
	HeatMax      int
	StylePct     int // 跑法與距離相合時的實力加成 %

	// 勝率
	FloorCapBP    int // 保底勝率上限（萬分比）
	FloorRatioPct int // 保底勝率 = 平均勝率 × FloorRatioPct%

	// 下注與派彩
	BetMin       int
	BetMaxPerMet int // 每人每一期合計最多押多少
	CutPct       int // 抽成
	CutBurnPct   int // 抽成裡銷毀的比例（其餘進保底基金）
	MinMult      [3]int
	Weights      [3]int
	FundCap      int

	// 2026-12-10 使用者要求：管理網站「🏇 動物競賽」分頁可以調整的其他數值（預設值等於原本寫死的常數）
	AutoSchedule   bool   // 自動排程：每 CycleDays 天自動開一期；關閉時只有管理員排的期別
	PlanAhead      int    // 自動排程預先排好幾期（含目前這一期；排好的期別可以在管理網站修改或取消）
	PotentialMin   int    // 買選手時每項潛力的隨機範圍
	PotentialMax   int    //
	PotentialLimit int    // 潛力上限（含傳承加成；資料庫 CHECK 到 200）
	TrainGainMin   int    // 一次訓練增加的能力
	TrainGainMax   int    //
	ConditionLow   int    // 狀態 0 時的實力係數 %
	ConditionHigh  int    // 狀態 100 時的實力係數 %
	PonySunnyPct   int    // 小馬晴天加成 %
	PigLongPct     int    // 賽豬長距離加成 %
	DuckRainyPct   int    // 賽鴨雨天加成 %
	Tickets        [3]int // 第 1／2／3 名得到的訓練券
	NewCondition   int    // 新選手的初始狀態
	Prizes5        [3]int // 名次獎金：同組 5 隻時第 1／2／3 名的金幣（2026-12-10 使用者要求）
	Prizes10       [3]int // 同組 10 隻時；其他隻數依這兩點照比例算（Prize）

	// 官方頻道直播（字串，先留空）
	BroadcastChannelID string
	OfficialInviteURL  string
}

var intFields = []struct {
	key, label string
	low, high  int
	def        int
	get        func(c *Config) *int
}{
	{"min_level", "開放等級（養選手、下注）", 1, 100, 3, func(c *Config) *int { return &c.MinLevel }},
	{"cycle_days", "一期幾天", 1, 7, 3, func(c *Config) *int { return &c.CycleDays }},
	{"entry_close_hours", "期初後幾小時報名截止", 1, 160, 36, func(c *Config) *int { return &c.EntryCloseHours }},
	{"race_hour", "最後一天幾點開跑", 0, 23, 21, func(c *Config) *int { return &c.RaceHour }},
	{"heat_gap_minutes", "各組間隔（分鐘）", 3, 60, 5, func(c *Config) *int { return &c.HeatGapMinutes }},
	{"tick_seconds", "直播每回合秒數", 5, 30, 10, func(c *Config) *int { return &c.TickSeconds }},
	{"bet_close_minutes", "開跑前幾分鐘停止下注", 5, 720, 60, func(c *Config) *int { return &c.BetCloseMinutes }},
	{"prize5_1", "名次獎金：同組 5 隻時第 1 名", 0, 100_000_000, 30_000, func(c *Config) *int { return &c.Prizes5[0] }},
	{"prize5_2", "名次獎金：同組 5 隻時第 2 名", 0, 100_000_000, 20_000, func(c *Config) *int { return &c.Prizes5[1] }},
	{"prize5_3", "名次獎金：同組 5 隻時第 3 名", 0, 100_000_000, 10_000, func(c *Config) *int { return &c.Prizes5[2] }},
	{"prize10_1", "名次獎金：同組 10 隻時第 1 名", 0, 100_000_000, 100_000, func(c *Config) *int { return &c.Prizes10[0] }},
	{"prize10_2", "名次獎金：同組 10 隻時第 2 名", 0, 100_000_000, 60_000, func(c *Config) *int { return &c.Prizes10[1] }},
	{"prize10_3", "名次獎金：同組 10 隻時第 3 名", 0, 100_000_000, 30_000, func(c *Config) *int { return &c.Prizes10[2] }},
	{"plan_ahead", "自動排程預先排好幾期（含目前這一期）", 1, 10, 3, func(c *Config) *int { return &c.PlanAhead }},
	{"racer_price", "選手價格", 1, 10_000_000, 20_000, func(c *Config) *int { return &c.RacerPrice }},
	{"rename_price", "改名費", 0, 1_000_000, 1_000, func(c *Config) *int { return &c.RenamePrice }},
	{"train_base", "訓練基本費", 1, 1_000_000, 250, func(c *Config) *int { return &c.TrainBase }},
	{"train_growth_bp", "訓練費每點能力的倍率（萬分比）", 0, 5_000, 600, func(c *Config) *int { return &c.TrainGrowth }},
	{"train_free", "每天前幾次訓練照原價", 0, 20, 3, func(c *Config) *int { return &c.TrainFree }},
	{"gear_price", "裝備價格", 1, 10_000_000, 10_000, func(c *Config) *int { return &c.GearPrice }},
	{"gear_uses", "裝備可以用幾場", 1, 50, 5, func(c *Config) *int { return &c.GearUses }},
	{"gear_pct", "裝備加成 %", 0, 50, 5, func(c *Config) *int { return &c.GearPct }},
	{"feed_gain", "每個作物加多少狀態", 1, 100, 5, func(c *Config) *int { return &c.FeedGain }},
	{"feed_max", "一次最多餵幾個作物", 1, 100, 20, func(c *Config) *int { return &c.FeedMax }},
	{"decay_per_day", "狀態每天下降", 0, 100, 10, func(c *Config) *int { return &c.DecayPerDay }},
	{"retire_races", "跑幾場退休", 1, 200, 20, func(c *Config) *int { return &c.RetireRaces }},
	{"legacy_pct", "退休選手讓下一隻潛力增加", 0, 50, 5, func(c *Config) *int { return &c.LegacyPct }},
	{"legacy_max", "潛力增加的上限", 0, 100, 15, func(c *Config) *int { return &c.LegacyMax }},
	{"entry_fee", "報名費", 0, 10_000_000, 3_000, func(c *Config) *int { return &c.EntryFee }},
	{"entry_fund_pct", "報名費放進保底基金的 %", 0, 100, 50, func(c *Config) *int { return &c.EntryFundPct }},
	{"heat_min", "每組最少幾隻（也是開賽門檻）", 2, 8, 5, func(c *Config) *int { return &c.HeatMin }},
	{"heat_max", "每組最多幾隻", 2, LaneLimit - 1, 8, func(c *Config) *int { return &c.HeatMax }},
	{"npc_fill", "報名不夠時每組用 NPC 選手補到幾隻（0 = 不補，不足開賽門檻就取消）", 0, LaneLimit - 1, 6, func(c *Config) *int { return &c.NPCFill }},
	{"style_pct", "跑法相合的實力加成 %", 0, 50, 5, func(c *Config) *int { return &c.StylePct }},
	{"floor_cap_bp", "保底勝率上限（萬分比）", 0, 5_000, 1_000, func(c *Config) *int { return &c.FloorCapBP }},
	{"floor_ratio_pct", "保底勝率 = 平均勝率的 %", 0, 100, 50, func(c *Config) *int { return &c.FloorRatioPct }},
	{"bet_min", "最少押多少", 100, 1_000_000, 100, func(c *Config) *int { return &c.BetMin }},
	{"bet_max_per_meet", "每人每期最多押多少", 100, 1_000_000_000, 100_000, func(c *Config) *int { return &c.BetMaxPerMet }},
	{"cut_pct", "下注抽成 %", 1, 50, 10, func(c *Config) *int { return &c.CutPct }},
	{"cut_burn_pct", "抽成裡銷毀的 %（其餘進保底基金）", 0, 100, 50, func(c *Config) *int { return &c.CutBurnPct }},
	{"min_mult_1", "第 1 名保底倍數（%）", 101, 1_000, 130, func(c *Config) *int { return &c.MinMult[0] }},
	{"min_mult_2", "第 2 名保底倍數（%）", 101, 1_000, 115, func(c *Config) *int { return &c.MinMult[1] }},
	{"min_mult_3", "第 3 名保底倍數（%）", 101, 1_000, 105, func(c *Config) *int { return &c.MinMult[2] }},
	{"weight_1", "第 1 名分紅權重", 1, 100, 3, func(c *Config) *int { return &c.Weights[0] }},
	{"weight_2", "第 2 名分紅權重", 1, 100, 2, func(c *Config) *int { return &c.Weights[1] }},
	{"weight_3", "第 3 名分紅權重", 1, 100, 1, func(c *Config) *int { return &c.Weights[2] }},
	{"fund_cap", "保底基金上限", 0, 1_000_000_000, 1_000_000, func(c *Config) *int { return &c.FundCap }},
	// 2026-12-10：原本寫死的數值
	{"potential_min", "潛力最低", 1, PotentialCap, 60, func(c *Config) *int { return &c.PotentialMin }},
	{"potential_max", "潛力最高", 1, PotentialCap, 100, func(c *Config) *int { return &c.PotentialMax }},
	{"potential_limit", "潛力上限（含傳承加成）", 1, PotentialCap, 150, func(c *Config) *int { return &c.PotentialLimit }},
	{"train_gain_min", "每次訓練最少加幾點", 1, 50, 1, func(c *Config) *int { return &c.TrainGainMin }},
	{"train_gain_max", "每次訓練最多加幾點", 1, 50, 3, func(c *Config) *int { return &c.TrainGainMax }},
	{"condition_low_pct", "狀態 0 時的實力 %", 10, 100, 80, func(c *Config) *int { return &c.ConditionLow }},
	{"condition_high_pct", "狀態 100 時的實力 %", 100, 300, 120, func(c *Config) *int { return &c.ConditionHigh }},
	{"pony_sunny_pct", "小馬晴天加成 %", 0, 100, 5, func(c *Config) *int { return &c.PonySunnyPct }},
	{"pig_long_pct", "賽豬長距離加成 %", 0, 100, 5, func(c *Config) *int { return &c.PigLongPct }},
	{"duck_rainy_pct", "賽鴨雨天加成 %", 0, 100, 10, func(c *Config) *int { return &c.DuckRainyPct }},
	{"ticket_1", "第 1 名得到的訓練券", 0, 50, 3, func(c *Config) *int { return &c.Tickets[0] }},
	{"ticket_2", "第 2 名得到的訓練券", 0, 50, 2, func(c *Config) *int { return &c.Tickets[1] }},
	{"ticket_3", "第 3 名得到的訓練券", 0, 50, 1, func(c *Config) *int { return &c.Tickets[2] }},
	{"new_condition", "新選手的初始狀態", 0, 100, 50, func(c *Config) *int { return &c.NewCondition }},
}

func defaults() featurecfg.Value {
	v := featurecfg.Value{"enabled": 1, "auto_schedule": 1, "broadcast_channel_id": "", "official_invite_url": ""}
	for _, f := range intFields {
		v[f.key] = f.def
	}
	return v
}

// ValidChannelID 空字串（不直播）或 Discord 的數字 ID。
func ValidChannelID(s string) bool {
	if s == "" {
		return true
	}
	if len(s) < 15 || len(s) > 21 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ValidInviteURL 空字串或 Discord 邀請連結（https://discord.gg/… 或 https://discord.com/invite/…）。
func ValidInviteURL(s string) bool {
	if s == "" {
		return true
	}
	if utf8.RuneCountInString(s) > 100 || strings.ContainsAny(s, " \t\r\n<>\"'`") {
		return false
	}
	for _, prefix := range []string{"https://discord.gg/", "https://discord.com/invite/"} {
		if rest, ok := strings.CutPrefix(s, prefix); ok && rest != "" && !strings.Contains(rest, "/") {
			return true
		}
	}
	return false
}

func stringField(raw featurecfg.Value, key string) (string, bool) {
	v, ok := raw[key]
	if !ok || v == nil {
		return "", true
	}
	s, ok := v.(string)
	return strings.TrimSpace(s), ok
}

func parse(raw featurecfg.Value) (*Config, error) {
	c := &Config{}
	flag := func(key, label string) (bool, error) {
		v, ok := raw[key]
		if !ok { // 舊快照沒有這個 key：預設開啟
			return true, nil
		}
		n, err := featurecfg.IntValue(v, label, 0, 1)
		return n == 1, err
	}
	var err error
	if c.Enabled, err = flag("enabled", "是否開放"); err != nil {
		return nil, err
	}
	if c.AutoSchedule, err = flag("auto_schedule", "自動排程"); err != nil {
		return nil, err
	}
	for _, f := range intFields {
		v, ok := raw[f.key]
		if !ok { // 之後新增的 key：舊快照沒有時用預設值
			v = f.def
		}
		n, err := featurecfg.IntValue(v, f.label, f.low, f.high)
		if err != nil {
			return nil, err
		}
		*f.get(c) = n
	}
	var ok bool
	if c.BroadcastChannelID, ok = stringField(raw, "broadcast_channel_id"); !ok || !ValidChannelID(c.BroadcastChannelID) {
		return nil, gameerr.Validationf("官方直播頻道 ID 要留空，或是 Discord 的數字 ID。")
	}
	if c.OfficialInviteURL, ok = stringField(raw, "official_invite_url"); !ok || !ValidInviteURL(c.OfficialInviteURL) {
		return nil, gameerr.Validationf("官方群組邀請連結要留空，或是 https://discord.gg/ 開頭的網址。")
	}
	switch {
	case c.HeatMin > c.HeatMax:
		return nil, gameerr.Validationf("每組最少隻數不能大於最多隻數。")
	case c.MinMult[0] < c.MinMult[1] || c.MinMult[1] < c.MinMult[2]:
		return nil, gameerr.Validationf("保底倍數要依名次遞減（第 1 名 ≥ 第 2 名 ≥ 第 3 名）。")
	case c.Weights[0] < c.Weights[1] || c.Weights[1] < c.Weights[2]:
		return nil, gameerr.Validationf("分紅權重要依名次遞減（第 1 名 ≥ 第 2 名 ≥ 第 3 名）。")
	case c.BetMin > c.BetMaxPerMet:
		return nil, gameerr.Validationf("最少押注不能大於每人每期上限。")
	case c.PotentialMin > c.PotentialMax || c.PotentialMax > c.PotentialLimit:
		return nil, gameerr.Validationf("潛力要符合：最低 ≤ 最高 ≤ 上限。")
	case c.TrainGainMin > c.TrainGainMax:
		return nil, gameerr.Validationf("每次訓練最少加的點數不能大於最多加的點數。")
	case c.HeatGapMinutes*60 < IntroSeconds+RevealTicks*c.TickSeconds+30:
		return nil, gameerr.Validationf("各組間隔太短：每組直播需要約 %d 秒（入場 %d 秒＋%d 回合 × %d 秒），間隔至少要再多 30 秒。",
			IntroSeconds+RevealTicks*c.TickSeconds, IntroSeconds, RevealTicks, c.TickSeconds)
	}
	raceOffset := ((c.CycleDays-1)*24 + c.RaceHour) * 60
	if c.EntryCloseHours*60+60 > raceOffset-c.BetCloseMinutes {
		return nil, gameerr.Validationf("時間排不下：報名截止後至少要有 1 小時可以下注，而且要在停止下注之前（一期 %d 天、最後一天 %d 點開跑）。",
			c.CycleDays, c.RaceHour)
	}
	return c, nil
}

func b01(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ValidateConfig 驗證並正規化設定。
func ValidateConfig(raw featurecfg.Value) (featurecfg.Value, error) {
	c, err := parse(raw)
	if err != nil {
		return nil, err
	}
	out := featurecfg.Value{"enabled": b01(c.Enabled), "auto_schedule": b01(c.AutoSchedule), "broadcast_channel_id": c.BroadcastChannelID,
		"official_invite_url": c.OfficialInviteURL}
	for _, f := range intFields {
		out[f.key] = *f.get(c)
	}
	return out, nil
}

var (
	cfgMu      sync.Mutex
	cfgVersion = -1
	cfgCache   *Config
)

// Current 目前生效的設定（呼叫端不可修改）。
func Current() *Config {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if v := featurecfg.Version(); cfgCache == nil || cfgVersion != v {
		c, err := parse(featurecfg.Get(ConfigKey))
		if err != nil {
			c, _ = parse(defaults())
		}
		cfgCache, cfgVersion = c, v
	}
	return cfgCache
}

func init() {
	featurecfg.Register(ConfigKey, "動物競賽", defaults, ValidateConfig)
}
