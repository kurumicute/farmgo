"""fishing deepening: fish habits and lures

Revision ID: 0064
Revises: 0063
Create Date: 2026-12-21

Go 版新增（使用者要求，設計見「釣魚深化_流程圖.md」第 12～19 節）：100 種魚照現實的習性標上 5 項，基礎釣法的玩法都看這些欄位。
- temper 個性（拉扯招式）：school 群游、burrow 鑽洞、dash 衝刺、jump 跳躍、roll 翻滾、coil 纏繞、heavy 笨重、ink 噴墨。
- layer 水層：top 上層、mid 中層、bottom 底層（浮釣、底釣的魚種權重）。
- predator 掠食魚（路亞的魚種權重）。
- bite 咬法：strike 猛咬、nibble 試探、wary 很警戒、drag 慢慢拖走（浮標判讀）。
- tide 潮汐（只有海岸的魚）：rising 漲潮、falling 退潮、NULL 不受影響。
- 新增 2 種假餌（放在魚餌分類；可以重複使用，只有斷線、魚逃走時會掉 1 個）：路亞假餌（小溪、海岸）、鐵板假餌（外海、深海）。
和 0063 分開：出問題時可以只退回這一版，魚和價格不受影響。

降版：刪除 5 個習性欄位；假餌只刪除沒有玩家持有的。
"""

import json

import sqlalchemy as sa
from alembic import op

revision = "0064"
down_revision = "0063"
branch_labels = None
depends_on = None

