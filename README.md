# farmgm（Go 版）

農場經營遊戲的 Go 重構，來源是 Python 專案 `farmgmdiscordb-feature-exploration-update`。範圍是農場相關功能與音樂（`internal/music`，Lavalink）；CMD（`app/cli`）決定不移植。

詳細進度、與 Python 版的差異、測試方式與檔案雜湊，請看 [`Go重構進度說明.md`](Go重構進度說明.md)。

## 目前狀態（2026-11-13）

**程式已全部移植**（網站、介紹網站、Discord 面板與 Bot、音樂），**2026-11-12 正式環境已切換成 Go 版**（web、site、bot、redis）。切換方式與改回 Python 的條件見下方「Docker／正式環境」。

**種子實驗室（2026-11-13，Go 版新增）**：農場 Lv.5 花 5,000 金建造，鑑定、雜交（12 種雜交作物，售價 = 雙親 × 1.5）、突變研究、培育紀錄、分享種子（沒有實驗室也能收）、菇類與特殊種子圖鑑、10 個成就；所有數值可在管理網站「新功能設定 → 種子實驗室」調整。設計與流程圖見 [`種子實驗室流程圖.md`](種子實驗室流程圖.md)。**需要 Migration 0039**（在 Python 專案），正式環境要先升級資料庫，Go 版才會通過啟動檢查。

| 階段 | 內容 | 狀態 |
| --- | --- | --- |
| 1 | 遊戲規則（`app/game/`）、設定、時鐘 | ✅ 完成 |
| 2 | 資料庫核心、60 張表的模型、29 個 repositories（另加種子實驗室 5 張表） | ✅ 完成 |
| 3 | 11 個服務（交易、鎖定、交易紀錄、一鍵操作）與死結重試 | ✅ 完成 |
| 4 | 監控／管理網站、介紹網站 | ✅ 完成 |
| 5 | Discord 農場面板（含農田圖片合成）、Bot 與音樂 | ✅ 完成；2026-11-12 正式環境已切換成 Go 版 |
| 6 | CMD | ❌ 不移植 |

## Go 版新增（Python 沒有）

