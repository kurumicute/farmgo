package beehive

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/upgrades"
	"farmgm/internal/game/weather"
)

func TestNeighbors(t *testing.T) {
	cases := map[int][]int{
		1:  {2, 5, 6},                  // 左上角
		6:  {1, 2, 3, 5, 7, 9, 10, 11}, // 中間
		16: {11, 12, 15},               // 右下角
		17: {18, 21, 22},               // 第二塊農田的左上角，不會跨回第一塊
		4:  {3, 7, 8},                  // 右上角
		13: {9, 10, 14},                // 左下角
		20: {19, 23, 24},               // 第二塊的右上角
	}
	for plot, want := range cases {
		got := Neighbors(plot)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%d → %v，應為 %v", plot, got, want)
		}
	}
	if !IsNeighbor(6, 11) || IsNeighbor(6, 6) || IsNeighbor(4, 5) {
		t.Fatal("IsNeighbor")
	}
}

// 產蜜：每 12 小時產一次，天氣與周圍的花都不影響；2026-12-24 起 Lv.1 產 3 罐存 15 罐，每升 1 級多產 1 罐、多存 5 罐。
func TestAccrue(t *testing.T) {
	start := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	for _, fixed := range []string{weather.Cloudy, weather.Storm, weather.Rainy} { // 天氣不影響產量
		weather.Fixed = fixed
		s := State{Plot: 6, Level: 1, Last: start}
		if s.Accrue(start.Add(11*time.Hour)) != 0 || !s.Last.Equal(start) {
			t.Fatal("不到 12 小時不產")
		}
		if got := s.Accrue(start.Add(25 * time.Hour)); got != 6 || s.Honey != 6 || !s.Last.Equal(start.Add(24*time.Hour)) {
			t.Fatalf("%s：2 次 × 3 = 6，got %d %+v", fixed, got, s)
		}
	}
	weather.Fixed = ""
	if top := (State{Plot: 6, Level: 5, Last: start}); top.Accrue(start.Add(25*time.Hour)) != 14 || top.Capacity() != 35 {
		t.Fatalf("Lv.5：2 次 × 7 罐、存 35 罐 %+v", top)
	}
	// 存滿之後不再累積，Last 推到現在
	now := start.Add(100 * time.Hour)
	s := State{Plot: 6, Level: 3, Last: start}
	s.Accrue(now)
	if s.Honey != 25 || s.Honey != s.Capacity() || !s.Last.Equal(now) || s.NextAt() != nil {
		t.Fatalf("%+v", s)
	}
	// 舊規則存下超過上限的蜂蜜保留，不會被砍掉
	old := State{Plot: 1, Level: 3, Honey: 30, Last: start}
	if old.Accrue(now) != 0 || old.Honey != 30 {
		t.Fatalf("%+v", old)
	}
	var none State
	if none.Accrue(now) != 0 || none.Placed() {
		t.Fatal("沒有蜂箱")
	}
}

func TestParseEncode(t *testing.T) {
	last := time.Date(2026, 11, 20, 1, 2, 3, 0, time.UTC)
	s := State{Plot: 7, Level: 2, Honey: 4, Last: last, Since: last.Add(-time.Hour)}
	raw := map[string]any{}
	for k, v := range s.Encode() {
		if n, ok := v.(int); ok {
			raw[k] = float64(n) // 存進資料庫再讀出時數字是 float64
		} else {
			raw[k] = v
		}
	}
	if got := Parse(raw); got != s {
		t.Fatalf("%+v", got)
	}
	if Parse(map[string]any{"plot": 3.0, "level": 11.0}).Placed() || Parse(nil).Placed() {
		t.Fatal("壞資料當成沒有蜂箱")
	}
}

// 2026-11-21：蜂箱數值可在管理網站調整；降低等級數時超過的蜂箱保留，以新的最高等級計算效果。
func TestConfigurable(t *testing.T) {
	defer featurecfg.Reset()
	if MaxLevel() != 5 || Price(1) != 8_000 || Price(6) != 0 || MutationBP(5) != 300 || StingBP(1) != 1500 || MoveFee() != 500 ||
		IntervalSeconds() != 12*3600 || HoneyPerInterval(1) != 3 || HoneyPerInterval(9) != 7 || Capacity(1) != 15 ||
		YieldPct(1) != 8 || YieldPct(5) != 20 {
		t.Fatal("預設值")
	}
	v, err := upgrades.ValidateConfig(featurecfg.Value{"beehive_prices": []any{1, 2}, "beehive_mutation_bp": []any{10, 20},
		"beehive_sting_bp": []any{30, 40}, "beehive_hours": 1, "beehive_honey": 3, "beehive_honey_step": 0,
		"beehive_capacity": 5, "beehive_cap_step": 0})
	if err != nil {
		t.Fatal(err)
	}
	featurecfg.SetCurrent(upgrades.ConfigKey, v)
	if MaxLevel() != 2 || MutationBP(5) != 20 || StingBP(5) != 40 {
		t.Fatal(MaxLevel(), MutationBP(5))
	}
	s := Parse(State{Plot: 3, Level: 5, Last: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}.Encode())
	if !s.Placed() || s.Level != 5 {
		t.Fatalf("降低等級數後蜂箱不能消失：%+v", s)
	}
	if got := s.Accrue(s.Last.Add(time.Hour)); got != 3 {
		t.Fatal(got)
	}
	if s.Accrue(s.Last.Add(10*time.Hour)) != 2 || s.Honey != 5 {
		t.Fatalf("上限 5 罐：%+v", s)
	}
}

