package bot

// ❓ 釣魚說明（2026-12-21 釣魚深化：面板精簡）：釣魚中心、拉扯、結算畫面只留關鍵資訊，規則和個人紀錄放這一頁，
// 用下拉選單一次看一個主題（和總覽的「說明」一樣）。數字盡量從設定讀，管理網站改了這裡跟著變。

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/seasons"
	"farmgm/internal/services"
)

// fishHelpTopics 主題標題（順序就是選單的值）。
var fishHelpTopics = []string{"📊 我的紀錄", "🎐 等魚上鉤", "🎣 拉扯", "🐟 魚的個性", "🎯 釣法", "🥅 收尾", "🌊 潮汐", "⛵ 出航與保養", "👥 組隊出航", "🌠 深海與傳說海域", "📜 漁會委託", "🎲 事件與遭遇", "🪜 新手逐步開放"}

// legendTopic 「🌠 深海與傳說海域」在 fishHelpTopics 的位置（深海、傳說海域的「說明」直接打開這個主題）。
const legendTopic = "9"

// methodTopic 「🎯 釣法」的位置（海岸、外海的「說明」打開這個）。
const methodTopic = "4"

func (p *Panel) loadFishHelp(ctx context.Context) (any, error) {
	return p.svc().FishingOverview(ctx, p.playerID)
}

func (p *Panel) buildFishHelp(_ context.Context, data any) (*ui.Embed, error) {
	o := data.(services.FishingOverview)
	topic := 0
	if i, err := strconv.Atoi(p.fishHelpTopic); err == nil && i >= 0 && i < len(fishHelpTopics) {
		topic = i
	}
	e := &ui.Embed{Title: p.s("❓ 釣魚說明"), Color: Sea}
	e.AddField(p.s(fishHelpTopics[topic]), p.fishHelpText(topic, o), false) // 選取的主題放在最下方，貼近選單
	options := make([]option, len(fishHelpTopics))
	for i, name := range fishHelpTopics {
		options[i] = option{p.s(name), strconv.Itoa(i), "", ""}
	}
	p.selectMenu(p.s("📚 看其他主題…"), options, func(ctx context.Context, it ui.Interaction, value string) error {
		p.fishHelpTopic = value
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, 1, strconv.Itoa(topic))
	if o.Active { // 從拉扯畫面過來：直接回到釣竿旁（Session 還在）
		p.button(p.s("回到釣竿旁"), func(ctx context.Context, it ui.Interaction) error {
			p.fishCache = nil
			p.goTo(ctx, it, "fish_game", "")
			return nil
		}, btn{emoji: "🎣", style: ui.Success, row: 0})
	}
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: 0})
	return e, nil
}