- 果醬工坊多了番茄醬、葡萄果醬、南瓜果醬、西瓜果醬。**用 Go 版 Bot 做過新果醬後就不能再切回 Python 版 Bot**（Python 不認得這些代碼）。
- 地下菇房（農場 Lv.4 開放，入口在「🌱 農田」頁）：菇種由上方農田的作物決定，投入探險帶回的木屑提高稀有菇機率；菇可以直接賣或在烘焙坊做料理。不需要 Migration，但和新果醬一樣，有玩家取得後就不能切回 Python 版 Bot。
- 選用的 Redis（`REDIS_URL`、`deploy/docker-compose.redis.yml`）：管理網站修改目錄或規則設定後，Bot 立即套用。
- 選用的 top.gg（`TOPGG_TOKEN`）：Bot 重開時與每天台灣時間 00:00 上傳伺服器數。
- 選用的新成員自動身分組（`DISCORD_JOIN_ROLES=伺服器ID:身分組ID`，多組以逗號分隔）：要同時設 `DISCORD_MEMBERS_INTENT=true`（Developer Portal 開啟 Server Members Intent）；Bot 要有「管理身分組」權限，且自己的身分組排在要給的身分組上面。已經有這個身分組的成員與 Bot 帳號不給。
- 選用的面板圖片網址（`PANEL_IMAGE_BASE_URL`，介紹網站對外的 https 網址）：山洞、商店、世界 Boss、寶藏這些固定場景圖改放網址（`/img/scene/…`），不必每次上傳；Bot 每 5 分鐘確認網站正常，不正常時自動改回上傳。
- 市場價格與商店種子隨季節變動：非當季作物售價 +30%，商店只賣當季種子。
- 牧場加工可以取消單一訂單（退回原料，後面的訂單往前遞補）。
- 所有種子改放素材背包（不佔倉庫），素材背包預設上限 1,000。**與 Python 版不同**。
- 管理網站「新功能設定」可以調整探險、地下菇房、改名與擴充（土地、倉庫、素材背包）、設施與道具價格等規則（存在 `feature_settings`，不需要 Migration）。
- 偷菜名單不列出沒有成長中或成熟作物的玩家。
- 種子實驗室（Migration 0039）：特殊種子的基因、雜交作物、夜光／豐收／水晶突變、分享種子；育苗（Migration 0040）。
- 自動釣魚機與魚簍升級（Migration 0041）：`farms.fish_basket_level`、`farm_fish.session_id` 可為 NULL、`farm_fish.auto`。
- 每日天氣（`internal/game/weather`，不寫資料庫）：晴天加速、雨天自動澆水與釣魚稀有度提高、暴風每格吹走 1 個（防守設施可擋下），顯示在總覽頁底部。
- 實驗室擴充與農場裝飾（Migration 0042）：`seed_labs.library_level`、`seed_labs.extra_slots`、新表 `farm_decorations`。
- 送禮與互助（Migration 0044）：交易類型 `aid_gift`、`aid_water`，新表 `aid_logs`；同伺服器玩家互送一份作物、幫忙澆水，雙方各得少量金幣，有等級、農場天數與每日上限（管理網站可調整）。
- 加工設施升級（Migration 0043）：`farm_buildings.level`，磨坊、烘焙坊、果醬工坊最多 3 級，加工時間 -15%／-40%／-60%。
- 乳品工坊、限時增益道具、兔子／小鳥／刺蝟（Migration 0045）：放寬 `farm_pets.pet_code` 的 CHECK；乳品工坊與增益道具不需要 Migration。另有總覽待辦區、物品用途查詢、一鍵收成並重種、離線摘要、新手引導成就。
- 金幣回收第二波（Migration 0046）：改名費逐次加價、每月限定稱號、季節限定裝飾、魚簍／倉庫／素材背包擴充、土地第 17～32 格、名牌、農會聲望、農場主題、寵物帽子與換色、每週系統拍賣；另有加工品浮動售價、退出伺服器自動移出群組、一次鑑定多顆種子。
- 中英文切換（Migration 0047：`players.language`）：Bot 所有面板與介紹網站都有英文版；玩家可在「🧭 更多功能」切換，沒選過時跟著 Discord 用戶端語言。農場主題改版（雪地、夜景、海灘、城堡，柵欄內也換主題；櫻花主題移除）。
- 新玩法六項（Migration 0048：品評會 `fair_entries`、`fair_votes`）：天氣奇遇（枯井、毛毛雨、彩虹日；雷擊種子 2026-11-21 刪除）、藏寶圖碎片、NPC 限時訂單、蜂箱（蜂蜜、蜂蜜蛋糕、蜂蜜牛奶）、伺服器委託板、每週品評會（2026-12-10 停辦，資料表保留、還沒結算的報名已退費）。另外種子庫可以丟棄不要的特殊種子。
- 魚塘（Migration 0049：`farm_fish.pond_weight_g`、`farm_fish.bred`）：農場 Lv.4 開放，入口在釣魚中心，不佔農田。把魚簍的魚放進來加飼料（新道具「魚飼料」），長滿後以「池養極品」價（最高價 × 1.7～3.0，看魚塘等級）賣出，同種魚會繁殖；傳說魚與要用指定魚餌的魚不能放。自動販售機可以依稀有度保留自動釣魚機的魚，留下來放魚塘。設計與數值見 [`魚塘_流程圖.md`](魚塘_流程圖.md)。**有玩家用過魚塘後就不能切回 Python 版 Bot**（Python 會把魚塘裡的魚當成魚簍裡的魚）。
- 消耗品當天逐次加價（不需要 Migration）：道具商店的化肥、蚯蚓、沙漏、雨衣稻草人、灑水器、巡查券，每天前幾個原價，之後每個 +10%（最多 3 倍），台灣時間 00:00 歸零；管理網站「新功能設定 → 消耗品每日加價」可調整。
- 群組小鎮（Migration 0050：`town_*` 七張表、交易類型 `town_donate`）：同一個群組的玩家捐金幣蓋市集（作物售價）、風車（生長時間）、研究所（品質）、豐收祭壇（突變）、種子實驗室（育苗最多 4 顆與雜交；Migration 0059），各 Lv.1～10；所有建築共用一份維護基金（Migration 0059），用不到的建築可以 3 人投票暫停（Migration 0061），每棟每週扣一次運轉（可以設定每週自動捐款），停工太久會降級；捐款換建設點兌換道具，每週有跨群組的小鎮繁榮榜。費用依群組的作物銷售額計算，管理網站「群組小鎮」可調整。設計與數值見 [`群組小鎮_流程圖.md`](群組小鎮_流程圖.md)。
- 山洞機器（2026-11-29）：自動牧場機（Lv.3，開面板時收集動物產物並餵食）、自動收割機、自動加工機、自動菇房機（Lv.12，開面板時收成菇床並補木屑）；原本的種子製造機、稀有作物培育器已移除（Migration 0051 退還素材）。
- 新鮮收成、回歸禮包＋回歸 7 日禮（2026-12-04，不需要 Migration）：成熟後 60 分鐘內手動收成有機率品質提升一級；離開 7／14／30 天回來送三級禮包，之後 14 天內每天再領一格。設計見 [`上線動機五項_流程圖.md`](上線動機五項_流程圖.md)。
- 提醒私訊、參觀農場＋按讚、週末釣魚大賽（2026-12-04，**Migration 0052**）：玩家自己開啟的私訊提醒（作物成熟、快乾枯、探險回來等）；參觀同伺服器玩家的完整農場並按讚、每週人氣王；每週六日各伺服器比指定魚種最重的一條，前三名 5,000／3,000／1,000 金。人氣 10／100／500 有成就；監控網站可看提醒統計；介紹網站手冊已有這五項的說明。
- 剷除作物、第二塊農田的蜂箱、群組合作訂單（2026-12-06，**Migration 0053**）：農田頁可以把種錯的作物剷掉（不退種子）；每塊農田各放 1 個蜂箱，效果不疊加但範圍變大；同伺服器的玩家一起交的大訂單，交貨馬上拿 120% 售價，交齊後再領完成獎勵。
- 種子實驗室再加 10 種特殊雜交作物（2026-12-09，**Migration 0054**，共 22 種）：速生、長眠、省倉庫防偷、菌絲麥（菇房稀有菇 +3%／格）、收成掉木屑／樹脂／藥草／齒輪、糖蜜甜菜（果醬工坊做黑糖蜜）、二代雜交。配方只寫在 [`種子實驗室流程圖.md`](種子實驗室流程圖.md) §A-2，遊戲與介紹網站不公開。
- 動物競賽（2026-12-10，**Migration 0055**）：養選手（小馬／賽豬／賽鴨）、每 3 天一期報名比賽、押前三名（押中一定賺），官方群組頻道文字直播、公布時附頒獎圖；開跑前 5 分鐘可私訊提醒。設計見 [`金幣回收第三波_新玩法四項_流程圖.md`](金幣回收第三波_新玩法四項_流程圖.md) 第 2 節。同日品評會停辦（程式移除，資料表保留）。
- 農業學院、商隊貿易（2026-12-11，**Migration 0056**）：學院花金幣與山洞素材研究種植、畜牧、加工、釣魚四條路線（各 30 級、每 5 級一個特效、Lv.30 大師技能，全滿約 1.16 億）；商隊從山洞頁出發，用作物與加工品換素材、沙漏、稀有魚餌，有路費、護衛、盜賊與馬車升級。設計見 [`金幣回收第三波_新玩法四項_流程圖.md`](金幣回收第三波_新玩法四項_流程圖.md) 第 1、3 節。
- 農業學院・植物育種家（2026-12-18，**Migration 0057**）：第五條路線，加強種子實驗室（育苗、雜交、突變研究的時間、費用、成功率，收成取回機率與研究槽 +1）；要先建造種子實驗室。
- 玩家市集與借花粉（2026-12-18，**Migration 0058**）：玩家開賣場賣作物、加工品、素材與特殊種子，所有群組的賣場都逛得到；同群組的玩家可以借花粉雜交。設計見 [`玩家市集_流程圖.md`](玩家市集_流程圖.md)。
- 第二隻世界 Boss「遠古泰坦」（2026-12-21，**Migration 0062**）：和深淵魔龍同時出現，約 20 人才打得倒，面板可以切換兩隻 Boss。
- 釣魚深化（2026-12-21，**Migration 0063～0065**）：小溪、海岸、外海、深海四個釣點，魚從 45 種變 100 種（魚價 ×1.3）；漁船 5 級、出航（外海、深海）、漁船保養、船上道具與隨機事件、釣魚機組件；浮標判讀、魚的個性與招式、巨物、釣法（浮釣／底釣／路亞）、抄網、潮汐；漁會委託、圖鑑分釣點與線索、新手逐步開放、週末釣魚大賽輪流換釣點；面板新增「❓ 說明」頁；釣具商店可以賣掉不要的釣具（拿回一半）；管理網站新分頁「📊 釣魚經濟」（ECharts 5.6.0 放在 `internal/web/static/monitor/vendor/`）。設計見 [`釣魚深化_流程圖.md`](釣魚深化_流程圖.md)。
- 音樂改寫成 Go（`internal/music`，Lavalink v4、16 個斜線指令）。
- 細節見進度說明的「Go 版新增的功能」。

