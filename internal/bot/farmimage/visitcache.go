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

// visitCacheMax 參觀圖片最多快取幾張（每張約 100–200 KB，最多約 100 MB）。
const visitCacheMax = 512

var visitCache = map[string][]byte{}

// FarmPNGForVisit 參觀用的完整農田圖（內容同 FarmPNGFromStatus），畫面相同時直接回傳快取。
func FarmPNGForVisit(st services.FarmStatus) ([]byte, error) {
	key, err := visitKey(st)
	if err != nil {
		return nil, err
	}
	mu.Lock()
	if len(visitCache) >= visitCacheMax {
		visitCache = map[string][]byte{}
	}
	mu.Unlock()
	return memo(&visitCache, key, func() ([]byte, error) { return FarmPNGFromStatus(st) })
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
