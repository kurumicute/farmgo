"""fishing deepening: fishing spots, 100 fish types

Revision ID: 0063
Revises: 0062
Create Date: 2026-12-21

Go 版新增（使用者要求，設計見 Go 專案「釣魚深化_流程圖.md」v11）：釣魚分成四個釣點，每種魚只屬於一個釣點。
- fish_types.spot：0 小溪、1 海岸、2 外海、3 深海（預設 0，原本的魚都在小溪）。
- 現有 45 種魚：依棲地換釣點（海水魚搬到海岸、外海、深海），價格依新釣點重訂；所有魚價再 ×1.3（v8）。
  黃鰭鮪、旗魚、月光魟、螢火魷、午夜鮟鱇、幽靈鯊原本要用深海誘餌：改成只在外海／深海出現（出航時一定要裝深海誘餌以上），
  拿掉 required_baits，說明也拿掉「要用深海誘餌」那句。
- 新增 55 種魚（小溪 8、海岸 15、外海 14、深海 18；龍宮使者只吃龍涎香餌）。季節、時段限定沿用原本的設定。
- 已經釣到、還沒賣的魚（farm_fish.price）是捕獲時的紀錄，不會改。

降版：現有 45 種魚改回原本的價格、重量、說明與魚餌條件；新增的魚只刪除沒有玩家持有、沒有釣魚紀錄的；刪除 spot 欄位。
"""

import json

import sqlalchemy as sa
from alembic import op

revision = "0063"
down_revision = "0062"
branch_labels = None
depends_on = None

DEEP_BAITS = ["deep_sea_bait", "dragon_bait"]
# 原本要用深海誘餌、改成只看釣點的魚
UNLOCKED = ['firefly_squid', 'ghost_shark', 'midnight_angler', 'moon_ray', 'swordfish', 'yellowfin_tuna']

