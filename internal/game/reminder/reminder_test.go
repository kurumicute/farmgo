package reminder

import (
	"strings"
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/featurecfg"
)

func cfg(t *testing.T) *Config {
	c, err := parse(defaults())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// 2026-12-03（週四）台灣時間 12:00：不是釣魚大賽期間、不在預設安靜時段
var noon = time.Date(2026, 12, 3, 12, 0, 0, 0, clock.TaipeiTZ)

func st(kinds ...string) State {
	return State{FarmID: 7, Kinds: kinds, Sent: map[string]string{}}
}

func TestReady(t *testing.T) {
	c := cfg(t)
	s := Snapshot{ReadyAt: []time.Time{noon.Add(-10 * time.Minute), noon.Add(time.Hour)}}
	d := Decide(c, st(KindReady), s, noon)
	if len(d.Send) != 0 || !d.Next.Equal(noon.Add(20*time.Minute)) {
		t.Fatal("最早的熟了 10 分鐘、還有一格沒熟：20 分鐘後再看", d)
	}
	d = Decide(c, st(KindReady), s, noon.Add(20*time.Minute))
	if len(d.Send) != 1 || d.Send[0].N != 1 || d.Sent[KindReady] == "" {
		t.Fatal("熟了 30 分鐘就提醒", d)
	}
	// 同一件事只提醒一次
	again := st(KindReady)
	again.Sent = d.Sent
	if d2 := Decide(c, again, s, noon.Add(25*time.Minute)); len(d2.Send) != 0 || d2.Sent[KindReady] == "" {
		t.Fatal("已提醒過", d2)
	}
	// 全部熟了就馬上提醒
	all := Snapshot{ReadyAt: []time.Time{noon.Add(-time.Minute)}}
	if d := Decide(c, st(KindReady), all, noon); len(d.Send) != 1 {
		t.Fatal(d)
	}
	// 沒勾選就不提醒
	if d := Decide(c, st(KindExplore), all, noon); len(d.Send) != 0 {
		t.Fatal(d)
	}
}

func TestWither(t *testing.T) {
	c := cfg(t)
	ready := noon.Add(-15 * time.Hour)                                    // 16 小時乾枯：剩 1 小時
	s := Snapshot{ReadyAt: []time.Time{ready, noon.Add(-17 * time.Hour)}} // 第二格已經乾枯，不算
	d := Decide(c, st(KindWither), s, noon)
	if len(d.Send) != 1 || d.Send[0].N != 1 {
		t.Fatal(d)
	}
	// 快乾枯不受最短間隔限制
	gap := st(KindWither)
	last := noon.Add(-time.Minute)
	gap.LastDM = &last
	if d := Decide(c, gap, s, noon); len(d.Send) != 1 {
		t.Fatal("快乾枯不受最短間隔限制", d)
	}
	gap.Kinds = []string{KindReady}
	if d := Decide(c, gap, s, noon); len(d.Send) != 0 || !d.Next.Equal(last.Add(time.Hour)) {
		t.Fatal("一般提醒要等最短間隔", d)
	}
}

func TestQuietOnlinePauseLimit(t *testing.T) {
	c := cfg(t)
	back := noon.Add(-time.Hour)
	s := Snapshot{ExploreAt: &back}
	// 安靜時段 00–08：延到 08:00 後，依農場編號分散（7 號 → 08:07）
	q := st(KindExplore)
	zero, eight := 0, 8
	q.QuietStart, q.QuietEnd = &zero, &eight
	night := time.Date(2026, 12, 3, 2, 0, 0, 0, clock.TaipeiTZ)
	early := night.Add(-time.Hour)
	if d := Decide(c, q, Snapshot{ExploreAt: &early}, night); len(d.Send) != 0 || !d.Next.Equal(time.Date(2026, 12, 3, 8, 7, 0, 0, clock.TaipeiTZ)) {
		t.Fatal("安靜時段", d)
	}
	if !InQuiet(ptr(22), ptr(6), time.Date(2026, 12, 3, 23, 0, 0, 0, clock.TaipeiTZ)) || InQuiet(ptr(22), ptr(6), noon) {
		t.Fatal("跨午夜")
	}
	// 10 分鐘內有上線：當作已經看到
	seen := noon.Add(-5 * time.Minute)
	if d := Decide(c, st(KindExplore), Snapshot{ExploreAt: &back, LastSeen: &seen}, noon); len(d.Send) != 0 || d.Sent[KindExplore] == "" {
		t.Fatal("在線上", d)
	}
	// 暫停中
	p := st(KindExplore)
	until := noon.Add(5 * time.Hour)
	p.PausedUntil = &until
	if d := Decide(c, p, s, noon); len(d.Send) != 0 || !d.Next.Equal(until) || d.Sent[KindExplore] != "" {
		t.Fatal("暫停", d)
	}
	// 每日上限
	l := st(KindExplore)
	l.DMDay, l.DMCount = Day(noon), c.DailyMax
	if d := Decide(c, l, s, noon); len(d.Send) != 0 || d.Next.Before(time.Date(2026, 12, 4, 0, 0, 0, 0, clock.TaipeiTZ)) {
		t.Fatal("每日上限", d)
	}
	// 隔天重新計算
	l.DMDay = "2026-12-02"
	if d := Decide(c, l, s, noon); len(d.Send) != 1 || d.DMCount != 1 || d.DMDay != Day(noon) {
		t.Fatal("隔天", d)
	}
}

func TestNextCheckCapped(t *testing.T) {
	c := cfg(t)
	if d := Decide(c, st(KindReady), Snapshot{}, noon); !d.Next.Equal(noon.Add(30 * time.Minute)) {
		t.Fatal("最多 30 分鐘", d.Next)
	}
	lab := []time.Time{noon.Add(-time.Minute), noon.Add(-2 * time.Minute), noon.Add(10 * time.Minute)}
	if d := Decide(c, st(KindLab), Snapshot{LabAt: lab}, noon); len(d.Send) != 1 || d.Send[0].N != 2 || !d.Next.Equal(noon.Add(10*time.Minute)) {
		t.Fatal("研究", d)
	}
}

func TestFishcupAndKinds(t *testing.T) {
	c := cfg(t)
	sat := time.Date(2026, 12, 5, 9, 0, 0, 0, clock.TaipeiTZ)
	if d := Decide(c, st(KindFishcup), Snapshot{}, sat); len(d.Send) != 1 || d.Sent[KindFishcup] != "2026-12-05" {
		t.Fatal(d)
	}
	if JoinKinds([]string{"lab", "x", "ready", "lab"}) != "ready,lab" || len(ParseKinds("")) != 0 {
		t.Fatal(JoinKinds([]string{"lab", "x", "ready"}))
	}
	if _, err := ValidateConfig(featurecfg.Value{"batch_size": 1_000, "max_per_round": 500}); err == nil {
		t.Fatal("每輪不能少於每批")
	}
	for _, k := range Kinds {
		if Text("en", Event{Kind: k, N: 1}) == "" {
			t.Fatal(k)
		}
	}
}

func ptr(v int) *int { return &v }

func TestMushroomAndHoney(t *testing.T) {
	c := cfg(t)
	full, later := noon.Add(-time.Hour), noon.Add(2*time.Hour)
	s := Snapshot{MushAt: []time.Time{noon.Add(-time.Minute), later}, HoneyAt: &full}
	d := Decide(c, st(KindMush, KindHoney), s, noon)
	if len(d.Send) != 2 || d.Send[0].Kind != KindMush || d.Send[0].N != 1 || d.Send[1].Kind != KindHoney || !d.Next.Equal(noon.Add(30*time.Minute)) {
		t.Fatal(d)
	}
	s.HoneyAt = &later
	if d := Decide(c, st(KindHoney), s, noon); len(d.Send) != 0 || !d.Next.Equal(noon.Add(30*time.Minute)) {
		t.Fatal("還沒滿", d)
	}
}

// NPC 新訂單（2026-12-05）：打開訂單頁會有新訂單的時間到了才提醒，同一個時間只提醒一次。
func TestNpcOrdersReminder(t *testing.T) {
	c := cfg(t)
	past, later := noon.Add(-time.Minute), noon.Add(time.Hour)
	d := Decide(c, st(KindOrders), Snapshot{OrdersAt: &past}, noon)
	if len(d.Send) != 1 || d.Send[0].Kind != KindOrders || !strings.Contains(Text("zh-TW", d.Send[0]), "NPC 訂單") {
		t.Fatal(d)
	}
	sent := st(KindOrders)
	sent.Sent = d.Sent
	if d := Decide(c, sent, Snapshot{OrdersAt: &past}, noon.Add(2*time.Hour)); len(d.Send) != 0 {
		t.Fatal("同一批新訂單只提醒一次", d)
	}
	if d := Decide(c, st(KindOrders), Snapshot{OrdersAt: &later}, noon); len(d.Send) != 0 || d.Next.After(later) { // 下次檢查不晚於補單時間（另有最久 30 分鐘的上限）
		t.Fatal("還沒到補單時間", d)
	}
}

// 世界 Boss 開始（2026-12-06）：開始了才提醒，同一場只提醒一次；又有新的一場開始時再提醒。
func TestWorldBossReminder(t *testing.T) {
	c := cfg(t)
	started, later := noon.Add(-time.Minute), noon.Add(time.Hour)
	d := Decide(c, st(KindBoss), Snapshot{BossAt: []time.Time{started, later}}, noon)
	if len(d.Send) != 1 || d.Send[0].Kind != KindBoss || !strings.Contains(Text("zh-TW", d.Send[0]), "世界 Boss") || d.Next.After(later) {
		t.Fatal(d)
	}
	sent := st(KindBoss)
	sent.Sent = d.Sent
	if d := Decide(c, sent, Snapshot{BossAt: []time.Time{started, later}}, noon.Add(10*time.Minute)); len(d.Send) != 0 {
		t.Fatal("同一場只提醒一次", d)
	}
	if d := Decide(c, sent, Snapshot{BossAt: []time.Time{started, later}}, later); len(d.Send) != 1 {
		t.Fatal("下一場開始", d)
	}
	if d := Decide(c, st(KindBoss), Snapshot{BossAt: []time.Time{later}}, noon); len(d.Send) != 0 || d.Next.After(later) {
		t.Fatal("還沒開始", d)
	}
}

// ⛵ 漁船可以出航（2026-12-21 釣魚深化）：整備結束才提醒，同一次只提醒一次。
func TestBoatReminder(t *testing.T) {
	c := cfg(t)
	past, later := noon.Add(-time.Minute), noon.Add(time.Hour)
	d := Decide(c, st(KindBoat), Snapshot{BoatAt: &past}, noon)
	if len(d.Send) != 1 || d.Send[0].Kind != KindBoat || !strings.Contains(Text("zh-TW", d.Send[0]), "出航") {
		t.Fatal(d)
	}
	sent := st(KindBoat)
	sent.Sent = d.Sent
	if d := Decide(c, sent, Snapshot{BoatAt: &past}, noon.Add(2*time.Hour)); len(d.Send) != 0 {
		t.Fatal("同一次只提醒一次", d)
	}
	if d := Decide(c, st(KindBoat), Snapshot{BoatAt: &later}, noon); len(d.Send) != 0 || d.Next.After(later) {
		t.Fatal("還在整備", d)
	}
}

func TestTideReminder(t *testing.T) {
	c := cfg(t)
	rising := time.Date(2026, 12, 21, 7, 0, 0, 0, clock.TaipeiTZ) // 6–9 點漲潮
	if d := Decide(c, st(KindTide), Snapshot{Coast: true}, rising); len(d.Send) != 1 || d.Send[0].Kind != KindTide ||
		Text("zh-TW", d.Send[0]) == "" {
		t.Fatal(d)
	}
	if d := Decide(c, st(KindTide), Snapshot{}, rising); len(d.Send) != 0 { // 沒有漁船不提醒
		t.Fatal(d)
	}
	falling := time.Date(2026, 12, 21, 10, 0, 0, 0, clock.TaipeiTZ)
	if d := Decide(c, st(KindTide), Snapshot{Coast: true}, falling); len(d.Send) != 0 || d.Next.After(time.Date(2026, 12, 21, 12, 0, 0, 0, clock.TaipeiTZ)) {
		t.Fatal(d)
	}
}
