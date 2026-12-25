// Package reminder 提醒私訊的判斷規則（Go 版新增，2026-12-04，Migration 0052；設計見專案根目錄的 上線動機五項_流程圖.md #1）。
//
// 純函式：輸入農場的狀態快照與提醒設定，決定這次要提醒哪些事件、下一次什麼時候再檢查。Bot 的 reminderLoop 每分鐘
// 只取 next_check_at 已到的農場，整批查狀態後呼叫 Decide，先把事件標記為已提醒再送私訊（寧可漏發也不重複發）。
//
// 提醒項目：作物成熟、快乾枯、探險隊回來、研究完成、菇床長好、蜂蜜滿了、NPC 新訂單（2026-12-05）、世界 Boss 開始（2026-12-06）、
// 動物競賽開跑前 5 分鐘（有報名或下注的組別，2026-12-10）、學院研究完成與商隊回來（2026-12-11）、釣魚大賽開始。
// 菇床與蜂箱的狀態存在 farm_tools 的 JSON，由服務層算出成熟／存滿的時間後放進 Snapshot（這裡不碰設定）。
package reminder

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"farmgm/i18n"
	"farmgm/internal/clock"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishcup"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/grouporder"
)

const ConfigKey = "reminder"

// 提醒項目。
const (
	KindReady   = "ready"    // 作物成熟
	KindWither  = "wither"   // 快乾枯
	KindExplore = "explore"  // 探險隊回來
	KindLab     = "lab"      // 研究完成
	KindFishcup = "fishcup"  // 釣魚大賽開始
	KindMush    = "mushroom" // 菇床長好
	KindHoney   = "honey"    // 蜂蜜滿了
	KindOrders  = "orders"   // NPC 新訂單（2026-12-05 使用者要求）
	KindBoss    = "boss"     // 世界 Boss 開始（2026-12-06 使用者要求）
	KindRace    = "race"     // 動物競賽開跑前 5 分鐘（2026-12-10 使用者要求；只提醒有報名或下注的組別）
	KindAcademy = "academy"  // 學院研究完成（2026-12-11）
	KindCaravan = "caravan"  // 商隊回來（2026-12-11）
	KindMarket  = "market"   // 玩家市集賣場有商品賣出（2026-12-18）
	KindBoat    = "boat"     // 漁船整備好、可以出航（2026-12-21 釣魚深化）
	KindTide    = "tide"     // 🌊 海岸漲潮了（第 7 批；有漁船的玩家）
	KindCoop    = "coop"     // 群組合作訂單快到期、還沒交齊（2026-12-25）
)

// RaceNotice 動物競賽在開跑前多久提醒。
const RaceNotice = 5 * time.Minute

// Kinds 提醒項目的顯示順序。
var Kinds = []string{KindReady, KindWither, KindExplore, KindLab, KindMush, KindHoney, KindOrders, KindCoop, KindBoss, KindRace, KindAcademy, KindCaravan, KindMarket, KindBoat, KindTide, KindFishcup}

// DefaultKinds 第一次開啟時預設勾選的項目。
var DefaultKinds = []string{KindReady, KindWither, KindExplore}

// KindEmoji、KindNames 顯示用。
var (
	KindEmoji = map[string]string{KindReady: "🌾", KindWither: "🥀", KindExplore: "⛰️", KindLab: "🧪", KindMush: "🍄", KindHoney: "🍯", KindOrders: "🧑‍🌾", KindCoop: "🤝", KindBoss: "🐉", KindRace: "🏇", KindAcademy: "🎓", KindCaravan: "🐫", KindMarket: "🏪", KindBoat: "⛵", KindTide: "🌊", KindFishcup: "🎣"}
	KindNames = map[string]string{KindReady: "作物成熟", KindWither: "作物快乾枯", KindExplore: "探險隊回來",
		KindLab: "研究完成", KindMush: "菇床長好", KindHoney: "蜂蜜滿了", KindOrders: "NPC 新訂單", KindCoop: "合作訂單快到期",
		KindBoss: "世界 Boss 開始", KindRace: "動物競賽開跑", KindAcademy: "學院研究完成", KindCaravan: "商隊回來", KindMarket: "市集成交", KindBoat: "漁船可以出航", KindTide: "海岸漲潮了", KindFishcup: "釣魚大賽開始"}
)