# 現有的魚：code, 釣點, 新最低價, 新最高價, 最小重量 g, 最大重量 g, 難度, 新說明, 排序,
#           原最低價, 原最高價, 原最小重量, 原最大重量, 原難度, 原說明
EXISTING = (
    ('pale_chub', 0, 4, 23, 20, 120, 1, '溪流裡成群游動的小魚。', 1010, 3, 18, 20, 120, 1, '溪流裡成群游動的小魚。'),
    ('loach', 0, 6, 30, 30, 200, 1, '喜歡躲在泥巴裡，滑溜溜的。', 1020, 5, 23, 30, 200, 1, '喜歡躲在泥巴裡，滑溜溜的。'),
    ('crucian_carp', 0, 4, 35, 100, 800, 2, '池塘裡最常見的魚。', 1030, 3, 27, 100, 800, 2, '池塘裡最常見的魚。'),
    ('tilapia', 0, 10, 46, 300, 1500, 2, '適應力超強，到處都釣得到。', 1040, 8, 35, 300, 1500, 2, '適應力超強，到處都釣得到。'),
    ('common_carp', 0, 23, 58, 1000, 8000, 3, '力氣不小的大型淡水魚。', 1050, 18, 45, 1000, 8000, 3, '力氣不小的大型淡水魚。'),
    ('goby', 0, 6, 27, 10, 80, 1, '趴在溪底石頭上的小魚，一點也不怕人。', 1060, 5, 21, 10, 80, 1, '趴在溪底石頭上的小魚，一點也不怕人。'),
    ('pond_smelt', 0, 4, 18, 10, 60, 1, '冬天湖面上最受歡迎的小魚。', 1070, 3, 14, 10, 60, 1, '冬天湖面上最受歡迎的小魚。'),
    ('bluegill', 0, 6, 30, 50, 400, 1, '鰓蓋上有一抹藍色，貪吃又好釣。', 1080, 5, 23, 50, 400, 1, '鰓蓋上有一抹藍色，貪吃又好釣。'),
    ('snakehead', 0, 23, 58, 1000, 6000, 3, '俗稱雷魚，咬餌兇猛，力氣比外表大。', 1090, 18, 45, 1000, 6000, 3, '俗稱雷魚，咬餌兇猛，力氣比外表大。'),
    ('sweetfish', 0, 88, 150, 100, 400, 2, '只住在清澈溪流，帶有淡淡香氣。', 1100, 68, 113, 100, 400, 2, '只住在清澈溪流，帶有淡淡香氣。'),
    ('rainbow_trout', 0, 74, 130, 800, 4000, 3, '身上有彩虹般的光澤。', 1110, 57, 102, 800, 4000, 3, '身上有彩虹般的光澤。'),
    ('catfish', 0, 62, 110, 1500, 12000, 4, '夜行性，咬餌後會往深處鑽。', 1120, 48, 86, 1500, 12000, 4, '夜行性，咬餌後會往深處鑽。'),
    ('eel', 0, 88, 150, 500, 3000, 4, '滑溜又有力，咬到餌就往石縫裡鑽。', 1130, 68, 113, 500, 3000, 4, '滑溜又有力，咬到餌就往石縫裡鑽。'),
    ('dawn_trout', 0, 100, 180, 300, 2500, 3, '只在天剛亮（04–07 點）時出現的鱒魚。', 1140, 80, 135, 300, 2500, 3, '只在天剛亮（04–07 點）時出現的鱒魚。'),
    ('snow_icefish', 0, 120, 190, 50, 300, 2, '冬天清晨才會游到淺水的透明小魚。', 1150, 90, 147, 50, 300, 2, '冬天清晨才會游到淺水的透明小魚。'),
    ('salmon', 0, 150, 230, 2000, 10000, 3, '逆流而上的勇者。', 1160, 116, 180, 2000, 10000, 3, '逆流而上的勇者。'),
    ('arowana', 0, 190, 280, 1000, 6000, 4, '鱗片閃著金光，被視為招財的象徵。', 1170, 147, 215, 1000, 6000, 4, '鱗片閃著金光，被視為招財的象徵。'),
    ('maple_salmon', 0, 320, 500, 2000, 12000, 4, '秋天黃昏逆流而上，身上像楓葉一樣紅。', 1180, 248, 383, 2000, 12000, 4, '秋天黃昏逆流而上，身上像楓葉一樣紅。'),
    ('formosan_salmon', 0, 350, 560, 200, 1500, 3, '冰河時期留下的國寶魚。', 1190, 270, 428, 200, 1500, 3, '冰河時期留下的國寶魚。'),
    ('golden_koi', 0, 410, 580, 3000, 12000, 4, '傳說釣到就會好運連連。', 1200, 315, 450, 3000, 12000, 4, '傳說釣到就會好運連連。'),
    ('dragon_king_carp', 0, 880, 1460, 5000, 30000, 5, '躍過龍門的鯉魚王，只吃龍涎香餌。', 1210, 675, 1125, 5000, 30000, 5, '躍過龍門的鯉魚王，只吃龍涎香餌。'),
    ('spring_koi', 0, 1020, 1760, 3000, 15000, 5, '春天早晨才會現身的神之錦鯉，只吃龍涎香餌。', 1220, 788, 1350, 3000, 15000, 5, '春天早晨才會現身的神之錦鯉，只吃龍涎香餌。'),
    ('milkfish', 1, 72, 120, 300, 2000, 2, '魚塭裡的國民魚，刺很多但很好吃。', 2310, 9, 32, 300, 2000, 2, '魚塭裡的國民魚，刺很多但很好吃。'),
    ('mullet', 1, 78, 120, 500, 3000, 2, '冬至前後成群洄游，烏魚子就是牠的。', 2320, 12, 36, 500, 3000, 2, '冬至前後成群洄游，烏魚子就是牠的。'),
    ('sea_bass', 1, 210, 320, 1000, 6000, 3, '會突然衝刺的掠食魚。', 2380, 48, 90, 1000, 6000, 3, '會突然衝刺的掠食魚。'),
    ('mackerel', 1, 190, 310, 200, 1200, 2, '背上有波浪花紋，成群在海面附近游動。', 2390, 48, 80, 200, 1200, 2, '背上有波浪花紋，成群在海面附近游動。'),
    ('flounder', 1, 200, 310, 300, 3000, 2, '兩隻眼睛長在同一邊，平貼著海底。', 2400, 48, 86, 300, 3000, 2, '兩隻眼睛長在同一邊，平貼著海底。'),
    ('yellowfin_seabream', 1, 200, 310, 300, 2000, 2, '河口常見的鯛魚，鰭帶著亮黃色。', 2410, 50, 90, 300, 2000, 2, '河口常見的鯛魚，鰭帶著亮黃色。'),
    ('black_seabream', 1, 210, 340, 400, 3000, 3, '警戒心很強，磯釣客的夢幻對手。', 2420, 54, 95, 400, 3000, 3, '警戒心很強，磯釣客的夢幻對手。'),
    ('amberjack', 1, 220, 350, 1500, 9000, 3, '會繞著礁石狂奔的大型掠食魚。', 2430, 57, 102, 1500, 9000, 3, '會繞著礁石狂奔的大型掠食魚。'),
    ('lionfish', 1, 490, 780, 300, 1200, 3, '華麗的鰭條藏著毒刺，小心別被扎到。', 2500, 125, 192, 300, 1200, 3, '華麗的鰭條藏著毒刺，小心別被扎到。'),
    ('grouper', 1, 520, 830, 3000, 25000, 4, '被釣到會拚命往礁石裡躲。', 2510, 135, 215, 3000, 25000, 4, '被釣到會拚命往礁石裡躲。'),
    ('napoleon_fish', 1, 550, 870, 5000, 40000, 4, '俗稱蘇眉，額頭隆起的珊瑚礁巨魚。', 2520, 135, 215, 5000, 40000, 4, '俗稱蘇眉，額頭隆起的珊瑚礁巨魚。'),
    ('rainbow_wrasse', 1, 580, 940, 200, 2000, 3, '夏天正午的珊瑚礁上閃著七彩光芒。', 2530, 215, 350, 200, 2000, 3, '夏天正午的珊瑚礁上閃著七彩光芒。'),
    ('mahi_mahi', 2, 2690, 4300, 2000, 15000, 4, '速度飛快，會連續跳出水面。', 3650, 125, 203, 2000, 15000, 4, '速度飛快，會連續跳出水面。'),
    ('yellowfin_tuna', 2, 2770, 4420, 10000, 80000, 5, '外海的速度之王，一上鉤就往深處狂奔。', 3660, 270, 405, 10000, 80000, 5, '深海的速度之王，只吃深海誘餌以上的魚餌。'),
    ('swordfish', 2, 2910, 4670, 30000, 200000, 5, '用長劍般的上顎突擊獵物。', 3670, 293, 450, 30000, 200000, 5, '用長劍般的上顎突擊獵物，只吃深海誘餌以上的魚餌。'),
    ('firefly_squid', 2, 2830, 4550, 50, 200, 3, '春天夜裡發出藍光的魷魚。', 3680, 225, 360, 50, 200, 3, '春天夜裡發出藍光的魷魚，要用深海誘餌以上的魚餌。'),
    ('moon_ray', 2, 10400, 16640, 10000, 80000, 5, '月圓時才浮上海面的發光魟魚。', 3740, 495, 788, 10000, 80000, 5, '月圓時才浮上海面的發光魟魚，要用深海誘餌以上的魚餌。'),
    ('lanternfish', 3, 5240, 8370, 100, 600, 3, '夏夜提著小燈籠浮上海面的深海魚。', 4870, 203, 338, 100, 600, 3, '夏夜提著小燈籠浮上海面的深海魚。'),
    ('oarfish', 3, 18200, 29120, 20000, 150000, 5, '深海中的神秘巨魚。', 4920, 228, 405, 20000, 150000, 5, '深海中的神秘巨魚。'),
    ('coelacanth', 3, 19500, 31200, 30000, 90000, 5, '活化石，只會被龍涎香餌吸引。', 4930, 563, 900, 30000, 90000, 5, '活化石，只會被龍涎香餌吸引。'),
    ('midnight_angler', 3, 20280, 32450, 5000, 40000, 5, '只在午夜 0–3 點提著燈在深海出沒。', 4940, 720, 1170, 5000, 40000, 5, '只在午夜 0–3 點提著燈出沒，要用深海誘餌以上的魚餌。'),
    ('ghost_shark', 3, 19240, 30780, 20000, 150000, 5, '秋天深夜，深海裡有一道半透明的影子。', 4950, 900, 1463, 20000, 150000, 5, '秋天深夜的海面下有一道半透明的影子，要用深海誘餌以上的魚餌。'),
    ('frost_dragon_fish', 3, 22100, 35360, 10000, 60000, 5, '冬天深夜冰海中的龍形巨魚，只吃龍涎香餌。', 4960, 1013, 1575, 10000, 60000, 5, '冬天深夜冰海中的龍形巨魚，只吃龍涎香餌。'),
)