# code, 個性, 水層, 掠食, 咬法, 潮汐
HABITS = (
    ('pale_chub', 'school', 'top', False, 'nibble', None),
    ('loach', 'burrow', 'bottom', False, 'nibble', None),
    ('crucian_carp', 'school', 'mid', False, 'wary', None),
    ('tilapia', 'school', 'mid', False, 'nibble', None),
    ('common_carp', 'heavy', 'bottom', False, 'drag', None),
    ('goby', 'burrow', 'bottom', False, 'nibble', None),
    ('pond_smelt', 'school', 'mid', False, 'nibble', None),
    ('bluegill', 'school', 'mid', True, 'strike', None),
    ('snakehead', 'burrow', 'top', True, 'strike', None),
    ('sweetfish', 'jump', 'top', False, 'nibble', None),
    ('rainbow_trout', 'jump', 'mid', True, 'strike', None),
    ('catfish', 'burrow', 'bottom', True, 'drag', None),
    ('eel', 'coil', 'bottom', True, 'strike', None),
    ('dawn_trout', 'jump', 'mid', True, 'strike', None),
    ('snow_icefish', 'school', 'mid', False, 'nibble', None),
    ('salmon', 'jump', 'mid', True, 'strike', None),
    ('arowana', 'jump', 'top', True, 'strike', None),
    ('maple_salmon', 'jump', 'mid', True, 'strike', None),
    ('formosan_salmon', 'jump', 'mid', True, 'strike', None),
    ('golden_koi', 'heavy', 'mid', False, 'drag', None),
    ('dragon_king_carp', 'heavy', 'bottom', False, 'drag', None),
    ('spring_koi', 'heavy', 'mid', False, 'drag', None),
    ('taiwan_shoveljaw_carp', 'school', 'bottom', False, 'nibble', None),
    ('hooksnout_chub', 'school', 'top', True, 'strike', None),
    ('taiwan_barbel', 'burrow', 'bottom', False, 'nibble', None),
    ('chinese_perch', 'burrow', 'bottom', True, 'strike', None),
    ('largemouth_bass', 'jump', 'mid', True, 'strike', None),
    ('sturgeon', 'heavy', 'bottom', False, 'drag', None),
    ('redtail_catfish', 'burrow', 'bottom', True, 'strike', None),
    ('arapaima', 'heavy', 'top', True, 'strike', None),
    ('milkfish', 'school', 'top', False, 'nibble', None),
    ('mullet', 'jump', 'top', False, 'nibble', None),
    ('sardine', 'school', 'top', False, 'nibble', None),
    ('horse_mackerel', 'school', 'mid', True, 'strike', None),
    ('largehead_hairtail', 'coil', 'mid', True, 'strike', None),
    ('sand_whiting', 'school', 'bottom', False, 'nibble', 'falling'),
    ('swordtip_squid', 'ink', 'mid', True, 'strike', None),
    ('sea_bass', 'jump', 'mid', True, 'strike', 'rising'),
    ('mackerel', 'dash', 'top', True, 'strike', None),
    ('flounder', 'burrow', 'bottom', True, 'strike', 'falling'),
    ('yellowfin_seabream', 'burrow', 'bottom', False, 'wary', 'rising'),
    ('black_seabream', 'burrow', 'bottom', False, 'wary', 'rising'),
    ('amberjack', 'dash', 'mid', True, 'strike', 'rising'),
    ('red_seabream', 'dash', 'bottom', False, 'wary', 'rising'),
    ('scorpionfish', 'burrow', 'bottom', True, 'strike', 'falling'),
    ('silver_pomfret', 'school', 'mid', False, 'nibble', None),
    ('octopus', 'burrow', 'bottom', True, 'strike', 'falling'),
    ('narrow_barred_spanish_mackerel', 'dash', 'mid', True, 'strike', 'rising'),
    ('giant_trevally', 'dash', 'mid', True, 'strike', 'rising'),
    ('lionfish', 'burrow', 'mid', True, 'strike', None),
    ('grouper', 'burrow', 'bottom', True, 'strike', 'rising'),
    ('napoleon_fish', 'heavy', 'mid', False, 'nibble', None),
    ('rainbow_wrasse', 'burrow', 'mid', False, 'nibble', None),
    ('leopard_coral_grouper', 'burrow', 'bottom', True, 'strike', None),
    ('giant_grouper', 'heavy', 'bottom', True, 'strike', None),
    ('chinese_bahaba', 'heavy', 'bottom', True, 'strike', 'rising'),
    ('rainbow_coral_king', 'burrow', 'mid', False, 'nibble', None),
    ('pacific_saury', 'school', 'top', False, 'nibble', None),
    ('flying_fish', 'jump', 'top', False, 'nibble', None),
    ('skipjack_tuna', 'dash', 'top', True, 'strike', None),
    ('bullet_tuna', 'dash', 'top', True, 'strike', None),
    ('albacore_tuna', 'dash', 'mid', True, 'strike', None),
    ('bigeye_tuna', 'dash', 'bottom', True, 'strike', None),
    ('blue_shark', 'roll', 'top', True, 'strike', None),
    ('mahi_mahi', 'jump', 'top', True, 'strike', None),
    ('yellowfin_tuna', 'dash', 'mid', True, 'strike', None),
    ('swordfish', 'jump', 'mid', True, 'strike', None),
    ('firefly_squid', 'ink', 'top', False, 'nibble', None),
    ('rosy_seabass', 'burrow', 'bottom', True, 'strike', None),
    ('indo_pacific_sailfish', 'jump', 'top', True, 'strike', None),
    ('ocean_sunfish', 'heavy', 'top', False, 'drag', None),
    ('hammerhead_shark', 'roll', 'mid', True, 'strike', None),
    ('striped_marlin', 'jump', 'mid', True, 'strike', None),
    ('moon_ray', 'burrow', 'bottom', False, 'nibble', None),
    ('pacific_bluefin_tuna', 'dash', 'mid', True, 'strike', None),
    ('whale_shark', 'heavy', 'top', False, 'drag', None),
    ('black_marlin', 'jump', 'top', True, 'strike', None),
    ('silver_hatchetfish', 'school', 'mid', False, 'nibble', None),
    ('blobfish', 'heavy', 'bottom', False, 'drag', None),
    ('grenadier', 'school', 'bottom', False, 'nibble', None),
    ('deep_sea_lizardfish', 'burrow', 'bottom', True, 'strike', None),
    ('viperfish', 'dash', 'mid', True, 'strike', None),
    ('gulper_eel', 'coil', 'mid', True, 'strike', None),
    ('orange_roughy', 'school', 'bottom', False, 'nibble', None),
    ('silver_chimaera', 'roll', 'bottom', False, 'nibble', None),
    ('anglerfish', 'burrow', 'bottom', True, 'strike', None),
    ('lanternfish', 'school', 'mid', False, 'nibble', None),
    ('frilled_shark', 'coil', 'bottom', True, 'strike', None),
    ('sixgill_shark', 'roll', 'bottom', True, 'strike', None),
    ('vampire_squid', 'ink', 'mid', False, 'nibble', None),
    ('fangtooth_fish', 'dash', 'mid', True, 'strike', None),
    ('oarfish', 'coil', 'mid', False, 'nibble', None),
    ('coelacanth', 'burrow', 'bottom', True, 'strike', None),
    ('midnight_angler', 'burrow', 'bottom', True, 'strike', None),
    ('ghost_shark', 'roll', 'bottom', False, 'nibble', None),
    ('frost_dragon_fish', 'coil', 'mid', True, 'strike', None),
    ('giant_squid', 'ink', 'mid', True, 'strike', None),
    ('greenland_shark', 'heavy', 'bottom', True, 'drag', None),
    ('abyssal_maw', 'heavy', 'mid', True, 'strike', None),
    ('dragon_palace_messenger', 'coil', 'mid', False, 'nibble', None),
)