func TestFullAt(t *testing.T) {
	last := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	if (State{}).FullAt() != nil {
		t.Fatal("沒有蜂箱")
	}
	full := State{Plot: 1, Level: 1, Honey: Capacity(1), Last: last}
	if at := full.FullAt(); at == nil || !at.Equal(last) {
		t.Fatal("已經滿了", at)
	}
	s := State{Plot: 1, Level: 1, Honey: 0, Last: last}
	at := s.FullAt()
	need := (Capacity(1) + HoneyPerInterval(1) - 1) / HoneyPerInterval(1)
	if at == nil || !at.Equal(last.Add(time.Duration(need*IntervalSeconds())*time.Second)) {
		t.Fatal(at)
	}
	s.Accrue(*at) // 到了存滿的時間，結算後確實是滿的
	if s.Honey < Capacity(1) {
		t.Fatal(s.Honey)
	}
}

// 收成加成（2026-12-24）：周圍 8 格、蜂箱放好之後種下的作物；兩個蜂箱取較高的；舊資料沒有放置時間，一律算。
func TestYieldPctAt(t *testing.T) {
	now := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	h := Hives{{Plot: 6, Level: 1, Since: now}}
	if h.YieldPctAt(1, now) != 8 || h.YieldPctAt(1, now.Add(-time.Minute)) != 0 || h.YieldPctAt(4, now) != 0 || h.YieldPctAt(6, now) != 0 {
		t.Fatal(h.YieldPctAt(1, now), h.YieldPctAt(1, now.Add(-time.Minute)), h.YieldPctAt(4, now))
	}
	if old := (Hives{{Plot: 6, Level: 5}}); old.YieldPctAt(1, now.Add(-time.Hour)) != 20 {
		t.Fatal("舊的蜂箱")
	}
}

// 多個蜂箱（2026-12-06）：舊格式照讀、每塊農田最多 1 個、JSON 來回不變、效果取較高的不疊加、最早存滿的時間。
func TestHives(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	old := State{Plot: 6, Level: 2, Honey: 3, Last: now}.Encode()
	h := ParseAll(old)
	if len(h) != 1 || h[0].Plot != 6 || h[0].Level != 2 {
		t.Fatal("舊格式", h)
	}
	h = append(h, State{Plot: 18, Level: 1, Last: now.Add(-time.Hour)})
	raw, err := json.Marshal(h.Encode())
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	got := ParseAll(back)
	if len(got) != 2 || got[1].Plot != 18 || !got[1].Last.Equal(now.Add(-time.Hour)) || Parse(back).Plot != 6 {
		t.Fatal("JSON 來回", got)
	}
	back[MoreKey] = append(back[MoreKey].([]any), State{Plot: 20, Level: 1, Last: now}.Encode()) // 同一塊農田的第二個略過
	if got := ParseAll(back); len(got) != 2 || got.InField(1) != 1 || got.At(20) >= 0 {
		t.Fatal("每塊農田最多 1 個", got)
	}
	if h.MutationBPAt(2) != MutationBP(2) || h.MutationBPAt(17) != MutationBP(1) || h.MutationBPAt(16) != 0 || h.StingBPAt(19) != StingBP(1) {
		t.Fatal("各自照顧自己周圍", h.MutationBPAt(2), h.MutationBPAt(17))
	}
	two := Hives{{Plot: 1, Level: 1}, {Plot: 6, Level: 3}} // 不會發生（同一塊），只測取較高的
	if two.MutationBPAt(2) != MutationBP(3) {
		t.Fatal("不疊加，取較高的", two.MutationBPAt(2))
	}
	if c := h.Covered(); !slices.Contains(c, 1) || !slices.Contains(c, 17) || slices.Contains(c, 6) || slices.Contains(c, 18) {
		t.Fatal(c)
	}
	a, b := *h[0].FullAt(), *h[1].FullAt()
	want := a
	if b.Before(a) {
		want = b
	}
	if at := h.FullAt(); at == nil || !at.Equal(want) {
		t.Fatal(at)
	}
	if (Hives{}).Encode() == nil || len(Hives{}.Encode()) != 0 {
		t.Fatal("沒有蜂箱時是空物件")
	}
}