# 新增的魚：code, 名稱, emoji, 稀有度, 最低價, 最高價, 最小重量 g, 最大重量 g, 難度, 說明, 排序, 釣點, 指定魚餌
NEW_FISH = (
    ('taiwan_shoveljaw_carp', '苦花', '🐟', 'common', 12, 39, 50, 400, 1, '躲在急流石縫間啃食青苔。', 1230, 0, None),
    ('hooksnout_chub', '馬口魚', '🐟', 'common', 13, 42, 30, 250, 2, '雄魚身上有藍綠色的婚姻色。', 1240, 0, None),
    ('taiwan_barbel', '台灣石賓', '🐟', 'common', 10, 36, 100, 1500, 2, '力氣很大，咬餌後會往深潭衝。', 1250, 0, None),
    ('chinese_perch', '鱖魚', '🐠', 'rare', 68, 120, 300, 3000, 3, '埋伏在水草間的伏擊高手。', 1260, 0, None),
    ('largemouth_bass', '大口黑鱸', '🐠', 'rare', 72, 120, 500, 5000, 3, '大嘴一張，連青蛙都吞得下。', 1270, 0, None),
    ('sturgeon', '鱘魚', '🐡', 'epic', 170, 270, 5000, 60000, 4, '身上披著骨板，活了上億年的古老魚種。', 1280, 0, None),
    ('redtail_catfish', '紅尾鯰', '🐡', 'epic', 180, 280, 3000, 30000, 4, '尾巴紅得像火，咬住就不放。', 1290, 0, None),
    ('arapaima', '巨骨舌魚', '🐉', 'legendary', 340, 520, 30000, 200000, 5, '會浮上水面換氣的巨大古代魚。', 1300, 0, None),
    ('sardine', '沙丁魚', '🐟', 'common', 65, 100, 30, 200, 1, '成群結隊，像一片銀色的雲。', 2330, 1, None),
    ('horse_mackerel', '竹筴魚', '🐟', 'common', 68, 110, 50, 400, 1, '身側有一排硬硬的稜鱗。', 2340, 1, None),
    ('largehead_hairtail', '白帶魚', '🐟', 'common', 81, 130, 200, 2000, 2, '身體又長又亮，像一條銀色緞帶。', 2350, 1, None),
    ('sand_whiting', '沙鮻', '🐟', 'common', 75, 120, 30, 250, 1, '喜歡在沙地覓食，一受驚就鑽進沙裡。', 2360, 1, None),
    ('swordtip_squid', '透抽', '🦑', 'common', 78, 120, 200, 1500, 2, '晚上被燈光吸引，噴墨是拿手絕活。', 2370, 1, None),
    ('red_seabream', '真鯛', '🐠', 'rare', 230, 360, 500, 5000, 3, '粉紅色的身體，喜宴上的吉祥魚。', 2440, 1, None),
    ('scorpionfish', '石狗公', '🐠', 'rare', 180, 290, 100, 800, 2, '長得兇，背鰭有刺，煮湯很鮮。', 2450, 1, None),
    ('silver_pomfret', '白鯧', '🐠', 'rare', 210, 330, 200, 2000, 2, '圓圓扁扁的，過年餐桌上的常客。', 2460, 1, None),
    ('octopus', '章魚', '🐙', 'rare', 200, 310, 500, 6000, 3, '八隻腳吸住岩石，拉起來特別費力。', 2470, 1, None),
    ('narrow_barred_spanish_mackerel', '土魠魚', '🐟', 'rare', 210, 340, 2000, 15000, 3, '牙齒鋒利，常被做成土魠魚羹。', 2480, 1, None),
    ('giant_trevally', '牛港鰺', '🐠', 'rare', 230, 360, 5000, 40000, 4, '性情兇猛，會撞斷釣線的大力士。', 2490, 1, None),
    ('leopard_coral_grouper', '東星斑', '🐡', 'epic', 550, 870, 500, 5000, 4, '紅色身體上撒滿藍色小點。', 2540, 1, None),
    ('giant_grouper', '龍膽石斑', '🐲', 'legendary', 1500, 2390, 20000, 200000, 5, '礁岩洞穴裡的霸主，一口能吞下整條魚。', 2550, 1, None),
    ('chinese_bahaba', '黃唇魚', '🌟', 'legendary', 1430, 2290, 5000, 60000, 5, '全身金黃，傳說中的「魚中黃金」。', 2560, 1, None),
    ('rainbow_coral_king', '七彩珊瑚王', '🌈', 'legendary', 1560, 2500, 1000, 8000, 5, '只在最漂亮的珊瑚礁出沒，身上有七種顏色。', 2570, 1, None),
    ('pacific_saury', '秋刀魚', '🐟', 'common', 520, 830, 80, 200, 1, '秋天成群南下，烤來吃最香。', 3580, 2, None),
    ('flying_fish', '飛魚', '🐟', 'common', 530, 870, 100, 400, 2, '張開胸鰭能在海面上滑翔好幾十公尺。', 3590, 2, None),
    ('skipjack_tuna', '正鰹', '🐟', 'common', 560, 880, 1000, 8000, 2, '游得很快，柴魚就是用牠做的。', 3600, 2, None),
    ('bullet_tuna', '圓花鰹', '🐟', 'common', 510, 820, 300, 2000, 2, '個子小小的，衝起來卻像子彈。', 3610, 2, None),
    ('albacore_tuna', '長鰭鮪', '🐟', 'rare', 1200, 1910, 5000, 30000, 3, '胸鰭特別長，像一對翅膀。', 3620, 2, None),
    ('bigeye_tuna', '大眼鮪', '🐟', 'rare', 1270, 2030, 10000, 80000, 4, '眼睛特別大，喜歡在比較深的水層游動。', 3630, 2, None),
    ('blue_shark', '大青鯊', '🦈', 'rare', 1130, 1820, 20000, 100000, 4, '身體修長的藍色鯊魚，會跟著船游。', 3640, 2, None),
    ('rosy_seabass', '紅喉', '🐡', 'epic', 2610, 4190, 200, 1500, 3, '張開嘴喉嚨是紅的，油脂豐富。', 3690, 2, None),
    ('indo_pacific_sailfish', '雨傘旗魚', '🗡️', 'epic', 2770, 4420, 20000, 90000, 5, '背鰭張開像一把雨傘，速度驚人。', 3700, 2, None),
    ('ocean_sunfish', '翻車魚', '🌞', 'epic', 2540, 4070, 50000, 300000, 4, '圓滾滾的大魚，常躺在海面曬太陽。', 3710, 2, None),
    ('hammerhead_shark', '鎚頭鯊', '🦈', 'epic', 2690, 4300, 50000, 200000, 5, '頭長得像一把鐵鎚。', 3720, 2, None),
    ('striped_marlin', '紅肉旗魚', '🗡️', 'epic', 2830, 4550, 30000, 120000, 5, '身上有一條條紫藍色的條紋。', 3730, 2, None),
    ('pacific_bluefin_tuna', '黑鮪魚', '🐟', 'legendary', 10920, 17470, 100000, 450000, 5, '海中的黑鑽石，一條可以賣出天價。', 3750, 2, None),
    ('whale_shark', '鯨鯊', '🦈', 'legendary', 9880, 15810, 200000, 500000, 5, '世界上最大的魚，性情卻很溫和。', 3760, 2, None),
    ('black_marlin', '立翅旗魚', '🗡️', 'legendary', 10660, 17060, 100000, 450000, 5, '釣客一生的夢想，跳出海面像一道閃電。', 3770, 2, None),
    ('silver_hatchetfish', '銀斧魚', '🐟', 'common', 990, 1570, 10, 80, 1, '身體薄得像一把斧頭，肚子會發光。', 4780, 3, None),
    ('blobfish', '水滴魚', '💧', 'common', 1030, 1650, 500, 3000, 1, '拉上岸後會變成一團軟軟的果凍。', 4790, 3, None),
    ('grenadier', '鼠尾鱈', '🐟', 'common', 1010, 1610, 500, 5000, 2, '尾巴又細又長，像老鼠的尾巴。', 4800, 3, None),
    ('deep_sea_lizardfish', '深海狗母魚', '🐟', 'common', 1000, 1600, 300, 2000, 2, '張開大嘴，一排細牙閃著光。', 4810, 3, None),
    ('viperfish', '蝰魚', '🐍', 'rare', 2220, 3550, 100, 600, 3, '牙齒長到嘴巴都合不起來。', 4820, 3, None),
    ('gulper_eel', '寬咽魚', '🐍', 'rare', 2180, 3510, 200, 1500, 3, '嘴巴大得像袋子，能吞下比自己大的獵物。', 4830, 3, None),
    ('orange_roughy', '橘棘鯛', '🐠', 'rare', 2300, 3680, 500, 3000, 3, '可以活超過一百歲的長壽魚。', 4840, 3, None),
    ('silver_chimaera', '銀鮫', '🐟', 'rare', 2250, 3600, 1000, 8000, 3, '身上有銀色光澤，眼睛大得像玻璃珠。', 4850, 3, None),
    ('anglerfish', '鮟鱇魚', '🐡', 'rare', 2380, 3810, 2000, 20000, 4, '頭上掛著一盞小燈，等獵物自己靠過來。', 4860, 3, None),
    ('frilled_shark', '皺鰓鯊', '🦈', 'epic', 5070, 8120, 5000, 30000, 5, '像蛇一樣的古老鯊魚，有三百顆牙。', 4880, 3, None),
    ('sixgill_shark', '六鰓鯊', '🦈', 'epic', 4910, 7860, 50000, 300000, 5, '比恐龍還古老的深海巨鯊。', 4890, 3, None),
    ('vampire_squid', '吸血鬼魷', '🦑', 'epic', 4990, 8000, 200, 1500, 4, '披著像斗篷的黑色膜，會發出藍光。', 4900, 3, None),
    ('fangtooth_fish', '尖牙魚', '🐟', 'epic', 5150, 8240, 100, 800, 4, '個子不大，牙齒卻是身體比例最長的魚。', 4910, 3, None),
    ('giant_squid', '大王魷', '🦑', 'legendary', 18720, 29950, 50000, 300000, 5, '傳說中把船拖進海底的巨大魷魚。', 4970, 3, None),
    ('greenland_shark', '格陵蘭睡鯊', '🦈', 'legendary', 17940, 28700, 100000, 500000, 5, '游得很慢，卻能活四百年。', 4980, 3, None),
    ('abyssal_maw', '深淵巨口', '🌀', 'legendary', 19760, 31620, 30000, 200000, 5, '沒有人看過牠的全身，只看過那張大嘴。', 4990, 3, None),
    ('dragon_palace_messenger', '龍宮使者', '🐉', 'legendary', 21320, 34110, 10000, 80000, 5, '據說是海底龍宮派來的信差，只吃龍涎香餌。', 5000, 3, ['dragon_bait']),
)


