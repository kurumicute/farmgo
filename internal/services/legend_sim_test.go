package services

// 💰 收入模擬：🌠 傳說海域與 🌀 深海的魚群動向（2026-12-28），對照設計「收入」。跑法和 income_sim_test.go 一樣。

import (
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
)

// TestLegendIncomeSimulation 一個人、全部道具，一般玩家（竄動 6% 按錯、每回合 3 秒、每竿之間 4 秒）。
// FARMGM_INCOME_SIM_SEED 換一批亂數（分開同時跑時用）；FARMGM_INCOME_SIM_ENCOUNTERS=1 會遇到 🎲 遭遇，看提示選（見 simEncounter）。
func TestLegendIncomeSimulation(t *testing.T) {
	if os.Getenv("FARMGM_INCOME_SIM") == "" {
		t.Skip("收入模擬要跑很久：設定 FARMGM_INCOME_SIM=1 才跑")
	}
	runs, base := 3, 0
	if n, err := strconv.Atoi(os.Getenv("FARMGM_INCOME_SIM_RUNS")); err == nil && n > 0 {
		runs = n
	}
	if n, err := strconv.Atoi(os.Getenv("FARMGM_INCOME_SIM_SEED")); err == nil {
		base = n
	}
	for _, c := range []struct {
		name  string
		spot  int
		right float64 // 選對釣法、引魚動作的機率（0 = 一直用底釣）
	}{
		{"傳說海域亂選", fishing.SpotLegend, 1.0 / 3}, {"傳說海域對7成", fishing.SpotLegend, 0.7},
		{"傳說海域對9成", fishing.SpotLegend, 0.9}, {"傳說海域全對", fishing.SpotLegend, 1},
		{"深海一直底釣", fishing.SpotAbyss, 0}, {"深海跟對9成", fishing.SpotAbyss, 0.9},
	} {
		t.Run(c.name, func(t *testing.T) {
			var gross, net, casts, landed int
			met = metCount{}
			for run := range runs {
				g, n, k, l := simulateAimTrip(t, c.spot, c.right, uint64((base+run)*7919+1))
				gross, net, casts, landed = gross+g, net+n, casts+k, landed+l
			}
			t.Logf("SIM %s 趟 %d 魚價 %d 淨 %d 竿 %d 上岸 %d", c.name, runs, gross/runs, net/runs, casts, landed)
			t.Logf("MET %s 趟 %d 次 %d 金幣 %d 道具 %d 魚餌 %d", c.name, runs, met.n, met.gold, met.items, met.bait)
		})
	}
}

// metCount 模擬時遇到的遭遇合計（金幣含賭金與獎金）。
type metCount struct{ n, gold, items, bait int }

var met metCount

// TestEncounterIncomeSimulation 🎲 遭遇（2026-12-28）在小溪、海岸每小時多多少收入。
func TestEncounterIncomeSimulation(t *testing.T) {
	if os.Getenv("FARMGM_INCOME_SIM") == "" || os.Getenv("FARMGM_INCOME_SIM_ENCOUNTERS") == "" {
		t.Skip("收入模擬要跑很久：設定 FARMGM_INCOME_SIM=1、FARMGM_INCOME_SIM_ENCOUNTERS=1 才跑")
	}
	runs, _ := strconv.Atoi(os.Getenv("FARMGM_INCOME_SIM_RUNS"))
	base, _ := strconv.Atoi(os.Getenv("FARMGM_INCOME_SIM_SEED"))
	runs = max(1, runs)
	for _, c := range []simCase{
		{"小溪", fishing.SpotCreek, false, time.Hour, "worm_bait", "bamboo_rod", "basic_line", 0, 1, "", 24.3, false},
		{"海岸", fishing.SpotCoast, false, time.Hour, "special_bait", "legend_rod", "heavy_line", 1, 1, "", 27, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var net, casts, landed int
			met = metCount{}
			for run := range runs {
				n, k, l := simulateIncome(t, c, uint64((base+run)*7919+c.spot+1))
				net, casts, landed = net+n, casts+k, landed+l
			}
			t.Logf("SIM %s 趟 %d 魚價 %d 淨 %d 竿 %d 上岸 %d", c.name, runs, net/runs, net/runs, casts, landed)
			t.Logf("MET %s 趟 %d 次 %d 金幣 %d 道具 %d 魚餌 %d", c.name, runs, met.n, met.gold, met.items, met.bait)
		})
	}
}

