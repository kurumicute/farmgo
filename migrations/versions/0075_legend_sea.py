"""legend sea: fifth fishing spot and 30 fantasy fish

Revision ID: 0075
Revises: 0074
Create Date: 2026-12-28

Go 版新增（Python 版沒有對應的程式，使用者要求，設計見 Go 專案「傳說海域_流程圖.md」）：
- fish_types.spot、fishing_parties.spot 的限制放寬到 4（🌠 傳說海域）。只放寬，現有的資料不變。
- 新增 30 種幻想魚（spot 4）：浮釣、底釣、路亞各 10 種（水層 top、bottom、mid）。平均一趟約淨賺 60 萬金幣。

升版後、重啟前還在執行的舊程式不會用到釣點 4，照常運作。

降版：只要有玩家釣過（或正在釣）幻想魚、或組隊去過傳說海域，就停止降版並說明原因（不會刪除玩家的資料）；
沒有的話刪除這 30 種魚、把兩個限制改回原本的範圍。
"""

import sqlalchemy as sa
from alembic import op

revision = "0075"
down_revision = "0074"
branch_labels = None
depends_on = None

# code, 名稱, emoji, 稀有度, 最低價, 最高價, 最小重量 g, 最大重量 g, 難度, 說明, 排序, 個性, 水層, 掠食, 咬法
FISH = (
    ('cloud_puffer', '雲朵河豚', '☁️', 'common', 3130, 5010, 200, 2000, 1, '把自己吹成一朵雲，會跟著海風飄。', 5010, 'school', 'top', False, 'nibble'),
    ('stardust_flying_fish', '星屑飛魚', '✨', 'common', 3530, 5650, 100, 800, 2, '飛過的地方會留下一條星星的尾巴。', 5020, 'jump', 'top', False, 'nibble'),
    ('jewel_flounder', '寶石比目魚', '💎', 'common', 3230, 5170, 300, 3000, 1, '背上長滿寶石，躺著不動就是一堆寶藏。', 5030, 'burrow', 'bottom', False, 'nibble'),
    ('stone_idol_fish', '石像魚', '🗿', 'common', 3430, 5490, 2000, 15000, 2, '一百年才翻一次身，常常被當成石頭。', 5040, 'heavy', 'bottom', False, 'drag'),
    ('silver_blade_fish', '銀刃魚', '🗡️', 'common', 3300, 5280, 300, 2500, 1, '身體像一把劍，游過去會切開水流。', 5050, 'dash', 'mid', True, 'strike'),
    ('shadow_mackerel', '影子鯖', '🌑', 'common', 3360, 5380, 300, 2000, 2, '沒有顏色，只看得到影子。', 5060, 'school', 'mid', True, 'strike'),
    ('aurora_saury', '極光秋刀魚', '🌌', 'rare', 5400, 8640, 300, 2500, 3, '成群游過時，海面會映出極光。', 5070, 'dash', 'top', False, 'nibble'),
    ('wind_chime_fish', '風鈴魚', '🎐', 'rare', 5740, 9180, 200, 1500, 3, '魚鰭薄得像玻璃，風一吹就叮噹響。', 5080, 'school', 'top', False, 'wary'),
    ('moon_rabbit_fish', '月兔魚', '🐇', 'rare', 5910, 9460, 500, 4000, 3, '耳朵一樣的長鰭，喜歡追著月光跳。', 5090, 'jump', 'top', False, 'nibble'),
    ('ancient_coin_bream', '古錢鯛', '🪙', 'rare', 5520, 8830, 300, 2500, 3, '鱗片是一枚一枚的古錢，沒有人看得懂上面的字。', 5100, 'school', 'bottom', False, 'wary'),
    ('clockwork_fish', '時計魚', '🕰️', 'rare', 5570, 8910, 500, 4000, 3, '肚子裡的齒輪一直在走，永遠準時。', 5110, 'coil', 'bottom', False, 'wary'),
    ('lava_eel', '熔岩鰻', '🌋', 'rare', 5970, 9550, 1000, 9000, 4, '住在海底火山口，身體像流動的岩漿。', 5120, 'coil', 'bottom', False, 'strike'),
    ('twin_headed_barracuda', '雙頭梭魚', '🐍', 'rare', 5290, 8460, 2000, 12000, 4, '兩個頭常常為了誰先吃而吵架。', 5130, 'roll', 'mid', True, 'strike'),
    ('frostfang_wolffish', '冰牙狼魚', '❄️', 'rare', 5690, 9100, 2000, 15000, 4, '咬過的東西都會結冰。', 5140, 'roll', 'mid', True, 'strike'),
    ('phantom_marlin', '幻影旗魚', '👻', 'rare', 6080, 9730, 10000, 60000, 4, '你看到牠的時候，牠已經不在那裡了。', 5150, 'jump', 'mid', True, 'strike'),
    ('rainbow_pegasus_fish', '彩虹天馬魚', '🦄', 'epic', 10830, 17330, 8000, 60000, 4, '背上有一對鰭做的翅膀，跑過的地方會出現彩虹。', 5160, 'jump', 'top', False, 'nibble'),
    ('thundercloud_ray', '雷雲魟', '⚡', 'epic', 10720, 17150, 10000, 80000, 5, '翅膀拍一下，海面就打一次雷。', 5170, 'burrow', 'top', False, 'nibble'),
    ('phoenix_fish', '鳳凰魚', '🔥', 'epic', 11600, 18560, 5000, 40000, 5, '在水裡也不會熄滅的火，掉下的鱗片還是溫的。', 5180, 'dash', 'top', False, 'strike'),
    ('ghost_captain_fish', '幽靈船長魚', '🏴\u200d☠️', 'epic', 10500, 16800, 10000, 70000, 4, '戴著船長帽，還在找一百年前沉掉的船。', 5190, 'burrow', 'bottom', False, 'nibble'),
    ('crystal_sturgeon', '水晶鱘', '🔮', 'epic', 11160, 17860, 20000, 120000, 5, '背上的水晶會映出明天的天氣。', 5200, 'heavy', 'bottom', False, 'drag'),
    ('elder_tree_catfish', '古木鯰', '🌳', 'epic', 11490, 18380, 20000, 150000, 5, '背上長著一整座森林，小魚都住在裡面。', 5210, 'burrow', 'bottom', False, 'drag'),
    ('thunderfang_shark', '雷牙鯊', '🦈', 'epic', 11820, 18910, 30000, 200000, 5, '牙齒會放電，打獵時整片海都在發光。', 5220, 'roll', 'mid', True, 'strike'),
    ('griffin_fish', '獅鷲魚', '🦅', 'epic', 11050, 17680, 15000, 90000, 5, '有老鷹的爪子和獅子的尾巴，從不放過獵物。', 5230, 'dash', 'mid', True, 'strike'),
    ('nine_tailed_fox_fish', '九尾狐魚', '🦊', 'epic', 10270, 16430, 3000, 20000, 4, '會變成別的魚騙人，尾巴藏不起來。', 5240, 'ink', 'mid', True, 'strike'),
    ('sky_whale', '天空鯨', '🐋', 'legendary', 67900, 108600, 200000, 500000, 5, '白天睡在雲上，晚上才回到海裡喝水。', 5250, 'heavy', 'top', False, 'drag'),
    ('solar_dragon', '日曜金龍', '🌞', 'legendary', 75100, 120200, 50000, 300000, 5, '傳說太陽每天落海，就是回到牠的肚子裡。', 5260, 'jump', 'top', False, 'strike'),
    ('black_tortoise', '玄武', '🐢', 'legendary', 70100, 112200, 200000, 500000, 5, '守護北方的神獸，背上的殼比小島還大。', 5270, 'heavy', 'bottom', False, 'drag'),
    ('abyss_dragon_king', '海淵龍王', '🐲', 'legendary', 72900, 116600, 100000, 500000, 5, '住在海的最底層，打個呵欠就會起漩渦。', 5280, 'coil', 'bottom', False, 'strike'),
    ('leviathan', '利維坦', '🐉', 'legendary', 78600, 125800, 200000, 500000, 5, '傳說中的海中巨獸，一口能吞下整艘船。', 5290, 'roll', 'mid', True, 'strike'),
    ('star_eater_shark', '噬星鯊', '🌠', 'legendary', 64300, 102900, 80000, 400000, 5, '專吃掉進海裡的流星，肚子裡有一片夜空。', 5300, 'dash', 'mid', True, 'strike'),
)


