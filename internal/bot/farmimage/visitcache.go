package farmimage

// 參觀農場的圖片快取（Go 版新增，2026-12-04）：很多人參觀同一座農場時，畫面沒變就不重畫。
// 鍵只用「畫出來會不同」的資料：每一格的作物、畫面階段（不是精確的成長百分比）、品質、突變、蜂箱，
// 加上寵物、庭院擺設、主題與寵物造型。超過 visitCacheMax 筆時清空重來（同 decorCache）。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"

	"farmgm/internal/services"
)

// visitCacheMax 農田圖與建築畫面最多快取幾張（每張約 60–200 KB，最多約 100 MB；滿了整批清掉重來）。
const visitCacheMax = 512

var visitCache = map[string][]byte{}

// FarmPNGForVisit 完整農田圖（內容同 FarmPNGFromStatus），畫面相同時直接回傳快取。
// 原本只有參觀別人時使用；2026-12-22 起自己的農田也用（在總覽、農田頁之間切換時畫面多半沒變，不必每次重畫約 60 ms）。
func FarmPNGForVisit(st services.FarmStatus) ([]byte, error) {
	key, err := visitKey(st)
	if err != nil {
		return nil, err
	}
	return cachedView(key, func() ([]byte, error) { return FarmPNGFromStatus(st) })
}

// YardPNGCached 建築畫面（內容同 YardPNG），畫面相同時直接回傳快取（2026-12-22）。
func YardPNGCached(ws services.WorkshopStatus, animals []services.AnimalView) ([]byte, error) {
	key, err := yardViewKey(ws, animals)
	if err != nil {
		return nil, err
	}
	return cachedView(key, func() ([]byte, error) { return YardPNG(ws, animals) })
}

func cachedView(key string, produce func() ([]byte, error)) ([]byte, error) {
	mu.Lock()
	if len(visitCache) >= visitCacheMax {
		visitCache = map[string][]byte{}
	}
	mu.Unlock()
	return memo(&visitCache, key, produce)
}

// yardViewKey 建築畫面上看得到的內容：哪些建築、每台機器的狀態與成品、每隻動物的種類與狀態（依編號排列）。
func yardViewKey(ws services.WorkshopStatus, animals []services.AnimalView) (string, error) {
	m, err := getManifest()
	if err != nil {
		return "", err
	}
	base, err := YardKey(ws.Counts)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "yard|%s|", base)
	for _, mc := range m.machines {
		if o := ws.Busy[mc.Code]; ws.Counts[mc.Code] != 0 && o != nil {
			fmt.Fprintf(&b, "%s/%s/%s;", mc.Code, o.State, o.OutputCode)
		}
	}
	b.WriteString("|")
	sorted := slices.Clone(animals)
	slices.SortStableFunc(sorted, func(x, y services.AnimalView) int { return x.AnimalNo - y.AnimalNo })
	for _, a := range sorted {
		fmt.Fprintf(&b, "%s/%s/%s;", a.Code, a.State, a.ProductCode)
	}
	return b.String(), nil
}

func visitKey(st services.FarmStatus) (string, error) {
	var b strings.Builder
	for _, p := range PlotsFromStatus(st) {
		stage, err := StageOf(p)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "%s/%s/%s/%s/%d;", p.Crop, stage, p.Quality, p.Mutation, p.Hive)
	}
	fmt.Fprintf(&b, "|%v|%q|%s|", st.Pets, st.Decor, st.Theme)
	for _, code := range slices.Sorted(maps.Keys(st.PetSkins)) {
		s := st.PetSkins[code]
		fmt.Fprintf(&b, "%s=%s/%s;", code, s.Hat, s.Color)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:]), nil
}
