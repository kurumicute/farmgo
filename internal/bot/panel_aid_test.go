package bot

import (
	"strconv"
	"testing"

	"farmgm/internal/bot/ui"
)

// 送禮與互助頁（2026-11-17）：選對象 → 送禮、幫忙拔草；門檻不足時說明原因。
func TestAidPage(t *testing.T) {
	e := setup(t)
	a := e.makePlayer(alice, guildA, "阿明")
	b := e.makePlayer(bob, guildA, "小美")
	pa, pb := a.panel.playerID, b.panel.playerID

	a.goPage("aid")
	contains(t, a.Text, "Lv.5", "先用第一個選單選一位玩家")
	e.exec("UPDATE farms SET level = 5, created_at = '2025-01-01'")
	e.setInventory(pa, "wheat", 20)
	before := e.gold(pb)
	a.goPage("aid")
	a.choose("選擇要送禮或幫忙的玩家", fmtID(pb))
	contains(t, a.Text, "小美", "0 格生長中")
	a.choose("選擇要送給 小美的農場 的作物", "wheat") // 先選作物、再選數量（2026-12-08）
	contains(t, a.Text, "要送幾個 **小麥** 給 **小美的農場**", "1～10 個")
	if e.gold(pb) != before { // 送出時雙方都會拿到金幣
		t.Fatal("選數量之前不應該送出")
	}
	var m *ui.Modal
	for _, en := range a.click("自訂數量").Entries() {
		m = en.Modal
	}
	it := a.interaction()
	e.cmds.Registry.DispatchModal(e.ctx, it, m.CustomID(), []string{"3"})
	a.update(it)
	contains(t, a.Text, "已送 3 個小麥給 小美的農場", "雙方各得 30 金幣")
	if e.produceQty(pb) != 3 || e.gold(pb) != before+30 {
		t.Fatal(e.produceQty(pb), e.gold(pb))
	}
	if a.selectMenu("選擇要送給") != nil {
		t.Fatal("送過禮後不應該再出現送禮選單")
	}
	if !a.button("幫 小美的農場 拔草").Disabled {
		t.Fatal("對方沒有生長中的作物，按鈕應該停用")
	}
	// 對方種下並澆水後，幫他拔草
	b.goPage("plots")
	b.choose("選擇作物", "wheat")
	b.click("全部澆水")
	a.click("重新整理")
	a.click("幫 小美的農場 拔草")
	contains(t, a.Text, "已幫 小美的農場 拔草", "剩餘生長時間減少 10%", "雙方各得 20 金幣")
	if !a.button("幫 小美的農場 拔草").Disabled {
		t.Fatal("今天已經幫過，按鈕應該停用")
	}
	// 幫完忙直接按讚（2026-12-25）
	likes := e.gold(pa)
	a.click("按讚（+")
	contains(t, a.Text, "👍", "今天還能按 4 次")
	if !a.button("今天已按讚").Disabled || e.gold(pa) <= likes {
		t.Fatal("按過讚後按鈕應該停用，並拿到金幣")
	}
	e.checkLedger()
}

func fmtID(id int64) string { return strconv.FormatInt(id, 10) }