def _set_spot_checks(fish: str, party: str) -> None:
    op.drop_constraint(op.f("ck_fish_types_spot"), "fish_types", type_="check")
    op.create_check_constraint(op.f("ck_fish_types_spot"), "fish_types", fish)
    op.drop_constraint(op.f("ck_fishing_parties_spot_valid"), "fishing_parties", type_="check")
    op.create_check_constraint(op.f("ck_fishing_parties_spot_valid"), "fishing_parties", party)


def upgrade() -> None:
    _set_spot_checks("spot BETWEEN 0 AND 4", "spot IN (2, 3, 4)")
    insert = sa.text(
        "INSERT INTO fish_types (code, name, emoji, rarity, min_price, max_price, min_weight_g, max_weight_g, "
        "difficulty, description, sort_order, active, spot, temper, layer, predator, bite) SELECT :code, :name, :emoji, :rarity, "
        ":pmin, :pmax, :wmin, :wmax, :diff, :desc, :sort, true, 4, :temper, :layer, :predator, :bite "
        "WHERE NOT EXISTS (SELECT 1 FROM fish_types WHERE code = :code OR name = :name)"
    )
    for code, name, emoji, rarity, pmin, pmax, wmin, wmax, diff, desc, sort, temper, layer, predator, bite in FISH:
        op.execute(insert.bindparams(code=code, name=name, emoji=emoji, rarity=rarity, pmin=pmin, pmax=pmax, wmin=wmin,
                                     wmax=wmax, diff=diff, desc=desc, sort=sort, temper=temper, layer=layer,
                                     predator=predator, bite=bite))


def downgrade() -> None:
    used = op.get_bind().execute(sa.text(
        "SELECT (SELECT count(*) FROM farm_fish x JOIN fish_types f ON f.code = x.fish_code WHERE f.spot = 4), "
        "(SELECT count(*) FROM fishing_sessions s JOIN fish_types f ON f.code = s.fish_code WHERE f.spot = 4), "
        "(SELECT count(*) FROM fishing_parties WHERE spot = 4)"
    )).one()
    if any(used):
        raise RuntimeError(
            f"不能降版到 0074：已經有玩家用過傳說海域（釣到的魚 {used[0]} 條、釣魚紀錄 {used[1]} 筆、組隊 {used[2]} 隊）。"
            "請先備份，並決定怎麼處理這些資料。"
        )
    op.execute(sa.text("DELETE FROM fish_types WHERE spot = 4"))
    _set_spot_checks("spot BETWEEN 0 AND 3", "spot IN (2, 3)")