// simEncounter 遇到遭遇時選一個做法：有提示的 9 成看對，挑戰一律接受，其他選最賺的；看說明、按按鈕多花 4 秒，謎題 12 秒。
func simEncounter(e *env, pid int64, v FishingView, rng func() float64) {
	if strings.Contains(v.Boat, "🧓 挑戰成功") {
		met.gold += e.scalar("SELECT gold_delta FROM game_transactions WHERE item_code = 'event_dare' ORDER BY id DESC LIMIT 1")
	}
	if v.Encounter == nil {
		return
	}
	en := *e.boatState(pid).Encounter
	if e.clock.Advance(4); boat.IsPuzzle(en.Code) {
		e.clock.Advance(8) // 謎題要想一下
	}
	choice := map[string]string{boat.EnCrates: "left", boat.EnOtter: "trade", boat.EnDare: "accept", boat.EnTurtle: "untie", boat.EnSiren: "follow", boat.EnMeteor: "fish"}[en.Code]
	if en.Answer != "" {
		if choice = en.Answer; rng() > 0.9 {
			choice = en.Choices()[int(rng()*float64(len(en.Choices())))].Code
		}
	}
	bag := func() (n int) {
		for _, code := range boat.BottleItems {
			n += e.itemQty(pid, code)
		}
		return n
	}
	gold, items, bait := e.gold(pid), bag(), e.baitLeftAll(pid)
	e.view(e.f.AnswerEncounter(e.ctx, pid, v.ID, choice))
	met.n, met.gold, met.items, met.bait = met.n+1, met.gold+e.gold(pid)-gold, met.items+bag()-items, met.bait+bait-e.baitLeftAll(pid)
}

func (e *env) baitLeftAll(pid int64) int {
	return e.scalar("SELECT coalesce(sum(quantity), 0)::int FROM farm_fishing_gear WHERE kind = 'bait' AND farm_id = (SELECT id FROM farms WHERE player_id = $1)", pid)
}

