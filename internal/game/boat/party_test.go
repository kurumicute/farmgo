package boat

import (
	"strings"
	"testing"
	"time"

	"farmgm/internal/game/fishing"
)

func TestHold(t *testing.T) {
	want := []int{200, 250, 300, 350, 400, 450, 500, 500}
	for lv, c := range want {
		if got := HoldCapacity(lv); got != c {
			t.Errorf("魚艙 Lv.%d = %d，要 %d", lv, got, c)
		}
	}
	total := 0
	for lv := 1; lv <= HoldMax(); lv++ {
		total += HoldPrice(lv)
	}
	if total != 2_550_000 || HoldMax() != 6 || HoldPrice(7) != 0 || HoldFarmLevel() != 12 {
		t.Fatal(total, HoldMax(), HoldPrice(7), HoldFarmLevel())
	}
}

func TestCaptainShip(t *testing.T) {
	off, abyss := fishing.SpotOffshore, fishing.SpotAbyss
	now := time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)
	cooling := now.Add(-time.Hour) // 1 小時前出航：已經回來，還在整備
	for _, c := range []struct {
		name         string
		st           State
		spot, ticket int
		level        int
		used, ok     bool
	}{
		{"自己的船", State{Level: 4}, off, 3, 4, false, true},
		{"沒船有券", State{}, off, 1, 3, true, true},
		{"沒船沒券", State{}, off, 0, 0, false, false},
		{"船不夠用券", State{Level: 3}, abyss, 1, 5, true, true},
		{"船不夠沒券", State{Level: 3}, abyss, 0, 0, false, false},
		{"要保養用券", State{Level: 5, TripsSinceService: 10}, abyss, 1, 5, true, true},
		{"要保養沒券", State{Level: 5, TripsSinceService: 10}, abyss, 0, 0, false, false},
		{"整備中用券", State{Level: 5, TripSpot: off, TripStart: cooling}, off, 1, 5, true, true}, // 🎫 無視冷卻（2026-12-27）
		{"整備中沒券", State{Level: 5, TripSpot: off, TripStart: cooling}, off, 0, 0, false, false},
		{"整備完不用券", State{Level: 5, TripSpot: off, TripStart: now.Add(-5 * time.Hour)}, off, 1, 5, false, true},
	} {
		level, used, err := c.st.CaptainShip(c.spot, c.ticket, now)
		if level != c.level || used != c.used || (err == nil) != c.ok {
			t.Errorf("%s：%d %v %v", c.name, level, used, err)
		}
	}
	if Ticket(off) != ItemTicketOffshore || Ticket(abyss) != ItemTicketAbyss || ItemPrice(Ticket(off)) != 0 {
		t.Fatal("出航券代碼或價格不對")
	}
	for _, list := range [][]string{ShopItems, BottleItems, UseItems} { // 只能由管理網站發
		for _, code := range list {
			if code == ItemTicketOffshore || code == ItemTicketAbyss {
				t.Fatal("出航券不能出現在商店、漂流瓶、使用清單", list)
			}
		}
	}
}

// 🎫 出航券無視冷卻（2026-12-27 使用者要求）：只跳過整備，出航中、每天次數、農場等級、出航費照樣檢查。
func TestTicketSkipsCooldownOnly(t *testing.T) {
	now := time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)
	off := fishing.SpotOffshore
	s := State{Level: 3}
	s.Depart(off, false, now)
	back := now.Add(time.Hour)
	check := func(st State, farm, gold int, at time.Time, tickets int) error {
		return st.CrewError(off, farm, "deep_sea_bait", gold, at, true, tickets)
	}
	if err := check(s, 12, 5_000, back, 0); err == nil || !strings.Contains(err.Error(), "整備") {
		t.Fatal("沒券要等整備", err)
	}
	if err := check(s, 12, 5_000, back, 1); err != nil {
		t.Fatal("有券不用等", err)
	}
	if err := check(s, 12, 5_000, now.Add(time.Minute), 1); err == nil {
		t.Fatal("出航中不能再出航")
	}
	if check(s, 11, 5_000, back, 1) == nil || check(s, 12, 4_999, back, 1) == nil {
		t.Fatal("農場等級、出航費照樣檢查")
	}
	for range Current().TripsPerDay - 1 {
		s.Depart(off, false, now)
	}
	if err := check(s, 12, 5_000, back, 1); err == nil || !strings.Contains(err.Error(), "已經出航") {
		t.Fatal("每天次數照算", err)
	}
}

