package town

// 建設點商店的限定商品（2026-12-26 使用者要求：以前只能換金幣就買得到的消耗品，很少人換）。
//
//   - 每週限量（Specials）：金幣買不到的實用道具，每人每週（台灣時間週一 00:00 重置）最多換幾個。都是遊戲裡原本就有的道具，
//     沒有新的加成。不限量的話，存很多點的人可以一次換光，拍賣的補給箱也會沒人要。
//   - 小鎮收藏（Souvenirs）：名牌、稱號，純外觀，每人 1 次。
//   - 點數與每週上限可以在管理網站調整；點數 0 = 不賣。出航券不賣（使用者要求）。
//
// 這週換了幾個存在 farm_tools（ShopToolCode）的 settings JSON，不用新增資料表。

import (
	"slices"
	"time"

	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/gameerr"
)

// ShopToolCode farm_tools.tool_code。
const ShopToolCode = "town_shop"

// 限定商品的種類。
const (
	KindItem  = "item"  // 素材背包的道具（船上道具，要有漁船才用得到）
	KindPiece = "piece" // 藏寶圖碎片，自選方位
	KindBadge = "badge" // 名牌
	KindTitle = "title" // 稱號
)

// PieceCode 自選方位的藏寶圖碎片。
const PieceCode = "map_piece"

// BadgeCode 小鎮居民名牌（cosmetics.Badges）。
const BadgeCode = "town_citizen"

// Special 一種限定商品。
type Special struct {
	Kind, Code, Emoji, Name string
}

// Specials 每週限量的道具（顯示順序；設定的點數、上限依這個順序）。
var Specials = []Special{
	{KindItem, exploration.FishClip, "🛟", exploration.Materials[exploration.FishClip].Name},
	{KindItem, exploration.FishTrident, "🪝", exploration.Materials[exploration.FishTrident].Name},
	{KindItem, exploration.FishFloat, "🌟", exploration.Materials[exploration.FishFloat].Name},
	{KindPiece, PieceCode, "🧩", "藏寶圖碎片"},
	{KindItem, exploration.FishChart, "🗺️", exploration.Materials[exploration.FishChart].Name},
}

// Souvenirs 小鎮收藏（顯示順序；設定的點數依這個順序）。
var Souvenirs = []Special{
	{KindBadge, BadgeCode, cosmetics.BadgeEmoji(BadgeCode), "小鎮居民"},
	{KindTitle, "小鎮功臣", "🎖️", "小鎮功臣"},
	{KindTitle, "榮譽鎮長", "👑", "榮譽鎮長"},
}

var (
	defaultSpecialPoints  = []int{3, 3, 5, 5, 15}
	defaultSpecialWeekly  = []int{5, 5, 3, 4, 2}
	defaultSouvenirPoints = []int{30, 100, 300}
)

// SpecialOf 依代碼找限定商品：要幾點、每週上限（收藏是 0：每人 1 次）。沒有這種商品或管理網站關掉（0 點）時 ok = false。
func SpecialOf(code string) (sp Special, points, weekly int, ok bool) {
	c := Current()
	match := func(s Special) bool { return s.Code == code }
	if i := slices.IndexFunc(Specials, match); i >= 0 {
		return Specials[i], c.SpecialPoints[i], c.SpecialWeekly[i], c.SpecialPoints[i] > 0 && c.SpecialWeekly[i] > 0
	}
	if i := slices.IndexFunc(Souvenirs, match); i >= 0 {
		return Souvenirs[i], c.SouvenirPoints[i], 0, c.SouvenirPoints[i] > 0
	}
	return Special{}, 0, 0, false
}

func parseSpecials(raw featurecfg.Value, c *Config) (err error) {
	n, m := len(Specials), len(Souvenirs)
	if c.SpecialPoints, err = featurecfg.IntList(raw["special_points"], "建設點限定道具的點數", 0, 1_000_000, n, n); err != nil {
		return err
	}
	if c.SpecialWeekly, err = featurecfg.IntList(raw["special_weekly"], "建設點限定道具的每週上限", 0, 1000, n, n); err != nil {
		return err
	}
	c.SouvenirPoints, err = featurecfg.IntList(raw["souvenir_points"], "小鎮收藏的點數", 0, 1_000_000, m, m)
	return err
}

// ShopState 這週換了幾個限定道具。
type ShopState struct {
	Week string // 哪一週（週一的台灣日期）
	Used map[string]int
}

func weekKey(now time.Time) string { return WeekStart(now).Format(time.DateOnly) }

// ParseShop 讀出 farm_tools 的 settings；不是這一週的紀錄當成沒換過。
func ParseShop(raw map[string]any, now time.Time) ShopState {
	st := ShopState{Week: weekKey(now), Used: map[string]int{}}
	if week, _ := raw["week"].(string); week != st.Week {
		return st
	}
	used, _ := raw["used"].(map[string]any)
	for code, v := range used {
		switch n := v.(type) { // 從資料庫讀回來的 JSON 數字是 float64
		case float64:
			st.Used[code] = max(0, int(n))
		case int:
			st.Used[code] = max(0, n)
		}
	}
	return st
}

// Encode 存進 settings。
func (s ShopState) Encode() map[string]any {
	used := make(map[string]any, len(s.Used))
	for code, n := range s.Used {
		used[code] = n
	}
	return map[string]any{"week": s.Week, "used": used}
}

// Left 這週還能換幾個。
func (s ShopState) Left(code string, weekly int) int { return max(0, weekly-s.Used[code]) }

// CheckWeekly 這週還能不能再換 qty 個。
func (s ShopState) CheckWeekly(sp Special, weekly, qty int) error {
	left := s.Left(sp.Code, weekly)
	switch {
	case left == 0:
		return gameerr.Validationf("「%s」這週已經換滿 %d 個，下週一 00:00（台灣時間）重置。", sp.Name, weekly)
	case qty > left:
		return gameerr.Validationf("「%s」這週還能換 %d 個。", sp.Name, left)
	}
	return nil
}
