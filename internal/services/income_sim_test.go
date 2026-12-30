package services

// 💰 收入模擬（2026-12-21 釣魚深化第 11 批）：用實際的拋竿、拉扯、收尾、賣魚程式跑，照設計「收入估算」對照各階段的淨收入。
// 時間用假時鐘：等魚上鉤的時間照實際程式、拉扯每回合 3 秒（VPS 實測）、每竿另外 4 秒（看結果、再拋竿）。
// 跑很久（每個階段幾百竿），平常的測試不跑：設定 FARMGM_INCOME_SIM=1 才跑，結果用 t.Log 印出（go test -v）。

import (
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"farmgm/internal/game/boat"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

type simCase struct {
	name     string
	spot     int
	trip     bool          // 出航（外海、深海）：DepartFishing 出發，時間到就停
	duration time.Duration // 模擬多久（遊戲時間）
	bait     string
	rod      string
	line     string
	boatLv   int // 0 = 沒有漁船（小溪）
	target   int // 設計估算的淨收入（對照用）
	method   string
	castSec  float64 // 設計用的每竿秒數（VPS 實測 24.3 秒，越遠拉越久）：換算成實際玩家的竿數
	items    bool    // 開全部道具（誘魚粉、集魚燈、冰鮮箱；出航時在出發前開）
}

func TestIncomeSimulation(t *testing.T) {
	if os.Getenv("FARMGM_INCOME_SIM") == "" {
		t.Skip("收入模擬要跑很久：設定 FARMGM_INCOME_SIM=1 才跑")
	}
	runs := 3
	if n, err := strconv.Atoi(os.Getenv("FARMGM_INCOME_SIM_RUNS")); err == nil && n > 0 {
		runs = n
	}
	cases := []simCase{
		{"前期：小溪＋蚯蚓、竹竿", fishing.SpotCreek, false, time.Hour, "worm_bait", "bamboo_rod", "basic_line", 0, 20_000 / 4, "", 24.3, false},
		{"中期：海岸＋特殊魚餌（漁船 Lv.1）", fishing.SpotCoast, false, time.Hour, "special_bait", "legend_rod", "heavy_line", 1, 131_000 / 4, "", 27, false},
		{"出航：外海＋深海誘餌（不開道具）", fishing.SpotOffshore, true, 30 * time.Minute, "deep_sea_bait", "deep_sea_rod", "titanium_line", 3, 92_000, "", 30, false},
		{"出航：深海＋深海誘餌（不開道具）", fishing.SpotAbyss, true, 30 * time.Minute, "deep_sea_bait", "deep_sea_rod", "titanium_line", 5, 156_000, fishing.MethodBottom, 30, false},
		// 出航＋海岸的上限（2026-12-21）：全部道具
		{"出航：外海＋全部道具", fishing.SpotOffshore, true, 30 * time.Minute, "deep_sea_bait", "deep_sea_rod", "titanium_line", 5, 113_000, "", 30, true},
		{"出航：深海＋全部道具", fishing.SpotAbyss, true, 30 * time.Minute, "deep_sea_bait", "deep_sea_rod", "titanium_line", 5, 209_000, fishing.MethodBottom, 30, true},
		{"海岸（漁船 Lv.5、深海魚竿）", fishing.SpotCoast, false, time.Hour, "special_bait", "deep_sea_rod", "titanium_line", 5, 131_000 / 4, "", 27, false},
		{"海岸＋全部道具（漁船 Lv.5）", fishing.SpotCoast, false, time.Hour, "special_bait", "deep_sea_rod", "titanium_line", 5, 131_000 / 4, "", 27, true},
	}
	for _, c := range cases {
		var nets []int
		var casts, landed int
		for run := range runs {
			net, n, ok := simulateIncome(t, c, uint64(run*7919+c.spot+1))
			nets = append(nets, net)
			casts += n
			landed += ok
		}
		slices.Sort(nets)
		avg := 0
		for _, n := range nets {
			avg += n
		}
		avg /= len(nets)
		per := "每小時"
		if c.trip {
			per = "每次出航 30 分鐘"
		}
		// 模擬的玩家反應最快、照提示操作幾乎不失誤，所以另外用設計的每竿秒數換算（實際玩家的竿數）
		real := int(float64(avg) / float64(casts/runs) * c.duration.Seconds() / c.castSec)
		if c.trip { // 保養費攤到每次出航（每 Every 次付一次）
			up := boat.Current().Upkeep
			real -= up.Fees[c.spot-fishing.SpotOffshore] / up.Every
		}
		t.Logf("%s：%s淨收入 模擬 %d（最少 %d、最多 %d，%d 竿、上岸率 %.0f%%）；換成每竿 %.1f 秒約 %d（設計估算 %d，差 %+.0f%%）",
			c.name, per, avg, nets[0], nets[len(nets)-1], casts/runs, float64(landed)*100/float64(max(1, casts)),
			c.castSec, real, c.target, float64(real-c.target)*100/float64(c.target))
	}
}

// TestCrewIncomeSimulation 組隊出航（2026-12-22）：1、3、6 人同一艘船，實際跑拋竿、拉扯、魚艙與結算，看船長和船員各賺多少。
func TestCrewIncomeSimulation(t *testing.T) {
	if os.Getenv("FARMGM_INCOME_SIM") == "" {
		t.Skip("收入模擬要跑很久：設定 FARMGM_INCOME_SIM=1 才跑")
	}
	for _, c := range []struct{ spot, crew int }{{fishing.SpotOffshore, 3}, {fishing.SpotAbyss, 1}, {fishing.SpotAbyss, 3}, {fishing.SpotAbyss, 6}} {
		e := setup(t)
		fishing.HabitsEnabled = true
		e.f.FishingRng = rand.New(rand.NewPCG(uint64(c.crew*31+c.spot), 7)).Float64
		start := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
		e.clock.Set(start)
		g := e.group("主群組")
		var ids []int64
		for i := range c.crew {
			pid := e.farmer(string(rune('A'+i)), g)
			e.fisherWith(pid, "deep_sea_bait", 1)
			e.farmLevel(pid, 30, 10_000_000)
			for _, code := range []string{"deep_sea_rod", "titanium_line"} {
				e.ok(e.a.BuyFishingGear(e.ctx, pid, code, 1))
				e.ok(e.f.EquipFishingGear(e.ctx, pid, code))
			}
			e.ok(e.a.BuyFishingGear(e.ctx, pid, "deep_sea_bait", 200))
			ids = append(ids, pid)
		}
		e.boatOf(ids[0], boat.NeedLevel(c.spot))
		for _, pid := range ids {
			e.setGold(pid, 1_000_000)
		}
		for range boat.HoldMax() {
			e.ok(e.f.UpgradeHold(e.ctx, ids[0]))
			e.setGold(ids[0], 1_000_000)
		}
		e.ok(e.f.CreateParty(e.ctx, ids[0], c.spot))
		id := e.sail(ids[0]).Room.ID
		for _, pid := range ids[1:] {
			e.ok(e.f.JoinParty(e.ctx, pid, id))
			e.ready(pid)
		}
		first := e.ready(ids[0])
		end := start.Add(time.Duration(boat.Current().TripMinutes) * time.Minute)
		casts := 0
		for i, pid := range ids { // 每個人各自從出發釣到回航（時鐘撥回出發時間）
			e.clock.Set(start)
			v := first
			for n := 0; ; n++ {
				if i > 0 || n > 0 {
					if !e.clock.Now().Before(end) {
						break
					}
					v = e.view(e.f.StartFishing(e.ctx, pid))
				}
				casts++
				if v.BiteAt.After(end) {
					e.giveUp(pid, v)
					break
				}
				e.clock.Set(v.BiteAt.Add(800 * time.Millisecond))
				v = e.view(e.f.HookFish(e.ctx, pid, v.ID))
				for range 300 {
					if v.Phase != "fighting" {
						break
					}
					e.clock.Advance(3)
					action := fishing.SmartAction(v.PolicyState(), fishing.Difficulty{}, nil)
					if len(v.FinishOptions) > 0 {
						if action = fishing.FinishHaul; v.FinishOptions[0] != fishing.FinishGaff {
							action = v.FinishOptions[0]
						}
					}
					v = e.view(e.f.FishingAction(e.ctx, pid, v.ID, action, v.Turn))
				}
				e.clock.Advance(4)
			}
		}
		e.clock.Set(end.Add(time.Hour))
		r := e.report(ids[0])
		if !r.Settled {
			t.Fatal("沒有結算")
		}
		best := 0
		if r.Best != nil {
			best = r.Best.Price
		}
		captain, crewPay := 0, 0
		for _, m := range r.Members {
			if m.Captain {
				captain = m.Payout
			} else {
				crewPay += m.Payout
			}
		}
		t.Logf("%s %d 人：%d 竿、魚艙 %d 條（平均每人 %d 條）、賣出 %d、最貴 %d；船長 %d、船員平均 %d（出航費 %d 另扣）", fishing.SpotLabel(c.spot), c.crew, casts,
			len(r.Fish), len(r.Fish)/c.crew, r.Sold, best, captain, crewPay/max(1, c.crew-1), boat.TripFee(c.spot))
	}
}

// TestStewIncomeSimulation 大鍋菜的 🍲 海鮮鍋（上鉤等待減少）對釣魚收入的影響：同樣的亂數，有吃和沒吃各跑一次。
func TestStewIncomeSimulation(t *testing.T) {
	if os.Getenv("FARMGM_INCOME_SIM") == "" {
		t.Skip("收入模擬要跑很久：設定 FARMGM_INCOME_SIM=1 才跑")
	}
	for _, c := range []simCase{
		{"小溪＋蚯蚓", fishing.SpotCreek, false, time.Hour, "worm_bait", "bamboo_rod", "basic_line", 0, 1, "", 24.3, false},
		{"海岸＋特殊魚餌", fishing.SpotCoast, false, time.Hour, "special_bait", "legend_rod", "heavy_line", 1, 1, "", 27, false},
	} {
		var casts [2]int
		for i, stew := range []bool{false, true} {
			simStew = stew
			for run := range 2 {
				_, n, _ := simulateIncome(t, c, uint64(run*7919+c.spot+1))
				casts[i] += n
			}
		}
		simStew = false
		t.Logf("%s：每小時 %d 竿 → 吃了海鮮鍋 %d 竿（%+.1f%%）", c.name, casts[0]/2, casts[1]/2, float64(casts[1]-casts[0])*100/float64(casts[0]))
	}
}

// simStew simulateIncome 開始前先套用海鮮鍋的增益。
var simStew bool

// simRight simulateIncome 每一竿跟對魚群的機率（2026-12-30；0 = 不看魚群，一直用 simCase 的釣法），也會用絕招。
var simRight float64

// TestSchoolIncomeSimulation 🧭 海岸、外海的魚群動向（2026-12-30）：以前（沒有魚群動向）、一直底釣、跟對 9 成，各賺多少。
func TestSchoolIncomeSimulation(t *testing.T) {
	if os.Getenv("FARMGM_INCOME_SIM") == "" {
		t.Skip("收入模擬要跑很久：設定 FARMGM_INCOME_SIM=1 才跑")
	}
	runs, _ := strconv.Atoi(os.Getenv("FARMGM_INCOME_SIM_RUNS"))
	base, _ := strconv.Atoi(os.Getenv("FARMGM_INCOME_SIM_SEED"))
	runs = max(1, runs)
	defer func() { simRight, simConfig = 0, nil }()
	off := featurecfg.Value{"near_match_rare_bp": []int{0, 0}, "near_match_epic_bp": []int{0, 0}, "near_match_wait_pct": []int{0, 0}, "school_skills": 0}
	coast := simCase{"海岸", fishing.SpotCoast, false, time.Hour, "special_bait", "legend_rod", "heavy_line", 1, 1, fishing.MethodBottom, 27, false}
	sea := simCase{"外海", fishing.SpotOffshore, true, 30 * time.Minute, "deep_sea_bait", "legend_rod", "heavy_line", 3, 1, fishing.MethodBottom, 27, false}
	for _, c := range []simCase{coast, sea} {
		for _, m := range []struct {
			name  string
			right float64
			cfg   featurecfg.Value
		}{{"以前", 0, off}, {"一直底釣", 0, nil}, {"跟對9成", 0.9, nil}} {
			t.Run(c.name+m.name, func(t *testing.T) {
				var net, casts, landed int
				for run := range runs {
					simRight, simConfig = m.right, m.cfg
					n, k, l := simulateIncome(t, c, uint64((base+run)*7919+c.spot+1))
					net, casts, landed = net+n, casts+k, landed+l
				}
				t.Logf("SIM %s%s 趟 %d 淨 %d 竿 %d 上岸 %d", c.name, m.name, runs, net/runs, casts, landed)
			})
		}
	}
}

// simConfig simulateIncome 開始前套用的漁船設定（nil = 預設）。
var simConfig featurecfg.Value

// useItems 買 1 個再用掉（只算真的用掉的錢）。
func useItems(e *env, pid int64, codes []string) {
	e.t.Helper()
	for _, code := range codes {
		e.ok(e.f.BuyBoatItem(e.ctx, pid, code, 1))
		e.ok(e.f.UseBoatItem(e.ctx, pid, code, false))
	}
}

// simulateIncome 一段時間的淨收入（賣魚＋事件金幣 − 魚餌 − 出航費），回傳 (淨收入, 拋竿數, 上岸數)。
func simulateIncome(t *testing.T, c simCase, seed uint64) (int, int, int) {
	e := setup(t)
	fishing.HabitsEnabled = true // 魚的習性與招式（正式環境開著；setup 預設關閉）
	boat.EncountersEnabled = os.Getenv("FARMGM_INCOME_SIM_ENCOUNTERS") != ""
	pick := rand.New(rand.NewPCG(seed, 7)).Float64 // 玩家選遭遇
	e.f.FishingRng = rand.New(rand.NewPCG(seed, 99)).Float64
	start := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC) // 台灣時間 17:00（不在季節、時段限定的邊界）
	e.clock.Set(start)
	var pid int64
	if c.boatLv > 0 {
		pid = e.sailor(c.boatLv, c.bait)
	} else {
		pid = e.player()
		e.fisherWith(pid, c.bait, 1)
	}
	if simStew {
		e.exec("INSERT INTO farm_effects (farm_id, effect_code, multiplier, started_at, expires_at) VALUES ($1, 'pot_seafood', 1, $2, $3)",
			e.farmID(pid), start, start.Add(8*time.Hour))
	}
	if simConfig != nil {
		e.mustFeature(boat.ConfigKey, simConfig)
	}
	e.setGold(pid, 10_000_000)
	for _, code := range []string{c.rod, c.line} {
		if _, err := e.a.BuyFishingGear(e.ctx, pid, code, 1); err != nil && !gameerr.Is(err, gameerr.AlreadyExists) {
			t.Fatal(err)
		}
		e.ok(e.f.EquipFishingGear(e.ctx, pid, code))
	}
	e.ok(e.a.BuyFishingGear(e.ctx, pid, c.bait, 900))
	if simRight > 0 {
		lure := "lure_minnow"
		if c.trip {
			lure = boat.JigCode
		}
		e.ok(e.a.BuyFishingGear(e.ctx, pid, lure, 200))
	}
	e.ok(e.f.EquipFishingGear(e.ctx, pid, c.bait))
	if c.items {
		if c.trip { // 道具要在海岸以上開：先到海岸開好再出發（集魚燈、冰鮮箱 30 分鐘剛好蓋住一次出航）
			e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCoast))
		} else {
			e.ok(e.f.SetFishingSpot(e.ctx, pid, c.spot))
		}
		useItems(e, pid, boat.ShopItems)
	}
	if c.method != "" {
		e.ok(e.f.SetFishingMethod(e.ctx, pid, c.method))
	}
	if c.spot != fishing.SpotCreek && !c.trip {
		e.ok(e.f.SetFishingSpot(e.ctx, pid, c.spot))
	}
	baitPrice := e.scalar(`SELECT price FROM fishing_gear WHERE code = $1`, c.bait) // 正式數值（0065 調過魚餌價）
	baitBefore := e.scalar(`SELECT quantity FROM farm_fishing_gear g JOIN farms f ON f.id = g.farm_id WHERE f.player_id = $1 AND g.gear_code = $2`, pid, c.bait)
	gold0 := e.gold(pid)
	end := start.Add(c.duration)
	farm := e.farmID(pid)
	sell := func() {
		var ids []int64
		rows, err := e.d.Pool.Query(e.ctx, `SELECT id FROM farm_fish WHERE farm_id = $1 AND sold_at IS NULL AND donated_at IS NULL AND pond_weight_g IS NULL`, farm)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		rows.Close()
		if len(ids) > 0 {
			e.ok(e.f.SellFish(e.ctx, pid, ids))
		}
	}
	casts, landed := 0, 0
	nextTimed, powderCasts := start.Add(time.Duration(boat.Current().LampMinutes)*time.Minute), 0
	for e.clock.Now().Before(end) {
		if c.items && !c.trip { // 海岸一直開著道具：集魚燈、冰鮮箱到期就再開，誘魚粉用完再開
			if !e.clock.Now().Before(nextTimed) {
				useItems(e, pid, []string{boat.ItemLamp, boat.ItemIce})
				nextTimed = nextTimed.Add(time.Duration(boat.Current().LampMinutes) * time.Minute)
			}
			if powderCasts >= boat.Current().PowderCasts {
				useItems(e, pid, []string{boat.ItemPowder})
				powderCasts = 0
			}
			powderCasts++
		}
		var v FishingView
		var err error
		if c.trip && casts == 0 {
			v, err = e.f.DepartFishing(e.ctx, pid, c.spot)
		} else if simRight > 0 { // 跟著魚群換釣法
			method, _ := e.boatState(pid).School(e.clock.Now())
			if pick() > simRight {
				method = fishing.Methods[int(pick()*3)]
			}
			v, err = e.f.StartFishingAt(e.ctx, pid, c.spot, method)
		} else {
			v, err = e.f.StartFishing(e.ctx, pid)
		}
		if err != nil {
			t.Fatalf("第 %d 竿：%v", casts+1, err)
		}
		if v.Phase != "waiting" {
			t.Fatalf("第 %d 竿：%s %+v", casts+1, v.Phase, v)
		}
		casts++
		if v.BiteAt.After(end) {
			break
		}
		e.clock.Set(v.BiteAt.Add(800 * time.Millisecond)) // 看到浮標動、按拉竿
		v = e.view(e.f.HookFish(e.ctx, pid, v.ID))
		for range 300 {
			if v.Phase != "fighting" {
				break
			}
			e.clock.Advance(3)
			action := fishing.SmartAction(v.PolicyState(), fishing.Difficulty{}, nil)
			if len(v.FinishOptions) > 0 && v.FinishOptions[0] != fishing.FinishGaff {
				action = v.FinishOptions[0] // 抄網（品相 +1）；太重的魚直接拉起
			} else if len(v.FinishOptions) > 0 {
				action = fishing.FinishHaul
			} else if v.SkillReady && (action == "reel") == (e.lastState(pid).Method == fishing.MethodLure) {
				action = fishing.ActionSkill // ✨ 跟對魚群的絕招
			}
			nv, err := e.f.FishingAction(e.ctx, pid, v.ID, action, v.Turn)
			if err != nil && len(v.FinishOptions) > 0 {
				nv, err = e.f.FishingAction(e.ctx, pid, v.ID, fishing.FinishHaul, v.Turn)
			}
			if err != nil {
				t.Fatal(err)
			}
			v = nv
		}
		if v.Status == "landed" {
			landed++
			simEncounter(e, pid, v, pick)
		}
		e.clock.Advance(4)
		if landed%8 == 0 {
			sell()
		}
	}
	sell()
	baitAfter := e.scalar(`SELECT quantity FROM farm_fishing_gear g JOIN farms f ON f.id = g.farm_id WHERE f.player_id = $1 AND g.gear_code = $2`, pid, c.bait)
	net := e.gold(pid) - gold0 - (baitBefore-baitAfter)*baitPrice
	return net, casts, landed
}