const (
	ReadyDelay   = 30 * time.Minute // 最早成熟的那格熟了 30 分鐘還沒收就提醒（不必等全部成熟）
	WitherNotice = 2 * time.Hour    // 乾枯前 2 小時提醒
	Spread       = 30 * time.Minute // 安靜時段結束時，依農場編號分散在這段時間內送出
	// DefaultQuietStart、DefaultQuietEnd 第一次開啟時的安靜時段（台灣時間 00:00～08:00）
	DefaultQuietStart = 0
	DefaultQuietEnd   = 8
	PauseHours        = 24 // 私訊裡「暫停」按鈕暫停幾小時
)

// Config 目前生效的設定。
type Config struct {
	Enabled     bool
	BatchSize   int           // 每批幾座農場
	MaxPerRound int           // 每一輪最多檢查幾座農場（剩下的下一輪繼續）
	MaxInterval time.Duration // 同一座農場最久多久檢查一次
	MinGap      time.Duration // 兩則私訊的最短間隔（快乾枯、競賽開跑除外）
	DailyMax    int           // 每人每天最多幾則
	Online      time.Duration // 這段時間內有打開面板就不提醒
	RatePerSec  int           // 全 Bot 每秒最多送幾則
}

func defaults() featurecfg.Value {
	return featurecfg.Value{"enabled": 1, "batch_size": 500, "max_per_round": 2_000, "max_interval_minutes": 30,
		"min_gap_minutes": 60, "daily_max": 8, "online_minutes": 10, "rate_per_sec": 10}
}

func parse(raw featurecfg.Value) (*Config, error) {
	c := &Config{}
	var enabled, interval, gap, online int
	for _, f := range []struct {
		key, label string
		low, high  int
		ptr        *int
	}{
		{"enabled", "是否開放", 0, 1, &enabled},
		{"batch_size", "每批幾座農場", 50, 2_000, &c.BatchSize},
		{"max_per_round", "每一輪最多檢查幾座農場", 50, 50_000, &c.MaxPerRound},
		{"max_interval_minutes", "同一座農場最久多久檢查一次（分鐘）", 5, 240, &interval},
		{"min_gap_minutes", "兩則私訊最短間隔（分鐘）", 0, 1_440, &gap},
		{"daily_max", "每人每天最多幾則", 1, 50, &c.DailyMax},
		{"online_minutes", "幾分鐘內有上線就不提醒", 0, 120, &online},
		{"rate_per_sec", "每秒最多送幾則", 1, 40, &c.RatePerSec},
	} {
		v, ok := raw[f.key]
		if !ok { // 之後新增的 key：舊快照沒有時用預設值
			v = defaults()[f.key]
		}
		n, err := featurecfg.IntValue(v, f.label, f.low, f.high)
		if err != nil {
			return nil, err
		}
		*f.ptr = n
	}
	if c.MaxPerRound < c.BatchSize {
		return nil, gameerr.Validationf("每一輪最多檢查的農場數不能少於每批的數量。")
	}
	c.Enabled = enabled == 1
	c.MaxInterval, c.MinGap, c.Online = time.Duration(interval)*time.Minute, time.Duration(gap)*time.Minute, time.Duration(online)*time.Minute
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
	return featurecfg.Value{"enabled": b01(c.Enabled), "batch_size": c.BatchSize, "max_per_round": c.MaxPerRound,
		"max_interval_minutes": int(c.MaxInterval / time.Minute), "min_gap_minutes": int(c.MinGap / time.Minute),
		"daily_max": c.DailyMax, "online_minutes": int(c.Online / time.Minute), "rate_per_sec": c.RatePerSec}, nil
}

var (
	cfgMu      sync.Mutex
	cfgVersion = -1
	cfgCache   *Config
)

// Current 目前生效的設定。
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

// ---------- 勾選項目 ----------

// ParseKinds 逗號分隔的項目（略過不認得的、去掉重複，依 Kinds 排序）。
func ParseKinds(s string) []string {
	var out []string
	for _, k := range Kinds {
		if slices.Contains(strings.Split(s, ","), k) {
			out = append(out, k)
		}
	}
	return out
}

// JoinKinds 存進資料庫的字串。
func JoinKinds(kinds []string) string { return strings.Join(ParseKinds(strings.Join(kinds, ",")), ",") }

// ---------- 判斷 ----------