def upgrade() -> None:
    op.add_column("fish_types", sa.Column("spot", sa.SmallInteger(), nullable=False, server_default="0"))
    op.create_check_constraint(op.f("ck_fish_types_spot"), "fish_types", "spot BETWEEN 0 AND 3")
    update = sa.text(
        "UPDATE fish_types SET spot = :spot, min_price = :pmin, max_price = :pmax, min_weight_g = :wmin, "
        "max_weight_g = :wmax, difficulty = :diff, description = :desc, sort_order = :sort WHERE code = :code"
    )
    for code, spot, pmin, pmax, wmin, wmax, diff, desc, sort, *_ in EXISTING:
        op.execute(update.bindparams(code=code, spot=spot, pmin=pmin, pmax=pmax, wmin=wmin, wmax=wmax, diff=diff,
                                     desc=desc, sort=sort))
    op.execute(sa.text("UPDATE fish_types SET required_baits = NULL WHERE code = ANY(:codes)")
               .bindparams(codes=UNLOCKED))
    insert = sa.text(
        "INSERT INTO fish_types (code, name, emoji, rarity, min_price, max_price, min_weight_g, max_weight_g, "
        "difficulty, description, sort_order, active, required_baits, spot) SELECT :code, :name, :emoji, :rarity, "
        ":pmin, :pmax, :wmin, :wmax, :diff, :desc, :sort, true, CAST(:baits AS json), :spot "
        "WHERE NOT EXISTS (SELECT 1 FROM fish_types WHERE code = :code OR name = :name)"
    )
    for code, name, emoji, rarity, pmin, pmax, wmin, wmax, diff, desc, sort, spot, baits in NEW_FISH:
        op.execute(insert.bindparams(code=code, name=name, emoji=emoji, rarity=rarity, pmin=pmin, pmax=pmax,
                                     wmin=wmin, wmax=wmax, diff=diff, desc=desc, sort=sort, spot=spot,
                                     baits=json.dumps(baits) if baits else None))