NO_EFFECT = {"rare_bp": 0, "epic_bp": 0, "legendary_bp": 0}
# code, 名稱, emoji, 價格, 需要等級, 說明, 效果, 排序
LURES = (
    ("lure_minnow", "路亞假餌", "🐟", 300, 10, "塗成小魚樣子的假餌：選「🎣 路亞」釣法時使用，不會用掉，斷線或魚逃走才會掉 1 個（小溪、海岸）。",
     dict(NO_EFFECT, bite_speed_pct=0), 160),
    ("lure_jig", "鐵板假餌", "🪝", 3000, 12, "沉得很快的金屬假餌：出航到外海、深海用路亞時要裝這個，斷線或魚逃走才會掉 1 個。",
     dict(NO_EFFECT, bite_speed_pct=0), 170),
)


# 出航改成看釣點（2026-12-21 第 2 批）：深海誘餌、龍涎香餌的說明改寫；管理網站改過的說明不動
BAIT_DESC = (
    ("deep_sea_bait", "深海魚才會咬的誘餌：黃鰭鮪、旗魚、月光魟要用它（或龍涎香餌）。",
     "出航到外海、深海一定要裝的誘餌（龍涎香餌、鐵板假餌也可以）。"),
    ("dragon_bait", "傳說中的頂級香餌：腔棘魚、龍王鯉只吃它，深海魚也愛吃。",
     "傳說中的頂級香餌：龍王鯉、春神錦鯉、腔棘魚、霜龍魚、龍宮使者只吃它，也可以用來出航。"),
)
DESC_SQL = "UPDATE fishing_gear SET description = :new WHERE code = :code AND description = :old"


def upgrade() -> None:
    op.add_column("fish_types", sa.Column("temper", sa.String(16), nullable=False, server_default="school"))
    op.add_column("fish_types", sa.Column("layer", sa.String(8), nullable=False, server_default="mid"))
    op.add_column("fish_types", sa.Column("predator", sa.Boolean(), nullable=False, server_default=sa.false()))
    op.add_column("fish_types", sa.Column("bite", sa.String(8), nullable=False, server_default="nibble"))
    op.add_column("fish_types", sa.Column("tide", sa.String(8), nullable=True))
    op.create_check_constraint(op.f("ck_fish_types_temper"), "fish_types",
                               "temper IN ('school', 'burrow', 'dash', 'jump', 'roll', 'coil', 'heavy', 'ink')")
    op.create_check_constraint(op.f("ck_fish_types_layer"), "fish_types", "layer IN ('top', 'mid', 'bottom')")
    op.create_check_constraint(op.f("ck_fish_types_bite"), "fish_types", "bite IN ('strike', 'nibble', 'wary', 'drag')")
    op.create_check_constraint(op.f("ck_fish_types_tide"), "fish_types", "tide IS NULL OR tide IN ('rising', 'falling')")
    update = sa.text("UPDATE fish_types SET temper = :temper, layer = :layer, predator = :predator, bite = :bite, "
                     "tide = :tide WHERE code = :code")
    for code, temper, layer, predator, bite, tide in HABITS:
        op.execute(update.bindparams(code=code, temper=temper, layer=layer, predator=predator, bite=bite, tide=tide))
    gear = sa.text(
        "INSERT INTO fishing_gear (code, kind, name, emoji, price, required_level, description, effects, "
        "sort_order, active) SELECT :code, 'bait', :name, :emoji, :price, :level, :desc, CAST(:effects AS json), "
        ":sort, true WHERE NOT EXISTS (SELECT 1 FROM fishing_gear WHERE code = :code OR name = :name)"
    )
    for code, name, emoji, price, level, desc, effects, sort in LURES:
        op.execute(gear.bindparams(code=code, name=name, emoji=emoji, price=price, level=level, desc=desc,
                                   effects=json.dumps(effects), sort=sort))
    for code, old, new in BAIT_DESC:
        op.execute(sa.text(DESC_SQL).bindparams(code=code, old=old, new=new))


def downgrade() -> None:
    for code, old, new in BAIT_DESC:
        op.execute(sa.text(DESC_SQL).bindparams(code=code, old=new, new=old))
    op.execute(sa.text(
        "DELETE FROM fishing_gear g WHERE g.code = ANY(:codes) "
        "AND NOT EXISTS (SELECT 1 FROM farm_fishing_gear x WHERE x.gear_code = g.code)"
    ).bindparams(codes=[x[0] for x in LURES]))
    for name in ("tide", "bite", "layer", "temper"):
        op.drop_constraint(op.f(f"ck_fish_types_{name}"), "fish_types", type_="check")
    for name in ("tide", "bite", "predator", "layer", "temper"):
        op.drop_column("fish_types", name)