## 原則

- **資料庫 schema**：與 Python 版共用同一個 PostgreSQL，Migration 仍由 Python 專案的 Alembic 管理（目前 head 0065；0065 是鈦合金魚線、深海魚竿與高級魚餌漲價、0064 是魚的習性與假餌、0063 是四個釣點與 100 種魚、0062 是世界 Boss 遠古泰坦、0061 是小鎮建築投票暫停、0060 是種子庫擴充 20 級、0059 是群組小鎮共用維護基金與種子實驗室、0058 是玩家市集與借花粉、0057 是農業學院・植物育種家、0056 是農業學院與商隊貿易、0055 是動物競賽，0054 是 10 種新雜交作物；0039、0040 是種子實驗室、0041 是自動釣魚機與魚簍升級、0042 是實驗室擴充與農場裝飾、0043 是加工設施升級、0044 是送禮與互助、0045 是新寵物、0046 是金幣回收第二波、0047 是玩家介面語言、0048 是品評會、0049 是魚塘、0050 是群組小鎮、0051 移除種子製造機與稀有作物培育器並退還素材，只有 Go 版使用）。Go 版只檢查 `alembic_version`，不自己建表。
- **逐行對照 Python**：錯誤訊息、常數、計算結果與 Python 相同（Python `round()`、`//`、`%` 用 `internal/numfmt`；字串長度以字元計算；dict 順序有意義時另外保留順序）。
- **安全**：SQL 一律參數化；機密不寫入程式或日誌；網站只接受設定的 Host、管理 API 需要 CSRF 標頭與登入；管理員密碼雜湊與 Python 版互通。
- **設定**：系統環境變數優先於 `.env`，空值視為未設定，未知設定會被忽略。機密欄位不會出現在 `Settings.String()`。