func TestCrewErrorAndDepartParty(t *testing.T) {
	now := time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC)
	off := fishing.SpotOffshore
	var s State // 沒有船
	// 船員的農場等級門檻比船長（和單人出航）低 2 級
	if CrewFarmLevel(off) != CaptainFarmLevel(off)-2 || CaptainFarmLevel(off) != 12 || CrewFarmLevel(fishing.SpotAbyss) != 12 {
		t.Fatal(CrewFarmLevel(off), CaptainFarmLevel(off), CrewFarmLevel(fishing.SpotAbyss))
	}
	if err := s.CrewError(off, 9, "deep_sea_bait", 5_000, now, false, 0); err == nil {
		t.Fatal("農場 Lv.9 不能上外海的船")
	}
	if err := s.CrewError(fishing.SpotAbyss, 11, "deep_sea_bait", 15_000, now, false, 0); err == nil {
		t.Fatal("農場 Lv.11 不能上深海的船")
	}
	if err := s.CrewError(off, 11, "deep_sea_bait", 5_000, now, true, 0); err == nil {
		t.Fatal("農場 Lv.11 不能當外海的船長")
	}
	if err := s.CrewError(off, 10, "deep_sea_bait", 4_999, now, false, 0); err == nil {
		t.Fatal("出航費不夠不能上船")
	}
	if err := s.CrewError(off, 10, "corn_bait", 5_000, now, false, 0); err == nil {
		t.Fatal("要裝深海誘餌")
	}
	if err := s.CrewError(off, 10, "deep_sea_bait", 5_000, now, false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.CrewError(off, 12, "deep_sea_bait", 5_000, now, true, 0); err != nil {
		t.Fatal(err)
	}
	s.DepartParty(off, false, now, 7, 3, false)
	in := now.Add(10 * time.Minute)
	if s.OnParty(in) != 7 || s.SpotAt(in) != off || s.ShipLevelNow(in) != 3 || s.TripsSinceService != 0 || s.TripsLeft(in) != 2 {
		t.Fatalf("%+v", s)
	}
	if got := Parse(s.Encode()); got.OnParty(in) != 7 || got.ShipLevel != 3 {
		t.Fatalf("存檔讀回不一樣：%+v", got)
	}
	left := s
	left.LeaveTrip()
	if left.OnTrip(in) || left.OnParty(in) != 0 || left.SpotAt(in) != fishing.SpotCoast || left.CrewError(off, 12, "deep_sea_bait", 5_000, in, true, 0) == nil {
		t.Fatalf("提早下船要回到岸上，冷卻照算：%+v", left)
	}
	// 自己的船在整備中也能上別人的船，但每天的次數照算
	if err := left.CrewError(off, 12, "deep_sea_bait", 5_000, in, false, 0); err != nil {
		t.Fatal(err)
	}
	twice := left
	twice.DepartParty(off, false, in, 8, 3, false)
	twice.LeaveTrip()
	twice.DepartParty(off, false, in, 9, 3, false)
	if err := twice.CrewError(off, 12, "deep_sea_bait", 5_000, in.Add(time.Hour), false, 0); err == nil || !strings.Contains(err.Error(), "已經出航 3 次") {
		t.Fatal("一天最多 3 次", err)
	}
	after := now.Add(31 * time.Minute)
	if s.OnParty(after) != 0 || s.ShipLevelNow(after) != 0 {
		t.Fatal("時間到要回航")
	}
	captain := State{Level: 5}
	captain.DepartParty(off, false, now, 7, 5, true)
	if captain.TripsSinceService != 1 {
		t.Fatal("開自己的船要累計保養次數")
	}
	captain.Depart(off, false, now.Add(5*time.Hour)) // 之後單人出航
	if captain.OnParty(now.Add(5*time.Hour)) != 0 || !captain.OnTrip(now.Add(5*time.Hour+time.Minute)) {
		t.Fatal("單人出航不能留著上一隊的編號")
	}
}

func TestSplit(t *testing.T) {
	const captain, a, b, c = 1, 2, 3, 4
	fish := []HoldFish{{10, captain, 1000, 5}, {11, a, 999, 5}, {12, a, 15, 1}, {13, b, 5000, 9}, {14, b, 5000, 9}, {15, b, 101, 1}}
	best, shares := Split(fish, captain, 10)
	if best == nil || best.ID != 13 { // 同價同重：先釣到的
		t.Fatal(best)
	}
	want := map[int64]Share{captain: {1000, 101 + 510, 1000 + 611}, a: {1014, 101, 913}, b: {5101, 510, 4591}}
	sold, paid := 0, 0
	for farm, w := range want {
		if shares[farm] != w {
			t.Errorf("農場 %d：%+v，要 %+v", farm, shares[farm], w)
		}
		sold += shares[farm].Sold
		paid += shares[farm].Payout
	}
	if sold != paid || sold != 1000+1014+5101 { // 分出去的錢 = 賣掉的錢
		t.Fatal(sold, paid)
	}
	if _, ok := shares[c]; ok {
		t.Fatal("沒釣到魚的人不會出現在分錢結果（由服務層補 0）")
	}
	if best, shares = Split(nil, captain, 10); best != nil || shares[captain] != (Share{}) {
		t.Fatal("沒有魚也要能結算", best, shares)
	}
	// 船長改收 1%（2026-12-27）：一樣小數捨去，分出去的錢等於賣掉的錢
	if _, shares = Split(fish, captain, 1); shares[a] != (Share{1014, 10, 1004}) || shares[b] != (Share{5101, 51, 5050}) || shares[captain] != (Share{1000, 61, 1061}) {
		t.Fatal(shares)
	}
	c1 := PartyConfig{SharePct: 10, ShareLowPct: 1}
	if c1.Share(false) != 10 || c1.Share(true) != 1 || (PartyConfig{SharePct: 0, ShareLowPct: 1}).Share(true) != 0 {
		t.Fatal("低分成不會比平常的高")
	}
	if best := BestFish([]HoldFish{{1, a, 100, 5}, {2, b, 100, 6}}); best.ID != 2 {
		t.Fatal("同價比重量", best)
	}
}

// 要保養用券時，全船照船長自己的船算（2026-12-26 使用者要求：船員要有船長那艘船的效果）。
func TestTicketKeepsCaptainShip(t *testing.T) {
	if level, ticket, err := (State{Level: 5, TripsSinceService: 10}).CaptainShip(fishing.SpotOffshore, 1, time.Now()); level != 5 || !ticket || err != nil {
		t.Fatal(level, ticket, err)
	}
}

func TestMerchantCost(t *testing.T) {
	for total, want := range map[int]int{0: 0, 1: 2, 3: 4, 10: 11, 30: 33, 50_000: 55_000} {
		if got := MerchantCost(total); got != want {
			t.Errorf("原價 %d：%d，應該是 %d", total, got, want)
		}
	}
}