func (p *Panel) fishHelpText(topic int, o services.FishingOverview) string {
	switch topic {
	case 0: // 從釣魚中心搬過來的：季節、這次魚餌的機率、基礎成功率、個人紀錄
		st := o.Stats
		rate := "—"
		if st.Sessions != 0 {
			rate = fmt.Sprintf("%d%%", st.Landed*100/st.Sessions)
		}
		return p.f("%s（部分魚只在特定季節或時段出現，見魚類圖鑑）\n🎲 這次魚餌的出現機率：%s\n✅ 基礎成功率 **%d%%**（稀有度只影響拉扯難度）\n"+
			"📊 釣魚 %d 次｜成功 %d（%s）｜🟡 傳說 %d",
			seasons.NowTextLang(p.lang, time.Now()), p.chanceText(o), o.BaseSuccessPct, st.Sessions, st.Landed, rate, st.Legendary)
	case 1:
		return p.s("🌊 平靜 → 🎐 浮標動了一下（試探，先別拉）→ 🔻 浮標沉下去 → 馬上按「🎣 拉竿」\n" +
			"・試探時拉竿會把魚嚇跑，要重等幾秒；同一竿嚇跑 2 次魚就走了\n" +
			"・🦈 猛咬的魚直接沉；🧠 很警戒的魚試探比較多次；🐢 慢慢拖走的魚反應時間比較長\n" +
			"・⚓ 底釣看「📳 竿尖」；🎣 路亞沒有試探，「✋ 手上一沉」就拉")
	case 2:
		return p.s("⭐ 照 💬 提示操作最穩\n" +
			"・🎣 收線：成功算 1 下；連續收線張力會越來越高（🔥×N）\n" +
			"・⏳ 等待：張力下降　・↩️ 放線：張力大降，但魚會游遠\n" +
			"・魚竄向一邊：一定要壓同方向（算 1 下），按其他鍵都會被扯\n" +
			"・🪢 張力滿了會斷線（快滿的時候會出現 ⚠️）；一直放線、按錯方向，魚會游遠逃走\n" +
			"・拉扯沒有時間限制；畫面沒反應時重新開啟面板就能接著拉\n" +
			"・🛑 收竿放棄要按兩次；想按一次就放棄，到釣魚中心關掉「放棄要確認」")
	case 3:
		return p.s("每種魚有自己的個性，拉扯中的招式會直接寫在 💬 提示：\n" +
			"🐟 群游：少拉 1 下　🪨 鑽洞：只能 ⏳ 等待\n🚀 衝刺：連續放線或等待　🐬 跳躍：這回合一定要放線\n" +
			"🦈 翻滾：竄動比較多　🌀 纏繞：同方向連壓 2 次\n🐢 笨重：多拉 2 下　🦑 噴墨：下一回合看不到提示，不確定就等待\n" +
			"🐋 巨物：很少見、特別重、售價 ×2，要多拉幾下\n📖 釣到過的魚，圖鑑會寫牠的個性、在哪一層、愛哪種潮汐")
	case 4: // 2026-12-30：海岸以上按釣法按鈕拋竿，跟對魚群有加成
		coast, _ := boat.SchoolOf(fishing.SpotCoast)
		off, _ := boat.SchoolOf(fishing.SpotOffshore)
		return p.f("有漁船以後可以換釣法（小溪在選單換，海岸以上直接按 3 顆釣法按鈕拋竿，魚餌自動換好）：\n"+
			"🎈 浮釣：上層的魚比較多，浮標最好判斷（深海是 🎈 懸浮釣：中層的魚比較多）\n"+
			"⚓ 底釣：底層的魚比較多、比較容易遇到巨物，上鉤稍慢\n"+
			"🎣 路亞：要有假餌、不扣魚餌（斷線或魚逃走才掉 1 個）；掠食魚比較多、上鉤快，但拉扯多 1 下\n"+
			"**🧭 魚群動向**：魚群會換地方（海岸每 %d 分鐘、外海每 %d 分鐘），跟著換釣法：\n"+
			"　浮在水面附近 → 🎈　沉在海底 → ⚓　正在追獵物 → 🎣\n"+
			"・跟對：海岸 %s、外海 %s，上鉤快 %d%%，拉扯時可以用 %d 次絕招\n"+
			"・✨ 絕招：🎈 順浪＝%s；⚓ 定錨＝%s；🎣 連抽＝%s\n"+
			"・沒跟對也照常釣，沒有損失；用哪種魚餌都有加成，假餌在海岸等於特殊魚餌",
			coast.Minutes, off.Minutes, matchText(coast.RareBP, coast.EpicBP), matchText(off.RareBP, off.EpicBP), coast.WaitPct,
			boat.Current().Legend.SchoolSkills, p.s(fishing.SkillHints[fishing.MethodFloat]), p.s(fishing.SkillHints[fishing.MethodBottom]),
			p.s(fishing.SkillHints[fishing.MethodLure]))
	case 5:
		return p.f("「還要拉 1 下」時可以選怎麼收尾：\n"+
			"🥅 抄網：一定撈得起來、品相 +1（%d kg 以下的魚）\n"+
			"🪝 魚鉤叉：大魚一定拉得上來，品相 −1\n"+
			"💪 直接拉起：連竿 +2，但越重的魚越可能在最後掉\n"+
			"（新手前 %d 條魚不用選，直接拉起）", fishing.NetMaxG/1000, boat.NoviceCatches)
	case 6:
		return p.s("只有 🌊 海岸有潮汐，每 3 小時換一次（台灣時間）：\n" +
			"🌊 漲潮（0–3、6–9、12–15、18–21 點）：稀有、史詩魚變多，漲潮魚比較常出現\n" +
			"🏖️ 退潮（3–6、9–12、15–18、21–24 點）：上鉤比較快，退潮魚比較常出現\n" +
			"釣魚中心第一行會寫現在是哪種潮汐、什麼時候結束；也可以設定漲潮提醒")
	case 7:
		c := boat.Current()
		fees := make([]string, len(c.Upkeep.Fees))
		for i, f := range c.Upkeep.Fees {
			fees[i] = money(f)
		}
		return p.f("⛵ 外海要專業漁船、🌀 深海要深海探測、🌠 傳說海域要星海方舟（只能組隊）；要裝 🦑 深海誘餌以上（或鐵板假餌）\n"+
			"・每次出航 %d 分鐘，期間拋的竿都在那個釣點；每天最多 %d 次（台灣時間 00:00 重置）\n"+
			"・出航要付出航費；回來後要等漁船整備好才能再出航\n"+
			"・🧭 出航中不能在岸上的商店買東西；船上的航海船商有賣魚餌、釣具、船上道具，貴 %d%%\n"+
			"・🔧 每出航 %d 次要保養一次（外海／深海以上：%s 金幣），保養完才能再出航",
			c.TripMinutes, c.TripsPerDay, c.MerchantPct, c.Upkeep.Every, strings.Join(fees, p.s("／")))
	case 8: // 組隊出航（2026-12-22）
		c := boat.Current()
		return p.f("🚢 1～%d 人一起出航，不限群組，每人都付出航費；%d 分鐘沒出發就解散、不扣錢\n"+
			"・船長要有到得了的漁船，或 1 張 🎫 出航券（漁船整備中也能用；農場等級和單人出航相同）\n"+
			"・船員不用有船，農場等級低 %d 級就能上船（外海 Lv.%d、深海 Lv.%d、傳說海域 Lv.%d）；自己的船在整備中也能上別人的船\n"+
			"・全船都有船長那艘船的效果（上鉤等待 −%d%%；❄️ 冷藏艙以上魚價 +%d%%），船上道具各用各的\n"+
			"・大家釣的魚先放 📦 共用魚艙（用船長的，在漁船頁升級，最多 %d 格）\n"+
			"・回航後自動賣掉分錢：自己釣的錢歸自己，船員給船長 %d%%（船長可以改收 %d%%）；全船最貴的那條由釣到的人帶走，不抽成\n"+
			"・單人、組隊合計每天 %d 次",
			c.Party.MaxCrew, c.Party.RecruitMinutes, boat.CrewLevelCut, boat.CrewFarmLevel(fishing.SpotOffshore), boat.CrewFarmLevel(fishing.SpotAbyss),
			boat.CrewFarmLevel(fishing.SpotLegend), c.SpeedPct, c.ColdPct,
			boat.HoldCapacity(boat.HoldMax()), c.Party.SharePct, c.Party.Share(true), c.TripsPerDay)
	case 9: // 🌠 深海的魚群動向、傳說海域（2026-12-28）
		c := boat.Current().Legend
		return p.f("**🌀 深海**：魚群每 %d 分鐘換地方，跟著換釣法（海底 ⚓、中層 🎈、追獵物 🎣）稀有、史詩變多，上鉤也快 %d%%，拉扯時可以用絕招；沒跟對會慢一點\n"+
			"**🌠 傳說海域**：每人每天 1 次（算在每天的出航次數裡），最多 %d 人\n"+
			"・👁️ 魚影：越大越稀有\n"+
			"・🌌 星光：三種釣法沒有對錯，各有 10 種魚。釣上來時星光越亮，魚賣得越貴\n%s\n"+
			"・🌀 換層：稀有以上的魚會游到別的地方，選一個跟上去，都算拉到 1 下：%s\n"+
			"・✨ 絕招：🎈 順浪＝%s；⚓ 定錨＝%s；🎣 連抽＝%s\n"+
			"・🔮 共鳴：每釣上來 1 條 +1，滿 %d 格下一個魚影至少史詩\n"+
			"・還沒上鉤就收竿，魚影不會變；上鉤後放棄，下一個一定是普通魚",
			c.SchoolMinutes, c.MatchWaitPct, boat.MaxCrew(fishing.SpotLegend), p.betLines(), p.shiftHints(), p.s(fishing.SkillHints[fishing.MethodFloat]),
			p.s(fishing.SkillHints[fishing.MethodBottom]), p.s(fishing.SkillHints[fishing.MethodLure]), c.Combo)
	case 10:
		q := boat.Current().Quests
		return p.f("📜 漁會每天（台灣時間 00:00）給 %d 個委託，買了漁船才開放；還沒有漁船時先做 📘 教學委託\n"+
			"・釣魚時自動記進度，完成後到「📜 委託」領金幣或道具\n"+
			"・🧺 交魚的委託看價值，魚越大條、品相越好算越多；領獎時從最便宜的開始收，並用售價的 %d%% 付錢\n"+
			"・不想做的委託可以花金幣換一個（每天第一次 %s 金幣，越換越貴；教學委託不能換）",
			boat.QuestsPerDay, q.DeliverPct, money(q.RerollCostAt(0)))
	case 11: // 🎲 隨機事件與遭遇（2026-12-28）
		e := boat.Current().Events
		return p.f("**隨機事件**：海岸以上釣到魚時偶爾發生（海岸 %s%%、外海和深海 %s%%），直接生效\n"+
			"**🎲 遭遇**：釣到魚後偶爾出現（小溪 %s%%、海岸 %s%%、外海和深海 %s%%、傳說海域 %s%%），自己選一個做法；不選的話再按一次拋竿就略過，沒有損失\n"+
			"・📦 三個漂流箱：選 1 個，三個機會一樣\n"+
			"・🐙 章魚猜拳：看牠的腳猜牠要出什麼\n"+
			"・🦦 水獺換石頭：用 %d 個魚餌換，%d%% 是寶石\n"+
			"・🧓 老漁夫的挑戰：付押金，下一竿 ⭐⭐⭐ 就拿回 %d 倍\n"+
			"・🌫️ 起霧了：有魚的那邊會有動靜\n"+
			"・🐢 受困的海龜、🧜 遠處的歌聲、🌠 流星劃過：要穩還是要拚，自己決定\n"+
			"**🌠 傳說海域**沒有隨機事件，遭遇都是自己選：按鈕越右邊越刺激（老漁夫、歌聲、流星也會出現）\n"+
			"・🗝️ 寶箱：🪵 一定有、🥈 %d%%、🌟 %d%%（金幣最多）\n"+
			"・🗿 石門：每道 %d%% 會開，金幣 ×%s，最多 %d 道；隨時可以拿了就走\n"+
			"・⚖️ 天秤：🫧 共鳴 +%d、🌊 %d%% +%d、🌌 %d%% 滿格，不然歸零\n"+
			"・🐋 鯨魚：🎵 魚影至少稀有、🌊 %d%% 史詩、🌌 %d%% 傳說，沒跟上就小一號\n"+
			"・👻 貝殼：三個猜一個，猜中拿回 %s 倍；🪞 鏡子：剛釣到的魚 %d%% 變成 ×%s，不然 ×%s",
			boat.BPText(e.CoastBP), boat.BPText(e.TripBP), boat.BPText(e.EncounterBP[0]), boat.BPText(e.EncounterBP[1]), boat.BPText(e.EncounterBP[2]),
			boat.BPText(e.EncounterBP[3]), boat.OtterBait, boat.OtterWinPct, boat.DarePrizeMul, boat.ChestSilverOdds, boat.ChestStarOdds, boat.GateOdds, boat.BPText(boat.GateGrowPct), boat.GateDoors,
			boat.ScaleSmall, boat.ScaleMidOdds, boat.ScaleMid, boat.ScaleBigOdds, boat.WhaleDiveOdds, boat.WhaleRideOdds,
			boat.BPText(boat.GhostPrizePct), boat.MirrorOdds, boat.BPText(boat.MirrorBright), boat.BPText(boat.MirrorDim))
	default:
		return p.f("剛開始只要專心看浮標、照提示拉：\n"+
			"・前 %d 條魚只會遇到 🐟 群游、🪨 鑽洞這兩種好懂的個性，最後 1 下也不用選收尾\n"+
			"・釣滿 %d 條以後，其他個性和 🥅 抄網收尾一起開放（結算畫面會寫「🆕 解鎖了」）\n"+
			"・買了漁船：可以選釣法、到海岸、開放每日漁會委託\n"+
			"・漁船升級：外海、深海、傳說海域出航", boat.NoviceCatches, boat.NoviceCatches)
	}
}
