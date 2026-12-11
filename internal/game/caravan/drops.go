package caravan

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"farmgm/internal/game/balance"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/gameerr"
)

// Drop 掉落表的一項：權重與數量範圍。
type Drop struct {
	Code      string
	Weight    int
	Low, High int
}

// Baits 可以當獎勵的魚餌（放在釣具，不佔倉庫與素材背包）。名稱與 fishing_gear 的預設名稱相同。
var Baits = map[string]string{"special_bait": "特殊魚餌", "deep_sea_bait": "深海誘餌", "dragon_bait": "龍涎香餌"}

// rewardNames 掉落表可以填的獎勵：山洞素材、幸運香包、寵物零食、化肥、加速沙漏、藏寶圖碎片、稀有魚餌。
// 刻意不放能大量換成金幣的東西（作物、加工品、假幣），商隊不會變成賺金幣的捷徑。
var rewardNames = func() map[string]string {
	out := map[string]string{Fragment: "藏寶圖碎片"}
	for _, code := range exploration.MaterialOrder {
		if code != exploration.FakeCoin {
			out[code] = exploration.Materials[code].Name
		}
	}
	for _, code := range []string{balance.ItemHourglass, balance.ItemFertilizer} {
		out[code] = balance.Items[code].Name
	}
	for _, code := range []string{balance.ItemLuckySachet, balance.ItemPetTreat} {
		out[code] = balance.Goods[code].Name
	}
	for code, name := range Baits {
		out[code] = name
	}
	return out
}()

// RewardName 獎勵的中文名稱。
func RewardName(code string) string {
	if n, ok := rewardNames[code]; ok {
		return n
	}
	return code
}

func rewardCode(name string) string {
	for code, n := range rewardNames {
		if code == name || n == name {
			return code
		}
	}
	return ""
}

const (
	dropKinds  = 10
	dropMaxQty = 100
)

var dropPunct = strings.NewReplacer("：", ":", "；", ";", "～", "-", "~", "-", "–", "-", " ", "", "　", "", "\n", "", "\t", "", "%", "")

// ParseDrops 「樹脂:35:2-4；藥草:35:3-5」→ 掉落表（名稱或代碼:權重:最少-最多）。
func ParseDrops(s string) ([]Drop, error) {
	if len(s) > 2_000 {
		return nil, gameerr.Validationf("文字太長。")
	}
	var out []Drop
	for _, part := range strings.Split(dropPunct.Replace(s), ";") {
		if part == "" {
			continue
		}
		f := strings.Split(part, ":")
		if len(f) != 3 {
			return nil, gameerr.Validationf("「%s」要寫成「名稱:權重:最少-最多」，例如 樹脂:35:2-4。", part)
		}
		code := rewardCode(f[0])
		if code == "" {
			return nil, gameerr.Validationf("「%s」不能當商隊的獎勵。", f[0])
		}
		if slices.ContainsFunc(out, func(d Drop) bool { return d.Code == code }) {
			return nil, gameerr.Validationf("「%s」重複了。", f[0])
		}
		w, err := strconv.Atoi(f[1])
		if err != nil || w < 1 || w > 10_000 {
			return nil, gameerr.Validationf("「%s」的權重要是 1～10000。", f[0])
		}
		a, b, ranged := strings.Cut(f[2], "-")
		if !ranged {
			b = a
		}
		low, err1 := strconv.Atoi(a)
		high, err2 := strconv.Atoi(b)
		if err1 != nil || err2 != nil || low < 1 || high < low || high > dropMaxQty {
			return nil, gameerr.Validationf("「%s」的數量要是 1～%d，最少不能大於最多。", f[0], dropMaxQty)
		}
		out = append(out, Drop{code, w, low, high})
	}
	if len(out) == 0 || len(out) > dropKinds {
		return nil, gameerr.Validationf("要有 1～%d 種獎勵。", dropKinds)
	}
	return out, nil
}

// FormatDrops ParseDrops 的反向。
func FormatDrops(list []Drop) string {
	parts := make([]string, len(list))
	for i, d := range list {
		parts[i] = fmt.Sprintf("%s:%d:%d-%d", RewardName(d.Code), d.Weight, d.Low, d.High)
	}
	return strings.Join(parts, "；")
}

// Reward 換到的一種東西。
type Reward struct {
	Code string `json:"code"`
	Qty  int    `json:"qty"`
}

// Result 一趟的結果。出發時就擲好存進資料庫（領取時才公布）：倉庫放不下時不能靠重新領取來重抽。
type Result struct {
	Robbed  bool     `json:"robbed"`
	LossPct int      `json:"loss_pct"`
	Planned int      `json:"planned"` // 沒被搶時的抽獎次數
	Draws   int      `json:"draws"`
	Items   []Reward `json:"items"`
}

// Roll 擲這一趟的結果：先判斷盜賊，再從路線的掉落表抽 Draws 次（相同的東西合併，依掉落表的順序）。
func (c *Config) Roll(route string, value int64, guard int, rng func() float64) Result {
	r := Result{Planned: c.Draws(route, value)}
	r.Draws = r.Planned
	if rng()*100 < float64(c.Rob[min(max(guard, 0), GuardMax)]) {
		r.Robbed = true
		r.LossPct = c.LossMin + min(c.LossMax-c.LossMin, int(rng()*float64(c.LossMax-c.LossMin+1)))
		r.Draws = max(1, r.Planned*(100-r.LossPct)/100)
	}
	drops := c.Routes[route].Drops
	total := 0
	for _, d := range drops {
		total += d.Weight
	}
	got := map[string]int{}
	for range r.Draws {
		point := rng() * float64(total)
		pick := drops[len(drops)-1]
		for _, d := range drops {
			if point -= float64(d.Weight); point < 0 {
				pick = d
				break
			}
		}
		got[pick.Code] += pick.Low + min(pick.High-pick.Low, int(rng()*float64(pick.High-pick.Low+1)))
	}
	for _, d := range drops {
		if n := got[d.Code]; n > 0 {
			r.Items = append(r.Items, Reward{d.Code, n})
		}
	}
	return r
}
