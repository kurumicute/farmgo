package services

import (
	"testing"

	"farmgm/internal/game/academy"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/caravan"
	"farmgm/internal/game/npcorder"
	"farmgm/internal/game/treasure"
)

// TestItemNameBuiltin 沒有資料庫目錄（names 為 nil）時，配方、學院素材、NPC 訂單、寶藏、商隊獎勵用到的物品都要有中文名稱，
// 不能顯示成英文代碼（物品用途頁曾把幸運香包的原料顯示成「wool」）。
func TestItemNameBuiltin(t *testing.T) {
	codes := map[string]string{}
	for k, r := range balance.Recipes {
		for c := range r.Inputs {
			codes[c] = "recipe " + k
		}
		codes[r.Output] = "recipe out " + k
	}
	for b, lv := range academy.Current().Materials {
		for _, ms := range lv {
			for _, m := range ms {
				codes[m.Code] = "academy " + b
			}
		}
	}
	for _, n := range npcorder.NPCs {
		for _, c := range n.Likes {
			codes[c] = "npc"
		}
	}
	for _, s := range treasure.Sites {
		for _, d := range s.Drops {
			codes[d.Item] = "treasure"
		}
	}
	for c := range caravan.Baits {
		codes[c] = "bait"
	}
	codes[caravan.Fragment] = "fragment"
	for c, src := range codes {
		if ItemName(c, nil) == c {
			t.Errorf("%s (%s) 沒有中文名稱", c, src)
		}
	}
}
