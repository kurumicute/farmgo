package academy

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"farmgm/internal/game/exploration"
	"farmgm/internal/game/gameerr"
)

// Material 研究要的一種素材。
type Material struct {
	Code string
	Qty  int
}

// defaultMaterials 每條路線的研究素材（管理網站看到、可以修改的就是這種文字）。
var defaultMaterials = map[string]string{
	Plant: "5:木材5、藥草3；10:木材10、藥草6；15:樹脂8、藥草8；20:樹脂12、水晶2；25:藥草15、水晶4；30:水晶6、古木核心2",
	Ranch: "5:木材5、石塊5；10:木材10、石塊10；15:木材15、樹脂5；20:鐵礦8、水晶2；25:木材20、水晶4；30:木材30、古木核心2",
	Craft: "5:石塊8；10:石塊10、鐵礦3；15:鐵礦8、齒輪3；20:銅礦15、齒輪5；25:鐵礦15、水晶4；30:齒輪10、機械核心2",
	Fish:  "5:木材5、藥草2；10:木材10、樹脂5；15:樹脂8、齒輪2；20:樹脂12、水晶2；25:齒輪5、水晶4；30:水晶6、機械核心2",
	Breed: "5:藥草5、樹脂3；10:藥草10、樹脂6；15:樹脂10、水晶2；20:藥草15、水晶3；25:水晶5、古木核心1；30:水晶8、古木核心2",
}

const (
	materialKinds  = 4
	materialMaxQty = 999
)

// materialCode 素材的中文名稱或代碼 → 代碼（假幣可以換金幣，不當素材）。
func materialCode(name string) string {
	for _, code := range exploration.MaterialOrder {
		if code != exploration.FakeCoin && (code == name || exploration.Materials[code].Name == name) {
			return code
		}
	}
	return ""
}

var materialPunct = strings.NewReplacer("：", ":", "；", ";", "，", ",", "、", ",", " ", "", "　", "", "\n", "", "\t", "", "×", "", "x", "")

// ParseMaterials 「5:木材5、藥草3；10:…」→ 等級 → 素材。空字串 = 都不用素材；等級必須是 NodeStep 的倍數。
func ParseMaterials(s string) (map[int][]Material, error) {
	out := map[int][]Material{}
	if len(s) > 2_000 {
		return nil, gameerr.Validationf("文字太長。")
	}
	for _, part := range strings.Split(materialPunct.Replace(s), ";") {
		if part == "" {
			continue
		}
		lv, list, ok := strings.Cut(part, ":")
		level, err := strconv.Atoi(lv)
		if !ok || err != nil || level < NodeStep || level > MaxLevel || level%NodeStep != 0 {
			return nil, gameerr.Validationf("「%s」要寫成「等級:素材數量」，等級是 5、10、15、20、25、30。", part)
		}
		if out[level] != nil {
			return nil, gameerr.Validationf("Lv.%d 重複了。", level)
		}
		items := []Material{}
		for _, x := range strings.Split(list, ",") {
			if x == "" {
				continue
			}
			i := strings.IndexAny(x, "0123456789")
			if i <= 0 {
				return nil, gameerr.Validationf("「%s」要寫成「素材數量」，例如 木材5。", x)
			}
			code := materialCode(x[:i])
			qty, err := strconv.Atoi(x[i:])
			if code == "" {
				return nil, gameerr.Validationf("沒有「%s」這種素材。", x[:i])
			}
			if err != nil || qty < 1 || qty > materialMaxQty {
				return nil, gameerr.Validationf("「%s」的數量要是 1～%d。", x, materialMaxQty)
			}
			if slices.ContainsFunc(items, func(m Material) bool { return m.Code == code }) {
				return nil, gameerr.Validationf("Lv.%d 的「%s」重複了。", level, x[:i])
			}
			items = append(items, Material{code, qty})
		}
		if len(items) > materialKinds {
			return nil, gameerr.Validationf("Lv.%d 最多 %d 種素材。", level, materialKinds)
		}
		out[level] = items
	}
	return out, nil
}

// FormatMaterials ParseMaterials 的反向（依等級排序；沒有素材的等級不寫）。
func FormatMaterials(m map[int][]Material) string {
	var parts []string
	for lv := NodeStep; lv <= MaxLevel; lv += NodeStep {
		if len(m[lv]) == 0 {
			continue
		}
		items := make([]string, len(m[lv]))
		for i, x := range m[lv] {
			items[i] = fmt.Sprintf("%s%d", exploration.Materials[x.Code].Name, x.Qty)
		}
		parts = append(parts, fmt.Sprintf("%d:%s", lv, strings.Join(items, "、")))
	}
	return strings.Join(parts, "；")
}