// Snapshot 判斷需要的農場狀態（Bot 整批查詢後填入）。
type Snapshot struct {
	ReadyAt   []time.Time // 已澆水、還沒收成的作物的成熟時間（含已經乾枯的）
	ExploreAt *time.Time  // 還沒領取的探險回來時間
	LabAt     []time.Time // 還沒領取的研究完成時間
	MushAt    []time.Time // 菇床長好的時間
	HoneyAt   *time.Time  // 蜂箱存滿的時間（沒有蜂箱時 nil）
	OrdersAt  *time.Time  // 打開 NPC 訂單頁會有新訂單的時間（npcorder.State.NewOrdersAt；沒開過訂單頁時 nil）
	BossAt    []time.Time // 看得到的世界 Boss（全服與所在群組、還沒結束也沒暫停）的開始時間
	RaceAt    []time.Time // 有報名或下注、還沒公布的賽跑組別的提醒時間（開跑前 RaceNotice）
	AcademyAt []time.Time // 還沒領取的學院研究完成時間
	CaravanAt []time.Time // 還沒領取的商隊回來時間
	MarketAt  []time.Time // 賣場還沒看過的成交時間（玩家市集，2026-12-18）
	CoopAt    []time.Time // 主群組的合作訂單「快到期」的時間（到期前 NoticeHours 小時，2026-12-25）
	BoatAt    *time.Time  // 下一次可以出航的時間（出航過才有；boat.State.NextTripAt）
	Coast     bool        // 有漁船、可以去海岸（漲潮提醒，第 7 批）
	LastSeen  *time.Time  // 上次打開面板的時間
}

// State 提醒設定與發送紀錄（farm_reminders 的一列）。
type State struct {
	FarmID      int64
	Kinds       []string
	QuietStart  *int // 台灣時間的小時；nil = 不設安靜時段
	QuietEnd    *int
	PausedUntil *time.Time
	LastDM      *time.Time
	DMDay       string // 台灣日期 YYYY-MM-DD
	DMCount     int
	Sent        map[string]string // 項目 → 已提醒過的事件鍵
}

// Event 一件要提醒的事。
type Event struct {
	Kind string
	Key  string    // 事件鍵：同一件事只提醒一次
	At   time.Time // 事件發生的時間（顯示用）
	N    int       // 數量（成熟的格數等）
}

// Decision 這一次的結果。Send 不是空的時，呼叫端要把 Sent、LastDM、DMDay、DMCount 寫回再送私訊。
type Decision struct {
	Send    []Event
	Sent    map[string]string
	Next    time.Time
	DMDay   string
	DMCount int
}

func key(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }

// Day 台灣日期。
func Day(t time.Time) string { return t.In(clock.TaipeiTZ).Format("2006-01-02") }

// InQuiet now 是否在安靜時段 [start, end)（可以跨午夜）。
func InQuiet(start, end *int, now time.Time) bool {
	if start == nil || end == nil || *start == *end {
		return false
	}
	h := now.In(clock.TaipeiTZ).Hour()
	if *start < *end {
		return *start <= h && h < *end
	}
	return h >= *start || h < *end
}

// quietEnd 安靜時段結束的時間（now 必須在安靜時段內），再依農場編號分散在 Spread 內。
func quietEnd(end int, farmID int64, now time.Time) time.Time {
	local := now.In(clock.TaipeiTZ)
	t := time.Date(local.Year(), local.Month(), local.Day(), end, 0, 0, 0, clock.TaipeiTZ)
	if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	return t.Add(time.Duration(farmID%int64(Spread/time.Minute)) * time.Minute)
}