## 目錄

| 路徑 | 內容 |
| --- | --- |
| `cmd/farmgm-web` | 監控／管理網站的程式進入點 |
| `cmd/farmgm-hash-password` | 產生管理員密碼雜湊 |
| `cmd/farmgm-site` | 介紹網站的程式進入點 |
| `cmd/farmgm-bot` | Discord Bot（只有農場）的程式進入點 |
| `internal/site` | 介紹網站（`static` 是 Python 前端的原樣複製） |
| `internal/clock`、`config`、`numfmt` | 時鐘、設定、與 Python 一致的數值運算 |
| `internal/game/*` | 純遊戲規則（18 個套件，含種子實驗室 `seedlab`） |
| `internal/db`、`db/models`、`repositories/*` | 資料庫連線、交易與快取、資料表模型、資料存取 |
| `internal/services` | 遊戲服務（GameService → … → AdminService）、監控查詢、死結重試 |
| `internal/auth` | 管理員登入（scrypt、session、失敗鎖定） |
| `internal/web` | 監控／管理網站（`static/monitor` 是 Python 前端的原樣複製） |
| `internal/music` | 音樂（Lavalink v4、Spotify 連結解析、斜線指令） |
| `internal/bot/*` | Discord Bot：面板與指令（`bot`）、互動抽象層 `ui`、discordgo 轉接層 `discordio`、延遲統計、訊息分段、服務呼叫上限、農田圖片 `farmimage`（素材是 Python 的原樣複製） |
| `internal/cachebus` | 選用的 Redis：網站與 Bot 的快取同步失效（Go 版新增） |
| `i18n` | 中英文翻譯檔（`zh-TW.json`、`en.json`、`en.text.json`、`site/en.json`，以 `go:embed` 打包，改完要重新建置；規則見 `i18n/README.md`，Go 版新增） |
| `Dockerfile`、`deploy/` | Go 版映像；分階段上線的 compose 覆寫檔（`go-web`：網站，`go-bot`：Discord Bot） |
| `internal/dbtest`、`services/svctest`、`repositories/repotest` | 測試夾具 |

