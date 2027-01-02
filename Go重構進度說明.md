# 農場 Go 重構：進度說明（2026-11-11）

來源：Python 專案 `farmgmdiscordb-feature-exploration-update`（Alembic head 0038；2026-11-11 由 0036 同步，見「與 Python 新版同步」）。
目標：把**農場相關**的 Python 程式改寫成 Go。音樂（`app/music`、Lavalink）原本不移植，之後已改寫成 Go（`internal/music`，見「Go 版新增的功能」）。

目前完成 **第 1～3 階段**（遊戲規則、資料庫層、服務層）：11 個服務與 `RetryingService`（`Retrier`）都已移植，Python 服務層測試也都已移植或歸到之後的階段。第 4 階段（網站）也已完成：監控 API 全部 31 個端點、WebSocket、管理員登入與管理 API 防護、管理 API 全部 64 個端點、程式進入點（`cmd/farmgm-web`、`cmd/farmgm-hash-password`），以及介紹網站（`internal/site`、`cmd/farmgm-site`）。Discord 面板與 Bot 的程式已全部移植（第 5 階段第 1～8 批：所有面板頁面、discordgo 轉接層、`cmd/farmgm-bot`），CMD 決定不移植。**Discord Bot 還沒有在真實 Discord 上操作過，也還沒有取代 Python 版**（見「第 5 階段」的實機測試與切換前的決定）；網站部分可以考慮先上線（見「可以考慮的上線方式」）。

> **暫停點（2026-11-11）**：第 4 階段完成並同步到 Python 0038 後，使用者請我依建議決定：Discord 函式庫用 `github.com/bwmarrin/discordgo`、採「分階段上線」（網站先上線）。已完成上線準備（`Dockerfile`、`deploy/docker-compose.go-web.yml`，實際建置與啟動過）、第 5 階段第 1 批（`internal/bot` 基礎）與第 2 批（農田圖片 `internal/bot/farmimage`，拼圖與減色結果都與 Python 逐像素相同）、第 3 批（面板框架、`/farm`、`/help` 與歡迎、總覽、農田、背包、說明頁）、第 4 批（商店、作物價格、品質與突變、販售頁；畫面與 Python 逐字比對相同）、第 5 批（動物、寵物、加工、建造設施、防守、賭場頁，含巡查報告與防守紀錄 2 處 CMD 文字的 Go 函式）、第 6 批（偷菜、排行榜與排名獎勵、任務與競賽、群組、山洞、機器、操作紀錄；其餘 2 處 CMD 文字也改寫成 Go 函式）、第 7 批（子面板：特賣與升級、成就與圖鑑、古代遺跡、世界 Boss、釣魚，含釣魚畫面的自動更新）、第 8 批（Bot 本體與 discordgo 轉接層 `internal/bot/discordio`、`cmd/farmgm-bot`、Docker 映像與 `deploy/docker-compose.go-bot.yml`；以本機假 Discord API 測試）。下次從「第 5 階段」標示「從這裡繼續」的實機測試開始：需要使用者提供測試用 Bot 的 Token 與測試伺服器，並決定音樂的處理方式（Go 版 Bot 沒有音樂）。**正式環境還沒有切換**（要使用者確認後才做）。

## 進度

| 階段 | 內容 | 狀態 |
| --- | --- | --- |
| 1 | 遊戲規則（對應 `app/game/` 全部 18 個模組）、設定、時鐘 | ✅ 完成 |
| 2 | 資料庫核心、60 張表的模型、29 個 repositories | ✅ 完成 |
| 3 | services（交易、鎖定、`_record` 交易紀錄不變式、一鍵操作；約 8,200 行 Python） | ✅ 完成（2026-11-10） |
| 4 | 管理／監控 API、介紹網站（前端靜態檔原樣沿用） | ✅ 完成（2026-11-11）：監控 API 31 個端點、WebSocket、登入與管理 API 防護、管理 API 64 個端點、程式進入點、介紹網站 |
| 5 | Discord 農場面板（含 Pillow 農田圖的改寫）與音樂（Lavalink） | ✅ 完成；2026-11-12 正式環境已切換成 Go 版 |
| 6 | CMD | ❌ 不移植（2026-11-10 決定；Python 的 `app/cli` 與 `test_cli.py` 不移植，CMD 相關的測試段落也不移植） |


## 整體進度與剩餘工作

以要移植的 Python 程式碼行數估算（不含音樂 1,445 行與 CMD 1,203 行；2026-11-10 統計）：

| 部分 | Python 行數 | 狀態 |
| --- | --- | --- |
| 遊戲規則 `app/game`、資料庫 `app/db`、資料存取 `app/repositories`、服務 `app/services`、設定與時鐘 | 約 18,100 | ✅ 完成（含監控查詢 `monitor_service.py`） |
| 網站：`app/api`、`app/auth.py`、`app/main.py`、`app/site` | 約 2,200 | ✅ 完成 |
| Discord 面板 `app/discord_bot`（含 Pillow 農田圖與 `farm/` 圖片素材） | 約 5,600 | 程式完成（第 1～8 批）；剩實機測試 |
| **合計** | **約 25,900** | **程式全部移植完成；剩 Discord 實機測試與切換** |

- Go 版目前約 7.1 萬行（含測試），`go test` 共 691 個測試。
- **以工作量估計剩下約 4～5 成**：Discord 面板要換成 Go 的 Discord 函式庫（按鈕、選單、互動逾時都要重新對應），農田圖片要用 Go 的 `image` 套件重寫並比對輸出，面板互動也難以完全自動化測試，最後需要在測試用的 Discord 伺服器上實際操作確認。
- **粗估批數**：第 4 階段已完成；第 5 階段共 8 批，全部完成；剩實機測試（需要測試用 Bot Token 與 Discord 伺服器）。

### 可以考慮的上線方式

- **全部完成再切換**：第 4、5 階段都完成後，Go 版同時取代網站與 Discord Bot。
- **分階段上線**：第 4 階段完成後，先讓 Go 版接手網站（監控、管理、介紹網站），Discord Bot 繼續使用 Python 版。兩版共用同一個資料庫，交易紀錄、鎖定順序、背景結算的 advisory lock 都已與 Python 對照，可以並行運作。切換前仍要在測試環境實際跑過，並確認只有一邊執行背景結算（`BACKGROUND_TASKS_RUNNER`）。

**2026-11-11 決定：分階段上線**（使用者請我依建議決定）。準備好的檔案：

- `Dockerfile`：多階段建置（golang:1.27-alpine → alpine:3.22），靜態執行檔 `farmgm-web`、`farmgm-site`、`farmgm-hash-password`，以非 root（uid 10001）執行，映像內沒有任何機密（`.dockerignore` 只送 `go.mod`、`go.sum`、`cmd`、`internal`）。
- `deploy/docker-compose.go-web.yml`：Python 專案 `docker-compose.yml` 的覆寫檔，只把 `web`、`site` 換成 Go 版（`bot`、`music` 不變，Port 仍只綁本機，設定沿用 `.env`）。在 Python 專案目錄執行 `docker compose -f docker-compose.yml -f ../fmgonew/deploy/docker-compose.go-web.yml up -d --build web site`；改回 Python 版時不加覆寫檔再 `up -d --build web site`。
- 已實際驗證：映像建置成功；以測試資料庫啟動兩個容器，healthcheck（wget）通過，`docker stop` 約 1 秒優雅關機；`docker compose config` 確認覆寫後只有 web、site 改用 Go 映像。
- **切換前要做（需要使用者確認）**：正式資料庫是 0038；用真實瀏覽器操作監控頁、管理頁、介紹網站；確認 `BACKGROUND_TASKS_RUNNER`（預設 web：由 Go 網站結算，Python Bot 不結算）；先備份。
- **Discord Bot（第 8 批準備好，尚未切換）**：映像加入 `farmgm-bot`；`deploy/docker-compose.go-bot.yml` 只把 `bot` 換成 Go 版（可和 go-web 覆寫檔一起用）。切換前要使用者決定：Python 的 `bot` 服務在沒有 `MUSIC_BOT_TOKEN` 時內建音樂，**Go 版沒有音樂**，切換後要另建音樂 Bot 應用程式、設定 `MUSIC_BOT_TOKEN` 並以 `--profile music` 啟動 Python 的 `app.music`；Go 版同步指令時整批覆寫，只留 `/farm`、`/help`（原本內建音樂的 `/play` 等會從農場 Bot 移除）。Python 與 Go 版的 Bot 不能同時用同一個 Token 執行。

## Go 版新增的功能（Python 沒有，2026-11-11 使用者要求）

- **果醬工坊新增四種果醬**（`balance.Recipes`、`balance.Goods`）：番茄醬（番茄 ×3、45 分、195 金）、葡萄果醬（葡萄 ×3、75 分、395 金）、南瓜果醬（南瓜 ×3、90 分、485 金）、西瓜果醬（西瓜 ×3、120 分、1,145 金）。售價約為原料市價的 2.9 倍，與草莓果醬（草莓 ×3、60 分、300 金）相同比例；加工時間依作物價值遞增。世界 Boss 的**預設設定**也收這四種果醬（醫療補給，20／40／49／115 分，1 分約 10 金售價，與草莓果醬相同）；已建立的活動沿用建立當時的設定。商品不寫資料庫（與其他加工品相同），所以不需要 Migration；圖鑑、自動加工機、販售、介紹網站的配方表會自動列出。測試：`services/jam_test.go`。
  - **相容性（重要）**：Python 版不認得這四種代碼（`balance.RECIPES[code]`、`balance.GOODS[code]` 直接查表）。只要有玩家用 Go 版 Bot 做過新果醬，就**不能再切回 Python 版 Bot**（背包、販售、自動加工會出錯）；只換網站、Bot 仍是 Python 版時不受影響（新果醬只能在 Go 版 Bot 加工）。
- **Redis（選用，`internal/cachebus`）**：網站與 Bot 是不同程序，遊戲目錄（作物、動物、魚種、品質設定）與新功能規則設定各自快取 10 秒。設定 `REDIS_URL` 時以 Redis Pub/Sub 通知：寫入目錄的交易**提交後**、管理員儲存或還原規則設定後發布一則通知，其他程序立即清空快取（自己發布的不重複處理；訂閱重新連上時也清空一次，避免斷線期間漏掉通知），快取保存時間從 10 秒拉長到 60 秒（只是漏掉通知時的安全網），減少資料庫查詢。Redis 只傳通知、不保存遊戲資料；沒有設定或連不上時照常啟動，回到每 10 秒重新讀取。`farmgm-web`、`farmgm-bot` 使用（介紹網站另有自己的回應快取，不需要）。部署：`deploy/docker-compose.redis.yml`（Redis 不開 Port、不寫磁碟、32 MB 上限）。依賴 `github.com/redis/go-redis/v9` v9.7.3（相容 Go 1.23；最新版要求 Go 1.26，所以固定這個版本）。測試讀 `FARMGM_TEST_REDIS_URL`（沒有設定時略過），也在 Linux 容器以 `-race` 跑過。
- **手動測試用資料庫 `farmgm_play`**：`go test` 的初始化（`svctest`）為了讓測試不受季節與時間影響，會把 `farmgm_test` 的作物、魚的季節清空、生長時間改短，所以用 `farmgm_test` 手動測試時看不到四季。手動測試改用另外建立的 `farmgm_play`：以 Python 專案的 `alembic upgrade head`（用 Python 映像掛入目前的原始碼執行）從空資料庫建到 0038，季節、價格、生長時間與正式環境相同，`go test` 不會碰它。
- **市場價格與商店種子隨季節變動**（`seasons.SellPrice`）：作物在非當季時市場售價 +30%（`OffSeasonSellPct = 130`，背包、販售、價格頁一致）；商店只販售當季可以種的種子，買非當季種子會被拒絕。測試：`services/go_features_test.go`、`bot/panel_go_features_test.go`。
- **取消特定加工單**（`RanchService.CancelCraft`）：牧場加工頁新增「❌ 取消加工訂單」選單與確認按鈕，退回原料（檢查倉庫／素材空間），同一建築後面排隊的訂單往前遞補；以「取消加工訂單 #編號」寫入交易紀錄。不需要 Migration。
- **地下菇房（2026-11-12，`game/mushroom`、`services/mushroom.go`、`bot/pages_cellar.go`、`farmimage/cellar.go`）**：農場 **Lv.4** 開放，不用建造（已經 Lv.4 以上的第一次打開就能用）；入口在「🌱 農田」頁的「🍄 地下菇房」（總覽的按鈕已滿 25 個）。4 個菇床不用種植、不用澆水，每 24 小時長好一批（每床 2 朵），收成後立即開始下一批。**長什麼菇由上方農田目前種的作物（養分）決定**：穀物（小麥、玉米，以及不在名單上的作物／沒有作物）→ 香菇 200／✨靈芝 520；蔬菜（胡蘿蔔、番茄、南瓜）→ 洋菇 230／✨松露 700；水果（草莓、葡萄、西瓜、琥珀瓜、月光花）→ 金針菇 260／✨發光菇 900。每一朵依各養分的農田格數加權擲骰，收成當下才擲。**木屑**（新素材 `sawdust`，放素材背包）每次探險（含古代遺跡）在原本掉落之外固定帶回：古老森林 3–4 個，草原、礦坑、遺跡 2–3 個；每床每批最多投入 4 個，稀有機率 0／1／2／3／4 個 = 5／15／25／35／50%，投滿 4 個時保證一半以上是稀有菇；收成後木屑歸零。倉庫放不下時依菇床編號收成放得下的部分。菇類可以直接賣，也可以在**烘焙坊**做成料理：香菇麵包 560、洋菇濃湯 620、金針菇煎餅 680（菇 ×2＋麵粉 ×1）、靈芝養生糕 1,350、松露麵包 1,800、發光菇派 2,300（菇 ×2＋麵粉 ×2），售價約為原料的 1.2 倍。
  - **不需要 Migration**：菇床狀態存在 `farm_tools`（`tool_code = mushroom_cellar`）的 `settings` JSON；投入木屑記為 `craft_start`、收成記為 `craft_collect`（每種菇一筆，會登記圖鑑）。圖片底圖與 6 種菇的素材取自專案根目錄的 `b.png`、`a.png`（縮小後放在 `farmimage/farm/mushroom/`）。
  - **相容性**：與新果醬相同，Python 版不認得這些菇、料理與木屑代碼；有玩家取得後就不能再切回 Python 版 Bot。
  - 測試：`game/mushroom`（養分對應、稀有機率隨木屑增加、投滿保證一半稀有、設定讀寫）、`services/mushroom_test.go`（Lv.3 鎖定、Lv.4 自動建立、投入上限、依作物擲骰、倉庫不足部分收成、販售、烘焙坊料理、探險帶回木屑）、`bot/panel_go_features_test.go`（從農田頁進入、投入木屑、收成）、`farmimage/cellar_test.go`。原本的探險測試改為預期多一項木屑。
- **加工與種子庫微調（2026-11-13，使用者要求）**：加工頁的配方清單與「開始加工」選單只列出現在做得出來的配方（設施已建造、原料至少 1 份），其餘以一行統計帶過；巨型作物（只是收成數量 ×2、售價與普通相同）也能當加工原料（`services.CraftMutations`：普通品質的無突變與巨型，先扣無突變；自動加工機與培育器也適用；取消訂單退回時一律退成無突變）。種子庫上限可在管理網站調到 200（原本最多 25），超過 25 顆時種子庫頁與雜交頁的母本／父本選單分頁顯示（`pageOf`、`pageButtons`）。
- **所有種子改放素材背包、素材背包上限 1,000（2026-11-12，使用者要求）**：商店種子、種子製造機做的種子、特賣種子都和稀有種子一樣放素材背包，不佔倉庫（`inventory.IsMaterial`／`InWarehouseSQL`／`MaterialQuantity` 以 `seed_` 前綴判斷，新增的作物也適用）；購買種子改為檢查素材背包空間。素材背包預設上限從 500 改為 1,000（`exploration.MaterialBagCapacity`；管理網站「探險」設定可再調整）。已持有的種子不用搬移，立即改算在素材背包；超過上限的玩家不會遺失物品，只是要先用掉一些才能再放入。**與 Python 版不同**：Python 版的種子仍佔倉庫。
- **管理網站可調整探險與地下菇房（2026-11-12，`game/exploration/config.go`、`game/mushroom/config.go`）**：「新功能設定」新增「探險」與「地下菇房」兩項，存在既有的 `feature_settings`（key `exploration`、`mushroom`，**不需要 Migration**），儲存後網站立即生效、Bot 最晚 10 秒內套用，每次儲存寫管理操作紀錄。
  - 探險可調整：各區域（草原、森林、礦坑、古代遺跡）的名稱、說明、解鎖等級、探險／冷卻時間、每次抽獎次數、高級探索等級、等級說明、每次帶回的木屑數量、四種掉落池（物品、需要等級、權重、數量範圍）、特殊事件（名稱、說明、需要等級、權重、假幣、額外抽獎），以及普通／高級探索的獎勵類型機率（合計必須 100%）、遺跡額外抽獎份數、素材背包上限、假幣匯率。區域代碼與 emoji、素材種類、機器與培育配方固定。
  - 地下菇房可調整：開放等級、每批生長時間（立即套用到正在生長的菇床）、每床每批收成朵數、投入 0–4 個木屑的稀有機率、投滿是否保證一半稀有、各養分對應的作物。菇床數（圖片版面）、每床木屑上限與菇／料理售價固定。
  - 沒有自訂設定時直接用原本的程式常數，行為與調整前完全相同；`exploration.Current()`／`mushroom.Current()` 依 `featurecfg.Version()` 快取解析結果。遊戲、Discord 說明頁（山洞、菇房的等級與時間）與介紹網站都讀目前設定。
  - 介紹網站：手冊新增「🍄 地下菇房」（養分與作物、稀有機率、各區域帶回的木屑）、農場卡片與速查表一列；山洞的區域表加上木屑。
  - 測試：`game/exploration/config_test.go`、`game/mushroom/config_test.go`（預設值來回、設定生效與還原、驗證錯誤）、`services/progress_admin_test.go` 的 `TestExplorationAndMushroomSettings`。也以本機 `farmgm_play` 實際啟動網站，在管理網站儲存兩項設定並確認介紹網站跟著更新（之後已還原）。
- **種子實驗室（2026-11-13，Migration 0039，`game/seedlab`、`repositories/seedlab`、`services/seedlab.go`、`bot/pages_lab.go`）**：設計與流程圖見 `種子實驗室流程圖.md`。農場 **Lv.5** 花 5,000 金幣建造（不需要素材），入口在「🌱 農田」頁的「🧪 種子實驗室」。**所有數值都可以在管理網站「新功能設定 → 種子實驗室」調整**（`game/seedlab/config.go`，存在 `feature_settings` key `seedlab`，不需要 Migration）：開放等級、建造費用、種子庫上限、鑑定費、培育與突變研究時間、各種機率、基因效果、分享上限、研究經驗與每個雜交組合的成功率與時間（設定卡同時列出每種雜交作物的目前售價與公式售價；售價在「作物目錄」調整）。
  - **2026-11-14 平衡與配方隱藏（玩家回饋）**：下面各項的數值是當初的設定；新的預設值見本節最後的「基因強化平衡」。
  - **鑑定**：背包的一般種子 ×1＋鑑定費（種子價格 ×5，至少 50）→ 有 4 個基因（生長、產量、品質、突變，1–5 級）的特殊種子；一般作物 1–2 級、稀有作物 2–3 級。種子庫上限 25 顆。
  - **雜交**：同品種一定可以配對（改良基因，2 小時）；不同品種只有 12 組可以雜交出雜交作物（黃金穀物、彩虹蘿蔔、紫莓、蜜糖瓜、燈籠瓜、星夜花、紅寶玉米、櫻花麥、夕陽瓜、翡翠葡萄、曙光瓜、赤月花；成功率 40–70%、1–3 小時）；雜交作物的種子價格與售價 = 雙親的總和 × 1.5（Migration 依資料庫目前的雙親價格計算）。每個基因 50% 繼承母本或父本，再 15% 升級、10% 退化；世代 = 較大的世代 + 1。選用材料：樹脂（成功率 +15%）、藥草（時間 -30%）、水晶（指定基因升級機率 +20%）。失敗時得到母本品種的種子並退回材料。
  - **突變研究**：水晶 ×2（必要）＋古代核心（選用，成功率加倍），2 小時；成功率 30% + 突變基因每級 5%（上限 90%）。新增三種實驗室限定突變：夜光（售價 200%）、豐收（收成 +50%，至少 +1）、水晶（收成時額外 1–2 個水晶）；一般種植不會抽到。突變寫在種子上，會隨雜交（50%）與傳承保留。
  - **種植**：特殊種子種到空地後，生長基因每級 -5% 生長時間（澆水時套用）、產量基因每 2 級 +1 收成、品質基因每級 +1% 品質加成、突變基因每級 +0.5% 突變機率；種子的突變直接成為作物的突變。收成時 30% 取回 1 顆同基因的種子（傳承）。2026-11-15 起「🌱 農田」頁也有「🧬 勾選特殊種子」多選選單（第 4 列；蚯蚓按鈕移到第 2 列）：列出種子庫裡現在能種的種子（不含培育中、停用或不在季節的，最多 25 顆），勾選的每顆依序種到一格空地（`GameService.PlantLabSeeds`，空地不夠時全部不種）；沒有可種的特殊種子或沒有空地時不顯示。
  - **分享**：可以分享給同伺服器（群組）有農場的玩家，**對方沒有實驗室（或未滿 Lv.5）也能收**，並在實驗室頁的「種子庫」種下；每人每天最多送出 5 顆，每人每天只能收 1 位玩家的分享（台灣日期）。先依 farm_id 由小到大鎖定雙方農場再檢查上限，並行時也不會超過。
  - **研究等級**：鑑定 +2、雜交 +10（失敗 +15）、突變研究 +8 經驗；Lv.2（100）2 個研究槽、Lv.3（300）3 個。
  - **圖鑑**：新增「🍄 菇類」（6 種菇，原本列在加工品，已移出）與「🧪 特殊種子」（取得過哪些作物的特殊種子：鑑定、雜交、收成取回、收到分享時登記，`farm_codex.item_code = labseed_<作物>`）兩個分類；實驗室頁有「特殊種子圖鑑」「菇類圖鑑」按鈕。「全部圖鑑」的總數因此變多。
  - **成就**：新分類「🧪 實驗室與菇房」10 個：實驗室落成、育種學徒（雜交 10）、育種專家（雜交 100，稱號）、新品種誕生、雜交大師（12 種雜交作物，稱號）、突變研究員（稱號）、慷慨育種家（分享 10 顆，稱號）、種子收藏家（特殊種子圖鑑 100%，稱號）、採菇人（菇 100 朵）、菇類達人（菇類圖鑑 100%，稱號）。
  - **介紹網站**：新增卡片與「🧪 種子實驗室」說明（規則與數值依目前設定），**不列出雜交組合與雜交作物**；作物表、每週特賣也不包含雜交作物（每週特賣原本會把所有商店不賣的作物當成稀有種子輪流販售，已排除雜交作物）。
  - **資料庫（Migration 0039，在 Python 專案）**：新表 `seed_labs`、`lab_seeds`、`lab_jobs`、`lab_records`、`lab_seed_shares`；`farm_plots.lab_seed_id`；突變 CHECK 加入 glow、bountiful、crystal；事件類型加入 `seed_lab`、`seed_share`；`crop_types` 新增 12 種雜交作物（`shop_buyable = false`，種子製造機也不能做）。`db.AlembicHead` 改為 0039。降版會刪除新表、把新突變改回 none、事件改成 use_item。
  - 農田圖片：12 種雜交作物各 4 張（未成熟、成熟、乾枯、變種成熟），由使用者提供的 `example.png` 切割、去背，做成 **76×76**（比現有作物的 64×64 大，植物最高 72 像素，在農田上比較顯眼；農田圖照圖檔原尺寸貼上、底部對齊），放在 `farmimage/farm/crops/<代碼>/`。實驗室頁面不產生圖片（點擊頻繁，避免卡頓）。
  - 測試：`game/seedlab`（雜交表、繼承、突變研究、鑑定與基因效果）、`services/seedlab_test.go`（建造、鑑定、雜交成功與失敗、突變研究、特殊種子的種植與收成、分享上限）、`bot/panel_lab_test.go`（從農田頁進入到分享的完整流程）。
  - **配方隱藏（2026-11-14，使用者要求）**：雜交頁的配方表只列出**已發現**的配方（特殊種子圖鑑有該雜交作物＝雜交成功、收成取回或收到分享過，`services.knownHybrids`），其餘顯示「❔ 還有 N 種配方沒有發現」。父本選單改列出種子庫所有其他種子（不再只列相容的），任兩個品種都可以「試驗雜交」：不在雜交表中的組合一定得到母本品種、材料退回（和雜交失敗相同）；沒發現的配方在培育前、培育中都不顯示結果與成功率（`LabJobView.Unknown`）；雜交失敗但這個組合其實有配方時提示「好像有反應」；第一次成功時顯示「📖 發現新配方」。介紹網站本來就不列出組合。管理網站仍顯示全部組合。
  - **基因強化平衡（2026-11-14，玩家回饋「成本比收入高、不如種基本種子」）**：依正式環境的作物價格試算（含鑑定費與取回種子的機率），原本剛鑑定的種子每小時收益只有一般種子的 0.2–0.8 倍（小麥甚至虧錢），品質、突變基因換算成售價不到 +2%。新的預設值：鑑定費 種子價 ×1、最低 10；收成取回種子 60%；生長每級 -6%；產量改為**每級 +原收成數量的 15%（無條件進位）**（新設定 `yield_pct_per_level` 取代 `yield_levels_per_bonus`，`seedlab.YieldBonus(level, baseQuantity)`）；品質每級 +5%；突變每級 +1.5%；基因升級 25%、退化 5%；同品種改良 30 分鐘。試算後剛鑑定的種子約為一般種子的 1.2–1.6 倍，全部 5 級約 2.5–3.9 倍。`parseConfig` 改為缺少的設定項目用預設值（之前存的快照少了新 key 時不會整份失效），已移除的 key 在下次儲存時丟掉。**正式環境已經存過設定快照，改預設值不會生效，要在管理網站「新功能設定 → 種子實驗室」改成上面的數值後儲存。**
  - **培育減負（2026-11-15，玩家回饋「雜交 2 換 1 要金字塔堆疊、弱親本 50% 拖累、種滿 11 格要 22 顆種子」，Migration 0040）**：
    - **雜交只消耗父本**：母本完成後放回種子庫（`services.collectCross`），種子數量不再每代減半；領取訊息與雜交頁說明會寫「母本已放回種子庫」。
    - **優勢遺傳**（`seedlab.Inherit`，設定 `dominant_bp` 預設 70%）：每個基因以一次亂數決定來源，u < 70% 取較高的親本，其餘區間前半母本、後半父本（設 0% 時與原本的 50%／50% 相同）。3333 × 2222 得到全部 ≥3 級約 13% → 57%。
    - **育苗（新功能）**（`services.StartClone`／`collectClone`，研究槽工作 `kind = clone`）：在「🌰 種子庫」選種子按「🌱 育苗」，付金幣（`seedlab.CloneFee`；2026-11-16 起 = 作物售價 × 一次收成數量（含產量基因，不含突變）× `clone_fee_pct`%（預設 50%），無條件進位，例如售價 300、收成 3 個 → 450；原本是 300 + 20 ×（基因總和 − 4）²）與藥草 ×1，1 小時後複製一顆**同基因、同世代**的種子，**不複製突變**（避免水晶突變等無限複製），來源種子培育中暫停使用、完成後放回種子庫；種子庫要有空位（含其他還沒領取的育苗），研究經驗 +3。設定：`clone_fee_base`、`clone_fee_per_level`、`clone_herb`、`clone_minutes`、`exp_clone`。
    - **數值調整**（預設值與正式環境的設定一起改）：收成取回種子 60% → 85%、基因退化 5% → 2%、水晶催化 +20% → +30%。
    - **Migration 0040**（Python 專案）：`lab_jobs.kind`、`lab_records.kind` 的 CHECK 加入 `clone`；降版刪除育苗的工作與紀錄、來源種子改回種子庫。`db.AlembicHead` 改為 0040。
    - 管理網站設定卡新增「🌱 育苗」群組與優勢遺傳、育苗經驗；介紹網站的實驗室說明、Discord 種子庫／雜交頁的說明同步更新（`/api/guide` 新增 `dominant_pct`、`clone_herb`、`clone_minutes`、`clone_fees`、`exp.clone`）。
    - 測試：`game/seedlab` 的 `TestInheritDominant`、`TestCloneFee`（舊的繼承測試以 `noDominant` 關閉優勢遺傳）、`services/seedlab_test.go` 的 `TestSeedLabClone` 與 `TestSeedLabCross`（只消耗父本）、`bot/panel_lab_test.go` 的 `TestLabClonePanel`。
  - **育苗改版與化肥複選（2026-11-15，使用者要求）**：
    - **只要金幣就能育苗**，藥草改成選用；**每次 1–3 顆**（`seedlab.RollCloneCopies`：2 顆以上 30%、3 顆 10%；加藥草各 +20% → 50%、30%，每次用 `clone_herb` 個藥草）。
    - **排程**：一次 1–10 次（`clone_max_batches`），費用、藥草、時間 × 次數，全部完成後一起領取（研究槽工作的材料記 `batches`；之前建立的育苗算 1 次、有用藥草的算加藥草）。種子庫要能放下每次至少 1 顆（含其他還沒領取的育苗），多出來的照樣放進種子庫並提示超過上限。研究經驗 = 育苗經驗 × 次數。培育紀錄記下得到的顆數（`labrepo.Snapshot.Copies`）。
    - 新頁面「🌱 育苗」（`bot/pages_lab.go` 的 `buildLabClone`，種子庫選種子後按「育苗」進入）：每次與這次排程的費用、時間、顆數機率，選次數的選單、「加藥草」切換與「開始育苗」。
    - 新設定：`clone_two_bp`、`clone_three_bp`、`clone_herb_bonus_bp`、`clone_max_batches`（3 顆的機率不能高於 2 顆以上）；`clone_herb` 改成加藥草時每次用掉的數量（1–100）。介紹網站 `/api/guide` 新增 `clone_max_batches`、`clone_two_pct`、`clone_three_pct`、`clone_herb_two_pct`、`clone_herb_three_pct`。
    - **化肥複選**：農田頁的「🧪 施化肥」選單改成可以勾選多格（最多持有的化肥數量，每格顯示目前還要多久），`services.UseFertilizerPlots` 在同一筆交易施肥，任何一格不能施時全部不施；重複的格子只算一次。原本的 `UseFertilizer` 改成共用 `fertilizePlot`，訊息不變。
    - 測試：`game/seedlab` 的 `TestCloneFee`（顆數機率）、`services/seedlab_test.go` 的 `TestSeedLabClone`（排程、加藥草、顆數、種子庫空位）、`services/fertilizer_test.go` 的 `TestUseFertilizerPlots`、`bot/panel_lab_test.go` 的 `TestLabClonePanel` 與 `TestFertilizerMultiSelect`。
- **自動釣魚機與魚簍升級（2026-11-15，使用者要求，Migration 0041；`game/autofish`、`services/autofish.go`）**：
  - **自動釣魚機**（`balance.ToolAutoFisher` = `auto_fisher`，奢侈品工具，預設 10 萬金幣）：啟用時每 5 分鐘釣 1 條魚放進魚簍，魚簍滿了就暫停（滿的期間不累積）。不用背景排程：打開釣魚中心、魚簍或拋竿時（`settleAutoFish`）依上次結算的時間補算，結算時間存在 `farm_tools.settings.last_at`；停用前先補算、重新啟用從啟用的時間開始算。
  - 釣到的魚：不需要特定魚餌、當下（每條各自的釣到時間）季節與時段有的魚，稀有度用釣魚設定的基礎機率（不受魚餌加成）；`farm_fish.session_id` 為 NULL、`auto = true`，**不算進釣魚排行榜**（`fishrepo.LeaderboardOf` 排除），魚類圖鑑照算。亂數用 `GameService.AutoFishRng`。
  - **自動販售機賣魚**：自動販售機也啟用（且設定允許）時，自動釣到的魚直接賣掉入帳（交易紀錄 `fish_sell`），最多補算 24 小時；切換自動販售機前先結算到現在。手動釣的魚不會自動賣。
  - **魚簍升級**（`farms.fish_basket_level`，0–10）：魚簍頁的「升級魚簍」（按兩次確認），預設 40 格 30,000、60 格 50,000、80 格 100,000、100 格 200,000；0 級用釣魚設定的 `basket_capacity`。拋竿、釣魚中心、魚簍、結算畫面都用升級後的容量（`autofish.BasketCapacity`）。
  - **管理網站「新功能設定 → 自動釣魚與魚簍」**（featurecfg key `autofish`）：自動釣魚機價格、間隔（分鐘）、自動販售機是否賣魚、自動販售最多補算幾小時、魚簍各級容量與價格（容量要一級比一級大）。自動釣魚機的價格經 `balance.PriceOverride`／`balance.ItemPrice`，商店、背包、購買與介紹網站都讀目前的價格。
  - 介紹網站釣魚說明新增魚簍升級與自動釣魚機（`/api/guide` 的 `fishing.auto_fish`）；釣魚中心與魚簍顯示自動釣魚機的狀態（運作中／下一條的時間、魚簍滿了暫停、已停用）與這次補算的結果。
  - **Migration 0041**（Python 專案）：`farms.fish_basket_level`（CHECK 0–10）、`farm_fish.session_id` 改成可以是 NULL、`farm_fish.auto`；降版刪除自動釣到的魚。`db.AlembicHead` 改為 0041。
  - 測試：`game/autofish/autofish_test.go`、`services/autofish_test.go`（補滿後暫停、賣魚後重新計時、自動販售與 24 小時上限、停用與重新啟用、排行榜不算、魚簍四級升級）、`bot/panel_autofish_test.go`。
- **付費道具：自動釣魚機吃魚餌與加速、加速沙漏、實驗室擴充、農場裝飾（2026-11-15，使用者要求，Migration 0042；設計與流程圖見 `付費道具流程圖.md`）**：
  - 目的是回收有錢、愛自動化的玩家的金幣（2026-11-15 正式環境 7 天：收入約 142 萬、支出約 127 萬，中位數金幣 587，沒有通膨），全部都是選用的，不碰新手一定會付的費用。
  - **自動釣魚機消耗魚餌**（`autofish.ConsumeBait`、`BaitPerCatch`，預設每條 1 個）：每釣 1 條扣裝備中的魚餌，沒有魚餌就暫停（不累積）；釣到的魚改成跟手動釣魚一樣依魚餌決定（稀有度加成、特定魚餌的魚）。買釣具、換裝備、賣魚之前先結算（`settleAutoFish`），避免沒魚餌或魚簍滿的期間被補算。
  - **自動釣魚機加速**（`farm_tools.settings.speed_level`；`autofish.SpeedIntervals`／`SpeedPrices`，預設 4 分鐘 50,000、3 分鐘 120,000）：釣魚中心的「⚡ 釣魚機加速」（按兩次確認），加速前先用原本的速度結算。
  - **⏳ 加速沙漏**（`balance.ItemHourglass`，新設定 key `hourglass`：價格 500、剩餘時間 -50%、剩不到 60 秒不能用）：實驗室主頁的「使用加速沙漏」選單（研究槽的雜交、突變研究、育苗）與地下菇房的「加速沙漏」按鈕（所有生長中的菇床，開始時間往前移）。道具價格可調的做法改成 `balance.RegisterPrice`／`ItemPrice`（自動釣魚機也改用這個）。
  - **種子庫擴充**（`seed_labs.library_level`；`seedlab.LibraryStep` 10 格、`LibraryPrices` 10,000／20,000／40,000／80,000，2026-11-30 加到 10 級：再加 120,000／160,000／200,000／250,000／300,000／400,000；`MaxLibraryLevel` 本來就是 10，不需要 Migration。正式環境已存過設定快照，要在管理網站「種子實驗室」補上後 6 級價格才會生效）：種子庫頁的「種子庫 +10 格」；容量一律經 `seedlab.LibraryCap`／`GameService.libraryCap`。
  - **研究槽擴充**（`seed_labs.extra_slots`；`seedlab.ExtraSlotPrices` 預設 100,000 一個，最多 5 個；2026-12-03 預設改成 5 個：100,000～500,000）：研究 Lv.3 後實驗室主頁出現「研究槽擴充」；研究槽數一律經 `seedlab.SlotsFor`。
  - **🎨 農場裝飾**（`game/decor`，24 種：普通 5,000（原本素材裡沒用到的 11 種）、精緻 20,000、稀有 100,000、節慶 50,000；價格固定在程式裡）：新表 `farm_decorations`，「🌱 農田」→「🎨 庭院擺設」購買與擺放（6 個位置：左上、左中、左下、右上、右中、右下，新買的自動擺到第一個空位）。農田圖有擺裝飾時，左右各加 96 像素的草地（點綴花叢），左邊放 1–3 號、右邊放 4–6 號，上方一律加寵物帶高度的草地，圖片接近正方形（16 格 704×602；`farmimage.FarmPNGWithDecor`，版面在 manifest 的 `decor_sides`）。沒有擺時圖片與之前完全相同。13 種新裝飾由使用者提供的 `農場花園像素裝飾素材表.png` 裁切（背景本來就是透明的，透明度 < 128 的光暈去掉），縮成 64×64（底部對齊）。（同日第一版是畫在農田下方的一條，使用者覺得位置抽象、圖片太長，改成左右兩側。）效能（i5-12400F 實測）：有擺設時每張農田圖多約 6 毫秒（約 18 → 24 毫秒），PNG 約 70 → 120 KB；命中預先產生的農田圖時依「農田圖、寵物、擺設」快取（`decorCache`，最多 256 張，超過清空），第二次起約 0.006 毫秒。
  - 農場狀態多讀一次庭院擺設，面板 SQL 次數上限 145 → 150（`bot/querycount_test.go`）。
  - **Migration 0042**（Python 專案）：`seed_labs.library_level`（0–10）、`seed_labs.extra_slots`（0–5）、新表 `farm_decorations`。`db.AlembicHead` 改為 0042。
  - 管理網站：「種子實驗室」卡片新增擴充格數與兩個價格清單、「自動釣魚與魚簍」卡片新增消耗魚餌與加速、新卡片「加速沙漏」。介紹網站的商店、釣魚與實驗室說明同步更新。
  - 測試：`game/hourglass`、`game/autofish`（加速、舊快照）、`game/seedlab` 的 `TestExpansions`、`bot/farmimage/decor_test.go`、`services/autofish_test.go` 的 `TestAutoFisherBaitAndSpeed`、`services/expansions_test.go`、`bot/panel_expansions_test.go`、`bot/panel_autofish_test.go`。
- **價目表、紀錄分頁與快速生長可加工（2026-11-14，玩家回饋）**：
  - 「📈 作物價格」依單價由高到低排序、每頁 8 種分頁（作物變多後原本超過 Embed 4,000 字，後面的高價作物被截掉）；商店不賣種子的作物不顯示種子價格，改寫「🧬 雜交作物（種子只能在種子實驗室培育）」或「🔒 商店不賣種子（山洞探險、每週特賣、稀有作物培育器）」。
  - 「🧾 紀錄」與實驗室「📜 培育紀錄」改為一次讀最近 100 筆、分頁顯示（每頁 10／15 筆），從別頁進入時回到第 1 頁（`pageSlice`、`navFirstPage`）。
  - 快速生長作物也能當加工原料（`services.CraftMutations` = 無突變 → 巨型 → 快速生長）。
  - 實驗室頁（含未建造、未開放的畫面）新增「特殊種子怎麼來」：鑑定、雜交／改良、收成取回、朋友分享，以及稀有種子（琥珀瓜、月光花）來自山洞、每週特賣與稀有作物培育器（培育器 2026-11-29 已移除）。
  - 測試：`bot/panel_go_features_test.go` 的 `TestPricesPagedAndHideUnbuyableSeedPrice`、`bot/panel_social_test.go` 的 `TestLogPageListsRecentTransactions`（翻頁）、`services/go_features_test.go` 的 `TestCraftUsesFastCrops`、`services/seedlab_test.go`（配方隱藏、試驗雜交）、`game/seedlab`（新預設值、缺少 key 的舊快照）。
- **介紹網站補齊 Go 版新增的玩法、數值改由 API 提供、分段讀取（2026-11-14，使用者要求）**：
  - **分段讀取**：新增 `/api/guide/{part}`（`services.GuideParts`：summary、farm、genetics、shop、ranch、craft、fishing、exploration、mushroom、seedlab、ruins、news、steal、gamble、activities、world_boss、pets、special_shop、progress、rankings），每個部分各自快取 60 秒，只查詢這部分需要的資料（`buildGuide` 改成每個頂層欄位一個建立函式，作物、品質設定等共用資料在同一次請求內只查一次）。首頁只讀 `summary`（功能卡片用的名稱與數字，約 1 KB；完整手冊約 50 KB）；手冊每個 `<details data-part="…">` 第一次打開時才讀對應部分（多個欄位共用的部分只讀一次），讀取中與失敗會在欄位上方提示，失敗後重新打開會再試。「全部展開」會讀全部；網址的 `#fishing` 等錨點會直接打開該欄位；每分鐘只重新讀取已經讀過的部分。完整的 `/api/guide` 保留（內容不變，另外多了下面的新欄位）。
  - 頁面上最大的幾張預設表格（成就、等級解鎖、山洞素材、釣具、作物、貓咪加成）改成「打開欄位時讀取最新資料…」，`index.html` 從 100 KB 減到約 88 KB。
  - **新增到手冊的內容**：非當季作物售價 +X% 與商店只賣當季種子（`seasons.off_season_sell_pct`）；所有種子放素材背包（`start.material_bag_capacity`）；加工排隊上限、可當原料的突變與取消加工訂單（新欄位 `craft`）；價目表分頁；種子實驗室的配方隱藏與試驗雜交、特殊種子的來源、基因升級／退化與突變遺傳機率、研究經驗與等級、雜交作物售價倍率（`seedlab` 新增欄位）；偷菜名單只列出有作物的玩家；伺服器共同任務與競賽的種類、計分、獎勵與最長期間（新欄位 `groups`）；圖鑑分類改讀 `services.CodexCategories`（含菇類、特殊種子）；紀錄可翻閱 100 筆；速查表新增「取消加工單」「找新的雜交配方」。
  - **原本寫死在頁面的數字改由 API 填入**：釣魚各稀有度要拉幾下、魚逃走的距離（`fishing.escape_distance`）、狗狗不受限的防守上限（`pets.defense_cap_pct`）、貓咪加成表頭與舉例、每週特賣的種類數／折扣／限購（`special_shop.weekly`）、簽到幾天一輪、季節月份、雜交作物售價倍率；首頁卡片的簽到天數、圖鑑分類。
  - 測試：`site/site_test.go` 的 `TestGuidePartsMatchFullGuide`（每個部分只有列出的欄位、內容和完整手冊相同、沒有的部分 404、沒有資料庫 503）、`TestPageWiringForLazyGuide`（summary 的內容、每個 `data-part` 都存在、`site.js` 會填的每個欄位頁面上都有、新玩法的說明都在）。也以本機 `farmgm_play` 實際啟動網站，用瀏覽器確認首頁只讀 summary、打開欄位才讀、`#fishing` 直接打開、「全部展開」後沒有殘留的讀取提示、主控台沒有錯誤。
- **種子製造機改版、Boss 獎勵登記圖鑑（2026-11-14，玩家回饋；種子製造機 2026-11-29 已移除）**：
  - 種子製造機原本只能在「🔧 機器」的「⚙️ 使用機器」選單使用，而且只列普通品質、沒有突變的作物（玩家收成大多是優良以上，選單常常是空的）；機器頁的「啟用／停用」只決定能不能手動使用，啟用後不會自動做任何事，玩家以為沒有生效。
  - 新增「🌱 種子製造」頁（`bot/pages_seedmaker.go`），從「🌱 農田」頁（有機器時才顯示）或「🔧 機器」頁進入：列出背包裡可以做成種子的作物（依品質、突變分開，超過 25 種時分頁），選作物後按 1／5／10／全部（持有超過 10 個時）／自訂數量。`Backpack.SeedMaker` 表示已製作機器（和背包的工具清單同一次查詢）。
  - **普通、優良品質的作物都能做，突變不限**（`exploration.SeedMakerQualities`／`SeedMakerMutations`），做出來的一律是普通種子；稀有、傳說品質與稀有作物仍不能做（`SeedMakerRareCrops`）。當天先開放所有品質，之後使用者決定改成只到優良（2026-11-14）。
  - 種子製造機拿掉啟用／停用開關，`MakeSeeds` 不再檢查啟用狀態（舊資料停用的機器也能用）；機器頁的「⚙️ 使用機器」不再列種子製造，`loadMachines` 少讀一次背包。介紹網站的說明同步修改。
  - 世界 Boss 領獎發放的物品登記圖鑑（`codex.Register`，和領取探險相同），Boss 獎勵的素材也會算進山洞素材圖鑑。**之前已經領過的 Boss 素材不會補登記**。
  - 測試：`services/exploration_test.go` 的 `TestSeedMakerTwoSeedsPerCrop`（任何品質、停用的機器也能用）、`services/worldboss_test.go` 的 `TestBossRewardsClaimedOnce`（圖鑑）、`bot/panel_social_test.go` 的 `TestMachinesPageBuildAndUseSeedMaker`、`TestSeedMakerPageFromPlotsAcceptsAnyQuality`。
- **偷菜名單隱藏全是空地的玩家**（`SocialService.StealPlayers`）；2026-11-12 起只有空地與乾枯作物的玩家也不列出（有成長中或成熟的作物才列出）。
- **音樂改寫成 Go（`internal/music`）**：Lavalink v4（REST＋WebSocket，30 秒看門狗自動重連；2026-11-15 起開啟 Session 續接 120 秒，WebSocket 斷線重連時接回原本的播放器，不再中斷播放）。2026-11-15 起預設音量 100%（`MUSIC_VOLUME` 預設由 0.1 改為 1.0）：Lavalink 音量 100 且沒有濾鏡時直接轉送 Opus，不重新編碼、Spotify 連結解析、16 個斜線指令（名稱與參數與 Python 相同）、播放控制按鈕與佇列分頁；各伺服器音量與前綴沿用 `data/music_guild_settings.json`。設定 `LAVALINK_URI`、`LAVALINK_PASSWORD`；`MUSIC_ENABLED` 且沒有 `MUSIC_BOT_TOKEN` 時在農場 Bot 內執行。只支援斜線指令（前綴指令需要 Message Content 特權 Intent）。實機測試：`TestRealLavalink`（讀 `FARMGM_TEST_LAVALINK_URL`／`PASSWORD`）。
- **音樂介面調整（2026-11-16，與 Python 版不同）**：指令錯誤改成只給下指令的人看（join／play 先刪掉公開的「思考中」再私密回覆），加入語音失敗不再顯示英文錯誤原文（原文只記日誌）；`/volume` 一律當百分比（`/volume 2` = 2%，不再把 0～2 當倍率）；控制按鈕加上文字，「停止」要在 10 秒內再按一次才會清空清單；「正在播放」的狀態、音量、循環改放 footer；`/loop` 選項顯示中文；`/skip` 回覆改為「已跳過這首歌」；`/music` 改成私密、精簡，不再列出 Go 版不支援的前綴簡寫。
- **管理網站（2026-11-16）**：
  - 交易類型補上 `seed_lab`（種子實驗室）、`seed_share`（分享種子）的中文名稱。
  - 「調整玩家」新增 Go 版新功能的唯讀檢視（`GET /api/admin/players/{id}/go-features`）：種子實驗室、地下菇房、山洞探險、機器、庭院擺設、魚簍與自動釣魚機。
  - 群組詳情新增古代遺跡與昨天的日報（`GET /api/admin/groups/{id}/extras`）。
  - 這兩個 API 共用 Bot 面板的讀取方法：會先模擬自動化結算（例如自動釣魚機補算、守護者結算），再整筆回滾，不寫入資料庫（`services/admin_features.go` 的 `preview`）。因為用的是可寫入的交易，和其他寫入 API 一樣需要登入。
  - 金幣與物品可以「設為」或「增減」（`gold_delta`、`delta`）。「設為」時附上畫面上的數值（`expect_gold`、`expect_level`、`expect_quantity`），和資料庫不同時拒絕，避免蓋掉玩家這段期間的收支。
  - 調整原因（`reason`，最多 200 字）記在 `admin_actions.details`。網站要求必填，API 為選填。
  - 調整玩家區有未儲存的修改時，切換分頁、換玩家、重新載入前都會先確認。
  - 編輯活動在儲存前列出修改前後的值。
  - 庭院擺設的價格仍然固定在程式裡（見 `game/decor` 的說明），不在「新功能設定」。
- **介紹網站（2026-11-16）**：
  - 說明總覽改版：第 2 列五個入口，其他功能在「更多功能」選單，最近用過的 3 個會變成按鈕。新玩家建立農場後直接到農田頁。
  - 販售頁改成單一選單，選 1 項時選數量、選多項時一起賣出。
  - 山洞可以一鍵「出發：區域名稱」。
  - 庭院擺設的等級與價格改由 `/api/guide/shop` 的 `decor` 帶入。
  - Go 版音樂只有斜線指令：介紹網站一律不顯示前綴簡寫（`MUSIC_PREFIX_COMMANDS` 不再使用），`/prefix` 註明設定會保存但暫時沒有作用。
- **Discord 面板（2026-11-16）**：建立農場的提示改成「農場建立完成：「名稱」！」，因為直接到農田頁後，畫面上沒有農場名稱。另外補上今天早上面板改版後沒有跟著更新的 7 個面板測試和 1 個 discordio 測試（之前沒有測試資料庫，一直被略過）。
- **特殊種子選單分頁（2026-11-16）**：農田頁「勾選特殊種子」以前只列前 25 顆，後面的種子種不到；改成和雜交頁一樣在選單內翻頁（第一項「上一頁」、最後一項「下一頁」，同時勾了種子和翻頁選項時只種種子）。選單內翻頁選項的文字改成「上一頁：翻到第 N 頁（目前第 X/Y 頁）」；雜交頁選好母本後（選單只顯示已選的種子、看不到頁碼），說明最下方提示母本選單共幾頁、怎麼改選其他頁的種子。
- **審查修正（2026-11-16）**：footer 不再顯示名稱的跳脫反斜線（`plainText` 還原 `escapeMD` 的跳脫序列；`escapeMD` 改用日報的 `news.SafeName`，`@` 不會變成提及）；商店、釣具商店、特賣頁保留選取的商品每次重繪都重建，買完後「金幣不足」、可買數量會跟著更新（特賣買到上限時顯示「本週已達限購數量」）；世界 Boss 一鍵捐獻失敗時「返回」保留選取的物品；音樂「停止」確認時間過了按鈕自動改回「停止」；返回類按鈕改成明確標記（`btn.back`，`nav` 依標籤判斷，動作按鈕不受影響）；管理網站的新功能預覽所有區塊共用一筆交易（各區塊 SAVEPOINT、死結時整批重試），預覽中算出的日報不寫入快取；介紹網站 `Music.Prefix` 被註解吃掉的問題。
- **育苗費用改版（2026-11-16，使用者要求）**：每次育苗的費用改成「作物售價 × 一次收成數量（含產量基因加成）× 50%」，無條件進位（例如售價 300、一次收成 3 個 → 450 金幣）；原本依基因總和（300 + 20 ×（總和 − 4）²）。管理網站的設定改成 `clone_fee_pct`（一次收成售價的 %），舊的 `clone_fee_base`、`clone_fee_per_level` 不再使用（正式環境存過的快照沒有新 key，會用預設 50%）。種子庫、育苗頁顯示的費用由服務層依作物計算（`LabSeedView.CloneFee`）；介紹網站改顯示公式與範例。
- **釣魚提示改寫（2026-11-16，與 Python 版不同）**：拉扯中的 💬 提示（`fishing.IntentText`、`DodgeText`）原本只描述魚的狀態，改成用 ⭐ 直接寫出該按的按鈕（例如「⭐ 按「🎣 收線」最划算！」「⬅️⬅️ 魚往【左邊】竄！⭐ 只能按「⬅️ 左壓」，按其他鍵都會被扯！」）。魚竄向一邊時，魚的狀態那行拿掉 ⭐ 建議、改寫「（先處理竄動）」，避免兩行提示互相矛盾。
- **2026-11-17（使用者要求）**：
  - **釣魚拉扯不再逾時（與 Python 版不同）**：以前拉扯中 20 秒（`action_timeout_seconds`）沒操作就算「操作逾時」，互動失敗時魚餌等於白白被吃掉。現在拉扯中不會因為沒操作而失敗（`expire`／`needsExpire`、釣魚中心的「進行中」判斷都拿掉這個條件），畫面不再顯示期限、也不再在期限到時自動更新；重新開啟面板就能接著拉。`action_timeout_seconds` 只剩操作節奏偵測（人機確認）用來推算上一步的時間。單次釣魚最長時間（避免殘留）從 15 分鐘放寬到 60 分鐘。咬鉤後要及時拉竿的反應時間不變。
  - **減少「交互失敗」**：
    - `discordio.Interaction.Show` 尚未回應時，如果要上傳圖片，或互動建立已超過 2 秒，先 defer 再編輯原訊息。直接回應（type 7）必須在 3 秒內連同圖片傳完，正式環境「換頁 plots」曾到 5.6 秒。
    - 按到已失效的元件（Bot 重新啟動、面板閒置超過 15 分鐘）以前完全不回應。現在私密的農場面板會在同一則訊息直接重開（`Commands.ReopenPanel`，釣魚進行中時直接回到釣魚畫面），其他訊息則私密回覆「這個按鈕已經失效了」。
  - **特殊種子依作物篩選**：種子庫、農田頁、雜交頁的種子改成同作物排在一起（`sortSeedsByCrop`）。
    - 種子庫：沒選種子時第 2 列是「🔎 篩選作物」選單（全部／只看某作物，超過 25 項時選單內翻頁）。選了種子後這一列讓給「種下」選單，按「🔎 取消選取／篩選」回來。
    - 2026-11-30 使用者要求農田頁、雜交頁都改成種子庫的做法（`Panel.cropFilterMenu`，種子庫、丟棄頁也共用）：種子選單下面另外一列「🔎 篩選作物」選單，不用先選篩選項把種子選單換掉。
    - 農田頁：「🧬」選單照常直接列出全部種子可以勾選（改到第 3 列），篩選選單在下面一列。化肥選單佔掉第 3 列時元件列不夠，才退回舊做法：種子選單第一項「🔎 篩選作物」把這一列換成作物清單（測試 `TestPlotsLabFilterFallback`）。篩選一律選用，不篩選也能直接種。
    - 雜交頁：母本、父本各自一個篩選選單（「♀ 🔎 篩選作物」「♂ 🔎 篩選作物」），放在各自的選單下面，選好之後也一直顯示，隨時可以改篩選、改選其他種子（當天第一版只顯示正在選的那一個，使用者反映選完母本就不能換）。5 列分別是母本、母本篩選、父本、父本篩選、按鈕，所以水晶催化劑從選單改成最後一列的切換按鈕（`nextCatalyst`：不使用 → 生長 → 產量 → 品質 → 突變 → 不使用）。
    - 父本選單一開始就顯示（2026-12-09，使用者反映選完母本才冒出父本選單，介面跳動容易按錯）：可以先選父本，母本改選成同一顆時清掉父本；還沒選母本時父本選項不顯示配對結果；父本篩選選單依所有可用的種子決定要不要顯示，選母本前後列數不變。
  - **加工設施升級（Migration 0043：`farm_buildings.level` 0–3）**：磨坊、烘焙坊、果醬工坊在「🏗️ 建造設施」頁各可升 3 級（`balance.BuildingUpgradePrices` 15,000／50,000／100,000 金），加工時間 -15%／-40%／-60%（`balance.CraftSeconds`，整張訂單的秒數無條件進位）。
    - 選了設施後要再按「確認升級」才扣錢。升級記為 `build` 交易，計入「農場建設」任務與發展點數。
    - 升級後新開的訂單（含自動加工機開的訂單）才縮短，已經排隊的訂單時間不變。加工頁的設施狀態與配方時間依等級顯示。畜舍不能升級。
  - **實驗室限定突變補上說明**：夜光、豐收、水晶作物的效果以前只在介紹網站，遊戲內沒寫。現在「🧬 品質與突變」頁多一段「🔬 實驗室限定突變」，實驗室說明頁也列出效果，種子庫選到有這三種突變的種子時會顯示效果（`labMutationEffect`，數值取自 `balance.GlowPricePct` 等常數）。
  - **每日天氣（Go 版新增，不需要 Migration）**：`internal/game/weather`。每天（台灣時間 0 點換）全服抽一種天氣，只由日期決定（SHA-256("weather-YYYY-MM-DD")，同日報傳聞的做法），不寫資料庫。
    - ☀️ 晴天（35%）：澆水後生長時間 -10%。☁️ 陰天（30%）：沒有效果。🌧️ 雨天（25%）：種下的作物自動澆水，釣魚稀有度 稀有 +3%、史詩 +1%、傳說 +0.3%（從普通扣除，手動釣魚、自動釣魚機與釣魚中心的機率顯示都適用）。⛈️ 暴風（10%）：收成時每格少 1 個（至少留 1 個；使用者要求，原本 2 個），每種守護這格的防守設施（稻草人、警戒犬、防盜圍欄，同種重疊算一次）擋下 1 個，所以有防守設施守護的格子不會損失。
    - 天氣做成虛擬事件（`weather.EventID` = -1，名稱「今日天氣・晴天」等），由 `GameService.activeEvents` 加進生效事件清單，所以走 `events.BonusOf`，與管理員開的活動相加、共用上限，交易紀錄的 `applied_events` 也會記上。防守設施只減輕天氣造成的部分（`weatherLoss`／`plotGuards`）。「現在進行中的活動」與監控網站的活動清單不列天氣。
    - 總覽頁 footer 第一行顯示今日天氣與效果（最底部，緊貼按鈕）。
    - 測試：`svctest.Prepare` 把天氣固定為陰天（`weather.Fixed`），結果不隨測試日期改變；天氣的測試自己指定。
  - **送禮與互助（Go 版新增，Migration 0044）**：用正面互動平衡偷菜。規則與數值在 `internal/game/aid`，可在管理網站「新功能設定 → 🤝 送禮與互助」調整（featurecfg key `aid`）；服務在 `services/aid.go`，面板是「更多功能 → 🤝 送禮互助」（偷菜頁也有入口，`pages_aid.go`）。
    - 🎁 送禮：送同伺服器的玩家一份作物，只能送**普通品質、沒有突變**的作物，一份最多 10 個、總價值（作物基本售價 × 數量）最多 1,500 金（`aid.GiftLimit`；2026-12-08 起面板可以選數量）。對方倉庫放不下時不能送。雙方各得 30 金。
    - 💧 幫忙澆水：把對方所有等待澆水的土地一次澆好（算一次；澆水紀錄寫在對方農場，套用對方的溫室、天氣等加成），雙方各得 20 金。
    - 防止小號洗錢：雙方都要 Lv.5 以上、農場建立滿 3 天；每天送出 1 份、收到最多 2 份；每天最多幫 3 位玩家澆水、最多被 3 位玩家幫忙；同一對玩家同一種互助一天只能一次（台灣日期）。獎勵的交易類型 `aid_gift`／`aid_water` 加進 `ranking.NetGoldExcluded`，不算「淨賺金幣」（Go 版新增，Python 沒有這兩種類型）。
    - Migration 0044：交易類型新增 `aid_gift`、`aid_water`（雙方各一筆，說明寫明對象與內容）；新表 `aid_logs`（kind gift／water、送出與收到的農場、群組、物品與數量、`aid_day` 台灣日期）計算每日上限。降版刪除 `aid_logs`，這兩種交易改記成 `admin_adjust`。
    - 雙方農場依 farm_id 由小到大鎖定（同分享種子），避免互相送禮時死結。
  - 實驗室主頁本來就有「🔄 重新整理」按鈕。研究完成後「領取」按不了的情況，其實是面板閒置超過 15 分鐘後失效，現在會自動重開面板。
- **2026-11-18（移植包 `farmgo_移植包_20261118.zip`，全部是 Go 版新增，Migration 0045）**：整檔覆蓋 42 個檔案、新增 9 個程式檔與 33 張圖片；基準是 2026-11-17 的 `d4b21e5`，套用前逐檔比對過，沒有蓋掉之後的修改。
  - **乳品工坊**（`dairy`，3,000 金，可升級 3 次，`farm_buildings.building_code` 沒有 CHECK，免 Migration）：起司（牛奶 ×3）、奶油（牛奶 ×2）、美乃滋（雞蛋 ×3）。烘焙坊新增蛋糕（麵粉 ×2＋雞蛋 ×2＋牛奶）、草莓蛋糕（蛋糕＋草莓果醬）、寵物零食；果醬工坊新增綜合果醬（草莓 ×2＋葡萄 ×2）；磨坊新增幸運香包（藥草 ×3＋羊毛）。農場圖的建築底圖改成 4 位元（多了乳品工坊），`yard/base_*_XXXX.png` 新增 32 張，原本 3 位元的底圖仍用在沒有乳品工坊時。
  - **限時增益道具**（`balance/boosts.go`、`services/boosts.go`、`bot/pages_boosts.go`，背包「✨ 增益道具」使用，記在 `farm_effects`，效果期間再用會延長）：🧥 雨衣稻草人（300 金，24 小時暴風不吹壞作物）、🚿 灑水器（400 金，24 小時非晴天也有晴天的生長加速）、🧧 幸運香包（2 小時種植突變 +3%、菇房稀有菇 +15 個百分點）、🦴 寵物零食（6 小時寵物效果 ×1.5，最多 100%）。
  - **3 隻新寵物**（Migration 0045 放寬 `farm_pets.pet_code` 的 CHECK；降版刪除這三種寵物）：🐰 兔子（菇房每床收成 +X%）、🐦 小鳥（釣魚含自動釣魚機稀有以上機率提高，`pets.BirdFishBP`）、🦔 刺蝟（清除乾枯作物時救回 X%，`salvageWithered`；2026-11-22 改成收成時品質升級，見下方）。購買與升級沿用 `buy_item`。兔子、小鳥、刺蝟還沒有農場圖素材，暫時不畫。
  - **面板**：總覽待辦區（`services/todo.go`：菇房、實驗室、魚簍的狀態，只讀不鎖）、損益顯示、物品用途查詢（`bot/itemusage.go`）、圖鑑進度、「更多功能」選單分組、一鍵收成並重種（`HarvestAndReplant`）／收齊、離線摘要（`awayActivity`、面板逾時時 `MarkSeen`）。
  - **新手引導成就**（分類 `guide`，5 個：第一次收成、第一筆生意、農場升到 2 級、第一份動物產品、第一件加工品）；總覽 footer 依 `GuideOrder` 提示下一步。老玩家會立刻達成，可領 400 金、肥料 ×3、蚯蚓 ×1。
  - 新測試：`services/boosts_test.go`、`dairy_test.go`、`oneclick_test.go`、`away_test.go`。這次的修改還沒在 Discord 上實機測試過。
- **2026-11-19（使用者要求，Go 版新增）**：
  - **加工品售價表**：加工頁新增「📋 售價表」按鈕（`bot/pages_craftprices.go`，頁面 `craft_prices`），依設施列出所有加工品（含還沒建造的設施）的售價、原料、時間，以及和原料直接賣掉相比的損益 %。
  - **待辦區顯示探險**：總覽待辦區列出探險隊的區域與回來時間；回來後提示「可以領取獎勵」並有「⛰️ 領探險獎勵」按鈕。查詢併進 `TodoSummary` 原本那一條 SQL（`LEFT JOIN exploration_logs`），總覽頁 SQL 次數不變。
  - **釣魚結算畫面**加「🛒 釣具商店」按鈕，結算後可以直接補魚餌。
  - **分享種子每天可收 3 位玩家**：玩家反映送不出特殊種子，原因是對方當天已經收過另一位玩家的分享（每人每天只能收 1 位）。`seedlab` 預設的 `share_receive_senders` 改成 3，正式環境存過的設定也改成 3。分享選單會標出「🚫 今天已收滿 N 位玩家的分享」的對象（`ShareTargets` 多算對方當天收過幾位其他玩家、自己是否已送過；`LabShareTargetView.Full`）。
- **2026-11-19（移植包 `farmgo_移植包_20261119.zip`，全部是 Go 版新增，Migration 0046）**：整檔覆蓋 73 個檔案、新增 51 個（程式、圖片與設計文件）；基準是 2026-11-19 08:38 的版本（已含 `129960c`），套用前逐檔確認 `129960c` 的修改都還在（唯一改掉的是售價表測試的「📈」，因為售價改成浮動）。設計與流程圖見 `金幣回收_外觀與擴充流程圖.md`。
  - **退出伺服器移出群組**（`discordio/members.go`）：收到成員離開事件就移出該伺服器的群組（要 `DISCORD_MEMBERS_INTENT=true` 並在 Developer Portal 開啟 Server Members Intent）；沒開也會在 Bot 啟動時與每天 00:00 比對一次。
  - **好友助力改成拔草**、**加工品浮動售價**（`game/craftprice`、`services/craftprice.go`，每 3 天換價，售價表顯示下次換價）、**兔子／小鳥／刺蝟畫在農田圖上**。
  - **金幣回收第二波**：改名費逐次加價（以前付過 300 金改名的也算次數）；稱號每月限定（可設定販售期間）；季節限定裝飾 12 件；魚簍 Lv.5～10、倉庫後段（最多 600 格）、素材背包擴充（`farms.material_bag_level`）；土地第 17～32 格（第二塊農田畫在農田圖下方，農場等級最高 29）；名牌（排行榜、日報、Boss 排行名字前的 emoji）；農會聲望（捐金幣，1 金 = 1 點）；農場主題（雪地、櫻花、夜景）、寵物帽子與換色；每週系統拍賣（出價先凍結金幣、被超過退回、結標回收）。
  - **種植選單**顯示種下澆水後實際的生長時間（所有加速都算進去）；**種子實驗室**可一次鑑定多顆種子。
  - **可在管理網站調整的設定**新增 4 個 key：`expansion`（改名與擴充）、`cosmetics`（外觀收藏）、`reputation`（農會聲望）、`auction`（每週拍賣）。
  - **Migration 0046**（Python 專案）：`farms` 新增 `badge`、`theme`、`material_bag_level`（0～10）、`reputation`；`farm_pets` 新增 `hat`、`color`；新表 `farm_cosmetics`、`auctions`、`auction_bids`；交易類型新增 `reputation_donate`、`auction_bid`、`auction_refund`、`auction_win`（都加進 `ranking.NetGoldExcluded`）。降版刪除新表與欄位，四種交易改記成 `admin_adjust`；進行中拍賣凍結的金幣不會自動退回。`db.AlembicHead` 改為 0046。
  - 新測試：`services/auction_test.go`、`goldsink_test.go`、`craftprice_test.go`、`crops_grow_test.go`、`expansion_test.go`、`discordio/members_test.go` 等。注意：正式環境若存過「自動釣魚與魚簍」設定，魚簍 Lv.5～10 要到管理網站補上。
- **2026-11-19 晚（移植包 `farmgo_移植包_20261119_perf.zip`，累積包，全部是 Go 版新增，Migration 0047）**：內含上一包＋中英文切換（`_i18n`）＋農田主題改版（`_theme`）＋壓測後的效能修正。套用前逐檔比對：上一包的檔案在這包裡都是同一份或更新的版本，0046 Migration 完全相同。
  - **中英文切換**：新套件 `i18n`（專案根目錄，見目錄結構）。Bot 所有面板有英文版，玩家在「🧭 更多功能」切換（存在 `players.language`），沒選過時跟著 Discord 用戶端語言（繁／簡中 → 繁中，其他 → 英文）。介紹網站右上角 🌐 切換（`?lang=` → Cookie `farmgo_lang` → 瀏覽器語言）。交易紀錄與管理紀錄維持中文。
  - **Migration 0047**（Python 專案）：`players.language`（可為 NULL，CHECK zh-TW／en）。降版刪除欄位，玩家選過的語言消失。`db.AlembicHead` 改為 0047。
  - **農田主題改版**（`farmimage/field_theme.go`、`farm/field/masks/`）：柵欄內側的草、泥土格邊框、柵欄與樁頂都換成主題素材；主題改為雪地、夜景、海灘（100,000）、城堡（200,000），**櫻花移除**（已套用的農場顯示預設外觀，不退費）。舊的 6 張主題素材已刪除。
  - **效能修正**：英文的逐詞補翻譯原本是 2111 組詞的大型正規表示式，英文玩家多時吃滿 CPU（壓測 1000 人只有 191 次／秒），改用 `strings.Replacer`（結果相同）後 1,031 次／秒、P95 1.5 秒；主題農田圖的庭院背景依主題與尺寸快取。新增壓測 `bot/stress_test.go`（`FARMGM_STRESS_TODAY=1`）、`site/stress_test.go`。
  - **套用時修正**：`.dockerignore` 原本只放行 `cmd/`、`internal/`，移植包的 `Dockerfile` 新增的 `COPY i18n ./i18n` 會建置失敗，補上 `!i18n/`。
- **2026-11-19 晚（使用者要求，Go 版新增）**：
  - **特殊種子顯示生長時間**：農田頁的特殊種子選單原本只顯示基因星等，現在和一般作物一樣在說明欄最前面顯示「⏱️ 種下澆水後實際的時間」（`LabSeedView.GrowSeconds`，只有 `PlantableLabSeeds` 會填：所有加速＋生長基因＋種子本身的突變，和澆水時的 `growBoosts.seconds` 同一個算法）。測試 `TestLabSeedGrowTimeMatchesWatering` 確認顯示的時間等於澆水後實際的成熟時間。
  - **上傳伺服器數到 top.gg**（`discordio/topgg.go`）：設定 `TOPGG_TOKEN` 時，Bot 重開（登入）時與每天台灣時間 00:00 各上傳一次所在的伺服器數。先用 v1 `PATCH /api/v1/projects/@me/metrics`（`Bearer`），認證失敗（401／403）再改用 legacy v0 `POST /api/bots/{bot_id}/stats`；失敗隔 1 分鐘重試，最多 3 次。Token 不寫進日誌，沒設定時不執行。
  - **種子實驗室加進總覽的「更多功能」選單**：放在【生產】組的「加工」後面（`moreEntries`、`ui.more.lab`），也會出現在最近用過的入口；農田頁原本的「🧪 種子實驗室」按鈕保留。
- **2026-11-20（移植包 `farmgo_移植包_20261120.zip`，全部是 Go 版新增，Migration 0048）**：新玩法六項，整檔覆蓋 35 個檔案、新增 49 個（程式、圖片與設計文件 `新玩法六項_流程圖.md`）。基準是 2026-11-20 09:07 的版本（已含 `41c39ed`），套用前逐檔確認 `5ee3559`、`41c39ed` 的修改都還在。
  - **天氣奇遇**（`game/weather/luck.go`、`services/weatherluck.go`）：暴風隔天的雷擊種子（必定突變）、乾旱時遺跡出現枯井、毛毛雨菇房加產、彩虹日藏寶圖碎片掉率加倍＋可撿一片；總覽 footer 顯示天氣預報。
  - **藏寶圖碎片**（`game/treasure`、`services/treasure.go`）：探險、釣魚、偷菜、NPC 訂單會掉碎片，集滿 4 片到本週地點挖寶，碎片可以 3 換 1。
  - **NPC 限時訂單**（`game/npcorder`、`services/npcorder.go`、`bot/pages_npc.go`）：6 位客人、3 個訂單欄位，報酬比市價高，可付費換單，連續交貨有獎勵。
  - **蜂箱**（`game/beehive`、`services/beehive.go`、`bot/pages_beehive.go`）：農場 Lv.3 開放，放在一格空地（那一格不能種）；周圍作物突變率提高、產蜂蜜、叮小偷。新物品 `honey`、加工品 `honey_cake`（麵包坊）、`honey_milk`（乳品工坊）。
  - **伺服器委託板**（`game/questboard`、`services/questboard.go`）：沿用群組任務（`quests.created_by = 'questboard:<難度>'`），每週由背景結算自動出三張，完成後全群組 24 小時增益，Lv.3 以下的貢獻加倍。
  - **品評會**（`game/fair`、`services/fair.go`、`bot/pages_fair.go`）：每個伺服器每週一場，評審分數＋人氣投票，前三名分獎池。**2026-12-10 停辦，程式已移除**（見下方 2026-12-10 段落）。
  - **Migration 0048**（Python 專案 `0048_fair.py`）：新表 `fair_entries`、`fair_votes`（已加進 `dbtest.GameTables`）；交易類型新增 `fair_entry`、`fair_reward`。降版刪除兩張表、兩種交易改記成 `admin_adjust`；還沒結算的品評會報名費與作品不會自動退回。`db.AlembicHead` 改為 0048。其他五項不需要 Migration（資料存在 `farm_tools.settings`，沿用既有交易類型）。
  - **套用時修正的測試**：`TestQuestBoard` 收成時沒有帶群組上下文，任務不會計分，改用 `InGroupContext`；`TestDairyIsUpgradableAndListsRecipes` 的乳品工坊配方數從 3 改成 4（多了蜂蜜牛奶）。蜂箱叮小偷沒有自動測試。
- **2026-11-20（使用者要求，Go 版新增）**：**丟棄特殊種子**。種子庫多一個「🗑️ 丟棄種子」按鈕（沒選種子時在第 3 列；選了種子時在最後一列，進去會預先勾選那一顆），新頁面 `lab_discard`（`buildLabDiscard`）用複選選單勾選要丟的種子，可以翻頁、篩選作物，勾選跨頁保留，按兩次「確認丟棄」才執行。服務 `DiscardLabSeeds`：一次最多 25 顆、只能丟自己種子庫裡的種子（培育中、已種下的不行，任一顆不符整筆不生效），種子標成 `used`，不退任何東西；記一筆 `seed_lab` 交易（不動金幣）。沒有實驗室也能丟朋友分享的種子。不需要 Migration。測試 `TestLabDiscardSeeds`。
- **2026-11-20（使用者要求，Go 版新增）**：**拆除蜂箱**。蜂箱頁多一個「🪓 拆除蜂箱」按鈕（按兩次確認），服務 `RemoveBeehive`：先結算蜂蜜並全部收進倉庫（記成 `craft_collect`；倉庫放不下全部時不拆，請玩家先清空間），再把 `farm_tools.settings` 清成空的，那一格變回空地。不退費、等級歸零，重新放置要再付放置費。拆除記一筆 `buy_item`（不動金幣）。測試 `TestRemoveBeehive`、`TestBeehiveRemovePanel`。
- **2026-11-21（使用者回報，修正）**：任務競賽頁領完群組任務獎勵後，任務還一直列在「🎁 領取任務獎勵」選單、也還算在「有 N 個任務獎勵可以領」裡（Python 版也是這樣：`PlayerQuests` 沒有查領獎紀錄）。改成 `PlayerQuests` 一次查出玩家的領獎紀錄（`community.PlayerClaims`）填進 `MyClaim`，領過的任務顯示「✅ 已領取：…」、不再列進領取選單。另外蜂箱頁的花類作物說明把「緋月花」改成正確的作物名稱「赤月花」（`crimson_moon_flower`）。測試 `TestClaimedQuestLeavesClaimMenu`。
- **2026-11-21（使用者要求，Go 版新增）**：**販售頁直接顯示加工品的浮動售價**，不用切到加工品售價表。`BuildBackpack` 的加工品帶出本期的總成本、範圍與下次換價時間（`BackpackLine.PriceCost／PriceLow／PriceHigh／PriceUntil`；監控網站的背包 JSON 多 `price_cost`、`price_low`、`price_high`）。販售頁每一項加一行「📈／📉 浮動售價：比成本 N 金 ±X%（範圍 低～高），某時換價」，選單選項的說明加「比成本 ±X%」，選了之後的確認欄位也有同一行。不浮動的商品（菇類、動物產品）不顯示。測試 `TestSellShowsFloatingCraftPrice`。
- **2026-11-21（使用者要求，Go 版新增）**：**水晶作物也能當加工原料**。`CraftMutations` 加上 `crystal`（扣除順序：無突變 → 巨型 → 快速生長 → 水晶），水晶作物的售價和普通的一樣（只在收成時多給水晶），所以和巨型、快速生長同樣處理；仍只收普通品質。NPC 訂單交貨（`orderMutations`）、自動加工機、介紹網站的說明也跟著改。夜光、豐收作物不收。測試 `TestCraftUsesCrystalCrops`。
- **2026-11-21（使用者要求，刪除）**：**刪除天氣奇遇的「⚡ 雷擊種子」**（暴風隔天在第一格空地種下保證突變的作物）。刪掉 `weather.LuckLightning`、`LightningMutations`、`LuckToolCode`、`services/weatherluck.go`（`PickLightningSeed`、`lightningReady`）、`FarmStatus.LightningReady`、`plantForced`（併回 `plantWith`）、農田圖的雷擊點與素材 `field/lightning_spot.png`、總覽待辦與農田種植選單的「撿起雷擊種子」、相關翻譯與測試。暴風隔天不再有奇遇；其他三種奇遇（枯井、毛毛雨、彩虹日）不變。已經種下的雷擊作物照常生長；舊的撿取紀錄（`farm_tools` 的 `weather_luck`）留在資料庫，不再讀取。
- **2026-11-21（使用者要求，調整）**：**蜂蜜改版**。蜂蜜售價 80 → **300**；產蜜改成固定**每 12 小時 2 罐、每個蜂箱最多存 10 罐**，不分等級，天氣與周圍的花類作物都不再影響（刪掉 `beehive.BaseHoney`、`Capacity` 陣列、`WeatherPct`、`FlowerCrops`、`PerInterval` 與 `hiveFlowers`；`Accrue` 不再需要花的格數）。蜂箱等級只影響授粉突變與叮小偷。舊規則下 Lv.2、Lv.3 存超過 10 罐的蜂蜜會保留，收走之前不再增加。總覽只要蜂箱裡有蜂蜜，就有「🍯 收蜂蜜」按鈕，**按一下直接全部收進倉庫**（不用進蜂箱頁；`todoGo.collectHoney`）。蜂蜜蛋糕、蜂蜜牛奶的浮動售價依原料成本計算，會跟著蜂蜜漲價。測試 `TestAccrue`、`TestOverviewCollectsHoney`。
- **2026-11-21（使用者要求，調整）**：**蜂箱最高等級 Lv.3 → Lv.5**。新增兩級（`beehive.MaxLevel = 5`）：升到 Lv.4 花 100,000 金幣（突變 +2.5%、叮小偷 30%），升到 Lv.5 花 200,000 金幣（突變 +3%、叮小偷 35%）；Lv.1～3 不變。產蜜不分等級。農田圖的蜂箱素材只有 3 張，Lv.4、Lv.5 沿用 Lv.3 的圖。測試 `TestBeehive` 升到 Lv.5 並確認不能再升。
- **2026-11-21（使用者要求，Go 版新增）**：**升級價格、擴充格數與道具價格都可以在管理網站調整**，不需要 Migration，預設值和原本寫在程式裡的數值相同。
  - **「改名與擴充」（key `expansion`）多三項**：土地第 5～16 格每格的價格（`land_prices`，預設 `balance.UpgradePrices`）、倉庫 300 格以內每次擴充的價格（`warehouse_prices`，預設 `balance.WarehouseExpansionPrices`）、倉庫每次擴充的格數（`warehouse_step`，預設 50）。清單比級數短時之後都用最後一個價格。原本「倉庫上限要對齊每 50 格」的處理拿掉（擴充時本來就以上限截斷）。素材背包的價格與每級格數本來就在這張卡片。讀取一律經 `expansion.LandPrice`／`WarehousePrice`／`WarehouseStep()`；商店的倉庫說明、介紹網站 `/api/guide` 的 `upgrade_prices`、`warehouse_step`、`warehouse_prices` 都改讀設定。
  - **新設定「設施與道具價格」（key `upgrades`，新套件 `game/upgrades`）**：加工設施升級各級價格與縮短的加工時間 %（最多 3 級，因為 `farm_buildings.level` 的 CHECK 是 0～3）；蜂箱各級價格（第 1 項是放置費）、突變加成、叮小偷機率（萬分比，最多 10 級）、搬家費、產蜜間隔（小時）、每次幾罐、存量上限；所有道具（自動釣魚機、加速沙漏除外，它們有自己的設定）、防守設施、建築的價格。降低等級數時，已超過的設施／蜂箱以新的最高等級計算效果，等級不收回（`beehive.Parse` 接受到 Lv.10）。
  - **程式的改動**：`balance.BuildingUpgradePrices`、`BuildingUpgradeCutPct`、`BuildingMaxLevel`、`CraftSeconds` 移到 `upgrades`（`BuildingUpgradePrice`、`BuildingCutPct`、`BuildingMaxLevel`、`CraftSeconds`）；`beehive.MaxLevel`、`Prices`、`MutationBP`、`StingBP`、`MoveFee`、`IntervalSeconds`、`HoneyPerInterval`、`Capacity` 改成函式。道具價格沿用 `balance.RegisterPrice`；防守設施與建築的價格改經新的 `balance.DefenseOf`／`BuildingOf`（`upgrades` 以 `SetPriceHooks` 登記），原本直接讀 `balance.Defenses[...]`／`Buildings[...]` 的地方都換掉。防守頁的巡查券價格原本讀 `balance.Items`，改成 `ItemOf`。
  - **修正**：管理網站存設定的 `featureKeyRe` 原本是手寫清單，漏了 `expansion`、`cosmetics`、`reputation`、`auction`，這四張卡片按儲存會失敗（參數格式不正確）。改成由 `services.FeatureKeys` 產生。
  - 監控網站：「改名與擴充」卡片多兩個價格清單與倉庫每次格數；新卡片「設施與道具價格」（`upgradesCard`，`FeatureSettingsView` 多 `defenses`、`buildings` 清單）。
  - 測試：`game/upgrades/upgrades_test.go`、`game/beehive` 的 `TestConfigurable`、`game/expansion` 的 `TestEarlyPricesConfigurable`、`web/admin_test.go`（從管理網站存 `upgrades`、`expansion`）。
- **2026-11-22（使用者要求，Go 版新增）**：**總覽精簡版、刺蝟改效果、自動販售機保留條件**，不需要 Migration。
  - **總覽預設精簡版**（使用者反映手機上太長）：不列每塊土地（只留標題第一行，土地明細在農田頁）；倉庫、所屬群組、農田統計、動物、加工 5 個並排欄位（手機上會一個個往下疊）合併成一個「📋 農場狀態」欄位，每項一行；活動不顯示說明；日報只留前 2 行。「更多功能」選單最後一項「總覽：完整版／精簡版」切換，記在 Bot 記憶體（`Commands.mainFull`，以 Discord 使用者為單位），Bot 重啟後回到精簡版。測試 `TestOverviewListsCropsAndTimes` 兩種版本都驗證。
  - **刺蝟改成收成時品質升級**（原本清除乾枯作物時救回 X%，使用者認為常玩的不會讓作物乾枯、不常玩的也不在意）：主人收成時每格 X% 機率品質提升一級（普通 → 優良 → 稀有 → 傳說，`pets.UpgradeQuality`；機率沿用寵物加成，寵物零食同樣 ×1.5），結果附「（🦔 刺蝟吃掉害蟲，品質提升為…）」。在自動販售判斷之前套用，所以升級後的品質也適用保留條件。`salvageWithered` 刪除。已養的刺蝟等級不變。
    - 同日補充（使用者反映看不到刺蝟觸發）：單格收成本來就逐格寫出，但一鍵收成（含收成並重種）與自動收割機的摘要只彙總數量，看不到刺蝟。`HarvestDetail` 多 `Hedgehog`，摘要多一行「🦔 刺蝟吃掉害蟲，N 格品質提升一級」（`HedgehogNote`、i18n `svc.harvest.hedgehog`）。交易紀錄（`game_transactions.detail`）原本就有寫。測試 `TestNewPetsAndTreat` 加一鍵收成的檢查。
  - **自動販售機保留條件**：例如小麥只保留可以加工的，其他品質、突變的自動賣出。設定記在 `farm_tools.settings.keep`（作物代碼或 `hybrid` → 條件清單；`*` 是「所有作物」，作物沒有自己的條件時套用；空清單＝不保留，會蓋過所有作物的條件）。條件：可以加工的（普通品質且突變在 `CraftMutations`）、各品質（`q:good` 等）、各突變（`m:golden` 等），符合任一就放進倉庫（倉庫滿了不能收成，和沒勾選的作物一樣）。服務 `SetAutoSellerKeep`、`autoSellsLot`；`AutoSellerView.Keep`。
  - 面板：販售項目與保留條件移到新頁面「🏧 自動販售機設定」（`pages_autoseller.go`，背包頁只留摘要與入口按鈕）：第 1 個選單勾選販售項目，第 2 個選單選作物（所有作物＋有勾選販售的作物），第 3 個選單勾選保留條件（另有「不保留」「跟著所有作物」）。
  - 測試：`TestAutoSellerKeep`、`TestAutoSellerItemsFromBackpack`（改寫）、`TestNewPetsAndTreat`（刺蝟）。
- **2026-11-22（使用者要求，Go 版新增）**：**寵物的數值每種分開設定**（原本貓咪、狗狗、兔子、小鳥、刺蝟共用一組），不需要 Migration。
  - 設定 `pets` 多 `per_pet`（寵物代碼 → `buy_price`、`upgrade_prices`、`base_pct`、`pct_per_level`）。最上層的 4 個數值變成沒有個別設定時的預設，所以之前存的快照照常可用；個別設定缺少的欄位也用最上層的。每種寵物各自檢查最高等級加成不超過 100%。驗證後的設定一律包含每種寵物的完整數值。
  - API 改成帶寵物代碼：`pets.Of(code)`、`BuyPrice(code)`、`UpgradePrices(code)`、`MaxLevel(code)`、`BasePct(code)`、`PctPerLevel(code)`、`BonusPct(code, level)`、`UpgradePrice(code, level)`（依 `featurecfg.Version()` 快取）。
  - 監控網站「寵物」卡片改成每種寵物一列（領養價格、升級價格、Lv0 加成、每級再加、加成範圍預覽）；`FeatureSettingsView.Pets` 提供寵物名稱與效果。介紹網站 `/api/guide` 的 `pets` 每一項多自己的數值（最上層仍是貓咪的，給貓咪表格用），寵物表格的效果附上各自的 X 範圍與領養價格。Bot 說明頁的寵物段落改成「每種寵物的價格與加成不同，到寵物頁查看」。
  - 測試：`game/pets` 的 `TestSettings`、`TestPetsSettingsApplyAndReset`（狗狗個別設定）。
- **2026-11-22（使用者要求，調整）**：**蜂箱入口與「收蜂蜜」移到農田頁**，不需要 Migration。
  - 「🌱 農田」頁最下面一列多「🐝 蜂箱」入口（農場 Lv.3 以上或已經放了蜂箱才顯示）；有蜂蜜時多「🍯 收蜂蜜（N 罐）」按鈕，按一下全部收進倉庫。
  - 總覽「🧭 更多功能」拿掉「蜂箱」；總覽的待辦區仍然提示有幾罐蜂蜜，但不再有收蜂蜜按鈕（`todoGo.collectHoney` 刪除，i18n `ui.todo.go_beehive` 刪除）。
  - 農田頁元件最多 5 列，蚯蚓、化肥選單、特殊種子選單、種子製造機都出現時會放不下，所以依序加入：收蜂蜜（第 1 列滿了自動換列）→ 菇房、實驗室、蜂箱、擺設、回總覽 → 種子製造（還有空位才放，山洞頁也進得去）。連收蜂蜜都放不下時，蜂箱按鈕直接改成收蜂蜜（收完就變回蜂箱入口）。新增 `Panel.freeButtonSlots` 計算剩下的按鈕空位。
  - 測試：`bot/panel_beehive_test.go` 的 `TestPlotsCollectsHoney`（取代 `TestOverviewCollectsHoney`）。
- **2026-11-22（使用者要求，Go 版新增）**：**偷菜被擋下也算一次下手，每天對同一位玩家最多試 2 次**，不需要 Migration。
  - 原因：原本（和 Python 版一樣）每日上限只算成功的偷菜，被防守設施擋下不算，小偷可以對同一個人一格一格試到成功為止（正式環境 7 天內有 50 組「被擋過、同一天又偷到」，共被擋 100 次）。
  - 新常數 `balance.StealAttemptsPerVictimPerDay = 2`：成功仍是每天 1 格（`StealPlotsPerVictimPerDay`），另外下手次數（成功＋被阻止）每天最多 2 次。傳說扒手手套照舊不受限制。
  - `repositories/steals`：新增 `AttemptsSince`；`victimsAtLimitSQL`／`VictimsAtLimit` 多一個 attempts 參數（成功土地數達上限或下手次數達上限都算到頂）；`CandidatePlots` 多 `attemptsPerVictim`。`StealCrop` 在防守判定前檢查次數；`StealFarmView` 多 `AttemptsUsed`、`AttemptsLeft`、`AttemptsReached`。
  - 面板：農田畫面顯示「最多試 2 次（還剩 N 次）」，次數用完顯示「下手 2 次都被擋下了」；玩家選單改成「今天已偷過或試滿 2 次」；footer、說明頁、介紹網站（`steal_attempts_per_day`、`g-steal-tries`、`i18n/site/en.json` 的英文片段）同步。
  - 測試：`services/defense_test.go` 的 `TestBlockedAttemptsCountTowardDailyLimit`、`repositories/steals` 的 `AttemptsSince`／`VictimsAtLimit` 次數上限。
- **2026-11-22（使用者要求，Go 版新增）**：**消耗型道具改放素材背包**（化肥、蚯蚓、加速沙漏、雨衣稻草人、灑水器、巡查券），不需要 Migration。
  - 原因：道具原本佔倉庫，倉庫常被作物塞滿，玩家不敢一次多買，要一直進商店。
  - `inventory.ConsumableCodes()`（`balance.Items` 裡 Kind 為 consumable 的道具）加進 `BagCodes()`，倉庫／素材背包用量的 SQL 與 `IsMaterial` 自動跟著改；商店購買改用 `ensureItemSpace`；簽到、成就的 `grantReward` 依物品分別檢查倉庫與素材背包，素材背包放不下才改發金幣（訊息改成「素材背包已滿」）。
  - 已持有的道具直接改算在素材背包（正式環境改完最多的一人素材背包 317／1,000，不會有人超過上限）。
  - 面板背包頁、素材背包擴充說明、介紹網站文字同步；測試 `services/items_test.go` 的 `TestConsumablesGoToMaterialBag`，並修改幾個原本用「倉庫滿」測道具放不下的測試。
- **2026-11-23（使用者要求，Go 版新增）**：**狗狗改成縮短探險時間、削弱血月花與銀河花**，不需要 Migration。
  - **狗狗**：原本（同 Python）在防守設施都沒擋住時再判定一次 X% 擋下偷菜，使用者認為防守設施多、又有蜂箱，幾乎已經擋滿，狗狗沒有作用。改成「帶路探險」：出發到山洞一般區域時探險時間 -X%（`pets.ExploreSeconds`，捨去，最多 `DogExploreMaxPct` = 50%；古代遺跡不受影響），出發時決定回來的時間。X 沿用寵物加成（寵物零食同樣 ×1.5），已養的狗狗等級不變。
    - 偷菜不再判定狗狗（`social.go`）；以前狗擋下的紀錄仍是 `blocked_by = pet_dog`，「歡迎回來」的「🐶 狗狗擋下了 N 次偷菜」照常統計舊紀錄。
    - `ExplorationOverview.DogPct`，`AreaView.DurationSeconds` 已扣掉狗狗的部分；山洞頁每個區域的時間後面加「（🐶 -X%）」。防守頁拿掉狗狗段落。說明頁、介紹網站的寵物段落與表格同步改寫（介紹網站拿掉 `g-pet-dogcap`）。
    - 測試：`TestDogShortensExpedition`、`TestDogNoLongerBlocksSteal`（取代 `TestDogBlocksStealAfterDefenses`）、`game/pets` 的 `TestDogExploreSeconds`、`TestDefensePageShopPatrolAndLog`。
  - **血月花、銀河花**（赤月花、星夜花的珍稀變種）：正式環境一格每小時約 773、600 金（其他變種約 400～450），實驗室的特殊種子收成時 85% 取回同基因的種子，幾乎可以一直種；一位玩家 7 天賣了 146 萬金。變種售價倍率從 ×4 改成 ×3（`genetics.VariantPricePctCap`，只會壓低：全域倍率比較低時用全域倍率），一般的赤月花、星夜花不變。
    - `genetics.UnitPrice`／`BasePrice` 多一個作物代碼參數（`VariantPct(code, settings)`）；售價在賣出時計算，所以已經在倉庫裡的血月花、銀河花也照新價格。突變說明（背包頁、介紹網站）在全域倍率後面附「（血月花、銀河花 ×3）」。
    - 測試：`game/genetics` 的價格檢查。


- **2026-11-24（使用者要求，Go 版新增）**：**魚塘**與**消耗品當天逐次加價**。
  - **魚塘**（Migration 0049，`game/pond`、`services/pond.go`、`bot/pages_pond.go`，設計見 `魚塘_流程圖.md`）：農場 Lv.4 開放，入口在釣魚中心與魚簍頁，不佔農田；釣魚結算畫面有「🐟 放進魚塘」。設定存在 `farm_tools`（`fish_pond`）的 settings，魚的養殖重量在 `farm_fish.pond_weight_g`，魚苗是 `farm_fish.bred`。
    - `fishrepo.InBasket` 加上 `pond_weight_g IS NULL`：魚簍、販售、Boss 捐魚自動排除魚塘裡的魚。排行榜（捕獲數、最有價值的魚）、圖鑑次數、成就的釣魚數、日報的最佳魚都排除魚苗。賣出時只寫 `sold_price`（實際售價），`weight_g`、`price` 保留捕獲時的數值。
    - 每 12 小時一個週期，打開魚塘頁或操作時結算（鎖定農場後進行，天氣由日期決定，不需要背景排程）；總覽待辦區在記憶體裡結算（不寫入），提示池養極品與飼料不足。
    - 新道具「魚飼料」（`fish_feed`，3 金，放素材背包，價格在「設施與道具價格」）；「補滿飼料」先用素材背包的，不夠的自動買。磨坊做飼料還沒做（介紹網站的說明 2026-11-25 已補）。
    - 管理網站「新功能設定 → 魚塘」可以調整各級價格、容量、成長、極品倍率、天氣倍率、繁殖等。建造、升級、補飼料記 `buy_item`，賣魚記 `fish_sell`。
    - `db.AlembicHead` 改為 0049。降版刪除魚苗，魚塘裡其他魚回到魚簍。**有玩家用過魚塘後不能切回 Python 版 Bot。**
  - **消耗品當天逐次加價**（`game/dailyprice`、`services/dailyprice.go`，不需要 Migration）：化肥 20、蚯蚓 3、沙漏 5、雨衣稻草人 2、灑水器 2、巡查券 3 個以內原價，之後每個 +10% 原價、最多 300%；「今天買了幾個」從交易紀錄（`buy_item`）算，台灣時間 00:00 歸零。商店頁顯示下一個的價格與今天買了幾個，數量按鈕顯示加價後的總價。魚飼料不加價。管理網站「新功能設定 → 消耗品每日加價」可調整。
  - 測試：`game/pond`、`game/dailyprice` 的單元測試通過；需要資料庫的完整測試（含 `TestPond`、`TestDailyPriceEscalates`、`TestPanelQueryCounts`）2026-11-24 移植後在本機測試資料庫（已升到 0049，降版也實際跑過）全部通過。移植時修正兩個測試的預期：`TestPond` 賣魚塘裡的魚時回傳既有的「魚簍裡沒有可以賣的魚。」，改成比對「魚簍」；`TestFeatureSettingsView` 的 key 清單補上 `fish_pond`、`daily_price`。`bot/querycount_test.go` 的上限先 +6（商店頁多讀今天的購買數），實測後可以收緊。這次的修改也還沒在 Discord 上實機測試過。
- **2026-11-25（使用者要求，Go 版新增）**：**自動販售機依稀有度保留自動釣魚機的魚**、**介紹網站加魚塘說明**。
  - 保留條件（`farm_tools.settings.keep`）多一個代碼 `fish`，條件是 `r:rare`／`r:epic`／`r:legendary`（`services.KeepFishChoices`）。自動釣魚機在自動販售時，符合的魚放進魚簍（之後可以放進魚塘），其他照常賣出；**魚簍滿了照常賣出**，不會因此暫停。魚不套用「所有作物」的條件，也沒有「跟著所有作物」選項。
  - `AutoFishStatus.Kept`：這次結算保留的條數；提示改成「自動販售機賣出 N 條，獲得 … 金幣；保留 M 條放進魚簍」。
  - 自動販售機設定頁：第 2 個選單多「自動釣魚機的魚」（放在第 2 項，作物太多時不會被截掉），選了之後第 3 個選單是稀有度。
  - 介紹網站：`/api/guide` 新增 `pond`（`GuideParts` 的 `pond` 部分，數值即時讀 `pond.Current()`），手冊新增「🐟 魚塘」一節、首頁新增魚塘卡片，釣魚一節補上保留稀有度的說明；英文翻譯在 `i18n/site/en.json`。
  - 測試：新增 `TestAutoFisherKeepsRareFish`，`TestAutoSellerKeep`、`TestAutoSellerItemsFromBackpack` 補上魚的情況；完整測試在本機通過。
- **2026-11-26（玩家反映「互動失敗」）**：**互動 API 失敗時記錄細節**，不改遊戲行為。
  - 正式環境 23 小時內有 44 次「更新面板失敗」，大多和「延後回覆失敗」在同一秒出現，但日誌只記了錯誤型別（`*discordgo.RESTError`），無法判斷原因。
  - `discordio.Interaction` 的回應（callback）、對話框、編輯原訊息失敗時，多記一筆「互動 API 失敗」：`op`、HTTP 狀態、Discord 錯誤碼與說明（50035 附上回應內容）、請求耗時 `took_ms`、互動建立至今 `age_ms`、是否上傳圖片；網路錯誤記 `net_timeout` 與原因。網址含互動權杖，不記錄。
  - 測試：新增 `TestInteractionAPIErrorIsLoggedWithCode`（確認記下 10062 且日誌不含權杖）。
  - 上線後查到的兩次都是 10062：Bot 在互動建立後 0.25～1 秒就送出 callback（沒有圖片），但這一個請求本身花了 2.6～3.3 秒才完成，送到時已過期。
  - 所以再加請求各階段計時（`httptrace`）：互動 API 請求超過 `SlowAPI`（1 秒）時，成功的記「互動 API 偏慢」，失敗的併入「互動 API 失敗」。記錄的欄位有：
    - `get_conn`：開始取連線，在這之前是 discordgo 的速率限制等待
    - `got_conn`、`connect`、`tls`
    - `wrote`：送完請求
    - `first_byte`：收到第一個回應位元組
    - 連線是否重用、閒置多久、是否查了 DNS
    
    用來分辨慢在 Bot 這邊的連線，還是送出後在等 Discord 回應。測試：`TestSlowInteractionAPIIsTraced`。
- **2026-11-26（使用者要求，Go 版新增）**：**菇類可以捐給世界 Boss**，不需要 Migration。
  - 作物（含新作物與變種）和魚簍裡的魚原本就依售價換算積分，不用另外設定。菇類在目錄裡屬於加工物品，只有指定了積分才能捐，所以加進預設設定 `wb.DefaultSettings().Items`（`DefaultItemOrder` 同步）。
  - 積分約為售價 ÷ 10、無條件進位，和果醬的算法相同：
    - 香菇 20、洋菇 23、金針菇 26、松露 70、發光菇 90，算糧食補給
    - 靈芝 52，算醫療補給
  - 糧食補給的說明改成「農作物與菇類；…」（英文同步）。
  - 正式環境的排程設定是快照，改預設值不會生效，要另外改 `world_boss_schedules` 的 `items`。
  - 測試：新增 `TestDonateMushrooms`。
- **2026-11-26（使用者要求削弱，Go 版新增）**：**特殊種子的珍稀變種、夜光作物不再一定出現**，不需要 Migration。
  - 起因：有玩家用帶突變的赤月花、星夜花種子種滿 16 格，收成幾乎全是血月花、銀河花或夜光作物，每天賣 30～75 萬。原本種子帶的突變種下後 100% 出現，育苗複製後也保留。
  - 種子實驗室設定（`seedlab`）新增兩個機率，預設都是 60%：
    - `variant_express_bp`：種子帶珍稀變種時，每次種下長出變種的機率
    - `glow_express_bp`：種子帶夜光作物時，每次種下出現夜光的機率
    
    `seedlab.ExpressBP`／`Expresses` 判斷。沒出現時照一般種植擲骰的結果（`services.plantWith`）。其他突變（巨型、黃金、快速、豐收、水晶）仍然一定出現，也不多擲骰。
  - 正式環境存過的 `seedlab` 快照沒有這兩個 key，會用預設的 60%。管理網站的種子實驗室卡片新增「✨ 種子帶的突變」一組可以調整。
  - 說明文字：
    - Bot：實驗室介紹、限定突變說明（夜光）、種子庫選到帶變種的種子時顯示機率。
    - 介紹網站：突變研究一段，數值由 `/api/guide` 的 `variant_express_pct`、`glow_express_pct` 讀取。
    - 中英文同步。
  - 測試：新增 `TestLabSeedVariantAndGlowExpressByChance`；`TestSeedLabYieldAndGlow` 固定亂數，讓夜光出現。
- **2026-11-27（追查「互動失敗」）**：**按鈕、選單、對話框一律先 defer 再編輯原訊息**，不改遊戲內容。
  - 上線的計時紀錄顯示，慢的都是元件的 callback。連線是重用的（沒有重新連線、TLS），請求 0～10 ms 就送完，但要等 Discord 1～3.7 秒才收到第一個回應位元組。從 VPS 直接測 Discord：ping 約 78 ms、0% 掉包，一般 API 含建立連線約 0.3 秒，網路正常。
  - 原本 `Interaction.Show` 只有上傳圖片或互動建立超過 2 秒時才先 defer，其他情況直接回 UPDATE_MESSAGE（type 7，帶完整 Embed 與元件）。現在元件與對話框一律先送 DEFERRED_UPDATE_MESSAGE（type 6，沒有內容），再 PATCH 原訊息；指令仍然直接回應。移除 `showDirectAge`。
  - 日誌的 `op` 加上回應類型（例如 `callback:defer_update`、`callback:update_message`），方便比較各類型的耗時。
  - 測試：`TestComponentShowDeferEditAndFollowup` 改成沒有圖片也先 defer；`apierror_test.go` 的 op 同步。
- **2026-11-28（Go 版新增，減少重新上傳圖片）**：**沒有圖片的頁面把訊息上的圖留成右上角縮圖**。
  - 原因：換到沒有圖片的頁面時原本會移除附件（沒被 Embed 引用的附件，Discord 會另外顯示在訊息下方），回到總覽、農田頁就得重新上傳。正式環境 3 小時內上傳了 659 次（`main` 262 次、`plots` 149 次，每次約 1～4 秒）。流量最大的釣魚（`fish_game`）、雜交（`lab_cross`）、出售頁都沒有圖片。
  - 現在 `Panel.render` 遇到沒有自己圖片、也沒有 thumbnail 的頁面時，如果上一張圖已經在訊息上（雜湊等於 `sentDigest`），就沿用那張圖、改成 `embed.Thumbnail = attachment://farm.png`，不送附件欄位。回到同一張圖的頁面時直接沿用，不重新上傳。
  - 訊息上其實沒有那張圖時（`MessageAttachments` 沒有 `farm.png`），`attachments` 改成移除附件、清掉縮圖，不會為了縮圖重新上傳。錯誤畫面照舊移除圖片。
  - 例外：世界 Boss 戰鬥區（`boss_battle`、`boss_donate`、`boss_live_board`）照 Python 只有數值面板，不放縮圖（`noThumbnailPages`）。總覽的 thumbnail 本來就是頭像，不受影響。
  - 測試：`TestUnchangedImageReusesExistingAttachment` 改成沒圖的頁面沿用縮圖、回總覽不重新上傳；`TestPanelBossImageOnlyInIntroArea` 離開世界 Boss 頁時改成留下縮圖。
- **2026-11-29（使用者要求，Go 版新增）**：**世界 Boss 的特殊作物改成每 50 金幣售價換 1 積分**（一般作物維持 10），不需要 Migration。
  - 特殊作物（`wb.IsSpecialCrop`）：12 種雜交作物與它們的珍稀變種（依 `seedlab.HybridCrops` 的作物、變種代碼），以及帶有實驗室專屬突變（夜光、豐收、水晶）的任何作物。這些作物原本就能捐（都在 `crop_types`），只是和一般作物一樣用 10 換算。
  - 活動設定新增 `special_crop_gold_per_point`（1～100,000，預設 `wb.DefaultSpecialCropGoldPerPoint` = 50）。之前建立的活動與排程快照沒有這個欄位，`Settings.SpecialGoldPerPoint()` 視為 50，所以正式環境進行中與排程的活動也直接生效。`pointsPerUnit` 改用 `Settings.CropGoldPerPoint(代碼, 突變)`；指定了固定積分的物品照舊優先。
  - 管理網站：世界 Boss 補給設定新增「特殊作物每積分金幣」（`wbs-sgpp`）；API 欄位是選填，沒帶時用 50。
  - 說明文字：Bot 的世界 Boss 說明多一行特殊作物、物品用途的積分估算（以普通品質、沒有突變計算）、介紹網站的捐獻積分（`/api/guide` 的 `special_crop_gold_per_point`），中英文同步。
  - 測試：新增 `TestDonateSpecialCrops`（一般小麥 10；夜光／豐收小麥、黃金穀物、太陽穀、水晶星夜花 50；拿掉欄位的舊活動也是 50）。
- **2026-11-29（使用者要求，Go 版新增，Migration 0050）**：**群組小鎮**（金幣回收；設計、數值與流程圖見 `群組小鎮_流程圖.md`）。同一個主群組（`farms.home_group_id`）的玩家一起捐金幣蓋建築，整個群組有加成；建築靠維護基金每次扣一週運轉，捐出的金幣直接消失。
  - **規則**（`game/town`，featurecfg key `town`，管理網站「🏘️ 群組小鎮」可調整全部數值與開關）：🏪 市集（作物售價 +3／5／7，之後每級 +1%，Lv.10 +14%）、🌬️ 風車（澆水後生長時間 -4／7／10，之後每級 -1%，Lv.10 -17%），各 Lv.0～10；研究所、豐收祭壇已定義但預設不開放（`open_lab`／`open_shrine`，第二版）。
    - 基準銷售額 S = max(上週作物銷售額, 最近 28 天週平均)，每週一（台灣時間）結算一次存在建築列上，同一週固定。
    - 建造費 = max(5,000 × 1.5^(n−1), S × 費率 × 1.5^(n−1))（市集 4%、風車 3%）；維護費 = max(最低建造費 × 30%, S × 維護比例 × 加成)（市集 60%、風車 40%）。
    - 第一筆升級捐款鎖定目標 14 天，到期沒蓋完依新的 S 重算（進度保留）；蓋好或升級送 7 天運轉；超過目標或基金上限（2 次維護費）的部分不扣。
    - 剩不到 24 小時且基金夠就續一週；到期時基金不夠就停工（加成消失），補滿一週從現在起恢復；連續停工 14 天降一級。維護費只能整週扣，不能只開 1 小時再一口氣賣東西。
  - **加成**：`boardBuffs` 把運轉中的建築和委託板的增益合成一條 SQL（UNION ALL）讀出，以虛擬活動（ID -10～-13）加進 `activeEvents`，**SQL 次數不變**，和活動、天氣共用上限。
  - **看得到的好處**：賣作物（`sellLocked`，`sellPriceTown` 另外算不含市集的單價）與澆水時記錄市集多賺的金幣、風車省下的秒數（`town_gains`，一鍵操作中用 `db.Deferred` 合併寫入），小鎮頁顯示本週群組與自己的收益、上週合計。
  - **每週自動捐款**：只在續約、基金不夠時才扣，依每人設定的上限比例分攤（`town.Split`，額度取本週剩餘與身上金幣的較小值）。鎖定順序和手動捐款相同：先鎖農場（farm_id 由小到大）再鎖建築；小鎮頁讀取時的結算只鎖建築列。
  - **建設點**：每累計捐 10,000 金得 1 點，1 點換價值 1,000 金的道具（化肥、蚯蚓、加速沙漏、雨衣稻草人、灑水器、魚飼料，依目前商店價換算數量）；兌換記成 `exchange`。
  - **小鎮繁榮榜**（跨群組）：依每週捐款總額排名，每週一結算上週（`town_prosperity_weeks`），前 3 名下一週有獎牌（小鎮圖插金／銀／銅旗），那週捐款的成員建設點加碼 20／10／5%；管理網站可以設定其他群組匿名顯示。
  - **背景結算**：`SettleTowns` 接在 `RunBackgroundSettlement` 的最後（繁榮榜、續約與自動捐款、停工與降級、目標重算），功能關閉時不結算。
  - **日報**：前一天建築蓋好、升級、停工、恢復、降級（`town_logs`），週日另外有本週繁榮榜前 3 名的名次；日報依群組與日期快取，所以一律用中文產生。
  - **面板**（`bot/pages_town.go`）：總覽「🧭 更多功能」的「🏘️ 群組小鎮」；小鎮頁（小鎮圖、各建築狀態、捐款排行、最近動態；捐款先輸入金額再確認）、「🏆 繁榮榜」、「🎁 建設點商店」。農場 Lv.2 以上才能捐（2026-11-29 使用者要求從 Lv.5 降為 Lv.2，正式環境沒存過設定，改預設值即可），每天手動捐款上限 100 萬（自動捐款不算）。
  - **圖片**（`farmimage/town.go`，素材 `farm/town/`：768×576 的地圖與 15 個物件，從使用者提供的 `p1.png`、`p2.png` 去背裁切）：空地、工地加募集進度條、每棟建築 3 種外觀（Lv.1～3／4～6／7～10）、停工轉灰加告示牌、獎牌三角旗由白旗染色；圖上不放文字，192 色，相同畫面共用快取。
  - **Migration 0050**（Python 專案）：新表 `town_buildings`、`town_donations`、`town_autopay`、`town_gains`、`farm_town_points`、`town_prosperity_weeks`、`town_logs`；交易類型 `town_donate`（加進 `ranking.NetGoldExcluded`，不算淨賺金幣）。降版刪除七張表、`town_donate` 改記 `admin_adjust`，捐出的金幣不退。`db.AlembicHead` 改為 0050。**Python 版不認得 `town_donate` 交易，也沒有建築加成；有玩家捐過小鎮後不能切回 Python 版 Bot**（和其他 Go 版新增的交易類型相同）。
  - **介紹網站**：首頁卡片、速查表一列、手冊「🏘️ 群組小鎮」（`/api/guide` 的 `town`：門檻、各級加成與最低建造費、費率、維護與建設點），中英文同步。
  - **管理網站「群組小鎮」分頁**（`services/town_admin.go`、`web/admin_town.go`）：各群組的建築一覽（等級與狀態、繁榮度、本週捐款與名次、上週名次、S；`GET /api/monitor/towns`），點選一列看詳情（建築、自動捐款設定、最近 100 筆捐款、最近 50 筆動態；`GET /api/monitor/towns/{group_id}`）。登入管理員後可以調整建築的等級、運轉時間（從現在起幾小時；0 = 立刻停工並開始算降級）、維護基金與升級募集進度（`PUT /api/admin/towns/{group_id}/buildings/{code}`），留空的欄位不改，送出前顯示調整前後並要求填原因，寫進管理操作紀錄（`adjust_town_building`）。改等級會清除鎖定的目標（進度保留）。
  - **捐獻紀錄頁**（Bot 的「📜 捐獻紀錄」）：群組所有人的捐款，新的在前、每頁 10 筆、可以只看自己的；footer 顯示自己累計捐了多少。
  - **建設點商店的道具清單可以設定**（featurecfg `town` 的 `redeem_items`）：只能放消耗型道具、最多 25 種、不能重複；舊的設定快照沒有這個欄位時用預設清單（化肥、蚯蚓、加速沙漏、雨衣稻草人、灑水器、魚飼料）。介紹網站的手冊跟著顯示目前的清單。設定的驗證錯誤一律用 `gameerr.Validationf`（管理網站顯示為 400，不會變成 500）。
  - 測試：`game/town`（費用、狀態轉換、降級、目標重算、分攤、建設點、道具清單設定）、`services/town_test.go`（捐款與限制、市集加成與收益、風車省時、維護與自動捐款、停工降級與日報、建設點與繁榮榜、不算淨賺金幣）、`services/town_admin_test.go`（捐獻紀錄分頁、管理網站一覽與詳情、管理員調整與參數檢查、道具清單設定）、`web/admin_town_test.go`（API 的登入與參數）、`bot/panel_town_test.go`（中文與英文介面，含捐獻紀錄）、`farmimage/town_test.go`（素材與合成）。
- **2026-11-29（使用者要求，Go 版新增，Migration 0051）**：**種子製造機、稀有作物培育器換成自動牧場機、自動菇房機**。
  - 起因：正式環境 30 天內只有 5 座農場用過種子製造機（23 次），稀有作物培育器沒有人做過；種子很便宜、實驗室的特殊種子又比較好，兩台機器幾乎用不到。最常手動重複的是餵動物、收動物產物（一週各約 1,000 次、29 座農場）。
  - **🐄 自動牧場機**（`auto_ranch`，Lv.3，材料同種子製造機：木材 10、石塊 10、銅礦 5、齒輪 3）：開啟面板時先收集產物已好的動物（倉庫放不下就停，產品留在動物身上），再依編號用金幣餵食待餵食的動物（金幣不夠就停）。
  - **🍄 自動菇房機**（`auto_cellar`，Lv.12，材料同稀有作物培育器：木材 20、藥草 15、水晶 5、古木核心 1）：開啟面板時收成長好的菇床（倉庫放不下就留著），再用素材背包的木屑把每個菇床補到上限（不夠時能補多少補多少）。
  - 兩台都由 `RunMachines` 執行（`services/automachines.go`），可在機器頁啟用／停用；執行順序是自動菇房機 → 自動收割機 → 自動牧場機 → 自動加工機（菇的種類看收成當下上方農田的作物，要在收割機清空農田前收；剛收集的雞蛋、牛奶可以直接給加工機用）。手動的「收集」與菇房的「收成」「投入木屑」改用共用的已鎖定函式（`RanchService.collect`、`harvestMushrooms`、`addSawdust`），交易紀錄與手動操作相同。
  - 移除：`MakeSeeds`、`StartIncubation`、`IncubatorRecipes`、「🌱 種子製造」頁（`bot/pages_seedmaker.go`）、農田頁的入口、機器頁的培育選單、介紹網站的培育配方表與種子製造說明。`exploration.RemovedMachines` 保留舊代碼與名稱，舊交易紀錄的名稱查詢與保留代碼照常；交易類型 `make_seed` 保留。素材用途說明：藥草改成「機器製作、種子實驗室」，水晶改成「高級機器製作、種子實驗室」。
  - **Migration 0051**（Python 專案）：持有舊機器的農場退還製作素材（每種素材一筆 `admin_adjust`，說明以「機器移除（Migration 0051）」開頭），刪除 `farm_tools` 的 `seed_maker`、`rare_incubator`。正式環境有 6 座農場持有種子製造機。降版把機器加回並扣回素材（已用掉的不會扣成負數）。`db.AlembicHead` 改為 0051。升級、降版、再升級在本機測試資料庫實際跑過。**Python 版 Bot 仍會顯示種子製造機，但玩家已經沒有這台機器。**
  - **不使用木屑的設定**（2026-11-29 使用者要求）：機器頁有自動菇房機時多一個按鈕「自動菇房機：改成不使用木屑／改成自動補木屑」，設定存在 `farm_tools.settings` 的 `no_sawdust`（`services.CellarSawdustOff`，預設會補木屑）；不使用時只收成，背包的木屑不動。服務 `SetCellarSawdust`。
  - 測試：新增 `TestRemovedMachinesCannotBeBuilt`、`TestAutoRanchCollectsThenFeeds`、`TestAutoRanchStopsWhenWarehouseFull`、`TestAutoCellarHarvestsThenFillsSawdust`（含不使用木屑）、面板 `TestMachinesPageBuildAutoRanch`、`TestMachinesPageCellarSawdustToggle`；移除種子製造機與培育器的測試。
- **2026-11-29（使用者反映，Go 版新增）**：**偷菜頁的清單合併顯示**（人一多很擠）。原本每一格可偷的田列兩行，19 格就是 38 行；每天對同一位玩家只能偷 1 格，逐格列出沒有意義。
  - 清單改成每位玩家一行：「🥷 **玩家**　小麥 ×8 格、胡蘿蔔 ×3 格｜每次最多偷 ×1」。
  - 「🥷 直接選擇要偷的作物」改成每位玩家的每種作物一個選項（`groupStealTargets`），選了偷這次能偷最多、剩最多的那一格；想挑格子就用第一個選單打開對方的農田。分頁也改以合併後的項目計算。
  - 測試：`TestStealFromPanelOnlySameGuild` 補上合併顯示的檢查。

- **2026-11-29（使用者反映）**：**介紹網站加工配方的原料顯示成英文代碼**（milk、egg、wool、herb）：`/api/guide` 的 `recipes` 原本只查作物與加工品的名稱，動物產品與素材查不到就顯示代碼；改成查不到時再查完整的物品名稱（`catalog.ItemNames`）。測試：`TestGuideFollowsGameSettingsWithoutPlayerData` 檢查每個原料都不是代碼。
- **2026-12-03（使用者要求，Go 版新增）**：不需要 Migration。
  - **種子庫的上一頁、下一頁放進種子選單**：種子超過 25 顆時，和雜交頁一樣每頁 23 顆，選單第一項「上一頁」、最後一項「下一頁」（新函式 `pageNavOptions`，`pagedOptions` 也改用它），不再佔第 4 列的翻頁按鈕。測試 `TestLabSeedPages`。
  - **研究槽擴充從 1 個增加到 5 個**：`seedlab.ExtraSlotPrices` 預設改成 100,000／200,000／300,000／400,000／500,000（`MaxExtraSlots` 與資料庫 CHECK 本來就是 5），研究 Lv.3 最多 8 個研究槽。正式環境已存過設定快照（原本只有 100,000 一項），2026-12-03 部署後已把 `feature_settings` 的 `seedlab.extra_slot_prices` 改成 5 個價格。測試 `TestExpansions`、`TestSeedLibraryAndLabSlotExpansion`。
  - **魚餌一次可以買到持有上限**（與 Python 版不同）：`fishing.BaitMaxBuy` 從 99 改成 `BaitMaxHold`（999），持有上限不變；釣具商店的數量按鈕多「買 100」。
- **2026-12-04（使用者要求，Go 版新增）**：**新鮮收成**、**回歸禮包＋回歸 7 日禮**，不需要 Migration。設計見 `上線動機五項_流程圖.md`（同一份文件的提醒私訊、參觀農場＋按讚、週末釣魚大賽見下一項）。
  - **新鮮收成**（`game/freshness`，featurecfg key `freshness`）：成熟後 60 分鐘內**手動**收成（單格、一鍵收成、收成並重種），20% 機率品質提升一級，和刺蝟分開擲骰；作物基本生長時間不到 30 分鐘不算；自動收割機（`harvestLocked` 的 `manual = false`）與偷菜不算。收成訊息「（🌿 新鮮收成，品質提升為優良）」、一鍵收成摘要「🌿 新鮮收成 N 格，其中 M 格品質提升一級」（`FreshNote`）、總覽與農田頁 footer「🌿 第 3、5 格新鮮期還剩 42 分」（`PlotInfo.FreshLeft`，在既有的農田查詢裡算，**SQL 次數不變**）。亂數 `GameService.FreshRng`；`svctest.Prepare` 設 `freshness.TestOff = true`，既有收成測試的品質不受影響。
  - **回歸禮包**（`game/comeback`、`services/comeback.go`，featurecfg key `comeback`）：打開面板（`WelcomeBack`）時離開 ≥ 7／14／30 天，依天數送三級禮包，金幣 = 固定值 + 農場等級 × 每級加成（Lv.10：4,000／8,000／13,000），另有化肥、蚯蚓、加速沙漏、藏寶圖碎片、灑水器＋雨衣稻草人效果 3／5／7 天，大禮包起有寵物零食效果，老朋友禮包另有幸運香包效果與名牌「🕊️ 歸來者」（`cosmetics.Badges` 新增 `dove`）。門檻：農場 Lv.5、建立滿 21 天、累計簽到 ≥ 10 天、45 天一次。同時清除乾枯作物並退回種子（特殊種子放回種子庫，滿了照舊消耗；雜交作物不退）。之後 14 天內每天打開面板領一格**回歸 7 日禮**（合計 6,000 金＋道具，第 7 格有琥珀瓜、月光花種子），中間斷掉不會重來。
    - 狀態存在 `farm_feedback.records` 的 `cb_*` key；`feedback.TouchSeen` 同一條 SQL 讀回 records，一般打開面板不多查詢。那一列在交易內保持鎖定，同時打開兩個面板也只領一次。
    - 獎勵記成 `checkin_reward`（不算淨賺金幣），說明寫「回歸禮包（離開 N 天）」「回歸 7 日禮第 N 格」；道具放不下時改發金幣（沿用 `grantReward`）。限時效果的啟用／延長抽成 `extendEffect`（`UseBoost` 共用）。
  - 管理網站「新功能設定」新增「新鮮收成」「回歸禮包」兩張卡片（回歸禮包的禮包與 7 日禮內容用 JSON 編輯）。中英文翻譯補在 `zh-TW.json`／`en.json`／`en.text.json`。介紹網站手冊見下一項的「補做」。
  - 測試：`game/freshness`、`game/comeback` 的單元測試與 `services/freshness_test.go`、`comeback_test.go` 的資料庫測試都已通過（2026-12-04）。還沒在 Discord 上實機測試。
- **2026-12-04（同日，使用者要求，Go 版新增）**：**提醒私訊**、**參觀農場＋按讚**、**週末釣魚大賽**，需要 **Migration 0052**（`migrations/versions/0052_reminders_visits_fishcup.py`，`db.AlembicHead` 改成 0052；**正式環境要先升級資料庫，Go 版才會通過啟動檢查**）。
  - **Migration 0052**：新增 `farm_reminders`、`farm_likes`、`farm_popularity`、`fishing_cup_entries`、`fishing_cups` 五張表；交易類型新增 `visit_like`（`rules.EvVisitLike`，加進 `ranking.NetGoldExcluded`）。降版刪除五張表，`visit_like` 改記成 `admin_adjust`。
  - **週末釣魚大賽**（`game/fishcup`、`services/fishcup.go`，featurecfg key `fishcup`）：每週六 00:00～週一 00:00（台灣時間）各伺服器自動舉辦，比「指定魚種」手動釣到的最重一條。指定魚每週由 SHA-256(週六日期) 從「普通或稀有、不需要特定魚餌、沒有時段限制、整個週末都在季節內」的魚挑（季節每 14 天輪替，換季剛好落在週日時兩季都要有）。
    - 釣到魚時（`applyAction` 的 landed）在同一筆交易用一條 `INSERT … ON CONFLICT DO UPDATE`（比原本重才換）更新成績並算出名次，結算畫面多一行「🏆 釣魚大賽：…第 N 名」；只算在伺服器裡釣的（`context_group_id`）。
    - 釣魚中心狀態行（平常只有預告、不查資料庫；比賽期間 2 條查詢）與新頁面「🏅 釣魚大賽」（完整排名，每頁 10 人）。
    - 週一背景結算 `SettleFishingCups`：每個伺服器一筆交易，先寫 `fishing_cups`（唯一鍵擋重複，可以中斷重跑），參加人數 ≥ 3 才發前三名 5,000／3,000／1,000（`competition_reward`），每人參加獎 100 金＋藏寶圖碎片 ×1，冠軍第一次得到名牌「🎣 釣魚冠軍」；一輪最多 200 個伺服器；成績保留 8 週。日報週五看到預告、週一看到前三名（面板顯示的是昨天的日報，所以實際寫在週四與週日的日報）。
  - **參觀農場＋按讚**（`game/visit`、`services/visit.go`，featurecfg key `visit`）：「更多功能 → 🏡 參觀農場」清單（人氣高的在前，每頁 23 人、搜尋名字、🎲 隨機參觀最近 7 天有上線的人），參觀頁是完整農田圖（擺設、主題、寵物）。👍／🌸／🤩 都算 1 個讚，農場 Lv.5、建立滿 3 天才能按，每天 5 次、同一座農場每天一次，按的人 +10 金（`visit_like`），被讚的人只加人氣。
    - 按讚只鎖自己的農場；重複由唯一鍵擋，對方人氣用 `farm_popularity` 原子性 +1。玩家可以關閉參觀。「你不在的時候」摘要顯示「🏡 有人來參觀你的農場：👍×2 🌸×1」（只有離開 ≥ 30 分鐘時多 1 條 SQL）。
    - 每週一（每個程序每週一次）頒發上週各伺服器人氣第 1 名（至少 3 人按讚）名牌「💖 人氣王」，刪除 35 天前的按讚明細。
  - **提醒私訊**（`game/reminder`、`services/reminder.go`、`bot/discordio/reminder.go`，featurecfg key `reminder`）：「更多功能 → 🔔 提醒設定」玩家自己開啟（預設關閉），勾選項目（作物成熟、快乾枯、探險隊回來、研究完成、菇床長好、蜂蜜滿了、NPC 新訂單、世界 Boss 開始、釣魚大賽開始）與安靜時段（預設 00:00～08:00）。
    - Bot 每分鐘一輪（`reminderLoop`，不論背景結算由誰執行都在 Bot 跑）：只取 `next_check_at` 已到的農場（部分索引），每批 500 座用 4 條 SQL 查狀態、1 條 SQL 整批寫回；`FOR UPDATE SKIP LOCKED`＋先標記再送，新舊 Bot 同時執行也不會重複發。
    - 判斷規則（純函式 `reminder.Decide`）：同一件事只提醒一次、10 分鐘內有上線不提醒、兩則至少間隔 60 分鐘（快乾枯除外）、每天最多 8 則、安靜時段結束後依農場編號分散 30 分鐘內送出、最久 30 分鐘檢查一次。
    - 送信每秒最多 10 則；私訊頻道 ID 記下來重複使用；對方關閉私訊（50007）自動關閉並在設定頁說明；其他錯誤退回標記，依失敗次數延後重試，連續 10 次自動關閉。私訊裡有「回到農場」連結（`ui.ChannelOf` 取得開啟時的頻道）與「🔕 暫停 24 小時」按鈕（私訊沒有面板，由 `onInteraction` 直接處理）。
  - 管理網站「新功能設定」新增「週末釣魚大賽」「參觀農場＋按讚」「提醒私訊」三張卡片；背景結算日誌多一行「已結算每週活動」。名牌新增 `fish_champion`、`popular`。中英文翻譯補在 `zh-TW.json`／`en.json`／`en.text.json`。
  - **補做（同日，使用者要求）**：
    - 提醒項目新增「🍄 菇床長好」「🍯 蜂蜜滿了」（預設不勾）：同一批多 1 條 SQL 讀 `farm_tools` 的菇房與蜂箱 JSON（`toolTimes`）；蜂箱新增 `beehive.State.FullAt()`。
    - 成就新增 3 個（社交與娛樂）：參觀人氣 10「小有名氣」（300 金）、100「人氣農場」（稱號＋道具）、500「網紅農場」（3,000 金＋稱號），指標 `popularity` 讀 `farm_popularity.total`（併進既有查詢，不多一條 SQL）。
    - 監控網站：新 API `GET /api/monitor/reminders`（唯讀，一條聚合 SQL），「新功能設定 → 提醒私訊」卡片上方顯示開啟中、暫停、等待重試、今天送出、最近 7 天收到、待處理、自動關閉人數。
    - 參觀圖片快取（`farmimage.FarmPNGForVisit`）：依每格的作物、畫面階段、品質、突變、蜂箱＋寵物、擺設、主題、造型當快取鍵，最多 512 張，畫面沒變就不重畫。
    - 釣魚大賽前三名在記憶體快取 30 秒（每個伺服器每週一筆）；有人擠進前三名時清掉，下一次重新查。
    - 偷菜的農田頁、送禮互助頁選好玩家後多一個「🏡 參觀」按鈕（`VisitFarmOf` 找出對方的農場，權限仍由參觀頁檢查）。
    - 介紹網站：首頁功能卡片 5 張、常見操作速查 4 列、手冊新增「✨ 新鮮收成」「🕊️ 回歸禮包與回歸 7 日禮」「🏡 參觀農場、按讚與人氣」「🏅 週末釣魚大賽」「🔔 提醒私訊」五個欄位；數值由新的手冊部分 `engage`（`/api/guide/engage`）讀管理網站設定；英文翻譯補在 `i18n/site/en.json`。
  - **還沒做**：壓力測試；還沒在 Discord 實機測試。
  - 測試（2026-12-04）：在本機測試資料庫跑完整 `go test ./...`（84 個套件 ok）、`go vet`、`gofmt` 都通過；Migration 升級到 0052 → 降版 0051 → 再升級都成功。資料庫測試抓到一個真問題並修好：日報的週末釣魚大賽預告原本寫在週五的日報（玩家週六才看到），改成週四的日報（週五看到）。
  - 正式環境（2026-12-04）：先備份資料庫 `/opt/backup/pre_0052_20261204.dump`、舊映像標成 `farmgm-go:pre-0052`、舊程式資料夾備份 `/opt/fmgonew.bak-20261204`，再升級到 0052、重建並重啟；Bot 登入 45 個伺服器、同步 18 個指令，`/api/guide/engage`、`/api/monitor/reminders` 正常。
- **2026-12-04（同日，使用者要求）面板圖片加快**：追查「互動 API 偏慢」：每次都是請求送出後在等 Discord 回應（連線沿用、送出不到 0.4 秒），主要是上傳 200 KB 左右的圖片要 1.5～2 秒。
  - **固定場景圖改用網址**（選用，`PANEL_IMAGE_BASE_URL`，例如 `https://dc.kurumicute.com`）：山洞各區域、探險結果、商店、賭場、世界 Boss、寶藏地點這些每個玩家都一樣的圖，Embed 改放介紹網站的「`/img/scene/名稱.png?v=版本`」，訊息只剩文字；版本是圖片 SHA-256 的前 8 位元組，美術更新後網址跟著變。下一頁沒有圖時網址留成縮圖（和附件的做法一樣）。
    - 介紹網站 `GET /img/scene/{名稱}.png`：只接受 manifest 的場景名稱（小寫英數與底線），版本和網站自己的圖不同時回 404（避免 Discord 把舊圖快取在新網址上），`Cache-Control: public, max-age=31536000, immutable`。只有公開的遊戲美術，不含玩家資料。介紹網站因此也打包了 `farmimage` 的素材（映像本來就有），全部場景解碼後約多用 22 MB 記憶體。
    - Bot（`bot/scenelinks.go`）啟動時與每 5 分鐘向網站要商店圖，內容和自己產生的一樣才使用網址；網站停了、版本不同、被擋下時自動改回上傳，每分鐘重試，恢復後切回網址（日誌「面板固定場景圖改用網址」／「…無法使用，暫時改回上傳」）。沒設定時完全照舊。
  - **建築畫面與小鎮圖減色**：建築畫面（動物、製作、建築頁，含閒置時的底圖）64 → 48 色（`farmimage.YardColors`，640×640 約 160 KB → 100～107 KB，畫面看不出差別）；小鎮圖 192 → 48 色（約 220 KB → 113 KB，只有角落光暈多一點色階）。農田與菇房圖減色沒有效果，不變。
  - 測試：`farmimage` 的 `TestSceneOfAndSceneFile`、`site` 的 `TestSceneImage`、`config` 的 `TestPanelImageBaseURL`、`bot` 的 `TestSceneLinksCheckAndFallback`、`TestPanelSceneImageUsesURL`（需要測試資料庫）。
- **2026-12-05（使用者要求，Go 版新增）**：不需要 Migration。
  - **加工品售價表的說明改成「本期市場消息」**：原本只寫「每 3 天抽一次，範圍 -50%～+100%」太直白。新檔 `game/craftprice/news.go`：每一期依期數雜湊抽一則消息（`NewsOf`，共 15 則：市場風平浪靜、小鎮婚禮季、養生風潮、商店週年慶特價、颱風、小麥豐收、水果盛產、麵包店爆紅、夜間嘉年華、露營熱潮、寵物博覽會、乳牛豐產、寒流、美食節目介紹菇料理、觀光旺季；不用真實節日，避免和實際日期對不上）。
  - 消息提到的加工品這一期真的偏漲或偏跌：`Price` 對偏漲的只在「總成本～上限」、偏跌的只在「下限～總成本」之間抽，其他加工品照舊在整個範圍抽；範圍本身不變，同一期所有程序算出的價格仍一樣。消息的順序會影響每期抽到哪一則，新增時加在 `NewsList` 最後。
  - 售價表最下面顯示「📰 本期市場消息：標題」與內文，下一行「🎲 行情每 3 天變一次（括號內是可能的範圍），下一波行情：時間」。英文翻譯一併補上。測試 `TestNewsBiasesPrices`。
  - **提醒私訊新增「🧑‍🌾 NPC 新訂單」**（使用者反映 NPC 換新單不會提醒；預設不勾）：訂單是打開訂單頁時才補，所以提醒的時間是「打開會補到新訂單」的時間 `npcorder.State.NewOrdersAt()`：補單時間到了而且有空位；補單時間到時訂單還是滿的，就等最早的一張過期。`services/reminder.go` 的 `toolTimes` 同一條 SQL 多讀 `npc_orders`，不多查資料庫；同一批新訂單只提醒一次（事件鍵是那個時間）。介紹網站的提醒項目清單多一項。測試 `TestNewOrdersAt`、`TestNpcOrdersReminder`、`TestReminderNpcOrders`（資料庫）。
- **2026-12-06（使用者要求，Go 版新增）**：不需要 Migration。
  - **提醒私訊新增「🐉 世界 Boss 開始」**（預設不勾）：看得到的世界 Boss（全服活動，以及農場主人是成員的群組的活動；還沒結束、沒暫停、還沒打倒）開始時私訊提醒。`services/reminder.go` 的 `ClaimDueReminders` 每批多一條 SQL 讀這些活動的開始時間（排程會在上一場結束後先建好下一場，所以還沒開始的也讀得到，下次檢查會排在開始時間）。規則同研究完成：事件鍵是最晚開始的那一場，同一場只提醒一次，又有新的一場開始時再提醒。介紹網站的提醒項目清單多一項，英文翻譯一併補上。測試 `TestWorldBossReminder`、`TestReminderWorldBoss`（資料庫）。
- **2026-12-06（同日，使用者要求，Go 版新增）**：剷除作物、第二塊農田的蜂箱、群組合作訂單；合作訂單需要 **Migration 0053**（`migrations/versions/0053_group_orders.py`，`db.AlembicHead` 改成 0053；**正式環境要先升級資料庫，Go 版才會通過啟動檢查**）。
  - **剷除作物**（使用者反映按「收成並重種」不小心重種了西瓜）：`GameService.UprootPlots` 把勾選的土地上的作物直接剷掉、恢復為空地，任何狀態都能剷，**一律不退種子**（使用者選的），特殊種子同清除時標記為已用完；交易沿用 `clear` 類型，剷完不觸發自動播種機。面板新頁面 `uproot`（`bot/pages_uproot.go`）：農田頁沒有乾枯作物時「🥀 清除乾枯」換成「🪓 剷除作物」入口（第 1 列已滿），在頁面裡複選土地（超過 25 格分頁）、按紅色「確定剷除」才執行。測試 `TestUprootPanel`。
  - **第二塊農田的蜂箱**：每塊農田（4×4）最多 1 個蜂箱，各自有等級、各自產蜜（使用者選的）；授粉與叮小偷取周圍蜂箱中效果較高的那一個（不疊加），範圍合起來變大。`game/beehive` 新增 `Hives`（`ParseAll`、`Encode`、`MutationBPAt`、`StingBPAt`、`Covered`、`FullAt`）：第一個蜂箱沿用 settings 頂層的欄位，其他的放在 `more` 陣列，舊資料不用轉換。選一格空地時，那一塊農田已經有蜂箱就是搬過去（搬家費），沒有就放新的（放置費）；`UpgradeBeehiveAt`、`RemoveBeehiveAt` 指定蜂箱所在的格子（舊的 `UpgradeBeehive`、`RemoveBeehive` 是第一個）；收蜂蜜一次收全部。`FarmStatus.Hives` 是每個蜂箱，`Beehive` 的蜂蜜與存量改成合計；提醒私訊的「蜂蜜滿了」看最早存滿的那個。蜂箱頁每個蜂箱一個區塊與一列按鈕，放置選單超過 25 格時分頁（原本會截掉後面的空地）。測試 `TestHives`、`TestSecondBeehive`。
  - **群組合作訂單**（使用者要求 NPC 訂單多一個能多人完成的訂單；`game/grouporder`、`services/grouporder.go`、`bot/pages_grouporder.go`）：每個群組同時一張，客人要 3 種當季作物、總量依群組人數（每人 1,200 金幣的量，3～10 人計），24 小時內大家一起交；每交一個馬上拿基準售價的 120%（記成 `sell`，同 NPC 訂單）；交齊後有交貨的人各自領完成獎勵＝自己交的價值 ×50%，交滿 300 金幣的價值再加 300（記成 `quest_reward`，不算淨賺金幣），7 天內有效；結束 2 小時後有人打開頁面時才產生下一張。只交自己的東西，小號沒辦法拿來轉金幣。入口在「NPC 訂單」與「互助」頁（只能在伺服器頻道的面板使用）。數值目前是程式常數，還沒有管理網站設定。
  - **Migration 0053**：新增 `group_orders`（部分唯一索引 `uq_group_orders_open`：每個群組同時一張進行中的）、`group_order_contribs`（每張訂單每人一列：數量、價值、已拿的金幣、完成獎勵與領取時間）；交易類型不變。降版刪除兩張表（還沒領的完成獎勵就領不到了）。測試 `TestGenerate`、`TestPayBonusDone`、`TestGroupOrder`、`TestGroupOrderPanel`（資料庫）。
  - 測試（2026-12-06）：本機測試資料庫跑完整 `go test -short -p 1 ./...`、`go vet`、`gofmt` 都通過；Migration 升級到 0053 → 降版 0052 → 再升級都成功（`farmgm_play` 也升級了）。
- **2026-12-08（使用者反映常交互失敗、面板被重置）**：不需要 Migration。
  - 原因：正式環境的失敗都是 10062（等 Discord 回應 defer 超過 3 秒）。另外重繪在送出前就讓舊按鈕失效，送出失敗或新畫面到達前再按一次，會被當成面板失效而重開回總覽。
  - 修正：`ui.Registry` 記住每個面板重繪前的 custom_id（最多 200 個），按到時呼叫 `View.OnStale`，留在目前頁面更新、不執行舊按鈕；互動逾時時 `Panel.show` 改用上一次成功的互動編輯面板；10062 之後不再重試首次回應。
  - 測試：`TestStaleButtonKeepsCurrentPage`、`TestExpiredInteractionUpdatesPanelThroughPreviousOne`。
- **2026-12-08（同日，使用者要求，Go 版新增）自動加工機的自動領取與自動加工分開設定**：不需要 Migration。`farm_tools.settings` 新增 `no_collect`（`SetProcessorCollect`），與 `recipe` 互不覆蓋；機器頁顯示目前沒開單的原因（沒建設施、原料不足、設施忙碌）。測試 `TestAutoProcessorCollectsAndStartsOrders`、`TestMachinesPageProcessorSettings`。
- **2026-12-08（同日，使用者要求，Go 版新增）送禮可以選數量**：不需要 Migration。送禮互助頁選作物後出現數量按鈕與「自訂數量」，原本固定送上限數量；上限與每日次數不變。測試 `TestAidPage`。
- **2026-12-08（同日，使用者要求，Go 版新增）世界 Boss 捐獻可以一次選多項**：不需要 Migration。漁獲以外的類別也能複選：只勾一項照舊選數量；勾多項時預設每項能捐的全部捐，可改每項數量，確認後一次捐出（每項各一筆捐獻）。同一種作物的不同品質共用本場上限，由 `bossBatch` 依序分配。測試 `TestPanelBossDonateMultipleItems`、`TestBossBatchSharesItemLimit`。
- **2026-12-09（使用者要求，Go 版新增）種子實驗室雜交作物 12 → 22 種**：需要 **Migration 0054**（`migrations/versions/0054_more_hybrid_crops.py`，`db.AlembicHead` 改成 0054；**正式環境要先升級資料庫，Go 版才會通過啟動檢查**）。設計、配方與數值見 [`種子實驗室流程圖.md`](種子實驗室流程圖.md) §A-2（配方只寫在文件，遊戲與介紹網站不公開）。
  - 10 種新作物不只是售價不同：速生（20 分鐘）、長眠（48 小時）、寶石莓（一次 2 顆、每次最多被偷 1 顆）、菌絲麥（地下菇房稀有菇 +3%／格，最多 +15%）、菇木瓜／琥珀松果／百草莓／齒輪瓜（收成掉木屑、樹脂、藥草、齒輪）、糖蜜甜菜（果醬工坊新配方「黑糖蜜」，適合自動加工機）、二代雜交（燈籠瓜 × 玉米、彩虹蘿蔔 × 月光花）。
  - 程式：`seedlab.Hybrids`／`HybridCrops`／`HybridPricePct`／`HarvestDrops`／`Traits`、`mushroom.SporeBonus`、`balance` 的 `molasses` 配方與 `StealMaxPerCrop`、`services.labHarvest` 掉素材（和水晶作物共用 `labMaterialDrop`）。管理網站之前存的種子實驗室設定快照沒有新作物時改用預設值（原本會讓整份設定失效、退回全部預設值）。
  - 圖片：同日完成，使用者提供的整張圖（`魔幻作物像素圖鑑.png`）切成 40 張 76×76 放進 `farm/crops/<代碼>/` 並登記 `manifest.json`；需求與提示詞見 [`種子實驗室_作物素材需求.md`](種子實驗室_作物素材需求.md)。
  - 測試：`TestHybridTable`、`TestRollDrop`、`TestOldSnapshotWithoutNewHybrids`、`TestSporeBonus`、`TestSeedLabSpecialHybrids`（資料庫）。
- **2026-12-09（使用者要求）育苗調整**：
  - **七彩星花育苗每次固定 1 顆**（`seedlab.CloneFixed`，`RollCloneCopies` 多一個作物參數），排程 N 次就是 N 顆；藥草沒有效果，所以育苗頁的「加藥草」按鈕停用、服務端拒絕加藥草。種子詳情、育苗頁、作物特色（`Traits`）都寫「固定 1 顆」。
  - **排程上限 10 → 30 次**（`CloneMaxBatches` 預設 30，管理網站可調 1–50）。次數選單超過 25 項時選單內翻頁（`labState.cloneBatchPage`、`pagedOptions`）。**正式環境存過設定快照（`clone_max_batches` = 10），部署後要到管理網站「種子實驗室」改成 30 才會生效。**
  - **育苗時間改依作物生長時間**（原本每次固定 60 分鐘）：每次 = 作物本身的生長時間（`crop_types.grow_seconds`，不含基因與加速）× `clone_grow_pct`（預設 20%），無條件進位，限制在 `clone_min_minutes`（10）～`clone_max_minutes`（180，使用者要求最長 3 小時）分鐘（`seedlab.CloneMinutes`、`CloneDuration(growSeconds, batches)`；`LabSeedView.CloneMinutes`）。設定 `clone_minutes` 移除；舊快照沒有新的三個 key 時用預設值，所以正式環境不用另外改設定。以正式環境的生長時間：小麥 10 分（最短）、玉米 36 分、草莓 96 分、葡萄與南瓜以上（生長 15 小時以上）都是 3 小時（最長）。正式環境的 `seedlab` 設定已用 SQL 寫入 `clone_max_batches` 30、`clone_grow_pct` 20、`clone_min_minutes` 10、`clone_max_minutes` 180 並移除舊的 `clone_minutes`，再以 Redis `PUBLISH farmgm:cache "features …"` 通知各程序（2026-12-09）。介紹網站改成「作物生長時間的 X%（最短、最長）」（`/api/guide` 的 `clone_grow_pct`、`clone_min_minutes`、`clone_max_minutes`）。
  - 測試：`TestCloneFee`（七彩星花固定 1 顆、育苗時間）、`TestSeedLabClone`（上限 30）、`TestLabClonePanel`（選單翻頁、七彩星花育苗與時間）；`TestHourglassOnLabAndCellar`、`TestHourglassAndLabExpansionPanel` 依新的育苗時間（測試作物最短 10 分鐘）調整。
- **2026-12-10 種子實驗室：突變研究按兩次確認；詞條沒長出來時說明**（使用者轉述玩家反映「種有詞條的種子，拿回來變成普通的」，並要求突變加確認鍵）：
  - 查證：收成取回的種子用的是種子本身的突變（測試重現：珍稀變種這次沒長出來，取回的種子仍是珍稀變種）；正式環境的突變研究紀錄也沒有「有詞條 → 沒有突變」的情況（成功只會換成另一種，失敗保持原樣）。玩家看到的是 11/26 削弱的效果：珍稀變種、夜光每次種下 60% 出現，沒出現時這次的作物是普通的。
  - 種下時這次沒長出來，訊息多一行「🎲 這次珍稀變種沒有長出來（每次種下有 60% 機率出現）；種子本身的詞條還在，收成取回的種子照樣帶著。」（`plantLabSeed`；測試 `TestLabSeedVariantAndGlowExpressByChance`）。
  - 「突變研究」「突變研究＋古代核心」按第一次只顯示成功率、消耗、時間與「目前的突變會被換掉」的提醒，按鈕變成紅色的「確認突變研究／確認突變＋古代核心」，再按一次才開始（`labMutateNotice`；測試 `TestLabMutateConfirm`）。
- **2026-12-10（使用者要求）品評會停辦**：移除 `game/fair`、`services/fair.go`、`bot/pages_fair.go` 與「🧭 更多功能」的入口，以及只有品評會用到的翻譯字串。**不需要 Migration**：`fair_entries`、`fair_votes` 兩張表與 `fair_entry`、`fair_reward` 交易類型都保留（舊交易紀錄、監控網站仍會用到），`models/fair.go`、`dbtest.GameTables` 也保留。停辦時還沒結算的報名（正式環境 2026-12-07 那週有 6 件）由背景結算的 `RefundActiveFairs`（`services/fair_refund.go`，取代 `SettleDueFairs`）退回報名費與作品，記成 `fair_reward`「品評會停辦：退回報名費 … 與作品 …」，狀態改成 `refunded`。測試：`TestRefundActiveFairs`（取代 `TestFair`；`game/fair` 的規則測試一併移除）。
- **2026-12-10（使用者要求，Go 版新增）農場賽跑**：需要 **Migration 0055**（`migrations/versions/0055_farm_race.py`，`db.AlembicHead` 改成 0055；**正式環境要先升級資料庫，Go 版才會通過啟動檢查**）。設計見 [`金幣回收第三波_新玩法四項_流程圖.md`](金幣回收第三波_新玩法四項_流程圖.md) 第 2 節（同一份文件的學院、商隊、傳承**還沒實作**）。
  - 玩法：Lv.3 以上養 1 隻選手（小馬／賽豬／賽鴨，能力從 0 開始練）、訓練（越練越貴、每天第 4 次起 ×2）、餵作物補狀態、買裝備、報名（3,000）；每 3 天一期，報名截止分組（每組 5～8 隻）後開放下注「押進前三名」，比賽日 21:00 起各組間隔 5 分鐘在**官方群組的一個頻道**文字直播（約 3 分半，事件 54 個＋衝線與公布 3 種旁白），公布後才派彩。全部數值在管理網站「新功能設定 → 農場賽跑」調整。
  - 公平與保證：勝率 = 實力比例與平均分配的混合，每隻至少 min(10%, 平均勝率的一半)；名次在下注截止後用 `crypto/rand` 種子照勝率抽（種子存 `race_heats.seed`）。派彩：抽成 10%（一半銷毀、一半進保底基金），押中第 1／2／3 名至少拿回 130%／115%／105%，其餘照本金 × 3／2／1 分；下注當下檢查最壞情況（被押最多的三隻剛好跑進前三）獎池＋這一組的基金額度付得出來，付不出來就拒絕並告訴玩家最多還能押多少。
  - 不洩漏結果：面板、監控 API 都不讀劇本；名次在公布時才寫入。面板不提供直播（人多會卡），直播期間只顯示「正在官方群組直播中、約幾點公布」。直播頻道 ID、官方群組邀請連結**先留空**（留空 = 不直播，比賽照常結算）。
  - 程式：`game/race`（設定、勝率、派彩、劇本、事件、畫面）、`services/race.go`（玩家操作）、`race_settle.go`（背景：建立、分組／取消退費、劇本、公布，接在 `RunBackgroundSettlement`）、`race_broadcast.go`＋`discordio/race_broadcast.go`（頻道直播，FOR UPDATE SKIP LOCKED＋pending 標記避免重複發文）、`bot/pages_race.go`（更多功能 → 🏇 農場賽跑）、`monitor_race.go`（`GET /api/monitor/race`）。交易類型新增 8 種 `race_*`，都不算淨賺金幣。冠軍名牌「🏇 賽跑冠軍」是永久的（同釣魚冠軍；設計文件寫 7 天，名牌系統沒有期限）。
  - 同日補上（使用者要求）：
    - **開跑前 5 分鐘提醒私訊**：提醒項目新增 `race`（🏇 農場賽跑開跑，**預設不勾選**，要在提醒設定自己勾；報名或下注後面板會提示），只提醒有報名或下注、還沒公布的組別；有設定直播頻道時說「在官方群組直播」，也有邀請連結時附上連結；和快乾枯一樣不受「兩則私訊至少間隔 1 小時」限制。提醒最久 30 分鐘檢查一次，所以下注時把這座農場的下一次檢查提前到開跑前 5 分鐘（`RaceBet` 內更新 `farm_reminders.next_check_at`）。
    - **日報**：`raceNews`（接在週末釣魚大賽之後）：隔天報名截止的提醒、隔天比賽日的預告、當天各組冠軍、當天報名不足取消。賽跑不分伺服器，每個群組的日報都看得到。
    - **世界 Boss 期間的事件**：產生劇本時，開跑時間有**全服**世界 Boss 正在進行（`status='active'`、還沒打倒、在開始與結束之間），事件 #48 才可能出現。
    - **介紹網站**：功能卡片、快速上手一列、手冊「🏇 農場賽跑」（`id="race"`，數值由 `/api/guide/engage` 的 `race` 帶入，不輸出直播頻道與邀請連結）、提醒項目清單；英文翻譯已補。
  - **頒獎圖**（同日，使用者提供素材）：公布成績時附上一張 JPEG（`farmimage/race.go` 的 `RacePodium`，約 1672×941）：底圖 `farm/race/podium.jpg`（使用者的 3.png）、前三名的慶祝姿勢 `farm/race/<種類>_cheer.png`（從使用者的 1.png 下排去背裁切）、農場主名稱寫在每一階上方的木牌（太長時縮字級→拆兩行→截斷加「…」；字型沒有的字如 emoji 略過）。名字是畫在圖上，不會 @ 到任何人。圖畫不出來時照樣公布文字。
    - 字型：`farm/fonts/NotoSansTC-Bold.otf`（Noto Sans CJK TC Bold，從 notofonts/noto-cjk 官方 GitHub 下載，SIL Open Font License 1.1，全文 `farm/fonts/OFL.txt`），以 go:embed 打包，Bot 執行檔多約 7 MB；不用改 Dockerfile。新增依賴 `golang.org/x/image v0.26.0`（配合目前的 Go 1.23 與 x/sync、x/text 版本，其他依賴沒有變）。
    - 出閘圖不做（使用者決定：參賽不只 3 隻，比賽中用文字進度條）；使用者的 2.png（跑道）沒有使用。
  - **管理網站「🏇 農場賽跑」專屬分頁**（同日，使用者要求「像世界 Boss 那樣什麼時候比都可以自己決定，還有數值」；不需要 Migration）：
    - 分頁內容：目前這一期的狀態（各組獎池、直播、派彩）、保底基金（可以直接設定，不超過上限）、賽程表（最近 30 期）、「排一期／修改」表單、數值設定卡片。賽跑的設定卡片從「新功能設定」移到這個分頁（`FEATURE_ELSEWHERE`；`featureCardEl` 改成整頁搜尋）。`intFieldsCard` 的欄位清單可以放字串當分類標題。
    - 排程：設定新增 `auto_schedule`（預設 1，和原本相同）；關閉時背景結算不會自動開新的一期，只有管理員排的期別。自動排程在還有沒結束的期別（含排好、還沒開放報名的）時不開新的一期；接在管理員排的期別之後時從下一個台灣 00:00 開始（`NextStart`）。
    - 排一期（`POST /api/admin/race/meets`）：開放報名（null = 現在，也可以排以後的時間，到時間才出現在面板；面板沒有進行中的一期時顯示「下一期何時開放報名」）、報名截止、停止下注、開跑、各組間隔、每回合秒數、距離（隨機或指定；指定的距離在分組時沿用）。檢查：報名截止到停止下注至少 10 分鐘、最多排到 60 天後、各組間隔夠播完一組、和其他沒結束的期別不重疊（同一時間只有一期）。結束時間 = 開跑後 3 小時（`ManualTimes.End`）。
    - 修改（`PUT …/{id}`）：還沒開放報名時全部可改；報名中不能改開放時間；已分組、還沒停止下注時只能改停止下注、開跑與直播節奏（各組開跑與公布時間跟著改）。停止下注後（劇本已產生）不能改。
    - 取消（`POST …/{id}/cancel`，原因必填）：停止下注前都可以；退回報名費與下注（記成 `race_entry_refund`）、還原分組時用掉的裝備場數、從保底基金收回報名費放進去的部分並扣回銷毀統計、刪除分組（下注紀錄跟著刪除）。日報依 `admin_actions` 分辨「報名不足」與「管理員取消」。
    - 保底基金（`PUT /api/admin/race/fund`）。以上都寫入管理操作紀錄（`create_race_meet`、`update_race_meet`、`cancel_race_meet`、`set_race_fund`）。`GET /api/monitor/race/meets` 唯讀；`/api/monitor/race` 多回傳 `enabled`、`auto_schedule`，只看已經開始的期別。
    - 原本寫死的數值改成設定（預設值與原本相同，舊快照照預設值）：潛力最低／最高／上限（`potential_min`、`potential_max`、`potential_limit`，`RollPotential` 改成 Config 方法）、每次訓練加幾點（`train_gain_min`／`max`）、狀態 0／100 時的實力 %（`condition_low_pct`／`high_pct`）、三種選手的特色加成（`pony_sunny_pct`、`pig_long_pct`、`duck_rainy_pct`；面板的特色文字跟著數值，`KindTrait`）、前三名訓練券（`ticket_1`～`3`）、新選手初始狀態（`new_condition`）。介紹網站的特色說明仍是預設數值。
    - 測試：`TestConfigTunables`、`TestManualTimes`（game/race）、`TestRaceAdminSchedule`（關閉自動排程、排期、改時間、下注中延後開跑、取消退費與裝備還原、重新開啟自動排程、基金、期別一覽）、`TestRaceAdminAPI`（web）。另在本機瀏覽器實際操作過排期、修改、取消、儲存設定；修正「新功能設定」在先開過賽跑分頁後一直停在載入中的問題。
  - **改名「動物競賽」＋自動排程可以編輯**（同日，使用者要求「讓自動排程也可以編輯」「把農場賽跑改成動物競賽」；不需要 Migration）：
    - 改名：玩家看得到的「農場賽跑」全部改成「動物競賽」（Bot 面板、日報、提醒、介紹網站、管理網站；英文 Farm Race → Animal Race），名牌「賽跑冠軍」→「競賽冠軍」、交易類型名稱「賽跑○○」→「競賽○○」、「賽跑場」→「競賽場」。程式內的識別名稱（`race`、`race_meets` 等）與 Migration 不變；本文件前面的紀錄保留原名。
    - 預先排期：新設定 `plan_ahead`（預先排好幾期，含目前這一期，1～10，預設 3）。`ensureRaceMeet` 讓還沒結束的期別（entry／betting／racing）保持這個數量，新的一期接在最晚結束的那一期之後（`NextAuto`：算出來的一期已經來不及報名時改排再下一期；取消的期別也算，所以取消預先排好的一期等於跳過那個時段）。排好的期別到 `starts_at` 才出現在面板，之前顯示「下一期何時開放報名」。
    - 「自訂」與「自動」：有 `create_race_meet` 或 `update_race_meet` 管理紀錄的期別算自訂（`RaceMeetAdmin.Manual`，賽程表多一欄「來源」）。
    - 重排（`POST /api/admin/race/meets/replan`，`ReplanRaceMeets`）：還沒開放報名的自動期別依目前的規則、依期數順序重排時間，接在其他期別之後；和不重排的期別重疊時整批不改並提示。管理紀錄 `replan_race_meets`。
    - 管理網站：「賽程」區新增「📅 自動排程」表單（開關、預先排幾期、一期幾天、報名截止、開跑時間、停止下注、各組間隔、每回合秒數），即時預覽規則與接下來幾期的日期（算法和 Go 相同），儲存時可以勾選同時重排；這幾項從數值設定卡片移出。`intFieldsCard` 儲存時以最新設定為底再蓋上卡片上的欄位，兩個表單不會互相蓋掉。管理操作紀錄補上動物競賽各操作的名稱。
    - 測試：`TestRaceFullCycle`（預先排好下一期）、`TestRaceAdminSchedule`（預先排 3 期、改過時間的變自訂、一期 2 天重排、重排兩次結果相同）、`TestRaceAdminAPI`（重排 API）。本機瀏覽器實際操作過排程表單儲存、數值卡片儲存不會蓋掉排程規則。
  - **訓練費少 50%**（同日，使用者要求）：`train_base` 預設 500 → 250。訓練費 = 基本費 × 成長倍率^能力合計（超過每天原價次數再 ×2），所以每一次都剛好減半。正式環境已經存過設定快照（`train_base` 500），改預設值不會生效，要在管理網站「動物競賽 → 數值設定」把「訓練基本費」改成 250。
  - **名次獎金**（同日，使用者要求「前 3 名依參賽人數拿獎金：5 隻 30,000／20,000／10,000，10 隻 100,000／60,000／30,000，照比例分」）：每一組公布時，前三名的選手主人依同組隻數拿金幣，`Config.Prize`：5 隻與 10 隻時的金額之間（及以外）線性計算、無條件捨去（6 隻 44,000／28,000／14,000，8 隻 72,000／44,000／22,000，11 隻 114,000／68,000／34,000）。新設定 `prize5_1～3`、`prize10_1～3`（管理網站「🏆 名次獎金」）。記成 `competition_reward`（競賽獎勵，不算淨賺金幣；不需要 Migration）。和押注派彩的農場一起依 ID 由小到大鎖定；農場已刪除就不發。金額存進 `race_heats.results.prizes`，面板公布後在名次旁顯示「💰 獎金」。介紹網站說明一起改。測試：`TestPrize`、`TestRaceFullCycle`（6 隻一組的獎金與交易紀錄）。
  - **套用時補上**：移植包漏了 `services/progress_admin.go`，`FeatureKeys` 沒有 `race`，管理網站「新功能設定」載入失敗（`Cannot read properties of undefined (reading 'current')`）；已把 `racing.ConfigKey` 加到最後，`progress_admin_test.go` 的順序檢查同步加上 `race`。正式環境的直播頻道（`broadcast_channel_id` = 1580535118504665088，「🏇動物競賽」）2026-12-10 以 SQL 寫入 `feature_settings`。
  - 測試：`game/race` 的 `TestWinProbsFloor`、`TestTop3ProbsMatchesDraw`、`TestSettleRandomGuarantee`（3,000 次隨機下注：押中一定賺、從基金拿的不超過額度、金幣守恆）、`TestScript`；`farmimage` 的 `TestRacePodium`（長名字、emoji、不到 3 名；`FARMGM_STYLE_PREVIEW=資料夾` 時輸出預覽圖）；資料庫的 `TestRaceFullCycle`（含提醒提前、開跑前 6 分鐘不送／5 分鐘送、日報三種段落）、`TestRaceCanceledRefund`（含取消的日報）；介紹網站 `TestGuideHasEngageFeatures`。
- **2026-12-11（使用者要求，Go 版新增）農業學院、商隊貿易**：需要 **Migration 0056**（`migrations/versions/0056_academy_caravan.py`，`db.AlembicHead` 改成 0056；**正式環境要先升級資料庫，Go 版才會通過啟動檢查**）。設計見 [`金幣回收第三波_新玩法四項_流程圖.md`](金幣回收第三波_新玩法四項_流程圖.md) 第 1、3 節，和設計不同的地方寫在該文件開頭的「第 6 版」。
  - **農業學院**（更多功能 → 🎓 農業學院）：`game/academy`（設定、價格、素材、特效）、`services/academy.go`、`bot/pages_academy.go`。特效掛在：種植與收成 `crops.go`、動物 `ranch.go`／`automachines.go`、加工 `ranch.go`／`exploration.go`（自動加工機）、釣魚 `fishing.go`、魚簍容量 `basketCapacity`。品質與突變提升做成虛擬活動（ID -20），和活動、小鎮共用上限。機率是 0 時不擲骰。
  - 雙生產線：`craft_orders.line`（1／2），新訂單排進比較早空下來的線（`pickLine`），取消訂單只遞補同一條線。
  - 豐收祭：整筆交易，放不下全部收成就全部取消、不算用掉。大漁汛期間拋竿的魚不算週末釣魚大賽成績。雙魚上鉤多的那條 `auto = true`，不進比賽與釣魚排行。
  - **商隊貿易**（山洞頁 → 🐫 商隊貿易）：`game/caravan`（路線、費用、掉落表）、`services/caravan.go`、`bot/pages_caravan.go`、`farmimage/caravan.go`（素材 `farm/caravan/`，從使用者的 1.png 裁切）。
  - 加速沙漏可以用在學院研究；總覽待辦、提醒私訊（`academy`、`caravan`，預設不勾選）、介紹網站與英文翻譯都已加上；管理網站「新功能設定」多了「農業學院」「商隊貿易」兩張卡片（`FeatureKeys` 已登記，`TestFeatureKeysComplete` 防止再漏）。
  - 測試：兩個規則套件、`TestPickLine`、`TestAcademyHelpers`、`TestCaravanQuote`、`TestFeatureKeysComplete`、`TestAcademyPage`、`TestCaravanPages`（中英文畫面）、`TestCaravanPNG`；資料庫的 `TestAcademyResearch`、`TestHarvestFeast`、`TestAcademyCraft`、`TestAcademyRanch`、`TestAcademyFishing`、`TestAcademyMachines`、`TestAcademyCaravanReminders`、`TestCaravanTrip`、`TestCaravanSpecialRewards`。2026-12-11 以暫時的 PostgreSQL 16 容器跑完整測試，沒有失敗；Migration 0056 在空資料庫升版→降版→再升版成功（**沒有用正式環境的資料副本試過**）。
  - **套用移植包 20261211**（同日，原專案電腦）：68 個檔案和基準一致，直接套用。本機 PostgreSQL 16 的 `farmgm_test`、`farmgm_play` 都跑過 0056 升版→降版→再升版；完整測試（`-p 1`，連資料庫）全部通過；管理網站兩張新卡片用瀏覽器看過，數值正確。
- **2026-12-12（使用者要求）育苗可以複製突變**：原本的種子有突變時，育苗得到的每顆種子各有 10% 機率帶同樣的突變（原本一律不複製）。新設定 `clone_mutation_bp`（`seedlab.Config.CloneMutationBP`，管理網站「種子實驗室 → 🌱 育苗」可調；正式環境已存的設定快照沒有這個 key，讀取時用預設 10%）。`collectClone` 先擲完每次的顆數再逐顆擲突變，沒有突變的種子不擲；領取訊息寫出幾顆複製到，或「這次沒有複製到（每顆 10% 機率）；原本的種子還帶著」。育苗頁、實驗室說明、介紹網站（`/api/guide` 的 `clone_mutation_pct`）與英文都改掉「不含突變」。測試：`TestSeedLabClone`。
- **2026-12-13（使用者回報）物品名稱顯示成英文代碼**：物品用途頁（`bot/itemusage.go`）、學院素材、增益道具等不帶資料庫目錄（`ItemName(code, nil)`）的地方，只認得初始作物、加工品、道具與素材，所以幸運香包的做法顯示成「藥草 ×3＋wool ×1」。`services.ItemName` 的內建名稱改成和 `catalog.ListItems` 相同的規則：再加上動物產品（羊毛等）、稀有作物與雜交作物（含變種與「…種子」）、商隊的魚餌與藏寶圖碎片。測試：`TestItemNameBuiltin`（配方、學院素材、NPC 訂單、寶藏、商隊獎勵的代碼都要有中文名稱）。
- **2026-12-15（使用者回報）古代核心改稱古木核心**：素材 `ancient_core` 在素材表、山洞、機器、學院都叫「古木核心」，只有種子實驗室的突變研究（按鈕、說明、確認訊息）、介紹網站和 `i18n/zh-TW.json` 寫成「古代核心」，看起來像兩種東西。全部統一成「古木核心」，英文也從 Ancient Core 改成 Ancient Wood Core。同時查了玩家反映的山洞掉落率：用正式環境的探險設定模擬，和 11/29 之後的實際紀錄比對（草原 479 次、森林 258 次、礦坑 90 次、遺跡 39 次），各素材的出現率都在誤差內，程式與設定一致；古代遺跡木材少是因為 11/29 管理網站把遺跡普通素材的木材權重從 3 改成 1（同時加入銅礦、鐵礦各 3）。獎勵在**出發時**就抽好，改設定前已出發的探險仍照舊設定。
- **2026-12-15（使用者要求）施化肥改成獨立頁面、可以全部施肥**：農田頁的化肥選單佔第 2 列，和特殊種子選單、作物篩選搶元件列（有化肥時篩選只能塞回種子選單第一項）。改成農田頁第 1 列的「🧪 施肥」按鈕進入新頁面 `fertilize`（`bot/pages_fertilize.go`）：列出可以施肥的土地、「全部施肥（N 格）」按鈕與原本的複選選單；化肥可用又有蚯蚓時，入口變成「🧪 施肥／蚯蚓」，蚯蚓按鈕也在施肥頁。新服務 `UseFertilizerAll`：對生長中、這次種植還沒施過的土地全部施肥，化肥不夠時剩餘時間最久的先施。測試：`TestFertilizerMultiSelect`、`TestFertilizeAll`、`TestPlotsLabFilterWithFertilizer`（取代 `TestPlotsLabFilterFallback`）。
- **2026-12-16（使用者回報）蜂箱沒有空地時說明原因**：蜂箱頁的放置選單只列空地，農田（或第二塊農田）全部種滿時選單整個消失，玩家以為第二塊農田不能放蜂箱。現在還能放新蜂箱但沒有可放的空地時，說明欄提示「蜂箱只能放在空地上」，完全沒有空地時留一個停用的選單寫出原因（同種子庫「種下」選單的做法）。測試：`TestBeehiveNoEmptyPlot`。
- **2026-12-16（使用者要求）種子實驗室可以取消研究**：實驗室頁第 4 列新增「↩️ 取消研究」（有還在計時的研究槽時才能按），進入 `lab_cancel` 頁：列出進行中的研究與取消會退回的東西，選研究槽後按「確定取消研究槽 #N」。新服務 `CancelLabJob`：種子（雜交為母本與父本）放回種子庫，開始時消耗的材料（樹脂、藥草、水晶催化、突變的水晶與古木核心）和育苗費全部退回，不給研究經驗，刪除那筆 `lab_jobs`；已完成的研究不能取消（要領取）。結果在領取時才擲，所以取消不能用來重擲。`LabJobView` 新增 `RefundMats`／`RefundGold`。測試：`TestLabCancelPanel`。
- **2026-12-17（玩家建議與回報，不需要 Migration）合作訂單增益、分享種子翻頁、販售頁顯示活動售價**：
  - **群組合作訂單交齊後有增益**（Go 版新增，玩家建議「讓委託的群組增益也作用在合作訂單，比較有互動感」）：交齊後整個群組 12 小時（`grouporder.BuffHours`）有一個委託增益（🟢 澆水後生長 -5%／🟡 作物售價 +5%／🔴 突變率 +0.5%），由 SHA-256(訂單 ID) 決定（`grouporder.BuffTier`），不寫資料庫，由 `group_orders` 的 `status = 'done'` 與 `ended_at` 推算。`boardBuffs` 多讀交齊的訂單，和委託板完成的同一種增益**不重複疊加**（同一個虛擬活動 ID）。合作訂單頁的說明、交齊後的狀態（增益與結束時間）、交齊的交貨訊息都寫出增益；總覽 footer 在委託增益下面多一行「🤝 合作訂單增益」（`TodoSummary.OrderBuffs`，已經在委託增益的不再列）。順便修正合作訂單說明英文的參數順序（交滿 %d 的價值再加 %d；兩個數值目前都是 300，所以畫面看不出差別）。
  - **種子庫「分享給…」選單翻頁**（玩家回報伺服器人多時少了特定人）：分享對象沒有分頁，超過 25 人時 Discord 選單只顯示前 25 位（依名字排序）。改用 `pagedOptions`／`turnPage`，選單內第一項上一頁、最後一項下一頁（`Panel.lab.sharePage`）。其他列出玩家的選單（互助、參觀）原本就有分頁。
  - **販售頁單價含活動售價加成**（玩家回報「市集活絡」時，販售按鈕寫的是原價，實際賣出時金幣才正確 ×1.2）：`BuildBackpack` 新增參數 `sellBonus`，`GetBackpack` 傳入生效中活動（含委託增益、小鎮市集、天氣）的售價加成，農產品單價＝季節價格再套活動加成，和實際販售的 `sellPriceTown` 相同；單價說明多「活動 +N%」。賭場獎品的單價也改成含季節與活動加成（和 `SellPrize` 相同）。背包有農產品或獎品時才讀生效中的活動，商店頁等只看持有數量的頁面不多查詢（`TestPanelQueryCounts` 合計 159，上限 162 不用調整）。網頁監控的背包仍顯示不含活動的價格（傳 nil）。
  - 測試：`TestGroupOrder`（增益種類與結束時間、總覽、別的群組沒有、生效中的活動、和委託同種不疊加）、`TestSellEventAppliesAndIsRecorded`（背包單價與說明）、`TestLabPageFlow`（31 位玩家翻兩頁都看得到）。完整測試（`-p 1 -short`，連資料庫）全部通過。
- **2026-12-17（使用者要求，Go 版新增）新成員自動給身分組**：新設定 `DISCORD_JOIN_ROLES`（`config.DiscordJoinRoles`，「伺服器ID:身分組ID」以逗號分隔）。`discordio.onGuildMemberAdd` 收到新成員加入設定的伺服器時給身分組；已經有這個身分組的成員、Bot 帳號不給（`joinRoleFor`）。需要 `DISCORD_MEMBERS_INTENT=true`（沒開時啟動記錄警告）；失敗只記錄（權限不足、身分組順序）。正式環境設定官方伺服器 1568266225899798590 → 身分組「農場主」1568275734206615844，並開啟 `DISCORD_MEMBERS_INTENT`（Developer Portal 的 Server Members Intent 已開，應用程式 flags 有 `GATEWAY_GUILD_MEMBERS_LIMITED`；Bot 有管理身分組權限，身分組「系統醬」排在「農場主」上面）。開了之後成員退出伺服器也會即時移出群組（原本只在啟動與每天 00:00 比對）。測試：`TestDiscordJoinRoles`、`TestJoinRoleFor`。
- **2026-12-18（使用者要求）種子改成消耗品**：`seedlab` 預設值：收成取回種子 85% → 10%（`inherit_bp` 1000）、育苗時間 −75%（`clone_grow_pct` 5、最短 3 分、最長 45 分）、育苗費 −25%（`clone_fee_pct` 38）。**正式環境已存過設定快照，要在管理網站「種子實驗室」改這幾個值才會生效。**測試：`TestCloneFee`、`TestSeedLabClone`、`TestHourglassOnLabAndCellar`、`TestLabClonePanel`、`panel_expansions_test`（資料庫測試已在測試資料庫通過）。
- **2026-12-18（使用者要求，Go 版新增）農業學院第五條路線「🧬 植物育種家」**：需要 **Migration 0057**（`migrations/versions/0057_academy_breeder.py`：`farms.academy_breed`、兩個 CHECK 加上 `breed`；`db.AlembicHead` 改成 0057；**正式環境要先升級資料庫，Go 版才會通過啟動檢查**）。要先建造種子實驗室才能研究；農學博士仍只看原本四條，也不加倍育種家的效果。
  - 每級：收成特殊種子取回機率 +0.5%（Lv.30 +15%）。Lv.5 ⏩ 快速育種：育苗、雜交、突變研究時間 −30%；Lv.10 💰 育苗補助：育苗費 −30%；Lv.15 🧪 雜交專精：不同品種雜交成功率 +10%；Lv.20 🌱 多產育苗：育苗 2 顆、3 顆機率各 +15%；Lv.25 ☢️ 突變專家：突變研究成功率、育苗複製突變各 +15%（可超過突變研究上限，最多 100%）；Lv.30 🔬 育種大師：研究槽 +1。數值都在管理網站「農業學院」卡片的 `breed_*`，素材 `materials_breed`。
  - 程式：`academy.Breeder`（`Perks.Breed`，換算方法 `Inherit`／`Cross`／`Clone`／`Mutate`／`Fee`／`Time`）；`services/seedlab.go` 的 `labSlots`、開始與領取研究、`labHarvest`；`SeedLabView.Breed` 給面板換算顯示；待辦的空研究槽也算進去。`seedlab.RollCloneCopiesPlus`。
  - 測試：`TestBreederPerks`、`TestAcademyPage`（中英文、五條路線）、介紹網站翻譯測試；資料庫的 `TestAcademyBreeder` 已在測試資料庫通過（2026-12-18）。玩家市集的設計改用 Migration 0058。
- **2026-12-18（使用者要求）移除賭場**：總覽「更多功能」的 🎰 賭場、下注（`GambleOptions`、`Gamble`、`Options.Dice`、`balance.Gamble*`）、場景圖 `scenes/casino.png`（manifest 一起刪）、介紹網站的賭場卡片與手冊段落都拿掉。**不需要 Migration，資料庫不動**：
  - 玩家倉庫裡原本的「🏆 賭場獎品」照樣顯示、可以在販售頁賣掉（`services/prizes.go`，`gamble_prizes` 表保留）。
  - 歷史紀錄的交易類型 `gamble`、`farm_stats.gamble_count`、管理網站的交易標籤都保留（舊紀錄要能顯示）。
  - 農場日報的「🎰 賭場昨天開了 N 局」程式沒拿掉（日報測試和 Python 版逐字比對，拿掉會改變後面的措辭）；之後沒有新的局數，這條不會再出現。
  - 成就「🎰 幸運兒」（玩 50 次）停用（使用者決定藏起來）：`achievements.Retired`。還沒達成的玩家在成就頁看不到，介紹網站也不列（`achievements.Available()`）；已經領取的照樣列出、保留稱號；舊資料已經玩滿 50 次但還沒領的照樣可以領。定義不刪（已領取紀錄、稱號、管理網站都用代碼查）。測試：`TestRetiredHiddenButKept`、`TestActionCountsComeFromFarmStats`（資料庫）。
  - 減色測試原本用賭場圖當 256 色的例子，改用世界 Boss 圖（雜湊值用 Pillow 13 重算，Go 結果一致）。
  - 刪除前的 30 個檔案備份在 `D:\git_repo\farmgo_backup_20261218_casino`。
- **2026-12-18（使用者要求，Go 版新增）玩家市集與借花粉**：設計見 [`玩家市集_流程圖.md`](玩家市集_流程圖.md)（v3）。需要 **Migration 0058**（`migrations/versions/0058_player_market.py`；`db.AlembicHead` 改成 0058；**正式環境要先升級資料庫，Go 版才會通過啟動檢查**）。
  - 資料庫：新表 `market_shops`、`market_listings`、`market_listing_seeds`、`market_trades`、`pollen_loans`；`lab_seeds` 加 `no_clone`、`cloner_farm_id`、`co_breeder_farm_id`、`market_bought_at`、`pollen_open`、`pollen_fee`，狀態多 `listed`；`lab_jobs` 加 `pollen_loan_id`（父本可以是借來的花粉）；交易類型多 6 種（市集賣場、擺攤費、賣出、買入、借花粉、出借花粉），都不算進「淨賺金幣」排行。流程圖的 `pollen_loans.job_id` 沒做（會變成互相參照的外鍵），改由 `lab_jobs.pollen_loan_id` 指回借用紀錄。降級時借花粉的研究會刪除、母本放回種子庫，上架中的種子放回種子庫。
  - 規則（`game/market`，管理網站「新功能設定 → 玩家市集與借花粉」可調整）：開店 10,000；Lv.1 3 格、每級 +2、Lv.7 15 格；升級費用 5 萬、94 萬、150 萬、200 萬、250 萬、300 萬（方案 B，使用者決定）；改標題 500、每天 1 次（去掉網址、@、表情符號代碼與 Markdown 符號，1–20 字）；擺攤費 3%（20～10,000，不退）、成交手續費 5%、上架 72 小時；最高價 = 參考價 × 5（特殊種子用作物基本售價，山洞素材用參考價表）；每人每天買入 60 萬、同一對玩家每天 15 萬；買到的東西 24 小時內不能再上架；雙方農場 Lv.5 且建立滿 3 天。
  - 雜交種子：別人送的、市集買的是「受贈」（`no_clone`），不能育苗；別人送的仍可以種下、雜交、再分享或上架。**市集買的（`market_bought_at` 有值）只能種下、再上架或丟棄**（`services.MarketLocked`：育苗、雜交、突變研究、分享、開放借花粉、當借花粉母本都擋；收成取回沿用購買時間，一樣鎖住；買回自己培育的不鎖）。培育者本人和共同培育者收到不算受贈。種子庫顯示培育者、育苗者、共同培育者與 🎁。雜交出的子代：父母任一顆是受贈的同品種種子時，同品種子代也是受贈（`ChildNoClone`）。
  - 借花粉：種子庫的種子可以「開放借花粉」並設謝禮（0～作物基本售價 × 5），每人最多 3 顆；**只有雙方共同加入的群組才借得到**（市集則不分群組）。借的人付謝禮＋手續費 200＋謝禮 10%；每顆每天被借 3 次、每人每天借 2 次、同一對玩家每天 1 次。成功培育出新作物時出借者也拿到一顆（種子庫滿了就沒有），雙方都能育苗；**取消研究時謝禮與手續費不退**。新成就：🌸 花粉使者（借出 10 次）、🌸 授粉大師（100 次，稱號）、🤝 共同育種（用借來的花粉成功 10 次）。
  - 面板（`bot/pages_market.go`）：總覽「更多功能」的「🏪 玩家市集」（篩選、每頁 10 間、本群組排前面）、逛賣場（選數量 1／5／10／全部／自訂）、我的賣場（開店、下架、取回、改標題、升級要按兩次、營業開關）、上架頁（數量與單價對話框、擺攤費預覽）；借花粉是實驗室第 4 列的「🌸 借花粉」**獨立頁面**（`lab_pollen`），因為雜交頁已經沒有空的元件列，和流程圖畫的放在雜交頁不同。種子庫選取的種子有「開放／關閉借花粉」按鈕，受贈種子的育苗按鈕停用。待辦提示「賣場賣出 N 筆」「有 N 格可以取回」，提醒私訊多「🏪 市集賣出」。
  - 管理網站：新分頁「玩家市集」（賣場、最近 200 筆成交、7 天內成交最多的玩家組合，超過單日上限 5 倍特別標示；管理員可以關閉／重新開放賣場、重設標題，要填原因並寫入管理紀錄），API `GET /api/monitor/market`、`POST /api/admin/market/shops/{farm_id}`。介紹網站手冊新增「🏪 玩家市集與借花粉」（數值來自設定）。中英文翻譯補在 `zh-TW.json`／`en.json`／`en.text.json`／`site/en.json`。
  - 順便修正：總覽「更多功能」的農業學院說明還寫「四條路線」，改成五條。
  - 測試：`TestMarketShopListAndBuy`、`TestMarketBuyerLimitsAndUpgrade`、`TestMarketHybridSeedsAreGifted`、`TestChildNoClone`、`TestMarketOverviewPagingAndGroups`、`TestPollenLending`、`TestMarketAdminAPI`，以及 Migration 0058 升級、降級、再升級，都在本機測試資料庫跑過。
  - 套用移植包時補上：5 張新表加進 `dbtest.GameTables`（測試之間清空）；完整測試（`-p 1 -short`，連資料庫）全部通過。
- **2026-12-18（使用者要求）別人送的雜交種子只能種下或再分享**：原本受贈（`no_clone`、不是在市集買的）的雜交種子還可以雜交、突變研究、上架、開放借花粉，現在都不行（`services.GiftLocked`；`lockReason`／`firstReason` 統一市集購入與受贈的檢查：雜交的母本與父本、突變研究、育苗、開放借花粉、用借來的花粉雜交時的母本、出借中的花粉）。市集的上架清單不列受贈的雜交種子，上架時也擋。面板的突變研究、開放借花粉按鈕停用，雜交與借花粉的母本選單不列（看 `LabSeedView.NoClone`，市集購入與受贈都算）。說明文字 `NoCloneReason`、介紹網站手冊與英文一起改。正式環境當時沒有受贈的雜交種子（唯讀查詢），不影響現有資料。測試：`TestMarketHybridSeedsAreGifted` 多檢查受贈種子的六種操作被擋、上架清單沒有、可以再分享和種下；完整測試全部通過。
- **2026-12-18（玩家回報與建議）種子庫改選其他作物、雜交後留在雜交頁**：
  - 種子庫選了種子之後，作物篩選選單讓位給「種下」選單，玩家不知道怎麼改選別的作物（「取消選取／篩選」按鈕在最後一列不明顯）。現在有兩種以上作物時，選了種子後種子選單第一項是「🔎 換其他作物的種子」（`labRefilter`），選了就取消選取、篩選選單回來（保留原本的篩選）。這一項的位置一直保留（每頁少放一顆），頁數不會因為有沒有選種子而改變。
  - 雜交頁按「開始培育」後留在雜交頁（原本回實驗室主頁），只清掉母本、父本、樹脂、藥草、催化劑，母本與父本的作物篩選保留（原本整個 `labState` 歸零）。
  - 測試：`TestLabPageFlow`（開始後留在雜交頁）、`TestLabSeedsCropFilter`（換其他作物）；完整測試全部通過。
- **2026-12-18（使用者要求）群組小鎮維護費少 50%**：`town` 預設值的維護比例減半（市集 60 → 30%、風車 40 → 20%、研究所與神社 30 → 15%），最低維護費 `min_upkeep_pct` 30 → 15%（最低建造費的 %）。維護基金上限（2 次維護費）跟著減半，已經存超過的基金保留、照樣每次扣新的維護費。正式環境沒有存過 `town` 設定快照，改預設值就會生效。介紹網站讀取失敗時的預設文字與英文一起改。測試：`TestCosts`、`TestLifecycle`、`TestTownUpkeepAutopayStall` 的數值改成新的維護費。
- **2026-12-18（使用者要求）市集拿掉「🌸 可借花粉」篩選**：借花粉只在實驗室的「🌸 借花粉」頁（`lab_pollen`，本來就有選花粉的選單）。拿掉 `MarketFilterPollen`、`MarketOverview.Pollen` 與市集總覽的花粉清單、說明與選單；舊面板還停在這個篩選時回到「全部」。測試：`TestMarketPanel` 檢查篩選選單沒有可借花粉；完整測試全部通過。
- **2026-12-18（使用者要求）群組小鎮開放研究所與豐收祭壇、維護費再降 25%**：`town` 預設 `open_lab`、`open_shrine` 改成 1（🔬 研究所：種下的作物品質機率、⛩️ 豐收祭壇：突變機率，加成與費率沿用原本的預設）。新設定 `upkeep_scale_pct`（維護費倍率，預設 75%，管理網站「群組小鎮」卡片可調）：`town.Upkeep` 算好的維護費（含最低維護費）最後再乘上這個倍率，所以比減半後再少 25%（市集約加成收入的 22.5%、風車 15%、研究所與祭壇 11.25%；沒有銷售額時 Lv.1 每週 563）。正式環境沒有存過 `town` 設定快照，改預設值就會生效。介紹網站的小鎮手冊加上研究所、豐收祭壇（建築說明、每級加成表、費率；`/api/guide` 的 `town.levels` 多 `lab`、`shrine`（%），`town.lab`、`town.shrine` 費率；`upkeep_pct`、`min_upkeep_pct` 改成含倍率的實際比例），英文一起補。測試：`TestDefaultsValid`（四棟都開放）、`TestCosts`、`TestLifecycle`、`TestCurrentFollowsSettings`（倍率 100% 時回到原本的金額）、`TestTownDonateAndMarketBuff`、`TestTownUpkeepAutopayStall`、`TestTownAdminMonitorAndAdjust`、`TestTownPanel`；完整測試全部通過。
- **2026-12-18（使用者要求）玩家市集不收擺攤費**：`market` 預設 `list_fee_pct` 3 → 0、`list_fee_min` 20 → 0（正式環境沒有存過 `market` 設定快照，改預設值就會生效；管理網站仍可再設定）。擺攤費是 0 時上架不扣金幣、不寫 `market_list_fee` 交易紀錄；面板的市集 footer、我的賣場規則、上架預覽與上架訊息都不再提擺攤費（`market.Config.HasListFee`，有設定擺攤費時照舊顯示）。介紹網站的市集說明改成「上架不收擺攤費」（固定文字，之後若再開擺攤費要一起改），英文一起改。測試：`TestMarketShopListAndBuy`（上架不扣金幣）、`TestMarketPanel`（預覽不提擺攤費）；完整測試全部通過。
- **2026-12-18（使用者要求）介紹網站與管理網站改版（第一階段）**：
  - **介紹網站的數值立即更新**：介紹網站原本沒有接 Redis，管理網站改設定後要等手冊快取（60 秒）與設定快取過期。`cmd/farmgm-site` 改成也訂閱 cachebus，收到通知時 `site.App.InvalidateGuide` 清掉所有語言的手冊快取；`cachebus.OnChange` 是新的監聽點。`deploy/docker-compose.redis.yml` 給 site 服務 `REDIS_URL`（沒有 Redis 時照舊最晚 60 秒）。
  - **操作手冊改成教學中心**：左邊依分類列出各篇（🚀 新手入門、🌱 作物與培育、🏭 養殖加工與交易、🎣 釣魚與冒險、👥 群組與互動、🏆 活動與排行；`site.js` 的 `GUIDE_GROUPS`）＋搜尋，右邊一次顯示一篇，有麵包屑與上一篇／下一篇；「一次看全部」切回全部展開。網址 `#篇章 id` 直接打開那一篇（首頁卡片的「看手冊說明」照舊）。各篇內容與 id 不變。
  - **首頁功能卡片分類**：卡片上方多一排分類標籤（和手冊同一套分類，預設「新手入門」），一次看一類。
  - **管理網站「新功能設定」**：卡片依分類排列（種植與培育、經濟商店與交易、探險與釣魚、群組與互動、獎勵與回流；`FEATURE_GROUPS`），上方固定工具列：搜尋（比對整張卡片的標題、說明與欄位名稱）、「只看已自訂」、全部展開／收合、分類跳轉；儲存後重新整理卡片時保留篩選。
  - 中英文：新文字補在 `i18n/site/en.json`（`TestSiteFullyTranslated` 通過）。完整測試全部通過；本機以 `farmgm_play` 實際開啟兩個網站確認版面。
- **2026-12-19（使用者要求）開放借花粉的種子鎖定**：玩家反映開放借花粉的種子會被種掉。開放中的種子不能種下（`plantLabSeed` 擋下、`PlantableLabSeeds` 不列出，種子庫的種下選單停用並說明）、不能當父本（父本會用掉；`StartCross` 擋下、父本選單不列）、不能丟棄（`DiscardLabSeeds` 擋下、丟棄頁不列）；仍可以當母本、育苗。錯誤訊息 `services.PollenLockedReason`，關閉借花粉後解除。測試：`TestPollenOpenSeedLocked`、`TestLabPollenPanel`。介紹網站的市集篇補一句說明。
- **2026-12-18（使用者要求）手冊各篇文字整理**：除了「常見操作速查」，每篇最上面加「重點整理」（📍 入口／🎮 怎麼玩／💡 小訣竅／⚠️ 注意，不寫可調整的數值，避免和伺服器設定不一致）；內容超過約 400 字的篇章，原本的完整說明收進「📋 完整規則與數值」（搜尋到時自動展開），數值照樣即時讀取。順便修正過時內容：販售拿掉已移除的賭場獎品、總覽刪掉重複的按鈕說明並改寫面板逾時（閒置的面板按下去會自動重開）、排名獎勵刪掉「規則是新啟用的」；種子實驗室原本的「怎麼開始」改由重點整理取代。英文同步補在 `i18n/site/en.json`。
- **2026-12-19（使用者要求，Go 版新增）群組小鎮：共用維護基金、維護費再少 10%、新建築「🧪 種子實驗室」**：需要 **Migration 0059**（`migrations/versions/0059_town_shared_fund_seedlab.py`；`db.AlembicHead` 改成 0059；**正式環境要先升級資料庫，Go 版才會通過啟動檢查**）。
  - **共用維護基金**：原本每棟建築各有一份維護基金，蓋 4 棟要捐 4 次。改成整個小鎮一份（新表 `town_funds`，每個群組一列；`town_buildings.upkeep_fund` 歸零、不再使用）。每棟建築快到期時各自從共用基金扣自己的維護費；基金不夠時依顯示順序（市集 → 風車 → 研究所 → 豐收祭壇 → 種子實驗室）先續約，其餘到期停工。上限是 `fund_weeks` 次「所有蓋好的建築維護費合計」。捐一次就給所有建築用，停工中的建築在捐款後一起恢復運轉。規則：`town.Settle(b, &fund, now)`、`SettleAll`、`AddFund`、`FundCap`／`FundRoom`／`TotalUpkeep`、`ApplyUpgrade`（原本的 `ApplyDonation` 拆開）；`Building.Fund` 拿掉。
  - **自動捐款也共用**：每座農場一筆（`town_autopay.code = 'fund'`），Migration 把原本各建築的上限加總成一筆；每週額度（`AutoDonated`）算這座農場所有自動捐款（含以前捐給各建築的）。`SetTownAutopay(ctx, playerID, weeklyMax)` 不再指定建築。捐進共用基金的紀錄 `town_donations.code = 'fund'`（`town.FundCode`、`town.Label`），以前捐給各建築的紀錄不變；交易紀錄的 `item_code` 也是 `fund`。
  - 鎖定順序：農場 → 共用基金（`townrepo.LockFund`）→ 建築列。小鎮頁讀取時的結算只在有變動時鎖基金與建築。管理網站調整建築的「維護基金」改成調整整個群組的共用基金。
  - 面板：小鎮頁說明多一段「🔧 共用維護基金」（進度條、上限、所有建築每 7 天合計、自己的自動捐款），各建築只顯示「每 7 天從共用維護基金扣多少」；「🔧 捐維護基金」「🔁 自動捐款」不必先選建築。管理網站群組列表多「維護基金」欄、詳情顯示共用基金與維護費合計。
  - **維護費再少 10%**：`upkeep_scale_pct` 預設 75 → 67（沒有銷售額時 Lv.1 每週 563 → 503）。正式環境沒有存過 `town` 設定快照（2026-12-19 查過），改預設值就會生效。另外 `town` 設定解析時會用預設值補上快照裡沒有的欄位（`withDefaults`），之後新增建築或欄位，舊快照也不會整份失效。
  - **🧪 種子實驗室**（代碼 `seedlab`，小鎮圖第 5 塊地皮，下排中間）：每級加成是育苗得到 2 顆以上的機率 +8%～+40%（`seedlab_effects` 預設 800, 1200, 1600, 2000, 2400, 2700, 3000, 3300, 3600, 4000，萬分比，上限 50%），3 顆以上的機率 + 這個值的 75%（`seedlab_three_pct`）、**4 顆**的機率 = 這個值的 50%（`seedlab_four_pct`），Lv.10 是 +40%／+30%／20%（使用者原本要求 40／40／40，看過平衡分析後改成 3 顆 -10%、4 顆 -20%），另外附帶不同品種雜交成功率 +育苗加成的 25%（`seedlab_cross_pct`，Lv.10 = +10%）、育苗／雜交／突變研究時間每級 -2%（`seedlab_time_per_level`），建造費率 3%、維護比例 15%，可以用 `open_seedlab` 關閉。加成不是活動效果：小鎮建築的虛擬活動多了 `LabCloneBP`、`LabCrossBP`、`LabTimePct`、`TownLevel` 欄位（`events.BonusOf` 不加總），`GameService.labBreeder` 把它和農業學院・植物育種家的效果相加（研究時間縮短合計最多 80%），用在育苗（顆數、時間）、雜交（成功率、時間）、突變研究（時間）與實驗室畫面的機率顯示；育苗頁會顯示「群組小鎮的種子實驗室 Lv.N 加成中」。
  - **育苗第 4 顆**：原本育苗每次最多 3 顆；小鎮的種子實驗室運轉中時另外有 4 顆的機率（不受藥草、農業學院影響；學院只加 2、3 顆）。小鎮建築的虛擬活動多 `LabThreeBP`、`LabFourBP`，`academy.Breeder` 多 `TwoBP`、`ThreeBP`、`FourBP`（`Clone` 會加上前兩個；`Four()`、`MaxCopies()`），`seedlab.RollCopies(crop, two, three, four, u)`（機率一律是「至少 N 顆」，4 → 3 → 2 → 1 依序比對）、`seedlab.CloneOdds`（剛好 1～4 顆的機率，畫面顯示用）；七彩星花仍固定 1 顆。育苗頁的顆數範圍、機率、預計顆數依 `MaxCopies()` 顯示 1–4。種子庫容量檢查不變（開始育苗時每次只預留 1 格，和原本一樣，完成時超出容量照樣放進去）。
  - **基礎機率**：使用者 2026-12-19 在管理網站把正式環境的育苗 2 顆以上／3 顆改成 60%／30%、育苗費 38% → 50%（`seedlab` 設定快照）；之後要把育苗時間改成生長時間的 10%、每次最長 60 分鐘（`clone_grow_pct`、`clone_max_minutes`）。程式預設值沒有跟著改（正式環境以快照為準）。
  - **種子庫擴充 10 級 → 20 級**（使用者要求，**Migration 0060**：`seed_labs.library_level` 的 CHECK 0–10 → 0–20；`db.AlembicHead` 改成 0060）：`seedlab.MaxLibraryLevel` 20，Lv.11～20 的預設價格 50 萬／60 萬／70 萬／80 萬／90 萬／100 萬／120 萬／140 萬／160 萬／200 萬（合計 1,070 萬，全部 20 級 1,228 萬）。存過的設定快照剛好 10 個價格時（正式環境就是），後 10 級自動用預設價格補上；少於 10 個時照設定。正式環境每級 +30 格，Lv.20 = 700 格。管理網站的價格欄位最多 20 個。降版會把超過 10 級的種子庫改回 10 級（金幣不退）。
  - 小鎮圖的種子實驗室素材 `farm/town/seedlab_1～3.png`：使用者提供的正式圖（三個等級並排的透明背景圖），切開後縮成寬 118／140／152 px。
  - **種子實驗室建造費合計最多 1,000 萬**（使用者要求，不用 Migration）：建築設定多 `<代碼>_max_total`（`BuildingConfig.MaxTotal`，0 = 不限；預設只有種子實驗室 10,000,000）。依 S 算出的 Lv.1～10 建造費合計超過上限時，各級按比例壓低（不低於最低建造費），沒超過的群組照原本的算法（`town.BuildCost`、`TotalBuildCost`）。以正式環境銷售額最高的群組（S 約 1,285 萬）來說，合計約 4,370 萬 → 1,000 萬（Lv.1 約 8.8 萬、Lv.10 約 339 萬）；其他群組合計都不到 1,000 萬，不受影響。已經鎖定的升級目標維持到鎖定期限。管理網站小鎮設定每棟多「建造費合計上限」，介紹網站小鎮手冊加一條（`/api/guide` 的 `town.<代碼>.max_total`）。測試：`TestBuildCostCap`。
  - **修正：監控網站的「玩家市集」點了沒反應**（2026-12-20，使用者回報）：2026-12-18 新增分頁時漏登記在 `app.js` 的 `TAB_META`，`showTab` 認不得就跳回儀表板。補上後新增 `web/monitor_tabs_test.go`（`TestMonitorTabsRegistered`，不需要資料庫）：左側選單每個 `data-tab` 都要在 `TAB_META` 登記、也要有對應的 `data-tab-panel`。
  - **合作訂單可以選交貨數量**（2026-12-20，使用者要求「交群組任務的地方可以選數量」）：以前選物品就一次交到還差的數量；現在選物品後出現數量按鈕（交 1、交 10、交 50、全部交、自訂數量，`bot/pages_grouporder.go` 用 `Picker`），只能交 1 個時直接交。`DeliverGroupOrder` 多一個 `qty` 參數（0 = 交到還差的數量，負數錯誤「數量必須大於 0。」），實際交的數量是 min(指定、還差、持有)。交貨按鈕佔第 2 列，領獎與重新整理移到第 3 列、導覽到第 4 列。測試：`TestGroupOrderPanel`、`TestGroupOrder`。
  - **自動收割機-改**（使用者要求，Go 版新增，不用 Migration）：新奢侈品工具 `auto_harvester_plus`（`balance.ToolAutoHarvesterPlus`，200 萬金幣），是探索機器「自動收割機」的升級品（`toolRequires` 對應到 `balance.MachineAutoHarvester`；`Backpack.OwnedTools` 讓商店也認得探索機器，`services.ToolName` 取前一級名稱），沒有自動收割機時商店與背包都不顯示。原本的收割機只在開面板時收成；「改」由背景結算 `SettleAutoHarvesters`（`services/autoharvester.go`，接在每分鐘背景結算、自動播種之前）定時收成：每座農場最多每 `balance.AutoHarvestInterval`（30 分鐘）一次，上次時間記在「改」的 `farm_tools.settings.last_run`；只挑有成熟（含成熟後乾枯）作物的農場，每次最多 200 座、每座一筆交易，做的事和開面板相同（`runMachineTools`：有啟用自動菇房機時先收菇床，再收成；乾枯作物照收以自動收割機的取得時間判斷；收成後接自動播種機與自動販售機）。一座農場失敗只記日誌並記下時間，30 分鐘後再試。背景執行不發 Discord 訊息、不產生圖片。效能評估（正式環境 2026-12-19）：22 座農場有收割機、共 296 格，每天全伺服器收成約 2,100～3,400 格、最忙一小時約 250 格；檢查查詢走 `ix_farm_plots_ready_at`。背包開關放第 4 列（`bot.toolRow`）。測試：`TestAutoHarvesterPlusBackground`、`TestShopUpgradeToolHidden`。
  - **自動播種機改成空地空滿 1 小時後才種**（使用者要求，兩台播種機都一樣，不用 Migration）：`autoPlant`（`autoPlantRun`）只種 `farm_plots.updated_at` 早於「現在 − `balance.AutoPlantDelay`（1 小時）」的空地（收成、清除時會更新 updated_at；其他寫入只動有作物的格子），剛空出來的地留著，訊息改成「🤖 自動播種機：N 格空地空滿 1 小時後會自動種下。」（`svc.autoplant.wait`）。收成、買種子、買播種機等操作照樣會順便種到時間的空地。新增背景補種 `SettleAutoPlanters`（接在每分鐘的背景結算最後，`WorldBossSettlement.AutoPlanted`）：只挑有啟用播種機、有到時間的空地、而且有種子（背包一般種子；「改」另外看種子庫存放中的種子）的農場，每次最多 200 座、每座一筆交易；種完還空著的地（種子不夠、不在季節、設成不種、蜂箱）把 updated_at 改成現在，一小時後才再檢查。測試用 `env.ageEmptyPlots` 把空地改舊（測試時鐘與資料庫時間不同）。
  - **自動播種機-改**（使用者要求，Go 版新增，不用 Migration）：新奢侈品工具 `auto_planter_plus`（`balance.ToolAutoPlanterPlus`，500 萬金幣，存在 `farm_tools`）。啟用時 `autoPlant` 先從種子庫隨機挑可以種的特殊種子（存放中、沒開放借花粉、作物啟用且在季節內；`autoPlantLabSeeds`，每格經 `plantWith`，基因與突變照常套用），不夠的格子再用背包的一般種子；訊息列成「🧪特殊<作物>×N」。一般的自動播種機不變，只種一般種子；兩台都啟用時以「改」為準。同一筆交易只用一次 `ListTools` 判斷是哪一台（`autoPlanterKey`），SQL 次數不變。買下時立即播種（和一般播種機相同）。**是自動播種機的升級品**：要先有自動播種機才能買（`balance.ToolRequires`，`BuyItem` 檢查），沒有自動播種機時商店與背包都不顯示，商店標成「⬆️ 自動播種機的升級」。背包頁第 1 列已經有 5 個工具開關，「改」的開關放在第 4 列（`bot.toolRow`）。商店、背包、介紹網站與英文翻譯一起更新。**設定頁**（使用者要求，仿照自動販售機）：背包頁第 4 列「🤖 播種機-改設定」（頁面 `auto_planter`，`bot/pages_autoplanter.go`）。第 1 個選單勾選要種的作物（列出背包有一般種子、種子庫有特殊種子的作物，加上設成不種的作物），存成 `farm_tools.settings.skip_crops`（記不種的作物，之後新拿到的作物預設會種；特殊種子和一般種子都套用）。**鎖定種子**：種子庫選了種子時第 4 列多「🔒 播種機不種這顆／🔓 讓播種機種這顆」（只有持有「改」時出現），鎖定的種子存在 `settings.keep_seeds`（種子 ID），清單標 🔒、詳情說明已鎖定；設定頁列出鎖定的種子，第 2 個選單勾選解除。儲存時順便移除已經不在種子庫的 ID。服務：`services/autoplanter.go`（`AutoPlanter`、`SetAutoPlanterCrops`、`SetAutoPlanterSeedLock`）；種子庫多查一次「改」（`SeedLabView.PlanterPlus`、`LabSeedView.PlanterKept`）。測試：`TestAutoPlanterLabSeeds`、`TestBackpackContents`、`TestShopUpgradeToolHidden`、`TestAutoPlanterPlusSettings`、`TestAutoPlanterPlusPanel`。
  - **育苗機率文字**：3 顆的機率一律寫成「3 顆以上」（實驗室說明、學院植物育種家「多產育苗」、管理網站欄位與錯誤訊息），實驗室說明補上「機率最高 100%」；介紹網站育苗的預設數字改成正式環境現在的值（2 顆以上 60%、3 顆以上 20%、加藥草 80%／40%、生長時間 10%、3 分鐘～1 小時），並說明植物育種家與種子實驗室會再提高、最高 100%。
  - **投票暫停建築**（使用者要求，**Migration 0061**：`town_buildings.paused_at`、新表 `town_votes`、`town_logs.kind` 加 `pause`／`resume`；`db.AlembicHead` 改成 0061）：用不到的建築可以投票暫停，不再扣維護費。小鎮頁選好建築按「🗳️ 投票暫停 n／3」（`VoteTown`），有效的票（`vote_hours` 預設 72 小時內、投票人的主群組還是這個群組）到 `vote_needed`（預設 3）張就通過；小鎮成員（主群組是這個群組的農場）比較少時全部成員都投就算（`town.VotesNeeded`）。再按一次是收回；農場等級要達到捐款門檻（`min_level`）。通過後已經付過的運轉期照常跑完（加成也照常），到期後不續約、不扣維護費、不停工也不降級（`Building.PausedAt`、`Paused()`；`Settle` 跳過、`TotalUpkeep`／基金上限不算、背景結算 `Due` 不列、自動捐款不扣），停工中的建築暫停後不再往降級倒數。恢復也要投同樣的票數（暫停中的建築按鈕變成「投票恢復」），通過時已經不在運轉的建築從現在開始算：基金夠就馬上續約，不夠就從現在開始停工倒數（`Resume`）。通過後清空這棟建築的票，寫一筆小鎮動態（日報也會顯示）。面板：狀態「⏸️ 暫停中」「✅ 運轉中（已投票暫停）」，欄位列出投票人；小鎮圖暫停中的建築和停工一樣畫成灰色。管理網站：狀態「投票暫停」，調整建築多「投票暫停」選項（暫停／取消暫停，同時清空票；`TownAdjust.Paused`、API 欄位 `paused`），設定卡片多 `vote_needed`、`vote_hours`。介紹網站小鎮手冊加一條說明（`/api/guide` 的 `town.vote_needed`、`vote_hours`）。降版：暫停中、已經不在運轉的建築從降版時開始停工倒數，刪除 pause／resume 動態與 `town_votes`。測試：`TestPause`、`TestTownVotePause`、`TestTownVoteSmallGroup`。
  - **有品質的作物可以加工**：手動加工（`StartCraft` → `startOrder`）改用 `craftStockAll`／`removeCraftStockAll`：先扣普通品質（依 `CraftMutations` 順序），不夠時才依優良 → 稀有 → 傳說補，訊息會說用了幾個有品質的；加工品不分品質，取消訂單照舊退回普通品質。加工頁的可做份數也算有品質的。**自動加工機、商隊、自動販售機的「保留可加工的」仍只算普通品質**（不會自動用掉有品質的作物）。面板加工頁與介紹網站加工手冊的說明一起改。
  - **合作訂單本來就收有品質的作物**（2026-12-06 起，同 NPC 訂單：先交品質最低的，報酬與貢獻照基準售價），這次只補測試 `TestGroupOrderQualityCrops`。
  - 介紹網站小鎮手冊：建築加上種子實驗室、加成表多一欄、維護改成共用基金的說明、費率說明含種子實驗室與附帶效果（`/api/guide` 的 `town.levels[].seedlab`、`town.seedlab`、`seedlab_cross_pct`、`seedlab_time_per_level`）；英文一起補。管理網站「群組小鎮」設定卡片多種子實驗室與兩個新欄位。
  - 測試：`TestRollCopies`、`TestExpansions`／`TestDefaults`（20 級、舊快照補價格）、`TestSeedLibraryAndLabSlotExpansion`（20 級）、`TestCraftUsesQualityIngredients`、`TestGroupOrderQualityCrops`、`TestCraftUsesGiantCrops`／`TestCraftUsesCrystalCrops`（可做份數含有品質的）、`TestSharedFund`、`TestSeedLabEffect`、`TestLifecycle`、`TestCosts`（新的維護費）、`TestDefaultsValid`（舊快照補預設值）、`TestTownSharedFund`、`TestTownSeedLabBuff`、`TestTownUpkeepAutopayStall`、`TestTownAdminMonitorAndAdjust`、`TestTownAssets`／`TestTownPNG`；Migration 0059 用實際資料跑過升級（基金加總、自動捐款合併）、降級（基金搬回第一棟蓋好的建築、`fund` 改記成 `market`、刪除種子實驗室）、再升級；Migration 0060 跑過升級、降級（CHECK 改回 0–10）、再升級；Migration 0061 用一棟暫停中的建築跑過降級（改成停工倒數、刪除 pause 動態）、再升級。完整測試通過（`TestFightNoTimeoutAndGiveUp` 偶發失敗，和這次無關，單獨重跑通過）。
- **2026-12-21（使用者要求，Go 版新增，移植包 `farmgo-main_移植包_20261221.zip`）釣魚深化（第 1～11 批）＋第二隻世界 Boss「遠古泰坦」**：需要 **Migration 0062～0065**（`migrations/versions/`；`db.AlembicHead` 改成 0065；**正式環境要先升級資料庫，Go 版才會通過啟動檢查**）。設計、數值與使用者確認過的決定都在 [`釣魚深化_流程圖.md`](釣魚深化_流程圖.md)（v11）。移植包以 565bb09 為基底，新增 47 個、修改 56 個檔案，沒有刪除；包裡的檔案是 CRLF，套用時改成 LF（`gofmt -l` 才會沒有輸出）。
  - **Migration 0062 遠古泰坦**：第二個全服世界 Boss 排程，出現時間複製深淵魔龍的排程（正式環境每 2 天 21:00、3 小時），HP 45,000、補給目標 ×2.5（約 20 人才打得倒），獎勵以稀有素材為主，擊敗時前 3 名得稱號「泰坦終結者」。兩隻同時出現時面板可以「🔀 切換世界 Boss」，捐獻上限、排行、領獎每場分開。降版：結束進行中那場並刪除排程（活動紀錄保留）。
  - **Migration 0063 四個釣點、100 種魚**：`fish_types.spot`（0 小溪、1 海岸、2 外海、3 深海），原本 45 種魚依棲地換釣點、重訂價格，所有魚價 ×1.3；新增 55 種魚。原本要用深海誘餌的 6 種魚改成只在外海／深海出現。已經釣到還沒賣的魚價格不變。降版只刪沒有玩家持有、沒有釣魚紀錄的新魚。
  - **Migration 0064 魚的習性與假餌**：`fish_types` 多 `temper`（個性／拉扯招式）、`layer`（水層）、`predator`（掠食魚）、`bite`（咬法）、`tide`（海岸的漲退潮）；新增路亞假餌、鐵板假餌（可以重複使用，斷線、魚逃走才掉 1 個）。
  - **Migration 0065 新釣具與高級魚餌漲價**：🪢 鈦合金魚線（15,000、Lv.10）、🎣 深海魚竿（50,000、Lv.12）；深海誘餌 40 → 50、龍涎香餌 120 → 150（只改還是原價的）。
  - **玩法**（`game/boat`、`game/fishing/habits.go`、`methods.go`、`game/autofish/modules.go`；服務 `services/boat*.go`、`fishing_habits.go`、`fishing_quests.go`、`autofish_modules.go`、`fishing_economy.go`；面板 `bot/pages_boat.go`、`pages_quests.go`、`pages_fishhelp.go`、`pages_autofisher.go`）：漁船 5 級（🛶 舢舨＝海岸，農場 Lv.8；其他船 Lv.10～14）、外海／深海出航（每次 30 分鐘、每天最多 2 次）、每出航 10 次保養一次、船上道具、隨機事件、自動釣魚機組件；浮標判讀、魚的招式、巨物、浮釣／底釣／路亞、抄網收尾、海岸潮汐；漁會委託（買船後每天 3 個，新手先做教學委託）、圖鑑分釣點與線索、新手前 20 條逐步開放；週末釣魚大賽輪流換釣點（2026-12-26 起）。釣魚中心、拉扯、結算畫面精簡，規則與個人紀錄移到新頁「❓ 說明」。
  - **管理網站「📊 釣魚經濟」分頁**（只有登入的管理員看得到）：圖表用 ECharts 5.6.0（Apache 2.0），檔案放在 `web/static/monitor/vendor/echarts.min.js`，不連外部網路。出航費、保養費記在交易紀錄的 `item_code`（`fishing_trip`、`boat_service`）分開統計；上線前的交易沒有這個標記，事件金幣算進賣魚、出航費算進釣具魚餌。
  - **網站**：介紹網站字型 CSS 改成一個範圍（136 KB → 34 KB）、背景星空沒捲動時降到每秒 30 張；管理網站打開時不再重複要同一批資料（10 個請求 → 5 個）。英文翻譯一起補上（`i18n/en.text.json`、`i18n/site/en.json`）。
  - **正式環境（移植包作者 2026-12-21 唯讀檢查）**：沒有存過魚塘、漁船設定快照，新預設值上線就生效。
  - 測試：`go vet`、`gofmt -l` 沒有問題，完整測試（`go test -p 1 ./...`，接測試資料庫）88 個套件全部通過；Migration 0062～0065 在 `farmgm_test` 跑過升級、降級到 0061、再升級，`farmgm_play` 也升到 0065。
  - **2026-12-21 上線（Migration 0065）**：正式環境的深海誘餌、龍涎香餌以前在管理網站改成 20、40 金，0065 只改還是原價的，所以價格沒有變（更新日誌誤寫成 40 → 50、120 → 150）。
- **2026-12-21（使用者回報、要求，Go 版新增，不用 Migration）釣魚中心的釣點選單被擠掉；釣具商店可以賣掉不要的釣具**：
  - **修正**：釣魚深化後釣魚中心第 0 列放了 6 個按鈕（開始、魚簍、圖鑑、魚塘、漁船、委託），多出來的往後擠，週末大賽時第 1 列也滿，有可以更換的裝備時「切換釣點、釣法」選單就放不下而被略過（`Panel.add` 的「放不下，已略過」）。改成第 0 列開始釣魚、魚簍、圖鑑、漁船、委託；第 1 列釣具商店、魚塘、釣魚機、排行榜、回總覽；第 2 列更換裝備；第 3 列切換釣點與釣法；第 4 列出航（最多 2 個）、釣魚大賽、說明。測試：`TestFishingCenterKeepsSpotSelectWithEquipSelect`（舊版面會失敗）。
  - **賣掉不要的釣具**（`FishingService.SellFishingGear`、`GearSellValue`，`fishing.GearSellPct` = 50）：過渡用的魚竿、魚線和剩下的魚餌太多，更換裝備的選單很擠。釣具商店第 1 列（沒有選要買的商品時）多「💰 賣掉不要的釣具…」選單，列出持有、沒有裝備中的釣具；選了以後同一列換成「確認賣掉（+N 金）」與「取消」（`p.confirm = "sell_gear:代碼"`，`bot.sellGearRow`）。魚竿、魚線賣 1 個，魚餌、假餌一次賣掉全部；拿回目前商店價格的 50%（無條件捨去），刪除 `farm_fishing_gear` 那一列（之後可以再買）。裝備中的不能賣（「%s正在裝備中，不能賣掉；先換上別的%s。」）。交易紀錄沿用 `fishing_buy`、金幣為正（釣魚經濟儀表板算成釣具支出的退款）。英文翻譯一起補上。測試：`TestSellFishingGear`、`TestFishShopSellUnwantedGear`；完整測試 88 個套件全部通過。
- **2026-12-21（使用者要求，Go 版新增，不用 Migration）群組小鎮建造費改看成員的平均收入，每棟合計約 1,000 萬**：
  - **新算法**：建造費的基準從群組作物銷售額 S 改成 **B = 主群組成員昨天（台灣日期）的平均淨賺金幣**（`farm_daily_stats.net_gold`，負的、沒有紀錄的成員算 0，無條件捨去；`townrepo.MemberIncome`、管理網站列表用 `AllMemberIncome`）。B 每天更新、不存資料庫（`town.Building.BuildBase`，服務層的 `townBase.buildBase`／`setBuild` 在讀取建築的每條路徑填入，同一筆交易只查一次）。建造費 = max(最低建造費 × 1.5^(n−1), B × 建造費率 × 1.5^(n−1))，建造費率預設五棟都改成 **9441**（萬分比；Lv.1～10 合計 ≈ B × 107），以正式環境昨天收入最高的群組（B 約 9.4 萬）來說每棟合計約 1,000 萬；沒有收入的群組全部用最低建造費（合計 566,650）。種子實驗室的合計上限 1,000 萬照舊。**維護費不變**，照樣看 S（每週一結算）。已經鎖定的目標維持到鎖定期限，期限到了依新的 B 重鎖。
  - **畫面**：小鎮頁的費用基準改成兩行（建造費基準 B、維護費基準 S）；管理網站小鎮列表與詳細多「建造費基準 B」，設定的建造費率標籤與說明改成 B；介紹網站手冊的「費用基準」、建造費公式與費率改寫（`/api/guide` 的 `town.build_days`、`town.min_total`），中英文同步。
  - **已經捐的錢依新價格重算**（使用者決定「蓋好的也按新價算」，`AdminService.RepriceTownBuilds`，`services/town_reprice.go`；新工具 `cmd/farmgm-tool town-reprice [-apply]`，不加 `-apply` 只試算）：每棟建築「所有升級捐款 − 目前募集進度」和新價格 Lv.1～最高曾到達的等級（看 `town_logs` 的 built／upgrade，停工降級前付的不算多付）合計比較，多付的依每人捐款比例退回（`town.Split`，交易 `town_donate` 金幣為正），付太少的不補收、不降級；募集中的進度保留，目標改成新價格重新鎖定，進度夠就直接升級（剩下的留給下一級）。整個調整一筆交易，寫 `admin_actions`（`town_reprice`），已經執行過就拒絕。
  - 測試：`TestCosts`、`TestLifecycle`、`TestTargetRelock`、`TestBuildCostCap` 改成 B 的數值；新增 `TestTownBuildBaseFromMemberIncome`、`TestRepriceTownBuilds`。
  - **2026-12-21 正式環境已執行**（部署前備份 `/opt/backup/pre_town_reprice_20261221_1410.dump`，報表存在 `/opt/backup/town_reprice_applied_20261221.json`）：先試算給使用者確認（使用者選「每棟分開算」，不和同群組少付的建築互抵），再 `-apply`。共退回 1,071,854 金給 16 座農場；募集中的目標改成新價格，收入是 0 的群組 4911 用募集進度把市集、風車升到 Lv.6，5514 市集升到 Lv.4。
- **2026-12-21（使用者要求，不用 Migration）群組小鎮維護費再降 40%**：`town` 預設值的維護費倍率 `upkeep_scale_pct` 67 → 40（套在全部維護費上，含最低維護費；市集約加成多賺的 12%、風車 8%、其他 6%，最低維護費 Lv.1 503 → 300）。維護基金上限（2 次維護費）跟著降，已經存超過的基金保留、照樣每次扣新的維護費。正式環境沒有存過 `town` 設定快照，改預設值就會生效。介紹網站讀取失敗時的預設文字與英文一起改。測試：`TestCosts`、`TestLifecycle`、`TestTownUpkeepAutopayStall`、`TestTownSharedFund`、`TestTownVotePause`、`TestTownPanel` 的數值改成新的維護費。
- **2026-12-22（使用者要求「有可以改得更好的都可以改」，移植包 `farmgo-main_移植包_20261222.zip`，不用 Migration，2026-12-22 上線）整體優化：速度、面板、說明與網站**：
  - **減少查詢**：逐項查庫存的地方改成一次查完（`inventory.Stacks`／`Quantities`：加工、建造、售價表、機器、防守、商隊、NPC 訂單、種子實驗室、學院、道具效果、市集賣場）。4 台自動機器都有時，每頁的查詢數：加工 364 → 20、建造 363 → 19、加工品售價 355 → 11、機器 370 → 12、防守 57 → 16、總覽 33 → 22（本機測試資料庫，改動前後同樣條件各量一次）。`machinesHaveWork` 先用一條查詢判斷機器有沒有事做，沒事就不鎖農場。
  - **「互動失敗」（10062）**：`ui.DeferEarly` 在換頁、操作一開始就先在背景回應 Discord，不等資料讀完。
  - **圖片**：自己的農田圖與建築畫面改成和參觀共用快取（`FarmPNGForVisit`、`YardPNGCached`，合計最多 512 張）；重畫也變快（32 格主題農田 60 → 26 ms、16 格 23 → 11 ms），輸出像素完全相同。
  - **面板**：總覽可以直接「全部餵食」；「一鍵收齊」包含長好的菇床（在收成農田之前收）；連續 3 格以上相同的土地合成一行；加工頁依賺賠排序，選單寫出 %；過期的輸入視窗會說明沒有執行；`/help` 與說明頁補上缺少的玩法，並依語言翻譯。
  - **自動加工機「賠錢時暫停」**（新設定，預設關閉）：成品比原料直接賣還便宜的那一期不開單，換價後自動繼續。存在 `farm_tools.settings` 的 `skip_loss`。
  - **英文**：補上操作紀錄、寵物效果等翻譯；`i18n.Fallback` 先比對整行，已經有翻譯的句子不會再被短樣板拆成中英混雜。
  - **網站**：前端檔案支援 gzip（`internal/staticgz`；監控網站第一次載入 1.58 MB → 0.48 MB、介紹網站首頁 297 KB → 87 KB）。介紹網站的手冊新增每日天氣、蜂箱、NPC 訂單與合作訂單、藏寶圖、送禮互助與伺服器委託、農會與拍賣 6 篇（固定數值由 `TestStaticGuideNumbersMatchRules` 核對），漁船歸回釣魚分類，修正「重點整理」的粗體字被拆成多欄、英文標籤壓到內文。
  - 測試：新增 `TestIdleMachinesDoNotLock`、`TestAutoProcessorSkipsLoss`、`TestListPagesDoNotQueryPerItem`、`TestDeferEarlyRunsInBackground`、`TestOverviewFeedAndCollectEverything`、`TestPlotLinesMergeSameRuns`、`TestCraftListsBestProfitFirst`、`TestYardPNGCached`、`TestAlphaCompositeMatchesFormula`、`TestServe`（staticgz）、`TestStaticGuideNumbersMatchRules`。
- **2026-12-22（使用者要求，移植包 `farmgo-main_移植包_20261222_2.zip`，已含同一天的 `farmgo-main_移植包_20261222.zip`，不用 Migration，2026-12-22 上線）道具與機器互相衝突的修正、面板精簡**：
  - **自動販售機 × 自動加工機**：加工機設定的配方用得到的普通品質作物先留在倉庫，留到每條生產線各一張滿單為止，超過的照賣（`processorCaps`、`keepForProcessor`）。加工機停用、沒蓋設施、賠錢暫停中，或那種作物的保留條件設成「不保留」時照舊全部賣掉。
  - **自動收割機 × 豐收祭**：學院種植路線新增「留給豐收祭」開關（存在學院那一列的 `settings`，預設關閉）；豐收祭可以發動時成熟的作物留在田裡，乾枯的照收，發動後自動恢復（`SetFeastHold`、`feastHolding`）。
  - **自動加工機自動領取 × 時間管理**：每天第一次領取加工品就送沙漏，機器先領走也算（原本只算手動領取，用機器的人拿不到）。
  - **自動收割機 × 地下菇房**：農田被機器收空時，菇床照剛收走的作物長菇（`rememberCrops`、`cellarCrops`；菇房 `settings` 的 `last_crops`）；種了新的就看新的。
  - **自動釣魚機 × 手動裝備的魚餌**：釣魚機頁可以指定專用魚餌（`SetAutoFishBait`，`settings` 的 `bait`，預設跟著裝備），不會吃掉手動裝的貴魚餌；裝假餌而停住時會說明原因。身上只有假餌、沒有魚餌可以選時，會提示先到釣具商店買。
  - **海鷗指路 × 幸運浮標／大漁汛**：同一竿已經有更好的效果時，海鷗指路留到之後的竿。
  - **大浪 × 假餌**：假餌最多沖走 1 個（原本 5 個，鐵板假餌一個 3,000 金）。
  - **灑水器 × 限時生長活動**：灑水器和真的晴天一樣算進活動加成的上限，陰雨天不會比晴天更快。
  - **顯示和實際不一致**：雨衣稻草人擋下暴風時寫成防守設施；菇床的稀有菇機率沒算香包、細雨、菌絲作物；釣魚機率表沒算漲潮、魚群、大漁汛；收成估價沒算市集加成。增益道具頁多了「今天適不適合用」的提示。
  - **面板精簡**：約 40 頁。一個項目一到兩行、選單或按鈕已經有的資訊不在內文重複、同類或同狀態合成一行、說明在選了項目後才顯示；限時提示與狀態仍在最下面。用同一個測試帳號比較，全部頁面的字數（含選單）少約 16%，圖鑑 −84%、加工 −63%、價目表 −57%、動物與加工售價表 −43%、防守 −40%。道具與機器的說明也縮短，介紹網站的手冊同步更新。
  - 測試：新增 `services/conflicts_test.go`（11 個）、`TestFloatKeepsGull`、`TestFeastHoldButton`、`TestAutoFisherBaitMenu`；面板文字改變的既有測試更新了期待的文字。
- **2026-12-22（使用者要求，移植包 `farmgo-main_移植包_20261222_3.zip`，不用 Migration，2026-12-22 上線）總品質機率、手機按鈕、農田合併、各玩法小問題**：
  - **釣魚中心**：主頁魚簍那一行下面放回「🎲 總品質機率」（12/21 精簡時被拿掉），數值和實際擲骰用同一套計算（`chanceText`）。
  - **手機按鈕不再被截成「開始釣…」**：新增 `internal/bot/layout.go`。Discord 的按鈕等寬不換行，這裡估算每顆的寬度（中文字 14、其他 8、emoji 20，一列以 300 為目標），太寬就拆成幾列；5 列放不下時換短標籤（`btn.short`）或把少用的按鈕收進選單（`btn.fold`、`p.foldHolder`）。「更多功能」切到「總覽：完整版」時照舊一列最多 5 顆。寬度是估算值，官方沒有公布手機的截斷規則。
  - **農田合併**：相鄰的土地只要作物、品質、突變、狀態相同就合成一行（2 格也合併），成熟時間、可收成數量不同時寫成範圍，施肥寫幾格（`samePlot`、`plotRun`）。原本連成熟時間、數量、施肥都要相同而且滿 3 格才合併，同品質的田常常只有一部分合成一行。
  - **面板操作帶入語言**：27 處操作（買種子、販售、探險、釣魚、偷菜…）原本沒帶面板語言，英文介面會出現中文回應。
  - **失敗卻顯示成功**：背包滿時「收集全部」顯示「✅ 收集 0 隻」；「一鍵收齊」成功與失敗混在一起，現在成功在前、⚠️ 在後，全部失敗就當成失敗。
  - **按了才說不行**：拍賣自訂出價先檢查最低價與金幣；防守商店不列已買滿的設施；產品還沒收集的動物選了放生會直接說；金幣不夠時停用建造畜舍；世界 Boss 的漁獲選單先略過已捐到上限的魚。
  - **文字錯誤**：沒有擺攤費時不再說「擺攤費不退」；群組訂單指定數量交貨不再誤說「只差 N 個」；買 1 隻動物寫「編號 5」不寫「5–5」；玩家名稱裡的 `*`、`_` 不再弄亂排行榜與日報的粗體。
  - **釣魚大賽**：參加的人超過一頁時，每一頁都看得到自己的名次。
  - **英文**：3 個樣板的參數順序錯（顯示 `%!d(string=…)`）；翻譯後超過 Discord 上限時整頁送不出去；短樣板把「農場升級」「金針菇」拆開；補約 80 句。
  - 測試：新增 `panel_phone_test.go`、`TestPlotLinesMergeSameQuality`、`TestCollectAllWithFullBackpack`、`TestFishingCupBoardMineOnEveryPage`、`TestFallbackKeepsWordsWhole`、`TestLocalizeEmbedKeepsLimits`，並擴充拍賣、防守、買動物、群組訂單、市集的測試。

- **2026-12-22（使用者要求，移植包 `farmgo-main_移植包_20261222_4.zip`，不用 Migration，2026-12-22 上線）「更多功能」選單依使用量排列、合併入口**：
  - 使用量是正式環境唯讀查詢（最近 7 天，同一人同一天算 1 人次）：山洞 352、加工 264、釣魚 258、NPC 訂單＋合作訂單＋藏寶圖 235、實驗室 233、偷菜＋防守 196、學院 164、成就 120、互助＋按讚 107、小鎮 59、任務 57、市集＋借花粉 57、Boss＋競賽 42。只看不操作的頁面（排行榜、紀錄、價格、群組、提醒）資料庫沒有紀錄。
  - 功能入口 22 → 15 個（加上語言、總覽模式共 17 個選項，上限 25）。併走的 7 個：藏寶圖→NPC 訂單、防守→偷菜、參觀農場→送禮互助（還沒選玩家時）、群組→任務競賽、動物競賽→世界Boss、紀錄→排行榜、作物價格→販售；兩邊的頁面都有按鈕互通。
  - 總覽「完整版」最近用過的不到 3 個時，用選單前幾項補滿（Bot 重新啟動後也有捷徑）；精簡版沒有空位，不補。
  - 說明頁、介紹網站的路徑與英文同步。測試：`TestMoreMenuMergedPagesReachable`。

- **2026-12-22（使用者要求，Go 版新增，移植包 `farmgo-main_移植包_20261222_4.zip`，已含 `_2`、`_3` 兩包，**Migration 0066、0067**，2026-12-22 上線）大鍋菜與組隊出航**：
  - **🍲 大鍋菜（Migration 0066：`group_pots`、`group_pot_contribs`）**：設計見 `大鍋菜_流程圖.md`。規則 `internal/game/stewpot`、服務 `internal/services/stewpot.go`、畫面 `pages_stewpot.go`（群組小鎮頁的按鈕，不佔「更多功能」）。增益存在 `farm_effects`，接到收成、探險（含古代遺跡）、加工、釣魚。設定鍵 `stew_pot`。
  - **⛵ 組隊出航（Migration 0067：`fishing_parties`、`fishing_party_members`、`farm_fish.party_id`、交易類型 `crew_share`）**：設計見 `組隊出航_流程圖.md`。規則 `internal/game/boat/party.go`、服務 `internal/services/party.go`、畫面 `pages_sail.go`。`InBasket` 加上「不在魚艙」，販售、魚塘、世界 Boss、委託都不會動到魚艙的魚。招募卡按鈕用固定代碼（`farmgm:party:`），Bot 重新啟動後仍然有效。
  - **鎖定順序**：農場（編號小到大）→ 隊伍。結算要鎖其他人的農場，所以在面板讀頁面的共用交易之前先做（`prepareWith`、`SettleMyParty`）；沒人開面板時由背景工作結算（`SettleFishingParties`）。
  - **🎫 出航券**（`ticket_offshore`、`ticket_abyss`）：沒有任何取得管道，只能由管理網站「調整背包」發。
  - **管理網站**：「新功能設定」新增大鍋菜卡片，漁船卡片新增組隊與魚艙欄位。順便修正舊問題：漁船設定從沒改過時，事件、委託等 55 個欄位在卡片上是空白、存不了（`fullDefaults`）。
  - **介紹網站**：新增大鍋菜一篇，漁船篇新增「組隊出航」並更新出航入口；中英文都有。
  - **收入模擬**：`TestCrewIncomeSimulation`、`TestStewIncomeSimulation`（`FARMGM_INCOME_SIM=1` 才跑），結果寫在兩份設計文件。
  - 降回 0066 前要先把還沒結算的隊伍結算完。
  - **正式環境（2026-12-22 晚上）**：移植包的基準早於「漁船 Lv.1 降到 50,000」，README、本說明、`boat.go`、`index.html` 以三方合併套用（保留 50,000 與 `boat-refund`）。部署前備份 `/opt/backup/pre_0067_20261222.dump`（24 MB），舊映像標成 `farmgm-go:pre-0067`，Bot 日誌存在 `/opt/backup/botlog_pre_0067_20261222.txt`；Migration 0065 → 0067 正常，Bot、管理網站、介紹網站上線後都健康，已發更新日誌。出航券還沒有發。
  - 測試：`go vet`、`gofmt -l` 沒有問題；完整測試（`-short`，接測試資料庫，拆 6 份平行跑）全部通過。還沒在真實 Discord 上操作過。

- **2026-12-22 晚上（使用者要求，不用 Migration）上線後的三個調整**：
  - **有出航券就顯示「⛵ 出航」**：原本只有專業漁船、或農場等級夠上別人的船（外海 Lv.12）才顯示，持有出航券但等級不夠的人找不到入口。規則不變（使用者決定）：出航頁照樣寫出等級不夠的原因，釣魚中心最下面提示「農場等級到了就能當船長」（`FishingOverview.TicketOnly`）。
  - **大鍋菜份量減半**：`stew_pot` 預設值每人 800 → 400、每人每鍋上限 1,600 → 800、盛一碗 300 → 150（新手 100 → 50）。正式環境沒有存過 `stew_pot` 設定快照，改預設值就會生效；上線時已經在煮的那一鍋（群組 2068，每格目標 2,200）使用者決定不改，下一鍋才套用（每人上限 800 立即生效）。介紹網站的預設值、`大鍋菜_流程圖.md` 一起改。
  - **🔄 重新整理**：總覽的「重新整理」在手機排列時會縮成只有圖示、或收進「📂」選單，使用者以為不見了；改成一律顯示完整按鈕。農田頁也新增「🔄 重新整理」（第 2 列還有空位時才放，不把作物篩選擠掉）。
  - **📦 共用魚艙升級搬到漁船頁**（使用者反映釣具商店看不到）：原本只在釣具商店、而且農場 Lv.12 才出現。改放在「🚤 漁船」頁（第 5 列按鈕，`holdSection`、`BoatView.HoldLevel`），等級不夠時照樣顯示、按鈕停用並寫出需要的農場等級；釣具商店拿掉這一段（`FishingShop` 的 `HoldOpen`、`HoldLevel` 移除）。組隊頁、說明頁、介紹網站的「到釣具商店升級」一起改成漁船頁。
  - **組隊出航放寬（使用者要求）**：船員的農場等級門檻比船長、單人出航低 2 級（`boat.CrewLevelCut`；`CrewFarmLevel` 外海 Lv.10、深海 Lv.12，船長與魚艙用 `CaptainFarmLevel` 不變）。上船改看群組成員：主群組就是船的群組，或是 `group_members` 裡的成員（`inPartyGroup`；出航頁也列出這些群組招募中的船）。船員不看自己漁船的整備冷卻（`CrewError` 的 `captain` 參數、`tripCheck`），每天 2 次照算，出發後重新開始冷卻。測試：`TestPartyGroupMemberAndCooldown`、`TestCrewErrorAndDepartParty`。
  - **農田頁 🔄 重新整理固定顯示**（使用者反映被擠掉）：原本只在第 2 列有空位才放，空地、特殊種子兩個選單、5 顆操作按鈕、5 顆頁面按鈕同時出現時 5 列都滿。使用者決定把「🎨 庭院擺設」從農田頁搬到總覽「🧭 更多功能」（選單最後一項，共 18 項），🔄 固定放在農田頁最下面一列。介紹網站的路徑同步改。
- **2026-12-23（使用者要求，不用 Migration）加速沙漏不能用在農作物上、生長加速改成兩組相乘**：
  - **起因**：12/23 台灣時間 00:00 起，3 座農場賣沉睡巨瓜、夢境巨瓜賺了約 1.5 億金幣（前一天全服收入約 1,200 萬）。溫室 25%＋生長基因 24%＋活動類（及時雨 20%、灑水器 10%、委託增益、風車 Lv.9）相加超過 100%，48 小時的作物只剩最短的 60 秒；種子則用沙漏加速育苗補足。
  - **生長加速改成兩組相乘**（`growBoosts.seconds`；早上先上線過「全部合計最多 75%」，同一天使用者決定改成相乘，讓疊滿的玩家升級仍然有用）：永久的（溫室＋生長基因＋風車，上限 75% `balance.MaxPermanentGrowPct`）相加，臨時的（天氣、限時活動、灑水器、委託增益，上限 75%）相加，兩組相乘。沉睡巨瓜全滿（不含蚯蚓）：平常 13.9 小時、及時雨 10.6 小時。蚯蚓、快速生長突變另計。之後澆水的作物才套用。
  - **⏳ 加速沙漏**：種子實驗室的研究槽（雜交、突變研究、育苗）不能再用，只剩地下菇房與農業學院；實驗室頁拿掉選單，舊面板送出時說明原因、不扣沙漏。
  - 測試：`TestGrowBoostsMultiply`，更新 `TestHourglassOnLabAndCellar`、`TestHourglassAndLabExpansionPanel`。
- **2026-12-23（使用者要求，不用 Migration）快速生長突變先扣 2 小時、再乘加速**：`genetics.GrowSeconds` 原本所有加速乘完才扣 2 小時，加速疊滿時 8 小時（及時雨 10 小時）以下的作物都只剩 60 秒。改成先從基本時間扣，再乘蚯蚓、永久、臨時加速；8 小時的作物疊滿約 1 小時 28 分（及時雨 1 小時 7 分），沒有任何加速時和原本一樣，基本 2 小時以下的仍是 1 分鐘。之後澆水的作物才套用。說明文字改成「基本生長時間減少 2 小時」（遊戲、管理網站、介紹網站與英文翻譯）。測試：`TestGeneticsEventFormulas`。移植包 `farmgo-main_移植包_20261223.zip`（基準 `95371c6`）。**正式環境 2026-12-23 12:26 已上線**：在 `/opt/fmgonew` 以外的暫存資料夾套修補檔建置，部署前備份 `/opt/backup/pre_deploy_20261223_3.dump`、舊映像 `farmgm-go:pre-20261223-3`；`/opt/fmgonew` 沒有改，源專案推上 GitHub 後要 `git pull`，否則從那裡重建會變回舊算法。
- **2026-12-23（使用者決定，不用 Migration）生長加速出錯的回收工具**：`AdminService.ClawbackGrowthExcess`（`services/growth_clawback.go`），由 `cmd/farmgm-tool growth-clawback [-notice 時間] [-apply]` 執行，不加 `-apply` 只試算。對象是農場 112、116、117：退回 12/23 當天擴建的土地（農場等級跟著降，因為擴建一格等級 +1）與學院研究（金幣、素材退還，土地上的作物退還種子）；超過前 7 天最好一天的販售用負的 `sell` 扣回，每日統計（排行榜、小鎮建造費）一起修正；多賺的部分留 10%（`admin_adjust`），當天買的其他東西都保留（正的 `buy_item` 抵銷）。給了 `-notice` 時，通知之後的花費玩家自己負擔。只能在 12/23（台灣時間）執行、只能執行一次（`admin_actions` 的 `growth_clawback_20261223`）。測試：`TestClawbackGrowthExcess`。
- **2026-12-23（使用者要求，Migration 0068）各品質都能加工、貨單看價值、出航 3 次、沙漏無上限、NPC 訂單給釣魚機零件**：
  - **加工品的品質**（`services/craftquality.go`）：作物和用作物做的加工品有品質，成品的品質等於開單時選的品質（`StartCraftQuality`，選單值「配方|品質」），售價乘 `QualityPricePct`。有品質的原料用該品質以上的（先扣低的）；動物產品、菇類、蜂蜜沒有品質。取消退回、學院的多給與退原料都是訂單的品質。`craft_orders.quality` 預設 normal，舊訂單不變。背包、販售（`SellGoodsQuality`）、市集參考價、世界 Boss 捐獻積分、管理網站調整背包都支援有品質的加工品；商隊仍只載普通品質。自動加工機預設只用普通品質，機器頁可以改成「各品質都做」（`use_quality`，每種品質各自湊，不會拿更好的補），自動販售機留給加工機的上限也跟著分品質算。
  - **貨單看價值**：NPC 訂單與群組合作訂單的 `qty` 改成「以普通品質計的數量」，內部以百分之一個普通品質計（普通 100、優良 120、稀有 150、傳說 200），已經產生的訂單直接沿用。先交品質最低的，最後一個可能超過一點。NPC 報酬不變；合作訂單的報酬與貢獻依交出的價值計（`Line.Points`，之前交的以普通品質計）。
  - **NPC 訂單給釣魚機零件**（`autofish.OrderParts`）：每張 80% 機率給 4～6 個同一種零件，只給沒裝的組件還缺的，缺越多越容易給。全部共 109 個，模擬平均 28.8 張收齊，一天 4 張約 7.2 天。三個數字在管理網站「自動釣魚機」卡片（`order_part_pct／min／max`）。
  - **每天最多出航 2 → 3 次**；**加速沙漏的逐次加價沒有 300%（1,500 金）上限**（`daily_price.uncapped`，其他消耗品照舊最多 3 倍）；**沙漏恢復可以用在種子實驗室**（雜交、突變研究、育苗）；**「作物價格」放回「更多功能」**（12/22 移到販售頁，販售頁的按鈕保留）。
  - 測試：`craftquality_test.go`、`orderparts_test.go`、`panel_craftquality_test.go`，Migration 升降版都實際跑過。
  - 2026-12-23 晚上已部署正式環境（Migration 0068，部署前備份 `/opt/backup/pre_0068_20261223.dump`，舊映像 `farmgm-go:pre-0068`）並發更新日誌。
- **2026-12-24（使用者要求，不用 Migration）市集分類、委託與訂單顯示、偷菜手套、蜂箱、釣魚機外海、第二塊農田防守**：
  - **市集特殊種子分類**（`services/market.go`）：是不是同一種只看基因與突變，不再依世代分開。
  - **雜交作物的菇**（`mushroom.go`）：雜交作物也分成穀物、蔬菜、水果三類養分，不再全部長香菇。`mushroom` 在正式環境有存過設定，程式直接補上沒列在設定裡的雜交作物。
  - **訂單顯示在相關頁面**（`services/orderhints.go` 新增）：NPC 訂單與合作訂單要的作物列在農田頁、加工品（含菇與動物產物）列在加工頁，附「交訂單」按鈕；沒開過訂單頁的玩家不會因此產生訂單。釣魚委託列在釣魚中心與釣完的結算畫面。
  - **釣魚委託**：寫出 📍 在哪裡釣（`FishQuestView.Where`）；有漁船後不再出小溪的魚（`boat.questSpot`：一半出最遠的釣點，一半從海岸到最遠的釣點隨機）。
  - **釣魚畫面**：拿掉 📏 距離那一行，魚快逃走（距離 80% 以上）才提醒；「放棄」預設要按兩次確認，每個人可以在釣魚中心用「放棄要確認：開／關」切換（`services/fishing_prefs.go` 新增，存在 `farm_tools` 的 `fishing_prefs`，不用 Migration；第一次按由 `AskGiveUpFishing` 依設定決定要不要直接放棄）。逃走的規則不變。
  - **連竿**：關掉視窗、放著沒理、Bot 重啟都不會斷；`streak_idle` 預設 10 分鐘 → 0（不限）。沒接到、斷線、逃走、脫鉤、自己放棄、換釣點照樣歸零。
  - **傳說扒手手套**：每天最多偷 3 家、每家最多 6 格（被擋下也算一次）；同一位玩家當天被手套偷成功過，其他人就不能再偷他，否則維持每天最多 3 個人偷（`balance.GloveFarmsPerDay`、`GlovePlotsPerFarm`、`repositories/steals`）。
  - **蜂箱**（`game/beehive`、`game/upgrades`）：周圍 8 格、蜂箱放好以後才種的作物收成 +8／10／13／16／20%（兩個蜂箱取高的）；每 12 小時產 3～7 罐、最多存 15～35 罐（原本固定 2 罐、10 罐）。搬家後原本種著的作物不算。新設定 `beehive_yield_pct`、`beehive_honey_step`、`beehive_cap_step`。
  - **釣魚機導航模組 II**（`autofish.SpotInterval`）：外海原本固定 15 分鐘 1 條、不吃加速；改成沒加速 10 分鐘，照加速等級同比例縮短（8 分鐘、滿級 6 分鐘）。以正式環境的魚價模擬（深海誘餌、每條平均約 1,615～1,660 金）：滿級＋冷藏模組一天 240 條、約 29～30 萬金幣；沒有冷藏約 23 萬。
  - **寵物零食、幸運香包**：有品質的也能使用（`services/boosts.go`）。
  - **保險扣**：只救史詩、傳說魚（`boat.RescueRarities`），普通、稀有魚不會用掉。
  - **出航跑馬燈**：也顯示自己釣到的好魚，最多 5 條。
  - **第二塊農田的防守設施**（`balance.Defenses`，只守第二塊農田）：巡夜燈籠 20,000（最多 2 個、30%、連續 4 格）、鈴鐺絆線 40,000（1 個、20%、連續 6 格）、瞭望塔 100,000（1 個、25%、整塊第二塊農田）。整體阻止機率上限照舊 60%。
  - 介紹網站、說明頁、英文一起更新；完整測試通過。
  - 2026-12-24 晚上已部署正式環境（沒有 Migration，部署前備份 `/opt/backup/pre_deploy_20261224.dump`，舊映像 `farmgm-go:pre-20261224`）並發更新日誌；當晚再部署「放棄要確認」開關（`pre_deploy_20261224b.dump`、`farmgm-go:pre-20261224b`）。
- **2026-12-25（玩家回報與使用者要求，不用 Migration）訂單提示改寫價值、合作訂單 2 種增益、豐收作物可以交訂單**：
  - **訂單提示**（`services/orderhints.go`、`bot/pages_npc.go` 的 `orderHints`）：農田頁、加工頁原本寫「還差幾個」，訂單頁寫價值，玩家以為是兩種規則。改成和訂單頁相同的算法與寫法（需要的價值、大家已交的價值、持有的個數與價值）。合作訂單有東西可以交時是 📦（原本是 ✅，看起來像已經交齊）。
  - **豐收作物**：NPC 訂單與合作訂單多收 `bountiful`（`orderMutations`），和巨型一樣只是收成數量變多、單價和普通的相同。黃金、夜光、珍稀變種照舊不收。加工沒有改（仍用 `CraftMutations`）。
  - **合作訂單增益 1 種 → 2 種**（`grouporder.BuffTiers`、`BuffCount`）：交齊後從澆水後生長 -5%、作物售價 +5%、突變率 +0.5% 給 2 種（數值不變，使用者決定），12 小時。由訂單 ID 決定，第一種和以前相同，更新時還在生效的不會不見。
  - **和委託增益疊加**：合作訂單增益改用自己的虛擬活動 ID（`grouporder.BuffEvent`，-5～-7），和委託板的同一種相加；前後兩張合作訂單的同一種只算一次。總覽的委託增益、合作訂單增益兩行都會列。
  - 上線以來（12/06～12/25）結束的 135 張合作訂單有 38 張交齊（28%），沒交齊的平均只有 2 人交貨；之後可以再看完成率決定要不要調整總量。
  - 介紹網站、英文一起更新；完整測試通過（`TestBuffTiers`、`TestOrdersAcceptMutations` 新增，`TestGroupOrder`、`TestOrderHints`、`TestOrderHintsOnPages` 擴充）。
  - 2026-12-25 09:32 已部署正式環境（沒有 Migration，部署前備份 `/opt/backup/pre_deploy_20261225.dump`，舊映像 `farmgm-go:pre-20261225`）並發更新日誌。
- **2026-12-25（使用者要求，不用 Migration）收成並重種種回特殊種子、大鍋菜與漁會交魚改看價值**：
  - **收成並重種**（`services/crops.go` 的 `replantLabSeeds`）：特殊種子種的土地原本收成後留空，改成種回種子庫裡**同作物、同突變**的特殊種子。四種基因不用相同，每一種留下合計最高的 1 顆（一樣好時留能育苗的），其他的從合計高的開始種。開放借花粉、在自動播種機-改鎖定的不種；它們就是最好的那顆時，留下的就是它。不夠的格子留空並說明，不改種一般種子或別種突變。
  - **大鍋菜**（`services/stewpot.go`）：作物、加工品的份量照品質算（優良 1.2、稀有 1.5、傳說 2 倍，原本不管品質都當普通的算），先放品質低的；豐收作物也收（`orderMutations` 多 `bountiful`，和訂單共用）。
  - **漁會交魚委託**（`boat.Quest.DeliverValue`、`DeliverTake`）：從「交 3 條」改成「交價值 X」，X = 條數 × 這種魚的最低價。每條至少算最低價，所以交滿原本的條數一定夠，不會比以前難；魚越大條、品相越好，需要的越少。領獎時從最便宜的開始收，交到夠為止。設定格式不變，已經出的委託直接適用。
  - 沒有改的：NPC 訂單、合作訂單、世界 Boss 捐獻本來就看價值；小鎮捐的是金幣；遺跡的素材沒有品質；商隊與自動加工機仍依原本的品質規則。
  - 介紹網站、說明頁、英文一起更新；新增測試 `TestHarvestAndReplantLabSeeds`、`TestStewPotCountsQuality`、`TestFishingQuestDeliverByValue`。
- **2026-12-25（使用者要求，Migration 0069）限時活動全部換新、世界 Boss 不再幾分鐘就倒**：
  - **每週輪流的 7 個活動**（10/27 用到現在）換成：週一 🧪 研究衝刺日（實驗室研究時間 -25%）、週二 🐛 蟲害警報（收成每格少 1 個、品質加成 +8%）、週三 ⚙️ 工坊趕工日（加工時間 -25%、生長時間 -10%）、週四 🐟 魚群洄游（稀有 +4%、史詩 +1.33%、傳說 +0.4%）、週五 🌕 滿月之夜（突變機率 +3%）、週六 🚚 收購車進村（售價 ×1.2）、週日 🥁 全村總動員（免澆水、收成 +20%）。只換還是原本名稱的，管理員改過的不動。
  - **活動新增三種效果**（`game_events` 的 `craft_cut_pct`、`lab_time_pct`、`fish_luck_bp`，都能在管理網站設定）：加工時間（和大鍋菜的奶油燉菜相乘，不含種子培育）、實驗室研究時間（`labTimePct`，和學院、小鎮相乘，合計最多 80%）、釣魚稀有度（`fishEffects`，和雨天相同比例；自動釣魚機看每條魚釣到的時間）。釣魚中心會顯示活動名稱。
  - **收成損失的說法**：蟲害等活動造成的寫「活動損失 N 個」，只有暴風才寫「大風颳走」。
  - **世界 Boss**：第 24、25、27、28 場只撐了 3、8、27、31 分鐘，HP 幾乎都是捐獻當下的傷害扣掉的，前線每小時的傷害沒有作用。改成捐獻當下的傷害每積分 2 → 1、前線基礎傷害提高、HP 提高：深淵魔龍 HP 15,000 → 25,000、每小時 1,500 → 4,000；遠古泰坦 HP 45,000 → 80,000、每小時 1,500 → 9,000。補給目標、物品積分、獎勵不變。
  - 用第 17～28 場的實際捐獻重播：深淵魔龍約 1～2.5 小時、遠古泰坦約 2 小時，每一場都打得倒；捐獻少兩成時，深淵魔龍 10 場有 2 場差一點，遠古泰坦仍打得倒。只加 HP 的做法不行：同樣 30,000 HP，有的場次打不倒、有的 55 分鐘就倒。
  - 已經建立、還沒開始的下一場（設定是快照）由 Migration 一起改；管理員改過數值的不動。
  - **部署順序**：`game_events` 多了欄位，舊版程式讀取會失敗，所以先建好映像，跑完 Migration 馬上重啟；要退回舊映像必須先降版到 0068。
- **2026-12-25（使用者要求，Migration 0070）玩家市集：收購單、免費小攤位、逛商品、每日官方收購**：上線 7 天只有 8 間賣場、24 筆成交（符合資格的活躍玩家 63 人），原因是要先花 10,000 開店、要一間一間點進去看、想買的人沒辦法說自己要什麼。
  - **📢 收購單**（`market_buy_orders`，服務在 `services/market_orders.go`，面板 `pages_marketorder.go`）：貼「收什麼、幾個、每個多少」，總價先扣住（交易類型 `market_order`）；別人不用開店就能交貨，打開頁面時已經選好第一張交得出來的，按一下「全部交出」就完成，馬上拿到金幣（扣 5% 手續費）。東西先放在待領取（`market_trades.pending_qty`），買家到「我的收購單」領，倉庫放不下的留著。每人 3 張、72 小時；取消、到期退回沒收到的部分（背景結算 `SettleBuyOrders`）。作物與有品質的加工品可以指定最低品質；先交品質最低的，黃金與珍稀變種不會交出去；特殊種子不能收；還沒發現的雜交作物不列在選單。
  - **額度沒有放寬**：收購單的成交也記在 `market_trades`，所以每人每天買入 600,000、同一對玩家每天 150,000、買到的東西 24 小時內不能轉賣（上架與交收購單都不行）是同一個上限。
  - **🏛️ 每日官方收購**（`market.OfficialOrders`，只由日期決定）：每天 00:00 換 3 張，一種當季作物（不含雜交）、一種加工品或動物產品（不含增益道具）、一種山洞素材；單價是參考價的 120%、每張總價最多 60,000、數量 4～200，每人每張最多 25%；品質越好付越多、不收手續費（交易類型 `market_official`）。全伺服器每天最多多發約 18 萬金幣（普通品質），目前每天的收入約 1,200 萬。
  - **🧺 免費小攤位**：沒開店也能放 1 件（`market_shops.level` = 0，第一次上架時自動建立）；開店後商品與還沒看過的成交都留著。升級、改標題要先開店。
  - **🔍 逛商品**：市集總覽從列賣場改成直接列商品，同樣的商品（特殊種子看作物、基因、突變）排在一起、便宜的在前，每頁 10 件；選了就進那間賣場並選好那一件。最上面列出正在收購的單子。
  - **提示直接放在相關頁面**：背包、販售頁「有人在收你手上的東西」＋「交貨」按鈕；NPC 訂單、合作訂單、種子實驗室缺東西時寫「市集有賣」與最低價，按「去市集買」只列出缺的東西；總覽待辦與私訊提醒（`KindMarket` 改名「市集成交」）加上收購單收到的東西。
  - 兩種新交易類型都不算「淨賺金幣」（`ranking.NetGoldExcluded`）。管理網站：設定卡片多 7 個數值，玩家市集分頁多「收購單」表（官方收購看得到今天付出多少）。
  - Migration 0070 降版時會把扣住的金幣退給玩家、待領取的東西放回倉庫、小攤位改成 Lv.1；實際塞資料跑過升版、降版、再升版。**部署順序和 0069 相同**：`market_trades` 多了欄位，舊版程式讀取會失敗，先建好映像，跑完 Migration 馬上重啟。
- **2026-12-25（使用者要求）檢查所有加成會不會再疊到剩 1 分鐘**：把每一種會縮短時間的加成都開到程式允許的最高，重算一次。
  - 作物最快 18 倍（48 小時 → 2 小時 39 分，含化肥與拔草）、實驗室 4 倍、加工 6.2 倍（30 分 → 4 分 48 秒）、動物 1.1 倍、探險 2 倍、自動釣魚機 5 → 3 分鐘（外海 10 → 6）、等魚上鉤最多 -80%。沒有會變成 1 分鐘的。
  - **修正一個**：新活動「研究衝刺日」原本和農業學院、群組小鎮直接相加（會到 -75%），改成相乘（-62%，`labTimePct`，合計上限仍是 80%）。
  - **新增自動檢查** `services/stacked_bonus_test.go`（不用資料庫）：總加速不能超過 25 倍、2 小時以上的工作不能少於 4 分鐘；活動效果、大鍋菜效果、增益道具、學院效果新增欄位時，要先在這裡分類（會不會縮短時間），沒分類測試就失敗。把作物改回「全部相加」確認過測試會失敗。
  - 維持原樣：基本 2 小時以內的便宜作物遇到快速生長突變是 1 分鐘（突變本來就扣 2 小時）；加速沙漏沒有使用上限（使用者 12/23 決定，越買越貴）。
  - 2026-12-25 11:42 已部署正式環境（commit 1202386，Migration 0069、0070，中斷約 20 秒；備份 `/opt/backup/pre_0070_20261225.dump`、舊映像 `farmgm-go:pre-0070`），並發了更新日誌（上面三段與「重種特殊種子、看價值」一起）。第 30、31 場世界 Boss 已套用新數值。要退回舊映像必須先降版到 0068。
- **2026-12-25（使用者要求，不用 Migration）農業學院・種植換掉三個只有手動收成才有的特效**：有自動收割機的人作物一成熟就被機器收走，碰不到保鮮手藝、留種、大豐收（種植 5 級以上的 23 位活躍玩家約一半有收割機）；高等級玩家又幾乎都種特殊種子，留種只給一般種子，等於沒有用（買種子只佔收入約 0.1%）。
  - **Lv.5 🧑‍🌾 產地信譽**：NPC 訂單的金幣 +20%（`Perks.OrderReward`；訂單頁的報酬已經含在內並標示）。全伺服器一週的 NPC 訂單共約 58 萬金幣，影響很小。
  - **Lv.15 🔍 田間拾寶**：每收成 1 格 5% 機率撿到樹脂（45%）、藥草（45%）或水晶（10%，參考價是其他的十幾倍所以少見）；手動、自動收割、豐收祭、特殊種子都算，素材背包滿了不影響收成。收成摘要會寫撿到什麼（`HarvestDetail.Found`、`AcademyNote`）。
  - **Lv.25 🏷️ 產地直銷**：作物售價 +5%（`academyEvent` 的 `SellPricePct`，和活動、小鎮市集相加並共用上限），和大豐收的平均值（5% 加倍）相當。單價取整數，很便宜的作物（例如小麥 11 金）看不出差別。
  - 設定 `fresh_minutes`、`seed_pct`、`double_pct` 換成 `order_pct`、`find_pct`、`sell_pct`（正式環境沒有存過 `academy` 快照）。農學博士只加倍田間拾寶。新鮮收成本身（成熟後 60 分鐘內手動收成）不變。
  - **加成檢查**：三個新效果都不會縮短時間，已在 `TestStackedBonusesClassified` 分類。
  - 沒改的：豐收祭有「留給豐收祭」可以搭配自動收割機；釣魚的特效用在手動釣魚（出航、委託、大賽、100 種魚都要自己釣，釣魚機不能取代）。
  - 2026-12-25 12:02 已部署正式環境（commit 3b363ac，沒有 Migration，中斷約 10 秒；備份 `/opt/backup/pre_academy_20261225.dump`、舊映像 `farmgm-go:pre-academy-20261225`），並發了更新日誌。
- **2026-12-25（玩家回報，不用 Migration）組隊出航沒上船會說明原因，不會再白開道具**：玩家反映「等出航太久，面板重置後自動下船，開完道具才知道自己不在船上」。查正式環境的紀錄（第 12 隊）：11:42 部署讓面板重置、11:45:26 船長出發、一位船員 11:45:45 開了集魚燈。面板重置本身不會讓人下船；實際原因是出發時還沒按「準備好了」（或魚餌、金幣、次數不夠）的人，隊員資料直接刪除，畫面上完全沒有說明。
  - **沒上船的資料留著**（`services/party_seat.go`）：`leaveAshore` 改成 `active = false`、記下 `left_at`（`ends_at` 是 NULL 就是沒上船）；招募逾時、船長解散也記 `left_at`。`partySeat` 判斷現在的狀態與原因，2 小時內在總覽、釣魚中心、出航頁、漁船頁寫「🏝️ 你沒有在船上」；自己離開、自己解散的不提示，又上船、自己出航、確認過就不再提示（`seen_at`）。隊員名單、魚艙、結算、「結算好了」用 `aboardSQL` 排除沒上船的人。
  - **用船上道具前由服務層檢查**：沒上船、還沒按「準備好了」、或現在出發會被留下時，`UseBoatItem` 先不用掉道具，回傳 `Ask`，面板顯示原因與「去出航頁／還是要用／取消」。停在漁船頁沒更新也擋得到。已經準備好的人照常一按就用，集魚燈、冰鮮箱多寫一行「時間現在就開始算了」。
  - **出發前就看得到**：準備好之後魚餌用完等，等待出發的畫面寫「現在出發你會留在岸上」和原因（`PartyRoom.Blocked`）；總覽、釣魚中心也提示還沒按「準備好了」。
  - **面板重置**：Bot 重啟或閒置後重開面板，還在船上就直接回到出航頁（`PartyStatus`），沒上船就寫原因。等待畫面自動更新到 14 分鐘時說明「你還在船上」，面板逾時的文字也說明沒有讓人下船。
  - 沒有改任何時間或加成，疊加上限不變（`TestStackedBonuses*` 通過）。測試：`TestLeftAshoreIsTold`、`TestDisbandedCrewIsTold`、`TestMissedBoatPanel`、`TestCrewPollOnlyWhileWaiting`。退回舊映像時，如果剛好有還沒結算的隊伍，舊程式會把留在岸上的人也列進隊員（沒有魚，不影響分錢）。
  - 2026-12-25 12:23 已部署正式環境（commit 67853b6，沒有 Migration，中斷約 15 秒；備份 `/opt/backup/pre_seat_20261225.dump`、舊映像 `farmgm-go:pre-seat-20261225`），並發了更新日誌。
- **2026-12-25（使用者要求，不用 Migration）學院頁的增益總表、種子庫滿了的提示**：
  - **增益總表**（`services/buffs.go` 的 `BuffSummary`、`bot/pages_buffs.go`）：農業學院頁的「📊 增益總表」把種植、牧場、加工、菇房、釣魚、實驗室、探險目前生效的加成加總列出來。預設只看合計；選一類再看每個來源、限時的結束時間、上限與說明。限定作物的活動另外一行，還沒有加成的種類寫在最後。
  - 合計直接呼叫遊戲實際計算的函式，不另外寫一套公式。為了共用，把 `growBoosts.reductions`、`academyHarvestPct`、`castMethod`、`castBiteEffects`、`maxBiteSpeedPct` 從原本的計算裡抽出來，數值不變。
  - **種子庫滿了**（含培育中的種子）：實驗室的鑑定選單原本整個消失，玩家不知道原因；改成留在原位、停用，並寫「種子庫滿了，空出位置才能鑑定種子」。實驗室頁、種子庫頁在貼近按鈕的地方說明滿了不能做什麼、怎麼空出位置（種下、分享、丟棄、擴充的價格）；總覽的待辦也會提示，並有「種子庫」按鈕（`TodoSummary` 的 `LabSeeds`、`LabCapacity`，合在原本那條查詢，沒有多一次 SQL）。當天正式環境 59 間實驗室有 2 間滿了、12 間用到九成以上。
  - 加成檢查：兩項都只是顯示，沒有改任何時間或加成，疊加上限不變（`TestStackedBonuses*` 通過）。測試：`TestBuffSummary`、`TestBuffSummaryNewFarm`、`TestBuffsPage`、`TestVaultFullNotice`、`TestVaultFullText`。
  - 2026-12-25 19:58 已部署正式環境（commit d63d517，沒有 Migration，中斷約 10 秒；備份 `/opt/backup/pre_buffs_20261225.dump`、舊映像 `farmgm-go:pre-buffs-20261225`），並發了更新日誌。
- **2026-12-25（使用者要求，不用 Migration）丟棄背包裡的東西**（`services/discard.go`、`bot/pages_discard.go`）：背包頁多了「🗑️ 丟棄物品」。
  - 種子、農產品、動物產品與加工品、道具、素材（含假幣）、賭場獎品都能丟，用來空出倉庫與素材背包。工具、釣具不在庫存裡，不能丟；特殊種子到種子庫丟、魚到魚簍賣。
  - 選單可以複選（一次最多 25 種）、可以只看一類（選用），翻頁與換分類時保留勾選。沒有改數量就是整疊丟掉；勾 1 種時可以改數量，勾好幾種時可以輸入「每種留幾個」。
  - 按兩次紅色按鈕才會丟，改了勾選要重新確認；只丟確認畫面上寫的數量，之後才增加的不會一起丟。勾到能換錢的東西會寫大約值多少金幣、建議改去販售。
  - 服務層 `GameService.Discard`：鎖定農場列，全部成功或全部不動，不退金幣。每一種記一筆 `use_item` 交易（說明以「丟棄」開頭、金幣 0）；這個類型不計入任務、競賽、成就與排行，所以不用新增交易類型。
  - 加成檢查：沒有改任何時間或加成，疊加上限不變（`TestStackedBonuses*` 通過）。測試：`TestDiscard`、`TestDiscardConcurrent`、`TestDiscardPage`、`TestDiscardPagesAndEnglish`。
- **2026-12-25（使用者要求，不用 Migration）組隊出航不限群組**：原本船員要是船長那個群組的成員，招募卡發到別的伺服器時，按了「上船」也會被擋。改成只要按得到「上船」就能一起出航。
  - `JoinParty` 與出發時（`departParty`）都不再檢查群組；等級、裝備、出航費、次數、人數上限照舊。當船長仍然要有主群組（船要記在一個群組下）。
  - 出航頁「招募中的船」列出所有伺服器的船，自己所在群組的排前面，其他的標「🌐 其他伺服器」（`OpenParty.Elsewhere`），最多 25 艘。
  - 交易紀錄（出航費、賣魚、分給船長）：不是船那個群組的成員時，改記在自己的主群組（`partyContext`），不會算進別人的群組。
  - 招募卡、釣魚說明、介紹網站、中英文一起改。加成檢查：沒有改任何時間或加成，疊加上限不變（`TestStackedBonuses*` 通過）。測試：`TestPartyAcrossServers`、`TestPartyOtherServerAndFullShip`、`TestPartyGroupMemberAndCooldown`、`TestCrewTripPanel`。
  - 2026-12-25 22:15 已部署正式環境（和丟棄背包物品一起，commit e0299b7，沒有 Migration，中斷約 10 秒；備份 `/opt/backup/pre_discard_20261225.dump`、舊映像 `farmgm-go:pre-discard-20261225`），並發了更新日誌。
- **2026-12-25（使用者要求，Migration 0071）七個很少人玩的玩法調整**：查正式環境近 14 天的使用情形（160 座農場有簽到，27 個群組裡 16 個只有 1～3 人），原因大多是「要湊滿人」「門檻太高」「入口太深」，依原因調整：
  - **🤝 合作訂單**（102 張過期、38 張完成）：需求只算近 7 天有玩的成員（`grouporder.ActiveDays`）、期限 24 → 48 小時、訂單頁可以按「🔔 快到期提醒我」，剩不到 6 小時還沒交齊時私訊（提醒種類 `coop`）。
  - **🏛️ 遺跡**（17 個群組有 13 個停在第 1 階段）：需求看近 7 天有玩的人數，2 人以下 40%、每多 1 人 +20%、5 人以上 100%（`ruins.Needs`）；同稀有度多的素材 2 個抵 1 個（`OffsetRate`）；人數變少、已經捐夠時打開頁面會自動完成那個階段。守護者血量也只算近 7 天有玩的農場。
  - **⭐ 農場聲望併進小鎮捐款**（14 天只有 3 個人用過農會）：捐給群組小鎮（手動、自動捐款都算）1 金 = 1 聲望，升級照樣送稱號或名牌，小鎮頁最下面看等級與下一個獎勵。移除「🏛️ 農會」頁、`DonateReputation` 與設定的 `min_donation`、`daily_cap`。以前的聲望、稱號、名牌都保留；**更新前捐給小鎮的金幣不回溯計算**。交易類型 `reputation_donate` 只剩舊紀錄。更新當天的日報可能把當天更新前的小鎮捐款也算進聲望升級新聞（只影響原本就有聲望的 3 座農場）。
  - **🔨 每週拍賣**（14 天只有 3 個人出價）：預設輪替改成兩週道具包、一週限定外觀，起標價 50,000 → 10,000。道具包（`auction.Packs`）都是原本就有的道具：⛵ 出航補給箱（外海券 3、深海券 1、海圖 2、幸運浮標 1）、⏳ 加速補給箱（加速沙漏 20）、🧩 尋寶補給箱（四個方位的碎片各 3）。得標直接進背包、可以重複買。進行中的那一場照原本的商品與起標價結標。
  - **🏇 動物競賽**（6 期取消 3 期）：報名不夠時每組用 NPC 選手補到 6 隻（設定 `npc_fill`，0 = 照舊取消），沒有人報名才取消。NPC 的能力是全服練過的現役選手平均的 70～130%，不付報名費、不拿獎金與訓練券，可以下注（派彩仍受保底基金限制）。選手可以開「自動報名」，接下來 10 期開放報名時自動扣費報名，金幣不夠的那一期跳過；限定 10 期是為了不再上線的人不會一直被扣。資料庫裡 NPC 是 `farm_id` 為 NULL 的選手。**正式環境存過 `race` 設定快照，沒有 `npc_fill` 時用預設值 6，會直接生效。** 先試兩週，每期真人還是不到 5 人再決定去留。
  - **🐫 商隊**（20 人試過，13 人只跑一次）：最低路費 1,000 → 200；「📦 一鍵裝貨」本週需求優先、其餘價值高的在前，並拿掉多載也不會多抽一次獎的貨物；「🔁 重複上次」帶入上一趟的路線、貨物、護衛，到裝貨頁確認後出發。
  - **👍 幫忙完直接按讚**：送禮互助頁選了玩家就能按讚，不用再進參觀頁。
  - 沒有改：大鍋菜（12/22 才上線，再觀察一週）、組隊出航、玩家市集、世界 Boss。
  - **加成檢查**：沒有新增或調高任何縮短時間的加成，總加速上限不變（`TestStackedBonuses*` 通過）。合作訂單比較容易交齊，增益會比較常出現；加速沙漏原本就能在商店買、沒有使用上限。
  - Migration 0071：`auctions.item_kind` 多 `pack`、`farm_racers.farm_id` 與 `race_entries.farm_id` 可以是 NULL、`farm_racers.auto_entries`。降版會退還道具包拍賣凍結的金幣並刪除 NPC 選手，有 NPC 的一期還沒比完時不給降版；實際塞資料跑過升版、降版、再升版。**舊版程式讀不到多出來的欄位，競賽頁會失敗：先建好映像，跑完 Migration 馬上重啟。**
  - 測試：`TestNeedsScaleAndOffset`、`TestRuinsScaleOffsetAndAutoAdvance`、`TestGroupOrderActiveMembersAndReminder`、`TestTownDonationReputation`、`TestAuctionPacks`、`TestRaceNPCFillAndAutoEntry`、`TestRacePageNPCAndAutoEntry`、`TestCaravanAutoLoad`，互助、拍賣、名牌面板測試一起更新。
  - 2026-12-25 23:51 已部署正式環境（commit 24a7267，Migration 0071，含 Migration 中斷約 15 秒；備份 `/opt/backup/pre_0071_20261225.dump`、舊映像 `farmgm-go:pre-0071`），並發了更新日誌。要退回舊映像必須先降版到 0070。
- **2026-12-26（玩家回報與使用者要求，不用 Migration）自動販售機先看突變、糖蜜甜菜單獨設定、魚餌和釣具分開買、改名後的舊名字、17 格農田的圖片**：
  - **🏧 自動販售機的保留條件改成先看突變、再看品質**（`services.keepMatches`）：以前勾了品質，有品質的黃金、珍稀變種、夜光、豐收作物也會被留下來。現在這四種突變只看有沒有勾那種突變，沒勾就賣掉；普通、巨型、快速生長、水晶（可以加工，或本來就看品質）照舊看品質與「可以加工的」。設定頁的保留條件多一行說明（`KeepSellMutations`）。
  - **🌱 糖蜜甜菜單獨一項**：可以加工的雜交作物（`splitHybrids`，由加工配方算出來，目前只有糖蜜甜菜）不再併在「雜交作物（全部）」，販售項目與保留條件都能單獨設定；其餘的選項改名「其他雜交作物」。設定多一個 `split` 記錄已經拆開的作物；拆開之前存的設定沿用「雜交作物」的勾選與保留條件，行為不變。
  - **🎣 釣具商店分成「魚餌」「魚竿、魚線」兩頁**（`Panel.fishShopTab`）：最下面的按鈕切換，購買、裝備、賣掉的選單都只列那一頁的東西。還沒有魚竿或魚線時先開「魚竿、魚線」，都有了就先開「魚餌」。
  - **🏷️ 農場改名後仍顯示舊名字**：`players.display_name` 是註冊時的名稱，之後不會更新。給別人看的名字改用目前的農場名稱：偷菜（訊息、通知、名單）、送禮互助、借花粉、組隊出航、分享漁獲、寵物巡邏、群組成員。偷菜名單與對方的農田畫面另外用「👤」附上玩家名稱方便認人；總覽標題只留農場名稱。預設的賣場標題（「〇〇的賣場」「〇〇的小攤位」）在改名時一起更新（`renameShop`），自己取的標題不動。
  - **🌾 開到 17 格時圖上有 20 塊田**：第二塊農田最少用 4 格的底圖，所以 17～19 格都畫成 20 格。補上 1～3 格的底圖與主題遮罩（`field/base_01`～`03.png`，用原本的泥土、草地與障礙物素材組合），`manifest.json` 的 `min_plots` 改成 1。`FARMGM_FIELD_MASK_GEN=new` 只產生還沒有的遮罩，不會蓋掉手動修過的。
  - **⛵ 整備畫面的「📦 升級魚艙」**改開漁船頁：魚艙升級 12/22 就從釣具商店搬到漁船頁，按鈕還連到釣具商店。
  - **加成檢查**：沒有新增或調高任何縮短時間的加成（`TestStackedBonuses*` 通過，加工最快 6.2 倍、探險 2 倍、釣魚機 1.7 倍，和之前相同）。
  - 測試：`TestAutoSellerKeepMutationFirst`、`TestAutoSellerSugarBeetOnItsOwn`、`TestRenameFarmUpdatesDefaultShopTitle`、`TestRenamedFarmShowsNewNameEverywhere`、`TestFishShopSplitsBaitAndGear`、`TestSecondFieldShowsExactPlots`、`TestRoomHoldButtonOpensBoatPage`，其他寫死玩家名稱的測試一起更新。
  - 2026-12-26 13:37 已部署正式環境（commit 7f1dd2f，沒有 Migration，中斷約 10 秒；備份 `/opt/backup/pre_deploy_20261226.dump`、舊映像 `farmgm-go:pre-20261226`）。同時用 SQL 把農場 209 改名前留下的賣場標題改成「臺北可悲高中牲的賣場」（使用者同意，只有這一列）。
- **2026-12-26（使用者要求，不用 Migration）📜 漁會委託的「指定魚」拿掉重量門檻**：原本要釣到「最輕到最重的一半」以上才算，而重量擲骰偏輕（`RollWeight` 的 1.6 次方），釣到指定的魚也只有約 35% 會算進度。現在釣到那種魚就算，條數（普通 2 條、稀有 1 條）與獎勵不變。已經接到的委託立刻適用：`farm_tools.settings` 裡舊的 `min_g` 不再讀取，下次寫回時消失；更新前釣到的魚不補算。介紹網站與英文翻譯一起改。沒有動到任何縮短時間的加成。測試：`TestFishQuestIgnoresOldWeight`，`TestQuestRecordAndRollover`、`TestFishingQuestProgressAndClaim` 一起更新。
  - **部署（2026-12-26 18:04，commit `bb064b4`，不用 Migration）**：等所有出航的人回航才重啟，8 秒完成，Bot、管理網站、介紹網站 0 錯誤。備份 `/opt/backup/pre_quest_20261226.dump`，舊映像 `farmgm-go:pre-quest-20261226`，重啟前的 Bot 日誌 `bot_log_20261226b.txt`。已發更新日誌公告。
- **2026-12-26（使用者要求，不用 Migration）🧭 航海船商、出航中不能在岸上買東西、船員有船長那艘船的效果**：
  - **🧭 航海船商**（`services/sea.go`、`boat.LevelMerchant`）：漁船 Lv.3（專業漁船）起船上就有，不用另外買。出航中可以跟船商買魚餌、釣具（`BuyFishingGear`）與船上道具（`BuyBoatItem`），比岸上貴 10%（`merchant_pct`，管理網站「漁船」卡片可以調整）。用整筆總價加價、不滿 1 金進位（`boat.MerchantCost`）；交易紀錄的說明加註「（航海船商）」。組隊時看大家搭的那艘船，所以沒有船的船員也能買。
  - **出航中不能在岸上買東西**：以前在別的頻道再開一個面板，就能照原價買道具。現在擋在服務層（`GameService.ashore`，鎖定農場後檢查），從哪個面板買都一樣：種子、道具與工具、倉庫擴大卷、素材背包、溫室、每週特賣、稱號、市集商品、擺設、名牌、外觀、動物、寵物、防守設施。回岸或提早下船後恢復。種田（包含種植時自動補買種子）、照顧動物、其他設施升級、賣東西、拍賣不受影響。
  - **面板**（`pages_merchant.go`）：出航中「釣具商店」按鈕變成「航海船商」，頁面標題與價錢一起換，數量按鈕直接寫總價；農場商店、特賣頁不放購買選單，改成說明與航海船商的按鈕。
  - **船員的漁船效果**：計算上原本就是用自己的船和船長那艘船較高的（`State.ShipLevelNow`），正式環境最近 7 天的紀錄也確認自己的船 Lv.0～2 的船員每一竿都算 Lv.5，只是畫面沒寫。現在隊伍資訊、漁船頁、說明頁、介紹網站都寫出「全船都有 Lv.N 的效果」，船上道具各用各的。另外修正一種少算的情況：船長的船要保養、改用出航券時，全船只算出航券的等級，現在至少是船長自己的船（`CaptainShip`）。
  - **加成檢查**：沒有新增縮短時間的加成；用券時船員的上鉤加速仍受上限 80% 限制，`TestStackedBonuses*` 通過。
  - 測試：`TestSeaMerchantPrice`、`TestShoreShopsClosedAtSea`、`TestCrewSharesCaptainShip`、`TestTicketKeepsCaptainShip`、`TestMerchantCost`，`TestCrewTripPanel`、`TestBoatPagesTranslated`、`TestSailPagesTranslated` 一起更新。
  - **部署（2026-12-26 18:26，commit `c7a1dce`，不用 Migration）**：航海船商、釣魚師傅支援、真正的釣魚大師一起上線。重啟前確認沒有人出航，10 秒完成，Bot、管理網站、介紹網站 0 錯誤。備份 `/opt/backup/pre_merchant_20261226.dump`，舊映像 `farmgm-go:pre-merchant-20261226`，重啟前的 Bot 日誌 `bot_log_20261226c.txt`。已發更新日誌公告。
- **2026-12-26（使用者要求，不用 Migration）🧑‍🏫 釣魚師傅支援、🎣 真正的釣魚大師**：無故脫鉤的機率原本固定是 10%（釣魚設定的基礎成功率 90%），現在有兩種方法壓低，同時有時取最低的（`services.slipPct`）。
  - **🧑‍🏫 釣魚師傅支援**（`boat.ItemMaster`，代碼 `fish_master`）：船上道具，5,000 金，用 1 個接下來 60 竿脫鉤機率降到 2%。和其他船上道具一樣要有漁船、海岸以上才有效，在小溪不扣次數；航海船商也有賣。價格、竿數、機率都能在管理網站「漁船」卡片調整（`item_prices` 第 4 個、`master_casts`、`master_slip_pct`）；以前存的快照只有 3 個價格時，新道具用預設價格。
  - **🎣 真正的釣魚大師**（`academy.Perks.Angler`）：農業學院釣魚系 Lv.30，和大漁汛一起解鎖，手動釣魚的脫鉤機率 0%，所有釣點都有效；已經 Lv.30 的人直接生效。`angler_slip_pct` 可以調整。有這個特效後不能再買、再用師傅支援，漁船頁寫明原因，剩下的次數不會扣掉。
  - 「直接拉起」掉魚、魚跳起來時硬拉而脫鉤，是玩家自己的操作，不受這兩個效果影響；海上的傳說魚本來就不會無故脫鉤。
  - 釣魚說明頁的基礎成功率改成目前實際的數字，增益總表多一行「脫鉤機率」。`academy.Config.NodeAt` 改成 `NodesAt`（同一級可以有兩個特效）。
  - **加成檢查**：只影響成功率，沒有縮短任何時間；`TestStackedBonusesClassified` 已經把 `Angler`、`SlipPct` 分類，`TestStackedBonuses*` 通過。
  - 測試：`TestSlipPct`、`TestMasterSupportLowersSlip`、`TestTrueFishingMasterNeverSlips`、`TestOldItemPricesGetNewDefault`，`TestNodesMatchLevels`、`TestBoatItemsBuyAndUse`、`TestBoatPagesTranslated` 一起更新。
  - 已部署（2026-12-26 18:26，和上一項同一次）。
- **2026-12-26（使用者要求，不用 Migration）🎁 建設點商店的限定商品**：以前只能換金幣就買得到的消耗品，拿過建設點的 36 座農場只有 11 座換過。原本的 6 種保留，另外加兩類（`game/town/special.go`、`services/town_shop.go`）。
  - **✨ 每週限量**（每人，台灣時間週一 00:00 重置）：🛟 保險扣 3 點（5 個）、🪝 三叉鉤 3 點（5 個）、🌟 幸運浮標 5 點（3 個）、🧩 藏寶圖碎片 5 點（自選方位，共 4 片）、🗺️ 海圖 15 點（2 個）。都是原本就有的道具，不能上架市集。出航券不賣（使用者要求）。船上道具要先有漁船才能換。
  - **🏅 小鎮收藏**（每人 1 次，純外觀）：名牌「🏘️ 小鎮居民」30 點、稱號「小鎮功臣」100 點、稱號「榮譽鎮長」300 點。來源記成 `town`（顯示「群組小鎮」）。
  - 這週換了幾個存在 `farm_tools`（`tool_code = town_shop`）的 settings；兌換一樣記成 `exchange`。出航中建設點商店也不能換（和其他岸上商店一致，包含原本的 6 種）。
  - 管理網站「群組小鎮」卡片多三個清單：`special_points`、`special_weekly`、`souvenir_points`（0 = 不賣）；舊的設定快照沒有這些欄位時用預設值。
  - **加成檢查**：沒有新的加成，也沒有縮短時間的效果；海圖只取消出航冷卻，每天的出航次數上限不變。`TestStackedBonuses*` 通過。
  - 測試：`TestSpecials`、`TestShopStateWeek`、`TestTownSpecialWeeklyLimit`、`TestTownSpecialPieces`、`TestTownSouvenirs`、`TestTownShopClosedAtSea`、`TestTownSpecialSettings`，`TestTownPanel`、`TestTownPanelEnglish` 一起更新。
  - **部署（2026-12-26 18:52，commit `7edafaf`，不用 Migration）**：重啟前確認沒有人出航，9 秒完成，Bot、管理網站、介紹網站 0 錯誤。備份 `/opt/backup/pre_townshop_20261226.dump`，舊映像 `farmgm-go:pre-townshop-20261226`，重啟前的 Bot 日誌 `bot_log_20261226d.txt`。已發更新日誌公告。
- **2026-12-27（使用者要求，不用 Migration）🏅 週末釣魚大賽：獎金 ×10、前三名送出航券；🎫 出航券無視冷卻**：
  - **獎金**：`fishcup` 預設值 5,000／3,000／1,000 → **50,000／30,000／10,000**（海岸週 ×2、外海週 ×4 照舊）；參加獎（100 金＋碎片 ×1）、冠軍名牌、至少 3 人才頒獎都不變。正式環境沒有存過 `fishcup` 設定快照，改預設值就會生效。管理網站獎金上限由 100,000 改成 1,000,000。
  - **🎫 出航券**：冠軍深海 ×2、亞軍外海 ×2、季軍外海 ×1（`fishcup.Config.Tickets`；設定 `abyss_1`～`abyss_3`、`offshore_1`～`offshore_3`，舊快照沒有這些欄位時用預設值）。**不乘釣點倍數**。結算時直接放進素材背包，記成「競賽獎勵」，`fishing_cups.results` 多一個 `tickets`。
  - **無視冷卻**：船長有那個釣點的券時不看漁船整備（`boat.State.CaptainShip`、`CrewError`、`services.crewCheck`）。自己的船可以用時先用自己的船；整備中、要保養、沒有船才用券。**每天 3 次、農場等級、出航費、魚餌照樣檢查**；用券出航後自己的船重新開始冷卻，但不算進保養次數。單人出航不能用券，一個人可以用「組隊」。以前發出去的券也一樣。
  - 出航頁整備中不再擋住有券的「組隊」按鈕，並說明可以用券；大賽頁、說明頁、道具說明、介紹網站手冊、管理網站卡片、中英文一起更新。
  - 釣魚中心的分隔線和第一個漁會委託以前黏在同一行，改成各自一行。
  - 出發時清掉上一趟「提早下船」的紀錄（`State.Depart`）：券可以緊接著出航，避免新的一趟被當成已經下船。
  - **加成檢查**：沒有新增會縮短時間的加成；券只跳過出航冷卻，每天 3 次的上限不變。`TestStackedBonuses*` 通過（作物 18.1 倍、實驗室 4 倍、加工 6.2 倍、探險 2 倍、釣魚機 1.7 倍，和之前相同）。
  - 測試：`TestTicketSkipsCooldownOnly`、`TestTicketIgnoresCooldown`、`TestFishingCupTicketsNotMultiplied`、`TestFishCupPrizesShown`，`TestRankAndPrize`、`TestFishingCup`、`TestCaptainShip`、`TestPartyTicketAndHoldUpgrade`、`TestCrewTripPanel` 一起更新。
  - **部署（2026-12-27 14:28，commit `1ff9e52`，不用 Migration）**：重啟前確認沒有人出航，11 秒完成，Bot、管理網站、介紹網站 0 錯誤，`/api/guide` 已經是新獎品；12/26～12/27 這一場就用新獎品結算。備份 `/opt/backup/pre_cup_20261227.dump`，舊映像 `farmgm-go:pre-cup-20261227`，重啟前的 Bot 日誌 `bot_log_20261227.txt`。已發更新日誌公告。
- **2026-12-27（使用者要求，Migration 0072）🌀 深海傳說魚售價 ×1.5**：深海 9 種傳說魚（皇帶魚、腔棘魚、午夜鮟鱇、幽靈鯊、霜龍魚、大王魷、格陵蘭睡鯊、深淵巨口、龍宮使者）的最低價、最高價都乘 1.5，平均約 2.3 萬 → 3.4 萬。
  - Migration 0072 只改管理網站沒動過的價格，降版改回；`fishing.InitialFish`、`AlembicHead` 一起更新。介紹網站、圖鑑、管理網站都讀資料庫，不用改。
  - 已經釣到的魚照釣到當時的價格賣。外海、海岸、小溪的傳說魚不變。
  - 跟著變的：捐給世界 Boss 的積分（深海傳說魚平均 74 → 111 分，只占深海魚約 1%，係數不調）、魚塘珍稀魚的極品價（要魚塘 Lv.6，目前最高只有 Lv.5）。
  - 影響估計：12/23～12/26 每天約 8 條、25 萬金，漲價後每天多約 13 萬金，約是深海總收入的 3%。
  - **加成檢查**：只改售價，沒有縮短任何時間；`TestStackedBonuses*` 通過。
  - **部署（2026-12-27 14:48，commit `cc091f0`，Migration 0072）**：重啟前確認沒有人出航，Migration 加重啟共 23 秒，Bot、管理網站、介紹網站 0 錯誤，9 種魚都是新價格。備份 `/opt/backup/pre_0072_20261227.dump`，舊映像 `farmgm-go:pre-0072`（要先降版到 0071 才能換回去），重啟前的 Bot 日誌 `bot_log_20261227b.txt`。已發更新日誌公告。
- **2026-12-27（使用者要求，Migration 0073）🌏 週末釣魚大賽改成全伺服器一起比，下一場（2027-01-02）生效**：
  - `fishcup.GlobalStart` 那一場起，所有伺服器的玩家一起排名，前三名獎品、名牌全部只有一份；每座農場一個成績，在哪個伺服器或私訊釣都算，同一座農場不能再從好幾個伺服器各領一份。12/26～12/27 那一場照舊各伺服器結算。
  - 資料：全伺服器的比賽 `fishing_cup_entries.group_id`、`fishing_cups.group_id` 是 NULL；Migration 0073 讓這兩欄可以是 NULL，唯一鍵改成 `NULLS NOT DISTINCT`（要 PostgreSQL 15 以上，正式環境是 16）。降版會刪除全伺服器比賽的成績與結算結果，已經發出的獎品不受影響。
  - 交易紀錄算在得獎者自己的主群組。前三名快取、排名頁、釣魚中心、日報（每個伺服器都公布同一位冠軍）都照這一場的範圍讀（`cupScope`、`cupWhere`）；比賽期間釣魚中心少查一次群組。
  - 獎金、出航券、至少 3 人、參加獎、4 週輪流換釣點都不變。排名頁在全伺服器的比賽開始前會提示「下一場起改成全伺服器一起比」。介紹網站手冊、管理網站卡片、中英文一起更新。
  - **加成檢查**：只改排名範圍，沒有縮短任何時間；`TestStackedBonuses*` 通過。
  - 測試：`TestGlobalFishingCup`、`TestGlobalFromNextCup`，`TestFishingCupCoastWeekDoubles`、`TestFishingCupTicketsNotMultiplied`、`TestQuestAndCodexPagesTranslated`、`TestFishCupPrizesShown` 一起更新。Migration 0073 升版、降版、再升版都實際跑過。
  - 已部署：2026-12-27 19:40（commit `9cb7bf6`，Migration 0073、0074，含 Migration 重啟 29 秒，三個服務 0 錯誤；備份 `/opt/backup/pre_0073_20261227.dump`，舊映像 `farmgm-go:pre-0073`，換回前要先降到 0072），公告「2026/12/27（3）」已發。
- **2026-12-27（使用者要求，不用 Migration）🧰 船上道具可以自訂購買數量**：
  - 「🚤 漁船」頁選了要買的道具後，除了「買 1 個」「買 5 個」，多一個「✏️ 自訂數量…」：輸入 1～N，N 是金幣買得起的數量，最多 99（`boat.ItemMaxBuy`，服務層用同一個上限）。出航中跟航海船商買時照貴 10% 的價格計算買得起幾個；一個都買不起時按鈕停用。
  - 介紹網站手冊與中英文一起更新。
  - **加成檢查**：只改購買數量，沒有縮短任何時間；`TestStackedBonuses*` 通過。
  - 測試：`TestPanelBuyBoatAndSwitchToCoast` 補上自訂數量（超過上限不執行、剛好買完、一次 99 個、買不起時停用），新增 `TestSeaShopAffordable`（買得起的數量和實際扣的錢一致，岸上與出航中都測）。
  - 已部署：和全伺服器釣魚大賽同一次（2026-12-27 19:40）。
- **2026-12-27（使用者要求，Migration 0074）👑 組隊出航的船長自己選收 1% 或 10%**：
  - 船長在「等出發」頁按「👑 分成改 1%／10%」切換，只有這兩種可以選；預設 10%，會記住上次的選擇，下次開船沿用（漁船狀態的 `low_share`）。
  - 等出發的畫面、招募名單、招募卡都看得到這艘船收幾 %。**有人上船後只能調低，不能調高**（`SetPartyShare` 和上船一樣鎖隊伍），出發後不能再改。
  - 每一趟的 % 數存在 `fishing_parties.share_pct`（預設 10），結算和結算畫面都照這一趟的數字。之前是結算時讀管理網站的設定，現在是開船時決定，之後改設定不影響已經開的船。
  - 管理網站的「釣魚深化」卡片多一欄「船長可以改選的低分成 %」（`party_share_low_pct`，預設 1）；介紹網站、面板說明、中英文一起更新。
  - **加成檢查**：只改分錢比例，沒有縮短任何時間；`TestStackedBonuses*` 通過。
  - 測試：`TestPartyShareChoice`、`TestSplit`、`TestCrewTripPanel`、`TestRoomHoldButtonOpensBoatPage`、`TestSailPagesTranslated`。Migration 0074 升版、降版、再升版都實際跑過。
  - 已部署：和全伺服器釣魚大賽同一次（2026-12-27 19:40）。
- **2026-12-27（使用者要求，不用 Migration）🛟 保險扣可以自己選要救哪些稀有度**：
  - 「🚤 漁船」頁多一個可複選的選單「🛟 保險扣要救哪些魚」（⚪ 普通、🔵 稀有、🟣 史詩、🟡 傳說、🚫 都不救先存著），道具清單下面寫「👉 現在會救：…」，釣魚中心的「🛟 ×N」後面也會標出來。
  - 沒選過的玩家維持原本的規則，只救史詩、傳說；自己沒有漁船、搭別人船的船員不能選，也是照這個規則。出航中、拉魚中都能改，改了馬上生效。小溪一樣不會用。
  - 選擇存在漁船狀態（`farm_tools.settings` 的 `clip_for`：沒有這一欄 = 用預設，空的 = 都不救），`boat.State.ClipRarities`、`SetClipRarities`；`rescueWithClip` 改讀玩家的選擇，只有魚跑掉時才多一次查詢。
  - Discord 的選單至少要選 1 項，所以「都不救」是一個選項：原本有選稀有度時勾它就變成都不救，原本都不救時再勾稀有度就以稀有度為準。
  - 介紹網站手冊、素材說明、中英文一起更新。
  - **加成檢查**：沒有縮短任何時間；`TestStackedBonuses*` 通過。
  - 測試：`TestSafetyClipRarityChoice`、`TestSafetyClipRescuesFailedFight`、`TestPanelBuyBoatAndSwitchToCoast`、`TestBoatPagesTranslated`。
  - 已部署：和只要珍稀鏟同一次（2026-12-27 20:23）。
- **2026-12-27（使用者要求，不用 Migration）⛏️ 只要珍稀鏟**：
  - 商店「💎 工具與倉庫」的新工具（`rare_shovel`，100,000 金，永久）。在「🌱 農田 → 🪓 剷除作物」頁最上面多兩列：可複選的「⛏️ 要留下哪些品質、特殊變種」，和紅色的「⛏️ 一次剷掉 N 格」。背包也有入口（農田有乾枯作物時，農田頁的按鈕是「清除乾枯」，可以從背包進去）；這個工具按了才用，背包沒有開關。
  - 可以選優良、稀有、傳說品質，7 種特殊變種，以及「用特殊種子種的」。符合任一項就留下；至少要選一項。預設除了優良品質以外都留下。
  - 作物的品質、變種在播種當下就決定了，所以種下去（還沒澆水也可以）馬上就能剷。**成熟的不剷**（請收成），乾枯的一律剷掉。畫面先列出會剷掉哪幾格，按一下就全部剷掉，不用再確認。
  - 和原本的剷除一樣不退種子、交易記成 `clear`、剷完不會馬上觸發自動播種機（空滿 1 小時才種）。原本自己勾選土地的選單還在，移到下面。
  - 程式：`services/rareshovel.go`（`RareShovel`、`SetRareShovelKeep`、`UseRareShovel`），設定存在 `farm_tools.settings` 的 `keep`；`UprootPlots` 的剷除部分抽成共用的 `uprootPlots`。價格可以在管理網站的「升級」設定調整。
  - **經濟檢查**（以正式環境的機率：稀有 8%、傳說 2%、變種合計 8%）：只留稀有以上或變種，平均要種 5～6 次才有一格，種子錢大約抵掉多賣的錢；只留黃金、變種平均要種 50 次，會賠錢。種下再剷掉不會得到經驗或金幣，不能拿來刷。
  - **加成檢查**：沒有縮短任何時間；`TestStackedBonuses*` 通過。
  - 測試：`TestRareShovel`、`TestRareShovelLabSeeds`、`TestRareShovelPanel`、`TestRareShovelTranslated`；手機版面測試的全工具玩家也加上這個工具。
  - **2026-12-27 20:23 已部署**（commit `02efdb9`，沒有 Migration，重啟 10 秒；備份 `/opt/backup/pre_shovel_20261227.dump`，舊映像 `farmgm-go:pre-shovel-20261227`，Bot 日誌 `bot_log_20261227d.txt`），更新日誌「2026/12/27（4）」已發。
- **2027-01-02（使用者要求，不用 Migration）🕶️ 黑市商人、🤝 賄賂嚮導：假幣的新用途**：
  - **起因**：假幣只能在背包換金幣（1 個 = 100 金）。正式環境 12/21 那週 63 座農場探險共拿到 454 個、換掉 418 個，只值 41,800 金，幾乎沒有用處。
  - **黑市商人**（`game/blackmarket`、`services/blackmarket.go`、`bot/pages_blackmarket.go`，入口在山洞頁與背包頁）：只收假幣。每週限量（週一 00:00 重置）：自選方位的藏寶圖碎片 4 個假幣（每週 2 片）、琥珀瓜種子 2 個與月光花種子 4 個（各 3 顆）、稀有素材 8 個（每週 1 個，鐵礦、齒輪、水晶輪替，全服相同）；名牌「🕶️ 黑市熟客」40 個、稱號「黑市大亨」100 個，每人 1 次。
  - **賄賂嚮導**：山洞頁、區域頁出發前的切換按鈕，出發時才扣 3 個假幣，那一趟多抽 1 份獎勵（古代遺跡也可以），出發後自動關掉。服務層是 `ExploreGuided`、`ExploreRuinsGuided`；原本的 `Explore`、`ExploreRuins` 不變。
  - **為什麼素材要限量**：素材能上架市集、賣給每日官方收購（水晶參考價 15,000 金），不限量會變成賺金幣的捷徑。`TestCoinsDoNotPayForThemselves` 模擬確認假幣不會越換越多：4 片碎片花 16 個，一次尋寶平均最多拿回約 3.2 個；賄賂一次多拿的假幣平均不到花費的一半。
  - **資料**：這週買了幾個存在 `farm_tools`（`tool_code = black_market`）的 settings，格式和建設點商店相同（`town.ShopState`），兩邊的次數分開算。交易紀錄沿用 `exchange`，物品記成花掉的假幣（`item_code = fake_coin`、`gold_delta = 0`），可以直接用來統計假幣用到哪裡。買到的素材與種子會登記圖鑑。
  - **設定**：管理網站「新功能設定」→「💰 經濟、商店與交易」新增「黑市商人」卡片（key `black_market`），價格、每週上限、嚮導的花費與份數都能改，0 = 不賣。
  - 介紹網站（山洞冒險、常見操作速查）、說明頁、物品用途與英文都已補上；英文用「Shady Merchant」「Tip the guide」（假幣的英文是 Old Coin，避免犯罪意味）。
  - **相容性**：Python 版不認得這個名牌與 `black_market` 紀錄；正式環境本來就已經不能切回 Python 版，這次沒有新的影響。
  - **加成檢查**：沒有任何商品或效果會縮短時間（賄賂嚮導只多抽獎勵，探險時間不變，測試有檢查）；`TestStackedBonuses*` 通過。
  - 測試：`game/blackmarket`（4 個）、`services/blackmarket_test.go`（7 個）、`bot/panel_blackmarket_test.go`（3 個，含英文介面）。本機測試資料庫（0076）完整測試通過。**2027-01-02 12:36 已部署**（commit `bbaf244`，沒有 Migration，重啟 9 秒，重啟前確認沒有人出航；備份 `/opt/backup/pre_blackmarket_20270102.dump`，舊映像 `farmgm-go:pre-blackmarket-20270102`，Bot 日誌 `bot_log_20270102.txt`），更新日誌「2027/01/02」已發。
- **2027-01-01（2）（玩家反映，不用 Migration）🐟 魚塘放魚選單改成按鈕翻頁，不能放魚時留著說明**：
  - 前一版把翻頁藏在「從魚簍放魚進魚塘」選單裡，不打開看不到。改成「魚簍上一頁／魚簍下一頁」按鈕（每頁 25 隻，`pondPutMenu`），拿掉選單內的翻頁選項。
  - 魚塘滿了、魚簍是空的、魚簍裡的魚都不能放時，選單留在原位、停用並寫出原因（以前整個消失）；魚塘滿了另外在按鈕上方寫要先賣魚或升級。
  - 珍稀魚、史詩魚的名額滿了時，這些魚排到最後並標 🔒（`PondCandidate.Quota`），能放的魚在第 1 頁。
  - 手機排得下：有魚簍翻頁時不放「重新整理」「釣具商店」；魚塘也超過一頁時改用一顆「魚塘下一頁」、不放「我的魚簍」；正在確認出售時不放翻頁、重新整理、商店。
  - **加成檢查**：只改畫面，沒有改任何時間或加成；`TestStackedBonuses*` 通過。
  - 測試：`TestPondPutPaged`（改寫）、`TestPondPutTranslated`、`TestPhonePondRows`、`TestPhoneFishPagesWithFish`。本機測試資料庫（0076）完整測試通過。**2027-01-01 22:40 已部署**（commit `09f344a`，沒有 Migration，重啟 10 秒，等最後一位出航的玩家回來才重啟；備份 `/opt/backup/pre_pondbtn_20270101.dump`，舊映像 `farmgm-go:pre-pondbtn-20270101`，Bot 日誌 `bot_log_20270101b.txt`），同一天的更新日誌「2027/01/01」已改成新的說明。
- **2027-01-01（玩家反映，不用 Migration）🐟 魚塘放魚可以翻頁、🤖 釣魚機的組裝選單不再消失**：
  - **魚塘放魚**：「從魚簍放魚進魚塘」原本只列前 25 隻，魚簍更多時後面的魚選不到。改成選單內翻頁（`pagedOptions`，`Panel.pondPutPage`）。魚和翻頁一起勾時只翻頁，並提示魚還沒放。
  - **釣魚機**：組裝選單原本只列現在就能組裝的組件，裝完導航 II（外海）金幣或零件不夠時整個選單會不見。改成還沒裝的都列出來，還不能組裝的標 🔒 並寫還差多少金幣、零件（`autoModuleLack`），選了只說明、不會出現確認按鈕。加速滿級時留著停用的「釣魚機加速已滿級」。
  - **加成檢查**：只改畫面，沒有改任何時間或加成；`TestStackedBonuses*` 通過。
  - 測試：`TestPondPutPaged`、`TestAutoFisherModulesStayListed`（用舊程式跑都會失敗）。本機測試資料庫（0076）完整測試通過。**2027-01-01 21:43 已部署**（commit `86a6f1e`，沒有 Migration，重啟 9 秒，重啟前確認沒有人出航；備份 `/opt/backup/pre_pondpage_20270101.dump`，舊映像 `farmgm-go:pre-pondpage-20270101`，Bot 日誌 `bot_log_20270101.txt`），更新日誌「2027/01/01」已發。
- **2026-12-30（玩家要求，不用 Migration）🎣 換釣法有加成、特殊事件醒目、釣魚畫面直接用道具、我開放的花粉**：
  - **🧭 海岸、外海也有魚群動向**（`internal/game/boat/school.go`）：海岸每 10 分鐘（依台灣時間，大家看到的都一樣）、外海每 5 分鐘（依出發時間）換一次地方。跟對釣法：稀有 +5%、史詩 +3%（外海 +5%）、上鉤等待 −10%，拉扯可以用 1 次那種釣法的 ✨ 絕招（深海也加上絕招），也算熟練度。海岸、外海沒跟對和以前一樣；小溪不變。
    - 海岸以上的「開始釣魚／再釣一次」換成 3 顆釣法按鈕，魚餌自動換好（記住海岸上次用的魚餌、假餌：`coast_bait`、`coast_lure`）。按鈕會帶著畫面的釣點（`StartFishingAt`），已經換地方時不拋竿。海岸的第一竿從魚塘開始時仍直接用上次的釣法。
    - 假餌不會比一般魚餌差：海岸的假餌加成和特殊魚餌一樣，出航的鐵板假餌和深海誘餌一樣。
    - 釣魚中心的總品質機率不含跟對的加成（要看按哪個釣法），加成寫在魚群動向那一行。
    - 管理網站可調整：`near_school_minutes`、`near_match_rare_bp`、`near_match_epic_bp`、`near_match_wait_pct`（海岸、外海）、`school_skills`。
  - **❗ 特殊事件醒目**：有遭遇或觀光客還沒選時，結算畫面換成橘色、標題寫「❗ 特殊事件」，事件說明放大並貼近按鈕，拋竿按鈕變灰；第一次按拋竿只提醒，再按一次才略過（`castGuard`）。直接生效的隨機事件也放大顯示（`FishingView.Event`，從 `Boat` 分出來）。
  - **🧰 直接用道具**：釣魚中心的裝備選單最前面、結算畫面最下面都可以直接用船上道具，用完留在同一個畫面（`FishingNext` 只更新下一竿的部分）。要先問一下的道具會換到漁船頁確認。
  - **🌼 我開放的花粉**（`lab_pollen_mine`）：列出開放中的種子、謝禮和今天借出次數，選了就關閉。從「借花粉」頁或種子庫進去；沒有空的研究槽時也能進「借花粉」頁。
  - **收入**（`TestSchoolIncomeSimulation`，要設定 `FARMGM_INCOME_SIM=1`，各 24 趟）：海岸每小時 4.6 萬 → 一直底釣 4.9 萬、跟對 9 成 5.7 萬（約 +22%）；外海一趟 13.6 萬 → 14.3 萬、15.7 萬（約 +16%）。深海加了絕招後魚價合計 35.5 萬、跟對 9 成 39.8 萬（42 趟，和之前的 35.0、39.1 萬差不多）。
  - **加成檢查**：跟對的上鉤加速 10% 算在原本的上限 −80% 裡，沒有縮短作物、加工等時間；`TestStackedBonuses*` 通過。
  - 測試：`TestCoastSchoolBonus`、`TestCoastMethodSwapsBait`、`TestUsableItemsOnFishingScreen`、`TestCoastHubAndItems`、`TestSkipEventNeedsSecondClick`、`TestEventScreens`、`TestMyPollenPage`。本機測試資料庫（0076）完整測試通過。**2026-12-30 23:20 已部署**（commit `95d4991`，沒有 Migration，重啟約 20 秒，等最後一位出航的玩家回來才重啟；備份 `/opt/backup/pre_school_20261230.dump`，舊映像 `farmgm-go:pre-school-20261230`，Bot 日誌 `bot_log_20261230.txt`），更新日誌「2026/12/30」已發。
- **2026-12-29（玩家要求，不用 Migration）🎣 依稀有度一次賣魚、魚塘直接釣魚；修正稱號與自動播種機-改選不到後面的項目**：
  - **魚簍依稀有度一次賣**：「🎒 我的魚簍」多一個可複選的選單「💰 依稀有度一次賣」，列出魚簍裡有的稀有度、隻數和總價。勾好後和選多隻魚一樣要按「確認出售」。想留史詩魚放魚塘時，勾普通、稀有就好。
    - 賣的是勾選當下的魚（用魚的 ID），之後自動釣魚機釣到的不會一起賣掉。一次最多 200 隻（`fishing.SellMaxPerAction`）。
    - 勾選改成跨頁保留；已經有勾選時，可以在「選魚」選單把想留下的取消掉。確認區先列最貴的 10 隻，並寫出賣完剩幾隻。正在確認時不顯示「全部出售」，避免按錯。
  - **魚塘「開始釣魚」**：魚塘頁直接拋下一竿，不用先回釣魚中心（`FishingService.GoFishing`）。還在釣時回到那一竿；深海、傳說海域先看提示選釣法。
  - **修正：稱號超過 24 個時選不到新拿到的稱號**：選單原本只放最舊的 24 個。現在最新的排最前面，超過 25 項時選單內翻頁。
  - **修正：自動播種機-改超過 25 種作物時選不到後面的作物**：設定頁的作物選單、解除鎖定選單都加上翻頁，有分頁時可以把一整頁都取消（`ui.Select.AllowNone`，送 `min_values: 0`）。原本儲存時，沒列在選單上的作物會全部變成「不種」；現在只改畫面上這一頁（`SetAutoPlanterCrops` 多一個 `shown` 參數）。
    - 修正前存過設定的玩家，第 26 種以後的作物可能已經變成不種，要自己到第 2 頁勾回來。
    - 自動販售機目前只有 13 個項目，沒有這個問題。
  - 手機版：魚簍、魚塘的長按鈕在放不下時改用短標籤（`btn.short`）。
  - **加成檢查**：沒有縮短任何時間；`TestStackedBonuses*` 通過。
  - 測試：`TestFishSellByRarity`、`TestPondStartsFishing`、`TestTitlesPaged`、`TestAutoPlanterPlusPaged`、`TestPhoneFishPagesWithFish`，並補了 `TestAutoPlanterPlusSettings`、`TestAbyssSchoolAndKeel`、`TestEncodeOnlySendsPresentFields`。本機測試資料庫（0076）完整測試通過。**2026-12-29 19:38 已部署**（commit `0f1dbf2`，沒有 Migration，重啟 11 秒，重啟前確認沒有人出航；備份 `/opt/backup/pre_raritysell_20261229.dump`，舊映像 `farmgm-go:pre-raritysell-20261229`，Bot 日誌 `bot_log_20261229b.txt`），更新日誌「2026/12/29（2）」已發。
- **2026-12-28（使用者要求，Migration 0076）🌠 傳說海域改成追星光、事件都可以自己選、釣魚時間和深海差不多**（取代下面移植包的看線索選釣法、引魚、傳說海域的 5 種謎題；設計見 `傳說海域_流程圖.md` v4）：
  - **三種釣法各有不同的星光**：🎈 隨波輕漂（魚價不變）、⚓ 沉入星溝（50% 亮起來 ×1.6，暗下去 ×0.5）、🎣 追逐極光（20% ×4，其他 ×0.3），沒有對錯，釣上來才知道（`boat.Bet`、`openBet`）。使用者要求不要直接寫賭：拋竿畫面只寫氣氛和魚價範圍，機率寫在「❓ 說明」和介紹網站。倍數和連竿、品相等加成相乘；大賽比重量、捐 Boss 用原價，不受影響。可在管理網站調整（`legend_bet_pct`、`legend_bet_win`、`legend_bet_lose`）。
  - **魚影只決定稀有度**，釣到哪一種看用哪種釣法（各 10 種，圖鑑會寫）。30 句線索、引魚的程式和翻譯都刪掉了；絕招每條魚都有；共鳴改成每釣上來 1 條 +1，不會歸零；熟練度釣上來就算。
  - **🌀 換層**：稀有、史詩 1 次，傳說 2 次，魚游到 8 種場景之一，三種跟法都算拉到 1 下，不會失誤或脫鉤：🎈 提竿（一定：張力回到最低、魚安靜 2 回合）、⚓ 沉竿（50% 品相 +2）、🎣 抽竿（30% 一路拉到最後 1 下，不然張力 +10）；最後 1 下一定留給收尾（`pickShifts`、`startShift`、`follow`）。
  - **🎲 遭遇**（使用者要求「事件和釣法都是賭博類型，讓玩家可以選擇」）：傳說海域沒有隨機事件（`RollEvent`），遭遇機率 10% → 15%，共 9 種，選項從左到右越來越刺激：🗝️ 發光的寶箱、🗿 海中石門（可以一直再開一道，`Encounter.Pot`、`Door`）、⚖️ 海神的天秤（共鳴）、🐋 鯨魚的歌（眼前的魚影）、👻 幽靈船長的貝殼（付金幣）、🪞 星光之鏡（剛釣到的魚價），加上老漁夫、歌聲、流星；章魚和起霧改成只在其他釣點。畫面不寫「賭」（老漁夫的「賭金」也改成「押金」），機率寫在說明頁和介紹網站。5 種謎題（`puzzles.go`）和翻譯已刪除。`encounter_weights` 變成 14 個（正式環境沒有存過釣魚設定，不受影響）。
  - **時間**：`legend_pulls` 5 → 2，和深海一樣。正式環境第一天 2 趟 8 人實測：普通 37 秒、稀有 61、史詩 84（深海 24、25、29），因為每次讀描述要多花約 8 秒，而且釣法、引魚只有一半多選對。改完後模擬是 17～23、21～23、25～28 秒。
  - **收入**：不會再選錯，魚價不變時一趟約 100 萬，所以 30 種幻想魚的售價 ×0.6（**Migration 0076**，只改沒動過的價格；已經釣到的魚不變）。一趟淨收入（含遭遇）：隨波輕漂約 62 萬、沉入星溝 61 萬、追逐極光 69 萬；遭遇一趟約 9 次、直接給的金幣約 1.7 萬。捐世界 Boss 的釣點係數同時 58 → 35，每條魚的積分不變。
  - 出航頁的魚餌提醒 40 → 60 個（`boat.LegendBaitWarn`）。4 人滿載約 250 條，基礎魚艙 200 格會滿。
  - **加成檢查**：沒有動到縮短時間的加成，`TestStackedBonuses*` 通過。
  - 測試：`TestLegendBets`、`TestLegendBetPrice`、`TestLegendAnyMethod`、`TestShift`、`TestLegendPaceLikeAbyss`、`TestLegendEncounterOdds`、`TestLegendEncounters`、`TestGateKeepsGoing`、面板與翻譯測試；Migration 升、降、再升都跑過。完整測試通過。**2026-12-29 00:18 已部署**（commit `d536f5a`，Migration 0076，中斷 25 秒，重啟時沒有人在出航；備份 `/opt/backup/pre_0076_20261229.dump`，舊映像 `farmgm-go:pre-0076`，要先降版到 0075 才能換回去；Bot 日誌 `bot_log_20261229.txt`），更新日誌「2026/12/29」已發。
  - 攻略「🌠 傳說海域攻略」：新版 2026-12-29 已發到公告頻道；2026-12-28 22:48 發的舊版在部署時已經不在頻道裡。
- **2026-12-28（使用者要求，移植包 `farmgo-main_移植包_20261228.zip`，不用 Migration）🎲 釣魚遭遇：要玩家自己選的小事件**（規則 `game/boat/encounters.go`、服務 `services/encounters.go`、面板 `bot/pages_encounter.go`、謎題 `game/boat/puzzles.go`）：
  - **什麼時候出現**：自己手動釣到魚、而且沒有發生原本的隨機事件時擲骰，小溪 4%、海岸 5%、外海和深海 6%、傳說海域 10%；不會連續兩次一樣，新手期（前 20 條）和自動釣魚機不會有。
  - **8 種**：📦 三個漂流箱、🐙 章魚猜拳、🦦 水獺換石頭、🧓 老漁夫的挑戰（這 4 種小溪也有）；🌫️ 起霧了、🐢 受困的海龜、🧜 遠處的歌聲、🌠 流星劃過（海岸、外海、深海；起霧了在傳說海域也有）。
  - **🧠 傳說海域只出現要動腦的**（使用者要求）：章魚、老漁夫、起霧，加上 5 種謎題——🗝️ 會說話的寶箱（推理，答對 1 個船上道具）、🗿 石門的密碼（數字規律，金幣）、⚖️ 海神的天秤（排輕重，共鳴 +2）、🐋 鯨魚的歌（下一個音，魚影至少史詩）、👻 幽靈船長的珍珠（算單價，金幣）。答錯會說出答案，接下來 3 竿上鉤變慢。
  - **謎題的產生**：題目由種子算出來（`NewPuzzle(code, seed)`），漁船狀態只存種子和答案；每種各 5,000 題用另外寫的解題程式確認只有一個答案，答案位置平均。
  - **不強迫**：選項在結算畫面最下面自己一列，「再釣一次」的位置不變；不選就直接釣下一竿，沒有損失。章魚、起霧看描述就選得對，正確答案只留在後端。
  - **存放**：`boat.State` 的 `encounter`（綁定那一竿的 ID，選過或拋下一竿就清掉）、`last_encounter`、`dare`；挑戰的獎金拋竿時移到那一竿的 `boatInfo.dare`，只算一竿。
  - **金幣紀錄**：`fish_sell`／`event_<代碼>`，老漁夫的賭金是 `fishing_buy`／`event_dare`；釣魚經濟儀表板都算在「隨機事件」。
  - **設定**（管理網站「🎣 探險與釣魚」的漁船卡片）：`encounter_bp`（填 0 就是關掉）、`encounter_weights`、`encounter_gold`。
  - **加成檢查**：沒有新增縮短時間的加成；「魚群經過」「幸運浮標」「水母群」沿用原本的效果和上限。
  - **收入**（模擬，`FARMGM_INCOME_SIM_ENCOUNTERS=1`，提示看對 9 成）：深海一趟約 +1.1 萬（+3%）、傳說海域一趟淨約 63 萬（140 趟，謎題對 9 成、每題想 12 秒；沒有遭遇時 62 萬，差距在誤差內）；海岸每小時 +2,800（+5%）、小溪每小時 +740。
  - 測試：`encounters_test.go`（規則、服務）、`puzzles_test.go`、`TestLegendPuzzles`、`panel_encounter_test.go`、`TestEncounterEnglish`。本機測試資料庫（0075）完整測試通過。已部署：和傳說海域同一次（2026-12-28 17:52）。
- **2026-12-28（使用者要求，移植包 `farmgo-main_移植包_20261228.zip`，Migration 0075）🌠 傳說海域、深海的魚群動向**（設計與流程圖見 `傳說海域_流程圖.md`；規則 `game/fishing/legend.go`、`game/boat/legend.go`，服務 `services/legend.go`，面板 `bot/pages_legend.go`）：
  - **傳說海域（釣點 4）**：只能組隊去，1～4 人，每人每天 1 次，也算在每天 3 次裡（`legend_day`，出發時鎖定農場後再檢查）。船長農場 Lv.16＋漁船 Lv.6 或 1 張出航券（傳說海域），船員 Lv.13，出航費 30,000。要帶鐵板假餌和深海誘餌以上兩種餌。
  - **釣法玩法**：看魚影選釣法（正確的釣法＝魚的水層，`HomeMethod`）→ 引魚 → 拉扯（換層、絕招）；連續選對 5 條「共鳴」讓下一個魚影至少史詩。選錯只釣到普通魚；上鉤後放棄，下一個一定是普通魚。答案只留在後端，畫面只收到描述。
  - **30 種幻想魚**：浮釣、底釣、路亞各 10 種。不能放魚塘、不會出現在自動釣魚機、委託和釣魚大賽；收藏家、博物學家、釣魚大師不算這些魚。世界 Boss 係數 58。
  - **漁船 Lv.6 星海方舟**：3,000,000 金幣＋🌠 星海龍骨 ×25＋農場 Lv.16。龍骨在深海、傳說海域釣魚掉（3%、保底 40 條、每天最多 2 個，Lv.6 後不再掉）。舊的 5 格 `prices`、`farm_levels` 設定會自動補第 6 格。
  - **出航券（傳說海域）** `ticket_legend`：釣魚大賽冠軍 1 張、拍賣出航補給箱 1 張、管理網站「調整背包」發放。
  - **深海**：魚群每 5 分鐘換地方（`SchoolAt`，由出發時間算出，全船相同），跟對釣法稀有、史詩各 +5%、上鉤等待 −10%，沒跟對 +20%；深海開放浮釣（叫「懸浮釣」），鐵板假餌有和深海誘餌一樣的稀有度加成。深海、傳說海域出發後不自動拋第一竿。
  - **釣法熟練度**：選對而且釣上來 +1，100／300／1,000 次各給一個稱號（共 9 個）；另有成就「傳說漁人」「幻想圖鑑」。
  - **修正既有問題**：`mergeState` 存檔時，歸零的欄位（招式、剩餘回合等）沒有清掉，鑽洞、衝刺、纏線這類招式存檔後不會結束。現在會先清掉舊欄位再寫。所有釣點的拉扯都會變得正常（`TestMoveEndsAfterSave`）。
  - **加成檢查**：深海跟對的上鉤加速 10% 算在原本的上限 −80% 裡；沒有新增作物、加工的縮短時間加成。
  - **收入**（`TestLegendIncomeSimulation`，要設定 `FARMGM_INCOME_SIM=1` 才跑）：傳說海域對 9 成一趟平均淨賺約 64 萬、每竿 41 秒（170 趟）；深海一直底釣 35.0 萬（和現在一樣）、跟對 9 成 39.1 萬（魚價合計，各 230 趟）。
  - 測試：`legend_test.go`（規則、服務）、`panel_legend_test.go`、`TestLegendTextTranslated`、`TestSiteFullyTranslated` 等。本機測試資料庫（0075）完整測試通過；0075 升版、降版、有玩家資料時停止降版都實測過。**2026-12-28 17:52 已部署**（commit `8e440d8`，Migration 0075，中斷 28 秒；備份 `/opt/backup/pre_0075_20261228.dump`，舊映像 `farmgm-go:pre-0075`，要先降版到 0074 才能換回去；Bot 日誌 `bot_log_20261228.txt`），更新日誌「2026/12/28」已發。上線時沒有發 `ticket_legend`，在有人拿到出航券或漁船 Lv.6 之前沒有人能開船。
- **2026-12-28（使用者要求，移植包 `farmgo-main_移植包_20261228.zip`，不用 Migration）🎣 釣魚道具和增益互相衝突的地方**：
  - **大漁汛 × 魚群經過**：大漁汛沒有普通魚可以換掉，魚群加的稀有魚會擠掉史詩、傳說的機率。大漁汛期間不用魚群，竿數留到之後（`boat.State.KeepSchool`；拋竿、機率表、增益總表都一樣）。
  - **幸運浮標 × 魚群經過**：用浮標的那一竿不扣魚群的竿數。
  - **寵物零食 × 自動釣魚機**：小鳥的加成改看每條魚釣到的時間（`petPctAt`），不是結算的時間。使用寵物零食、領回歸禮包的零食效果前先結算一次。
  - **誘魚粉 × 海豚帶路**：海豚帶路期間誘魚粉照常有效，但不扣竿數。
  - **誘魚粉 × 海鮮鍋**：上鉤等待已經到上限 -80% 時，盛一碗的按鈕上方會提醒海鮮鍋吃了不會更快（`biteCapped`、`StewDone.BiteCap`），還是可以吃。
  - **加成檢查**：沒有新增或調高任何縮短時間的加成；`TestStackedBonuses*` 通過。
  - 測試：`TestSchoolKept`、`TestDolphinKeepsPowder`、`TestTideKeepsSchool`、`TestAutoFisherPetTreatByCatchTime`、`TestSeafoodStewWarnsAtBiteCap`、`TestStewPageTranslated`。本機測試資料庫（0074）完整測試通過。已部署：和傳說海域同一次（2026-12-28 17:52）。
- **2026-12-22（使用者要求，不用 Migration）漁船 Lv.1 降到 50,000**：`fishing_boat` 預設值的 `prices` 第 1 級 150,000 → 50,000（其他等級不變）。正式環境沒有存過 `fishing_boat` 設定快照，改預設值就會生效。介紹網站漁船表讀取失敗時的預設值、`釣魚深化_流程圖.md` 一起改。已經用 150,000 買過的玩家退回差額（使用者決定）：`AdminService.RefundBoatPriceCut`（`services/boat_refund.go`，依交易紀錄「漁船升到 Lv.1 …」實際付的金額退回比現在價格多的部分，交易沿用 `buy_item`、金幣為正；寫 `admin_actions`（`boat_lv1_refund`），只能執行一次），由 `cmd/farmgm-tool boat-refund [-apply]` 執行。測試：`TestRefundBoatPriceCut`。

### 2026-11-15：自動販售機販售項目、季節輪替、商店分類

- **自動販售機販售項目**：「🎒 背包」有自動販售機時多一個複選選單（第 4 列），勾選要自動賣的東西：每種一般作物、「雜交作物（全部）」（不個別列出，避免洩漏還沒發現的配方）、「自動釣魚機的魚」。設定記在 `farm_tools.settings.sell_only`（自動販售機那一列），沒有這個設定或全部勾選時全部都賣；沒勾的作物收成時放進倉庫（倉庫滿了不能收成），沒勾魚時自動釣魚機的魚放進魚簍。改設定前先結算自動釣魚。`services/autoseller.go`（`AutoSeller`、`SetAutoSellerItems`、`autoSells`）。
- **季節輪替**：不再依台灣月份，改成從 2026-11-15 00:00（台灣時間）的冬季開始，每 14 天依序冬 → 春 → 夏 → 秋（`seasons.Epoch`、`RotationDays`、`Rotation`、`NextChange`）。`NowText` 加上下次換季的日期；網站 `seasons` 改成 `rotation_days`、`order`、`next_at`、`next_text`（拿掉 `months`）。
- **商店分類**：農場商店分成「🌰 種子」「🧪 道具」「💎 工具與倉庫」三個分類（第 4 列按鈕），種子每頁 6 種、可以翻頁（第 3 列），選單只列目前分類／頁面的商品；換分類時取消選取的商品。
- **排行榜顯示農場名稱**：個人／伺服器排行、釣魚排行、世界王與競賽的個人貢獻改顯示農場名稱（`players.display_name` 是註冊時的名稱，改農場名稱後不會更新）；後台監控仍顯示玩家名稱。

## 正式環境切換（2026-11-12）

- VPS `/opt/fmgonew` 為本專案（GitHub `kurumicute/farmgo`），在 `/opt/farmgm`（Python 專案）以覆寫檔啟動：
  `docker compose -f docker-compose.yml -f ../fmgonew/deploy/docker-compose.go-web.yml -f ../fmgonew/deploy/docker-compose.go-bot.yml -f ../fmgonew/deploy/docker-compose.redis.yml up -d --wait redis web site bot`
  **之後在 VPS 執行任何 `docker compose` 都要帶這四個 `-f`**，否則會被換回 Python 版。更新 Go 版：`cd /opt/fmgonew && git pull && docker build -t farmgm-go:latest .`，再執行上面的指令。
- **Migration 改由 Go 專案執行（2026-12-04）**：`migrations/` 不再依賴 Python 專案的程式（`env.py` 直接讀 `DATABASE_URL`），也不必再複製到 Python 專案。
  另有一個只裝 alembic 的映像（`migrations/Dockerfile`）與覆寫檔 `deploy/docker-compose.migrate.yml`（profile `migrate`，平常的 `up -d` 不會啟動）。
  先備份資料庫，再在 `/opt/farmgm` 用同樣的四個 `-f` 加上 `-f ../fmgonew/deploy/docker-compose.migrate.yml` 執行 `run --rm --build migrate`（升級到最新）；
  `run --rm migrate current` 看版本、`run --rm migrate downgrade 0051` 降版。容器用主機網路，才連得到 `.env` 裡只綁本機的資料庫。
  Python 版的 migrations 從此不再更新：要改回 Python 版之前，先用這裡的 downgrade 降回 Python 版最後的版本。
- `.env` 沿用 VPS 原本的檔案；PostgreSQL 容器與資料卷 `farmgm_farmgm_pgdata` 沒有重建。切換前備份 `/opt/backup/pre_go_switch_20261111_235922.dump`（本機另存 `farmgm\backups\`）。
- 切換後確認：玩家 50、農場 50、Migration 0038，交易紀錄持續增加；web、site、bot、redis 健康，介紹網站對外正常；Bot 同步 18 個全域指令，Lavalink 已連線。
- 改回 Python：只要沒有玩家做過新果醬，在 `/opt/farmgm` 執行 `docker compose up -d --build web site bot`（不加覆寫檔），再 `docker compose stop redis`。

## 目錄結構

| 路徑 | 對應 Python | 說明 |
| --- | --- | --- |
| `cmd/farmgm-web` | `app/main.py` 的 `run()` 與 lifespan | 監控／管理網站的程式進入點：讀設定、啟動檢查、管理員登入、背景結算、優雅關機 |
| `cmd/farmgm-hash-password` | `app/hash_password.py` | 產生 `ADMIN_PASSWORD_HASH`（隱藏輸入；Windows 與 Linux 以標準庫關閉回顯，不新增依賴） |
| `internal/clock` | `app/clock.py` | `Clock` 介面、系統時鐘、測試用 `Manual` 時鐘（起點 2026-01-01 UTC）、`TaipeiTZ` |
| `internal/config` | `app/config.py` | 讀 `.env`＋環境變數（環境變數優先、空值視為未設定、未知設定忽略），只保留農場設定；`String()` 遮蔽機密 |
| `internal/numfmt` | — | 與 Python 一致的千分位、`round()`（四捨六入五成雙）、`//`、`%` |
| `internal/game/*` | `app/game/*` | 17 個規則套件：gameerr、balance、rules、featurecfg、genetics、events、seasons、checkin、pets、specialshop、achievements、exploration、ruins、fishing、worldboss、news、ranking |
| `internal/db` | `app/db/session.py`、`txcache.py`、`catalog_cache.py`、`check.py` | pgx 連線池、`Tx`（對應 Session，支援 SAVEPOINT）、一鍵操作的快取與延後寫入、讀取快取、目錄快取、Migration 版本檢查 |
| `internal/db/models` | `app/db/models.py` | 60 張表的 struct（`db` tag），約束與 server_default 寫在註解 |
| `internal/repositories/*` | `app/repositories/*` | 29 個 repository；`repotest` 是測試專用夾具 |
| `internal/services` | `app/services/game_service.py`、`ranch_service.py`、`exploration_service.py`、`fishing_service.py`、`social_service.py`、`community_service.py`、`ranking_service.py`、`world_boss_service.py`、`news_service.py`、`progress_service.py`、`admin_service.py`、`progress_admin.py`、`activity.py`、`dto.py`、`monitor_service.py` | GameService（玩家、農場、群組轉移、種植／收成／一鍵操作、販售、擴建、賭場、道具、背包、品質設定）、RanchService（建築、動物、加工訂單、商品販售、寵物）、ExplorationService（山洞探險、古代遺跡修復與守護者、機器、假幣、種子製造機、培育器、自動收割／加工）、FishingService（釣具商店與裝備、拋竿／拉竿／拉扯、防腳本、魚簍、販售、分享、圖鑑、排行榜）、SocialService（群組、Discord 伺服器與帳號對應、偷菜、防守設施、巡查券、傳聞挖寶、個人排行榜）、CommunityService（群組任務、群組競賽的建立／取消／結算與領獎）、RankingService（群組總排行、期間排行、排名獎勵規則與每日／每週／每月結算、背景結算鎖）、WorldBossService（世界 Boss 查看、捐獻、排行、領獎、背景推進與排程產生、管理員建立／修改／暫停／結束、固定週期排程）、NewsService（農場日報與快取）、ProgressService（每日簽到、圖鑑、成就與稱號、歡迎回來摘要、溫室／每週特賣／稱號商店）、AdminService（作物／動物種類、魚種與釣具、釣魚設定、限時事件、新功能規則設定，以及調整單一玩家的金幣、等級、背包、土地、作物、建築、動物、所屬群組、溫室、寵物、稱號、簽到、成就、圖鑑、每週特賣）、任務與競賽計分、DTO；MonitorService（監控網站的唯讀查詢）、`Retrier`（死結重試）、`OrderedMap`（保留順序的 JSON 物件） |
| `internal/dbtest` | `tests/conftest.py`（部分） | 測試資料庫連線與每個測試前的資料清空（依外鍵順序 DELETE、序號歸 1）；`dbtest.SQL` SQL 計數器 |
| `internal/services/svctest` | `tests/conftest.py`（部分） | 服務層與網站測試共用的夾具：基準品質設定、測試用作物生長時間、目錄重設 |
| `internal/auth` | `app/auth.py` | 管理員密碼雜湊（scrypt，與 Python 雜湊互通）、記憶體 session、登入失敗鎖定 |
| `internal/site` | `app/site/server.py` | 介紹網站：彙總統計、操作手冊資料（`/api/guide`）、結果快取、靜態檔（`static` 是 Python `app/site/static` 的原樣複製，以 `go:embed` 打包，帶 ETag） |
| `cmd/farmgm-site` | `app/site/__main__.py` | 介紹網站的程式進入點（預設 Port 24444） |
| `internal/bot` | `app/discord_bot/runner.py`、`commands.py`、`panels.py` | Discord Bot：`PlayerMessage`（錯誤 → 玩家訊息）、`Runner`（同時處理中的工作上限）與 `Call`（每個服務呼叫的死結重試）、`Commands`（/farm、/help）、`Panel`（面板框架 `panel.go`、顯示工具 `format.go`、頁面 `pages_*.go`） |
| `internal/bot/ui`、`ui/uitest` | discord.py 的 Embed、View、Button、Select、Modal、Interaction | 互動抽象層：面板只依賴它，正式環境由 discordgo 轉接、測試用 `uitest` 模擬（Python FakeInteraction） |
| `internal/bot/latency`、`internal/bot/render` | `latency.py`、`render.py` | 面板延遲統計；文字訊息分段（程式碼區塊、2000 字限制、太長改附件） |
| `internal/bot/farmimage` | `app/discord_bot/farm_image.py`、`farm/` | 農田、建築畫面與固定場景的 PNG；`farm/` 是 Python 素材的原樣複製（不含說明檔），以 `go:embed all:farm` 打包（約 21 MB，Bot 的執行檔會變大）；`pillow.go` 移植 Pillow 的合成與縮放，`quantize.go` 移植 FASTOCTREE 減色 |
| `internal/bot/discordio` | `app/discord_bot/bot.py` 與 discord.py | discordgo 轉接層：`ui.Interaction` 的實作、訊息與元件的 JSON、Bot 本體（連線、同步指令、伺服器對應群組、互動分派、背景結算與延遲彙總） |
| `internal/cachebus` | （Go 版新增） | 選用的 Redis Pub/Sub：各程序同步清空目錄與規則設定的快取 |
| `i18n` | （Go 版新增） | 中英文切換：`T`／`Tc`（以 key 取字串）、`Text`（以中文原文查 `en.text.json`）、`Fallback`（送出前用 `strings.Replacer` 逐詞補翻譯）、`Resolve`（玩家選的語言 → Discord 用戶端語言）；語言經 `ctx`（`WithLang`／`LangOf`）傳到服務層。JSON 以 `go:embed` 打包；放在專案根目錄方便直接編輯，所以 `.dockerignore`、`Dockerfile` 都要列出 `i18n/` |
| `cmd/farmgm-bot` | `app/discord_bot/__main__.py` | Discord Bot 的程式進入點（只有農場，不含音樂） |
| `Dockerfile`、`deploy/` | Python `Dockerfile`、`docker-compose.yml` | Go 版映像與分階段上線的 compose 覆寫檔 |
| `internal/web` | `app/main.py`、`app/api/monitor.py`、`app/api/auth.py`、`app/api/admin.py` | 網站：Host 檢查、安全標頭、監控 API、WebSocket、登入、管理 API 與本文驗證（`schema.go`）（`static/monitor` 是 Python `app/web` 的原樣複製，以 `go:embed` 打包） |

## 設計原則

- **資料庫 schema 不變**：與 Python 版共用同一個 PostgreSQL。Migration 仍由 Python 專案的 Alembic 管理。Go 只檢查 `alembic_version` 是否等於 `db.AlembicHead`（0038），不會建表或改結構。Python 新增 Migration 時，Go 要同步修改。2026-11-13 起為 0039（種子實驗室，Go 版新增的 Migration），2026-11-15 起為 0040（種子實驗室育苗），同日再到 0041（自動釣魚機與魚簍升級）、0042（實驗室擴充與農場裝飾），2026-11-17 起為 0043（加工設施升級），同日再到 0044（送禮與互助），2026-11-18 起為 0045（兔子、小鳥、刺蝟），2026-11-19 起為 0046（金幣回收第二波），同日再到 0047（玩家介面語言），2026-11-20 起為 0048（品評會）。
- **逐行對照 Python**：
  - 錯誤訊息、常數、繁體中文註解照搬。
  - 數值運算用 `numfmt` 保持與 Python 相同的結果。
  - Python 的 `None` 以 nil 指標或 `""` 表示，在各函式的註解中說明。
  - dict 順序有意義時，用 `*Order` 切片保留。
- **SQL 一律參數化**：欄位名稱只能是程式常數（`db.UpdateByID` 等工具會檢查識別名稱）。
- **機密不寫入程式或日誌**：連線失敗只回報錯誤類型，不顯示連線字串。

## 與 Python 版行為不同之處（重要）

1. **沒有 ORM autoflush**：Python 修改物件屬性後靠 flush 寫入的地方，Go 一律寫明確的 UPDATE／INSERT。第 3 階段移植服務層時，這是最容易漏掉的地方。
2. **時間**：
   - `timestamptz` 一律讀回 UTC，比較時要用 `Equal`，不要用 `==`。
   - DATE 欄位讀回後用 `db.TaipeiDate` 轉成台灣日期，寫入時用 `db.DateParam`。
   - game 套件中的日期一律是「台灣時間 00:00 的 `time.Time`」。
3. **釣魚 Session 的 `state`**：資料層保留原始 JSON（`json.RawMessage`），未知欄位不會遺失。規則套件的 `fishing.State` 是固定欄位的 struct，服務層寫回時要注意不要丟失 Python 另外存的欄位。2026-11-10 拉扯改版新增的 `start_distance`、`need`、`progress`、`dodge_at`、`slack` 已加入；改版前的舊 Session（沒有 `need`）在 `Step` 開始時補上（Python `_upgrade_legacy`），寫回時 `dodge_at` 是 `[]`。
4. **讀取快取回傳的切片**：與快取共用，呼叫端不可修改。Python 回傳的是複本。
5. **map 沒有順序**：
   - 簽到獎勵文字同一天有多種道具時，改依道具商店的順序排列。
   - 成就、世界 Boss 設定同時有多個錯誤時，第一個回報的錯誤可能和 Python 不同。
6. **農場日報的亂數**：另外實作了與 CPython 相同的 Mersenne Twister。日報文字與傳聞結果已和 Python 實際輸出逐字比對，結果一致（`internal/game/news/testdata/python_reference.json`）。
7. **釣魚、山洞的測試亂數**：測試使用 Go 的亂數，序列與 Python 不同，但斷言與統計門檻相同。

## 測試

```powershell
go vet ./...
go test -p 1 ./...     # -short 會縮減釣魚模擬次數
```

- **最後一次實際結果**（2026-11-11）：
  - `go test -p 1 -count=1 ./...` 共 **691 個測試全部通過**，0 失敗、0 略過（`-short` 也通過；`go vet` 在 Windows 與 GOOS=linux 都無問題）。資料庫測試是對 PostgreSQL 16、schema 0038 執行的。各套件與對應的 Python 測試：
    - **game、config、db、repositories 等（第 1、2 階段）**：Python 不需要資料庫的純規則測試、資料層冒煙測試，以及 `test_database.py` 的啟動檢查 2 個（含連線失敗不洩漏密碼）。
    - **services 339 個（第 3 階段；另含 0038 同步新增的 2 個：`test_ranch.py` 的 test_craft_queue_limit_and_can_make、`test_items.py` 的 test_earthworm_speeds_up_crops_already_growing）**：
      - 服務：`test_game_service.py` 22、`test_ranch.py` 22（另 1 個監控 API 在 web）、`test_pets.py` 3＋狗擋偷菜 1、`test_exploration.py` 24、`test_ruins.py` 4、`test_fishing.py` 20、`test_fishing_guard.py` 6、`test_social.py` 19、`test_defense.py` 13（另 1 個監控 API 在 web）、`test_home_group.py` 7、`test_group_transfer.py` 8＋群組排行 1、`test_luxury_items.py` 9、`test_community.py` 14、`test_ranking.py` 7、`test_world_boss.py` 28、`test_news.py` 4、`test_checkin.py` 4、`test_achievements.py` 5、`test_codex.py` 4、`test_feedback.py` 5、`test_special_shop.py` 4、`test_admin.py` 15、`test_progress_admin.py` 11。
      - 收尾：`test_bulk_actions.py` 5、`test_gamble.py` 5、`test_batch.py` 4＋`test_discord_bot.py` 的 RetryingService 1、`test_farm_stats.py` 4（排行比對 12 組子測試）、`test_items.py` 7、`test_genetics.py` 13、`test_new_catalog.py` 4、`test_seasons.py` 2、`test_database.py` 4（約束 8 組子測試）、`test_perf_batching.py` 10、監控唯讀交易 1。
      - 管理功能改寫成服務層測試：`test_fishing_api.py` 2、`test_seasons.py` 1、`test_new_catalog.py` 1。另有 Go 版自己的測試約 15 個（RunBatch、`updated_at`、Python 數值行為、重試等）。
    - **auth 6 個（第 4 階段）**：`test_auth.py` 單元測試 4 個、與 Python 雜湊互通 1 個、成功登入清除失敗次數 1 個。
    - **web 35 個（第 4 階段）**：`test_monitor_api.py` 18 個、`test_auth.py` 的 API 測試 4 個、`test_ranch.py`／`test_defense.py` 的監控 API 各 1 個、Go 版的登入本文驗證、管理 API 驗證順序、監控端點形狀與鍵順序各 1 個；監控第三批 8 個（`monitor3_test.go`）：`test_fishing_api.py` 的監控測試 2 個、`test_ranking.py` test_ranking_api 的監控部分 1 個、`test_world_boss.py` 的 test_monitor_projection_is_read_only 與 test_admin_website_manages_boss／test_admin_website_schedules 的監控部分共 3 個（活動、排程、排名規則改經服務建立），以及 Go 版的釣魚目錄鍵順序、只接受 GET 與路徑參數驗證 2 個。
    - **web 管理 API 9 個（`admin_test.go`）**：`test_admin.py` 的 test_admin_api_end_to_end、test_admin_transfer_group_api，`test_community.py` 的 test_admin_api_and_monitor，`test_genetics.py` 的 test_genetics_web_api，`test_fishing_api.py` 的 test_admin_writes_require_login_and_header、test_admin_gear_and_settings，`test_progress_admin.py` 的 test_api_requires_login_and_works；Go 版的本文型別驗證（22 種錯誤都回 422 且不寫管理紀錄）與日期時間解析各 1 個。
    - **web 管理 API 第三批 4 個（`admin_boss_test.go`）**：`test_ranking.py` 的 test_ranking_api、`test_world_boss.py` 的 test_admin_website_manages_boss、test_admin_website_schedules（都是完整移植，含管理 API），以及 Go 版的巢狀本文（設定、獎勵）驗證與 date 欄位格式 1 個。web 合計 48 個。
    - **game/worldboss 新增 1 個**：`DefaultItemOrder` 與預設設定的指定物品一致。
    - **site 19 個（`internal/site`）**：`test_site.py` 全部 16 個、`test_world_boss.py` 的 test_site_shows_world_boss_guide、test_site_guide_follows_live_global_boss，以及 Go 版的靜態檔 ETag／304／404／405 1 個。另外以 Python `build_guide` 實際輸出比對 Go 的 `/api/guide`（4 種資料庫狀態），所有值都相同（比對腳本只在當時使用，沒有放進專案）。
    - **cmd/farmgm-site 2 個**：設定轉換（支援連結預設官方群組、只有設定 MUSIC_BOT_TOKEN 才有音樂 Bot 邀請連結），以及以測試資料庫實際啟動與關閉。config 新增 1 個（音樂設定的驗證，Token 不保存）。
    - **game/fishing 24 個**：依 Python 新版 `test_fishing_rules.py` 改寫（拉幾下、只按收線的腳本釣不到、強制竄動、連續收線、等待與放線、最後一下、竄動、舊 Session、結果）；移除 Python 已刪除的舊規則測試。
    - **bot 12 個（第 5 階段第 1 批）**：`test_latency.py` 的 test_percentile_and_summary、`test_discord_bot.py` 的 test_retrying_service_only_retries_deadlocks（含 player_message）、test_database_outage_reports_safe_message（以連不上的資料庫確認訊息）、test_long_output_is_split_or_attached 的分段部分；Go 版：`ui` 5 個（列與元件上限、custom_id 重新綁定與舊 ID 失效、擁有者檢查、同一面板的回呼依序執行與自動 defer、對話框只能送出一次、逾時與錯誤處理）、並行上限、訊息跳脫與分段。`ui` 另外在 Linux 容器中以 `-race` 跑過，沒有資料競爭（Windows 沒有 C 編譯器，無法用 -race）。
    - **bot/farmimage 17 個（第 5 階段第 2 批）**：`test_farm_image.py` 全部 14 個；Go 版：拼好的畫面與 Python 逐像素相同（6 種畫面：混合作物、預先產生圖補標記、寵物草地、16 格、變種與新作物、建築畫面含動物與泡泡；以 Python 實際輸出的 SHA-256 比對）、減色後每個像素的顏色與 Pillow 相同（4 種）、`PlotsFromStatus`。
    - **bot 面板 20 個（第 5 階段第 3 批，`panel_test.go`）**：`test_discord_panel.py` 的 test_default_registration_is_short、test_welcome_in_dm_and_named_creation、test_open_panel_expired_interaction_is_ignored、test_rename_farm_from_help_page、test_only_owner_can_use_panel、test_timeout_disables_panel、test_large_farm_fits_discord_limits（農田、總覽）、test_overview_lists_crops_and_times、test_pages_attach_images（已移植的頁面）、test_fast_pages_reply_directly_without_defer、test_slow_page_defers_first、test_slow_action_shares_reply_budget、test_unchanged_image_reuses_existing_attachment（以總覽／農田的同一張圖改寫）、test_open_panel_sends_farm_image、test_missing_assets_fall_back_to_text、test_upgrade_button_disabled_at_max_plots、test_upgrade_adds_one_plot…（登記順序的部分改為檢查送出時已登記）、test_help_has_official_guild_link、test_farming_loop_with_buttons（第 4 批補上販售部分）；Go 版：背包的假幣兌換（數量按鈕、超過持有的按鈕不顯示、自訂數量的範圍檢查、全形數字）。測試用的玩家操作工具（`player`：click、choose、modal、goPage）對應 Python 的 Player。
    - **bot 面板第 4 批 8 個（`panel_shop_test.go`）**：`test_discord_panel.py` 的 test_shop_quantity_picker_and_custom_amount、test_sell_picker_and_errors_show_inline、test_sell_ticked_items、test_sell_ticked_sells_shown_quantity_and_reports_failures、test_shop_keeps_selection_and_shows_holdings、test_shop_single_select_and_readable_prices、test_shop_luxury_confirm_and_warehouse，以及 `test_latency.py` 的 test_panel_records_open_goto_and_act；另外 test_farming_loop_with_buttons 補上販售部分、test_pages_attach_images 加上商店頁，`ui` 的元件測試加上複選選單。另以 Python 實際輸出比對同一情境 18 個步驟（商店、購買、奢侈品確認、倉庫擴大、價格、品質、販售、單項／勾選／全部賣出），畫面文字、按鈕與選單（標籤、emoji、列、停用、樣式、選項與預設值、複選上下限）全部相同（比對腳本只在當時使用，沒有放進專案）。
    - **bot 面板第 5 批 8 個（`panel_ranch_test.go`）**：`test_discord_panel.py` 的 test_animals_and_craft_pages、test_craft_buttons_follow_ingredients_and_queue、test_casino_bet_from_panel、test_casino_loss_and_overview_events 的賭場部分（活動顯示已由總覽測試涵蓋；另加自訂下注數量與數量自動降到持有數），`test_pets.py` 的 test_panel_adopt_and_upgrade；Go 版：收集全部動物、領取完成的加工品與原料不足提示、防守頁（購買設施與巡查券、調整守護範圍的對話框、防守紀錄與巡查的私密回覆，Python 只有 CMD 測試）。test_pages_attach_images 加上動物、加工、建造、賭場頁。
    - **bot 面板第 6 批 13 個（`panel_social_test.go`）**：`test_discord_panel.py` 的 test_every_page_renders（已移植的 25 頁；釣魚、進度、特賣、遺跡等子面板隨第 7 批加入）、test_steal_from_panel_only_same_guild、test_steal_by_choosing_player_and_plot、test_leaderboard_switches（另加排名獎勵頁）、test_group_transfer_from_panel、test_error_screen_hides_page_and_returns_with_selection、test_cave_entry_areas_and_explore、test_cave_other_area_blocked_while_exploring、test_cave_double_click_starts_once（改為同一按鈕連送兩次，見下方差異）、test_cave_players_are_independent（別人不能操作面板已由 test_only_owner_can_use_panel 涵蓋）、test_machines_page_build_and_fake_coin_exchange 的機器部分（假幣兌換已由背包測試涵蓋；另加停用／啟用機器）；Go 版：任務競賽頁（沒有任務、沒有已結算競賽、沒選競賽的錯誤畫面）、操作紀錄頁。
    - **bot 面板第 7 批 25 個（`panel_progress_test.go`、`panel_boss_test.go`、`panel_fishing_test.go`）**：`test_special_shop.py` 的 test_panel_special_shop；`test_achievements.py` 的 test_panel_claim_and_choose_title（另加改回不顯示稱號）；`test_checkin.py` 的 test_panel_auto_checkin_once；`test_feedback.py` 的 test_panel_shows_codex_hint_in_gold；`test_discord_panel.py` 的 test_ruins_page_donate_with_buttons、test_ruins_guardian_attack_from_panel；`test_world_boss.py` 的 test_panel_donate_flow_and_double_click、test_panel_other_guild_cannot_see_event、test_panel_boss_image_only_in_intro_area、test_panel_concurrent_double_click_no_error、test_panel_fish_multi_select_donates_all；`test_discord_fishing.py` 全部 11 個（test_fishing_pages_render_within_component_limits 合成一個測試跑 5 頁）；`test_fishing_guard.py` 的 test_panel_shows_check_and_fixed_fight_buttons；Go 版：圖鑑與成就分類切換、小數顯示（`pyFloat`；2026-11-16 起整數不帶「.0」）、釣魚畫面計時器到期時實際自動更新。test_every_page_renders 改為 Python PAGES 全部 36 頁（`TestEveryPageRenders`）。`internal/bot/...` 另外在 Linux 容器（golang:1.27）以 `-race` 跑過，沒有資料競爭。
    - **bot 第 8 批 14 個（`internal/bot/discordio`、`cmd/farmgm-bot`）**：`test_music.py` 的 test_intents_and_music_toggle 中農場的部分（只有 Guilds Intent）、test_slow_interaction_delivery_is_logged；Go 版：訊息轉換（只有 emoji 的按鈕不送 label、選項沒有說明時不送、複選上下限、連結按鈕、不 @ 任何人、私密旗標）、附件三種情況（沿用、取代、移除）、元件互動的直接回應／編輯原訊息／followup 與編輯、指令與元件的 defer 類型、對話框（custom_id、欄位、依序取回輸入值）、指令同步四種情況與 403 的說明、新加入伺服器的判斷、登入失敗訊息不含細節，以及**從 `/farm` 到點擊「建立農場」再到 `/help` 的端對端測試**（本機假 Discord API＋真的面板與測試資料庫；舊按鈕再按不回應）；`cmd/farmgm-bot` 沒有 Token 時結束、資料庫連不上時不洩漏密碼與 Token。`discordio` 也在 Linux 容器以 `-race` 跑過。
    - **Go 版新增功能 5 個**：`services/jam_test.go` 2 個（四種新果醬都能以名稱或別名在果醬工坊加工、排隊、領取、依售價賣出；世界 Boss 預設設定收新果醬）、`internal/cachebus` 3 個（沒有 Redis 時照常運作且訊息不含密碼、其他程序的通知清空對應快取而自己的不重複處理、管理員修改目錄與規則設定提交後才發布通知，失敗的修改不發布）。
    - **db 新增 1 個**：連線池耗盡時 `InTx` 在 `PoolTimeout` 後回傳 `db.ErrPoolTimeout`（見下方「已修正的問題」）。
    - **cmd 9 個（程式進入點；Python 沒有對應測試）**：`farmgm-web` 6 個（背景結算的重試與日誌不含錯誤內容、等待中可立即停止、管理員設定 fail closed 與 session 時間、伺服器逾時設定、秒數轉換，以及以測試資料庫實際啟動：監控 API、WebSocket、收到結束訊號後關閉 WebSocket 並正常結束）；`farmgm-hash-password` 3 個（產生的雜湊可驗證、太短／不一致／讀取失敗、以字元計算長度、去除 BOM 與換行）。
  - `go vet`、`gofmt` 無問題。
  - Go 檔案都是 UTF-8 無 BOM、LF。
- **尚未移植的 Python 測試**：Discord 面板（`test_discord_*.py`、`test_farm_image.py`、`test_latency.py` 與各檔案的面板段落）在第 5 階段。CMD 與 Migration 檔案的測試不移植。
- **測試資料庫**：需要資料庫的測試讀環境變數 `FARMGM_TEST_DATABASE_URL`。需要 Redis 的測試（`internal/cachebus`）另外讀 `FARMGM_TEST_REDIS_URL`（例如本機容器 `redis://127.0.0.1:6380/0`），沒有設定時略過。資料庫名稱必須以 `_test` 結尾，因為測試會清空遊戲資料表。沒有設定時，這些測試會自動略過。
- **不能同時執行**：所有測試共用同一個資料庫，必須加 `-p 1`，而且同一時間只能有一個 `go test` 程序。同時執行會互相清空資料、甚至卡住鎖。

### 建立測試資料庫（範例）

1. 開一個暫時的 PostgreSQL 容器（隨機密碼，只綁本機）：

   ```bash
   docker run -d --name fmgonew-test-pg -e POSTGRES_USER=farmgm -e POSTGRES_PASSWORD=<隨機> \
     -e POSTGRES_DB=farmgm_test -p 127.0.0.1:5544:5432 postgres:16
   ```

2. 用 Go 專案的 `migrations/` 建立 schema（2026-12-04 起不需要 Python 專案，只要裝 `migrations/requirements.txt`）：

   ```bash
   pip install -r migrations/requirements.txt
   DATABASE_URL=postgresql+psycopg://farmgm:<隨機>@127.0.0.1:5544/farmgm_test python -m alembic -c migrations/alembic.ini upgrade head
   ```

3. 在 Go 專案執行測試：

   ```bash
   FARMGM_TEST_DATABASE_URL=postgresql://farmgm:<隨機>@127.0.0.1:5544/farmgm_test go test -p 1 ./...
   ```

4. 用完刪除：`docker rm -f -v fmgonew-test-pg`。

不要對 `farmgm` 專案的 Volume 或正式資料庫執行測試。

## 依賴

- Go 1.23 以上（開發時使用 1.27.0）
- `github.com/jackc/pgx/v5` v5.7.5（其餘為它的間接依賴，見 `go.sum`）
- `github.com/gorilla/websocket` v1.5.3（監控頁 WebSocket；2026-11-10 使用者選定）
- `golang.org/x/crypto` v0.37.0（scrypt 密碼雜湊；原本就是 pgx 的間接依賴，現在改為直接依賴）
- `github.com/bwmarrin/discordgo` v0.29.0（2026-11-11 決定，第 8 批加入；另帶入間接依賴 `golang.org/x/sys`）。只用它的連線（Gateway）、狀態快取與 REST 請求（速率限制、重試）；訊息與元件的 JSON 由 `internal/bot/discordio` 自己產生
- `github.com/redis/go-redis/v9` v9.7.3（選用的 Redis 快取通知；間接依賴 `cespare/xxhash`、`dgryski/go-rendezvous`）

## 下一步

### 第 3 階段（已完成，2026-11-10）

服務層測試已全部移植：`test_bulk_actions.py`、`test_gamble.py`、`test_batch.py`、`test_farm_stats.py`、`test_items.py`、`test_genetics.py`、`test_new_catalog.py`、`test_seasons.py`、`test_rules.py`（已在 game/rules）、`test_database.py`、`test_perf_batching.py`，以及 `RetryingService`（`services.Retrier`）。`test_latency.py` 測的是 `app/discord_bot/latency.py`，移到第 5 階段。

### 第 4 階段（已完成，2026-11-11）

架構：標準庫 `net/http`（Go 1.22 路由）、`gorilla/websocket`；安全機制照搬 Python（見「第 4 階段：網站與 Python 的差異」）。分批：

1. ✅ 網站骨架（Host 檢查、安全標頭、靜態檔、錯誤格式、參數驗證）、監控 API 第一批（summary、farms、farm 明細、transactions、charts、players、groups、group 明細、steals、defenses、leaderboard、backpack）、WebSocket `/ws/monitor` 與共用快照。
2. ✅ 登入（`internal/auth`、`web/auth.go`）、管理 API 防護（`adminRoute`：CSRF 標頭與 Origin → 登入）、本文驗證工具（`web/body.go`），以及測試用到的 3 個管理端點（作物啟用、刪除限時事件、調整背包）。
3. ✅ 監控端點第二批（ranch、craft-orders、quests、quests/{id}、competitions、competitions/{id}、admin-actions、genetics、genetics/stats、catalog、players/{id}/admin-farm）；前端以 `Object.entries` 顯示的物件用 `services.OrderedMap` 保留 Python dict 的順序。
4. ✅ 監控端點第三批（fishing/summary、fishing/players、fishing/players/{id}、fishing/catalog、ranking-rewards、ranking-settlements/{id}、world-boss、world-boss/{id}），監控 API 全部完成。`RuleView`、`SettlementView`、`BossView`、`BossScheduleView` 等補上 json tag；移植 `defaults_view`（`services.BossDefaultsView`）。
5. ✅ 管理 API 第一、二批（50 個端點，`web/admin_catalog.go`、`web/admin_players.go`）：群組任務與競賽、作物品質與生長時間、作物／動物種類、魚種與釣具、釣魚設定、限時事件、新功能規則設定、玩家調整（金幣、等級、群組、土地、作物、建築、動物、溫室、寵物、稱號、簽到、成就、圖鑑、每週特賣）。本文以 `web/schema.go` 宣告式驗證（對應 pydantic model）。
6. ✅ 管理 API 第三批（14 個端點，`web/admin_boss.go`）：排名獎勵規則（新增、立即結算、修改、啟用、刪除）、世界 Boss（新增、修改、設定、獎勵、start／pause／resume／end），以及世界 Boss 排程（新增、修改、啟用、刪除）。`web/schema.go` 加上巢狀 model（`model`、`listOf`、`mapOf`、dict 鍵的規則）與 `date`。管理 API 全部完成，路徑與方法已和 Python 逐一比對（64 個）。
7. ✅ 程式進入點：`cmd/farmgm-web`（讀設定、啟動檢查、依 `BACKGROUND_TASKS_RUNNER` 執行背景結算、優雅關機）、`cmd/farmgm-hash-password`。
8. ✅ 介紹網站（`internal/site`、`services/site.go`、`cmd/farmgm-site`）＋ `test_site.py`。前端 `app/site/static` 原樣複製。

### 與 Python 新版同步（已完成，2026-11-11，Alembic 0036 → 0038）

Python 專案在 Go 移植之後又更新了（2026-11-11 上午重新複製）。比對 `farmgmdiscordb-feature-exploration-update.zip`（0035）與目前版本的差異，扣掉 Go 已經有的部分（0036 防腳本、效能批次寫入、目錄快取），同步以下內容：

- **釣魚拉扯改版（2026-11-10）**：每條魚要成功拉幾下才上岸（`fishing.Pulls`：普通 2–4、稀有 3–5、史詩 4–6、傳說 5–7），每場一定有 `ForcedDodges` 次魚竄向一邊，只有同方向壓竿才算；新常數 `ReelStreakTensionPct` 4、`ReelSpikeMul`、`ReelStreakWaitDecay` 2、`ReleaseSlack`、`WaitTension`；`SmartAction` 改寫；移除 `NextDodge`、`DodgePct`、`LandGateDistance`；`LandStamina` 固定回傳 0（相容舊介面）。釣魚畫面加上 `Need`、`Progress`、`PullsLeft`，結算畫面加上 `BaitLeft`、`Basket`、`BasketCapacity`（Python `bait_left`、`basket`、`basket_capacity`，Discord 面板使用）。
- **Migration 0037、0038**：所有魚價各 ×1.5（.5 進位）。`fishing.InitialFish` 改成 Python 新值（45 種）；`db.AlembicHead` 改為 0038。服務層測試另外檢查資料庫的魚價等於 `InitialFish`。
- **加工排隊**：`balance.CraftQueueMax` 10；設施忙碌時新訂單排在最後一張之後（開始時間 = 前一張的完成時間）；`ranch.ActiveOrders`；工坊狀態加上 `Queued`；配方加上 `CanMake`（現有原料最多能做幾份）。
- **蚯蚓**：啟用時正在生長的作物剩餘時間也 ×0.85（重新啟用時只加速上次效果結束後才澆水的作物）；道具說明文字更新。
- **介紹網站**：手冊的釣魚稀有度加上 `pulls`。
- Discord 面板（`panels.py`、`fishing_panel.py`、`farm_image.py`）與 `scripts/build_crop_sprites.py` 的變更屬於第 5 階段或不移植。第 5 階段要注意：拉扯畫面的按鈕改為固定順序（`test_fishing_guard.py` 的 test_panel_shows_check_and_fixed_fight_buttons，原本是每回合打亂），並顯示「還要成功拉 N 下」（`pulls_left`、`progress`）。
- 之後使用者在專案目錄放了 `farmgmdiscordb-old/`（Python 0036 的舊版，Go 移植時的基準）。用它與目前的 Python 逐檔比對，確認上面就是 0036 之後的全部變更。這個目錄不屬於 Go 專案，附錄不列入，也沒有修改它。
- 本機測試資料庫已用 Python 專案的 `alembic upgrade head` 升級到 0038。**正式資料庫也必須是 0038**，Go 版才會通過啟動檢查。

### 第 5 階段（進行中）

Discord 面板（`app/discord_bot`，約 5,600 行）。函式庫：`github.com/bwmarrin/discordgo`（2026-11-11 決定）。每個服務呼叫經 `bot.Runner`（`services.Retrier`）。對應測試：`test_discord_*.py`、`test_farm_image.py`、`test_latency.py` 與各測試檔的面板段落。

架構：面板與指令只依賴 `internal/bot/ui`（Embed、View、按鈕、下拉選單、對話框、Interaction），與 Python 測試相同以模擬互動測試；discordgo 只出現在轉接層。與 discord.py 的差異：

- 同一面板的回呼依序執行（`ui.Registry` 對每個 View 加鎖）：Go 的處理函式在不同 goroutine，面板狀態不能同時修改；discord.py 在單一事件迴圈中，等待資料庫時其他點擊可以先改頁面狀態。效果相同：連點時依序處理。
- 自動 defer 由 `ui.Registry` 統一處理（元件互動在 1.5 秒內沒有回應就先 defer；等待前一個回呼的時間也算在內），對應 Python 的 `_in_time`。因此面板一律用 `Interaction.Show` 更新畫面（原子判斷直接回應或編輯原訊息）。少見的情況：前一個操作很久時，這次點「自訂數量」已先 defer，無法再開對話框（Discord 限制）。
- 元件的 custom_id 每次重繪都換新，舊訊息上的元件失效（discord.py 相同）。一列超過 5 個元件時 `View.Add` panic `ui.ErrRowFull`（discord.py 的 ValueError），面板重繪時要接住並顯示錯誤畫面。
- **CMD 文字（決定 2026-11-11）**：Python 的 `commands.py`、`panels.py` 重用 CMD（`app/cli/commands.CommandHandler`）的文字輸出。CMD 決定不移植，因此：進階斜線指令（`DISCORD_ADVANCED_COMMANDS`，預設關閉，`.env` 沒有開啟；約 40 個指令與 `/farm-cmd`）**不移植**；面板用到的 4 處 CMD 文字（防守紀錄報告、排名獎勵、競賽排行／狀態、競賽歷史）改寫成 Go 函式，在面板那幾批與 Python 輸出比對。

分批：

1. ✅ 基礎（`internal/bot`）：`ui` 互動抽象層與 `uitest` 模擬、`latency` 延遲統計、`render` 訊息分段、`PlayerMessage`、`Runner`。
2. ✅ 農田圖片（`internal/bot/farmimage`）＋ `test_farm_image.py`。與 Python 的比較見下方「農田圖片與 Python 的差異」。
3. ✅ 指令與面板框架（`commands.go`、`panel.go`、`format.go`、`pages_main.go`）：`/farm`、`/help`；面板的重繪、操作（`act`：操作＋讀取新畫面一次排隊）、錯誤畫面與「返回」、圖片沿用、數量選擇、對話框（數量、取名、改名）、每日簽到／機器／歡迎回來與圖鑑成就提示、逾時、只有擁有者能操作；頁面：歡迎、總覽（含分享到頻道）、農田、背包、說明。`commands.py` 中只有進階指令使用的部分（回覆流程 respond、群組轉移確認 TransferView、文字偷菜、CMD 對應）不移植（見上方 CMD 文字的說明）；`test_discord_bot.py` 大多是進階指令的測試，相同的行為（身分以字串對應、私訊不能建立農場、資料庫中斷的安全訊息、死結重試、長文字分段）已由面板與 runner 的測試涵蓋。
4. ✅ 商店（`pages_shop.go`：種子、道具、倉庫擴大卷、工具與奢侈品的確認購買）、作物價格、品質與突變、販售（單項、勾選多項、全部賣出的二次確認、賭場獎品）＋對應測試。溫室、每週特賣、稱號在「特賣與升級」（`shop_special`，第 6 批的子面板），商店只有換頁按鈕。
5. ✅ 動物（`pages_ranch.go`：餵食、收集全部、建造畜舍、購買、放生的二次確認）、寵物（領養與升級的二次確認、貓的每格多收機率）、加工（份數按鈕依現有原料重算、排隊、領取完成品）、建造設施、防守（購買、守護範圍、巡查報告、防守紀錄）、賭場（選作物、下注數量、比大小、猜數字）＋對應測試。
6. ✅ 偷菜（`pages_social.go`：作物與玩家選單分頁、查看對方農田、偷完留在對方畫面）、排行榜（範圍／項目／期間）與排名獎勵、任務與競賽（領取獎勵、競賽排名、已結算的競賽）、群組（成員、轉移的二次確認），以及 `pages_cave.go` 的山洞（總覽、區域、出發與領取、遺跡立即探索、探索結果、紀錄）、機器（製作、種子製造機、培育器、自動加工設定、停用／啟用）、操作紀錄＋對應測試。主面板的頁面全部完成。
7. ✅ 子面板（`pages_progress.go`：特賣與升級、成就與圖鑑（總覽、成就、稱號、圖鑑）、古代遺跡（捐獻與守護者）；`pages_boss.go`：世界 Boss 介紹區、戰鬥區、捐獻流程（單項與漁獲複選、request_id 防重複）、排行榜與說明；`pages_fishing.go`：釣魚中心、釣魚過程（人機確認、等待、上鉤、拉扯固定按鈕順序與「還要成功拉 N 下」、結算與剩餘資源）、魚簍（單項／勾選／全部出售的確認、分享）、圖鑑、排行榜、釣具商店）＋對應測試。所有面板頁面完成。
8. ✅ Bot 本體與轉接層（`internal/bot/discordio`：`wire.go` 訊息與元件的 JSON、`interaction.go` 的 `ui.Interaction` 實作、`bot.go` 的連線、同步指令、加入伺服器時建立群組、互動分派、送達延遲警告、背景結算與延遲彙總、啟動時清理逾時的釣魚；`cmd/farmgm-bot`；Docker 映像與 `deploy/docker-compose.go-bot.yml`）＋對應測試。
9. **下一步（從這裡繼續）：實機測試**（需要使用者）：準備測試用的 Discord 應用程式（Bot Token）與測試伺服器，在 `.env` 設定 `DISCORD_BOT_TOKEN`、`DISCORD_DEV_GUILD_ID`（指令只同步到測試伺服器、立即生效），連到測試資料庫（不要用正式資料庫）後執行 `go run ./cmd/farmgm-bot`。逐頁操作確認：`/farm` 開面板與建立農場、圖片上傳與沿用、數量對話框、複選選單（販售勾選、魚簍勾選、世界 Boss 漁獲）、只有 emoji 的人機確認按鈕、釣魚畫面的自動更新、分享到頻道（公開、不 @ 任何人）、面板 15 分鐘逾時、舊按鈕、私訊中開面板。確認後再由使用者決定音樂的處理方式與切換時間。

#### Bot 與 Python 的差異（第 8 批）

- **只有農場**：Python 的 `FarmBot` 在沒有 `MUSIC_BOT_TOKEN` 時內建音樂（Lavalink、語音、`/play` 等、前綴指令）；音樂不移植，Go 版 Bot 只註冊 `/farm`、`/help`，Intent 只有 Guilds。沒有設定 `MUSIC_BOT_TOKEN` 而 `MUSIC_ENABLED` 為 true 時啟動會記錄一行警告。
- **訊息格式**：Discord 的 JSON 由 `discordio` 產生（不用 discordgo 的元件型別：它會送空字串的 label 與 description）。所有訊息 `allowed_mentions` 都是不 @ 任何人（Python Bot 的全域設定）；附件以 `attachments` 陣列明確指定（沿用時不送、取代時列出新檔案、移除時送空陣列，與 discord.py 的 `attachments=` 相同）。
- **加入伺服器**：discordgo 在登入時也會對每個已加入的伺服器送 GUILD_CREATE；Go 以登入（READY）時的伺服器清單判斷，登入後才收到的才是新加入（Python `on_guild_join`）。
- **指令同步**：在 READY 之後同步一次（Python 在 setup_hook）；應用程式 ID 優先用 `DISCORD_APPLICATION_ID`，沒有時用 Bot 的使用者 ID。以 PUT 整批覆寫（discord.py `tree.sync` 相同）。
- **找不到元件**（舊訊息、已逾時）：不回應，Discord 顯示互動失敗（discord.py 相同）。
- **面板逾時**：Registry 每 15 秒檢查一次（discord.py 在逾時時間到時立即觸發），停用元件最多晚 15 秒。
- **工作執行緒**：Python 以 `BOT_WORKER_THREADS` 個執行緒執行服務呼叫；Go 的 `Runner` 以同樣的數量限制同時執行的服務呼叫，連線池同樣至少 `BOT_WORKER_THREADS + 2`。

#### 面板與 Python 的差異（第 7 批）

- **釣魚畫面自動更新**：Python 以 asyncio task 在上鉤、反應期限、拉扯逾時的時間點重繪；Go 以 `time.AfterFunc` 排定，到期時經 `Registry.RunFor` 執行，與玩家的點擊依序處理（不會同時改面板狀態）。每次 `refresh` 結束後排定（送出失敗也照常，與 Python 相同），換頁、面板逾時時取消；同一個已過去的期限只自動更新一次。延遲以真實時間計算（Python 也用 `datetime.now`）。自動更新經 `RunFor` 會更新面板的最後使用時間（Python 的 View 逾時只看玩家互動）；計時只在期限到時觸發一次，影響很小。`ui.View` 加上 `Stopped()`（discord.py `is_finished`）。
- **拉扯數值**：Go 的 `FishingView` 以 float64 保存體力、距離、張力；Python 的狀態都是整數，面板以不帶小數點的方式顯示（`num`）。世界 Boss 的 `hp_pct`、`ratio_pct`、`attack_mult`、`uptime_pct` 在 Python 是 float（例如 `100.0`），Go 的 `pyFloat` 原本顯示成相同格式；**2026-11-16 起整數不帶小數點（`100.0` → `100`，與 Python 不同）**，避免玩家看到像程式輸出的「.0」。
- **連點**：世界 Boss 確認捐獻、釣魚操作、山洞出發：Go 第一次點擊完成後舊按鈕失效，第二次不會執行；服務層的 request_id／回合數保護不變。釣魚的 stale 提示另以直接呼叫舊按鈕回呼的方式測試。
- **世界 Boss 捐獻的 request_id**：Python `uuid4().hex`，Go 以 crypto/rand 產生 16 bytes 的十六進位（同樣 32 字元）。
- **分享魚類**：公開訊息；Python 指定 `AllowedMentions.none()`，Go 的 `ui.Message` 沒有這個欄位，第 8 批轉接層要讓 followup 一律不 @ 任何人。

#### 面板與 Python 的差異（第 6 批）

- **CMD 文字**：排名獎勵（`leaderboard rewards`，先結算到期的排名獎勵）、競賽狀態與排名（`competition status／leaderboard`）、競賽歷史（`competition history`）改寫成 `rankingRewardsText`、`competitionStatusText`、`competitionBoardText`、`competitionHistoryText`，格式與 Python CMD 逐字相同（欄寬以字元計算，Go `fmt` 的寬度同樣以字元計算）。Python 競賽頁呼叫兩次 `competition_detail`（狀態、排名各一次），Go 只讀一次再排兩段。CMD 只剩這 4 處加上第 5 批的 2 處，都已改寫完成。
- **排行榜的列**：Python 個人與群組排行都是 dict（以 `"member_count" in r` 區分），Go 轉成同一個 `boardRow`。
- **山洞連點**：Python 以 `self.exploring` 忽略同一面板的後續點擊；Go 的回呼依序執行，第一次完成後畫面已重繪、舊按鈕的 custom_id 失效，第二次點擊不會執行（後端另有一次一趟的保護）。測試以同一個按鈕連送兩次確認只有一筆探索紀錄。
- **探索結果的稀有種子**：Python `seeds` dict 依掉落順序；Go 的 `ExploreReward.Seeds` 是 map，面板依 `Items` 的順序列出。機器缺少的素材同樣依材料清單的順序列出（Go `Missing` 是 map）。
- **偷菜農田圖**：Python 直接把 `StealFarmView` 交給 `farm_png_from_status`（沒有 pets 屬性）；Go 以 `FarmStatus{Plots, Now}` 產生，結果相同（不畫寵物）。
- **競賽頁沒有選擇競賽**：Python `self.detail` 為 None 時 TypeError；Go 顯示「請先在任務競賽頁選擇一個競賽。」（只有直接換頁才會發生）。

#### 面板與 Python 的差異（第 5 批）

- **CMD 文字**：巡查報告（`patrol`）與防守紀錄（`defense log`）改寫成 `patrolText`、`defenseLogText`，格式與 Python CMD 逐字相同（時間為台灣時間「月-日 時:分:秒」）。Python 經 `CommandHandler.execute` 呼叫服務，Go 直接呼叫 `Patrol`、`DefenseLog`（上限 20 筆，同 Python 預設）。
- **選到已不存在的項目**（舊選項）：動物、放生、配方與第 4 批相同，回傳「找不到這個商品／項目。」經 `OnError` 回報（Python 的 `next()` 丟出 StopIteration）。
- **賭場結果不加「✅ 」**：`actOpts.plain`（Python `prefix=""`）。下注的作物與數量（`Panel.bet`）與 Python 相同，換頁時保留。
- **加工份數**：`Picker.Most`（Python picker 的 `most`），每次重繪依最新原料重算 `Max` 與份數按鈕（1、5、最多份數中做得出來的）。

#### 面板與 Python 的差異（第 4 批）

- **複選選單**：`ui.Select` 加上 `MinValues`、`MaxValues` 與 `OnSelectMany`（discord.py `min_values`／`max_values`）；販售頁的「勾選多項一起賣出」使用。轉接層要依這兩個欄位送出。
- **多項販售**：與 Python 相同，每項一筆交易（各自死結重試），遊戲規則錯誤列在「未賣出」，其他錯誤直接顯示錯誤畫面（已賣出的項目不還原）。
- **選到已不存在的商品**（舊選項）：Python `next()` 丟出 StopIteration（由 on_error 回報），Go 回傳「找不到這個商品／項目。」，同樣經 `OnError` 回報。

#### 面板與 Python 的差異（第 3 批）

- **服務呼叫與重試**：Python 的 `RetryingService` 自動包裝每個服務方法；Go 由面板以 `bot.Call` 包住每個服務呼叫（死結重試），整個操作在 `Runner.Do` 的空位中執行（只限制並行數，不整體重試，避免重複已提交的步驟）。讀取整頁的 `RunBatch` 整批重試。
- **頁面**：Python 以 `getattr(self, f"_load_{page}")` 取得頁面；Go 以 `registerPages` 的對照表。還沒移植的頁面點進去會顯示「⚠️ 無法顯示：這個頁面還沒有完成。」與回總覽按鈕（第 5 階段完成後不會再出現）。
- **建立元件超過一列 5 個**：Python 是 ValueError；Go 的 `View.Add` panic，`render` 接住後顯示錯誤畫面（記錄錯誤）。
- **數量輸入**：與 Python `str.isdigit()` 相同接受全形等 Unicode 十進位數字。
- **圖片雜湊**：Python 用 blake2b（16 bytes）判斷是否沿用附件，Go 用 SHA-256 前 16 bytes（只在程序內比較，不影響行為）。
- **`ProgressMarks`** 加上 `CodexOrder`、`ReadyOrder`（Python dict 的順序），「新圖鑑」「成就達成」依相同順序列出。

#### 農田圖片與 Python 的差異（第 2 批）

- **拼圖**：`pillow.go` 移植 Pillow 12.3 的 C 程式（`AlphaComposite.c` 的定點運算、`Resample.c` 的 bicubic／Lanczos 縮放與係數、RGBA↔RGBa 預乘轉換、`FLIP_LEFT_RIGHT`）。以 Python 實際輸出比對 6 種畫面，**拼好的畫面逐像素相同**（測試以 SHA-256 固定下來）。
- **減色**：`quantize.go` 移植 Pillow 12.3 的 `QuantOctree.c`（FASTOCTREE）與 `Quant.c` 的 RGBA 前處理（原始碼取自 GitHub python-pillow/Pillow 12.3.x 分支）。減色後**每個像素的顏色與 Pillow 相同**（9 種情況全部相同）；唯一差異是調色盤的順序：C 的 `qsort` 不穩定，次數相同的格子順序依平台而定，Go 用穩定排序。所以 PNG 位元組不同，解碼後的畫面相同。檔案大小與 Python 相近（Go 的 zlib 最高壓縮略小一點）。
- 一開始用自己的中位切割減色時，64 色農田圖比 Python 大約 55%（102 KB 對 66 KB），而且賭場圖無法比原檔小；改為移植 FASTOCTREE 後兩者都與 Python 相同，因此最後沒有保留中位切割。
- PNG 以 `image/png` 的 `BestCompression` 編碼（Python 的場景圖用 `optimize=True`）。快取規則相同：預先產生的圖、寵物組合、場景圖第一次轉換後快取，之後回傳同一份位元組。
- **效能優化（2026-11-12，Go 版與 Python 不同之處，畫面像素不變）**：
  - 每次重新產生、不快取的動態農田圖與建築畫面改用 `DefaultCompression`（檔案約大 3%）；會快取的圖仍用 `BestCompression`。
  - `memo` 同一張圖同時只產生一次，其他請求等待結果（原本冷啟動時大量玩家同時開同一頁會各自壓縮一次）；失敗不快取，產生時 panic 也會讓等待中的請求收到錯誤。
  - 動態圖片改在組畫面（`build`）時產生，不在讀取資料的交易與 `Runner` 名額內；同時產生圖片的數量以 CPU 核心數為上限（`Commands.images`）。
  - 壓測結果見 `效能比較.md` 的「優化結果」。
- **減少查詢次數（2026-11-12，Go 版與 Python 不同之處，結果相同）**：
  - 一鍵操作中土地的更新（種植、澆水、清除）也延後到整批送出（`farms.plotWrite`），交易紀錄的合併寫入因此生效。
  - 購買後的持有數量（`Picker.After`）與操作後的圖鑑成就比較，改在重新讀取頁面的同一筆交易中、自動機器之前讀取，以 SAVEPOINT 隔離（`GameService.Isolated`，失敗不影響頁面）；`GetFarmStatus`、`GetBackpack` 在共用交易中只讀一次。購買後讀取持有數量失敗時改為省略那一行（Python 會讓整個操作顯示錯誤，但購買其實已完成）。
  - 不加鎖的 `ListPlots`（只用於顯示）改從作物目錄快取取得作物。
  - 每一步的 SQL 次數由 `internal/bot/querycount_test.go` 檢查上限。
- 錯誤：素材缺漏時回傳 error（Python 丟出 OSError），由面板退回純文字。
- 修正過程中發現的錯誤：manifest 的 `barn_slots` 一開始少了 json tag（Go 的 JSON 比對不忽略底線），畜舍數變成 0；已由逐像素比對發現並修正。

### 第 3 階段服務移植順序（已完成）

依 Python 的服務繼承鏈，由下往上分批移植。Go 不用繼承，改成組合多個 service struct：

1. GameService ✅（2026-11-10）
2. RanchService ✅（2026-11-10）
3. ExplorationService ✅（2026-11-10）
4. FishingService ✅（2026-11-10）
5. SocialService ✅（2026-11-10）
6. CommunityService ✅（2026-11-10）
7. RankingService ✅（2026-11-10）
8. WorldBossService ✅（2026-11-10）
9. NewsService ✅（2026-11-10）
10. ProgressService ✅（2026-11-10）
11. AdminService ✅（2026-11-10，含 `progress_admin.py`）

每一批都要同時移植對應的 Python 整合測試，並和 Python 的結果比對。需要特別注意：

- `_record()`：所有資產變動都要寫交易紀錄，`gold_delta` 加總必須等於全服金幣。
- 鎖定順序：例如遺跡列 → 農場列 → 守護者列。
- `RetryingService`：遇到 40P01／40001 時重試。
- 面板讀取整頁的共用交易（`run_batch`）。

## 第 3 階段：服務層與 Python 的差異

- **組合取代繼承**：`services.GameService` 是最底層；之後的 RanchService 等以嵌入 `*GameService` 組合。
- **建構**：`NewGameService(db, Options{Clock, Rng, GeneticsRng, Dice, ExploreRng})`，nil 用預設值（`math/rand/v2`）。`Pick`、`PetRng`、`RumorRng` 是公開欄位，測試可直接指定（對應 Python 的 `_pick`／`_pet_rng`／`_rumor_rng`）。
- **共用交易（run_batch）**：Python 用 thread-local；Go 放在 `context.Context`。`RunBatch(ctx, func(ctx) error)` 內必須用傳入的 ctx 呼叫服務方法。失敗與「吃掉錯誤」的行為和 Python 相同。
- **`in_group_context`**：`InGroupContext(*int64)` 回傳副本，與原服務共用同一個 DB 與共用交易。
- **農場欄位寫入**：Python 改 ORM 屬性後由 flush 寫入；Go 在修改處呼叫 `saveFarm` 立即 UPDATE。`updated_at` 規則與 Python 相同：交易中第一次更新設為時鐘時間，之後設為資料庫 `now()`。群組轉移的觸發器錯誤（完整性錯誤）在 UPDATE 當下轉成 `HomeGroupLocked`。
- **其他 ORM 寫入**：任務進度／完成、賭場獎品數量、蚯蚓效果、工具開關、化肥成熟時間，都改成明確的 UPDATE／INSERT。
- **時間精度**：服務內的「現在」截到微秒，與 Python datetime 及 timestamptz 相同。化肥的 `timedelta * 0.85` 以精確有理數運算再四捨六入五成雙（`mulDuration`）。
- **回傳型別**：Python 回傳 dict 的方法改成 struct（`TransferView`、`GambleResult`、`PrizeView`、`CropCatalogEntry`、`QualityTable`、`MutationRow`、`ActiveEventView`）。`None` 參數改用 nil 指標（例如 `CreateFarm` 的 `homeGroupID`、`Gamble` 的 `guess`）；字串參數的 `""` 表示 None。
- **`IntegrityError`**：以 SQLSTATE 類別 23 判斷（`isIntegrity`）。
- **測試替換點**：`addTransaction`、`addOrder`（套件變數）取代 Python 測試的 `monkeypatch.setattr(tx_repo, "add", …)`、`ranch_repo.add_order`。
- **RanchService**：以 `RanchService{*GameService}` 嵌入；`InGroupContext` 每一層各自提供，回傳同一層的型別。動物、訂單、寵物的狀態變更都改成明確的 UPDATE／DELETE／INSERT。Python 回傳 dict 的 `animal_view`、`order_view` 等改成 `AnimalView`、`OrderView`、`WorkshopStatus`、`AnimalStatus`、`RecipeView`、`PetView`。訂單的 `inputs` 在 Go 是 map（沒有順序），訊息中的原料順序則依配方的 `InputOrder`。
- **ExplorationService**：`exploration_logs.rewards` 是 `json` 欄位（保留鍵順序，Python dict 讀回也是這個順序），Go 的 map 沒有順序，所以寫入改用 `explrepo.AddLogOrdered`（依掉落順序），讀取用 `explrepo.RewardOrders`（`json_each WITH ORDINALITY`），訊息與回傳的物品順序和 Python 相同。`exploration.MaterialBagCapacity` 由常數改成變數（Python 是可變的模組常數，測試會調整）。遺跡、守護者的 ORM 變更改成 `ruins.Save`／`SaveGuardian`。`Explore` 一般區域與古代遺跡回傳不同內容，Go 以 `ExploreOutcome{Trip, Reward}` 表示（兩者只有一個非 nil）。面板共用交易中的 `RunMachines` 用 `Tx.Savepoint`；`autoHarvestHook` 是測試替換點。
- **FishingService**：Session 的 `state` 是 JSON，規則套件的 `fishing.State` 是固定欄位的 struct；服務層寫回時用 `mergeState` 把 struct 欄位覆蓋到原始 JSON，只改 `last` 時用 `withLast`，Python 另外存的未知欄位不會遺失（有測試）。Session 的 `settings`、`gear` 快照原樣保存原始 JSON。拋竿、人機確認、答錯的回傳統一為 `FishingView`（以 `Phase` 區分 waiting／bite／fighting／ended／check／check_failed）；`PolicyState()` 對應 Python 測試的 `{k: view[k] for k in POLICY_KEYS}`。`timedelta(seconds=x)` 以 `secondsDur`（四捨六入五成雙到微秒）換算。`Options.FishingRng`／`FishingService.FishingRng` 是釣魚亂數；防腳本的題目與確認間隔用 `math/rand/v2`，不影響釣魚亂數序列。
- **SocialService**：Python 用 `insert … on_conflict_do_nothing` 的地方（Discord 伺服器對應群組、外部帳號建立玩家）改成同樣的 `INSERT … ON CONFLICT DO NOTHING` SQL。偷菜依農場 ID 順序鎖定雙方，與 Python 相同；剩餘數量、防守設施位置、伺服器改名都改成明確 UPDATE。`steal_players` 等回傳 dict 的方法改成 `StealPlayer`、`DefenseStatus`、`DefenseLogRow`（不含偷菜者欄位）等 struct；`Leaderboard` 回傳 `leaderboard.Row`。測試夾具的群組改用 `CreateGroup` 建立。
- **CommunityService**：任務、競賽、領取紀錄的建立與狀態變更都是明確的 INSERT／UPDATE；建立參數用 `NewQuest`、`NewCompetition` struct（取代 Python 的 keyword 參數）。管理紀錄 details 的時間欄位轉成 Python `str(datetime)` 的格式（`pyDatetime`，例如 `2026-01-01 00:00:00+00:00`），與 Python 寫入的資料一致。Python 檢查 datetime 是否帶時區，Go 的 `time.Time` 一定有時區，這項檢查省略。`addQuestContribution` 是測試替換點。測試夾具的 `setGoldRecorded` 改為經 `record` 寫 admin_adjust，排行統計也會一起更新。
- **RankingService**：結算快照（`ranking`、`rule_snapshot`）的 JSON 欄位名稱與 Python 相同（`leaderboard.Row`／`GroupRow` 的 json tag 已比對）；Go 的 struct 序列化鍵順序與 Python dict 可能不同，但內容一致。管理紀錄的 `period_start` 用 Python `isoformat()` 的格式（`2026-01-05T00:00:00+08:00`）。背景結算的 advisory lock 鍵與 Python 相同（`SettlementLockKey`），兩版同時執行時也不會同時結算；鎖用連線池中獨立的一條連線持有。已結算期間以 `UnixMicro` 比對（資料庫讀回 UTC，期間開始是台灣時間）。
- **WorldBossService**：Python 沒有世界 Boss 的 repository，查詢寫在服務檔案中，Go 也寫在 `services/worldboss.go`（全部參數化）。ORM 修改改成明確的 `saveEvent`、補給進度與目標的 UPDATE。活動的設定與獎勵 JSON 由排程原樣複製（`json.RawMessage`）；驗證後的設定以 struct 序列化，欄位名稱與 Python 相同。獎勵物品在 Go 是 map，顯示文字與發放、交易紀錄的順序依物品代碼排序（Python 依 JSON 中的順序），只影響文字順序。捐獻與領獎的唯一限制用 `Tx.Savepoint` 包住（對應 Python `begin_nested`）。`event_view`、`detail_view`、`schedule_view` 是公開函式 `EventView`、`DetailView`、`ScheduleView`，第 4 階段的監控網站可直接使用；`defaults_view`（管理網站表單）在第 4 階段移植為 `BossDefaultsView`（`services/monitor_more2.go`）。背景結算回傳 `WorldBossSettlement`（排名、競賽之外加上世界 Boss 結束與產生的活動 ID）。管理 API 的輸入用 `BossInput` struct 與 `map[string]any`（排程、設定、獎勵仍由規則套件驗證）。
- **NewsService**：日報快取是套件層級的 map（對應 Python 模組層級 `_cache`），鍵為 (群組, 台灣日期字串)；`ClearNewsCache` 在測試重設資料庫後呼叫。回傳 `*DailyNews`（快取共用，呼叫端不可修改），`day` 為零值表示「台灣時間昨天」。`makeRumor`（套件變數）是測試替換點，日報與偷菜挖寶共用，對應 Python 測試 monkeypatch `news.rumor`。
- **ProgressService**：簽到、成就領取、每週特賣購買紀錄都改成明確 INSERT（每週特賣用與 Python 相同的 `ON CONFLICT … DO UPDATE`）。Python 回傳 dict 的方法改成 `CheckinResult`、`CheckinStatus`、`CodexView`、`AchievementView`、`TitlesView`、`ProgressOverview`、`ProgressMarks`、`WelcomeBack`、`SpecialShopView`；`DailyCheckin` 沒有農場時回傳 nil。獎勵道具在 Go 是 map，發放與顯示順序依道具商店順序（`checkin.SortedItemCodes`），`daily_checkins.items`／`farm_achievements.items` 的 JSON 鍵依字母排序；Python 依 JSON 中的順序。倉庫只放得下部分道具時，改發金幣的道具可能不同（預設獎勵每次只有一種道具，不受影響）。`SetTitle` 稱號沒變時不寫入（與 ORM 屬性值不變時不 UPDATE 相同）。Python 模組載入時檢查「商店稱號與成就稱號不重複」，Go 改為測試 `TestShopTitlesDoNotOverlapAchievementTitles`。`progress_admin.py`（管理員調整）在 AdminService 一起移植。
- **AdminService**：`AdminService{*ProgressService}` 是最上層服務；Python 的 `ProgressAdmin` mixin 改成同一個 struct 的方法（`progress_admin.go`）。
  - 管理網站送來的資料（Python dict）在 Go 是 `map[string]any`，整數接受 `int` 或 `json.Number`（`featurecfg.AsInt`；bool、浮點數不算整數，與 Python `isinstance(int)` 相同）；第 4 階段解析 JSON 時要用 `featurecfg.Decode`（UseNumber）。玩家調整的參數直接用 Go 型別（`SetFarmValues` 的金幣與等級、`SetPetLevel` 的等級用 nil 指標表示 None）。
  - 錯誤訊息的數字格式與 Python 相同：`admin_service._int` 不加千分位（`adminInt`），`progress_admin` 用 `feature_config.int_value` 加千分位（`featurecfg.IntValue`）。
  - 目錄、事件、魚種、釣具的修改都是明確的 INSERT … RETURNING */UPDATE/DELETE；寫入目錄後的快取清除由 `db.Tx` 依 SQL 自動判斷（同 Python catalog_cache 的 `do_orm_execute` 監聽）。`seasons`、`required_baits` 為 nil 時寫入 SQL NULL（pgx 把 nil 切片當成 NULL），有測試從資料庫讀回確認。
  - Python 回傳 dict 的方法改成 struct（`CropView`、`InventoryChange`、`FarmValues`、`AdminTransferResult`、`PlotsAdded`、`PlantedForPlayer`、`BuildingSlot`、`FeatureSettingsView`、`AdminProgressView`）或 bool（是否有變更）；刪除類方法 Python 回傳 `{"deleted": …}`，Go 只回傳 error；限時事件沿用 `events.View` 的 `map[string]any`。
  - 管理紀錄的 details 鍵與 Python 相同：`GearView`、`FishTypeView` 補上 json tag；`last_group_transfer_at` 用 Python `isoformat()` 格式（`isoTime`，已修正為與 Python 一樣有微秒時固定 6 位）。
  - `PlantForPlayer` 的「立即成熟」直接以 1 秒前為種植時間呼叫 `farms.Plant`（Python 先種下再改 `planted_at`，結果相同）。
  - 測試夾具的 `setGoldRecorded` 改為呼叫 `AdminService.SetFarmValues`（與 Python 測試相同）；釣魚設定、釣具與限時活動的測試也改經 AdminService，不再直接寫資料表。
- **尚未移植的 Python 測試段落**：`test_ranch.py` 的排行榜（改為直接檢查 `farm_stats`；監控 API 已在第 4 階段移植）；`test_pets.py` 的狗擋偷菜、農場圖、面板；`test_exploration.py` 的「自動收割機只查一次土地」（以 SQLAlchemy 事件計數 SQL，Go 沒有對應機制，實作上是一次 `ListPlots ... FOR UPDATE`）；`test_fishing_guard.py` 的 Discord 面板；`test_community.py` 的網站管理 API。各檔案中 CMD 的測試段落不移植。釣魚測試以 Go 的亂數執行（序列與 Python 不同），斷言只依賴不受序列影響的性質。對應服務移植時補上。
- **RetryingService**：Python 以 `__getattr__` 自動包裝服務的每個公開方法；Go 沒有動態代理，改成 `services.Retrier`（`Do`／泛型 `Retry`），由第 4、5 階段的呼叫端（網站、Discord 面板）把每個服務呼叫包起來。重試條件（40P01／40001，`db.IsRetryable`）、次數（`RetryAttempts` = 3）、等待（0.05 秒 × 第幾次）與 Python 相同；在 `RunBatch` 共用交易中不重試，由包住整個 `RunBatch` 的外層整批重試。預設等待可被 ctx 取消。
- **不移植的 Migration 測試**：`test_genetics.py` 的降版／升版 Migration 測試、`test_seasons.py` 比對 Python Migration 檔案常數的測試，都屬於 Python 專案（schema 由 Alembic 管理，Go 不讀 Migration 檔案）。Go 以 `TestMigrationInsertedCatalog`、`TestInsertAndQuery` 檢查資料庫內容與 Go 常數一致。
- **挑魚的測試替換點**：`services.pickFish`（套件變數，預設 `fishing.PickFish[models.FishType]`），對應 Python 測試 monkeypatch `fishing.pick_fish`。
- **延後寫入的兩處修正（`test_perf_batching.py` 發現）**：移植前 Go 的一鍵收成每格都把累積的寫入先送出（16 格就各寫 16 次），合併沒有生效。原因與修正：
  - `crops.Get` 每格查一次作物（Python `session.get` 走 identity map，不查資料庫）→ 改成 Bulk 期間以 `db.Memo` 快取（回傳的作物不可修改）。
  - `farms.Clear` 用 `Exec`（先送出延後寫入）→ 改成 `ExecNoFlush`：只改這格土地，不依賴尚未送出的庫存、圖鑑、交易紀錄（Python 只改 ORM 屬性，提交前才寫入）。
  - 修正後交易紀錄、庫存、圖鑑、排行統計與並行偷菜的守恆測試都通過（並行測試重複 5 次）。
- **SQL 計數**：`db.PoolOptions.Tracer`（選用的 pgx `QueryTracer`，正式程式不設定）；測試連線池安裝 `dbtest.SQL`（`Start`／`Stop`／`Count`／`CountContaining`）。一個 `pgx.Batch` 只算一條，對應 SQLAlchemy executemany。Go 的查詢寫法與 SQLAlchemy 不同（例如 `SELECT * FROM crop_types`），目錄快取測試改用 `CountContaining("FROM crop_types")`。目錄快取的 TTL 測試以短 TTL＋等待取代 Python monkeypatch `time.monotonic`。
- **測試計數方式**：`test_batch.py` 以 SQLAlchemy `begin` 事件計算交易數，Go 改用連線池的 `AcquireCount`（每筆交易取得一次連線）。`test_farm_stats.py` monkeypatch `leaderboard._stats`，Go 改用 `leaderboard.ForceTxStatsForTest`（只供測試，正式程式不呼叫）。`test_items.py` 的直接改金幣改用 `env.setGold`（不寫交易紀錄，與 Python 相同）。
- **測試夾具**：`services/helpers_test.go` 對應 conftest 的清空、基準品質設定、測試用作物生長時間；`env.a` 是最上層的 AdminService。

## 第 4 階段：網站與 Python 的差異

- **架構**：`web.New(Options)` 回傳 `http.Handler`；`MonitorService`（`services/monitor.go`）在唯讀交易中查詢，回傳帶 json tag 的 struct，鍵名與 Python dict 相同；空清單輸出 `[]`（`nonNil`）。
- **時間格式**：Go 輸出 RFC 3339（`2026-01-01T00:00:00Z`），Python 是 `isoformat()`（`2026-01-01T00:00:00+00:00`）。前端一律以 `new Date(...)` 解析，兩者結果相同，因此不模仿 Python 的字串。
- **422 錯誤格式**：FastAPI 的參數驗證錯誤回 `{"detail": [ ... ]}` 陣列；前端只在 `detail` 是字串時顯示內容，Go 一律回中文字串（例如「參數 limit 必須在 1–200 之間。」），狀態碼相同。
- **404／405 本文**：未知路徑與不允許的方法由 `ServeMux` 回應（純文字），狀態碼與 FastAPI 相同；前端不依賴這兩者的本文。
- **資料庫錯誤**：服務回傳的非遊戲錯誤一律回 503 `{"detail": "資料庫暫時無法連線，無法取得監控資料。"}`，只記錄錯誤類型（對應 Python 的 SQLAlchemyError 處理）。遊戲錯誤：NotFound → 404、其他 → 400。
- **Host 檢查**：對應 Starlette TrustedHostMiddleware（比對不含 Port 的 Host，支援 `*` 與 `*.example.com`），不符回 400 `Invalid host header`。
- **靜態檔**：以 `go:embed` 打包，Content-Type 由程式指定（不依賴 Windows 登錄檔的 MIME 設定），只讀嵌入的檔案，不會讀到目錄以外的檔案。
- **WebSocket**：gorilla 不支援並行寫入，每條連線由處理函式單獨寫入，另一個 goroutine 只負責讀取（偵測「重新整理」與斷線）。跨來源連線在握手時回 403（Python 是 close 1008，用戶端都視為連線失敗）。快照快取 `SnapshotCache` 的規則（`maxAge`、資料版本、`ForceMaxAge` 0.5 秒、`StaleMax` 60 秒）與 Python 相同；`App.Close()` 關閉所有連線。
- **登入（`internal/auth`）**：雜湊格式、scrypt 參數、session 有效時間（8 小時）、失敗 5 次鎖定 5 分鐘、`Retry-After`、帳號不存在時仍計算一次雜湊（固定時間比對）都與 Python 相同。已實際驗證兩個方向都互通：Go 能驗證 Python 產生的雜湊（測試內有 Python 實際輸出），Python 也能驗證 Go 產生的雜湊，現有 `.env` 的 `ADMIN_PASSWORD_HASH` 可直接沿用。驗證時另外限制 scrypt 記憶體上限 32 MiB（對應 Python `hashlib.scrypt` 的 maxmem），設定錯誤的雜湊不會拖垮服務。
- **管理 API 防護順序**：與 Python router dependencies 相同，先 CSRF（`X-Farmgm-Admin: 1`＋Origin 與 Host 相同，否則 403），再檢查登入（未設定帳號 503、未登入 401），最後才驗證路徑與本文（422）；未登入時不會透露驗證細節。Cookie：HttpOnly、SameSite=Strict、Path=/api，HTTPS 時加 Secure。
- **請求本文**：Go 版加上 1 MiB 上限（超過回 413；Python 沒有限制）。型別比 pydantic 寬鬆模式嚴格：例如布林欄位不接受 `"true"` 字串、字串欄位不接受數字、整數欄位不接受布林與數字字串（前端都送正確型別）；整數仍接受小數部分為 0 的數字。未知欄位忽略（與 pydantic 預設相同）。
- **管理 API 的本文驗證（`web/schema.go`）**：每個端點以欄位清單宣告 pydantic model 的規則（必填、預設值、可否為 null、長度、格式、列舉、整數範圍），通過後輸出與 Python `model_dump()` 相同鍵的 map 交給服務層（沒送的欄位填入預設值，例如 `description: ""`、`sort_order: 0`、`limits: None`）。數值範圍、名稱重複等業務檢查仍由服務層回 400／404，與 Python 相同。422 的 `detail` 是中文字串（同監控 API）。
- **日期時間本文**：接受 ISO 8601（`T` 或空白分隔，秒與小數可省略，可帶時區）；沒有時區時視為台灣時間（Python `_aware`）；結果截到微秒。只有日期（`2026-01-01`）視為該日 00:00（已用 Python 專案的 pydantic 實際確認同樣接受）。前端送的是 `toISOString()`，不受影響。
- **服務回傳 bool／string 的管理 API**：Python 服務回傳 dict（例如 `{"level": 1, "changed": true}`、`{"deleted": 5}`、`{"cleared": 0}`），Go 服務只回傳是否變更等值，由網站層組成相同的鍵。`set_active_title` 回傳的 `title` 與 Python 相同為去掉空白後的字串或 null。
- **玩家進度（`/players/{id}/progress`）**：`checkin.last_day`、`checkin.today`、`weekly.week_start` 是 Python `date`，輸出 `YYYY-MM-DD`（前端以字串比較日期；`AdminCheckin`、`AdminWeekly` 自訂 MarshalJSON）。空清單輸出 `[]`。成就列的 `title` 沒有稱號時 Go 輸出 `""`（Python 為 null；管理網站沒有顯示這個欄位）。
- **新增類的端點回 201**（FastAPI `status_code=201`）：任務、競賽、作物、動物、魚種、釣具、限時事件、稱號、土地、建築、動物、排名規則、世界 Boss、世界 Boss 排程。
- **巢狀本文（世界 Boss 設定與獎勵、排名獎勵清單）**：與 pydantic 相同，逐層檢查必填、型別、範圍（`BossInt` 0–1,000,000,000）、dict 鍵的格式（`ItemCode`）與項目數上限（指定物品 60、每份獎勵物品 5、排名獎勵 10），並填入預設值（`gold: 0`、`items: {}`、`rank: []`、`title: ""`、`title_top: 0`）後交給 `game/worldboss` 驗證。錯誤訊息標出欄位路徑（例如 `settings.effects.ratio_cap_pct`）。這些規則已用 Python 專案的 pydantic 實際確認。
- **date 欄位（排程的 `anchor_date`）**：接受 `YYYY-MM-DD` 或時間為 00:00 的日期時間（pydantic 相同，已實際確認），其他時間回 422。
- **世界 Boss 動作**：`/world-boss/{event_id}/{action}` 只接受 start、pause、resume、end，其他回 422（同 FastAPI Literal）。
- **JSON 物件的鍵順序**：Python dict 保留插入順序，Go map 輸出時依鍵排序。前端以 `Object.entries`／`Object.keys` 顯示的物件（品質與突變名稱、牧場的建築數量、目錄的欄位範圍與事件上限、變種對照）用 `services.OrderedMap` 依 Python 的順序輸出，有測試檢查。只以鍵存取的物件（例如品質設定的數值、限時事件 view）不受影響，維持 map。
- **仍依鍵排序的物件（只影響顯示順序）**：加工訂單的 `inputs`（Python 依配方順序；目前配方都只有一種原料，實際不受影響）、管理紀錄的 `details`（前端只顯示內容）。
- **死結重試**：網站的處理函式直接呼叫服務，沒有包 `Retrier`，與 Python 相同（Python 只有 Discord Bot 使用 RetryingService）；死結時回 503。
- **監控第三批（釣魚、排名獎勵、世界 Boss）**：
  - 世界 Boss 活動與排程的 `settings`、`rewards` 直接輸出資料庫中的原始 JSON（`RawSettings`／`RawRewards`），與 Python 輸出 `ev.settings` 相同，鍵順序不變；監控列表把 `RawRewards` 設為 nil（對應 `view.pop("rewards")`）。
  - Python 列表與明細是同一個 dict 加上額外的鍵；Go 以包一層的 struct 表示：`SettlementDetail`（加 `awards`）、`BossDetail`（加 `ranking`、`contributions`、`claim_rows`），空清單輸出 `[]`。
  - 排程的時間欄位攤平在 JSON 中（`anchor_date` 為台灣日期字串 `2026-01-01`），位置與 Python `**schedule_values(s)` 相同。
  - `defaults_view` 的 `schedule`、`settings`、`supplies`、`categories` 用 `OrderedMap`；`settings.items` 依新增的 `wb.DefaultItemOrder`（Python `DEFAULT_SETTINGS["items"]` 的順序），前端以 `Object.entries` 填入表單。獎勵中同一份獎勵有多種物品時（例如排名第 1 名），物品依代碼排序（Python 依定義順序），只影響表單列的順序。
  - 釣魚目錄的 `ranges.settings`、`ranges.difficulty`、`ranges.effects`（每種釣具）用 `OrderedMap`；`labels` 只以鍵存取，維持 map。`defaults`（預設釣魚設定）的 `rarity_bp`、`difficulty` 依鍵排序，前端只以鍵存取。
  - `fishing/players/{id}` 的 `summary` 與 Python 相同：以「#ID」搜尋第一筆，ID 不同時為 null（名稱中含「#ID」的其他玩家釣魚次數較多時會發生；照搬不修正）。
  - 新的服務方法在 `services/monitor_more2.go`；排名結算的查詢抽成 `listSettlements`、`settlementDetail`，RankingService 與監控共用。
  - **釣魚分頁減輕負擔（2026-12-05，使用者反映開起來很卡）**：`fishing_sessions` 每列帶設定與釣具快照（正式環境 3.9 萬列、70 MB），原本每次載入要整表掃 5 次、`game_transactions` 掃 2 次，冷快取時單次就要 1～2 秒，又被每 3 秒的自動更新疊加。改成：`fishrepo.OverviewOf` 只掃一次（依農場、稀有度、狀態分組後在 Go 加總），魚類販售與釣具購買合併成一次查詢；`PlayerRows` 先篩出符合搜尋的農場（CTE）再統計，總筆數用 `count(*) OVER ()` 一起算（不再整個查兩次；查單一玩家時走 farm_id 索引）。前端 `loadFishing` 的自動更新最少間隔 60 秒、上一次沒完成時略過（切換到釣魚分頁時立即載入，`TAB_LOADERS` 的載入函式會收到 `force`）；點選玩家只切換反白並載入明細，不重新查整個玩家列表。輸出內容不變。
- **程式進入點（`cmd/farmgm-web`）**：
  - 啟動：`go run ./cmd/farmgm-web`（或 `go build` 後執行），讀工作目錄的 `.env` 與環境變數；`DATABASE_URL` 可直接沿用 Python 的 `postgresql+psycopg://…`（自動轉成 pgx 形式）。
  - 設定錯誤、資料庫無法連線或 Migration 版本不符時印出「[啟動失敗] …」並以結束碼 1 結束，訊息不含連線字串（已實際確認錯誤密碼時不會印出密碼）。Python 設定錯誤時是 pydantic 的例外訊息。
  - 連線池大小為 `DB_POOL_SIZE + DB_MAX_OVERFLOW`（pgx 沒有 overflow 的概念）；取得連線逾時 `DB_POOL_TIMEOUT`。
  - 背景結算（`BACKGROUND_TASKS_RUNNER=web`）：啟動後立即執行一次，之後每 `RANKING_SETTLE_INTERVAL_SECONDS` 秒一次；有結算排名、競賽或世界 Boss 時記錄 INFO，錯誤只記錄類型（同 Python `_auto_settle`）。
  - 收到 SIGINT／SIGTERM（Windows 的 Ctrl+C）時：停止背景結算、通知所有 WebSocket 關閉（1001 Going Away）、等待進行中的請求最多 10 秒，再關閉連線池。Python 由 uvicorn 處理。
  - HTTP 伺服器設定 `ReadHeaderTimeout` 10 秒、`IdleTimeout` 120 秒、標頭上限 64 KiB；不設定 `ReadTimeout`／`WriteTimeout`，因為會套用到升級後的 WebSocket（請求本文另有 1 MiB 上限）。
  - 日誌使用 `log/slog` 的預設格式（Python 是 uvicorn 的 logging 格式）；只輸出到 stderr，不寫入密碼、雜湊或連線字串。
- **密碼雜湊工具（`cmd/farmgm-hash-password`）**：提示輸出到 stderr，stdout 只有 `ADMIN_PASSWORD_HASH=…` 一行；長度以字元計算（Python `len()`）；去除所有 BOM（PowerShell 管線）。終端機輸入時關閉回顯，按 Ctrl+C 會先恢復回顯；Windows 與 Linux 以標準庫 `syscall` 實作，其他平台會警告輸入會顯示（同 Python getpass 的 GetPassWarning）。管線輸入時逐行讀取，已實際確認帶 BOM 的管線輸入產生的雜湊正確。
- **介紹網站（`internal/site`）**：
  - 端點與 Python 相同：`/`、`/static/*`、`/favicon.ico`、`/api/info`、`/api/guide`、`/api/stats`，只接受 GET（含 HEAD）。2026-11-14 起另有 Go 版新增的 `/api/guide/{part}`（分段讀取，見「Go 版新增的功能」）。公開網站，不做 Host 檢查（Python 也沒有）。安全標頭相同（CSP 允許 Google Fonts），所有回應 `Cache-Control: no-cache`。
  - 快取：統計 30 秒、手冊 60 秒；查詢時持有鎖，同時間只有一個請求查資料庫（Python `threading.Lock`）；失敗不快取。快取的是 JSON 本文，回應時不再重新序列化。查詢不受用戶端中斷影響（結果仍會快取）。
  - 錯誤：資料庫錯誤一律回 503 `{"detail": "統計資料暫時無法取得"}`／`遊戲設定暫時無法取得`，只記錄錯誤類型（Python 只攔 SQLAlchemyError，其他例外是 500）。
  - 靜態檔：以 SHA-256 產生 ETag，`If-None-Match` 相符回 304；沒有 `Last-Modified`（嵌入檔案沒有修改時間；Python StaticFiles 兩者都有）。含 `..` 的路徑由 `ServeMux` 清理後 307 轉址（Python 回 404），仍然讀不到嵌入目錄以外的檔案。
  - `/api/guide` 的內容已與 Python `build_guide` 的實際輸出逐值比對（4 種資料庫狀態），全部相同。差異只有：時間是 RFC 3339（本場世界 Boss 的 `starts_at`／`ends_at`；`week_start` 為 `YYYY-MM-DD`、`ends_at` 為 `+08:00`，與 Python 相同）；一般物件的鍵依字母排序（前端以 Object.entries 顯示的守護者傷害、季節月份用 `OrderedMap` 保留 Python 順序）；世界 Boss 獎勵中同一份獎勵有多種物品時依代碼排序（同監控 API）。指定物品依資料庫 JSON 的順序（預設值依 `wb.DefaultItemOrder`），與 Python 相同。
  - 時間：手冊的「現在」用 `SiteService` 的時鐘（正式為系統時鐘，Python `datetime.now(UTC)`）；統計的「今天」依資料庫的 `now()`（台灣日期），與 Python 相同。
  - 音樂設定：音樂仍由 Python 執行，Go 的 `config` 只讀取介紹網站顯示用的 `MUSIC_ENABLED`、`MUSIC_APPLICATION_ID`、`MUSIC_PREFIX_COMMANDS`、`MUSIC_PREFIX`（1–5 字元）、`MUSIC_PLAYLIST_LIMIT`、`MUSIC_IDLE_TIMEOUT`、`MUSIC_VOLUME`（範圍與 Python 相同）；`MUSIC_BOT_TOKEN` 只記錄有沒有設定，不保存 Token。
  - 程式進入點（`cmd/farmgm-site`）：連線池 4 條、取得連線逾時 5 秒（Python pool_size 2 + max_overflow 2）。與 Python 相同，啟動時資料庫無法連線也照常啟動（API 回 503）；Go 版另外檢查 Migration 版本，不符時只記錄警告。HTTP 伺服器另設讀寫逾時（沒有 WebSocket）。優雅關機同 `farmgm-web`。
- **測試**：`svctest.Prepare` 由 services 的 `setup` 抽出（行為不變），web 測試共用。Python 測試計算 `MonitorService.snapshot` 的呼叫次數，Go 改用 `SnapshotCache.builds`。

## 已知風險

- 第 1～4 階段已完成、第 5 階段的程式完成（第 1～8 批），Discord Bot 還沒有實機測試、也還沒有取代 Python 版。Python 專案之後若再更新（新的 Migration 或規則變更），Go 版要再同步一次，否則啟動檢查會因為版本不符而拒絕啟動。
- `Retrier`（死結重試）已移植，但服務方法本身不會自動重試；第 5 階段 Discord 面板的每個服務呼叫都必須用 `Retrier` 包住，否則死結會直接回傳錯誤給玩家。
- 資料層與服務層已以移植的 Python 測試驗證；網站已完成的部分以 `test_monitor_api.py`、`test_auth.py` 等驗證，程式進入點也已實際啟動並以 HTTP 檢查（首頁、監控 API、安全標頭、Host 檢查、靜態檔、管理員登入），介紹網站的 `/api/guide` 已與 Python 實際輸出比對，但還沒有用真實瀏覽器實際操作過前端（監控頁的圖表與 WebSocket、管理頁的各表單、介紹網站的手冊），上線前要確認。
- Docker：Go 版映像與分階段上線的 compose 覆寫檔已建立並實際啟動過；正式環境還沒有切換。
- 農田圖片的素材約 21 MB 打包進 Bot 執行檔（網站的執行檔不受影響）。
- **已修正的問題（2026-11-11）**：`db.PoolOptions.PoolTimeout`（`DB_POOL_TIMEOUT`）之前沒有生效，連線池耗盡時請求會一直等。現在 `InTx` 以 `DB.Acquire` 取得連線，逾時回傳 `db.ErrPoolTimeout`（Python `pool_timeout`，Bot 顯示「伺服器忙碌中」）；排名背景結算的 advisory lock 連線也一樣。
- 新增的依賴 `gorilla/websocket` 不支援並行寫入；目前每條連線只由一個 goroutine 寫入，之後修改 `web/ws.go` 時要維持這個前提。
- Discord 函式庫從 discord.py 換成 discordgo；Pillow 圖片合成要改用 Go 的 `image` 套件。這兩部分的行為差異要另外驗證（圖片與 Python 輸出比對；面板在測試用 Discord 伺服器實際操作）。

## 附錄：檔案清單與 SHA-256

共 760 列（2027-01-02 更新；不含本說明檔、`.env` 與 `farmgmdiscordb-old/`；農田圖片素材 `internal/bot/farmimage/farm/` 合併成一列：各檔案「相對路徑:SHA-256」依路徑排序、以換行連接後的 SHA-256）。

| 檔案 | SHA-256 |
| --- | --- |
| `.dockerignore` | `2c4d08e384b50727c6e2625aaf05baf0e2dab0673745fb76cf08cb86e138a3a0` |
| `.gitattributes` | `63ca547940a6eb8d6d98f5cdaf558d8b1ca507683405a68162bcc98a0399bafc` |
| `.gitignore` | `ed067cba1c2cd0c55afd8095173c8430273d1ab5645a95e4861da299abfcd289` |
| `Dockerfile` | `e183be482a0e542f490e216f581bdeda06b5909d1e4c209794b62277fe53bc15` |
| `README.md` | `24582f114be21999d3ccafa5cbe8de92c21332677700107c7578f6d521499654` |
| `cmd/farmgm-bot/main.go` | `d95b73f26e086742063bc6a6acb898f37d4f5b9a762f26e73dff5e5c7cfdba04` |
| `cmd/farmgm-bot/main_test.go` | `857646c725d083c0075aade2272e386f86ac915f61e37c75bb3c9e8849b9ccc6` |
| `cmd/farmgm-hash-password/echo_linux.go` | `c5bf2bd0fe6941167625dd003fdabf2a4225cbe1b784f00a50dbd6994d0a53a0` |
| `cmd/farmgm-hash-password/echo_other.go` | `46c82871cd3164f40583a5a855fd1a6a189597c58508d8997d340ed0bff0594c` |
| `cmd/farmgm-hash-password/echo_windows.go` | `2b3f6e8fdd1b0f67de6876f24e61bdf3ec407e1c7f46c26d5fb5e6e5eb1cf1fe` |
| `cmd/farmgm-hash-password/main.go` | `c8a575338665560d21e7c1f35958806e0cdfa54202cff316a189c61a3b0d3569` |
| `cmd/farmgm-hash-password/main_test.go` | `73c4c45e4e63da6179d55a8ce2be03639f5829b0ca09685b68ad96a609bed64f` |
| `cmd/farmgm-site/main.go` | `51026fbeb0474de788b1ff182f453a9ff026bbb8cc541b084294d527acec6275` |
| `cmd/farmgm-site/main_test.go` | `33876694f04134175628c59d76dc2f75b73bf4f950d1ccd9d2bd45849bd3f1d6` |
| `cmd/farmgm-tool/main.go` | `613896d9d2c215b7b8a1361b54cdbd683807d69e93a548d5dc3443f461060c00` |
| `cmd/farmgm-web/main.go` | `b8d65e59b311521dee9d8d9907442415931de99b1fee1f441614e23737efe138` |
| `cmd/farmgm-web/main_test.go` | `e0307c4968dd7ccb9147632e7bc8a11ca91d81b36b073dc3fa47871a4661f1e0` |
| `deploy/docker-compose.go-bot.yml` | `7b2a3564635d9f3d850d4ab66187bb85987c2970951ece4eace2bca7ba617cc7` |
| `deploy/docker-compose.go-web.yml` | `2e9377d8449c5d0e04f9cfe5d307b8feb4cedef042c0ad877ba8e2a948e3966b` |
| `deploy/docker-compose.migrate.yml` | `bcf5ddd071ee2aca4d96a12788547aa7b1f982e4296b6044a3077fe6b87c8a34` |
| `deploy/docker-compose.redis.yml` | `147fa6dd9be86d7eb7fe644e10c27de3f7df7ca674a760e21f99e04ece6c47b9` |
| `example.png` | `4e5518d164aa819abcbec3f33e62731e93c1591781957cf65fcae54f69d58938` |
| `go.mod` | `0f677fcf628adbd2910231efd84f04bba5a165c6876708eb4d121315ff8a6f17` |
| `go.sum` | `ba7536190d562ae1521184a35deadfb22892d9a0a1b33fb040639fa74dd5fa30` |
| `i18n/README.md` | `5804b3be07f09e59ea5ac2e9a3939e09765eb418d5ed9965ba0b74abd70bfedc` |
| `i18n/en.json` | `6e0577d027bbece859b8d044a26fa1a892df0d63545694a81453632e6f4f82a3` |
| `i18n/en.text.json` | `6d0e5e7b45d3808dd75ac2009d7f4ccd16f1b1a9fbb9df1c40a1636e9ea4bfc3` |
| `i18n/i18n.go` | `108316fa4af9e0cb138f5ae19bd9407d154470092f4e35fcdb657be6ed683375` |
| `i18n/i18n_test.go` | `ecc46f29399efafd305ab35c804a7ce3a79f20a86d60fb83adaca800faa2b4e2` |
| `i18n/site/en.json` | `ad6043619b2b95435837c3acd8c593bf719473f19be050849fe39103edf9de95` |
| `i18n/zh-TW.json` | `6c392783100d0c5c7590502e8e7e8c1bc03f000948f0b3d445c9fd867c695fe0` |
| `internal/auth/auth.go` | `55bc1edd9db87504cf98860cc91194cee22f0fe6f3a1efcba35e5907c4b88605` |
| `internal/auth/auth_test.go` | `5fceb18103f2cb1ec8ced5bf79854cccaedbd732fac5de4fb8e0f1bd507c192b` |
| `internal/bot/commands.go` | `80b50cd640e7416283f4f15e932141a8b568f7a45a81679a0038d357fd7bc81e` |
| `internal/bot/discordio/apierror_test.go` | `99fc2f32f09de5870c9af398b39f8ec841ce0b4ac377f73e82042dbb8deb42ee` |
| `internal/bot/discordio/bot.go` | `46f976b3bd663e46bc1c7a07a264a695e374f7c5e452d32f2f0021c1bb052922` |
| `internal/bot/discordio/bot_test.go` | `19fc4e759501aa7e9d9010094f710e0eea340aad16981b7ee7b13eef6731de7c` |
| `internal/bot/discordio/discordio_test.go` | `dd52c41ff3499b1f156bbffbbe5e19e32963dcac00f96669ae27811a50d7d575` |
| `internal/bot/discordio/interaction.go` | `5e8a7d4243ab33bc1b846be92855451876544e1b6520fe7662edd05dce707cda` |
| `internal/bot/discordio/members.go` | `54bb6c9f1d635694ef5e6947759f0c10eaf9659a747d99cbde604ca2f64c5cc1` |
| `internal/bot/discordio/members_test.go` | `ae99ee889654deccfe1dd98c41a62ba85e3941ff04b248efd35a84b1b40d7931` |
| `internal/bot/discordio/music.go` | `1a9e9d3d4ae3a55a450492fd2367caf9f1a0a7b5a7b8d31208e50c76c6da2d2d` |
| `internal/bot/discordio/race_broadcast.go` | `c5949698a4254141aa74856f475a6d46b1af7cbc9f1f4c547c84c2f054e695a3` |
| `internal/bot/discordio/reminder.go` | `b551f6669f0ffc7ffe2e354e007f99f574db6ed0f28b85cd567563940a89289a` |
| `internal/bot/discordio/topgg.go` | `3e5fce617f94d8542344bab51d659278bc1d86023c96f38ddbf77a2331653617` |
| `internal/bot/discordio/topgg_test.go` | `86ebff0ea66e401f3da172db1f0489d3d5c77b4a815f2843c7b69bb7c40e216a` |
| `internal/bot/discordio/wire.go` | `6c5f66c58f17470f8d97cca7748507e00d8c0206549e2d934b647cdbea1e338d` |
| `internal/bot/farmimage/caravan.go` | `b86ffc336802f741c07b2796091abfc21e5f4b1ac3291330824b1ef3341f5da0` |
| `internal/bot/farmimage/caravan_test.go` | `e9c29d86b176dba33e3d94ceea7ae243d8a1595f4b26f6fb6c624c60b3a19c6f` |
| `internal/bot/farmimage/cellar.go` | `e10745fcd7fe90db8c12fb2b266eae249859c983720f98671afead9a46766e42` |
| `internal/bot/farmimage/cellar_test.go` | `99925428cc76f070969820f22ff1fb25823847f234dee6bdd0a8d132456135e0` |
| `internal/bot/farmimage/decor.go` | `e847e97f839448de56d5bb25a2f9646368f8aa744653368f85d369bdb34b545b` |
| `internal/bot/farmimage/decor_test.go` | `11ca61b171f62046a8334fce8a34145091b567923d5931b841396cb2bd21d36c` |
| `internal/bot/farmimage/farm/` | `3f99b7694162ac5121eae3b819f83f5691b301120504207d1cdb4b07e25ec0e1` |
| `internal/bot/farmimage/farmimage.go` | `91a0b2316dd2013ff004694cc9d0bb07f14909b397e7fe33fadb3b893ff64e41` |
| `internal/bot/farmimage/farmimage_test.go` | `983bd1efb25dba0830eeb366a8abd09e475b340247a5c14d065f28317b590267` |
| `internal/bot/farmimage/field_theme.go` | `530db9cace46b74abc50851f36082ee77ac62c457e5b139cdd51623c5fa4920b` |
| `internal/bot/farmimage/field_theme_test.go` | `5466274f864e3639c86adec49e2bfce7a6aa1a8eff7fb656cd5ee3df96f31e50` |
| `internal/bot/farmimage/memo_test.go` | `268df8771eb003325caa13707a788b02faf7601b3b33fe1a2bc31b45c28a6463` |
| `internal/bot/farmimage/npc.go` | `78e8b952bf3244d5f3ce8dfc8c457f3dbee421bba2955e626ea8d8b7d56bac09` |
| `internal/bot/farmimage/pillow.go` | `d8f596b85541d8392c338ecb05b8c459ae1dc156b46d5209ec52807a2f0911a8` |
| `internal/bot/farmimage/quantize.go` | `d6477533bbd910ae659ca43e9f5e1bc834ebea719f7951573e346e86ba995e11` |
| `internal/bot/farmimage/race.go` | `0a51fa22b4a1661f4b67ee6176b480fe4fc89aff39de60de0b25000754fa3569` |
| `internal/bot/farmimage/race_test.go` | `65e57b921f98e26ec76ce607d34db6a46d2fe9751faf37af830d0c17c3aaa5ba` |
| `internal/bot/farmimage/sceneurl_test.go` | `b71dcab509e25a302485fdc2bfc6c6e6a84109a67336e836d8c8bebb3fe8f114` |
| `internal/bot/farmimage/style.go` | `ae5301f6062be8ac7eef512c12d02199dcae72e4cb5657b867c11d1a5a8afdac` |
| `internal/bot/farmimage/style_preview_test.go` | `4dac620eb95703399930e50ebb4b2f9871b762701f18a29118e7672d56aeda68` |
| `internal/bot/farmimage/town.go` | `1de9fc4ce2c6a7018c27c5d6b577eeae45c988ea0d35c92f524ef36e463a0f85` |
| `internal/bot/farmimage/town_test.go` | `866ef8c78290263f0ae9861488c1ac4a0f8e851e3c4359c3907d48cb88fa7fc7` |
| `internal/bot/farmimage/visitcache.go` | `d4fdd30935fbc4a64f232aa6328f4b5e06404775675a7a04ffcd1dd5822a40a6` |
| `internal/bot/farmimage/visitcache_test.go` | `51c01ab390c8fb2572090079641a4d5193ccdc77bebe06bf2f42026a622efea4` |
| `internal/bot/format.go` | `c3ae65b6d6f7fee3244dbf728435495d6cdc062129666572767bc111fd6f1053` |
| `internal/bot/format_md_test.go` | `be55bb6fbe583159b017f98f36b9389a82c88eca9a686df4e5ece22fd021e092` |
| `internal/bot/itemusage.go` | `113abe87420fa33a859f649a2c308399ca9044b49f06fd804cc9402bfcaabec7` |
| `internal/bot/latency/latency.go` | `22b590b542029a0f8ff74b33c71e4fad3ddfa537aa1e1f4fcb6ef77867685b0d` |
| `internal/bot/latency/latency_test.go` | `dd8f6b4595bcbd3a147f84410d74893bb1a87d39b16472a0e717ec8f002dd78a` |
| `internal/bot/layout.go` | `23cba38aa7adf7882d4d8204efd60719a66a163b11a398cd58c49ebf1f5e71af` |
| `internal/bot/pages_academy.go` | `011be460f62722c0194383b1f157f924494425ae4506cf5a084730b9541448af` |
| `internal/bot/pages_academy_test.go` | `1b0cfa6cb2d7d969e3ad83fdf5de0f66483dfc2fdcf3ed8b55b308bb4b636408` |
| `internal/bot/pages_aid.go` | `a7f886638ae4f7ccf1883845e57635f524edc4bbbeb6cec18ecea2b126cf29ab` |
| `internal/bot/pages_autofisher.go` | `fc35efad382488a4c73d994686cc43bb597ceb43c9421be5146aebcfb8010109` |
| `internal/bot/pages_autoplanter.go` | `26c6aff85036087d8c9e41d81b37239e81258b011731322e9e59b4994249497b` |
| `internal/bot/pages_autoseller.go` | `3f0c2b1f4da7212311566bde88f3ec27e436fdbde7f00764769b72648462b6de` |
| `internal/bot/pages_beehive.go` | `b804a35d7ad7d25d264c8ad3bddea8974fbbb27ee962d2f215d56774e115347b` |
| `internal/bot/pages_blackmarket.go` | `3230cbfe2397b8ff0a3a3957895b4fd42afe5e51f5126d78a76f7ccf509efc3c` |
| `internal/bot/pages_boat.go` | `b166af8c945b7b730788ba004220ba8fea1df06b360ebf238046dc5792a3b630` |
| `internal/bot/pages_boosts.go` | `508708f3f6c72ede400fa2dab5b7327a6bebb89e6fa6333aa6a4c4c20e0b4295` |
| `internal/bot/pages_boss.go` | `76b14781afe644984bd09166f21297a9a4f3ced5f240ea0837c65e0051f098ea` |
| `internal/bot/pages_buffs.go` | `721000fd14698d9fb97f7feffbafa30e87a380250ff84fd78dbe7639dd9c1016` |
| `internal/bot/pages_caravan.go` | `fd109ef6f6f7d9742066e1dc8812aba33b98b5e55b092444cdb7a38b409e193d` |
| `internal/bot/pages_cave.go` | `990abce8d7864060b5c0a1020d554446dc07f52bf185fe1783a75bf567f56152` |
| `internal/bot/pages_cellar.go` | `676162a2fc7f2552f9bddf1db332217f29d02d3f77b7751e8c47f8ace6af072a` |
| `internal/bot/pages_craftprices.go` | `ebcbd577300b728d7a60b5a76fcc0a8761ba741b1de5aa6ab811bd24e7bba3a9` |
| `internal/bot/pages_decor.go` | `21d641eb56074241a963c8faa6dc2f8bd62b4f7fdbe1f4d6f4b1e89b937a315c` |
| `internal/bot/pages_discard.go` | `2350f2cd09d29de87f8ccdf1a70f0a86e403500b2b1696b669c58fc64535a12b` |
| `internal/bot/pages_encounter.go` | `a14879310b9479b31a89154379c950955691270ff2c45b8f18654f0c351712e0` |
| `internal/bot/pages_fertilize.go` | `106b860502ad2aefa71758fac140d173671eb4e6abb2a3808be3ca3185379432` |
| `internal/bot/pages_fishhelp.go` | `3ea4fe8fc41d7523c0b45380ebfd9e95ca48a2e0cbc4034fd81c4c6068cd3809` |
| `internal/bot/pages_fishing.go` | `2c377ce054c2ade17b3e98e800c3bf4fc22177d3e2a4cdb78063cc0b61690772` |
| `internal/bot/pages_fishnext.go` | `7ae370dfdb385568802a30a10296aba1748da6144614764d8f468dcab89ba037` |
| `internal/bot/pages_goldsink.go` | `85ed31f1de77a590a4a43e9fcbb73d63e87cb399c5d98534dc858c675c951fa7` |
| `internal/bot/pages_grouporder.go` | `b31ba88c7de35fcc3c8097ffc27d348032d4813cb744dca373a8b4595f7c32c8` |
| `internal/bot/pages_lab.go` | `bc3ad5a4355149a003cffeac6faaac941bab7118b447350f0d18931b345f087a` |
| `internal/bot/pages_legend.go` | `f38c1ecb06a0cc7c7f2ab8a05e1bae90795f29ce3f0dea1f7c6f0563e13eb80b` |
| `internal/bot/pages_main.go` | `e807d0b6710be1c1e80446961b2b6ae6c91f6fe2ce21a62332e8351f4c281b8e` |
| `internal/bot/pages_market.go` | `bc8219a1071ef3cea6485f3755f9b4057c35a2c84de08a4d690aea1a7a703f19` |
| `internal/bot/pages_marketorder.go` | `e10a91b3fb7260c3fc2f9637780f60343bf79a0cd274777f3469bb18e3af27c4` |
| `internal/bot/pages_merchant.go` | `27ca9d8a293919f97c353e407751f82b68bbd87267e886705f9e99f9834bae12` |
| `internal/bot/pages_npc.go` | `65c58904b0d81997554e3228c7233553460d372dc1a7006dd1a7c0b17d32da1e` |
| `internal/bot/pages_pond.go` | `f4be2b8791a2b160e53834a19bc28a90b222982c75d43d1173d59fd759ca88d7` |
| `internal/bot/pages_progress.go` | `12ac38ed3a64bf3d7988cfc1e58984745c23d8b16234e75f7bec20ebd3b2cf7f` |
| `internal/bot/pages_quests.go` | `4051c6388725a3905946294b38a38431e24de22ceaaa722d5b64fd641fdc6aef` |
| `internal/bot/pages_race.go` | `ff40d2fa3bec03d5ba0c3761f18bc09324d861bfb5b57b41a59929a273afd8f9` |
| `internal/bot/pages_race_test.go` | `068281ea6297eef6e6aa1c993539b71e7f900d38a40f05eac2d4444b91135792` |
| `internal/bot/pages_ranch.go` | `b75a60a8d4b79eb62ecab8d491f643b94ab1cb996f4c42061bd848fbf761dee4` |
| `internal/bot/pages_reminder.go` | `1c24a71779db2786e7fa698fd2734f26021c189e82b28e16bb65269020f0fb0b` |
| `internal/bot/pages_sail.go` | `8003c0ef39f64b194ac7bc094ef484d16a57f3ebf2325be42701a12621bc039f` |
| `internal/bot/pages_shop.go` | `f2077ccf79f15c4a84d660f86876591b8a9007a20ecb74e28775bacc1caa61a5` |
| `internal/bot/pages_social.go` | `ca7ae7f4fb6117f43c0f877b9442f8c444740398af8ecdb98d536b29ffb99234` |
| `internal/bot/pages_stewpot.go` | `9e5ea60adf36fb3e093422086e5c4bef2f19f42773bdb754010ae88fcd70a521` |
| `internal/bot/pages_town.go` | `b579f521fd218681f08e9915b38307d8dcc2985887dd813d38d331a4aad98b44` |
| `internal/bot/pages_uproot.go` | `77e8d4d3e24de91121ae97ec7b80360e3087f7d654b1e8163280ee649038e9d2` |
| `internal/bot/pages_visit.go` | `9fa953bc11e55380041a85b58bc3cdb259e255374de6a68192ffdf612d50e250` |
| `internal/bot/panel.go` | `6a9f62b808f8406a656a978416a9a22b69279189ffaa14ce5a2f3686acae0721` |
| `internal/bot/panel_aid_test.go` | `bd9a47a8e2d4c871de9c5722030fa2e0a9ca9756636521662d196dbd81c558d6` |
| `internal/bot/panel_autofish_test.go` | `cffeb68a257a894a0891a0e31cbb1df8e587dfe3ac909be0ccdb3b49e330f130` |
| `internal/bot/panel_autoseller_test.go` | `a55072e5675387680c2d326ba0f9a82c766463fda8c8d11ee29b126147ef483c` |
| `internal/bot/panel_beehive_test.go` | `a18352c30626a5111e37610033d5f508310108f5bfe9237d0a0b159fcaac3e44` |
| `internal/bot/panel_blackmarket_test.go` | `0b54df1676cfb7d0a6fceba98424ccc263cea0ed5726688956ce3549f83d2f54` |
| `internal/bot/panel_boat_test.go` | `158559c8b91a72d49bf9c3c20ac236c2830ba8400ef5e7e3a1cb3aab0b333dd5` |
| `internal/bot/panel_boss_test.go` | `b00818378b6a84861329e3d81f80e9f45bcf5db81c9f787e4ce0e368d99c90b3` |
| `internal/bot/panel_buffs_test.go` | `2c3b605ecb40032a65a2a209e68e4c8ef6241d365e9c9e9c5697c6db522e0218` |
| `internal/bot/panel_conflicts_test.go` | `769252a62f446cdcad908127bd23b09c0f35b205ac628b0a3a4ca105f4614f31` |
| `internal/bot/panel_craftquality_test.go` | `889189da63842d877b354e3e34c4d76b1031e2ea6119d6edc8b57aba5a3e5e95` |
| `internal/bot/panel_discard_test.go` | `06401fb27a04e930b44f21731b27bc0720036e0bbf6664788828656a90fa47f1` |
| `internal/bot/panel_encounter_test.go` | `b2231745348d26fe237c68fead79fef24ee1d94b7b470a0c26b7f234e452f9a9` |
| `internal/bot/panel_expansions_test.go` | `1bf7ecc9571a62c7be8fbb19961322afd8fff6afe1819f74765023470dafba34` |
| `internal/bot/panel_fishhelp_test.go` | `d976188aa9e95971b236c6aac33b891370637cfdb8994f4f86a01180777775e0` |
| `internal/bot/panel_fishing_test.go` | `e5b818df5c651e1973cb91ec3abe0a7c90ac07a625fe4e6ef2f3ba6ad7107499` |
| `internal/bot/panel_fishnext_test.go` | `f708784670c962c06ec1e589d1e7399d1bf27dcadd0a7971dcd0ea24eb1facba` |
| `internal/bot/panel_gearsell_test.go` | `9c3f4dbaf5b6d31e177afe2bbe3e88fdd82133d2ad41b301b08667a927a69e94` |
| `internal/bot/panel_go_features_test.go` | `c6f2bd74784baec2e41f7786e84509b7782d764e053629bca4adfe779cd09dda` |
| `internal/bot/panel_grouporder_test.go` | `0ec9e988d39162301321ceb471cb2f7877eca23472d9910052b2ec59828540ff` |
| `internal/bot/panel_habits_test.go` | `0212fb53842803c0340ede234989c5d6bea86da38b52bd47263c2bd3ddee428c` |
| `internal/bot/panel_lab_test.go` | `4f867098dbde9207754d07ef800d21bbbda78ff5a001949a93f29c6cae6fc866` |
| `internal/bot/panel_legend_test.go` | `8a96f53a746a9706271a4a46c273823ed0d83b49a4b5bd698747b52354e1d0cc` |
| `internal/bot/panel_market_test.go` | `0e375753f44dcdceb60f226c28ec729a4866a46e22972e14974e69471b563a1a` |
| `internal/bot/panel_phone_test.go` | `a880ac0dca69d42648c37454e52706e27d2b7d2ba8bcc68d5547f257922b5ae6` |
| `internal/bot/panel_progress_test.go` | `bde0eb53cc04b9c9d893705f75134e1f529cb1d0b6c348d451a8b641372c630c` |
| `internal/bot/panel_quests_test.go` | `681f3da8f7b19db0c68aa50b01657ac7255a4d369ecdb5661464aefef5060cee` |
| `internal/bot/panel_ranch_test.go` | `4f64ddce2990eb55b142198727b2d1dac8802e3db0305994f005fa818fd28c72` |
| `internal/bot/panel_sail_test.go` | `0e8c9155b030b2d540035ad34b92efd98acc61cac97ec7d0836c8eea76289857` |
| `internal/bot/panel_shop_test.go` | `2b5c71a00c062d6c82b065ceff4416717a284d9f566aaca800f89f71085b32fd` |
| `internal/bot/panel_social_test.go` | `4ea496c03900c07ef63d88cfaa0445ce72b162e50f73715ea693f0c59bce6add` |
| `internal/bot/panel_stewpot_test.go` | `c5bee8a716ce56b896384d7fe180a639c9d0f322b0178e8133cb1ec02e2c309a` |
| `internal/bot/panel_test.go` | `9159ad51a20600976b25fa3114d34a9439c9abe2dc1c02de4c60f56ea81dc9cb` |
| `internal/bot/panel_town_test.go` | `152601cbf6782118e342c44bca6a39792674166f3de2ab10ee3cde3a166e768b` |
| `internal/bot/panel_upgrade_test.go` | `901f32ca3f493fefa8781c9282fa47bd410b02313b06aa79c31b94f34361015a` |
| `internal/bot/panel_uproot_test.go` | `31fd72d617e5b5c7e4d369b9a57701b4815a7006668ca1e16a1bd60fdd3e86ea` |
| `internal/bot/panel_vault_test.go` | `66b39821a38445f3f29d942cc8f3fa5cca5f0eb0c0f128da099bebed6b9f4d5f` |
| `internal/bot/panel_weather_test.go` | `1e1beb4dcb3dad56bfc77798bac6041dfb5b3080857500e91ccb0954b0a8e3b5` |
| `internal/bot/querycount_test.go` | `9794635f3284ade0002413a3876fb53170a10ef46747cb77af1475733615cbcc` |
| `internal/bot/render/render.go` | `3ae595db2c272fff5578b2977e68c8a0950f9797c85b4c87ca58a5bc6476a1ca` |
| `internal/bot/render/render_test.go` | `6ede2961d1547a3b6fe7538bdf6f3c9a41118f5446b9156aa377e2b437871fb8` |
| `internal/bot/runner.go` | `cdc4ac56fde053cc18a49912202f6b805180e2930059794d810b6361758e4d54` |
| `internal/bot/runner_test.go` | `615c7b85dd2d538d5cffdb9e6a392fb2a236d5fbced66896742498f27ea00973` |
| `internal/bot/scenelinks.go` | `71fd73fd61a837e35e92f605029e168fb0cd7109ad0cdeab5f5ef352c6e8f013` |
| `internal/bot/scenelinks_test.go` | `051809f47b8fe2032564e4d2deb3397242a368bfddc1593a3e2b491260fc03d2` |
| `internal/bot/stress_cpu_other_test.go` | `78522fc600e79e09ea6054fc2f5b78ce2994ea89392a2aa8812c1f3069b6d134` |
| `internal/bot/stress_cpu_windows_test.go` | `e2b3c8c04414cfcea83bb195f204174de8fdbf75c1de14f377a351e7cf548225` |
| `internal/bot/stress_test.go` | `983b17a316cc3af4ffbe92ebd947d7c0d37f0fef13f41a12f45d775d01fb6f72` |
| `internal/bot/ui/ui.go` | `4088358f28ada28260f3d1c2e7a655b04395e88c274da5e843639f638d283613` |
| `internal/bot/ui/ui_test.go` | `15949b62a68d3ff0c16ca8bf88ef51518f095632471836514c1d606475f680f1` |
| `internal/bot/ui/uitest/uitest.go` | `f2b0c4671edcd138ccfb6e2cc0bf44cdd9a974e91b392463c6c0c12fde3031b2` |
| `internal/bot/ui/view.go` | `2d6905a2bb23c9d2285f565ee0646758d77a5cc88746b1d3b97d9355a97de858` |
| `internal/cachebus/cachebus.go` | `d8eb7e555f6e64732a472d3600dcbc5d2f802c5602831aa10784d0f40560bb55` |
| `internal/cachebus/cachebus_test.go` | `b33d1ad0c0783797170a18aba19508056bc9229745c6ee3ab600c8d345d2a1da` |
| `internal/clock/clock.go` | `0017235591ecf1d508aecc3c361e4d7c4a51258fea9c78d7e1049e61e8a4c7be` |
| `internal/config/config.go` | `8841c05de1c7b20b1d3a310c0240586b39b8570055054b62c6dddf5299014ed1` |
| `internal/config/config_test.go` | `fa6a3a6eb9c17219b81e99d8dc063cd61399f6cff0bf07d6ec163e8f424ff7bf` |
| `internal/db/catalog.go` | `911a747fb253112b8f2363225e2dad82997330ed40a407edabe39f26a11c5d57` |
| `internal/db/check.go` | `cb3193e6eb1853f1d8fd2733478b65e54ed1a24fd960e47fcf6a0ec89b746589` |
| `internal/db/db.go` | `7498451f242a1afb51dd89051550b69ac7d87205f2f2cb9b700c6b592235a326` |
| `internal/db/db_test.go` | `bf473f1a9340324c4ba48da4104b59b728bf689c9b7400a81f41fa1f31fd6543` |
| `internal/db/models/aid.go` | `948a4ef30db3cd35f13cf53441b0d8f07eb8a9e5ce139107050ba694ab4a724a` |
| `internal/db/models/community.go` | `f59709696e001b814f8477fff9baf911889999cf64e30e5293461ca566575fa6` |
| `internal/db/models/constants.go` | `c8cee29a9d3b7b4255a4aaa1fec321f1d96d270bd4a49e417abce09a2e81f836` |
| `internal/db/models/fair.go` | `d17535e24c2d781de2bc463a66dc0c779d2316a3bcd2ea8356a5454fbbc41777` |
| `internal/db/models/farm.go` | `5f624d943cfdb30d9b8f207224d9bf9b97a4201f565c96a3911d917fc4c8575a` |
| `internal/db/models/fishing.go` | `d8a890a412e2ab63796b3089110d6b024204916ce035e389f3ea4c8f573bbd46` |
| `internal/db/models/market.go` | `e28dda10fd0ecff76e6d34e710b08ad17cb9b2b1d2112a33a788be1c14d73bf3` |
| `internal/db/models/models_test.go` | `0990560e5427540bd28e77496ac1aa7b8123f9bce305da320490140e02a9669b` |
| `internal/db/models/progress.go` | `cb00f6be2b603ca016c0aa8249be88bb3e4315e744ef270a76c7a1da1c0f8c68` |
| `internal/db/models/seedlab.go` | `412dd8e6cf26565d52bbb28bcd84dec74d8392e6b76049c1a1224755667aa285` |
| `internal/db/models/worldboss.go` | `1f2db2b61d9e2e8db289a7bc1ce0a83a27556475c599307f57750125de51acd7` |
| `internal/db/sqlutil.go` | `f7dcffee8eea287b7a0c182547300fcf6917f9ba7cb8e4d9e86eb3be2f3496b0` |
| `internal/db/txcache.go` | `9979cd0bf7e3275bcc55139caee976ee08e7ca2d61b24b2390c75ed9e4120965` |
| `internal/dbtest/dbtest.go` | `fc184bde830d3ad1df377c1c86dc8ed34512c92a3491625b1cc3846db91415ed` |
| `internal/dbtest/reset.go` | `d11448c3b363cbd07d2ff93bb8cd939ddfb855a6c98dbbcb717b8f0e429c22bc` |
| `internal/dbtest/reset_test.go` | `db536239c940c4a4a00a0f8d75be184c8083ef52c2e77851bf14b2f86972260c` |
| `internal/dbtest/sqlcounter.go` | `beb71ca22e3ee4dae728622aa5718563b57638bdb03eb28cdf3de29fcbabb6b2` |
| `internal/game/academy/academy.go` | `50438a5d46737908d1fa93a3153f1a9715b3b4d90d54554761e9e9229636897d` |
| `internal/game/academy/academy_test.go` | `bfe95a0fd2ad019b9d10b9f301550de0c5c22918da323487fdbac36b9f4db8da` |
| `internal/game/academy/materials.go` | `6f6d3af7a9aa7faf3cb7963526fe670f7ec21bcfc9f42f01bcd90cacde98822c` |
| `internal/game/academy/perks.go` | `313692ef772166c468857c1608a1583bd2d28287befe434797de9eb24a9beea4` |
| `internal/game/achievements/achievements.go` | `356f066c06db3daec016307b095fb6ad9f0191179c74c72bafc68f9829f487f2` |
| `internal/game/achievements/achievements_test.go` | `13a20563d8cb7c7d6d908a84eab1a548ce0321656fd0baaba8d253dfaac4c40d` |
| `internal/game/aid/aid.go` | `9df48d970c49ecb4ca61b26a7c30016de67db29ba323ebc400bf46f51df0c0f2` |
| `internal/game/auction/auction.go` | `a9326a56fba881501fe6d857cc3713f9c9782f7f39e70a5616f1ce5f364b6051` |
| `internal/game/autofish/autofish.go` | `0c90535ca976779ddf8a74330bc094adff26c6e55d55cf9cf26b3a13c1a79885` |
| `internal/game/autofish/autofish_test.go` | `3638f72d743d34fa270d8a1f46b33334d83051c326b62e04e80881ad37f10dd4` |
| `internal/game/autofish/modules.go` | `0b93fbaabff9479b6d7ace0e5f6f9904a9293bd11e45a1ff8159c9d3f9abd6c0` |
| `internal/game/autofish/orderparts_test.go` | `270460930a7632601e67cca7b92b535ef5ce30de5dffd682f9c91fbeca4c049f` |
| `internal/game/balance/balance.go` | `22d9e0913611e51700393250846521c6d8386c11e36a740161cc8d19915236bf` |
| `internal/game/balance/boosts.go` | `18df16718981775972e113b633858c6e5d73f58d889b242ceb211d2cd5ccd88c` |
| `internal/game/beehive/beehive.go` | `93eca4a10bffa2741a11ee4a6f826b8782b132c65301294aadf52054fd88b93c` |
| `internal/game/beehive/beehive_test.go` | `4412a1d396b6a60210e20824e8fb4542f85feb62646bd88fa24e9bf3b8f98e5b` |
| `internal/game/blackmarket/blackmarket.go` | `a80904a6cc461310792cca5ab7ec93f46c29662d769489f07556d56ebf9e56b8` |
| `internal/game/blackmarket/blackmarket_test.go` | `eb3c1caa87d48aa1c3f9fd7b2ecc093922bca519e250ff0c7f0186401093bf10` |
| `internal/game/boat/boat.go` | `6651bc7138500d6f790c15d9a7687c8b5ab086dca2033635ca398b570d9d212d` |
| `internal/game/boat/boat_test.go` | `6f05d202092eedaad178b98b29b54db18182a72e6af1a69bd9603026d94c5147` |
| `internal/game/boat/encounters.go` | `902ad90ddb7afb448624e02c7153a7fb03649be1defaecb3cf6b0b7711b4ceea` |
| `internal/game/boat/encounters_test.go` | `650a22f705695d90165380f493f3fc08b8a04e71b8122c70f1c7ab97b9e14e7a` |
| `internal/game/boat/events.go` | `8da63b5a1dd8e8689922b01255b2e29c7efe81c7ffe2332da058dc74e04b67e0` |
| `internal/game/boat/habits.go` | `70e41da48201bb923ee052561230b87d027acb9c18caa81ab57bd0fb4a94b474` |
| `internal/game/boat/items.go` | `48aabb5b99311bd31df05b2694ff0c72ece8dccc6f4783ef4379807d2e847612` |
| `internal/game/boat/items_price_test.go` | `b844ae86adf200b76e7591528b6b4086565d253f71b39771df8dfdaee95f944d` |
| `internal/game/boat/legend.go` | `ddd67353488099d28cc4fcba73685dc0e5365f79d98310ab1eed25b48d7f688c` |
| `internal/game/boat/legend_test.go` | `aa9037900995bb3951ef618a6c29cc97254c5c54d7767e4e994840e50acd6f85` |
| `internal/game/boat/party.go` | `fc7b0d7d0058777c8e29152604bce69abab41d0d48512b5b7bcf719025b43e57` |
| `internal/game/boat/party_test.go` | `1c1a72ed3f926624c1a2ad97614efce148404308c74603ec716ef327c5501944` |
| `internal/game/boat/quests.go` | `80a3ca79fdff8c738d53c3e383eb8489d7629666ddfd188e8a0c1408e134aba9` |
| `internal/game/boat/quests_test.go` | `e9d0a45c11e177b10d019e08d3778abec2b4a932bb914e9ad66e41220e316e29` |
| `internal/game/boat/school.go` | `08a55c3e92de27867b76661317d345bbc0270dc1f32f1197b9e185037c4a05f4` |
| `internal/game/boat/stages.go` | `841c4d9f5cf63d5c99976059d0e7efca6e426f168884bdeb740e23d13278ea94` |
| `internal/game/boat/upkeep.go` | `0012fef6f565e50079035efef6301e7d307255d455176823f763daf3775d9462` |
| `internal/game/caravan/caravan.go` | `f1ccaae306f5d63ec6125aa8f91464136d01c7af1b3ad44f42d55eefcaad2207` |
| `internal/game/caravan/caravan_test.go` | `4cb52e2a3c3b88dafdf7c9963e0ce9015d7d9ef115f8b24c907ea4f41f9edbd0` |
| `internal/game/caravan/drops.go` | `80fcca964cee56a5ac22ba2c03b61f541b51db00ecb3b201d4576580a5ad52a7` |
| `internal/game/checkin/checkin.go` | `7f48d4457a07a7cea8f8ca487c385bd9a8719e833345cb8236ed76506e740d17` |
| `internal/game/checkin/checkin_test.go` | `0ca089b008745912db964774e892ac603c79494cda262f90196b07c23d72c860` |
| `internal/game/comeback/comeback.go` | `6992f54207731675afa72542c89c3a56ee3695da36971d0540a23b481150a688` |
| `internal/game/comeback/comeback_test.go` | `11a4a2044da278a8e4dfd595fe7fbb13af04f28809e15e54ab1255bd5851fc54` |
| `internal/game/cosmetics/cosmetics.go` | `97ca74fef539c3ac5beb109ae718905beffb9425f1b5b4f27e47d0bc188e203b` |
| `internal/game/craftprice/craftprice.go` | `d4a22a219d6e33422f3f6d0c0d9cf789c25edfd7d39bbc7e2e3e9ea5bcf5d3c4` |
| `internal/game/craftprice/craftprice_test.go` | `7d8fc5044a3f587f4bb060c143ee03a648e55e92cbb8feb55110e80c2ea434c0` |
| `internal/game/craftprice/news.go` | `b6ea0bdd9ad7935b2cf762b75bee406237023de44642519931bed8559cd2f32d` |
| `internal/game/dailyprice/dailyprice.go` | `2f6f2fe9ef8092204da6054ca2b23d946be8a9a0c6c8bdcf39aa8a2a5b1b995f` |
| `internal/game/dailyprice/dailyprice_test.go` | `a890acd7bbd578f14ce6c1d8f13d9b7098696af001a69e365e21c6a19f9b0a4e` |
| `internal/game/decor/decor.go` | `2b5ee814ab630f996e95bda377ad0f0050b4317d85982c92406470b7355153b1` |
| `internal/game/events/events.go` | `109cc273202fa556d57e73167f73674b63bf04c4bc6cf32fe3d8cbb73dd38bee` |
| `internal/game/events/events_test.go` | `062450e0d621d3d4c3a66b70bf634ecc57c86ec00d546a45c348b3d010c74373` |
| `internal/game/expansion/expansion.go` | `46244d43a2bc16345fadcb9070009efbc10a0eb2f6018604bf1c83ee063cc12c` |
| `internal/game/expansion/expansion_test.go` | `9335ec528e3729a40b8b385eef92a9e577ea4ac293c19ecc9bc54099fe190ee3` |
| `internal/game/exploration/config.go` | `b17a06906169d5245c102bd8e999be7fe94e5f2a21070de5a45c74acb7b10259` |
| `internal/game/exploration/config_test.go` | `d4c0e93e51686fda42fe5bc53dc61a2ba1203ee7479dbcf189030a63d45cfb87` |
| `internal/game/exploration/exploration.go` | `64135959eff350586952d12f2d56b38fd47bee8a1427ab64f2151b59e9534d03` |
| `internal/game/exploration/exploration_test.go` | `80687e5ea96197c3a149af75879d7d4345f17249a5e2acad142037bec336869b` |
| `internal/game/featurecfg/featurecfg.go` | `9df670e9c365358bf783f89ea724663a69053f6390cb846ad8c80af317b28c80` |
| `internal/game/fishcup/fishcup.go` | `51232544df4c48e2e9c347562e0b31c91aaf7fc8c4724a4c0cb3162297704ad8` |
| `internal/game/fishcup/fishcup_test.go` | `a571bfed35468c7b38aabae5a0f4da8b3ae0268d1c4f8a255fdf44f8be0b30dc` |
| `internal/game/fishing/fishing.go` | `8180770260da5d0269adda8ec8fee65c47c5cd6336e5d2871bd662d9a8c279a8` |
| `internal/game/fishing/fishing_test.go` | `f14fd8ebcee3a92b186c95b34ab1108faf7a3555a7c35fadca6f99b723ed1338` |
| `internal/game/fishing/habits.go` | `c5086a224a7d5504234801f6ee5441d3e087280c31405ec37dd73c393cc6f35d` |
| `internal/game/fishing/habits_test.go` | `24223df22eb3fa11d4d5189ab94d3b67b536e54ace0731910a0c8e1764fde482` |
| `internal/game/fishing/json_test.go` | `7613db59ac20e6f4336bbe131c006a6acbaa7289e43ed46d41072f2dcc5ff470` |
| `internal/game/fishing/legend.go` | `444f50c38aa59b53f3abcb8934b6183e2f2cdea53c428985e74a332ab64e2704` |
| `internal/game/fishing/legend_test.go` | `be09f51a3b187847d82d17f570723b4360b382b055de83564f525f34e36a2677` |
| `internal/game/fishing/methods.go` | `d4210dc07b6d8102bf476df8b0ed90ace0bb70493c6de81c436def3b17257c9a` |
| `internal/game/fishing/methods_test.go` | `d471e7d8b5632f8f257d17f09ceec82870e9e141a97a499a9eb9c443d20234e7` |
| `internal/game/freshness/freshness.go` | `f88d83247a2963e6c369b8a0343a03e8b5e283d99ee49c3d2a09fc2fdfb18f1f` |
| `internal/game/freshness/freshness_test.go` | `948b964f0036603e57ab1e97238738e95af6cebc1c756d6da714a7599335ecf5` |
| `internal/game/gameerr/errors.go` | `8ef4a9f3fbd7885be1b743753fa0747b3b8d63b059b0396a66e5cae77cb6d873` |
| `internal/game/genetics/genetics.go` | `bfd2435c461206e60d5643598b519602a8353186cb544ea78754dc19f983f1ee` |
| `internal/game/genetics/genetics_test.go` | `5d31db2b0d87b24aa8d7c4ef49bdecd7a95a36fd74298b6159df06f34782ee43` |
| `internal/game/grouporder/grouporder.go` | `2b33a3b36f2c1df3fb73aa9fb65f33b71126a654136133ed3d020384ab9cb354` |
| `internal/game/grouporder/grouporder_test.go` | `58171688fe792f28e678d24383f7446c9c0036f9c76dca762f5b88d9418d81ca` |
| `internal/game/hourglass/hourglass.go` | `d7020ab1d5f2ab608fae82b74d600d08f95891f30d3e51f626706c573d85d0ab` |
| `internal/game/hourglass/hourglass_test.go` | `a21c516ec37e0c4847d7a71d5ced841cb9edea886af4466bc3d75343f9af9872` |
| `internal/game/market/market.go` | `377aedece1f50ea7e2eff6cf4ccc7afaf3622fbb87449a6ff83e48b3c11416ba` |
| `internal/game/market/orders.go` | `830ebe0606601dc065c7172ed09f0052fa52c9ee1cfa630cf278fad687e7717a` |
| `internal/game/mushroom/config.go` | `f0e38fc0d82368f0b0d3da8b1cfa7ca281490ae5c9dd2dea7fdd56e4e1fac0b1` |
| `internal/game/mushroom/config_test.go` | `7b7c8d91c598802069508db4c51b57c40af59f29d89bc88fbad5ecdec48ddd7c` |
| `internal/game/mushroom/mushroom.go` | `421f73dd809b751a29b3b13f7729c6e4be2091b98ba3171b0664a07dddcfa098` |
| `internal/game/mushroom/mushroom_test.go` | `35b39bf2476a16b97cfe905809ff4769f7f90d93d429139112a7c4f5534b339c` |
| `internal/game/news/news.go` | `3247b5054fd9dd227678a37ccc98b17d6eca2a0b574880373805007ebb7c6541` |
| `internal/game/news/news_test.go` | `560577fc7d61efc97ab45f69444a995d5177258a2277f890d6ce3b600a894a15` |
| `internal/game/news/pyrandom.go` | `d42860357a6401ee709b1dc6a98c40c21d81be1428f9776b8ffb91e1130a82fe` |
| `internal/game/news/testdata/python_reference.json` | `77d34f8afea0ffe52d7609883be0791e185e197c38f2be509bd2ae926e53d5ef` |
| `internal/game/npcorder/npcorder.go` | `90519951bbcbdd7808538b821719537957f4de3437d0eb83abbe733a852b7aca` |
| `internal/game/npcorder/npcorder_test.go` | `f222c537a1af6f43b2597b0e160c3ba0ce5e54c65f72901470685f80703e1c93` |
| `internal/game/pets/pets.go` | `1a9428e69b8405ce183d5583fefa24157516516afa540e340155f17d3c68b184` |
| `internal/game/pets/pets_test.go` | `9c5346c072056a7e1445ec050a28d755df7f6acce04f54738f11b5315efd3ba4` |
| `internal/game/pond/pond.go` | `4b18f54269c7cf8502da27d9bb7da308e339e97399098829cb782d40f442a7cf` |
| `internal/game/pond/pond_test.go` | `152879e51296ff083d2a925ff869d8bc0517d70f9974990fb184b6a65243c8fc` |
| `internal/game/questboard/questboard.go` | `b7cbea8647d564385368ff4a0db2a8cdddbb1328aad72c7473136421ad85f59b` |
| `internal/game/questboard/questboard_test.go` | `55d468cf0eb399957180b6ab8c8f809e2aa907882031666afc7eae2407419240` |
| `internal/game/race/commentary.go` | `689cec5d743c38e4fd1df3cd6b7270b653c5ad899a19a0804d923ec0b3db03a0` |
| `internal/game/race/events.go` | `81c0b73fd5626db0792878a21399b3db0913ab426716c8284c3ceddac9b211e0` |
| `internal/game/race/npc.go` | `0644f89ac63b5be92e86428e7afb7cb6449b0df4d4cf7f7e206ed26733cf5997` |
| `internal/game/race/odds.go` | `c63a9e0981184eae124ce113fd1080327c39886ef30bea7cd674d492ce952eba` |
| `internal/game/race/payout.go` | `47a28175ba5eed6adf4c77dc5b17fad1f89f0696028c444ebfd5db1caec12bf9` |
| `internal/game/race/race.go` | `3d59b7e135a7e94390b19823d3b630f2348d5c9753ae1237d0e1c680931086ca` |
| `internal/game/race/race_test.go` | `0d39d29825b2900f51c167eb61f628a951e1af60b1d390c24d6648d2596d26e9` |
| `internal/game/race/racer.go` | `29ae9b1378abe0d66681325cf1aaea3337abc4bc896ed7bc1a73b58032b10354` |
| `internal/game/race/schedule.go` | `1262b49ee39d860bd7dfc5eccb4774860dae8a27c31f27d36fa2dc2cb669a30f` |
| `internal/game/race/script.go` | `557f7de726769ef4f3ba817a6dc4e765931046db1928b2d0ba14f80ba7b2f5b8` |
| `internal/game/ranking/ranking.go` | `d806bb18af9bd6b54e886451c638e0e8b4778f951e0453c215d1ce22a3cb682f` |
| `internal/game/ranking/ranking_test.go` | `4d8b0cb1e2a1aa23a212531655100e0f135e0ffc8ad4ef81836d72f999fde97e` |
| `internal/game/reminder/reminder.go` | `953627397591016222350531884d97d3b85d715d81d5d368b6bc60e1c2776679` |
| `internal/game/reminder/reminder_test.go` | `ff8d701fa76d7cbb5a348bf29131382894f46051be314300167bdc6938f093f9` |
| `internal/game/reputation/reputation.go` | `755016121c977691e815a1dfddeb7f9ede8820ed6fad5773999bf078dc91603d` |
| `internal/game/ruins/ruins.go` | `fa6f5797796d511e30f05f0b9291fcb55286d723d7c4c947f670a5b159ad8b10` |
| `internal/game/ruins/ruins_test.go` | `42e7da3de998e4f86eeee4bed39fb9524322d64f82071a7bf98ebf4c1cbce08b` |
| `internal/game/rules/rules.go` | `b6623f90f7b8382101d250767396fbeb539dd0d01e5494e3ebd18f0f0503a3e1` |
| `internal/game/rules/rules_test.go` | `15a50ff32878f023b6ef40aba46da086e51defd5ad01d0b2e95dc1a8c7af76e2` |
| `internal/game/seasons/seasons.go` | `2581153d954715629f19303427397ecbff227b536980859d662a8717ad2ed62f` |
| `internal/game/seasons/seasons_test.go` | `2c73b7e80242a2d8da08b16ab7a3bafb72d5a1e3c456b43b2a44ff4e110a5f32` |
| `internal/game/seedlab/config.go` | `9201a6bb331a44d24aa61d24cda621eb45d6cca655a50fd13433c5cc58e03bcb` |
| `internal/game/seedlab/seedlab.go` | `0b484ca783b436cb4644536916b05e0c6d955a10fe0d4a8a53f06e75a5454fd4` |
| `internal/game/seedlab/seedlab_test.go` | `ae1113f8413cdc53d4a9e04ef37972006a487e790fe4d9da8589d7e8cd9c42d9` |
| `internal/game/specialshop/specialshop.go` | `8e49a49a4b6c98d420e801397b676f7c21f6a883776a97196eb8dce7c0a45433` |
| `internal/game/specialshop/specialshop_test.go` | `b7dbccb2994dfdb8f2a49731b417eaa79c6249edad3a45fd0d480d2e81276590` |
| `internal/game/stewpot/stewpot.go` | `6d710719ed1f9a34b2400af939614444f52c247896fd778ed5f8be3fde197668` |
| `internal/game/stewpot/stewpot_test.go` | `77ae2ce9059cffca9e86a8f672f7eab79c825ac346d9b34225a486bd50687e4d` |
| `internal/game/town/config.go` | `44418472fe8236d86a5103aefcc269c454ce1c97f013fb574d6857e9a302cc52` |
| `internal/game/town/special.go` | `89933d29a1d5c2d9f72ef73c55adee6a3e37644b52eb66a1839711857262b92f` |
| `internal/game/town/special_test.go` | `45d700dd30b231a7723a9d5d59be6a218c085e3cdfb915f2930134deaf9d0de3` |
| `internal/game/town/town.go` | `376773755b8cbb73d01f4ea199b659dba47ac764b07ba52f25e7ea63777e3ddb` |
| `internal/game/town/town_test.go` | `78506eb7d331005be4b398c6fbf6bfcae50e816eba00de6e3f803bca9b6ed4c5` |
| `internal/game/treasure/treasure.go` | `2e8c643b2574188fd3a61c8f02f7c0191620c86a8c69f53b8a22fb846ed01c88` |
| `internal/game/treasure/treasure_test.go` | `9be49cfcd9b411bf328b2e08d08999bb5bcb0f180f0126d206238093abbb91a4` |
| `internal/game/upgrades/upgrades.go` | `61de68fa07e2fdcbed08a8d54e2b9e903c11877e75e1d74dbe938fdb4ceb0f70` |
| `internal/game/upgrades/upgrades_test.go` | `b561158114d08fc0cd7e469d1418d17e704f0db2380fc101c0b5dc939782cea7` |
| `internal/game/visit/visit.go` | `352562d520ebd126d712390924131f2cc32c2b4581f135c8cb5602785815d5e7` |
| `internal/game/visit/visit_test.go` | `b187ece634ecf8edd776f9ff183700b08b0e5f62845d58ed18a62b4c301a8ad1` |
| `internal/game/weather/luck.go` | `bb36f43074de8cdb5f196492205d0cccf564448aca59329a296d2f847548ecf9` |
| `internal/game/weather/luck_test.go` | `4594ec86c2b7335362f6ef7f6ba1af557d6e5572e39119fc155f5548fad5a13d` |
| `internal/game/weather/weather.go` | `9ef8ade48ef3ef708f6f995d18b00eee1003b2d2f009be57b98cea9361132802` |
| `internal/game/weather/weather_test.go` | `60de641e9a012f625b6596e84a61dced40f0bbdd5ea89db6ab5b3c2278586790` |
| `internal/game/worldboss/fishpoints_test.go` | `bb08d0eb546c49a0808fb6de518ee81943b3eb51b3bc4ee318f92f4b9fbc11c8` |
| `internal/game/worldboss/worldboss.go` | `11acd9c5fe317681058da593712614075808e28ee063b839687233076b3b65bb` |
| `internal/game/worldboss/worldboss_test.go` | `ecf564a6af0ad5184b6787a03e4a06651374fc86316473e216dbc78a22bcaec2` |
| `internal/music/commands.go` | `0f077ace95795aefe14d71330c09f8e0b27f4a398aa9fcbca1b1b07451489485` |
| `internal/music/format.go` | `e13108c2306f10d9d5b194aa5c618ceb7c9183650485d6ac1e47b6a5e8636ba0` |
| `internal/music/lavalink.go` | `6287e01748898a9671e38f2c9bef34f5a532411d761a5c727f65fba3e4125bb5` |
| `internal/music/lavalink_test.go` | `2a9245988e6e6d554f3a5f69457e4370550d3879f929ffcfbd5a5a47e0c5ef8d` |
| `internal/music/music.go` | `9ebf655dc736687a8ff3fb679bd4fa3c0f7ae5e4fc682a5058a36a487c75caea` |
| `internal/music/music_test.go` | `8e05b6ec37222f2eca778bff3016eb1aeb32e23fc899d97e1f9a978e1a38d713` |
| `internal/music/spotify.go` | `e9fd065a5162df93269849e5a7eadd033f1d1e90fa4364e444563cf532a60a42` |
| `internal/music/stress_cpu_other_test.go` | `f9ed9dafd9c7f33ca0fab9dec10376a4c1141ccff461741f154bcee8f4f0646d` |
| `internal/music/stress_cpu_windows_test.go` | `f732255002c997712229f6159e351cb104fb6c09581b9191f14ea9ad6c9412ff` |
| `internal/music/stress_test.go` | `46dad0c6fd8fbdcffae29906be78f05f8996d43da0869cadd1ceea4e5ba2cee3` |
| `internal/numfmt/numfmt.go` | `792645f7d8b56d8dd1650b4daff3d696bce1a7af2c6c6fc4a8982fa0cdfe5202` |
| `internal/repositories/aid/aid.go` | `1fd1313ac1c48824cd32dd0e278638a8b3d0eb63b687314e17b4685e74f8d031` |
| `internal/repositories/animals/animals.go` | `12d48b0012c10a7905e4090480a7e7328e885fb18686d2b492b685c724c6c2fc` |
| `internal/repositories/animals/animals_test.go` | `60a62222f56db2a60d505504255c9f86d1754daa10cd58058b307be00c986b0a` |
| `internal/repositories/catalog/catalog.go` | `80fb74c38d6dfc9135ad0cc58ace6777f62fba4fcfc2438360c2a3029613118e` |
| `internal/repositories/catalog/catalog_test.go` | `ee05bc9ccfe990a416cc9a38269161474eca1b6bf8972d0c2bae3fc84a9655c1` |
| `internal/repositories/codex/codex.go` | `4d95da61f821ac820cb7be49af43e9dd659afcb4c487c9b70dea98f7014ee6aa` |
| `internal/repositories/codex/codex_test.go` | `31cfed5a5286323ce4a1adbe3c36e02d39818172c53d5b65528ba821be976637` |
| `internal/repositories/codex/helpers_test.go` | `f1c916ec4707690601a670c6b8a327e22babafb258cf13c07ad721126e3e8000` |
| `internal/repositories/community/community.go` | `7ad3bd048dee7f03b6fb6ac6b8d4d5d0e80182089b4a54c26c72ca88f7881e9a` |
| `internal/repositories/community/community_test.go` | `6a2f6cf1fa19842c9c77b56207703ab4254e874bde8e41252467300bd0e10dfa` |
| `internal/repositories/crops/crops.go` | `53ec3cd852d1200fcbcd1f021d696c93f4451b14ff6d8f1eb0a3b0e68e0ff452` |
| `internal/repositories/crops/crops_test.go` | `bd1d7d8e35b87d3ada06f709aab5aceddc9f512073de058517e19871f12ea2f2` |
| `internal/repositories/defenses/defenses.go` | `4ad45a97e3feabe4d3247b79418b05adfa78b9ac8abead16831abd056cb04b27` |
| `internal/repositories/defenses/defenses_test.go` | `80aeb6a3651affdf584edb6cdd705bca765b04ad8dbf3a417ffd283dde91fe1a` |
| `internal/repositories/events/events.go` | `f785596c371fe3f492b53e9d265f55ed08c27bd0a7e83543907255e6fea2079d` |
| `internal/repositories/events/events_test.go` | `015f565b7a1aeaa8635f3f4e80f4a653094b4c5b53a698a6e87a076d2e57a395` |
| `internal/repositories/exploration/exploration.go` | `c22416f9a8816a417de89f5783e2edbdc3eae68024e266339270346e90674f8b` |
| `internal/repositories/exploration/exploration_test.go` | `bacae59f6bccfed9a353d54291d170c89562ff5e40514cba449002650afffbfb` |
| `internal/repositories/exploration/helpers_test.go` | `ec9daecb81de6491aea7860246cc4117255b5a0bbed99087d8c70c861fad8981` |
| `internal/repositories/farms/farms.go` | `aae9489e2acf0655fd6f39cd83cefa0c3bf077b22f516f5ea08eade4784ce9c4` |
| `internal/repositories/farms/farms_test.go` | `f49ceaa960d2e1804f4168099669dda45ef268f264b69a27ce762a0a0b95c2da` |
| `internal/repositories/farmstats/farmstats.go` | `347da44c9f1bdbe89d192cf511f2757a6a4569773ddf0a2191c3ffed599f7b44` |
| `internal/repositories/farmstats/farmstats_test.go` | `41231774dfee33d665c13670d392d8371ef41724650ff7193a550707552ce430` |
| `internal/repositories/featuresettings/featuresettings.go` | `1452b1466edaa655b85b35f45b93689bb87e0305fe3952c425bf8a02a8f22f36` |
| `internal/repositories/featuresettings/featuresettings_test.go` | `b0ca5ed9c665c4b5ace5f70552b91d0303860df61ffb4d884b8d3017c558e7b7` |
| `internal/repositories/featuresettings/helpers_test.go` | `e1d46d25725f5251132f9cf5a2322c7db302c9e4a03bab25ef5ac1f098f567f9` |
| `internal/repositories/feedback/feedback.go` | `e1a33fd84a229ceae6c94c173ec34007c65035b3c3244074fad2ed3ebab3252e` |
| `internal/repositories/feedback/feedback_test.go` | `747efc105df07ca608a235a9e94c266ace3b163e2b40728da1d9ddaf6e767049` |
| `internal/repositories/feedback/helpers_test.go` | `c933b0883ca1d868383c0178069d7edf113ccdc4493e4302f13a88a5a1e3e576` |
| `internal/repositories/fishing/fishing.go` | `5ba13ad6e2467fae2cdfcc13c0b8fbeee0d9073b6611678d633c0a84b58d33cc` |
| `internal/repositories/fishing/fishing_test.go` | `b227a9a464b47eab2a17c59ea7760490052f847d3a6ca57bd355f9ffcf06dca1` |
| `internal/repositories/fishing/helpers_test.go` | `5b57f1575ebac144edca42fe126c61025a96de2c12b418a63a51b8aa59f275c5` |
| `internal/repositories/genetics/genetics.go` | `de17b8d1184a90ad58cf25f664bb47d793fb6ec30fcd22564b8d6a9ddac9de2b` |
| `internal/repositories/genetics/genetics_test.go` | `9e90d4abccbf911468979d4f7d7ec8541d960cb1c696b3b416974b1f435ebcfb` |
| `internal/repositories/groups/groups.go` | `7e0850e68553685c94629d643a044749350aa3d869c4a105fc2fe25d921389d4` |
| `internal/repositories/groups/groups_test.go` | `241be3fe3232a34e9741ee21660125977a7757359086a6e018c6bf058eab781d` |
| `internal/repositories/inventory/inventory.go` | `63b1a4470de1f20b859a9dd0387a6895f14cd5e33d6f2cc141d25f4ab44dc38c` |
| `internal/repositories/inventory/inventory_test.go` | `c99f0959cbad4e4ba9da61e8c000d27e67bd12795a16e8ab0c8999023f56c72a` |
| `internal/repositories/items/items.go` | `564a7a937e3772a68463baf7a4622a2fbc64acce43f4c20eb59849b6003645b5` |
| `internal/repositories/items/items_test.go` | `7d1ef0a77871fa1708c1c8dcb8114bebfb7f7ff36b0ca860e4991b3658c57a47` |
| `internal/repositories/leaderboard/leaderboard.go` | `3642566995893772fec7d86ec27935465618c2e019b86dab5eae7d5b21a8e991` |
| `internal/repositories/leaderboard/leaderboard_test.go` | `e62b42ae3e88f281bc3cd4fc5417057f87ca0d44d96b48eff43cd824cb3250b6` |
| `internal/repositories/monitor/monitor.go` | `b72f1114115ced43aff8f530199b5dd29a5df04d3fb31068d63dc5b121c949f3` |
| `internal/repositories/monitor/monitor_test.go` | `0a1baaa2eebc6459cea72a7baaadfa51d2000d81b038a03ce4fdc8eefd3db4c0` |
| `internal/repositories/news/helpers_test.go` | `db70a30e5f2ea20619b4e414c76a42f81569bd8a006eb2812ff11a7db5541f6b` |
| `internal/repositories/news/news.go` | `918c6e558c998bfa7e12597e469095354e5bb4dd957873f0a21f7e5b8fb72c42` |
| `internal/repositories/news/news_test.go` | `1d94f2df16795e90e363305c80b52597e85265879ea7129eb422ce7659a252e2` |
| `internal/repositories/pets/helpers_test.go` | `7f355d682814405a7e0163b489b525f2ac870c641d9da50f98ccfcc149ed8a7b` |
| `internal/repositories/pets/pets.go` | `3269fb6f66f13d7b14f299b3db245b8f6a9f851ac60535f92ea0b94b4d6e41f6` |
| `internal/repositories/pets/pets_test.go` | `dfeb57cdb5ca49ceeaeede01cddaf16c8fbeee794e28c5bc4381846436b8a5df` |
| `internal/repositories/players/players.go` | `3d1af057d288516c0784f1b7c20abf031f4eb64a717b270fe9d9422042ec2a92` |
| `internal/repositories/players/players_test.go` | `3acaa8cc176bf1189217df29d78c25e0109dead2b0729d52d9c66fa482d94f62` |
| `internal/repositories/ranch/ranch.go` | `6697cee47106f85d4b29426ca8df1aee45789bfbf1bc28fbcb3012b0b019e4d7` |
| `internal/repositories/ranch/ranch_test.go` | `797788b5a094fecb56fa1778b7d155fb60dac442ccf9f69bc596ec5e1fe84171` |
| `internal/repositories/repotest/repotest.go` | `a601b0968995a101a7b76ddb9d9b218a2a2b302c5970aa2bb179fd68f6d205e8` |
| `internal/repositories/ruins/helpers_test.go` | `30c3557b5a85fd1ccad49cc42cea448a3cfd932c56f9b22c22eb4d71e94a851d` |
| `internal/repositories/ruins/ruins.go` | `1985a5e27bff8fb957dd5ef0e4336367c55096273d3b5f8b1511043e9156b5ec` |
| `internal/repositories/ruins/ruins_test.go` | `e9fa1d0e22b05e557feadf5fb9089d3a2d568f3ac81e16b5424d3fcabfbfb6de` |
| `internal/repositories/rumors/helpers_test.go` | `62b82f519c632c6742e984f60bfd20014395e035d0860e4ccaf5c072f18d25e5` |
| `internal/repositories/rumors/rumors.go` | `0c36135543fc82dad324e5aa03e06b0f6cceb1a66f99f5028f488e1aa6c27ff6` |
| `internal/repositories/rumors/rumors_test.go` | `cfde7b1848d056e72383940b55fe8f7d689eee30ba55eb15f7a104728188e58e` |
| `internal/repositories/seedlab/seedlab.go` | `fb9d188facb998146455172e492427e041c8f33cd85df57552793f7eae6221d3` |
| `internal/repositories/steals/steals.go` | `ae80f57a80461272fe06f3fdc97ffceac7be3cdd46b07d7ad2c0a343e1c62815` |
| `internal/repositories/steals/steals_test.go` | `a15b8cfbaeacf7607b55b32edcc3dd2581355c8bdc80631d1f6a9f61b24f6fde` |
| `internal/repositories/titles/helpers_test.go` | `177beadee36177f47abad097d60f225d6f964274b36630711a401d14ef97964a` |
| `internal/repositories/titles/titles.go` | `36acc0704bf9b1d16a5e0d50f5903e03d9808525126114ff08e7f2a0699389f0` |
| `internal/repositories/titles/titles_test.go` | `5ab3a8f591e7dc7aea3f5df77b81ef51b6741a3821f9938fb4b67ee1122d7a08` |
| `internal/repositories/town/town.go` | `3c6993b71dfe70a9581cd15ba6af0dcbd6cc797f9e6b1dbd384afa34f51c489a` |
| `internal/repositories/transactions/transactions.go` | `df76708abd94cc6a215a9593e54ede986ea48ed3da506015eb536ba5aec1abec` |
| `internal/repositories/transactions/transactions_test.go` | `f95ae56b518fcfbb28012ce301c4cd1519e9505ccc932bb84cc6583bfaf135fc` |
| `internal/services/academy.go` | `5f03abfc09a3b508ab78ac547e04616dc5f7118ef55263238edb4fafc3960157` |
| `internal/services/academy_test.go` | `3862db0b43dcdbd792786d8c0004224ea9d3cc367223fe3787eecc7ce55e95fb` |
| `internal/services/activity.go` | `f221dad36640bcaaaea3d561d5e50897e76c221f5d60d0a354940c45fe5377b5` |
| `internal/services/admin.go` | `e1828c2f3466cb4bef76bbd59d7a28dab659d912b3f8c20a203768d6d28d58f8` |
| `internal/services/admin_features.go` | `c9713e90a31101387f43a0479ac4e3fab58e2afe5166e5bedaabd15f7be8361f` |
| `internal/services/admin_features_test.go` | `2af1827054d3eb8a0cd7d393a1b750b8cbe9f1e71ef699f961c7b28820540cc7` |
| `internal/services/admin_test.go` | `44a6d965f5666bb3dba7be3961aa4b52b351c1df724710a3cafb914002456698` |
| `internal/services/aid.go` | `1a63572ac621a9ce1df5b39ba2806f2e917ae46b3f2d26a5f125a94207d2eaf0` |
| `internal/services/aid_test.go` | `6072c73fb8e290cd4c72aba1f1b228ea093b95291891e22f9d2c8cfb6f1debe1` |
| `internal/services/auction.go` | `a9dcb192ccf8e18d64c164ce6496920bbf7aec70c4a177d699d3db8f8f2a6420` |
| `internal/services/auction_test.go` | `f35687c8cb9eb88412239d6d8be7b62fbe70a813743775cfd5f3a9a88419d75c` |
| `internal/services/autofish.go` | `c15caa7172766aa33e28609076cbd5481066a71cd94295a9ebb275062e3beb2e` |
| `internal/services/autofish_modules.go` | `dee04c5b89cd65def75b4459818c13109e9f87129ff312a02b5d378458e3202d` |
| `internal/services/autofish_modules_test.go` | `704453d7ca5e429bb16dd02259a34c3ada999d18cf33552bdf2243818ed77041` |
| `internal/services/autofish_test.go` | `8e6edb0992c97f7d453beda5ccab71dff33609f810ad60f6e7b99c153f6ddff5` |
| `internal/services/autoharvester.go` | `e65af4cb4d7b548b530f880577502a9f86af8a723056d182b94803e5fecccb8b` |
| `internal/services/automachines.go` | `83f5744218b07dee40e7b65dc691c437b009c1c56794ce4f03cdc0a4051664fb` |
| `internal/services/autoplanter.go` | `f058419df0b99ad305f0fd1b5537b443cd564bab3fdaa159ca1f519a531158b3` |
| `internal/services/autoseller.go` | `a880d64392a5c70d425b63d70a714f1f502b781d02552770b5001e2e1397e82b` |
| `internal/services/autoseller_test.go` | `4ae3a07d379dd0562995eb2e8c9202b2579acee233dd33ef616fe4600f0279bf` |
| `internal/services/away_test.go` | `35ab2172ea393d71579dc438506697abcb850324c264316c157cb00ce6e0ee40` |
| `internal/services/backpack.go` | `9a3c5e70630e150153aa5aa814e121f3f5e1403219154bb9cf577f1ebbdaa907` |
| `internal/services/batch_test.go` | `9e04362497997f348edce7bade3a8d600e5f4a8521e2f34322bf6ff343b1bd49` |
| `internal/services/beehive.go` | `022828c45c73702971f573faf0f636b50c3a37f26dc7a21e7c0da40e6d9efbb5` |
| `internal/services/beehive_test.go` | `41e3bf53fb04fb5b02d565a54479bc69dac3f655b679e88abe882b64278092ec` |
| `internal/services/blackmarket.go` | `64cdcc80ead62279acc2a237113c0bb0933868a660e8d0e0093b523d54285dd8` |
| `internal/services/blackmarket_test.go` | `67a1862bee1abf0ad8c6a6ea65c2bc52f825caa10c8ffd101b770437121340f5` |
| `internal/services/boat.go` | `46b64a3645a7648fc2ac7605f7c740a501d4acb8f1fcc95b423b6900989b64ea` |
| `internal/services/boat_events.go` | `bb80732d1706cc97ffa39e9b10ec97e4546b146e96c25d6060d105d60926feef` |
| `internal/services/boat_events_test.go` | `f22d3fcabafee582a46bbc31381afd05556ec8e49cc0de6c8e74d11eb39752d2` |
| `internal/services/boat_items.go` | `9cb9a19b1c71c00155ad6d1c240bd05866d95da777a4520095f4705804ff1580` |
| `internal/services/boat_items_test.go` | `c45f4a808b1f35379ffd1643c23ba8dc764d421bbaa25b321edc63f6768a610a` |
| `internal/services/boat_refund.go` | `6229096422f46df505d4da036761163eb9992039bc5690acad60a817625d5ef0` |
| `internal/services/boat_refund_test.go` | `554aba7809705954c0ad953456b0bc2080062d67c36dd509a111a9bb64733df3` |
| `internal/services/boat_test.go` | `3dce5af3729bdd172d69dcb1a69f7c3788505cd9b7202e17db081f11c6734ed5` |
| `internal/services/boosts.go` | `357e5f255888310ce5200af3d39973fcad8c6e424236b594fbf2d237b3af8d6d` |
| `internal/services/boosts_test.go` | `f5d460804b3841634e769526414f2c6daba3fc3528cd4a0c9ac0cb6205579be2` |
| `internal/services/buffs.go` | `ed04b16ad6ff0f352632308b3444d0ced92edd8b508209911eacda05f1d09979` |
| `internal/services/buffs_test.go` | `12e776aba6c1f91ea6550569dd3d0b09060232435ff840ab60a73748b3620a77` |
| `internal/services/building_upgrade_test.go` | `5cc2fbc1f5b3988c634d059b2b0cdcc7c26a6c3d7d9d1af18a2bd1c74b849d4d` |
| `internal/services/bulk_test.go` | `5245508d3035337a6d3833b589793430aeeaacd70931fc232186695912162265` |
| `internal/services/caravan.go` | `ce64174071bb68cc3fed6ff057c7eb3f579def9d879a05d46f227937a6224a15` |
| `internal/services/catalog_seasons_test.go` | `d151f49fae3d9c021d45a202b63f0cc4485add03935d82c1c7590deffb243e59` |
| `internal/services/comeback.go` | `8256fbcf05b8a330830c8b62aa2be201f619cbf18a3eb971c57cfe252b9ae6e3` |
| `internal/services/comeback_test.go` | `e3d663c71b696132c8b1369eead1743061f83d2de4b7deed38fdd02bcb929d27` |
| `internal/services/community.go` | `4c3dc0d3b4d8b5759adc80aa398859a33c7f8286e7095287111de57717e1de64` |
| `internal/services/community_test.go` | `cd27c98e2803163fbbdd953e099f30a12b95f9b0ec2f15fac066658fcc53d28d` |
| `internal/services/conflicts_test.go` | `a50bba154ed7546ca2153b5a4d6d3cd10375e238954e447acfca5b8ad9a7e5b2` |
| `internal/services/craftprice.go` | `7ff1bd7ca7b6f44adb75bb7a2ab831cfba2adeb556346e585355167b5bb895d4` |
| `internal/services/craftprice_test.go` | `9da8799ec1702f914c9fd9fd223bf8e8e494f3656b00ca90b587c365985a5a35` |
| `internal/services/craftquality.go` | `ae0a3473af485a1e3f08ad206a4ddbcfd71cf4e473db45fe0f06bb76fcd3eaf1` |
| `internal/services/craftquality_test.go` | `8a8b3ece86a9cdd3af1f773a0ca5c2cbeb9b8e0a613807e0e13b1cf617d4a2ff` |
| `internal/services/crops.go` | `dd9ff1218eb5048a7ab1e0c308650ff579fcf67e95328d9315737abe6432bc0a` |
| `internal/services/crops_grow_test.go` | `ef34a6cae2f8a31df2b005d6e5e194e52868dfd01dbadc9aeeacd413820837fc` |
| `internal/services/dailyprice.go` | `8c4ba837f287ad936fee7df71fff8659b887f992aef50e8bec1624667a92b60a` |
| `internal/services/dairy_test.go` | `3c6d950f72daa794a01b11a83843fd0f8cf950d3bfb2cad786d0babeb9eeb524` |
| `internal/services/database_test.go` | `2cdf3b1f04c1b5cce49a2e58bd993b431768578025d5858114803c06f1b5daa0` |
| `internal/services/decor.go` | `2e8fd9089789d3778901851e984b077d156451b0b81abfef2f3236964430395c` |
| `internal/services/defense_test.go` | `ed3aa2918e9e411bb2c3996cdf28792c7ace2976eeb3f9b582e031a8f19cb38e` |
| `internal/services/discard.go` | `57c7bbe410fdcbaf5bdbbfd66b4dbd27e658ba8517a3cbd2d240a220cc2ad1fd` |
| `internal/services/discard_test.go` | `ff43c839416f316c9be8b2f0adaa0c5948da52394a75e9f87203e75d4f28dab6` |
| `internal/services/dto.go` | `5c074810350c0f846478d7a0df0cff6456d7725979801ce57e29bf008bb1e0de` |
| `internal/services/encounters.go` | `e82c5e6d24996bf964258b1c8207054d1b015057b1d8423c1b6a30368e4796be` |
| `internal/services/encounters_test.go` | `08b1cfd36968938e517b32300e50d847998d15637cecdc7d3b51b52e8c6d929f` |
| `internal/services/expansion_test.go` | `3c3470294b254770a2d4d4c4bac1dfda3797c10e91516d7eddf931a9fa1bb075` |
| `internal/services/expansions_test.go` | `bf8b72e242f0e180c45dc980e28ad18310369eec0ba6fa84379c4bfbf045ea46` |
| `internal/services/exploration.go` | `dcb2cef26919b4daf671e5c34e26c6ac695981b0b07626629bea91d6485423f2` |
| `internal/services/exploration_test.go` | `fb40c932c152eafe97c339a1ff25a16a701962afe1710ab225e15214b16c3272` |
| `internal/services/fair_refund.go` | `3f844cba181ff0f1b81714281969dc662dd5a0c1aa369dac6fa455d610e8aa83` |
| `internal/services/fair_refund_test.go` | `e2cd02f52405c4635b4210ab9c726cafbfc8ae6fcf766610a3918f782d8e80db` |
| `internal/services/farmstats_test.go` | `a15446358f01b77a334540f6511072af77a2c0681298e0479957c3118c89d819` |
| `internal/services/feedback_test.go` | `a9554d2d3afd0e0d815cafa637231c329695a9b5f3ead025cc20f23ddc5febb1` |
| `internal/services/fertilizer_test.go` | `e3e1684720caf7460607048f9f99bd2ddb61b5ea1da35077e881bd9dd3414cf1` |
| `internal/services/fishcup.go` | `1c6f185da5a7aa0fc9af07a5a2d5261d0bafe515ed7e994ada5b68d218907dcd` |
| `internal/services/fishcup_test.go` | `ac6433dcce57358ac5cebc4e61181ed8c456210396bc573c0d0f93d9bbd7ed0c` |
| `internal/services/fishing.go` | `937cc5f11520423cdf7ef0a2449da207116c99cdf27eef17a019e2674e602e4f` |
| `internal/services/fishing_economy.go` | `4a0885a34b2fd2a8aa403d8c49e47c63f6c7deb4efc2dfd7cda3ea75a401cc4f` |
| `internal/services/fishing_economy_test.go` | `b300229d93a089e51d4901776ba4495ea8b860070f7c55dd42241016eb16de45` |
| `internal/services/fishing_habits.go` | `cff032c8df4a6fd8aa3c874301c91909a41cedcbcf6d61cd74e8d008a83a06b7` |
| `internal/services/fishing_habits_test.go` | `e70b665097868040885423d0f8f1a2f63eeab91f8bd2219899ea3dbc00d1ed7e` |
| `internal/services/fishing_methods_test.go` | `c7cdf46687155ea82fec5f7e872b14a24b60df41b551fe2c3f237d478cb2aec0` |
| `internal/services/fishing_prefs.go` | `a8ef5be7ae6a26c27f57e5aa96d4c9be3cde11021bc68af784bc0addcf6721ce` |
| `internal/services/fishing_quests.go` | `1c55252561e4c074289c38b9d999ad3894e38612b327e47751086a16a2d87cd9` |
| `internal/services/fishing_quests_test.go` | `1ece43eda945310d78517f8debaf0adcbc395f33d418cd2de6de639f4a3ffb5d` |
| `internal/services/fishing_test.go` | `88453b79f2e79f1dbf02a5997ec70cf54c12d801c3fa82475a340f0f04f2e694` |
| `internal/services/format.go` | `f8bc3b2c074b288fbe3c3c9ed8091a5a49c846f67a35c4af5370964223b7368e` |
| `internal/services/freshness_test.go` | `bc57c713a555b8415a97d3443b3bfbdf88740a1d1df784e6a8b70c028201effe` |
| `internal/services/game_service_test.go` | `4f9c1ec172c1342a01b4533728b6031de2c4056d5f119f8802be9fcb707bf94f` |
| `internal/services/genetics_test.go` | `2e50fe222ddbcce44620c4f727c6d21190ce1016b1b64c8cbd3d434849c884bc` |
| `internal/services/go_features_test.go` | `311e74dae2fdfc1815db95f80a95afff89edd4c0a180b4895c8b736fa6cbc862` |
| `internal/services/goldsink.go` | `aaa1f1dd9b94a7ba9164916e90906a852ce54c7bdda5e106259bec598449f790` |
| `internal/services/goldsink_test.go` | `956639af4fb574d441e98b7af998ced6c346d8c232ebcca237e804dd736a0244` |
| `internal/services/group_test.go` | `d3ef99ebc8ac4ec2929755c137f76a8f2d2840e9765861badb2e06107acb3f3a` |
| `internal/services/grouporder.go` | `7d71a9241a515a8b51a62559a6efd8253c0be3d4c02af0d969bec683d588638d` |
| `internal/services/grouporder_test.go` | `ea5d00060533a1bd5b4630074f06030e88c9b4f3f0e2e0deb5cd6632159c83ed` |
| `internal/services/growth_clawback.go` | `f96fddd22295e7f0fc22908a5d4edd55c7a9ee31a79eea7bcdd439cb0fa4bfea` |
| `internal/services/growth_clawback_test.go` | `817a15338214a30fede1fadc0a98e14de25489a0fdc8a767d9886e4f286b73fe` |
| `internal/services/helpers_test.go` | `51bdcba9ae26e2bffc8ac309dadcdc8f4ae05880bb4ad7a8565227c87888165c` |
| `internal/services/hourglass.go` | `5f09a82a48afce6b1281f88bc74350966fcf546b194dbd772de6b015a33c9e22` |
| `internal/services/income_sim_test.go` | `1a11c78634731ed37c0e8d4ea39134751a84ee2a852bec33a81f1b7ddc4927da` |
| `internal/services/itemname_test.go` | `478e0a33d461fb6ee0abda10ff4d40c843f4a57e5969f853baa507d864b130b5` |
| `internal/services/items.go` | `bca71ad5a27ee7bc6012232780eef707f0d83a98157fe81d58516b0ef276507e` |
| `internal/services/items_test.go` | `72ce3b965e86959c1d67af72a96c3c2a27d18527e6601cfe6dfbc49ba52d756f` |
| `internal/services/jam_test.go` | `720a5ddb0ae73309585edb285c8249d00dfc3671dd67d17a3df95c8538fa261e` |
| `internal/services/lang.go` | `10111be3a61cc1936aeb94241f6d6127221bf97870aeaaab57a5764895d174fb` |
| `internal/services/legend.go` | `d50bd306d47723e7324c8e87c858791b86177b396d34f1ba8069a088bd516995` |
| `internal/services/legend_sim_test.go` | `a2c08a0fc8592e4f70e8bab0f6f8f97d48f6efceaebc09752abea0f177621f4a` |
| `internal/services/legend_test.go` | `ac6a3673d44badd3d58f872a7057fdcd56a991de36e30579b793c0b2cfa9d202` |
| `internal/services/luxury_test.go` | `5cf0768fb41d0249f705644daa0ed890bacb4c551a2ccf9f39d1d4dfef7ffcc1` |
| `internal/services/market.go` | `27b3d7cd0beda1b81d6eb77b42c2fc7f5735a26f5aaf2cab151b82ecf54e63c8` |
| `internal/services/market_admin.go` | `4dd00cb4e3f31ecea8082a7b4210c42272e54a98197a93ae317ba45a73fd8665` |
| `internal/services/market_orders.go` | `de45e4d337c81e780eb71417b5158a47586067c776b1c2e91fccb3f9820d433b` |
| `internal/services/market_orders_test.go` | `aedbd2307c612a7f135f81da93ee8a4c0bbcefb4a22ff190afac9680be63f5ce` |
| `internal/services/market_test.go` | `2f8576dd23a18ae5f02c7b69f299d30c536fd692631d8fe4d299b3c25f0c004d` |
| `internal/services/monitor.go` | `02fa0834853e4abd036fb6b456bc10fe5acfeb892406f9ea040c0f5da6f170f0` |
| `internal/services/monitor_more.go` | `94eece5417505b07730658d7a0c6d3ad827a90733e58592b6ebabf28b8bf4605` |
| `internal/services/monitor_more2.go` | `53880528ceae86fd911e97fb19843d5b0857f93dbf5b9341c161ce14cec9b5fa` |
| `internal/services/monitor_race.go` | `4f036f1583bd65da2721f2eff01a817eb0ff0e36869676931d9913ee09300634` |
| `internal/services/monitor_reminder.go` | `e8a5896319bd0bbd2eb6867dc5cf985219233df34fd1ce8138448b6a1ed4e799` |
| `internal/services/monitor_test.go` | `9490a74814411c190cbd075b5bfc181f4c3d63aaf1b862320b653fd5453eb5d9` |
| `internal/services/mushroom.go` | `0bbf60f9f891adc32be7bf28706023ce8a1c75380ae31126dcd5445cd29196a0` |
| `internal/services/mushroom_test.go` | `680ebbeac62cfe371c380b3f962155692b32858c918f3f05082abbcd438e8d23` |
| `internal/services/news.go` | `03e1df055438729df20bdb4dd5fe41e1e9d59752324c57050d850ebd13c97288` |
| `internal/services/news_test.go` | `5914ac31c9b81dfcc389854c20493863c7020e45b428b76b33116fc924c41b25` |
| `internal/services/npcorder.go` | `a4c85454f9cfd7d07255d0fde6aa66270bb7a641fc02fa8ac624980793212b2d` |
| `internal/services/oneclick_test.go` | `2e236ce65828c5c8469acca89f361b9847ab0429df9f968c2ca587aab3344ece` |
| `internal/services/ordered.go` | `24ab9b4f5a9d0146fd4e36e5bbc55f6d8b96d0af61817c5a4c8b96ecc6558df3` |
| `internal/services/orderhints.go` | `16e5cae6e31c2f0d77e6359f7f170de58553379ec6125039c8a26a6d5662a619` |
| `internal/services/orderhints_test.go` | `e63a2958d433a4ee3148f65be1f755d8871cc5a831eb9b63370b1bf5a17faf10` |
| `internal/services/party.go` | `d7aebbf9b0a8dc65eb715e1ebf40ee57ba34c68d5b5b5157a6db0d6334d2af05` |
| `internal/services/party_seat.go` | `ae85daee7fa34f0f12d64c29e5f20c04910c092f67f91c51af8a10e8e192f5eb` |
| `internal/services/party_seat_test.go` | `e41204a8ca81278fadf0dbac29d7659395f172b18e431c8f34f63a4a85a21b8b` |
| `internal/services/party_test.go` | `2042fca30e4f3551c48b6d26496e8bcb16a59eb3f229773d753e3d0bc92ffc7e` |
| `internal/services/perf_test.go` | `9c6939c77bc3728f3d14f7b1527ebb7b50376f3c670d2d1aea97e5cf66c76852` |
| `internal/services/pets_test.go` | `b8fa8572788a4d58814d78993e75b584a87fcbbe28542029eeedae3d4042ff60` |
| `internal/services/players.go` | `8f9a61c8213a6309b2951e0277176a3bbc9faf9bff19272fdabf58b64d53b8fb` |
| `internal/services/pollen.go` | `e5d653ea3a8a7d1c24c3e7b9af8541736f3b875690135124acf8547a12b12099` |
| `internal/services/pond.go` | `8c41d0f826163775c0fd5983bbbcf340af0165345cb579de5c0be96a7591006f` |
| `internal/services/pond_test.go` | `88f2c15f440f6c357e9969e244a49c8554d6e2535a963600657d5880d6146073` |
| `internal/services/prizes.go` | `5206e73b56384f6af30fb6f8dacfb1c1fde7cff816ae00173a5a5a983d41106d` |
| `internal/services/prizes_test.go` | `5b57b45ae5fd2e667a7229f30f3d2bea1d85b2a99487dd213a932d85031ac0f2` |
| `internal/services/progress.go` | `8f9c8977e43b8a94e280868a28ccfec2eee2775608e0c9dfcd1e4f3b4c69f07e` |
| `internal/services/progress_admin.go` | `b55c6ba300aec3d9296db0e37ed7165f616f563d4307d86c87e5ab9a93c7f06a` |
| `internal/services/progress_admin_test.go` | `5eeaa2fc7dab0299eb044b3107c34a06cebc8c9d1adc360ae048f36672d9a0b2` |
| `internal/services/progress_test.go` | `96a240439875ceb4ec5d7c52c47a38d726c9e8704cb6297e3a6e539ac58e3892` |
| `internal/services/questboard.go` | `230002613b290ab427193e97d3a6c75aca629c0c06dbe8c5e049b35098ff0266` |
| `internal/services/questboard_test.go` | `f1e640205e6d659345aa6d81daf19ec1195f4f202257d8f1a5511184beaa0624` |
| `internal/services/race.go` | `add24fb1e43e17afe15a5dbcb636fbaaeb2ac3f978729b93a99e0de8484fb95c` |
| `internal/services/race_admin.go` | `fe8c75da7f94ab4372fc15bc1c6a4c488e4130d76d7503cecb47b8e2ebe9105f` |
| `internal/services/race_admin_test.go` | `d43e6ab5dff692609ca91571b51cc7acdcae48c053d895609b1ad763e6e1adaf` |
| `internal/services/race_broadcast.go` | `01c22fd6082d2cac580fc1d7a2207e7796560e7166df491d91f719bd75e3d489` |
| `internal/services/race_settle.go` | `31ab145985a19a78a62027713daba3edb7f82537783beff9fcd36841972b1c65` |
| `internal/services/race_test.go` | `5e86f486041b861a6897376a01b70774e3fd1198461a59b74c20604cf2c9344e` |
| `internal/services/ranch.go` | `3669a2262fde8ea4c4b39d43cc64aa256ff5fd3481a858d067f492dfe657bf20` |
| `internal/services/ranch_test.go` | `c31030212499c746daf5e600dee37a0be945d51b0c58c9fd30e45ac32ec8c340` |
| `internal/services/ranking.go` | `683f0f163b248105c3611136732f2076acd1b4ae180832e55adea38f86fa0b51` |
| `internal/services/ranking_test.go` | `0701621de69f1f78ef54108dc123efa9c5f917f9875463da86f74801f01b8c94` |
| `internal/services/rareshovel.go` | `02d38fb572512262c977f5fc8eb955a5d54aefbb4f7bca0a871a1390ecebeda1` |
| `internal/services/rareshovel_test.go` | `96b416bbe160555ccaab10c0393b302ea23a6d07a3a050fce4793892deaf6954` |
| `internal/services/reminder.go` | `b13400d861aa3276f330666b1fa0bf39a1c308ad43a14717d841781342802ca0` |
| `internal/services/reminder_test.go` | `b25b0788b628e55225b59c13c13b16c57caeed7f434fe88d095e236facc70693` |
| `internal/services/retry.go` | `ba146e2ae2ceca83016f2af28ee78a44af39f946325459e372dc994c267c5385` |
| `internal/services/ruins_test.go` | `62966f8faf7817e017e71f3d6e270f0a45c86ba6f701d924c69ed549b1a46786` |
| `internal/services/school_test.go` | `41a46421f29f4d05a67c48afd3295d1268b76fb6dd9f6034525ed8495f21029d` |
| `internal/services/sea.go` | `9087f0aee1a17d507dc6499b2d299db2cad5ce067566529a3ab9df05c3c57fdf` |
| `internal/services/sea_test.go` | `bc5f7894682b74888a73e4079d15d1aa0df422252a43e1c2d3e0e9cd8298c33b` |
| `internal/services/seedlab.go` | `19bc13f7962e6cf47204259c22edab2ed4d8aa69d04f5d8983e0fff80601658e` |
| `internal/services/seedlab_hybrid_test.go` | `c82ca09d3242ca5975ff7bb335c6b32dd31480f56db3a89e997a43591901eb64` |
| `internal/services/seedlab_test.go` | `9610dc294581f7f5abd3583fbd373bbbaa956e8e37f049bc92c18db0ef0f621d` |
| `internal/services/service.go` | `f400a02b974e61ba1545cfa365c40da9a821600e6700b658454d29f57c164d5f` |
| `internal/services/site.go` | `1fb96855c42f9e1b75a431edd809593befc02f4f2fb56c900d37f53d60f1be20` |
| `internal/services/site_engage.go` | `5a154fcd9a1fb9037e58a8f9d83556d810a72dbc031ccf99f575f6a5615bb03e` |
| `internal/services/site_habits.go` | `6787c3dee3c9eec1c7eb3eaf7e48443399feb157982331d2775a643f244dfb26` |
| `internal/services/slip_test.go` | `1cc89e6e113660a3e09ec458118f2b167cbba7ba57b0d3ee138214e81e61e1d9` |
| `internal/services/social.go` | `c58ce48d360eb9d00f3d7387394bfedd91fa931f91b92aa636c9d8faa2270dd2` |
| `internal/services/social_test.go` | `725731eb179da5a1a17caafcf30b376447c1453f13be7e001dc3719be19f5104` |
| `internal/services/stacked_bonus_test.go` | `c5e5f033914c3baab233cd5ccacf048bc53b1d02b4c5541bbf0a67d4c763bcc0` |
| `internal/services/stewpot.go` | `0de2abfb2760067e58b1f8ce2718556d017792e2f26a3eee40588beb5efbc551` |
| `internal/services/stewpot_test.go` | `868f5447259a665c11e6a68c016f01a7937be7b446830290d59d47665836be20` |
| `internal/services/stress_test.go` | `a4aa847f169673c1d8af3656a9508f25c226415f50f465f141f546e025ec2e8f` |
| `internal/services/svctest/svctest.go` | `a76763870530a0a40072996b63461fed42bf1f53185f62a941bd9a669a18b5ea` |
| `internal/services/todo.go` | `f1cb2658199d672ca26511455ac1827404ee74e6233941c6d19b6d3915b19fd0` |
| `internal/services/town.go` | `096f5aa58b8f18f5ae8010070e130a0ddd2d93480d4b32d280de256af3bcf2fb` |
| `internal/services/town_admin.go` | `69a6e71a7591bdedf477df92b682d71ac6bff60c7dc863946fa4ff4959047985` |
| `internal/services/town_admin_test.go` | `8dcad52c0438348e34af592385391cb351f25f89c1ebca99c429905e435d85ff` |
| `internal/services/town_reprice.go` | `61b21e31135f6ccdbffe9d3e11ccfff0f8ce94e95d46f6d1ea47b76c58b7d369` |
| `internal/services/town_reprice_test.go` | `1146145e6f819afb44ed20a6ffff6830dcde9a73c9d67d930f33936788cf5895` |
| `internal/services/town_shop.go` | `1b0cb2795ea6f51096915ef38ac59cd2d8fabb804e7ca4a3facb035fe2f54bf9` |
| `internal/services/town_shop_test.go` | `81305d69c4517f0d47a7737fc472ced88ba81c60bed65b4b599f113654ab4932` |
| `internal/services/town_test.go` | `077bbd6173954fbeb61249ba4850491d41cb01c7ac8038500a8d8299bfbc8eaa` |
| `internal/services/treasure.go` | `8a097f10371209f777bfeb7ae0d1fe1e4d66d52f77ff61a163a36d188cf2005c` |
| `internal/services/treasure_test.go` | `cdcca57827a0a620e5d0d84be4f545856fa564f68bcc7a141edd33a7f1079325` |
| `internal/services/trip_test.go` | `d18075dd74708df6c23fa2f30057c874e58560f80633cd49971c9299a1acb3e1` |
| `internal/services/visit.go` | `0717507fd966a2731aa9218b67c198313b2f585fce046bc5ec7acf3018ae77f8` |
| `internal/services/visit_test.go` | `c62ff719419f1bae7e0eef79ffe9e206827986e6c96a6f8794ea9bc826475f70` |
| `internal/services/weather_test.go` | `ca98ebbc02be0aab4b3f63ab790f467fe397b9a3465eb7d016d95f30b6ede8db` |
| `internal/services/worldboss.go` | `ec207fd2fdeccd9e8247c5910a9d77045d50cb58d629716440d5654e8b49a7e2` |
| `internal/services/worldboss_test.go` | `801f6719578db9f98a7833687501b921edcd1f0cfb097b16fe35a7b049b0f900` |
| `internal/site/lang.go` | `638b8a19b15f23ad1f54edc209f4e06e43f0fed86417fbfc57b0daab16b7ea6d` |
| `internal/site/lang_test.go` | `cadfcf39f169b75a30c98835d5ef303bdad7851fb0c5f09b776175d1bcf65743` |
| `internal/site/site.go` | `67d1cb412529c9aec7d66802258b5d124c24cd5b034327a8a67163d821139be0` |
| `internal/site/site_test.go` | `e3a10b94f3f5c4d9f49bbabb5eb8070f2ec0f0f34deade6a7c42cdbaac51624d` |
| `internal/site/static/favicon.svg` | `bba4123b033483f9ca309a1031c36a6459679843def75245bca83d74575bc292` |
| `internal/site/static/index.html` | `43728f16afb2f3db957293f8b0807ff3167e035c9c60d3e16ed06a253ca45f9c` |
| `internal/site/static/site.css` | `9af5d6f54a0e2c433621f21e0b83bb61ba01db5db27ebf49e7e2aa862176f5d0` |
| `internal/site/static/site.js` | `df2c1982dcf42a9e4b71c3aafa9c8abed995196ef2daa319c1f4a22e9098334b` |
| `internal/site/stress_test.go` | `25fccaf291acf0f92aa6fbeffecca0353e06f4cec62a57d27df104bd922050c6` |
| `internal/staticgz/staticgz.go` | `7f94294bb48b5efe3e56538b0e1b9750dbc483dff52127c8403bbb59080d6be2` |
| `internal/staticgz/staticgz_test.go` | `fd21cec5bfef5cb064f431d5e2bd1e823b67c62734470fa8a2c3b038fa59bbb0` |
| `internal/web/admin.go` | `8179879a5db82198ab600bac39e9d5aacc3be855ae61b4bb1cfaa176ea924080` |
| `internal/web/admin_boss.go` | `84dc912f242d4ba080270d140e20c2f8ec95069e532084259208952d3ecc6444` |
| `internal/web/admin_boss_test.go` | `749a86128ae3d09ad2b41ab37cd127a35e56cd5b4ec6bed8edd98649f35e9919` |
| `internal/web/admin_catalog.go` | `7beea62d1c4fcd07789115fae163d7f1c59fdb6ef8d455e1c0196ae06a1d95a9` |
| `internal/web/admin_features_test.go` | `50c8b774513adb85c0666183f62b9139fb45727a1f52216cbf9b3e14e5174a82` |
| `internal/web/admin_market.go` | `051e8c0d24f11c08dfa06a53fc562af92b5f13f4a30b5383cf94477cd6f2263f` |
| `internal/web/admin_market_test.go` | `7cff5b42ae1c16d6102aa2ba29bed682c2db9cafa696a665c0feda09039720e8` |
| `internal/web/admin_players.go` | `fa4a1e023c1848e1ea8812d53e6452122d5b2c275bfde8f1d186ca9066a49dd5` |
| `internal/web/admin_race.go` | `ae613c93837abadb2ed189dce55f7d6ecf7f9a55f6702623ea3f9e477e6f5f4d` |
| `internal/web/admin_race_test.go` | `55725dcdf8e000ed67f1f1e1c3767a8e456bdbb80c13baf47e15b06867b8e556` |
| `internal/web/admin_test.go` | `bc3d2646db46f46136c6c9fb8fcc0a3290330f7911bb2806515600b5ca631bbe` |
| `internal/web/admin_town.go` | `b993f0d2aadaae31b49597a736c7af803ec232333e753073a0cd3844cba8e6f3` |
| `internal/web/admin_town_test.go` | `2ce20c1fe879aecc1f30ec510fb771b04149e1d24224c972906d285b59c7dca2` |
| `internal/web/auth.go` | `ba5da1c32cb1f97eb075f1f140646a0cc7e43b27e9902e3e046bb6406a0b387f` |
| `internal/web/auth_test.go` | `415a195330d07f74b0b4c9d686b7029e577c22afcec83d35e106ecf89faa6573` |
| `internal/web/body.go` | `6aa064d410d57d90f2549cd5d3828c375c8e3a58a08ffaa3334e14461afc64a3` |
| `internal/web/monitor.go` | `e72598373f105a1f25bb1be94019cc229d51d6ea5ae3b928e78063138d2b4fba` |
| `internal/web/monitor2_test.go` | `1794551d1d8e40ac2fd53281a4a2488de6d8af225502d8c4e984cf6ffa764277` |
| `internal/web/monitor3_test.go` | `570e0e3dee7aefcd86a3508fc57458fe754659736a6700aea74c308e4e576a63` |
| `internal/web/monitor_tabs_test.go` | `a436f80e07d973c96376d143f7af1a9b35f7acb7728fd8cf8f675510bca23598` |
| `internal/web/monitor_test.go` | `a8d5370a6862de881bb52ed9dcc9b4101f722e2f2c9bd2446d50532e60db782d` |
| `internal/web/params.go` | `34b8405d750761c6280cc542b0919b265122369fc254f2bc91e89a9e26f1b745` |
| `internal/web/respond.go` | `869011e0448845d1d9106ff5d2ecaaf8c815d043a9b5e84b51c24f33d364d67b` |
| `internal/web/schema.go` | `f0b0107ada37ebd88f1b71f73c1d9f3c2c48afcc69eae25203c24bffaf41b6a3` |
| `internal/web/static/monitor/app.css` | `d706ca59e7b93305d4d4f97d12c6c13845c9340c138f99a4ac3a5b3b79540e0c` |
| `internal/web/static/monitor/app.js` | `28482423a9b9da6d28d603bdb2cca081be64a6015927feceb61bb46fb87ce89a` |
| `internal/web/static/monitor/index.html` | `1118a9fcfd8a369fc2fe2f5c17042334d8e67495976c28267b21f6933a725b96` |
| `internal/web/static/monitor/vendor/echarts.min.js` | `bf4a223524e40b77c304bec67e1222cf551f14880cf42c69dc046558e11c07b1` |
| `internal/web/web.go` | `40f6ba11d8c1faae86096ccc53162a9c0a243a34879daa0ca21f84408f76888a` |
| `internal/web/ws.go` | `dda2e1fd64b2f7f6adb5d31c531feebfb0e0956b3ea5a2ed7e93863c39bd8b9c` |
| `migrations/Dockerfile` | `97ddfbcd0aa4c0a8474d88ccb863585fd701ef9729e84ff7c3d8d42513e906db` |
| `migrations/alembic.ini` | `bcdf9ec9317bad2f9cff0df1791ca197bd9367ed336e7750b3b654e2d8852c5f` |
| `migrations/env.py` | `1084f337062a8efcf2cae62f0e57efec0e286c2349109ea0d7821223d2cae0d1` |
| `migrations/requirements.txt` | `e5e01791cddb6935176a61e993f0c0600e9ff1469a8e90fd40493a6e476ea436` |
| `migrations/script.py.mako` | `969a2de2c4edbc9af1bb6f64c3ca4d59beed4ab00fb1fde44b52e9e154ebc147` |
| `migrations/versions/0001_initial_schema.py` | `9b13cedc20c301c6915c4fa7cfd02ac6b85f8f6f04cdf544fc74f231d759f659` |
| `migrations/versions/0002_groups_steal_items.py` | `cf85ce689e1bbc0f306f719df956d0457e87ed43466204329fb20afc149e5b03` |
| `migrations/versions/0003_farm_home_group.py` | `91959d96828190506e767aefcbe3b14bd44ea3ae34bbba6c9aebb5e413a256d0` |
| `migrations/versions/0004_defense.py` | `bf179a23f1027862b5477d89144f509469c9584bfa7657bec96d2e78cfe8b417` |
| `migrations/versions/0005_ranch_and_crafting.py` | `dff7291286627c12b42f12ac95a6c0890c6ecaf2a4aac32a04e8d5697d24355e` |
| `migrations/versions/0006_group_quests_and_competitions.py` | `4fd53af4cadf461188802f5e3c115ff5bfdb8fbaba4b9e0987a73c5d0a6ca77c` |
| `migrations/versions/0007_crop_quality_mutation.py` | `ac36b8b62c8cfce062469141ff164af9e82d140e9c4a9c57d0accc5542a92207` |
| `migrations/versions/0008_admin_catalog_and_events.py` | `df4b9bed80a9ef478d05f6d9149953fd03f8301cf6ac0c6471196927ba412b0a` |
| `migrations/versions/0009_ranking_rewards.py` | `dbb15fd7917a0f0cf4e2517e443f5aabd9c2e4e555bfa8887c9ef06b6ea73b0b` |
| `migrations/versions/0010_group_transfer_and_farm_stats.py` | `0ba68d4f6afe5048b16c42b070316872f1e0e51a9af42fb9c43dc4e2cbe5180a` |
| `migrations/versions/0011_crop_times_daily_events.py` | `b747fec76f7e6df6930a74aee800243548a5dfc573e15c102e6822dda877c1a7` |
| `migrations/versions/0012_gamble.py` | `e6cb59b359f19888298e899f1806376922541465d7fdb0cf66ae39e54daf4f77` |
| `migrations/versions/0013_crop_price_rebalance.py` | `8215464ef4f4e77df76bbd6e1f5f1662de6a7cf7c24de66e91fb8848e34f3b18` |
| `migrations/versions/0014_exploration.py` | `1839c2f364bee6ba584a7fca67333d9b4bf12139cbfb4d1690ef1961896c4fc8` |
| `migrations/versions/0015_exploration_trips.py` | `06184c386f6cc8ff8d76f4d4af58cf4b9a22c052a5ed5a1c9df343d3872b7936` |
| `migrations/versions/0016_fishing.py` | `833df1e4b4a67f24dc205c5f999ce227e57e0dac98e462656ba8d1d21d00f076` |
| `migrations/versions/0017_fish_price_unbounded.py` | `3d02c532039634c4c59ee8fba74bdf5e6317fdc54258e5ff94fa6d3b6cfd4aa5` |
| `migrations/versions/0018_release_animal.py` | `32a60f2db5ca2a3b687c2984f855d4971a389e3dc92db2ea0be2caacf3b4fcab` |
| `migrations/versions/0019_world_boss.py` | `c3899a793adc96833c0c2f25673a8e414aa69900b66fb3b7a3c9b3aa3048b031` |
| `migrations/versions/0020_world_boss_global_schedule.py` | `5a92a7fc00345ec84382ad8fcc566d0935ae56310037ada7661abd0ebc603573` |
| `migrations/versions/0021_farm_fish_price_unbounded.py` | `463a91ea308712235fa2c9c56d2cf080cb41e3c9ecc3665c8b6b33b5cc1fae39` |
| `migrations/versions/0022_world_boss_min_points.py` | `22ecd98ef9fa259cc8769486f08c5a1a502d59dd88f6a2cc1922198d509bde5b` |
| `migrations/versions/0023_rename_farm.py` | `6a43568732d0bf1f9df2fbb0ab938fd4a47945d578146a34474bcf9afcd6dd9c` |
| `migrations/versions/0024_daily_checkin.py` | `87f6133dbd506a1d594f3d6cef9b7508a50f521de2aca170fbb6b57766f8f496` |
| `migrations/versions/0025_codex.py` | `926b27a44a437464133174648fd36d9db3ca9b26efcc5ceaf5506d20c1e142d0` |
| `migrations/versions/0026_achievements_titles.py` | `04c5f0ebcb959923a6f62897fab8d1c1e70bed1e928a320419c90453f2674dc2` |
| `migrations/versions/0027_farm_stats_counts.py` | `ed11f407d968bfa82d5bb189e1169e1f479bb675b77463f9bdca4f423105d381` |
| `migrations/versions/0028_special_shop.py` | `0802f037f7a22ba0bda167f36d48a233a7a5dca620d5f42563b3ba0b55c29bcb` |
| `migrations/versions/0029_farm_pets.py` | `26d535cfca1007794656cbe38d6e19a3b535ddcd1821fb744f36aebda81dcf3d` |
| `migrations/versions/0030_feature_settings.py` | `1d1c9867bd0bff01e9242f07685666bed5e945b8ed7770caa04d0e3ad2ba11cf` |
| `migrations/versions/0031_farm_feedback.py` | `253c8e58587b1a641a3ee36e751fec4a8ee3b4f8c00d0703adb4b865ac73cca1` |
| `migrations/versions/0032_group_ruins.py` | `9b9c35a80e265d7ef59d7e5abacabccc626a66563072c58092a38c1115296c10` |
| `migrations/versions/0033_more_crops_and_fish.py` | `ec09b71260c95b9ee6e2a57f63d4777792620c9f210cca1bb5857d44203eed53` |
| `migrations/versions/0034_seasons_and_bait_levels.py` | `9ac9932a404fca6238cc7df1aff26ad286a03d9dba892a72685e68e9f18558b7` |
| `migrations/versions/0035_special_fish.py` | `eeb484b2b500aa5c2498fc98f8c4e511df4b370bdd8c35b1050d131b68852131` |
| `migrations/versions/0036_fishing_guard.py` | `05c52c32225b6ce969b04e3589220211c94e2820734619543353059abdb5323d` |
| `migrations/versions/0037_fish_price_x15.py` | `20be3ee5bf1a398d936afedfd8c83789d9aea9b655343d0d7ad95b9fd5cec845` |
| `migrations/versions/0038_fish_price_x15_again.py` | `d7d847bc1559ba5e4b0d5e5c39b36145c87c6085548da91a7c91cc6aa3944b73` |
| `migrations/versions/0039_seed_lab.py` | `58ab1a7ed4503268334fca74e421003830e3536fb6b12082be60ffa0ac43382b` |
| `migrations/versions/0040_seed_lab_clone.py` | `12555707e2cf72da5cb0c7d10281f89440b16dd4095fd728fa7b753596fd51c0` |
| `migrations/versions/0041_auto_fisher_basket.py` | `40b052bfaa30679be445a50254499492a8fef942d6cd47cd4ba21748c3eab9e8` |
| `migrations/versions/0042_lab_expansions_decorations.py` | `37be5eefcca5a746c2d28c499ade2cf6264e24fe79b1508d89dfb41aaa88c245` |
| `migrations/versions/0043_building_level.py` | `bf19a57df9177be14ef4184649a66fe141c25ce8b709c46a8759a2d4a21c05fa` |
| `migrations/versions/0044_mutual_aid.py` | `ddd42871077a009786ac41e71876cf698c300bfcf224013172155cf5fa4d14d6` |
| `migrations/versions/0045_more_pets.py` | `7671b9f038884ed0ddfa54c7dec53c0e081084c9bbba4f4e27f61b021f4f8d60` |
| `migrations/versions/0046_gold_sinks.py` | `ace973b58119408bf036501c7622e343e99ccaf71d74a8591ebcc4fefbae2454` |
| `migrations/versions/0047_player_language.py` | `b06c19a5da451d8b6de12f5fdf7bfcf0c0fc2d9b068cf20727225379d8bee779` |
| `migrations/versions/0048_fair.py` | `67f440d68be0397039fda5c488d648e89964199c53ba914e89f2cd4512208f3d` |
| `migrations/versions/0049_fish_pond.py` | `966c995bb43e0ec68b5571818b3c94880da1898a252d88c68d29d6ba725ab2f9` |
| `migrations/versions/0050_group_town.py` | `1a4a6bf980a6087cb0ec2a4f3bdddf44ef21bee1ec61ce2775f61e0be45f1301` |
| `migrations/versions/0051_remove_seed_maker.py` | `55c1e5f2d95abe037fe2b3124212512a0bb8819713bf413c6080e11fa264aea9` |
| `migrations/versions/0052_reminders_visits_fishcup.py` | `c84a489ff934299af7a82f1ad6e1129e32015d628dfbcd505de386f865d5cc54` |
| `migrations/versions/0053_group_orders.py` | `0e24f8a287ee3c01613b15332fbe668daaaec462eded1020c83110878301a23d` |
| `migrations/versions/0054_more_hybrid_crops.py` | `75cb9a2cd8158abf30a15ea7fffafc89e8171d8ea769165a133c94446658d4aa` |
| `migrations/versions/0055_farm_race.py` | `ff42f5e1bb2fdd40503396e39c79501ff8e03ceb74a043d97266079d26fa5bee` |
| `migrations/versions/0056_academy_caravan.py` | `0b78020a72e13daefc4a44713b147a2797e63c587a35dc38e77f4f5517d73893` |
| `migrations/versions/0057_academy_breeder.py` | `8464ddf005dddcfd4c2f71498563d921693f609c880321f0c7378a3a37b3e8a0` |
| `migrations/versions/0058_player_market.py` | `9e88c33eef74383e1ffdcdcafb37a9fb303b796e740ed4348d1dd8d8cd07df25` |
| `migrations/versions/0059_town_shared_fund_seedlab.py` | `fbc827d7f39b6cb7082e3ec4f41eca096c0180a91d35244abf91201a557fa68a` |
| `migrations/versions/0060_seed_library_20_levels.py` | `2a5fb3e08abd1ac0af92c2e8f8253c041f6f0999fc87cddc207674a1fc19e2be` |
| `migrations/versions/0061_town_pause_votes.py` | `47eb0927d54bd690b6819542970db53b3db9888129c1076c5a2a72650fc212fc` |
| `migrations/versions/0062_world_boss_titan.py` | `49a76a9364e99dec1a7c9349949c5af0ed265bd21ac16b373848eab2b1d435a2` |
| `migrations/versions/0063_fishing_spots_100_fish.py` | `e6bb2e14ea42aa1e41567c692bb630dddb06f816fec63ca6caeab8895bd1643d` |
| `migrations/versions/0064_fish_habits_and_lures.py` | `66b94cf938a3bbb7018859c0c7c1853b62f5f8c3a4f13d53efeb65b72fbcfd3d` |
| `migrations/versions/0065_fishing_gear_v9.py` | `b346f87d3d01f193469348823ad904ae82c6d612675fefbaab1e00ad6c023b65` |
| `migrations/versions/0066_stew_pot.py` | `965d50a6f97298901c54768c2d8517e46a9ad383b8daa77b9853ffd7d4cf70c8` |
| `migrations/versions/0067_fishing_parties.py` | `6d22aed780dca9c66ef3d98e6335046e659512d2861ecde984b218775d269109` |
| `migrations/versions/0068_craft_order_quality.py` | `0a5e9a530bedcb36e2aa91bd789a79da472b3b1187463f414940e43456498341` |
| `migrations/versions/0069_new_weekly_events_and_boss_tuning.py` | `b4ae9255698c72db64ed18a4e0f9cad4a358c18264aa0c310b82c4b3200974b2` |
| `migrations/versions/0070_market_buy_orders.py` | `999f0db29f44384b21de3f784b4c939cea3062556f2a5482d64e536bd3e80a70` |
| `migrations/versions/0071_auction_packs_and_npc_racers.py` | `f25571cb349a96edac88adf200c88f1443e53168dc25f7d53b6bcbd9ef2fa9d8` |
| `migrations/versions/0072_abyss_legend_price.py` | `f23294cf5f0d7b2a5e11bc3c4ce9bf8555bf48b49a48f4b918e743639ff5ef15` |
| `migrations/versions/0073_global_fishing_cup.py` | `62c29a6a813618f7d76ab119be55f0cf35decf5038c288bc55ec41e6c685e5ec` |
| `migrations/versions/0074_party_share_pct.py` | `802d65178b71ac7c4033fac4029c0675da2134097c8caf198f4f6bb3cb6ae28e` |
| `migrations/versions/0075_legend_sea.py` | `66e9e2ed69ecd275451fb01af037b5065e53309715e1406bed332b8eded9a030` |
| `migrations/versions/0076_legend_sea_bets.py` | `eb9c5f4a99030c6beb36b91b72e3f29c60ac1425c6d1384d65a7d87f34be6daf` |
| `上線動機五項_流程圖.md` | `7b3a50388dccd3798063c4f7ffcdaeca698de154fe37fbb1b57a29d8aaba0f3f` |
| `付費道具流程圖.md` | `1bc4a3b87580cee6cd49dcfe6934e7d8e0e0658531172991921f0ff51b3378bc` |
| `傳說海域_流程圖.md` | `93a0ea4d4fb908d831f383552b77ecaa2da64ebd1e6195bb9a01d9c6a15ee7d9` |
| `大鍋菜_流程圖.md` | `0455a4ae34cb4f3388df77360b3a105535deba2b14faaa1bfc93234367b3930d` |
| `效能比較.md` | `5ae92c8fc2ef392bc332f241ef9a87432565549cbe82673114752a5a6e6c66f3` |
| `新玩法六項_流程圖.md` | `bec5e99feb9369fa04e1cec95c7956a263cf4e9002a1c3afa2719028294174fb` |
| `玩家市集_流程圖.md` | `9c12a1c6d61d9e97982070151194a49b1529b954400a11bd0135177636257a31` |
| `種子實驗室_作物素材需求.md` | `df169c9ad994f81fbf5010d0bfed73bab982576633581130f6f89c05928643df` |
| `種子實驗室流程圖.md` | `0def5c8d709210b790e9e5fc785f6328be7c169888e69660ab0ecbaa7a9fdd53` |
| `組隊出航_流程圖.md` | `667fa56e791e9cba9f289609a9612d2cca17f42c658f54d24bbe033c0a46cc07` |
| `群組小鎮_流程圖.md` | `7c9905aca4bb9c4287a5fe387d2b2e32a11494d532e2b43cc7f519fcfe36821e` |
| `英文翻譯用語表_已填寫.md` | `fb6d67284a5a5ad70be2a0b2e152f22a2e51bd9db6b9cce8843edf055e9a4aa5` |
| `金幣回收_外觀與擴充流程圖.md` | `642c2b938bb6205f2b745c5632d42ab92ebbc919ddababab53ebc32646424537` |
| `金幣回收第三波_新玩法四項_流程圖.md` | `f325019046ed9a56286852250cb3c2ee14dcbbaef1fd54bc8d72d8835af1c9cc` |
| `釣魚深化_流程圖.md` | `f5819fe08651087dd20d78ca8742be28cf6859962c799c1a8be6d3313d75f9ab` |
| `魚塘_流程圖.md` | `ccf4d1ed76e53a222460ca721662026e0eb21cfc61d6d33032b3aa17fcfd5ea8` |
