package boat

import (
	"slices"
	"testing"
)

// 管理網站以前存的快照只有 3 種道具的價格：讀得出來，新道具用預設價格（2026-12-26）。
func TestOldItemPricesGetNewDefault(t *testing.T) {
	v := defaults()
	v["item_prices"] = []int{1, 2, 3}
	c, err := parse(v)
	if err != nil || !slices.Equal(c.ItemPrices, []int{1, 2, 3, 5_000}) {
		t.Fatal(c, err)
	}
	v["item_prices"] = []int{1, 2}
	if _, err := parse(v); err == nil {
		t.Fatal("價格少於 3 個要擋下來")
	}
}