## 指令

```powershell
go run ./cmd/farmgm-web             # 監控／管理網站（讀工作目錄的 .env；預設 http://127.0.0.1:8000）
go run ./cmd/farmgm-hash-password   # 產生 ADMIN_PASSWORD_HASH（隱藏輸入）
go run ./cmd/farmgm-site             # 介紹網站（預設 http://127.0.0.1:24444）
go run ./cmd/farmgm-bot              # Discord Bot（需要 DISCORD_BOT_TOKEN；測試時設 DISCORD_DEV_GUILD_ID）
go vet ./...
go test -p 1 ./...     # -short 會縮減釣魚模擬次數
```

- 需要 Redis 的測試讀 `FARMGM_TEST_REDIS_URL`，沒有設定時略過。
- 需要資料庫的測試讀環境變數 `FARMGM_TEST_DATABASE_URL`；資料庫名稱必須以 `_test` 結尾，因為測試會清空遊戲資料表。沒有設定時，這些測試會自動略過。
- 測試資料庫的 schema 用 Python 專案的 `alembic upgrade head` 建立（步驟見進度說明的「建立測試資料庫」）。
- 所有測試共用同一個資料庫，一律加 `-p 1`，同一時間也只能有一個 `go test` 程序。
- 不要對正式資料庫或 `farmgm` 專案的 Volume 執行測試。

## Docker／正式環境

```bash
docker build -t farmgm-go .        # 映像內有 farmgm-web、farmgm-site、farmgm-bot、farmgm-hash-password，不含任何機密
```

2026-11-12 起正式環境的 web、site、bot、redis 都是 Go 版，在 Python 專案目錄以四個覆寫檔啟動：

```bash
docker compose -f docker-compose.yml -f ../fmgonew/deploy/docker-compose.go-web.yml   -f ../fmgonew/deploy/docker-compose.go-bot.yml -f ../fmgonew/deploy/docker-compose.redis.yml up -d --wait redis web site bot
```

- **之後執行任何 `docker compose` 都要帶這四個 `-f`**，否則會被換回 Python 版。
- 資料庫 Migration 仍由 Python 專案的 Alembic 管理（目前 0048）。
- 只要有玩家用過 Go 版新增的內容（新果醬、地下菇房的菇與料理、木屑、種子實驗室），就**不能再切回 Python 版 Bot**。
- 詳細步驟、備份位置與改回 Python 的方法，見進度說明的「正式環境切換（2026-11-12）」。

## 依賴

- Go 1.23 以上
- `github.com/jackc/pgx/v5`（PostgreSQL）
- `github.com/gorilla/websocket`（監控頁即時更新）
- `golang.org/x/crypto`（scrypt；原本就是 pgx 的依賴）
- `github.com/bwmarrin/discordgo` v0.29.0（Discord 連線與 REST 請求）
- `github.com/redis/go-redis/v9` v9.7.3（選用的 Redis 快取通知）
