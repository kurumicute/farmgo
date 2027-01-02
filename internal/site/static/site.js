// 介紹網站：填入邀請連結與即時統計。一律用 textContent，不使用 innerHTML。
(function () {
  "use strict";
  const $ = (id) => document.getElementById(id);
  const num = new Intl.NumberFormat("zh-TW");
  const time = new Intl.DateTimeFormat("zh-TW", { dateStyle: "short", timeStyle: "short", timeZone: "Asia/Taipei" });

  // 語言切換：標出目前的語言
  const pageLang = document.documentElement.lang === "en" ? "en" : "zh-Hant";
  document.querySelectorAll(".lang-switch a[hreflang]").forEach((a) => {
    if (a.getAttribute("hreflang") === pageLang) a.setAttribute("aria-current", "true");
  });

  function setText(id, value) {
    const node = $(id);
    if (node) node.textContent = value;
  }

  async function loadInfo() {
    try {
      const res = await fetch("/api/info", { headers: { Accept: "application/json" }, cache: "no-store" });
      if (!res.ok) return;
      const info = await res.json();
      setText("site-name", info.name);
      setText("footer-name", info.name);
      document.title = `${info.name} ✦ Discord 農場與音樂機器人`;
      if (info.invite_url) {
        for (const id of ["invite-btn", "invite-link", "invite-top"]) {
          const a = $(id);
          a.href = info.invite_url;
          a.target = "_blank";
          a.rel = "noopener";
        }
      }
      if (info.music_invite_url) {
        const a = $("music-invite-btn");
        a.href = info.music_invite_url;
        a.target = "_blank";
        a.rel = "noopener";
        a.hidden = false;
      }
      if (info.music) renderMusicInfo(info.music);
      if (info.support_url) {
        for (const id of ["support-btn", "support-link"]) {
          const a = $(id);
          a.href = info.support_url;
          a.target = "_blank";
          a.rel = "noopener";
          a.hidden = false;
        }
      } else {
        $("support-link").parentElement.hidden = true;
      }
    } catch (err) {
      // 網路錯誤時保留預設連結
    }
  }

  // ---------- 音樂設定（前綴指令是否開啟、歌單上限、閒置時間、預設音量） ----------
  function renderMusicInfo(m) {
    setText("m-playlist", num.format(m.playlist_limit));
    setText("m-idle", String(m.idle_minutes));
    setText("m-volume", String(m.default_volume_pct));
    const note = $("m-prefix-note");
    if (m.prefix_commands) {
      note.replaceChildren(
        document.createTextNode("所有音樂指令都可以用斜線 "), code("/"),
        document.createTextNode(" 或前綴 "), code(m.prefix),
        document.createTextNode(" 開頭（例如 "), code(`${m.prefix}p 歌名`),
        document.createTextNode("）；各伺服器可以用 /prefix 改前綴。"),
      );
      document.querySelectorAll("td.m-alias[data-alias]").forEach((td) => {
        td.replaceChildren(code(`${m.prefix}${td.dataset.alias}`));
      });
    } else {
      // 前綴指令未開啟時隱藏簡寫欄，避免玩家輸入沒有作用的指令
      document.querySelectorAll(".m-alias").forEach((n) => { n.hidden = true; });
    }
  }

  function code(text) {
    const c = document.createElement("code");
    c.textContent = text;
    return c;
  }

  // ---------- 操作手冊：數值即時讀自遊戲設定；讀取失敗時保留頁面上的預設值並標示 ----------
  function duration(seconds) {
    const h = Math.floor(seconds / 3600);
    const m = Math.floor((seconds % 3600) / 60);
    if (h && m) return `${h} 小時 ${m} 分鐘`;
    if (h) return `${h} 小時`;
    if (m) return `${m} 分鐘`;
    return `${seconds} 秒`;
  }

  const mul = (v) => `×${Number(v.toFixed(2))}`;
  const pct = (v) => `${Number(v.toFixed(2))}%`;

  function fillRows(id, rows) {
    const body = $(id);
    if (!body) return;
    body.replaceChildren(...rows.map((cells) => {
      const tr = document.createElement("tr");
      for (const cell of cells) {
        const td = document.createElement("td");
        if (cell instanceof Node) td.appendChild(cell); else td.textContent = String(cell);
        tr.appendChild(td);
      }
      return tr;
    }));
  }

  // fillList 換掉清單的每一項（純文字）。
  function fillList(id, items) {
    const list = $(id);
    if (!list) return;
    list.replaceChildren(...items.map((text) => {
      const li = document.createElement("li");
      li.textContent = text;
      return li;
    }));
  }

  function statusTag(active) {
    const span = document.createElement("span");
    span.className = active ? "tag tag-on" : "tag";
    span.textContent = active ? "進行中" : "未在時段內";
    return span;
  }

  function liList(id, texts) {
    const node = $(id);
    if (!node) return;
    node.replaceChildren(...texts.map((t) => { const li = document.createElement("li"); li.textContent = t; return li; }));
  }

  // 每個欄位一個渲染函式；needs 的欄位都讀到後才執行（同一部分可能分好幾次讀到）
  function renderStart(g) {
    const s = g.start;
    setText("g-start", `${num.format(s.gold)} 金幣、${s.plots} 格農田、倉庫 ${s.warehouse} 格`);
    if (s.rename_cost != null) {
      setText("g-rename", renameText(s));
      setText("g-rename-quick", renameText(s));
    }
    setText("g-wither", duration(s.wither_minutes * 60));
    const landLate = s.max_plots > 16 && s.land_base ? ` → 第 17 格起是第二塊農田：${num.format(s.land_base)} 起每格 ×${s.land_growth_pct / 100}` : "";
    setText("g-upgrade", `每次農田 +${s.upgrade_plots} 格：${s.upgrade_prices.map((p) => num.format(p)).join(" → ")} 金幣${landLate}（最多 ${s.max_plots} 格）`);
    setText("g-steal-max", String(s.steal_max));
    if (s.steal_plots_per_day) setText("g-steal-day", String(s.steal_plots_per_day));
    if (s.steal_attempts_per_day) setText("g-steal-tries", String(s.steal_attempts_per_day));
    if (s.steal_thieves_per_day) setText("g-steal-thieves", String(s.steal_thieves_per_day));
    setText("g-transfer", `${s.transfer_cooldown_days} 天`);
    setText("g-craft-max", String(s.craft_max));
    setText("g-wh-price", `${num.format(s.warehouse_prices[0])} 起`);
    const whLate = s.warehouse_late_base && s.warehouse_max > 300 ? ` → 300 格後 ${num.format(s.warehouse_late_base)} 起每次 ×${s.warehouse_late_growth_pct / 100}` : "";
    setText("g-wh-desc", `每次 +${s.warehouse_step} 格：${s.warehouse_prices.map((p) => num.format(p)).join(" → ")}${whLate}，最大 ${s.warehouse_max} 格`);
    if (s.material_bag_capacity) setText("g-seed-bag", num.format(s.material_bag_capacity));
  }

  function renderBarn(g) {
    const barn = g.buildings.find((b) => b.code === "barn");
    if (barn) setText("g-barn", `${num.format(barn.price)} 金幣，每座 ${g.start.barn_slots} 個欄位，最多 ${barn.max} 座`);
  }

  function renderCrops(g) {
    fillRows("g-crops", g.crops.length
      ? g.crops.map((c) => [c.name, c.shop_buyable ? num.format(c.seed_price) : "不販售（探索／培育）",
        duration(c.grow_seconds), `×${c.harvest_quantity}`, num.format(c.sell_price), c.variant_name,
        c.season_text ? `${c.season_text}${c.in_season ? "（現在可種）" : ""}` : "四季"])
      : [["目前沒有開放種植的作物", "", "", "", "", "", ""]]);
  }

  function renderSeasons(g) {
    const se = g.seasons;
    setText("g-season-now", `現在是${se.current}季`);
    if (se.order) setText("g-season-months", se.order.join(" → "));
    if (se.rotation_days != null) setText("g-season-days", String(se.rotation_days));
    if (se.next_text) setText("g-season-next", `（${se.next_text}）`);
    if (se.off_season_sell_pct != null) {
      setText("g-offseason", String(se.off_season_sell_pct));
      setText("g-offseason-sell", String(se.off_season_sell_pct));
    }
  }

  function renderQualities(g) {
    fillRows("g-qualities", g.qualities.map((q) => [q.name, pct(q.chance_pct), mul(q.price_mul)]));
    setText("g-level-note", `農場每升 1 級，有 ${pct(g.level_bonus_pct)} 機率從普通升到較高品質（最多 ${pct(g.level_bonus_max_pct)}）。`);
  }

  function secondFieldNote(g) {
    const names = g.defenses.filter((d) => d.second_field).map((d) => d.name).join("、");
    return names ? `${names}要先有第二塊農田，只守第二塊農田。` : "";
  }

  function defenseRange(d) { // 第二塊農田的設施（2026-12-24）只守第二塊
    if (d.second_field) return d.range === null ? "整塊第二塊農田" : `第二塊農田連續 ${d.range} 格（可調整）`;
    return d.range === null ? "全部農田" : `連續 ${d.range} 格（可調整）`;
  }

  function renderDefenses(g) {
    fillRows("g-defenses", g.defenses.map((d) => [d.name, num.format(d.price), String(d.max), `${d.chance_pct}%`,
      defenseRange(d)]));
    setText("g-defense-note", `判定順序：${g.defenses.map((d) => d.name).join(" → ")}，整體阻止機率最高 ${g.start.max_block_pct}%。`
      + secondFieldNote(g)
      + `「📍 調整守護範圍」輸入起始農田編號；「🔦 巡查」消耗 1 張巡查券，可以看到近 ${g.start.patrol_days} 天是誰來偷。`);
  }

  // 加工：排隊上限、可以當原料的突變（Go 版新增）
  function renderCraft(g) {
    const c = g.craft;
    setText("g-craft-queue", String(c.queue_max));
    if (c.mutations.length) setText("g-craft-mutations", c.mutations.join("、"));
  }

  // 群組共同任務與競賽的種類
  function renderGroups(g) {
    const gr = g.groups;
    fillRows("g-quests", gr.quests.map((q) => [q.name, q.metrics.join("或")]));
    fillRows("g-competitions", gr.competitions.map((c) => [c.name, c.scoring]));
    setText("g-quest-rewards", gr.quest_rewards.join("、"));
    setText("g-quest-modes", gr.quest_reward_modes.join("；"));
    setText("g-comp-ranks", String(gr.competition_reward_ranks));
    setText("g-event-days", String(gr.max_days));
  }

  const RENDERERS = [
    [["start"], renderStart],
    [["start", "buildings"], renderBarn],
    [["crops"], renderCrops],
    [["seasons"], renderSeasons],
    [["qualities", "level_bonus_pct", "level_bonus_max_pct"], renderQualities],
    [["mutations"], (g) => fillRows("g-mutations", g.mutations.map((m) => [m.name, pct(m.chance_pct), m.effect]))],
    [["items"], (g) => fillRows("g-items", g.items.map((i) => [i.name, num.format(i.price), i.description]))],
    [["animals"], (g) => fillRows("g-animals", g.animals.length
      ? g.animals.map((a) => [a.name, num.format(a.price), num.format(a.feed_cost), duration(a.cycle_seconds),
        `${a.product_name} ×${a.product_quantity}（${num.format(a.product_price)} / 個）`])
      : [["目前沒有開放購買的動物", "", "", "", ""]])],
    [["recipes"], (g) => fillRows("g-recipes", g.recipes.map((r) => [r.name, `${r.building}（${num.format(r.building_price)}）`,
      r.inputs.map((i) => `${i.name} ×${i.quantity}`).join("、"), duration(r.seconds), num.format(r.sell_price)]))],
    [["craft"], renderCraft],
    [["start", "defenses"], renderDefenses],
    [["exploration"], (g) => renderExploration(g.exploration)],
    [["events"], (g) => fillRows("g-events", g.events.length
      ? g.events.map((e) => [e.name, e.effects_text, e.schedule_text, statusTag(e.active_now)])
      : [["目前沒有排定的活動", "", "", ""]])],
    [["groups"], renderGroups],
    [["rankings"], (g) => renderRankings(g.rankings)],
    [["world_boss"], (g) => renderWorldBoss(g.world_boss)],
    [["progress"], (g) => renderProgress(g.progress)],
    [["special_shop"], (g) => renderSpecialShop(g.special_shop)],
    // 庭院擺設的等級、價格與名稱（2026-11-16 起由程式的目錄帶入）
    [["decor"], (g) => setText("g-decor-tiers", g.decor.map((t) => `${t.emoji} ${t.name} ${num.format(t.price)}（${t.items.join("、")}）`)
      .join("、") + "。")],
    [["pets"], (g) => renderPets(g.pets)],
    [["mushroom"], (g) => renderMushroom(g.mushroom)],
    [["seedlab"], (g) => renderSeedLab(g.seedlab)],
    [["ruins"], (g) => renderRuins(g.ruins)],
    [["news"], (g) => renderNews(g.news)],
    [["fishing"], (g) => renderFishing(g.fishing)],
    [["pond"], (g) => renderPond(g.pond)],
    [["town"], (g) => renderTown(g.town)],
    [["engage"], (g) => renderEngage(g.engage)],
    [["cards"], (g) => renderCards(g.cards)],
  ];

  const guideData = {};

  // 合併新讀到的欄位，執行用到這些欄位、而且需要的欄位都已讀到的渲染函式
  function applyGuide(data) {
    const fresh = Object.keys(data).filter((k) => k !== "cached_seconds");
    Object.assign(guideData, data);
    for (const [needs, fn] of RENDERERS) {
      if (needs.some((k) => fresh.includes(k)) && needs.every((k) => k in guideData)) fn(guideData);
    }
  }


  // 地下菇房：開放等級、生長時間、養分對應的作物與菇、木屑的稀有機率與各區域帶回的木屑（管理網站可調整）
  function renderMushroom(m) {
    setText("g-cellar-level", `Lv.${m.unlock_level}`);
    setText("c-cellar-level", `Lv.${m.unlock_level}`);
    setText("g-cellar-beds", String(m.beds));
    setText("g-cellar-grow", duration(m.grow_seconds));
    setText("g-cellar-yield", String(m.yield_per_bed));
    setText("g-cellar-max-sawdust", String(m.max_sawdust));
    fillRows("g-cellar-nutrients", m.nutrients.map((n) => [n.name,
      `${n.crops.length ? n.crops.join("、") : "（無）"}${n.default ? "（沒有作物時也算）" : ""}`,
      `${n.common}（${num.format(n.common_price)}）`, `✨ ${n.rare}（${num.format(n.rare_price)}）`]));
    fillRows("g-cellar-rare", m.rare.map((r) => [`${r.sawdust} 個`,
      r.guaranteed ? `保證 ${r.guaranteed} 朵稀有，其餘 ${r.pct}%` : `${r.pct}%`]));
    fillRows("g-cellar-sawdust", m.sawdust_drop.map((d) => [d.area, d.max ? `${d.min}–${d.max} 個` : "不會帶回"]));
  }

  // 種子實驗室：只介紹規則，不列出雜交組合與雜交作物
  function renderSeedLab(l) {
    const mins = (m) => (m % 60 === 0 ? `${m / 60} 小時` : duration(m * 60));
    setText("g-lab-level", `Lv.${l.unlock_level}`);
    setText("c-lab-level", `Lv.${l.unlock_level}`);
    setText("g-lab-gold", num.format(l.build_gold));
    setText("g-lab-fee-mul", String(l.identify_multiplier));
    setText("g-lab-fee-min", num.format(l.identify_min));
    setText("g-lab-capacity", String(l.capacity));
    setText("g-lab-time", l.min_minutes === l.max_minutes ? mins(l.min_minutes) : `${mins(l.min_minutes)}–${mins(l.max_minutes)}`);
    setText("g-lab-hybrids", String(l.hybrid_count));
    setText("g-lab-resin", String(l.resin_pct));
    setText("g-lab-herb", String(l.herb_pct));
    setText("g-lab-catalyst", String(l.catalyst_pct));
    setText("g-lab-mutate-crystal", String(l.mutate_crystal));
    setText("g-lab-mutate-time", mins(l.mutate_minutes));
    setText("g-lab-mutate-base", String(l.mutate_base_pct));
    setText("g-lab-mutate-level", String(l.mutate_level_pct));
    setText("g-lab-mutate-max", String(l.mutate_max_pct));
    if (l.variant_express_pct != null) {
      setText("g-lab-express-variant", String(l.variant_express_pct));
      setText("g-lab-express-glow", String(l.glow_express_pct));
    }
    setText("g-lab-inherit", String(l.inherit_pct));
    setText("g-lab-share-send", String(l.share_send));
    setText("g-lab-share-receive", String(l.share_receive));
    setText("g-lab-slots", String(l.max_slots));
    if (l.gene_up_pct != null) {
      setText("g-lab-gene-up", String(l.gene_up_pct));
      setText("g-lab-gene-down", String(l.gene_down_pct));
      setText("g-lab-inherit-mut", String(l.inherit_mutation_pct));
      setText("g-lab-hybrid-mul", String(l.hybrid_price_mul));
      setText("g-lab-inherit-2", String(l.inherit_pct));
      if (l.dominant_pct != null) {
        setText("g-lab-dominant", String(l.dominant_pct));
        setText("g-lab-clone-herb", String(l.clone_herb));
        if (l.clone_grow_pct != null) {
          setText("g-lab-clone-grow-pct", String(l.clone_grow_pct));
          setText("g-lab-clone-min", mins(l.clone_min_minutes));
          setText("g-lab-clone-max-time", mins(l.clone_max_minutes));
        }
        setText("g-lab-clone-fee-pct", String(l.clone_fee_pct));
        setText("g-lab-clone-fee-pct2", String(l.clone_fee_pct));
        setText("g-lab-clone-fee-example", num.format(Math.ceil((300 * 3 * l.clone_fee_pct) / 100)));
        if (l.clone_two_pct != null) {
          setText("g-lab-clone-two", String(l.clone_two_pct));
          setText("g-lab-clone-three", String(l.clone_three_pct));
          setText("g-lab-clone-herb-two", String(l.clone_herb_two_pct));
          setText("g-lab-clone-herb-three", String(l.clone_herb_three_pct));
          setText("g-lab-clone-max", String(l.clone_max_batches));
          if (l.clone_mutation_pct != null) setText("g-lab-clone-mut", String(l.clone_mutation_pct));
        if (l.library_step != null) {
          setText("g-lab-lib-step", String(l.library_step));
          setText("g-lab-lib-prices", l.library_prices.length ? l.library_prices.map((p) => num.format(p)).join(" → ") : "目前沒有開放");
          setText("g-lab-slot-prices", l.extra_slot_prices.length ? l.extra_slot_prices.map((p) => num.format(p)).join(" → ") : "目前沒有開放");
          setText("g-hourglass-cut", String(l.hourglass_cut_pct));
        }
        }
      }
      if (l.rare_seeds && l.rare_seeds.length) setText("g-lab-rare-seeds", l.rare_seeds.join("、"));
      fillRows("g-lab-levels", [
        ["研究經驗", `鑑定 +${l.exp.identify}、雜交成功 +${l.exp.cross}、雜交失敗 +${l.exp.cross_fail}、突變研究 +${l.exp.mutate}` +
          (l.exp.clone != null ? `、育苗 +${l.exp.clone}` : "")],
        ["Lv.1", "1 個研究槽"],
        [`Lv.2（累積 ${num.format(l.level_exp[0])} 經驗）`, "2 個研究槽"],
        [`Lv.3（累積 ${num.format(l.level_exp[1])} 經驗）`, "3 個研究槽"],
      ]);
    }
    fillRows("g-lab-genes", [["⏱️ 生長", `生長時間 -${l.growth_pct}%`], ["🧺 產量", `收成數量 +${l.yield_pct}%（無條件進位）`],
      ["⭐ 品質", `品質加成 +${l.quality_pct}%`], ["🧬 突變", `突變機率 +${l.mutation_pct}%`]]);
    fillRows("g-lab-mutations", l.lab_mutations.map((m) => [m.name, m.effect]));
  }

  // 寵物：領養與升級價格、每級加成（固定規則）
  function renderPets(p) {
    setText("g-pet-buy", num.format(p.buy_price));
    setText("g-pet-ladder", p.upgrade_prices.map((v) => num.format(v)).join(" → "));
    setText("g-pet-base", String(p.base_pct));
    setText("g-pet-pct", String(p.pct_per_level));
    setText("g-pet-max", String(p.max_level));
    setText("g-pet-maxpct", String(p.max_pct));
    // 2026-11-22 每種寵物分開設定：效果後面附這種寵物的 X 範圍與領養價格
    fillRows("g-pets", p.pets.map((x) => [x.name, x.role, x.max_pct == null ? x.effect
      : `${x.effect}（X：Lv0 ${x.base_pct}% → Lv${x.max_level} ${x.max_pct}%；領養 ${num.format(x.buy_price)} 金幣）`]));
    // 貓咪表格的表頭（Lv0～最高級）與舉例都依目前設定
    const head = $("g-cat-head");
    if (head) {
      const ths = ["作物"];
      for (let lv = 0; lv <= p.max_level; lv++) ths.push(`Lv${lv}（+${p.base_pct + p.pct_per_level * lv}%）`);
      head.replaceChildren(...ths.map((t) => { const th = document.createElement("th"); th.textContent = t; return th; }));
    }
    const ex = (p.cat_odds || [])[0];
    if (ex) {
      const extra = (ex.quantity * p.max_pct) / 100;
      setText("g-cat-example", `例如${ex.name}每格 ${ex.quantity} 個、滿級 +${p.max_pct}% = ${Number(extra.toFixed(2))} 個 → 滿級時${ex.levels[ex.levels.length - 1]}。`);
    }
    if (p.cat_odds) {
      fillRows("g-cat-odds", p.cat_odds.length
        ? p.cat_odds.map((c) => [`${c.name}（每格 ${c.quantity} 個）`, ...c.levels])
        : [["目前沒有開放種植的作物", ...Array(p.max_level + 1).fill("")]]);
    }
  }

  // 特賣與升級：溫室價格、本週特賣（所有玩家相同）、稱號商店
  function renderSpecialShop(sp) {
    setText("g-gh-max", String(sp.greenhouse.prices.length));
    setText("g-gh-pct", String(sp.greenhouse.per_level));
    setText("g-gh-prices", sp.greenhouse.prices.map((p) => num.format(p)).join(" → "));
    const w = sp.weekly;
    if (w.normal_deals != null) {
      const left = 100 - w.normal_discount_pct; // 打折後剩幾成：70 → 7 折、85 → 85 折
      setText("g-weekly-deals", String(w.normal_deals));
      setText("g-weekly-discount", `${left % 10 === 0 ? left / 10 : left} 折`);
      setText("g-weekly-normal-limit", num.format(w.normal_limit));
      setText("g-weekly-rare-limit", num.format(w.rare_limit));
    }
    fillRows("g-weekly", w.offers.length
      ? w.offers.map((o) => [`${o.rare ? "🌟 " : "🌰 "}${o.name}`, num.format(o.price),
        o.rare ? "平常不販售" : num.format(o.original_price), `${o.limit} 顆`])
      : [["本週沒有特賣", "", "", ""]]);
    const ends = new Date(w.ends_at);
    setText("g-weekly-note", `本週特賣到 ${ends.toLocaleString("zh-TW", { dateStyle: "medium", timeStyle: "short" })} 為止，之後換新商品。`);
    fillRows("g-title-shop", sp.titles.map((t) => [`🎖️ ${t.title}${t.end ? `（限定，販售到 ${t.end}）` : ""}`, num.format(t.price)]));
  }

  // 每日簽到、成就與圖鑑（固定規則，沒有玩家資料）
  function renderProgress(p) {
    fillRows("g-checkin", p.checkin.map((c) => [`第 ${c.day} 天`, c.reward]));
    setText("g-checkin-days", String(p.checkin.length));
    setText("g-checkin-days-2", String(p.checkin.length));
    fillRows("g-achievements", p.achievements.map((a) => [a.category, a.name, a.description, a.reward]));
    setText("g-codex-cats", p.codex.join("、"));
    setText("c-achievements", String(p.achievements.length));
  }

  // 世界 Boss：補給、指定物品、積分規則與預設獎勵（只有規則，沒有任何伺服器或玩家資料）
  function renderWorldBoss(b) {
    // 本場全服 Boss 的即時狀態（HP 依時間推算；手冊資料每分鐘更新一次）
    const c = b.current;
    const when = (iso) => new Date(iso).toLocaleString("zh-TW", { timeZone: "Asia/Taipei", month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" });
    if (c) {
      const time = c.state === "scheduled" ? `${when(c.starts_at)} 開始` : `${when(c.ends_at)} 結束`;
      setText("g-boss-now", `目前全服世界 Boss：${c.name}｜${c.state_label}｜HP ${num.format(c.hp)} / ${num.format(c.max_hp)}`
        + `（${c.hp_pct}%）｜${time}｜參與 ${num.format(c.participants)} 人`);
    } else {
      setText("g-boss-now", "目前沒有全服世界 Boss 活動，請看下表的固定出現時間。");
    }
    const src = b.source || {};
    setText("g-boss-source", src.kind === "default"
      ? "目前沒有全服活動或排程，表格為預設值；伺服器自己的活動由管理員設定，實際內容以 Discord「📖 活動說明」為準。"
      : `補給目標與獎勵為${src.kind === "event" ? "本場" : "排程"}全服世界 Boss「${src.name}」的設定；`
        + "伺服器自己的活動由管理員設定，實際內容以 Discord「📖 活動說明」為準。");
    const first = (b.schedules || []).find((x) => x.global) || (b.schedules || [])[0];
    if (first) {
      const [h, m] = first.time.split(":").map(Number);
      const part = h < 5 ? "凌晨" : h < 11 ? "早上" : h < 13 ? "中午" : h < 18 ? "下午" : "晚上";
      const freq = first.interval_days === 1 ? "每天" : `每 ${first.interval_days} 天`;
      setText("c-boss", `${first.name}${freq}${part} ${h % 12 || 12} 點${m ? ` ${m} 分` : ""}出現`);
    }
    setText("g-boss-dph", num.format(b.base_damage_per_hour));
    setText("g-boss-instant", String(b.instant_damage_per_point));
    setText("g-boss-gpp", String(b.gold_per_point));
    setText("g-boss-sgpp", String(b.special_crop_gold_per_point));
    setText("g-boss-action", String(b.limits.per_action_max));
    setText("g-boss-item", String(b.limits.per_item_max));
    setText("g-boss-cap", `${b.ratio_cap_pct}%`);
    setText("g-boss-hours", String(b.duration_hours));
    fillRows("g-boss-supplies", b.supplies.map((s) => [`${s.emoji} ${s.name}`, s.description,
      `${s.effect}（${s.effect_text}）`, num.format(s.target)]));
    fillRows("g-boss-items", b.items.length
      ? b.items.map((i) => [i.name, i.supply, String(i.points)])
      : [["目前沒有指定物品", "", ""]]);
    const r = b.rewards;
    const rows = [];
    // 領獎條件（2026-11-16 統一說法）：有參與門檻時，未達門檻的玩家沒有任何獎勵
    const who = r.min_points ? "達參與門檻的玩家" : "所有捐獻過的玩家";
    setText("g-boss-claim-who", r.min_points
      ? `個人積分達參與門檻（${num.format(r.min_points)} 分）的玩家才能領`
      : "只要捐獻過就能領");
    if (r.min_points) rows.push(["🎯 參與門檻", `個人積分 ≥ ${num.format(r.min_points)}`, "未達門檻沒有任何獎勵（含排名）"]);
    rows.push(
      ["🏆 勝利獎勵", `Boss 被擊敗，${who}`, r.victory],
      ["🤝 參與獎勵", `Boss 未被擊敗，${who}`, r.participation],
    );
    if (r.bonus_points) rows.push(["⭐ 貢獻達標", `個人積分 ≥ ${num.format(r.bonus_points)}`, r.bonus]);
    r.rank.forEach((t, i) => rows.push([i < 3 ? ["🥇", "🥈", "🥉"][i] + " 排名獎勵" : "🏅 排名獎勵", `個人第 ${i + 1} 名`, t]));
    if (r.title) rows.push(["🎖️ 特殊稱號", `擊敗 Boss 時前 ${r.title_top} 名`, r.title]);
    fillRows("g-boss-rewards", rows);
    const hm = (m) => (m % 60 ? `${Math.floor(m / 60)} 小時 ${m % 60} 分` : `${m / 60} 小時`);
    // 「21:00」→「晚上 9 點」；「07:30」→「早上 7 點 30 分」
    const clock = (t) => {
      const [h, m] = t.split(":").map(Number);
      const part = h < 5 ? "凌晨" : h < 11 ? "早上" : h < 13 ? "中午" : h < 18 ? "下午" : "晚上";
      return `${part} ${h % 12 || 12} 點${m ? ` ${m} 分` : ""}`;
    };
    fillRows("g-boss-schedules", (b.schedules || []).length
      ? b.schedules.map((x) => [x.name, x.scope, x.interval_days === 1 ? "每天一次" : `${x.interval_days} 天一次`,
        `${clock(x.time)}（持續 ${hm(x.duration_minutes)}）`, num.format(x.max_hp),
        [`擊敗：${x.rewards.victory}`, x.rewards.rank.length ? `第 1 名 ${x.rewards.rank[0]}` : "",
          x.rewards.title ? `前 ${x.rewards.title_top} 名稱號「${x.rewards.title}」` : ""].filter(Boolean).join("；")])
      : [["目前沒有固定出現的世界 Boss", "", "", "", "", ""]]);
  }

  // 排名獎勵：啟用中的規則（不含任何得獎紀錄）
  function renderRankings(r) {
    const grace = r.settle_grace_seconds;
    setText("g-rank-grace", grace >= 60 ? `${Math.round(grace / 60)} 分鐘` : `${grace} 秒`);
    fillRows("g-rankings", r.rules.length
      ? r.rules.map((x) => [x.name, x.scope === "group" ? "群組（每位成員各一份）" : "個人", x.metric, x.period,
        x.rewards.map((t, i) => `第 ${i + 1} 名 ${t}`).join("、")])
      : [["目前沒有啟用中的排名獎勵", "", "", "", ""]]);
  }

  // 古代遺跡：修復階段、額外探索與守護者（固定規則）
  function renderRuins(r) {
    setText("g-ruins-level", `Lv.${r.unlock_level}`);
    setText("g-ruins-cooldown", `冷卻 ${duration(r.cooldown_seconds)}`);
    setText("g-ruins-extra", `${r.extra_rolls[0]}–${r.extra_rolls[1]}`);
    setText("g-ruins-title", r.title);
    fillRows("g-ruins-stages", r.stages.map((st, i) => [`${i + 1}. ${st.name}`,
      st.materials.map((m) => `${m.name} ×${num.format(m.quantity)}`).join("、"), st.description]));
    const gd = r.guardian;
    const dmg = Object.entries(gd.damage).map(([rarity, d]) => `${rarity}素材每個 ${d}`).join("、");
    $("g-guardian").replaceChildren(...[
      `修好後的下一個週一（台灣時間）起，每週出現一隻${gd.name}：HP ${num.format(gd.hp_base)}，伺服器每座近 7 天有玩的農場 +${num.format(gd.hp_per_member)}（最多 ${num.format(gd.hp_max)}），本週第一次受到傷害時固定。`,
      `在修復遺跡頁選素材攻擊：${dmg} 傷害（假幣不行）；每次探索遺跡也會自動造成 ${gd.expedition_damage} 傷害。`,
      `打倒後當週每次探索遺跡多 ${gd.bonus_rolls} 份獎勵；整週都沒打倒，遺跡崩塌回第三階段，要重新捐核心素材才能再進去。`,
    ].map((t) => { const li = document.createElement("li"); li.textContent = t; return li; }));
  }

  // 群組小鎮（Go 版新增，2026-11-29）：捐款門檻、各級加成與最低建造費、費率、維護與建設點（管理網站可調整）
  function renderTown(t) {
    setText("g-town-level", `Lv.${t.min_level}`);
    setText("g-town-lock", t.lock_days);
    if (t.seedlab && t.seedlab.max_total) setText("g-town-seedlab-cap", num.format(t.seedlab.max_total));
    setText("g-town-run", t.run_days);
    setText("g-town-run2", t.run_days);
    setText("g-town-fund", t.fund_weeks);
    setText("g-town-stall", t.stall_days);
    if (t.vote_needed != null) {
      setText("g-town-votes", t.vote_needed);
      setText("g-town-vote-hours", t.vote_hours);
    }
    setText("g-town-gpp", num.format(t.gold_per_point));
    setText("g-town-pv", num.format(t.point_value));
    setText("g-town-items", (t.redeem_items || []).join("、"));
    if (t.specials) { // 建設點商店的限定商品（2026-12-26）
      const suffix = { piece: "（自選方位）", badge: "（名牌）", title: "（稱號）" };
      fillRows("g-town-specials", t.specials.map((x) => [x.name + (suffix[x.kind] || ""), num.format(x.points), x.weekly ? `每週 ${x.weekly} 個` : "1 次"]));
    }
    setText("g-town-bonus", t.rank_bonus.map((b) => `${b}%`).join("／"));
    fillRows("g-town-levels", t.levels.map((l) => [`Lv.${l.level}`, `+${l.market}%`, `-${l.windmill}%`, `+${l.lab}%`, `+${l.shrine}%`, `+${l.seedlab}%`, num.format(l.min_build)]));
    const m = t.market, w = t.windmill, l = t.lab, s = t.shrine, sl = t.seedlab, g = t.growth;
    if (t.build_days != null) { // 2026-12-21：建造費改看成員昨天的平均收入 B
      setText("g-town-build-days", t.build_days);
      setText("g-town-min-total", num.format(t.min_total));
    }
    setText("g-town-rates", `建造費 = max(最低建造費, B × 費率 × ${g}^(等級−1))，費率：🏪 市集 ${m.build_pct}%、🌬️ 風車 ${w.build_pct}%、🔬 研究所 ${l.build_pct}%、⛩️ 豐收祭壇 ${s.build_pct}%、🧪 種子實驗室 ${sl.build_pct}%。維護費約是加成多賺的錢的 ${m.upkeep_pct}%（市集）、${w.upkeep_pct}%（風車）、${l.upkeep_pct}%（研究所）、${s.upkeep_pct}%（豐收祭壇）、${sl.upkeep_pct}%（種子實驗室），所有建築共用一份維護基金。🧪 種子實驗室的育苗加成是 2 顆以上的機率，3 顆以上 ×${t.seedlab_three_pct}%、4 顆 ×${t.seedlab_four_pct}%；另外讓雜交成功率提高（育苗加成的 ${t.seedlab_cross_pct}%），育苗、雜交、突變研究時間每級 -${t.seedlab_time_per_level}%。`);
  }

  // 上線動機五項（Go 版新增，2026-12-04）：新鮮收成、回歸禮包、參觀按讚、週末釣魚大賽、提醒私訊（管理網站可調整）
  function renderEngage(e) {
    const f = e.fresh, c = e.comeback, v = e.visit, cup = e.fishcup, r = e.reminder;
    setText("g-fresh-window", f.window_minutes);
    setText("g-fresh-pct", `${f.upgrade_pct}%`);
    setText("g-fresh-min", f.min_grow_minutes);
    if (e.stew) { // 大鍋菜（2026-12-22）
      const s = e.stew;
      setText("g-stew-level", `Lv.${s.min_level}`);
      setText("g-stew-bowl", num.format(s.bowl));
      setText("g-stew-special", `${s.special_pct}%`);
      setText("g-stew-relax", `${s.relax_days} 天`);
      setText("g-stew-eat", `${s.eat_hours} 小時`);
      setText("g-stew-hours", `${s.buff_hours} 小時`);
      fillRows("g-stew-dishes", [
        ["🥗 田園鍋", `收成時每格 ${s.harvest_pct}% 機率多收 1 個`],
        ["🥘 山珍鍋", `出發的探險多抽 ${s.explore_rolls} 份獎勵`],
        ["🍛 奶油燉菜", `開始的加工時間 -${s.craft_cut_pct}%`],
        ["🍲 海鮮鍋", `釣魚上鉤等待 -${s.bite_pct}%`],
      ]);
    }
    setText("g-cb-level", `Lv.${c.min_level}`);
    setText("g-cb-days", c.min_farm_days);
    setText("g-cb-checkins", c.min_checkins);
    setText("g-cb-cooldown", c.cooldown_days);
    setText("g-cb-track", c.track_days);
    setText("g-cb-track-gold", num.format(c.track_gold));
    setText("g-cb-window", c.track_window_days);
    if (!c.refund_withered) setText("g-cb-refund", "離開期間乾枯的作物不會自動清掉，回來後到「🌱 農田」按「🥀 清除乾枯」。");
    fillRows("g-cb-tiers", c.tiers.map((t) => {
      const extra = [];
      if (t.fragments) extra.push(`藏寶圖碎片 ×${t.fragments}`);
      if (t.boost_hours) extra.push(`灑水器＋雨衣稻草人 ${t.boost_hours} 小時`);
      if (t.treat_hours) extra.push(`寵物零食 ${t.treat_hours} 小時`);
      if (t.sachet_hours) extra.push(`幸運香包 ${t.sachet_hours} 小時`);
      if (t.badge) extra.push("第一次送名牌「🕊️ 歸來者」");
      const gold = t.gold_per_level ? `${num.format(t.gold)}＋農場等級 × ${num.format(t.gold_per_level)}` : num.format(t.gold);
      return [`${t.days} 天以上`, gold, t.items.map((i) => `${i.name} ×${i.qty}`).join("、") || "—", extra.join("、") || "—"];
    }));
    setText("g-visit-likes", v.likes_per_day);
    setText("g-visit-gold", num.format(v.like_gold));
    setText("g-visit-level", `Lv.${v.min_level}`);
    setText("g-visit-days", v.min_days);
    setText("g-visit-king", v.king_min_likers);
    setText("g-cup-min", cup.min_participants);
    const cupRanks = ["🥇 冠軍", "🥈 亞軍", "🥉 季軍"]; // 🎫 出航券（2026-12-27）
    fillRows("g-cup-prizes", cup.prizes.map((x, i) => [cupRanks[i], num.format(x),
      (cup.tickets?.[i] || []).map((t) => `${t.name} ×${t.qty}`).join("、") || "—"]));
    setText("g-cup-gold", num.format(cup.participation_gold));
    setText("g-cup-frag", cup.fragments);
    setList("g-rm-kinds", r.kinds);
    setText("g-rm-ready", r.ready_delay_minutes);
    setText("g-rm-wither", r.wither_notice_hours);
    setText("g-rm-online", r.online_minutes);
    setText("g-rm-gap", r.min_gap_minutes);
    setText("g-rm-daily", r.daily_max);
    setText("g-rm-pause", r.pause_hours);
    const race = e.race; // 動物競賽（2026-12-10）
    if (race) {
      setText("g-race-level", `Lv.${race.min_level}`);
      setText("g-race-price", num.format(race.racer_price));
      setText("g-race-free", race.train_free);
      setText("g-race-gear-pct", race.gear_pct);
      setText("g-race-gear-uses", race.gear_uses);
      setText("g-race-retire", race.retire_races);
      setText("g-race-cycle", race.cycle_days);
      setText("g-race-fee", num.format(race.entry_fee));
      setText("g-race-hour", `${String(race.race_hour).padStart(2, "0")}:00`);
      setText("g-race-npc", race.npc_fill);
      setText("g-race-bet-min", num.format(race.bet_min));
      setText("g-race-bet-max", num.format(race.bet_max_per_meet));
      setText("g-race-mult", race.min_mult.map((x) => `${x}%`).join("／"));
    }
    const aca = e.academy; // 農業學院、商隊貿易（2026-12-11）
    if (aca) {
      setText("g-aca-level", `Lv.${aca.min_level}`);
      setText("g-aca-max", `Lv.${aca.max_level}`);
      setText("g-aca-base", num.format(aca.base_price));
      setText("g-aca-growth", aca.growth_pct / 100);
      setText("g-aca-hours", aca.hour_cap);
      setText("g-aca-feast", aca.feast_days);
      setText("g-aca-tide", aca.tide_minutes);
      setText("g-aca-slip", `${aca.angler_slip_pct}%`);
    }
    const car = e.caravan;
    if (car) {
      setText("g-car-level", `Lv.${car.min_level}`);
      setList("g-car-routes", car.routes.map((x) => `${x.emoji} ${x.name}（Lv.${x.level}，${x.hours} 小時）`));
      setText("g-car-toll", car.toll_pct);
      setText("g-car-rob", car.rob_pct);
      setText("g-car-slot", num.format(car.slot_price));
    }
    const mk = e.market; // 玩家市集與借花粉（2026-12-18）
    if (mk) {
      setText("g-mk-level", `Lv.${mk.min_level}`);
      setText("g-mk-days", mk.min_farm_days);
      setText("g-mk-open", num.format(mk.open_gold));
      setText("g-mk-slots", mk.base_slots);
      setText("g-mk-step", mk.slot_step);
      setText("g-mk-max", mk.max_slots);
      setText("g-mk-itemx", mk.item_price_x);
      setText("g-mk-seedx", mk.seed_price_x);
      setText("g-mk-trade", mk.trade_fee_pct);
      setText("g-mk-stall", mk.stall_slots); // 小攤位、收購單、官方收購（2026-12-25）
      setText("g-mk-orders", mk.order_slots);
      setText("g-mk-orderh", mk.order_hours);
      setText("g-mk-offn", mk.official_count);
      setText("g-mk-offpct", mk.official_pct);
      setText("g-mk-offshare", mk.official_share_pct);
      setText("g-mk-hours", mk.list_hours);
      setText("g-mk-buycap", num.format(mk.buyer_day_cap));
      setText("g-mk-paircap", num.format(mk.pair_day_cap));
      setText("g-mk-resale", mk.resale_hours);
      setText("g-mk-pollenx", mk.pollen_fee_x);
      setText("g-mk-pollenopen", mk.pollen_open_max);
      setText("g-mk-pollenseed", mk.pollen_per_seed_day);
      setText("g-mk-pollenfee", num.format(mk.pollen_system_fee));
      setText("g-mk-pollenpct", mk.pollen_fee_pct);
      setText("g-mk-pollenday", mk.pollen_per_borrow_day);
    }
  }

  // 魚塘（Go 版新增，2026-11-25）：各級價格與倍率、成長、天氣、繁殖與魚飼料（管理網站可調整）
  function renderPond(p) {
    const mult = (pct) => `×${pct / 100}`;
    setText("g-pond-level", `Lv.${p.unlock_level}`);
    setText("g-pond-period", p.period_hours);
    setText("g-pond-feed", `${num.format(p.feed_price)} 金幣`);
    setText("g-pond-grow", `${p.grow_pct}%`);
    setText("g-pond-epic", `${p.epic_share_pct}%`);
    const w = p.weather_pct;
    setText("g-pond-weather", `☀️ 晴天 ${mult(w.sunny)}、☁️ 陰天 ${mult(w.cloudy)}、🌧️ 雨天 ${mult(w.rainy)}、⛈️ 暴風 ${mult(w.storm)}、乾旱 ${mult(w.drought)}`);
    const chances = p.breed_pct.map((b) => `${b.rarity} ${b.pct}%`).join("、");
    setText("g-pond-breed", `同種魚 ${p.breed_min} 隻以上、這個週期都吃到飼料、重量都在區間的 ${p.breed_weight_pct}% 以上，每天有機率生魚苗（${chances}），每天最多 ${p.breed_per_day} 隻`);
    fillRows("g-pond-levels", p.levels.map((l) => [`Lv.${l.level}`, num.format(l.price), `${l.capacity} 隻`, `${l.epic_limit} 隻`,
      l.rare_limit ? `${l.rare_limit} 隻（×${l.rare_premium_pct / 100}）` : "—",
      `+${l.grow_bonus_pct}%`, mult(l.premium_pct), `${num.format(l.feed_capacity)} 份`]));
    if (p.rare_level) setText("g-pond-rare-level", `Lv.${p.rare_level}`);
  }

  // 農場日報與傳聞寶藏（固定規則）
  function renderNews(n) {
    $("g-news").replaceChildren(...[
      `打開 /farm，總覽最下方的「📰 昨日農場日報」會刊出所屬伺服器成員昨天的大事：銷售冠軍、稀有突變、偷菜、防守、稀有魚、遺跡進度與守護者（最多 ${n.max_headlines} 條）。昨天完全沒有動靜就不顯示。`,
      "日報只在你自己的面板裡顯示，Bot 不會發訊息到頻道，也沒有額外的按鈕。",
      `約 ${n.rumor_chance_pct}% 的日子最後會多一條「🗺️ 傳聞：某座農場的田底下埋了寶藏」，約 ${n.rumor_true_pct}% 是真的。`,
      `當天偷那座農場的菜成功時會順手挖一次（每人每天一次）；傳聞是真的就有 ${n.dig_chance_pct}% 機率挖到 ${num.format(n.treasure_gold[0])}–${num.format(n.treasure_gold[1])} 金幣，寶藏只有第一個挖到的人拿得到，隔天的日報會報導是誰挖到的。`,
    ].map((t) => { const li = document.createElement("li"); li.textContent = t; return li; }));
  }

  // 山洞冒險與機器：區域、抽獎類型機率、素材、機器配方、培育配方與等級解鎖
  function renderExploration(x) {
    const lv = (n) => `Lv.${n}`;
    const qty = (list) => list.map((i) => `${i.name} ×${i.quantity}`).join("、");
    // 物品需要比區域解鎖更高的等級時才標示等級
    const names = (list, unlock) => list.map((i) => (i.min_level > unlock ? `${i.name}（${lv(i.min_level)}）` : i.name))
      .join("、");
    if (x.areas.length) {
      setText("g-area-example", `例如${x.areas.slice(0, 2).map((a) => `${a.name} ${duration(a.duration_seconds)}`).join("、")}`);
    }
    setText("g-fake-coin", `1 個 = ${num.format(x.fake_coin_value)} 金幣`);
    setText("g-material-bag", `上限 ${num.format(x.material_bag_capacity)} 個`);
    fillRows("g-areas", x.areas.map((a) => [`${a.emoji} ${a.name}`,
      a.needs_ruins ? `${lv(a.unlock_level)}（伺服器修好遺跡後）` : lv(a.unlock_level),
      a.needs_ruins ? `額外探索，每 ${duration(a.duration_seconds)}一次` : duration(a.duration_seconds),
      `${a.rolls} 次`, lv(a.advanced_level),
      [names(a.common, a.unlock_level), a.rare.length ? `稀有：${names(a.rare, a.unlock_level)}` : "",
        a.seeds.length ? `種子：${names(a.seeds, a.unlock_level)}` : "",
        a.sawdust && a.sawdust[1] ? `每次固定帶回木屑 ${a.sawdust[0]}–${a.sawdust[1]} 個` : ""].filter(Boolean).join("；")]));
    fillRows("g-reward-types", x.reward_types.normal.map((t, i) =>
      [t.name, pct(t.chance_pct), pct(x.reward_types.advanced[i].chance_pct)]));
    fillRows("g-area-events", x.areas.map((a) => [`${a.emoji} ${a.name}`,
      a.events.map((e) => `${e.name}（${lv(Math.max(e.min_level, a.unlock_level))}）`).join("、")]));
    fillRows("g-materials", x.materials.map((m) => [m.name, m.rarity, m.usage]));
    const b = x.black_market;
    if (b) { // 黑市商人與賄賂嚮導（2027-01-02）
      const suffix = { piece: "（自選方位）", badge: "（名牌）", title: "（稱號）" };
      setText("g-black-materials", b.materials.join("、"));
      fillRows("g-black-offers", b.offers.map((x) => [x.name + (suffix[x.kind] || ""), num.format(x.cost), x.weekly ? `每週 ${x.weekly} 個` : "1 次"]));
      setText("g-black-guide", b.guide_cost ? `🤝 賄賂嚮導：出發前按一下，出發時花 ${b.guide_cost} 個假幣，那一趟多抽 ${b.guide_rolls} 份獎勵（古代遺跡也可以）。` : "");
    }
    fillRows("g-machines", x.machines.map((m) => [`${m.emoji} ${m.name}`, lv(m.unlock_level), qty(m.materials),
      m.description]));
    setText("g-level-max", `農場等級靠「⬆️ 擴建」提升，每擴建 1 次 +1 級，目前最高 ${lv(x.max_level)}。`);
    fillRows("g-level-unlocks", x.level_unlocks.map((u) => [lv(u.level),
      u.level > x.max_level ? `${u.text}（尚未開放）` : u.text]));
  }

  // 「農場」功能卡片：/api/guide/summary（名稱與數字，資料量小）；清單是空的就保留頁面上的預設文字
  function listText(items) {
    if (items.length <= 1) return items.join("");
    return `${items.slice(0, -1).join("、")}與${items[items.length - 1]}`;
  }

  function setList(id, items, joiner = "、") {
    if (items && items.length) setText(id, joiner ? items.join(joiner) : listText(items));
  }

  function bossTime(t) {
    const [h, m] = t.split(":").map(Number);
    const part = h < 5 ? "凌晨" : h < 11 ? "早上" : h < 13 ? "中午" : h < 18 ? "下午" : "晚上";
    return `${part} ${h % 12 || 12} 點${m ? ` ${m} 分` : ""}`;
  }

  function renderCards(c) {
    setText("crop-times", c.crop_times.length
      ? c.crop_times.map((x) => `${x.name} ${duration(x.grow_seconds)}`).join("、")
      : "目前沒有開放種植的作物");
    setList("c-qualities", c.qualities);
    setList("c-mutations", c.mutations);
    setList("c-animals", c.animals);
    setList("c-buildings", c.buildings);
    setList("c-recipes", c.recipes);
    setList("c-defenses", c.defenses);
    setList("c-tools", c.tools);
    setList("c-areas", c.areas);
    setList("c-rare-seeds", c.rare_seeds);
    setList("c-machines", c.machines, null);
    setText("c-transfer", String(c.transfer_days));
    const r = c.fish_rarities || [];
    if (r.length) setText("c-fish-rarities", `${r[0]}到${r[r.length - 1]}共 ${r.length} 種稀有度`);
    if (c.boss) {
      const freq = c.boss.interval_days === 1 ? "每天" : `每 ${c.boss.interval_days} 天`;
      setText("c-boss", `${c.boss.name}${freq}${bossTime(c.boss.time)}出現`);
    }
    setText("c-achievements", String(c.achievements));
    if (c.checkin_days) setText("c-checkin-days", String(c.checkin_days));
    if (c.codex) setText("c-codex", listText(c.codex));
    setText("c-cellar-level", `Lv.${c.cellar_level}`);
    setText("c-lab-level", `Lv.${c.lab_level}`);
    if (c.rename_cost != null) setText("g-rename-quick", renameText(c));
  }

  // 改名費：第 1 次免費（可關閉），之後 rename_cost 起每次加倍，上限 rename_max，久沒改名降一級
  function renameText(s) {
    const head = s.rename_first_free ? "第 1 次免費，之後 " : "";
    const tail = s.rename_max ? `，最多 ${num.format(s.rename_max)} 金幣` : "";
    const decay = s.rename_decay_days ? `；${s.rename_decay_days} 天沒改名降一級` : "";
    return `${head}${num.format(s.rename_cost)} 金幣起每次加倍${tail}${decay}`;
  }

  // 釣魚：稀有度機率與售價、基礎成功率、時間設定、釣具與魚類圖鑑
  function renderFishing(f) {
    setText("g-fish-wait", `${f.bite_wait[0]}–${f.bite_wait[1]} 秒`);
    setText("g-fish-react", `${f.reaction_seconds} 秒`);
    // 拉扯不再逾時（2026-11-17），action_timeout_seconds 只用於操作節奏偵測
    setText("g-fish-basket", `最多 ${num.format(f.basket_capacity)} 隻`);
    const a = f.auto_fish;
    if (a) {
      setText("g-fish-basket-upgrades", a.basket_upgrades.length
        ? a.basket_upgrades.map((u) => `${u.capacity} 格 ${num.format(u.price)}`).join("、") + " 金幣" : "目前沒有開放");
      setText("g-autofish-price", num.format(a.machine_price));
      setText("g-autofish-interval", String(a.interval_minutes));
      if (a.consume_bait != null) {
        setText("g-autofish-bait", a.consume_bait ? `每釣 1 條消耗 ${a.bait_per_catch} 個裝備中的魚餌` : "不消耗魚餌");
        setText("g-autofish-speed", a.speed.length
          ? a.speed.map((x) => `每 ${x.minutes} 分鐘 ${num.format(x.price)}`).join("、") + " 金幣" : "目前沒有開放");
      }
      if (a.modules) { // 組件（2026-12-21 第 4 批）
        const names = { nav1: "🧭 導航模組 I", bait_saver: "🪱 省餌模組", fuel_saver: "🛢️ 省油模組", nav2: "🧭 導航模組 II", cold: "❄️ 冷藏模組" };
        const effect = {
          nav1: "釣魚機可以去 🌊 海岸", bait_saver: `每條 ${a.bait_saver_pct}% 不消耗魚餌`, fuel_saver: `外海的油錢 −${a.fuel_saver_pct}%`,
          nav2: "釣魚機可以去 ⛵ 外海（要先有導航 I）", cold: `海上的魚售價 ${a.sea_price_pct}% → ${a.cold_price_pct}%`,
        };
        fillRows("g-fish-modules", a.modules.map((code, i) => [names[code] || code,
          [["🔩", a.module_gears[i]], ["⚙️", a.module_motors[i]], ["💠", a.module_cores[i]]].filter(([, n]) => n > 0)
            .map(([e, n]) => `${e} ×${n}`).join("、") || "—",
          num.format(a.module_prices[i]), effect[code] || ""]));
        setText("g-fish-sea-rules", `海岸、外海都照加速等級變快：外海每 ${a.offshore_minutes} 分鐘 1 條，加速滿級 ${a.offshore_fastest} 分鐘；外海每條付 ${num.format(a.fuel)} 金幣油錢，要裝 🦑 深海誘餌以上，不受出航冷卻限制。`);
        setText("g-fish-sea-price", `釣魚機在海上釣的魚沒有人處理，售價只有 ${a.sea_price_pct}%（裝冷藏模組變 ${a.cold_price_pct}%）；小溪照舊 100%。`);
      }
      setText("g-autofish-sell", a.auto_sell
        ? `同時啟用自動販售機時，釣到的魚直接賣掉（最多補算 ${a.auto_sell_max_hours} 小時）。` : "自動販售機不會賣自動釣到的魚。");
    }
    setText("g-fish-pulls", f.rarities.filter((r) => r.pulls).map((r) => `${r.name} ${r.pulls[0]}–${r.pulls[1]} 下`).join("、"));
    setText("g-fish-success", `基礎釣魚成功率 ${f.base_success_pct}%，所有稀有度都一樣。稀有度只決定出現哪種魚與拉扯有多難，`
      + "不會降低成功率；更好的魚竿和魚線能降低操作難度，魚餌能提高稀有魚的出現機率。");
    fillRows("g-fish-rarities", f.rarities.map((r) => [`${r.emoji} ${r.name}`, pct(r.chance_pct),
      r.price ? `${num.format(r.price[0])}–${num.format(r.price[1])}` : "目前沒有這種稀有度的魚",
      (r.pulls ? `拉 ${r.pulls[0]}–${r.pulls[1]} 下；` : "") +
      `衝刺 ${r.surge_pct}%、強力掙扎 ${r.strong_pct}%` + (r.chain_pct ? `、連續衝刺 ${r.chain_pct}%` : "")]));
    fillRows("g-fish-gear", f.gear.length
      ? f.gear.map((g) => [`${g.emoji} ${g.name}`, g.kind_name, g.kind === "bait" ? `${num.format(g.price)}／個` : num.format(g.price),
        `Lv.${g.required_level}`, g.effects_text])
      : [["目前沒有販售中的釣具", "", "", "", ""]]);
    fillRows("g-fish-list", f.fish.length
      ? f.fish.map((x) => [`${x.emoji} ${x.name}`, x.spot_name || "", `${x.rarity_emoji} ${x.rarity_name}`, `${x.price[0]}–${x.price[1]}`,
        `${x.weight[0]}–${x.weight[1]}`,
        [x.baits && x.baits.length ? `需要${x.baits.join("或")}` : "", x.limit_text || ""].filter(Boolean).join("；") || "隨時",
        x.description])
      : [["目前沒有開放的魚", "", "", "", "", "", ""]]);
    if (f.boat) renderBoat(f.boat);
    if (f.habits) renderHabits(f.habits);
  }

  // 漁船與釣點（2026-12-21）：各級條件、造船材料、各釣點機率、連竿與品相
  // 魚的習性（第 6 批）：看浮標、魚的招式、巨物
  function renderHabits(h) {
    const names = (list) => (list.length ? list.join("、") : "—");
    setText("g-habit-scare", `要再等 ${h.scare_seconds[0]}～${h.scare_seconds[1]} 秒`);
    setText("g-habit-move-max", `一場最多出招 ${h.move_max} 次`);
    setText("g-habit-giant", `每條魚有 ${pct(h.giant_pct)} 機率是巨物：重量是最大重量的 ${h.giant_weight_pct[0]}%～${h.giant_weight_pct[1]}%，售價 ×${h.giant_price_pct / 100}，拉扯多拉 ${h.giant_pulls} 下、多竄 ${h.giant_dodges} 次。`);
    fillRows("g-habit-bites", h.bites.map((r) => [r.label, r.nibbles, r.note, names(r.fish)]));
    fillRows("g-habit-tempers", h.tempers.map((r) => [r.label, r.move + r.chance, r.counter, names(r.fish)]));
    if (h.quests) { // 漁會委託（第 8 批）
      const q = h.quests;
      setText("g-quest-per-day", q.per_day);
      setText("g-quest-giant-days", q.giant_days);
      setText("g-quest-deliver", q.deliver_pct / 100);
      const spots = ["🏞️ 小溪", "🌊 海岸", "⛵ 外海以上"];
      const extra = [
        (p) => `${p}% 機率 🍾 漂流瓶`,
        (p) => `${p}% 機率 🍾 漂流瓶或 🪵 防水船板`,
        (p) => `${p}% 機率 🍾 漂流瓶或 1 個零件（🛡️ 耐壓艙板、⚙️ 防水馬達；到深海再加 💠 深海晶核）`,
      ];
      fillRows("g-quest-rewards", q.gold.map((g, i) => [spots[i], `${num.format(g[0])}～${num.format(g[1])}`, extra[i](q.item_pct[i])]));
      const costs = q.reroll_cost.map((c) => (c ? num.format(c) : "免費"));
      setText("g-quest-reroll", `第 1～${costs.length} 次：${costs.join(" → ")}（之後照最後一個）`);
    }
    if (h.methods) { // 釣法、收尾、潮汐（第 7 批）
      fillRows("g-habit-methods", h.methods.map((r) => [r.label, r.effect, r.where]));
      setText("g-habit-net", `${h.net_max_kg} kg 以下`);
      setText("g-habit-rising", `🌊 漲潮：稀有 +${pct(h.tide_rare_pct)}、史詩 +${pct(h.tide_epic_pct)}；「漲潮魚」出現機會 ×${h.tide_weight}（${names(h.rising_fish)}）。`);
      setText("g-habit-falling", `🏖️ 退潮：上鉤等待 −${h.tide_wait_pct}%；「退潮魚」出現機會 ×${h.tide_weight}（${names(h.falling_fish)}）。`);
    }
  }

  function renderBoat(b) {
    if (b.levels.length) setText("g-boat-lv1", `Lv.${b.levels[0].farm_level}`);
    fillRows("g-boat-levels", b.levels.map((l) => [`Lv.${l.level} ${l.name}`, `Lv.${l.farm_level}`, num.format(l.price),
      l.material_qty ? `${l.material} ×${l.material_qty}` : "—", l.unlocks]));
    fillRows("g-boat-spots", b.spots.map((s) => [s.name, ...s.chances.map((c) => pct(c))]));
    const guaranteed = (bp, pity) => `${pct(bp / 100)} 機率撿到 1 個，連續 ${pity} 條沒撿到時下一條一定撿到`;
    setText("g-boat-plank", guaranteed(b.plank_bp, b.plank_pity));
    setText("g-boat-hull", `每條${guaranteed(b.hull_bp, b.hull_pity)}`);
    setText("g-boat-streak", `在海岸連續釣到魚，每 1 連竿售價 +${b.streak_pct}%，最多 +${b.streak_max}%`);
    setText("g-boat-idle", b.streak_idle ? `但超過 ${b.streak_idle} 分鐘沒拋竿也會歸零。` : "");
    setText("g-boat-stars", `⭐⭐⭐ 沒按錯方向、張力沒超過 ${b.star3_tension}%：售價 +${b.star3_pct}%；⭐⭐ 失誤 1 次：+${b.star2_pct}%；⭐ 失誤 2 次以上：沒有加成`);
    if (!b.trip_fees) return;
    // 出航（第 2 批）
    const hours = (m) => (m % 60 ? `${Math.floor(m / 60)} 小時 ${m % 60} 分` : `${m / 60} 小時`);
    setText("g-trip-short", `${b.trip_minutes} 分鐘，${hours(b.cooldown_minutes)}一次、每天最多 ${b.trips_per_day} 次`);
    setText("g-trip-minutes", `${b.trip_minutes} 分鐘`);
    setText("g-merchant-pct", `${b.merchant_pct}%`); // 航海船商（2026-12-26）
    setText("g-party-perks", `上鉤等待 −${b.speed_pct}%、魚價 +${b.cold_pct}%`);
    fillRows("g-trip-rules", [
      ["出航費（每次）", `⛵ 外海 ${num.format(b.trip_fees[0])}、🌀 深海 ${num.format(b.trip_fees[1])}、🌠 傳說海域 ${num.format(b.legend.fee)} 金幣`],
      ["每次多久", `${b.trip_minutes} 分鐘`],
      ["多久可以再出航", `從出發算 ${hours(b.cooldown_minutes)}（所有海域共用同一艘船）`],
      ["每天最多", `${b.trips_per_day} 次（台灣時間 00:00 重置，所有海域合計；🌠 傳說海域最多 1 次）`],
      ["魚簍提醒", `魚簍空位少於 ${b.basket_warn} 格時，按鈕會先問「⚠️ 魚簍只剩 N 格，確定出航？」，再按一次才出發`],
      ["🔧 保養", `每出航 ${b.service_every} 次（所有海域一起算）要保養一次才能再出航：最後一次去外海付 ${num.format(b.service_fees[0])}、去深海或傳說海域付 ${num.format(b.service_fees[1])} 金幣`],
    ]);
    if (b.party) { // 組隊出航（2026-12-22）
      const p = b.party;
      setText("g-party-crew", `1～${p.max_crew} 人`);
      setText("g-party-minutes", `${p.recruit_minutes} 分鐘`);
      setText("g-party-share", `${p.share_pct}%`);
      setText("g-party-share-low", `${p.share_low_pct}%`);
      setText("g-party-levels", `外海 Lv.${p.farm_levels[0]}、深海 Lv.${p.farm_levels[1]}、傳說海域 Lv.${p.farm_levels[2]}`);
      setText("g-party-days", `${p.result_days} 天`);
      setText("g-party-base", `${p.hold_base} 格`);
      fillRows("g-party-hold", p.hold_prices.map((price, i) => [`Lv.${i + 1}`, num.format(price), `${p.hold_base + p.hold_step * (i + 1)} 格`]));
    }
    if (b.legend) { // 🌠 傳說海域、🧭 魚群動向（2026-12-28；2026-12-30 起海岸、外海也有）
      const l = b.legend;
      fillRows("g-schools", l.schools.map((x) => [x.name, `${x.minutes} 分鐘`, `稀有 +${pct(x.rare_pct)}、史詩 +${pct(x.epic_pct)}、上鉤等待 −${x.wait_pct}%`,
        x.miss_pct ? `上鉤等待 +${x.miss_pct}%` : "和平常一樣"]));
      setText("g-school-skills", `${l.school_skills} 次`);
      setText("g-legend-who", `船長：農場 Lv.${l.captain_level}，而且有 ${l.boat}（Lv.6）或 1 張 🎫 出航券（傳說海域）；船員：農場 Lv.${l.crew_level}。最多 ${l.max_crew} 人，出航費每人 ${num.format(l.fee)} 金幣。`);
      const bets = l.bets.map((x) => x.sure ? `${x.name}：魚價不變` : `${x.name}：${x.pct}% 機率亮起來 ×${x.win}，暗下去 ×${x.lose}`);
      setText("g-legend-bets", bets.join("；"));
      setText("g-legend-combo", l.combo ? `滿 ${l.combo} 格時下一個魚影至少是史詩` : "目前沒有開放");
      setText("g-boat-keel", `每條 ${pct(l.keel_bp / 100)}，連續 ${l.keel_pity} 條沒撿到時下一條一定撿到，每天最多 ${l.keel_per_day} 個`);
    }
    setText("g-novice-catches", `${b.novice_catches} 條`);
    setText("g-sea-legend", pct(b.sea_legend_bp / 100));
    setText("g-sea-legend-fight", `多拉 ${b.sea_legend_pulls} 下、多 ${b.sea_legend_dodges} 次竄動、體力 +${b.sea_legend_stamina}%、強力衝刺 +${b.sea_legend_strong}%`);
    if (b.item_prices) { // 船上道具（第 3 批）
      const total = b.bottle_weights.reduce((a, w) => a + w, 0) || 1;
      const bottle = (i) => `🍾 漂流瓶（${pct((b.bottle_weights[i] * 100) / total)}）`;
      const shop = (i) => `商店 ${num.format(b.item_prices[i])} 金`;
      fillRows("g-boat-items", [
        ["🍤 誘魚粉", shop(0), `接下來 ${b.powder_casts} 竿上鉤等待 −${b.powder_pct}%`],
        ["🔦 集魚燈", shop(1), `${b.lamp_minutes} 分鐘內史詩 +${pct(b.lamp_epic_bp / 100)}、傳說 +${pct(b.lamp_legend_bp / 100)}（海上改加到史詩）`],
        ["🧊 冰鮮箱", shop(2), `${b.ice_minutes} 分鐘內釣到的魚售價 +${b.ice_pct}%`],
        ["🧑‍🏫 釣魚師傅支援", shop(3), `接下來 ${b.master_casts} 竿脫鉤機率降到 ${b.master_slip_pct}%`],
        ["🛟 保險扣", bottle(0), "自動使用：魚斷線、逃走、脫鉤時救回來，算釣到、連竿不斷；要救的稀有度在漁船頁選"],
        ["🪝 三叉鉤", bottle(1), `接下來 ${b.trident_casts} 竿，釣到時 ${b.trident_pct}% 多 1 條一樣的魚`],
        ["🌟 幸運浮標", bottle(2), "下一竿至少是史詩魚"],
        ["🗺️ 海圖", bottle(3), "出航冷卻立刻結束（還是算在每天的出航次數裡）"],
      ]);
      if (b.events) { // 隨機事件（第 5-1 批）
        const ev = b.events;
        setText("g-boat-event-rate", `在 🌊 海岸以上自己手動釣到魚時，每條有 ${pct(ev.coast_bp / 100)} 機率遇到一件事（出航中 ${pct(ev.trip_bp / 100)}）；🏞️ 小溪、🌠 傳說海域和自動釣魚機不會遇到。遇到時，釣到魚的畫面會多一行說明。大部分是好事（約 8 成），偶爾會倒楣。`);
        fillRows("g-boat-events", ev.rows.map((r) => [r.label, r.coast_pct ? pct(r.coast_pct) : "—", pct(r.trip_pct), r.effect]));
        if (ev.encounters) { // 🎲 遭遇（2026-12-28）
          const [creek, coast, trip, legend] = ev.encounter_bp;
          setText("g-boat-encounter-rate", `自己手動釣到魚後，偶爾會遇到一件要你選的事：🏞️ 小溪 ${pct(creek / 100)}、🌊 海岸 ${pct(coast / 100)}、⛵ 外海和深海 ${pct(trip / 100)}、🌠 傳說海域 ${pct(legend / 100)}。`);
          fillRows("g-boat-encounters", ev.encounters.map((r) => [r.label, r.where, r.effect]));
        }
      }
      if (b.gear_pity) { // 釣魚機零件（第 4 批）
        fillList("g-fish-parts", [
          `🔩 防鏽齒輪：🌊 海岸每條 ${pct(b.gear_coast_bp / 100)}、出航每條 ${pct(b.gear_trip_bp / 100)}（連續 ${b.gear_pity} 條沒撿到，下一條一定撿到）`,
          `⚙️ 防水馬達：只有出航，每條 ${pct(b.motor_bp / 100)}（保底 ${b.motor_pity} 條）`,
          `💠 深海晶核：只有 🌀 深海，每條 ${pct(b.core_bp / 100)}（保底 ${b.core_pity} 條）`,
        ]);
      }
      setText("g-boat-bottle", `在 🌊 海岸每釣到 1 條魚有 ${pct(b.bottle_coast_bp / 100)}、出航時每條 ${pct(b.bottle_trip_bp / 100)} 撿到`);
    }
    setText("g-trip-storm", `出發那天是 ⛈️ 暴風天時，這次出航的傳說魚機率變成 ${pct(b.storm_legend_bp / 100)}，但所有魚的強力衝刺 +${b.storm_strong_pct}%（高風險高報酬）。釣魚中心會提醒「⛈️ 今天暴風」。`);
  }

  // ---------- 分段讀取（2026-11-14）：首頁只讀 summary，手冊欄位第一次打開時才讀對應的部分 ----------
  const parts = new Map(); // 部分名稱 → 讀取中或已完成的 Promise

  async function fetchPart(part) {
    const res = await fetch(`/api/guide/${part}`, { headers: { Accept: "application/json" }, cache: "no-store" });
    if (!res.ok) throw new Error(String(res.status));
    applyGuide(await res.json());
  }

  function loadPart(part) {
    if (!parts.has(part)) {
      // 失敗時移除，下次打開欄位會重試
      parts.set(part, fetchPart(part).catch((err) => { parts.delete(part); throw err; }));
    }
    return parts.get(part);
  }

  // 欄位上方的讀取狀態：讀取中／失敗（成功時移除）
  function setPartNote(details, state) {
    const body = details.querySelector(".guide-body");
    let note = body.querySelector(":scope > .part-note");
    if (state === "ok") {
      if (note) note.remove();
      details.dataset.loaded = "1";
      return;
    }
    if (!note) {
      note = document.createElement("p");
      note.className = "data-source part-note";
      note.setAttribute("role", "status");
      body.prepend(note);
    }
    if (state === "loading") {
      note.textContent = "讀取最新數值中…";
      note.className = "data-source part-note";
    } else {
      note.textContent = "⚠ 暫時無法讀取最新遊戲設定，以下顯示預設值，實際數值請以遊戲內顯示為準（重新打開這個欄位會再試一次）。";
      note.className = "data-source part-note warn";
    }
  }

  const FAIL_ROWS = {
    activities: () => fillRows("g-events", [["暫時無法讀取活動，請在 /farm 總覽查看目前的活動", "", "", ""]]),
    rankings: () => fillRows("g-rankings", [["暫時無法讀取排名獎勵規則，請在 /farm 的「🏆 排行榜 → 🎁 排名獎勵」查看", "", "", "", ""]]),
    special_shop: () => fillRows("g-weekly", [["暫時無法讀取本週特賣，請在 /farm 的「🏪 商店 → 🎁 特賣與升級」查看", "", "", ""]]),
  };

  function openPart(details) {
    if (!details.open || !details.dataset.part) return;
    const names = details.dataset.part.split(" ");
    if (details.dataset.loaded && names.every((p) => parts.has(p))) return;
    setPartNote(details, "loading");
    Promise.all(names.map(loadPart))
      .then(() => setPartNote(details, "ok"))
      .catch(() => {
        setPartNote(details, "error");
        names.forEach((p) => { if (FAIL_ROWS[p]) FAIL_ROWS[p](); });
      });
  }

  function initLazyGuide() {
    document.querySelectorAll("#guide details.guide[data-part]").forEach((d) => {
      d.addEventListener("toggle", () => openPart(d));
      openPart(d);
    });
  }

  async function loadSummary() {
    const note = $("guide-source");
    try {
      await fetchPart("summary");
      note.textContent = "✓ 數值即時讀自遊戲設定：每個欄位打開時才讀取最新數值，管理員調整後會自動同步。";
      note.className = "data-source ok";
    } catch (err) {
      note.textContent = "⚠ 暫時無法讀取最新遊戲設定，以下顯示預設值，實際數值請以遊戲內顯示為準。";
      note.className = "data-source warn";
    }
  }

  // 已讀過的部分定期重新讀取（伺服器快取 60 秒）：只更新讀過的，沒打開過的欄位不會讀
  function refreshGuide() {
    const loaded = [...parts.keys()];
    parts.clear();
    for (const p of loaded) loadPart(p).catch(() => {});
    if (!loaded.includes("summary")) loadSummary();
  }

  const STAT_IDS = ["stat-players", "s-players", "stat-servers", "s-servers", "stat-growing", "s-growing", "s-farms",
    "s-today", "s-last"];
  let hasStats = false;

  // 統計狀態：讀取中／即時／無法取得。失敗時不顯示假數字：保留上次真實數值但淡化，並清楚標示
  function setLive(kind, text) {
    for (const id of ["hero-live", "status-live"]) {
      const node = $(id);
      node.textContent = text;
      node.className = `live ${kind}`;
    }
  }

  async function loadStats() {
    try {
      const res = await fetch("/api/stats", { headers: { Accept: "application/json" }, cache: "no-store" });
      if (!res.ok) throw new Error(String(res.status));
      const s = await res.json();
      for (const [id, key] of [["stat-players", "players"], ["s-players", "players"], ["stat-servers", "servers"],
        ["s-servers", "servers"], ["stat-growing", "growing"], ["s-growing", "growing"], ["s-farms", "farms"],
        ["s-today", "actions_today"]]) {
        setText(id, num.format(s[key]));
      }
      setText("s-last", s.last_activity ? time.format(new Date(s.last_activity)) : "尚無紀錄");
      for (const id of STAT_IDS) $(id).classList.remove("loading");
      hasStats = true;
      document.querySelectorAll(".quick-stats, #status-grid").forEach((n) => n.classList.remove("stale"));
      setLive("ok", "即時");
      $("status-note").classList.remove("error");
      setText("status-note", `統計每 ${s.cached_seconds} 秒更新一次。最後更新：${time.format(new Date())}`);
    } catch (err) {
      for (const id of STAT_IDS) {
        $(id).classList.remove("loading");
        if (!hasStats) setText(id, "—");
      }
      if (hasStats) document.querySelectorAll(".quick-stats, #status-grid").forEach((n) => n.classList.add("stale"));
      setLive("bad", "暫時無法取得");
      $("status-note").classList.add("error");
      setText("status-note", hasStats
        ? "統計資料暫時無法取得，畫面上是上一次成功取得的數字，可能不是最新，稍後會自動重試。"
        : "統計資料暫時無法取得，稍後會自動重試。");
    }
  }

  // 手機選單
  function initMenu() {
    const btn = $("menu-btn");
    const nav = $("nav");
    const setOpen = (open) => {
      nav.classList.toggle("open", open);
      btn.setAttribute("aria-expanded", String(open));
      btn.setAttribute("aria-label", open ? "關閉選單" : "開啟選單");
    };
    btn.addEventListener("click", () => setOpen(!nav.classList.contains("open")));
    nav.addEventListener("click", (e) => { if (e.target.closest("a")) setOpen(false); });
    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape" && nav.classList.contains("open")) { setOpen(false); btn.focus(); }
    });
    document.addEventListener("click", (e) => {
      if (nav.classList.contains("open") && !e.target.closest("#topbar")) setOpen(false);
    });
  }

  // 導覽列：捲動後加背景，並標示目前所在的區塊
  function initScrollSpy() {
    const bar = $("topbar");
    const onScroll = () => bar.classList.toggle("scrolled", window.scrollY > 8);
    onScroll();
    window.addEventListener("scroll", onScroll, { passive: true });
    if (!("IntersectionObserver" in window)) return;
    const links = [...document.querySelectorAll("#nav a[href^='#']:not(.nav-cta)")];
    const byId = new Map(links.map((a) => [a.getAttribute("href").slice(1), a]));
    const visible = new Map();
    const observer = new IntersectionObserver((entries) => {
      for (const entry of entries) visible.set(entry.target.id, entry.isIntersecting ? entry.intersectionRatio : 0);
      let best = null;
      for (const [id, ratio] of visible) if (ratio > 0 && (!best || ratio > visible.get(best))) best = id;
      if (!best) return;
      for (const a of links) {
        const on = a === byId.get(best);
        a.classList.toggle("active", on);
        if (on) a.setAttribute("aria-current", "location"); else a.removeAttribute("aria-current");
      }
    }, { rootMargin: "-30% 0px -55% 0px", threshold: [0, 0.25, 0.5, 1] });
    for (const id of byId.keys()) {
      const section = $(id);
      if (section) observer.observe(section);
    }
  }

  // ---------- 操作手冊：教學中心（2026-12-18 改版） ----------
  // 左邊依分類列出各篇＋搜尋，右邊一次顯示一篇（上一篇／下一篇）；「一次看全部」切回全部展開。
  // 網址 #篇章 id（例如 #seedlab）直接打開那一篇；首頁功能卡片也依同樣的分類切換。
  const GUIDE_GROUPS = [
    ["🚀 新手入門", ["guide-quick", "guide-overview", "guide-plots", "guide-shop", "guide-sell", "progress", "reminder"]],
    ["🌱 作物與培育", ["guide-genetics", "fresh", "seedlab", "cellar", "machines", "academy", "weather", "beehive"]],
    ["🏭 養殖、加工與交易", ["guide-ranch", "guide-craft", "pets", "special-shop", "market", "orders", "caravan"]],
    ["🎣 釣魚與冒險", ["fishing", "boat", "pond", "fish-cup", "cave", "treasure", "ruins", "news"]],
    ["👥 群組與互動", ["guide-groups", "town", "stew", "guide-steal", "visit", "aid", "world-boss"]],
    ["🏆 活動與排行", ["guide-activities", "ranking", "race", "guild", "comeback"]],
  ];
  const OTHER_GROUP = "📚 其他";

  function guideTitle(d) {
    return d.querySelector("summary").textContent.trim();
  }

  function initGuide() {
    const list = $("guide-list");
    const toc = $("guide-toc");
    const filter = $("guide-filter");
    const note = $("guide-filter-note");
    const pager = $("guide-pager");
    const crumb = $("guide-crumb");
    if (!list || !toc) return;
    const sections = new Map([...list.querySelectorAll(":scope > details.guide[id]")].map((d) => [d.id, d]));
    const groups = GUIDE_GROUPS.map(([name, ids]) => [name, ids.filter((id) => sections.has(id))]);
    const grouped = new Set(groups.flatMap(([, ids]) => ids));
    const rest = [...sections.keys()].filter((id) => !grouped.has(id));
    if (rest.length) groups.push([OTHER_GROUP, rest]);
    const order = groups.flatMap(([, ids]) => ids);
    const groupOf = new Map(groups.flatMap(([name, ids]) => ids.map((id) => [id, name])));
    // 依分類的順序排列各篇（DOM 順序＝閱讀順序）
    for (const id of order) list.appendChild(sections.get(id));

    const links = new Map();
    for (const [name, ids] of groups) {
      const box = document.createElement("div");
      box.className = "toc-group";
      const title = document.createElement("p");
      title.className = "toc-group-title";
      title.textContent = name;
      const ul = document.createElement("ul");
      for (const id of ids) {
        const a = document.createElement("a");
        a.className = "toc-link";
        a.href = `#${id}`;
        a.textContent = guideTitle(sections.get(id));
        a.addEventListener("click", (e) => {
          e.preventDefault();
          history.replaceState(null, "", `#${id}`);
          show(id, true);
        });
        const li = document.createElement("li");
        li.appendChild(a);
        ul.appendChild(li);
        links.set(id, li);
      }
      box.append(title, ul);
      toc.appendChild(box);
    }

    let mode = "single"; // single：一次一篇；all：全部；search：搜尋結果
    let current = order[0];

    function pagerButton(id, label) {
      const a = document.createElement("a");
      a.className = "pager-btn";
      a.href = `#${id}`;
      const small = document.createElement("small");
      small.textContent = label;
      const b = document.createElement("span");
      b.textContent = guideTitle(sections.get(id));
      a.append(small, b);
      a.addEventListener("click", (e) => {
        e.preventDefault();
        history.replaceState(null, "", `#${id}`);
        show(id, true);
      });
      return a;
    }

    function render() {
      for (const [id, d] of sections) {
        if (mode === "single") d.hidden = id !== current;
        else if (mode === "all") d.hidden = false;
      }
      for (const [id, li] of links) {
        const a = li.firstChild;
        const on = mode === "single" && id === current;
        a.classList.toggle("active", on);
        if (on) a.setAttribute("aria-current", "page"); else a.removeAttribute("aria-current");
      }
      pager.replaceChildren();
      crumb.textContent = "";
      if (mode !== "single") return;
      crumb.textContent = `${groupOf.get(current)} › ${guideTitle(sections.get(current))}`;
      const i = order.indexOf(current);
      if (i > 0) pager.appendChild(pagerButton(order[i - 1], "← 上一篇"));
      if (i < order.length - 1) {
        const next = pagerButton(order[i + 1], "下一篇 →");
        next.classList.add("next");
        pager.appendChild(next);
      }
    }

    function show(id, scroll) {
      if (!sections.has(id)) return;
      if (filter.value) {
        filter.value = "";
        applyFilter();
      }
      mode = "single";
      current = id;
      const d = sections.get(id);
      d.open = true;
      render();
      if (scroll) $("guide").scrollIntoView({ block: "start" });
    }

    function applyFilter() {
      const words = filter.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
      if (!words.length) {
        note.hidden = true;
        for (const li of links.values()) li.hidden = false;
        toc.querySelectorAll(".toc-group").forEach((g) => { g.hidden = false; });
        if (mode === "search") mode = "single";
        render();
        return;
      }
      mode = "search";
      let shown = 0;
      for (const [id, d] of sections) {
        const match = words.every((w) => d.textContent.toLowerCase().includes(w));
        d.hidden = !match;
        links.get(id).hidden = !match;
        if (match) {
          shown += 1;
          // 關鍵字可能在收合的「完整規則與數值」裡，搜尋時一起展開
          d.querySelectorAll("details.guide-more").forEach((m) => { m.open = true; });
        }
      }
      toc.querySelectorAll(".toc-group").forEach((g) => { g.hidden = !g.querySelector("li:not([hidden])"); });
      note.hidden = false;
      note.textContent = shown ? `找到 ${shown} 篇，點左邊的標題只看那一篇。` : "沒有符合的內容，換個關鍵字試試。";
      render();
    }

    let timer = null;
    filter.addEventListener("input", () => {
      clearTimeout(timer);
      timer = setTimeout(applyFilter, 200);
    });
    $("guide-expand").addEventListener("click", () => {
      mode = "all";
      sections.forEach((d) => { d.open = true; });
      render();
    });
    $("guide-collapse").addEventListener("click", () => {
      filter.value = "";
      applyFilter();
      show(current, true);
    });

    const fromHash = () => {
      const id = decodeURIComponent(location.hash.slice(1));
      if (sections.has(id)) show(id, true);
    };
    window.addEventListener("hashchange", fromHash);
    // 同一個錨點再點一次不會觸發 hashchange（首頁功能卡片的「看手冊說明」）
    document.querySelectorAll("a.card-more").forEach((a) => {
      a.addEventListener("click", () => {
        if (a.hash === location.hash) show(a.hash.slice(1), true);
      });
    });
    const start = decodeURIComponent(location.hash.slice(1));
    if (sections.has(start)) show(start, true); else show(current, false);
    initCardTabs(groups);
  }

  // 首頁功能卡片：依手冊的分類切換（一次看一類，避免一長串卡片）
  function initCardTabs(groups) {
    const tabs = $("card-tabs");
    const box = $("feature-cards");
    if (!tabs || !box) return;
    const cards = [...box.querySelectorAll(":scope > .card")];
    const groupOf = new Map(groups.flatMap(([name, ids]) => ids.map((id) => [id, name])));
    const cardGroup = (c) => {
      const a = c.querySelector("a.card-more");
      return (a && groupOf.get(a.hash.slice(1))) || OTHER_GROUP;
    };
    const names = ["✨ 全部", ...groups.map(([name]) => name).filter((n) => cards.some((c) => cardGroup(c) === n))];
    const buttons = names.map((name, i) => {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "card-tab";
      b.setAttribute("role", "tab");
      const count = i === 0 ? cards.length : cards.filter((c) => cardGroup(c) === name).length;
      b.textContent = `${name} · ${count}`;
      b.addEventListener("click", () => select(i));
      tabs.appendChild(b);
      return b;
    });
    function select(i) {
      buttons.forEach((b, j) => b.setAttribute("aria-selected", String(i === j)));
      cards.forEach((c) => { c.hidden = i !== 0 && cardGroup(c) !== names[i]; });
    }
    select(1);
  }

  // ---------- 銀河星空背景 ----------
  // 三層星星＋銀河帶＋星雲，捲動時遠景移動慢、近景移動快（視差）；星星閃爍、偶爾出現流星。
  // 減少動態效果偏好：只畫靜態星空，不閃爍、不視差；分頁隱藏時暫停動畫。
  function galaxy() {
    const canvas = $("galaxy");
    const ctx = canvas && canvas.getContext && canvas.getContext("2d");
    if (!ctx) return;
    const reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    const LAYERS = [
      { speed: 0.04, density: 1 / 2600, size: [0.4, 0.9], alpha: [0.25, 0.6] },  // 遠景
      { speed: 0.10, density: 1 / 6500, size: [0.8, 1.4], alpha: [0.45, 0.85] }, // 中景
      { speed: 0.20, density: 1 / 26000, size: [1.3, 2.2], alpha: [0.7, 1] },     // 近景（較亮、有光暈）
    ];
    const TINTS = ["255,255,255", "255,244,224", "214,226,255", "255,226,240", "200,215,255"];
    const rand = (a, b) => a + Math.random() * (b - a);
    let w = 0;
    let h = 0;
    let dpr = 1;
    let layers = [];
    let band = null;
    let glow = null;
    let shooting = null;
    let nextShoot = 0;
    let mouseX = 0;
    let mouseY = 0;
    let running = false;

    // 近景亮星的光暈貼圖（預先畫好，每幀只貼圖）
    function makeGlow() {
      const c = document.createElement("canvas");
      c.width = c.height = 32;
      const g = c.getContext("2d");
      const grad = g.createRadialGradient(16, 16, 0, 16, 16, 16);
      grad.addColorStop(0, "rgba(255,255,255,0.9)");
      grad.addColorStop(0.25, "rgba(220,230,255,0.35)");
      grad.addColorStop(1, "rgba(200,210,255,0)");
      g.fillStyle = grad;
      g.fillRect(0, 0, 32, 32);
      return c;
    }

    // 銀河帶：斜向的發光帶，由色霧、細塵與暗帶組成，畫在比畫面高的離屏 canvas 上供捲動
    function makeBand() {
      const c = document.createElement("canvas");
      const bw = Math.ceil(w * dpr);
      const bh = Math.ceil(h * 1.8 * dpr);
      c.width = bw;
      c.height = bh;
      const g = c.getContext("2d");
      g.scale(dpr, dpr);
      const H = h * 1.8;
      g.translate(w / 2, H / 2);
      g.rotate(-0.42);
      const len = Math.hypot(w, H);
      const thick = Math.max(160, Math.min(w, h) * 0.32);
      g.globalCompositeOperation = "lighter";
      // 色霧：沿著帶狀分布的大小光團
      const hues = ["120,90,255", "90,140,255", "255,120,190", "255,200,150"];
      for (let i = 0; i < 70; i += 1) {
        const x = rand(-len / 2, len / 2);
        const y = rand(-thick / 2, thick / 2) * (0.4 + Math.random() * 0.6);
        const r = rand(thick * 0.25, thick * 0.9);
        const core = Math.abs(x) < len * 0.18 && Math.random() < 0.5;
        const color = core ? hues[3] : hues[Math.floor(Math.random() * 3)];
        const grad = g.createRadialGradient(x, y, 0, x, y, r);
        grad.addColorStop(0, `rgba(${color},${core ? 0.07 : 0.05})`);
        grad.addColorStop(1, `rgba(${color},0)`);
        g.fillStyle = grad;
        g.beginPath();
        g.arc(x, y, r, 0, Math.PI * 2);
        g.fill();
      }
      // 細塵：大量極小的星點，越靠近中線越密
      const dust = Math.floor((len * thick) / 260);
      for (let i = 0; i < dust; i += 1) {
        const x = rand(-len / 2, len / 2);
        const y = (Math.random() + Math.random() + Math.random() - 1.5) * thick * 0.55;
        g.fillStyle = `rgba(255,255,255,${rand(0.08, 0.5)})`;
        const s = rand(0.3, 1.1);
        g.fillRect(x, y, s, s);
      }
      // 暗帶：銀河中央的塵埃遮蔽
      g.globalCompositeOperation = "source-over";
      for (let i = 0; i < 26; i += 1) {
        const x = rand(-len / 2, len / 2);
        const y = rand(-thick * 0.08, thick * 0.08);
        const r = rand(thick * 0.08, thick * 0.22);
        const grad = g.createRadialGradient(x, y, 0, x, y, r);
        grad.addColorStop(0, "rgba(5,8,22,0.35)");
        grad.addColorStop(1, "rgba(5,8,22,0)");
        g.fillStyle = grad;
        g.beginPath();
        g.arc(x, y, r, 0, Math.PI * 2);
        g.fill();
      }
      return c;
    }

    function makeStars() {
      layers = LAYERS.map((L) => {
        const count = Math.round(w * h * 1.6 * L.density);
        const stars = [];
        for (let i = 0; i < count; i += 1) {
          stars.push({
            x: Math.random() * w,
            y: Math.random() * h * 1.6, // 比畫面高，捲動時循環
            r: rand(L.size[0], L.size[1]),
            a: rand(L.alpha[0], L.alpha[1]),
            tw: rand(0.6, 2.2),        // 閃爍速度
            ph: Math.random() * Math.PI * 2,
            fill: `rgb(${TINTS[Math.floor(Math.random() * TINTS.length)]})`, // 顏色字串只建一次（2026-12-21）
          });
        }
        return { ...L, stars };
      });
    }

    function resize() {
      dpr = Math.min(window.devicePixelRatio || 1, 2);
      w = window.innerWidth;
      h = window.innerHeight;
      canvas.width = Math.ceil(w * dpr);
      canvas.height = Math.ceil(h * dpr);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      makeStars();
      band = makeBand();
      draw(performance.now());
    }

    function draw(t) {
      const scroll = reduce ? 0 : window.scrollY;
      ctx.clearRect(0, 0, w, h);
      // 銀河帶：捲動速度介於遠景與中景之間
      const bandH = h * 1.8;
      const by = -((scroll * 0.07) % bandH);
      const mx = reduce ? 0 : mouseX * 6;
      ctx.drawImage(band, 0, 0, band.width, band.height, mx, by, w, bandH);
      ctx.drawImage(band, 0, 0, band.width, band.height, mx, by + bandH, w, bandH);
      const time = t / 1000;
      for (const L of layers) {
        const span = h * 1.6;
        const offY = scroll * L.speed;
        const offX = reduce ? 0 : mouseX * L.speed * 60;
        const offMY = reduce ? 0 : mouseY * L.speed * 40;
        for (const s of L.stars) {
          let y = (s.y - offY - offMY) % span;
          if (y < 0) y += span;
          if (y > h + 4) continue;
          const x = (s.x + offX + w) % w;
          const a = reduce ? s.a : s.a * (0.65 + 0.35 * Math.sin(time * s.tw + s.ph));
          if (s.r > 1.6) {
            ctx.globalAlpha = a * 0.6;
            const gs = s.r * 7;
            ctx.drawImage(glow, x - gs / 2, y - gs / 2, gs, gs);
          }
          ctx.globalAlpha = a;
          ctx.fillStyle = s.fill;
          if (s.r < 1) {
            ctx.fillRect(x, y, s.r * 1.4, s.r * 1.4);
          } else {
            ctx.beginPath();
            ctx.arc(x, y, s.r * 0.75, 0, Math.PI * 2);
            ctx.fill();
          }
        }
      }
      ctx.globalAlpha = 1;
      if (!reduce) drawShooting(t);
    }

    // 流星：每 5–12 秒一顆，斜向劃過畫面上半部
    function drawShooting(t) {
      if (!shooting && t > nextShoot) {
        const fromLeft = Math.random() < 0.5;
        shooting = {
          x: fromLeft ? rand(-50, w * 0.4) : rand(w * 0.6, w + 50),
          y: rand(-20, h * 0.35),
          vx: (fromLeft ? 1 : -1) * rand(9, 14),
          vy: rand(3.5, 6),
          life: 0,
          max: rand(55, 80),
        };
      }
      if (!shooting) return;
      const s = shooting;
      s.life += 1;
      s.x += s.vx;
      s.y += s.vy;
      const fade = Math.sin((s.life / s.max) * Math.PI);
      const tail = 14;
      const grad = ctx.createLinearGradient(s.x, s.y, s.x - s.vx * tail, s.y - s.vy * tail);
      grad.addColorStop(0, `rgba(255,255,255,${0.95 * fade})`);
      grad.addColorStop(0.3, `rgba(200,215,255,${0.45 * fade})`);
      grad.addColorStop(1, "rgba(200,215,255,0)");
      ctx.strokeStyle = grad;
      ctx.lineWidth = 1.6;
      ctx.lineCap = "round";
      ctx.beginPath();
      ctx.moveTo(s.x, s.y);
      ctx.lineTo(s.x - s.vx * tail, s.y - s.vy * tail);
      ctx.stroke();
      if (s.life >= s.max) {
        shooting = null;
        nextShoot = t + rand(5000, 12000);
      }
    }

    // 星雲與月亮：以 CSS transform 做較慢的視差（transform 不會觸發版面重排）
    const nebulaA = document.querySelector(".nebula-a");
    const nebulaB = document.querySelector(".nebula-b");
    const moon = $("moon");
    function parallaxDom() {
      if (reduce) return;
      const y = window.scrollY;
      nebulaA.style.transform = `translate3d(${mouseX * 14}px, ${-y * 0.05 + mouseY * 10}px, 0)`;
      nebulaB.style.transform = `translate3d(${mouseX * -18}px, ${-y * 0.09 + mouseY * -12}px, 0)`;
      moon.style.transform = `translate3d(${mouseX * -8}px, ${-y * 0.35}px, 0)`;
    }

    // 沒有捲動、滑鼠沒動、沒有流星時只要畫星星閃爍，降到約每秒 30 張省電；捲動或移動滑鼠時每張都畫（2026-12-21）
    let lastDraw = 0;
    let lastScroll = -1;
    let lastMouse = "";
    function frame(t) {
      if (!running) return;
      requestAnimationFrame(frame);
      const scroll = window.scrollY;
      const mouse = `${mouseX},${mouseY}`;
      const moving = scroll !== lastScroll || mouse !== lastMouse || shooting !== null; // 流星每張移動固定距離，飛過時也每張都畫
      if (!moving && t - lastDraw < 30) return;
      lastDraw = t;
      lastScroll = scroll;
      lastMouse = mouse;
      draw(t);
      parallaxDom();
    }

    function start() {
      if (running || reduce) return;
      running = true;
      requestAnimationFrame(frame);
    }

    glow = makeGlow();
    nextShoot = performance.now() + 2500;
    resize();
    canvas.parentElement.classList.add("ready");
    let resizeTimer = null;
    window.addEventListener("resize", () => {
      clearTimeout(resizeTimer);
      resizeTimer = setTimeout(resize, 150);
    });
    if (reduce) {
      // 靜態星空：只在尺寸改變時重畫
      return;
    }
    window.addEventListener("pointermove", (e) => {
      mouseX = e.clientX / w - 0.5;
      mouseY = e.clientY / h - 0.5;
    }, { passive: true });
    document.addEventListener("visibilitychange", () => {
      if (document.hidden) running = false; else start();
    });
    start();
  }

  galaxy();
  initMenu();
  initScrollSpy();
  initGuide();
  initLazyGuide();
  loadInfo();
  loadSummary();
  loadStats();
  // 統計每 30 秒更新；分頁隱藏時不讀取，切回分頁時立即更新（2026-11-16）
  setInterval(() => { if (!document.hidden) loadStats(); }, 30000);
  document.addEventListener("visibilitychange", () => { if (!document.hidden) loadStats(); });
  // 手冊數值：伺服器快取 60 秒，頁面每分鐘重新讀取已打開過的部分，切回分頁時也立即更新
  setInterval(() => { if (!document.hidden) refreshGuide(); }, 60000);
  document.addEventListener("visibilitychange", () => { if (!document.hidden) refreshGuide(); });
})();