// candidates 所有勾選、現在成立的事件（還沒過濾已提醒過的），以及下一件可能發生的時間（zero = 沒有）。
func candidates(kinds []string, s Snapshot, now time.Time) ([]Event, time.Time) {
	var out []Event
	var next time.Time
	soon := func(t time.Time) {
		if t.After(now) && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	wither := time.Duration(balance.WitherSeconds) * time.Second
	var alive []time.Time // 還沒乾枯的作物
	for _, r := range s.ReadyAt {
		if now.Before(r.Add(wither)) {
			alive = append(alive, r)
		}
	}
	slices.SortFunc(alive, func(a, b time.Time) int { return a.Compare(b) })
	if len(alive) > 0 {
		first, last := alive[0], alive[len(alive)-1]
		if slices.Contains(kinds, KindReady) {
			ready := 0
			for _, r := range alive {
				if !r.After(now) {
					ready++
				}
			}
			if !last.After(now) || !now.Before(first.Add(ReadyDelay)) { // 全部熟了，或最早的熟了 30 分鐘
				out = append(out, Event{KindReady, key(first), first, ready})
			} else {
				soon(last)
				soon(first.Add(ReadyDelay))
			}
		}
		if slices.Contains(kinds, KindWither) {
			at := first.Add(wither - WitherNotice)
			if !now.Before(at) {
				n := 0
				for _, r := range alive {
					if !now.Before(r.Add(wither - WitherNotice)) {
						n++
					}
				}
				out = append(out, Event{KindWither, key(first), first.Add(wither), n})
			} else {
				soon(at)
			}
		}
	}
	if e := s.ExploreAt; e != nil && slices.Contains(kinds, KindExplore) {
		if !e.After(now) {
			out = append(out, Event{KindExplore, key(*e), *e, 1})
		} else {
			soon(*e)
		}
	}
	// 研究、菇床、世界 Boss：有幾項已經完成（事件鍵 = 最晚完成的那一項，又有新的完成時會再提醒）
	for _, x := range []struct {
		kind  string
		times []time.Time
	}{{KindLab, s.LabAt}, {KindMush, s.MushAt}, {KindBoss, s.BossAt}, {KindRace, s.RaceAt},
		{KindAcademy, s.AcademyAt}, {KindCaravan, s.CaravanAt}, {KindMarket, s.MarketAt}, {KindCoop, s.CoopAt}} {
		if !slices.Contains(kinds, x.kind) {
			continue
		}
		var done []time.Time
		for _, r := range x.times {
			if r.After(now) {
				soon(r)
			} else {
				done = append(done, r)
			}
		}
		if len(done) > 0 {
			latest := slices.MaxFunc(done, func(a, b time.Time) int { return a.Compare(b) })
			out = append(out, Event{x.kind, key(latest), latest, len(done)})
		}
	}
	for _, x := range []struct {
		kind string
		at   *time.Time
	}{{KindHoney, s.HoneyAt}, {KindOrders, s.OrdersAt}, {KindBoat, s.BoatAt}} {
		if h := x.at; h != nil && slices.Contains(kinds, x.kind) {
			if !h.After(now) {
				out = append(out, Event{x.kind, key(*h), *h, 1})
			} else {
				soon(*h)
			}
		}
	}
	if slices.Contains(kinds, KindTide) && s.Coast { // 🌊 漲潮：每次漲潮提醒一次
		if tide, end := fishing.TideAt(now); tide == fishing.TideRising {
			start := end.Add(-fishing.TideHours * time.Hour)
			out = append(out, Event{KindTide, key(start), start, 1})
		} else {
			soon(fishing.NextRising(now))
		}
	}
	if slices.Contains(kinds, KindFishcup) && fishcup.Current().Enabled {
		if fishcup.Running(now) {
			w := fishcup.WeekStart(now)
			out = append(out, Event{KindFishcup, fishcup.WeekKey(w), w, 1})
		} else {
			soon(fishcup.NextStart(now))
		}
	}
	return out, next
}

// Decide 這一次要提醒哪些事件，以及下一次檢查的時間。
func Decide(cfg *Config, st State, s Snapshot, now time.Time) Decision {
	d := Decision{Sent: map[string]string{}, DMDay: st.DMDay, DMCount: st.DMCount}
	events, next := candidates(st.Kinds, s, now)
	// 已提醒過的事件鍵只保留目前還成立的（事件結束後清掉，下一次同一個鍵也不會重複）
	var fresh []Event
	for _, e := range events {
		if st.Sent[e.Kind] == e.Key {
			d.Sent[e.Kind] = e.Key
			continue
		}
		fresh = append(fresh, e)
	}
	limit := now.Add(cfg.MaxInterval)
	if next.IsZero() || next.After(limit) {
		next = limit
	}
	d.Next = next
	defer func() { // 至少 1 分鐘後再檢查
		if d.Next.Before(now.Add(time.Minute)) {
			d.Next = now.Add(time.Minute)
		}
	}()
	if len(fresh) == 0 {
		return d
	}
	keep := func() Decision { // 這次不送：事件保持「還沒提醒」，晚點再看
		for _, e := range fresh {
			delete(d.Sent, e.Kind)
		}
		return d
	}
	if st.PausedUntil != nil && now.Before(*st.PausedUntil) {
		d.Next = *st.PausedUntil
		return keep()
	}
	if cfg.Online > 0 && s.LastSeen != nil && now.Sub(*s.LastSeen) < cfg.Online { // 人就在線上：當作已經看到，不提醒
		for _, e := range fresh {
			d.Sent[e.Kind] = e.Key
		}
		return d
	}
	if InQuiet(st.QuietStart, st.QuietEnd, now) {
		d.Next = quietEnd(*st.QuietEnd, st.FarmID, now)
		return keep()
	}
	today := Day(now)
	if d.DMDay != today {
		d.DMDay, d.DMCount = today, 0
	}
	if d.DMCount >= cfg.DailyMax {
		local := now.In(clock.TaipeiTZ)
		d.Next = time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, clock.TaipeiTZ).Add(
			time.Duration(st.FarmID%int64(Spread/time.Minute)) * time.Minute)
		return keep()
	}
	// 快乾枯與競賽開跑有時效，不受最短間隔限制（2026-12-10：賽跑晚送就過了開跑時間）
	urgent := slices.ContainsFunc(fresh, func(e Event) bool { return e.Kind == KindWither || e.Kind == KindRace })
	if st.LastDM != nil && !urgent && now.Before(st.LastDM.Add(cfg.MinGap)) {
		d.Next = st.LastDM.Add(cfg.MinGap)
		return keep()
	}
	for _, e := range fresh {
		d.Sent[e.Kind] = e.Key
	}
	d.Send = fresh
	d.DMCount++
	return d
}