// simulateAimTrip 一趟 30 分鐘：(魚價合計, 淨收入, 竿數, 上岸數)。
func simulateAimTrip(t *testing.T, spot int, right float64, seed uint64) (int, int, int, int) {
	e := setup(t)
	fishing.HabitsEnabled = true
	boat.EncountersEnabled = os.Getenv("FARMGM_INCOME_SIM_ENCOUNTERS") != ""
	e.f.FishingRng = rand.New(rand.NewPCG(seed, 99)).Float64
	rng := rand.New(rand.NewPCG(seed, 7)).Float64                      // 玩家的判斷
	start := time.Date(2026, 12, 23, 9, 0, int(seed%600), 0, time.UTC) // 每趟的出發時間不同：魚群換地方的順序跟著不同
	e.clock.Set(start)
	pid := e.sailor(max(5, boat.NeedLevel(spot)), "deep_sea_bait")
	e.setGold(pid, 10_000_000)
	for _, code := range []string{"deep_sea_rod", "titanium_line"} {
		e.ok(e.a.BuyFishingGear(e.ctx, pid, code, 1))
		e.ok(e.f.EquipFishingGear(e.ctx, pid, code))
	}
	e.ok(e.a.BuyFishingGear(e.ctx, pid, "deep_sea_bait", 200))
	e.ok(e.f.BuyFishingGear(e.ctx, pid, boat.JigCode, 200))
	e.ok(e.f.EquipFishingGear(e.ctx, pid, "deep_sea_bait"))
	baits := func() (cost int) {
		for _, code := range []string{"deep_sea_bait", boat.JigCode} {
			cost += e.gearQty(pid, code) * e.scalar(`SELECT price FROM fishing_gear WHERE code = $1`, code)
		}
		return cost
	}
	bait0, gold0 := baits(), e.gold(pid)
	e.ok(e.f.SetFishingSpot(e.ctx, pid, fishing.SpotCoast))
	useItems(e, pid, []string{boat.ItemPowder, boat.ItemLamp, boat.ItemIce})
	e.ok(e.f.CreateParty(e.ctx, pid, spot))
	e.ready(pid)
	end := start.Add(time.Duration(boat.Current().TripMinutes) * time.Minute)
	pick := func(answer string, all []string, p float64) string { // p 的機率選對，不然從其他的挑一個
		if rng() < p {
			return answer
		}
		other := slices.DeleteFunc(slices.Clone(all), func(a string) bool { return a == answer })
		return other[int(rng()*float64(len(other)))]
	}
	casts, landed := 0, 0
	for e.clock.Now().Before(end) {
		method := fishing.MethodBottom
		if spot == fishing.SpotLegend {
			shadow := e.boatState(pid).Shadow.Fish
			layer := e.text("SELECT layer FROM fish_types WHERE code = $1", shadow)
			method = pick(fishing.HomeMethod(layer), fishing.Methods, right)
		} else if right > 0 {
			school, _ := e.boatState(pid).School(e.clock.Now())
			method = pick(school, fishing.Methods, right)
		}
		v := e.view(e.f.StartFishingWith(e.ctx, pid, method))
		if v.Phase != "waiting" {
			t.Fatalf("%s %+v", v.Phase, v)
		}
		if v.BiteAt.After(end) {
			break
		}
		casts++
		e.clock.Set(v.BiteAt.Add(800 * time.Millisecond))
		v = e.view(e.f.HookFish(e.ctx, pid, v.ID))
		if spot == fishing.SpotAbyss && v.Phase == "fighting" && v.Rarity == "common" && rng() < 0.8 { // 正式環境實測：8 成的普通魚直接放棄
			e.clock.Advance(2)
			e.giveUp(pid, v)
			e.clock.Advance(4)
			continue
		}
		for range 300 {
			if v.Phase != PhaseTease && v.Phase != "fighting" {
				break
			}
			e.clock.Advance(3)
			var action string
			s := e.lastState(pid)
			switch {
			case v.Phase == PhaseTease:
				action = pick(fishing.TeaseActions[s.TeaseCue/3], fishing.TeaseActions, max(right, 1.0/3))
			case s.Shifting():
				action = pick(*s.Dodge, fishing.ShiftActions, 0.94)
			case s.Dodge != nil:
				action = pick(*s.Dodge, []string{"left", "right"}, 0.94)
			case len(v.FinishOptions) > 0:
				if action = fishing.FinishHaul; v.FinishOptions[0] != fishing.FinishGaff {
					action = v.FinishOptions[0]
				}
			default:
				action = fishing.SmartAction(v.PolicyState(), fishing.Difficulty{}, nil)
				if v.SkillReady && (action == "reel") == (s.Method == fishing.MethodLure) {
					action = fishing.ActionSkill
				}
			}
			v = e.view(e.f.FishingAction(e.ctx, pid, v.ID, action, v.Turn))
		}
		if v.Status == "landed" {
			landed++
			simEncounter(e, pid, v, rng)
		}
		e.clock.Advance(4)
	}
	e.clock.Set(end.Add(time.Hour))
	r := e.report(pid)
	if !r.Settled {
		t.Fatal("沒有結算")
	}
	gross := r.Sold
	if r.Best != nil {
		gross += r.Best.Price
	}
	up := boat.Current().Upkeep
	net := e.gold(pid) - gold0 - r.Sold + gross - (bait0 - baits()) - up.Fees[1]/up.Every
	return gross, net, casts, landed
}