def downgrade() -> None:
    op.execute(sa.text(
        "DELETE FROM fish_types f WHERE f.code = ANY(:codes) "
        "AND NOT EXISTS (SELECT 1 FROM farm_fish x WHERE x.fish_code = f.code) "
        "AND NOT EXISTS (SELECT 1 FROM fishing_sessions s WHERE s.fish_code = f.code)"
    ).bindparams(codes=[x[0] for x in NEW_FISH]))
    update = sa.text(
        "UPDATE fish_types SET min_price = :pmin, max_price = :pmax, min_weight_g = :wmin, max_weight_g = :wmax, "
        "difficulty = :diff, description = :desc WHERE code = :code"
    )  # 排序（sort_order）保留新的順序：只影響列表顯示
    for code, _spot, _p1, _p2, _w1, _w2, _d, _desc, _sort, pmin, pmax, wmin, wmax, diff, desc in EXISTING:
        op.execute(update.bindparams(code=code, pmin=pmin, pmax=pmax, wmin=wmin, wmax=wmax, diff=diff, desc=desc))
    op.execute(sa.text("UPDATE fish_types SET required_baits = CAST(:baits AS json) WHERE code = ANY(:codes)")
               .bindparams(baits=json.dumps(DEEP_BAITS), codes=UNLOCKED))
    op.drop_constraint(op.f("ck_fish_types_spot"), "fish_types", type_="check")
    op.drop_column("fish_types", "spot")