// Text 一件事件的說明（依 lang 翻譯：先翻譯格式字串再代入數字）。
func Text(lang string, e Event) string {
	switch e.Kind {
	case KindReady:
		return i18n.Sprintf(lang, "🌾 有 %d 格作物成熟了，快回來收成（成熟 1 小時內收成有新鮮加成）", e.N)
	case KindWither:
		return i18n.Sprintf(lang, "🥀 有 %d 格作物再 2 小時內就會乾枯！", e.N)
	case KindExplore:
		return i18n.Text(lang, "⛰️ 探險隊回來了，可以領取獎勵")
	case KindLab:
		return i18n.Sprintf(lang, "🧪 種子實驗室有 %d 項研究完成了", e.N)
	case KindMush:
		return i18n.Sprintf(lang, "🍄 地下菇房有 %d 個菇床長好了，可以收成", e.N)
	case KindHoney:
		return i18n.Text(lang, "🍯 蜂箱的蜂蜜存滿了，再不收就不會再產了")
	case KindOrders:
		return i18n.Text(lang, "🧑‍🌾 有新的 NPC 訂單上門了，打開「NPC 訂單」看看客人要什麼")
	case KindCoop:
		return i18n.Sprintf(lang, "🤝 群組合作訂單不到 %d 小時就到期，還沒交齊！到「🤝 群組合作訂單」幫忙補上", grouporder.NoticeHours)
	case KindBoss:
		return i18n.Text(lang, "🐉 世界 Boss 出現了！到「🐉 世界 Boss」捐獻物資，一起討伐")
	case KindRace:
		if e.N > 1 {
			return i18n.Sprintf(lang, "🏇 你報名或下注的 %d 組動物競賽快開跑了！", e.N)
		}
		return i18n.Text(lang, "🏇 你報名或下注的動物競賽再 5 分鐘就要開跑了！")
	case KindAcademy:
		return i18n.Text(lang, "🎓 農業學院的研究完成了，領取後才會生效，也才能開始下一項研究")
	case KindCaravan:
		return i18n.Sprintf(lang, "🐫 有 %d 支商隊回來了，可以領取獎勵", e.N)
	case KindMarket:
		return i18n.Sprintf(lang, "🏪 玩家市集有 %d 筆新成交（賣出的商品、收購單收到的東西），到「🏪 玩家市集」看看", e.N)
	case KindBoat:
		return i18n.Text(lang, "⛵ 漁船整備好了，可以出航到外海、深海了")
	case KindTide:
		return i18n.Text(lang, "🌊 海岸漲潮了！接下來 3 小時稀有、史詩魚比較多，漲潮魚也更常出現")
	case KindFishcup:
		return i18n.Text(lang, "🎣 週末釣魚大賽開始了！")
	}
	return ""
}

func init() {
	featurecfg.Register(ConfigKey, "提醒私訊", defaults, ValidateConfig)
}
