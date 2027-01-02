"use strict";

// ---------------------------------------------------------------------------
// WebSocket 連線管理（獨立、可注入，方便以 Node 測試斷線重連）
// ---------------------------------------------------------------------------
class MonitorConnection {
  constructor({ url, WebSocketImpl, setTimeoutImpl, clearTimeoutImpl, onStatus, onMessage }) {
    this.url = url;
    this.WebSocketImpl = WebSocketImpl;
    this.setTimeout = setTimeoutImpl;
    this.clearTimeout = clearTimeoutImpl;
    this.onStatus = onStatus;
    this.onMessage = onMessage;
    this.attempt = 0;
    this.timer = null;
    this.ws = null;
    this.paused = false;
  }

  static backoff(attempt) {
    return Math.min(15000, 1000 * 2 ** Math.max(0, attempt - 1));
  }

  connect() {
    this.onStatus(this.attempt === 0 ? "connecting" : "reconnecting", null);
    let ws;
    try {
      ws = new this.WebSocketImpl(this.url);
    } catch (err) {
      this.scheduleReconnect();
      return;
    }
    this.ws = ws;
    ws.onopen = () => {
      this.attempt = 0;
      this.onStatus("open", null);
    };
    ws.onmessage = (event) => {
      let msg;
      try {
        msg = JSON.parse(event.data);
      } catch (err) {
        return;
      }
      this.onMessage(msg);
    };
    ws.onclose = () => {
      if (this.ws === ws) this.scheduleReconnect();
    };
    ws.onerror = () => {
      // 錯誤之後瀏覽器一定會觸發 close，由 onclose 處理重連
    };
  }

  // 分頁切到背景時暫停：關閉連線、不重連，伺服器就不會為看不到的分頁持續查詢資料庫
  pause() {
    if (this.paused) return;
    this.paused = true;
    if (this.timer) this.clearTimeout(this.timer);
    this.timer = null;
    const ws = this.ws;
    this.ws = null; // 先清掉，onclose 才不會排程重連
    if (ws) {
      try {
        ws.close();
      } catch (err) {
        // 連線本來就斷了
      }
    }
    this.onStatus("paused", null);
  }

  // 回到前景：立即重新連線（連上後伺服器會馬上推送最新快照）
  resume() {
    if (!this.paused) return;
    this.paused = false;
    this.attempt = 0;
    this.connect();
  }

  scheduleReconnect() {
    if (this.paused) return;
    this.ws = null;
    this.attempt += 1;
    const delay = MonitorConnection.backoff(this.attempt);
    this.onStatus("closed", delay);
    if (this.timer) this.clearTimeout(this.timer);
    this.timer = this.setTimeout(() => {
      this.timer = null;
      this.connect();
    }, delay);
  }

  requestRefresh() {
    if (this.ws && this.ws.readyState === 1) this.ws.send("refresh");
  }
}

if (typeof module !== "undefined") {
  module.exports = { MonitorConnection };
}

// ---------------------------------------------------------------------------
// 儀表板 UI
// ---------------------------------------------------------------------------
if (typeof document !== "undefined") {
  const $ = (id) => document.getElementById(id);
  const TZ = "Asia/Taipei";
  const dtFmt = new Intl.DateTimeFormat("zh-TW", {
    timeZone: TZ, month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false,
  });
  const hourFmt = new Intl.DateTimeFormat("zh-TW", { timeZone: TZ, hour: "2-digit", minute: "2-digit", hour12: false });
  const numFmt = new Intl.NumberFormat("zh-TW");
  const EVENT_LABELS = {
    create_farm: "建立農場", buy_seed: "購買種子", plant: "種植", harvest: "收成", sell: "販售", upgrade: "擴建土地",
    buy_item: "購買道具", use_item: "使用道具", water: "澆水", clear: "清除乾枯", steal: "偷菜", stolen: "被偷",
    bind_group: "設定所屬群組", steal_blocked: "偷菜被阻止", defended: "防守成功", defense_place: "調整防守位置",
    build: "建造設施", buy_animal: "購買動物", feed_animal: "餵食動物", collect_animal: "收集動物產品",
    craft_start: "開始加工", craft_collect: "領取加工品", quest_reward: "任務獎勵", competition_reward: "競賽獎勵", admin_adjust: "管理員調整", ranking_reward: "排名獎勵",
    transfer_group: "轉移所屬群組", gamble: "賭場",
    explore: "山洞探索", build_machine: "製作機器", exchange: "假幣兌換", make_seed: "製造種子",
    fishing_buy: "購買釣具", fish_sell: "販售魚類", release_animal: "放生動物",
    boss_donate: "世界 Boss 捐獻", boss_reward: "世界 Boss 獎勵", rename_farm: "農場改名",
    checkin_reward: "每日簽到", achievement_reward: "成就獎勵", ruins_donate: "修復遺跡",
    ruins_guardian: "攻擊遺跡守護者", rumor_treasure: "傳聞寶藏",
    seed_lab: "種子實驗室", seed_share: "分享種子", aid_gift: "送禮", aid_water: "幫忙拔草",
    reputation_donate: "捐給農會", auction_bid: "拍賣出價", auction_refund: "拍賣退回", auction_win: "拍賣得標",
    fair_entry: "品評會報名", fair_reward: "品評會獎金", town_donate: "捐給小鎮",
  };

  const state = {
    snapshot: null,
    serverOffsetMs: 0, // 伺服器時間 - 本機時間，用於倒數計算
    selectedFarmId: null,
    detail: null,
    search: "",
    searchResult: null,
    lastSync: null,
    tab: null,
    ready: false, // init 完成後才在切換分頁時載入資料
  };

  const fmtTime = (iso) => (iso ? dtFmt.format(new Date(iso)) : "—");
  const fmtNum = (n) => numFmt.format(n);
  const serverNow = () => Date.now() + state.serverOffsetMs;

  function el(tag, opts = {}, children = []) {
    const node = document.createElement(tag);
    if (opts.className) node.className = opts.className;
    if (opts.text !== undefined) node.textContent = String(opts.text); // 一律使用 textContent，避免 XSS
    if (opts.colSpan) node.colSpan = opts.colSpan;
    for (const child of children) node.appendChild(child);
    return node;
  }
  const td = (text, className) => el("td", { text, className });

  function fmtDuration(totalSeconds) {
    const s = Math.max(0, Math.ceil(totalSeconds));
    const h = Math.floor(s / 3600);
    const m = Math.floor((s % 3600) / 60);
    const sec = s % 60;
    if (h) return `${h} 小時 ${m} 分 ${sec} 秒`;
    if (m) return `${m} 分 ${sec} 秒`;
    return `${sec} 秒`;
  }

  function goldCell(delta) {
    const cell = td(delta > 0 ? `+${fmtNum(delta)}` : delta < 0 ? `-${fmtNum(-delta)}` : "0", "num");
    if (delta > 0) cell.classList.add("pos");
    if (delta < 0) cell.classList.add("neg");
    return cell;
  }

  // 載入失敗與「沒有資料」要能區分：失敗訊息以錯誤樣式顯示，不會被誤認為空資料
  const isErrorText = (text) => /失敗|無法取得/.test(String(text));
  const emptyRow = (text, colSpan) => el("tr", {}, [
    el("td", { text, className: isErrorText(text) ? "empty is-error" : "empty", colSpan }),
  ]);

  // 長列表：tbody 設定 data-page-size 時自動分頁，設定 data-filter 時加上關鍵字篩選。
  // 每 3 秒的自動更新會保留目前的頁碼與篩選字。
  const pagers = {};

  function tableTools(tbody) {
    const wrap = tbody.closest(".table-wrap");
    let tools = wrap.previousElementSibling;
    if (tools && tools.classList.contains("table-tools")) return tools;
    tools = el("div", { className: "table-tools" });
    if (tbody.dataset.filter) {
      const input = el("input", { className: "table-filter" });
      input.type = "search";
      input.placeholder = tbody.dataset.filter;
      input.setAttribute("aria-label", tbody.dataset.filter);
      input.addEventListener("input", () => {
        const st = pagers[tbody.id];
        st.filter = input.value.trim().toLowerCase();
        st.page = 1;
        renderPage(tbody);
      });
      tools.appendChild(input);
    }
    const info = el("span", { className: "pager-info muted small" });
    const prev = el("button", { className: "pager-btn", text: "‹ 上一頁" });
    const next = el("button", { className: "pager-btn", text: "下一頁 ›" });
    prev.type = next.type = "button";
    prev.addEventListener("click", () => { pagers[tbody.id].page -= 1; renderPage(tbody); });
    next.addEventListener("click", () => { pagers[tbody.id].page += 1; renderPage(tbody); });
    tools.append(el("span", { className: "spacer" }), info, prev, next);
    wrap.before(tools);
    return tools;
  }

  function renderPage(tbody) {
    const st = pagers[tbody.id];
    const size = Number(tbody.dataset.pageSize);
    const matched = st.filter ? st.rows.filter((r) => r.textContent.toLowerCase().includes(st.filter)) : st.rows;
    const pages = Math.max(1, Math.ceil(matched.length / size));
    st.page = Math.min(Math.max(1, st.page), pages);
    const shown = matched.slice((st.page - 1) * size, st.page * size);
    const empty = st.filter && st.rows.length ? "沒有符合篩選條件的資料" : st.emptyText;
    tbody.replaceChildren(...(shown.length ? shown : [emptyRow(empty, st.colSpan)]));
    const tools = tableTools(tbody);
    const [info, prev, next] = [tools.querySelector(".pager-info"), ...tools.querySelectorAll(".pager-btn")];
    const filtered = st.filter ? `（篩選 ${matched.length} / ${st.rows.length}）` : "";
    info.textContent = matched.length ? `第 ${st.page} / ${pages} 頁・共 ${matched.length} 筆${filtered}` : "";
    prev.disabled = st.page <= 1;
    next.disabled = st.page >= pages;
    const showNav = pages > 1;
    prev.hidden = next.hidden = !showNav;
    tools.hidden = !showNav && !tbody.dataset.filter;
  }

  function replaceRows(tbody, rows, emptyText, colSpan) {
    if (!tbody.dataset.pageSize) {
      tbody.replaceChildren(...(rows.length ? rows : [emptyRow(emptyText, colSpan)]));
      return;
    }
    const st = (pagers[tbody.id] ||= { page: 1, filter: "" });
    Object.assign(st, { rows, emptyText, colSpan });
    renderPage(tbody);
  }

  // ---------- 狀態標籤 ----------
  const STATUS_TONES = {
    可收成: "good", 生長中: "info", 等待澆水: "warn", 已乾枯: "muted", 空地: "muted",
    偷菜成功: "bad", 進行中: "info", 已完成: "good", 已截止: "muted", 已取消: "bad", 已結算: "good",
    尚未開始: "muted", 待結算: "warn", 待餵食: "warn", 生產中: "info", 可收集: "good",
    加工中: "info", 待領取: "good", 已領取: "muted", 是: "good",
  };

  function badge(text, tone) {
    return el("span", { className: `badge ${tone || STATUS_TONES[text] || (text.startsWith("被") ? "good" : "neutral")}`, text });
  }

  const statusTd = (text, tone) => el("td", {}, [badge(text, tone)]);

  // ---------- 分頁導覽 ----------
  const TAB_META = {
    overview: ["儀表板", "即時營運狀態・資料來源：PostgreSQL・台灣時間（UTC+8）"],
    farms: ["農場監控", "所有農場的土地、作物與倉庫狀態，點選一列查看詳情"],
    groups: ["群組", "Discord 群組與成員；群組建立與成員管理由 Discord 端處理"],
    town: ["群組小鎮", "各群組的小鎮建築、捐款紀錄、自動捐款與動態；管理員可以調整建築"],
    market: ["玩家市集", "玩家賣場、最近的成交紀錄與成交特別多的玩家組合；管理員可以關閉賣場、重設標題"], // 2026-12-18 漏加，點了會跳回儀表板（2026-12-20 修正）
    players: ["玩家調整", "修改玩家金幣、等級、背包、土地、建築、動物，以及溫室、寵物、稱號、簽到、成就與圖鑑（需管理員）"],
    backpack: ["玩家背包", "查看玩家持有的種子、農產品、道具與限時效果"],
    crops: ["作物種類", "作物價格、生長時間、收成數量與停用狀態"],
    genetics: ["品質與突變", "作物品質機率、突變效果與實際統計"],
    animals: ["動物種類", "動物價格、生產週期、飼料與產品設定"],
    ranch: ["養殖與加工", "玩家飼養的動物、生產狀態與加工訂單"],
    fishing: ["釣魚管理", "釣魚數據、玩家釣魚紀錄、魚類與釣具管理、釣魚機率設定"],
    fisheco: ["釣魚經濟", "每天的釣魚收入與支出、各釣點賣魚金額、每人收入分布（需管理員）"], // 2026-12-21 釣魚深化第 10 批
    features: ["新功能設定", "每日簽到、寵物、特賣與升級、成就、探險與地下菇房的數值（需管理員；儲存後 Bot 最晚 10 秒內套用）"],
    events: ["限時活動", "加成活動的效果、排程與啟用狀態"],
    community: ["任務與競賽", "群組任務進度、群組競賽排名與結算"],
    worldboss: ["世界 Boss", "群組後勤活動：建立與控制 Boss、補給與獎勵設定、捐獻與領獎紀錄"],
    race: ["動物競賽", "賽程（排期、改時間、取消退費）、目前這一期的狀態、保底基金與所有數值設定（需管理員）"],
    leaderboard: ["排行榜", "總排行榜、群組內排行與群組總排行（名次以後端排序為準）"],
    rewards: ["排名獎勵", "每日／每週／每月排名獎勵規則與結算紀錄"],
    steals: ["偷菜與防守", "偷菜成功與被阻止紀錄、各農場防守設施"],
    logs: ["操作紀錄", "最新遊戲操作與管理員操作紀錄"],
  };
  const TABS = Object.keys(TAB_META);
  const TAB_ALIASES = { manage: "events" }; // 舊網址 #manage 仍可使用

  function showTab(name) {
    const tab = TABS.includes(name) ? name : TAB_ALIASES[name] || "overview";
    const [title, desc] = TAB_META[tab];
    $("page-title").textContent = title;
    $("page-desc").textContent = desc;
    document.title = `${title}｜農場即時監控`;
    closeDrawer();
    document.querySelectorAll("[data-tab-panel]").forEach((panel) => { panel.hidden = panel.dataset.tabPanel !== tab; });
    document.querySelectorAll("#tabs [data-tab]").forEach((b) => {
      const on = b.dataset.tab === tab;
      b.classList.toggle("on", on);
      if (on) b.setAttribute("aria-current", "page"); else b.removeAttribute("aria-current");
    });
    if (location.hash !== `#${tab}`) history.replaceState(null, "", `#${tab}`);
    const changed = state.tab !== tab;
    state.tab = tab;
    if (changed && state.ready) refreshExtras(true);
  }

  function initTabs() {
    document.querySelectorAll("#tabs [data-tab]").forEach((b) => b.addEventListener("click", async () => {
      // 目前分頁有未儲存的修改時先確認（2026-11-16）
      const current = document.querySelector(`[data-tab-panel="${state.tab}"]`);
      if (b.dataset.tab !== state.tab && current && !await confirmDiscard(current, "切換分頁")) return;
      showTab(b.dataset.tab);
      window.scrollTo({ top: 0 });
    }));
    window.addEventListener("hashchange", () => { showTab(location.hash.slice(1)); window.scrollTo({ top: 0 }); });
    initSidebar();
    showTab(location.hash.slice(1));
  }

  // ---------- 側邊欄：桌面可收合（記住偏好），窄螢幕改為抽屜 ----------
  const SIDEBAR_KEY = "farmgm.sidebarCollapsed";
  const drawerMode = () => window.matchMedia("(max-width: 960px)").matches;

  function closeDrawer() {
    const shell = $("app-shell");
    if (!shell.classList.contains("drawer-open")) return;
    shell.classList.remove("drawer-open");
    $("drawer-backdrop").hidden = true;
    $("drawer-open").setAttribute("aria-expanded", "false");
    $("drawer-open").focus();
  }

  function initSidebar() {
    const shell = $("app-shell");
    const collapseBtn = $("sidebar-collapse");
    const setCollapsed = (on) => {
      shell.classList.toggle("collapsed", on);
      collapseBtn.setAttribute("aria-expanded", String(!on));
      const label = on ? "展開側邊欄" : "收合側邊欄";
      collapseBtn.setAttribute("aria-label", label);
      collapseBtn.title = label;
    };
    try { setCollapsed(localStorage.getItem(SIDEBAR_KEY) === "1"); } catch (e) { setCollapsed(false); }
    collapseBtn.addEventListener("click", () => {
      const on = !shell.classList.contains("collapsed");
      setCollapsed(on);
      try { localStorage.setItem(SIDEBAR_KEY, on ? "1" : "0"); } catch (e) { /* 無法儲存時只影響本次 */ }
    });
    $("drawer-open").addEventListener("click", () => {
      shell.classList.add("drawer-open");
      $("drawer-backdrop").hidden = false;
      $("drawer-open").setAttribute("aria-expanded", "true");
      const current = document.querySelector("#tabs button.on") || document.querySelector("#tabs button");
      current.focus();
    });
    $("drawer-close").addEventListener("click", closeDrawer);
    $("drawer-backdrop").addEventListener("click", closeDrawer);
    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape" && drawerMode()) closeDrawer();
      if (e.key === "Escape" && $("admin-menu").open) { $("admin-menu").open = false; }
    });
    // 點選管理員選單以外的地方時關閉選單
    document.addEventListener("click", (e) => {
      const menu = $("admin-menu");
      if (menu.open && !menu.contains(e.target)) menu.open = false;
    });
    // 頂部搜尋：前往農場監控並套用搜尋字
    $("top-search").addEventListener("keydown", (e) => {
      if (e.key !== "Enter") return;
      const q = e.target.value.trim().slice(0, 40);
      $("farm-search").value = q;
      state.search = q;
      showTab("farms");
      loadSearch();
    });
  }

  // ---------- 玩家搜尋（輸入名稱或 ID，從建議清單選擇） ----------
  // 建議清單的值為「#ID 名稱」；也接受完整名稱、「#ID」或純數字 ID。
  // 先比對建議清單與完整名稱，避免名稱以數字開頭（例如「8888」或「8888號農夫」）被誤當成別人的 ID。
  function pickedPlayerId(input, players) {
    const v = input.value.trim();
    if (!v) return null;
    const label = players.find((p) => playerLabel(p) === v);
    if (label) return label.player_id;
    const exact = players.filter((p) => p.player_name === v);
    if (exact.length === 1) return exact[0].player_id;
    if (exact.length > 1) return undefined; // 同名玩家：請從建議清單選擇
    const m = v.match(/^#?(\d+)$/);
    return m ? Number(m[1]) : undefined; // undefined = 無法辨識
  }

  function fillDatalist(id, players) {
    $(id).replaceChildren(...players.map((p) => {
      const opt = document.createElement("option");
      opt.value = playerLabel(p); // value 屬性為純文字，不解析 HTML
      return opt;
    }));
  }

  // ---------- 連線狀態 ----------
  function setStatus(kind, text) {
    const pill = $("conn-status");
    pill.textContent = text;
    pill.className = `pill ${kind === "ok" ? "pill-ok" : kind === "bad" ? "pill-bad" : "pill-wait"}`;
  }

  function showError(message) {
    const banner = $("error-banner");
    banner.textContent = message;
    banner.hidden = !message;
  }

  // ---------- 提示訊息（Toast）：管理操作的成功／失敗結果；自動更新不會清掉 ----------
  const TOAST_ICONS = { good: "i-check", bad: "i-alert", warn: "i-alert", info: "i-info" };
  const TOAST_TITLES = { good: "已完成", bad: "操作失敗", warn: "請注意", info: "提示" };

  function toast(message, kind = "info") {
    const close = el("button", {});
    close.type = "button";
    close.setAttribute("aria-label", "關閉提示");
    close.appendChild(iconEl("i-x"));
    const node = el("div", { className: `toast ${kind}` }, [
      iconEl(TOAST_ICONS[kind] || "i-info"),
      el("div", {}, [el("strong", { text: TOAST_TITLES[kind] || "提示" }), el("span", { text: message })]),
      close,
    ]);
    node.setAttribute("role", kind === "bad" ? "alert" : "status");
    const remove = () => node.remove();
    close.addEventListener("click", remove);
    $("toasts").appendChild(node);
    while ($("toasts").children.length > 4) $("toasts").firstChild.remove();
    setTimeout(remove, kind === "bad" ? 9000 : 5000);
  }

  // 表單下方的結果訊息：同時以文字與樣式（✓／✕）區分成功與失敗
  function setNote(id, text, kind) {
    const note = $(id);
    note.textContent = text;
    note.classList.toggle("ok", kind === "good");
    note.classList.toggle("bad", kind === "bad");
  }

  // ---------- 確認對話框：取代 window.confirm／prompt，可顯示調整前後與要求填寫原因 ----------
  let lastClicked = null; // 最近點擊的按鈕，用於顯示送出中狀態

  function confirmDialog({ title, message, diff, confirmText = "確認", danger = false, reason = null }) {
    const dlg = $("confirm-dialog");
    const opener = lastClicked;
    $("cd-title").textContent = title;
    $("cd-message").textContent = message || "";
    $("cd-message").hidden = !message;
    dlg.classList.toggle("danger", danger);
    $("cd-ok").textContent = confirmText;
    $("cd-ok").className = danger ? "danger-solid" : "primary";
    const diffTable = $("cd-diff");
    diffTable.hidden = !diff;
    diffTable.tBodies[0].replaceChildren(...(diff || []).map(([k, a, b]) => el("tr", {}, [td(k), td(a), td(b)])));
    const reasonBox = $("cd-reason-box");
    const reasonInput = $("cd-reason");
    const reasonError = $("cd-reason-error");
    reasonBox.hidden = !reason;
    reasonInput.value = "";
    reasonError.hidden = true;
    reasonInput.classList.remove("invalid");
    if (reason) $("cd-reason-label").textContent = reason.label;
    return new Promise((resolve) => {
      const finish = (ok) => {
        $("cd-ok").removeEventListener("click", onOk);
        $("cd-cancel").removeEventListener("click", onCancel);
        dlg.removeEventListener("cancel", onCancel);
        dlg.close();
        lastClicked = ok ? opener : null; // 送出中狀態顯示在原本的按鈕上
        if (opener && opener.isConnected) opener.focus();
        resolve(ok ? { ok: true, reason: reasonInput.value.trim() } : { ok: false });
      };
      const onOk = () => {
        if (reason) {
          const len = reasonInput.value.trim().length;
          if (len < reason.min || len > reason.max) {
            reasonError.textContent = `請填寫原因（${reason.min}–${reason.max} 字），目前 ${len} 字。`;
            reasonError.hidden = false;
            reasonInput.classList.add("invalid");
            reasonInput.focus();
            return;
          }
        }
        finish(true);
      };
      const onCancel = (e) => { if (e) e.preventDefault(); finish(false); };
      $("cd-ok").addEventListener("click", onOk);
      $("cd-cancel").addEventListener("click", onCancel);
      dlg.addEventListener("cancel", onCancel); // Esc
      dlg.showModal();
      (reason ? reasonInput : $("cd-cancel")).focus(); // 預設焦點在安全的選項
    });
  }

  // ---------- 送出中狀態：防止重複點擊造成重複提交 ----------
  function trackClicks() {
    document.addEventListener("click", (e) => {
      const btn = e.target.closest("button");
      if (btn && !btn.closest("#confirm-dialog")) lastClicked = btn;
    }, true);
  }

  function markBusy() {
    const btn = lastClicked;
    lastClicked = null;
    if (!btn || btn.disabled) return () => {};
    btn.disabled = true;
    btn.classList.add("is-busy");
    btn.setAttribute("aria-busy", "true");
    return () => {
      btn.disabled = false;
      btn.classList.remove("is-busy");
      btn.removeAttribute("aria-busy");
    };
  }

  // ---------- 表單即時驗證：指出哪個欄位有問題、如何修正（最終仍以後端驗證為準） ----------
  function fieldMessage(input) {
    const v = input.validity;
    if (v.valid) return "";
    if (v.valueMissing) return "此欄位為必填。";
    if (v.badInput) return "請輸入有效的數字。";
    if (v.rangeUnderflow) return `不可小於 ${input.min}。`;
    if (v.rangeOverflow) return `不可大於 ${input.max}。`;
    if (v.stepMismatch) return input.step === "1" || !input.step ? "必須是整數。" : `最小單位為 ${input.step}。`;
    if (v.patternMismatch) return input.dataset.patternHint || "格式不正確。";
    if (v.tooLong) return `最多 ${input.maxLength} 字。`;
    return "輸入內容不正確。";
  }

  function checkField(input) {
    if (!input.matches("input, select") || input.type === "checkbox" || input.type === "search") return true;
    const msg = input.disabled ? "" : fieldMessage(input);
    const label = input.closest("label");
    let err = label && label.querySelector(".field-error");
    if (msg && label && !err) {
      err = el("span", { className: "field-error" });
      err.id = `${input.id || `f${Math.random().toString(36).slice(2)}`}-err`;
      label.appendChild(err);
    }
    if (err) {
      err.textContent = msg;
      err.hidden = !msg;
    }
    input.classList.toggle("invalid", Boolean(msg));
    if (msg && err) input.setAttribute("aria-describedby", err.id); else input.removeAttribute("aria-describedby");
    input.setAttribute("aria-invalid", String(Boolean(msg)));
    return !msg;
  }

  // 送出前檢查整個表單；有錯時聚焦第一個錯誤欄位
  function validateForm(container) {
    let first = null;
    container.querySelectorAll("input, select").forEach((input) => {
      if (input.closest("[hidden]")) return;
      if (!checkField(input) && !first) first = input;
    });
    if (first) first.focus();
    return !first;
  }

  function initFormValidation() {
    const main = document.querySelector("main");
    // 輸入時只清除已顯示的錯誤；離開欄位時才顯示新錯誤，避免邊打字邊跳錯誤
    main.addEventListener("input", (e) => {
      if (e.target.classList.contains("invalid")) checkField(e.target);
      markDirty(e.target);
    });
    main.addEventListener("change", (e) => markDirty(e.target));
    main.addEventListener("focusout", (e) => {
      // 焦點移到按鈕時不顯示（錯誤訊息會推動版面，使按鈕點擊落空）；送出時會完整檢查
      if (e.relatedTarget && e.relatedTarget.matches("button")) return;
      if (e.target.closest(".form-grid") && e.target.value !== "") checkField(e.target);
    });
    window.addEventListener("beforeunload", (e) => {
      if (document.querySelector(DIRTY_SELECTOR)) {
        e.preventDefault();
        e.returnValue = ""; // 瀏覽器顯示「尚有未儲存的變更」提示
      }
    });
  }

  // ---------- 未儲存變更 ----------
  // 表單、新功能設定卡片、調整玩家區（2026-11-16 加入）有還沒儲存的修改
  const DIRTY_SELECTOR = "details.form-box.dirty, details.feature-card.dirty, #pa-body.dirty";

  // 離開有未儲存修改的畫面前先確認；scope 為 null 時檢查整頁。回傳 true = 可以離開
  async function confirmDiscard(scope, what) {
    const root = scope || document;
    const dirty = root.matches && root.matches(DIRTY_SELECTOR) ? [root] : [...root.querySelectorAll(DIRTY_SELECTOR)];
    if (!dirty.length) return true;
    const answer = await confirmDialog({
      title: "放棄未儲存的修改？",
      message: `這個畫面有還沒儲存的修改，${what}後這些修改會消失。`,
      confirmText: "放棄修改", danger: true,
    });
    return answer.ok;
  }

  function markDirty(target) {
    // 調整玩家區：任何輸入欄位變更都算（儲存或重新載入玩家後重建，自動清除）
    const pa = target.closest && target.closest("#pa-body");
    if (pa && target.matches("input, select, textarea") && !target.closest("#confirm-dialog")) pa.classList.add("dirty");
    const box = target.closest && target.closest("details.form-box");
    if (box && target.closest(".form-grid, #rr-rewards")) box.classList.add("dirty");
    // 新功能設定的每個區塊各自標示；儲存後重建該區塊即清除
    const card = target.closest && target.closest("details.feature-card");
    if (card && target.matches("input, select, textarea")) card.classList.add("dirty");
  }

  function clearDirty(boxId) {
    const box = $(boxId);
    box.classList.remove("dirty");
    box.querySelectorAll(".invalid").forEach((n) => n.classList.remove("invalid"));
    box.querySelectorAll(".field-error").forEach((n) => { n.hidden = true; });
  }

  // 資料庫錯誤時清空數值，不顯示任何非即時或虛構的資料
  function clearData(reason) {
    state.snapshot = null;
    document.querySelectorAll("[data-key], [data-derived], [data-sub]").forEach((n) => { n.textContent = "—"; });
    $("plot-status-bar").replaceChildren();
    $("recent-activity").replaceChildren(el("li", { className: "empty-state is-error", text: reason }));
    replaceRows($("farm-rows"), [], reason, 13);
    for (const id of ["group-rows", "lb-rows", "steal-rows", "def-rows", "ranch-rows", "animal-rows", "order-rows",
      "quest-rows", "comp-rows", "admin-action-rows", "group-member-rows"]) {
      replaceRows($(id), [], reason, 13);
    }
    $("group-detail").hidden = true;
    $("bp-body").replaceChildren(el("p", { className: "muted", text: reason }));
    replaceRows($("tx-rows"), [], reason, 8);
    for (const id of ["chart-crops", "chart-activity", "chart-gold"]) {
      $(id).replaceChildren(el("div", { className: "chart-empty", text: reason }));
    }
    $("farm-detail").hidden = true;
  }

  // ---------- 渲染 ----------
  // 數值改變時加上短暫的強調動畫（減少動態效果偏好由 CSS 處理）
  function setNumber(node, v) {
    const text = typeof v === "number" ? fmtNum(v) : "—";
    if (node.textContent === text) return;
    const changed = node.textContent !== "—";
    node.textContent = text;
    if (changed) {
      node.classList.remove("bump");
      void node.offsetWidth; // 重新觸發動畫
      node.classList.add("bump");
    }
  }

  const PLOT_STATES = [
    ["empty", "st-empty", "空地"], ["waiting_water", "st-water", "等待澆水"], ["growing", "st-grow", "生長中"],
    ["ready", "st-ready", "可收成"], ["withered", "st-wither", "已乾枯"],
  ];

  function renderSummary(summary) {
    document.querySelectorAll("[data-key]").forEach((n) => setNumber(n, summary[n.dataset.key]));
    // 以下皆由同一份真實統計推導，不另外估算
    const s = summary;
    const empty = Math.max(0, s.plots - s.waiting_water - s.growing - s.ready - s.withered);
    const counts = { ...s, empty };
    document.querySelectorAll("[data-derived]").forEach((n) => setNumber(n, counts[n.dataset.derived]));
    const subs = {
      players: `分布於 ${fmtNum(s.groups)} 個群組`,
      farms: `共 ${fmtNum(s.plots)} 格土地`,
      total_gold: s.farms ? `平均每座農場 ${fmtNum(Math.round(s.total_gold / s.farms))}` : "尚無農場",
      transactions_today: "台灣時間今日 00:00 起累計",
    };
    document.querySelectorAll("[data-sub]").forEach((n) => { n.textContent = subs[n.dataset.sub] || "—"; });
    const bar = $("plot-status-bar");
    const total = PLOT_STATES.reduce((sum, [key]) => sum + counts[key], 0);
    bar.setAttribute("aria-label", total
      ? `土地狀態分布：${PLOT_STATES.map(([key, , label]) => `${label} ${counts[key]} 格`).join("、")}`
      : "目前沒有土地");
    bar.replaceChildren(...(total ? PLOT_STATES.filter(([key]) => counts[key] > 0).map(([key, cls, label]) => {
      const seg = el("span", { className: cls });
      seg.style.width = `${(counts[key] / total) * 100}%`; // CSSOM 設定樣式，不違反 CSP
      bindTooltip(seg, `${label}：${fmtNum(counts[key])} 格（${Math.round((counts[key] / total) * 100)}%）`);
      return seg;
    }) : []));
  }

  // ---------- 儀表板：最新遊戲活動 ----------
  const EVENT_TONES = {
    harvest: "good", sell: "good", collect_animal: "good", craft_collect: "good", quest_reward: "good",
    competition_reward: "good", ranking_reward: "good", create_farm: "info", steal: "bad", stolen: "bad",
    steal_blocked: "info", defended: "info", admin_adjust: "warn", gamble: "warn",
    explore: "good", exchange: "good",
  };
  const EVENT_ICONS = {
    harvest: "i-sprout", plant: "i-sprout", buy_seed: "i-sprout", water: "i-droplet", sell: "i-coins",
    create_farm: "i-barn", steal: "i-shield", stolen: "i-shield", steal_blocked: "i-shield", defended: "i-shield",
    defense_place: "i-shield", buy_animal: "i-paw", feed_animal: "i-paw", collect_animal: "i-paw",
    craft_start: "i-factory", craft_collect: "i-factory", build: "i-factory", quest_reward: "i-flag",
    competition_reward: "i-trophy", ranking_reward: "i-trophy", admin_adjust: "i-user-cog", gamble: "i-coins",
    explore: "i-flag", build_machine: "i-factory", exchange: "i-coins", make_seed: "i-sprout",
  };

  function iconEl(id) {
    const svg = document.createElementNS(SVG_NS, "svg");
    svg.setAttribute("class", "icon");
    svg.setAttribute("aria-hidden", "true");
    const use = document.createElementNS(SVG_NS, "use");
    use.setAttribute("href", `#${id}`);
    svg.appendChild(use);
    return svg;
  }

  function renderRecentActivity(txs) {
    const list = $("recent-activity");
    if (!txs.length) {
      list.replaceChildren(el("li", { className: "empty-state", text: "目前還沒有遊戲操作紀錄" }));
      return;
    }
    list.replaceChildren(...txs.slice(0, 8).map((t) => {
      const tone = EVENT_TONES[t.event_type] || "";
      const label = EVENT_LABELS[t.event_type] || t.event_type;
      const side = el("div", { className: "act-side" });
      if (t.gold_delta) {
        side.appendChild(el("span", {
          className: t.gold_delta > 0 ? "pos" : "neg",
          text: `${t.gold_delta > 0 ? "+" : "-"}${fmtNum(Math.abs(t.gold_delta))} 金幣`,
        }));
      }
      side.appendChild(el("span", { text: fmtTime(t.created_at) }));
      return el("li", { className: "activity" }, [
        el("span", { className: `act-icon ${tone}` }, [iconEl(EVENT_ICONS[t.event_type] || "i-activity")]),
        el("div", { className: "act-main" }, [
          el("div", { className: "act-title" }, [badge(label, tone || "neutral"), el("span", { text: `${t.player_name}・${t.farm_name}` })]),
          el("div", { className: "act-desc", text: t.description || "—" }),
        ]),
        side,
      ]);
    }));
  }

  // ---------- 儀表板：營運活動（限時活動、任務、競賽；皆來自 API） ----------
  async function loadOverview() {
    const status = $("ops-status");
    try {
      const [catalog, quests, comps] = await Promise.all([
        fetchJson("/api/monitor/catalog"), fetchJson("/api/monitor/quests?limit=200"),
        fetchJson("/api/monitor/competitions?limit=200"),
      ]);
      const activeEvents = catalog.events.filter((e) => e.enabled && e.active_now);
      $("ops-events").textContent = fmtNum(activeEvents.length);
      $("ops-quests").textContent = fmtNum(quests.filter((q) => q.state === "active").length);
      $("ops-comps").textContent = fmtNum(comps.filter((c) => c.state === "active").length);
      $("ops-event-list").replaceChildren(...(activeEvents.length
        ? activeEvents.map((e) => el("li", { className: "chip", text: `${e.name}｜${e.effects_text}` }))
        : [el("li", { className: "muted small", text: "目前沒有生效中的限時活動" })]));
      status.textContent = `更新於 ${hourFmt.format(new Date())}`;
      status.classList.remove("is-error");
    } catch (err) {
      for (const id of ["ops-events", "ops-quests", "ops-comps"]) $(id).textContent = "—";
      $("ops-event-list").replaceChildren(el("li", { className: "small is-error", text: `營運活動載入失敗：${err.message}` }));
      status.textContent = "載入失敗";
      status.classList.add("is-error");
    }
  }

  function renderFarms() {
    const source = state.search ? state.searchResult : state.snapshot && state.snapshot.farms;
    if (!source) return;
    const note = $("farm-note");
    note.hidden = source.total <= source.items.length;
    note.textContent = `共 ${source.total} 座農場，列表只載入前 ${source.items.length} 座；請使用上方搜尋找到其他農場。`;
    const rows = source.items.map((f) => {
      const tr = el("tr", { className: "clickable" }, [
        td(f.player_name), td(f.farm_name), td(f.home_group_name ? `#${f.home_group_id} ${f.home_group_name}` : "未設定"),
        td(f.level, "num"), td(fmtNum(f.gold), "num"),
        td(f.plots, "num"), td(f.empty, "num"), td(f.waiting_water, "num"), td(f.growing, "num"),
        td(f.ready, "num"), td(f.withered, "num"),
        td(`${f.warehouse_used}/${f.warehouse_capacity}`, "num"), td(fmtTime(f.updated_at)),
      ]);
      if (f.farm_id === state.selectedFarmId) tr.classList.add("selected");
      tr.tabIndex = 0;
      tr.addEventListener("click", () => selectFarm(f.farm_id));
      tr.addEventListener("keydown", (e) => { if (e.key === "Enter") selectFarm(f.farm_id); });
      return tr;
    });
    replaceRows($("farm-rows"), rows, state.search ? "找不到符合的農場" : "目前沒有農場", 13);
  }

  function renderTransactions(txs) {
    const rows = txs.map((t) => el("tr", {}, [
      td(fmtTime(t.created_at)), td(t.player_name), td(t.farm_name), td(EVENT_LABELS[t.event_type] || t.event_type),
      td(t.item_code || "—"), td(t.quantity, "num"), goldCell(t.gold_delta), td(t.description, "wrap"),
    ]));
    replaceRows($("tx-rows"), rows, "目前沒有操作紀錄", 8);
    renderRecentActivity(txs);
  }

  function renderDetail() {
    const d = state.detail;
    const panel = $("farm-detail");
    if (!d) { panel.hidden = true; return; }
    panel.hidden = false;
    $("detail-title").textContent = `${d.farm_name}（${d.player_name}）`;
    $("detail-meta").textContent =
      `等級 ${d.level}　金幣 ${fmtNum(d.gold)}　倉庫 ${d.warehouse_used}/${d.warehouse_capacity}　最近更新 ${fmtTime(d.updated_at)}`;
    $("detail-inventory").textContent = d.inventory.length
      ? d.inventory.map((i) => `${i.item_code} × ${i.quantity}`).join("　")
      : "（空的）";
    renderPlots();
  }

  // 剩餘時間依真實 ready_at 與伺服器時間計算，每秒更新一次
  function renderPlots() {
    const d = state.detail;
    if (!d) return;
    const now = serverNow();
    const rows = d.plots.map((p) => {
      // 與後端相同的規則：依真實時間即時結算狀態
      let remaining = "—";
      let status = "空地";
      if (p.crop_code && !p.watered_at) {
        status = "等待澆水";
      } else if (p.crop_code) {
        const left = (new Date(p.ready_at).getTime() - now) / 1000;
        if (left > 0) {
          status = "生長中";
          remaining = fmtDuration(left);
        } else {
          status = now >= new Date(p.wither_at).getTime() ? "已乾枯" : "可收成";
        }
      }
      const statusCell = statusTd(status);
      if (p.fertilized) statusCell.append(" ", badge("已施肥", "info"));
      const tr = el("tr", {}, [
        td(p.plot_number, "num"), td(p.crop_name || "—"), td(fmtTime(p.planted_at)), td(fmtTime(p.watered_at)),
        td(fmtTime(p.ready_at)), td(remaining), td(p.remaining_quantity ?? "—", "num"), statusCell,
      ]);
      if (status === "可收成") tr.classList.add("ready");
      if (status === "已乾枯") tr.classList.add("withered");
      return tr;
    });
    replaceRows($("plot-rows"), rows, "沒有土地資料", 8);
  }

  // ---------- 圖表（SVG，資料皆來自資料庫快照） ----------
  const SVG_NS = "http://www.w3.org/2000/svg";
  function svgEl(tag, attrs = {}, text) {
    const node = document.createElementNS(SVG_NS, tag);
    for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, v);
    if (text !== undefined) node.textContent = String(text);
    return node;
  }

  const tooltip = () => $("tooltip");
  function bindTooltip(node, text) {
    node.addEventListener("mousemove", (e) => {
      const tip = tooltip();
      tip.textContent = text;
      tip.hidden = false;
      tip.style.left = `${Math.min(e.clientX + 12, window.innerWidth - tip.offsetWidth - 8)}px`;
      tip.style.top = `${e.clientY + 12}px`;
    });
    node.addEventListener("mouseleave", () => { tooltip().hidden = true; });
  }

  function niceMax(v) {
    if (v <= 4) return 4;
    const mag = 10 ** Math.floor(Math.log10(v));
    const step = [1, 2, 2.5, 5, 10].find((s) => s * mag * 4 >= v) || 10;
    return step * mag * 4;
  }

  const W = 320, H = 190, PAD = { l: 44, r: 8, t: 8, b: 26 };

  function axes(svg, max, fmt = fmtNum, min = 0) {
    for (let i = 0; i <= 4; i++) {
      const v = min + ((max - min) / 4) * i;
      const y = PAD.t + (H - PAD.t - PAD.b) * (1 - i / 4);
      svg.appendChild(svgEl("line", { class: "gridline", x1: PAD.l, x2: W - PAD.r, y1: y, y2: y }));
      svg.appendChild(svgEl("text", { class: "axis", x: PAD.l - 6, y: y + 4, "text-anchor": "end" }, fmt(v)));
    }
  }

  // 圓角只在資料端（上方），底部貼齊基線
  function barPath(x, y, w, h) {
    if (h <= 0) return "";
    const r = Math.min(4, w / 2, h);
    return `M${x},${y + h}V${y + r}Q${x},${y} ${x + r},${y}H${x + w - r}Q${x + w},${y} ${x + w},${y + r}V${y + h}Z`;
  }

  function renderCropChart(crops) {
    const box = $("chart-crops");
    const total = crops.reduce((s, c) => s + c.growing + c.ready, 0);
    if (!total) {
      box.replaceChildren(el("div", { className: "chart-empty", text: "目前沒有種植中的作物" }));
      return;
    }
    const svg = svgEl("svg", { viewBox: `0 0 ${W} ${H}`, role: "img", "aria-label": "各作物生長中與可收成數量" });
    const max = niceMax(Math.max(...crops.map((c) => Math.max(c.growing, c.ready))));
    axes(svg, max);
    const plotH = H - PAD.t - PAD.b;
    const groupW = (W - PAD.l - PAD.r) / crops.length;
    const barW = Math.min(22, groupW / 3);
    const labelW = Math.max(...crops.map((c) => [...c.name].length)) * 12 + 4; // 軸文字 12px，每字約 12 單位
    const labelEvery = Math.max(1, Math.ceil(labelW / groupW));
    crops.forEach((c, i) => {
      const gx = PAD.l + groupW * i + groupW / 2;
      [[c.growing, "bar1", -barW - 1], [c.ready, "bar2", 1]].forEach(([v, cls, dx]) => {
        const h = (v / max) * plotH;
        svg.appendChild(svgEl("path", { class: cls, d: barPath(gx + dx, PAD.t + plotH - h, barW, h) }));
      });
      if (i % labelEvery === 0) { // 作物多時隔幾個才顯示名稱，避免文字互相重疊（完整名稱在提示框）
        svg.appendChild(svgEl("text", { class: "axis", x: gx, y: H - 8, "text-anchor": "middle" }, c.name));
      }
      const hit = svgEl("rect", { class: "hit", x: gx - groupW / 2, y: PAD.t, width: groupW, height: plotH });
      bindTooltip(hit, `${c.name}\n生長中：${c.growing}\n可收成：${c.ready}`);
      svg.appendChild(hit);
    });
    box.replaceChildren(svg);
  }

  function renderActivityChart(activity, hasHistory) {
    const box = $("chart-activity");
    if (!hasHistory || !activity.some((a) => a.transactions > 0)) {
      box.replaceChildren(el("div", { className: "chart-empty", text: "近 12 小時沒有操作紀錄" }));
      return;
    }
    const svg = svgEl("svg", { viewBox: `0 0 ${W} ${H}`, role: "img", "aria-label": "每小時操作數" });
    const max = niceMax(Math.max(...activity.map((a) => a.transactions)));
    axes(svg, max);
    const plotH = H - PAD.t - PAD.b;
    const slot = (W - PAD.l - PAD.r) / activity.length;
    const barW = Math.max(4, slot - 2); // 相鄰長條間留 2px 間隔
    activity.forEach((a, i) => {
      const x = PAD.l + slot * i + (slot - barW) / 2;
      const h = (a.transactions / max) * plotH;
      svg.appendChild(svgEl("path", { class: "bar1", d: barPath(x, PAD.t + plotH - h, barW, h) }));
      if (i % 3 === 0 || i === activity.length - 1) {
        svg.appendChild(svgEl("text", { class: "axis", x: x + barW / 2, y: H - 8, "text-anchor": "middle" }, hourFmt.format(new Date(a.hour))));
      }
      const hit = svgEl("rect", { class: "hit", x: PAD.l + slot * i, y: PAD.t, width: slot, height: plotH });
      bindTooltip(hit, `${hourFmt.format(new Date(a.hour))} 起一小時\n操作數：${a.transactions}`);
      svg.appendChild(hit);
    });
    box.replaceChildren(svg);
  }

  function renderGoldChart(activity, hasHistory) {
    const box = $("chart-gold");
    if (!hasHistory) {
      box.replaceChildren(el("div", { className: "chart-empty", text: "尚無交易紀錄，無法顯示趨勢" }));
      return;
    }
    const svg = svgEl("svg", { viewBox: `0 0 ${W} ${H}`, role: "img", "aria-label": "全服金幣總量趨勢" });
    // 一般情況金幣總量不會是負數；若資料被直接修改導致負值，也要畫在圖表範圍內
    const values = activity.map((a) => a.total_gold);
    const low = Math.min(0, ...values);
    const max = low + niceMax(Math.max(...values) - low || 1);
    const compact = (v) => {
      const a = Math.abs(v);
      if (a >= 1e8) return `${+(v / 1e8).toFixed(1)}億`;
      if (a >= 1e4) return `${+(v / 1e4).toFixed(1)}萬`;
      return fmtNum(Math.round(v));
    };
    axes(svg, max, compact, low);
    const plotH = H - PAD.t - PAD.b;
    const step = (W - PAD.l - PAD.r) / (activity.length - 1);
    const pts = activity.map((a, i) => [PAD.l + step * i, PAD.t + plotH - ((a.total_gold - low) / (max - low)) * plotH]);
    svg.appendChild(svgEl("path", { class: "line1", d: pts.map((p, i) => `${i ? "L" : "M"}${p[0]},${p[1]}`).join("") }));
    const last = pts[pts.length - 1];
    svg.appendChild(svgEl("circle", { class: "dot1", cx: last[0], cy: last[1], r: 4 }));
    activity.forEach((a, i) => {
      if (i % 3 === 0 || i === activity.length - 1) {
        svg.appendChild(svgEl("text", { class: "axis", x: pts[i][0], y: H - 8, "text-anchor": "middle" }, hourFmt.format(new Date(a.hour))));
      }
      const hit = svgEl("rect", { class: "hit", x: pts[i][0] - step / 2, y: PAD.t, width: step, height: plotH });
      bindTooltip(hit, `${hourFmt.format(new Date(a.hour))} 時段結束時\n總金幣：${fmtNum(a.total_gold)}`);
      svg.appendChild(hit);
    });
    box.replaceChildren(svg);
  }

  // ---------- 資料取得 ----------
  async function fetchJson(url) {
    const res = await fetch(url, { headers: { Accept: "application/json" }, cache: "no-store" });
    if (!res.ok) {
      let detail = `HTTP ${res.status}`;
      try { detail = (await res.json()).detail || detail; } catch (e) { /* ignore */ }
      const err = new Error(typeof detail === "string" ? detail : `HTTP ${res.status}`);
      err.status = res.status;
      throw err;
    }
    return res.json();
  }

  async function loadDetail() {
    if (state.selectedFarmId === null) return;
    const id = state.selectedFarmId;
    try {
      const detail = await fetchJson(`/api/monitor/farms/${encodeURIComponent(id)}`);
      if (id !== state.selectedFarmId) return;
      state.serverOffsetMs = new Date(detail.server_time).getTime() - Date.now();
      state.detail = detail;
      renderDetail();
    } catch (err) {
      if (err.status === 404) state.selectedFarmId = null;
      state.detail = null;
      renderDetail();
      showError(`農場詳情載入失敗：${err.message}`);
    }
  }

  function selectFarm(id) {
    state.selectedFarmId = id;
    renderFarms();
    loadDetail();
  }

  async function loadSearch() {
    if (!state.search) { state.searchResult = null; renderFarms(); return; }
    const q = state.search;
    try {
      const result = await fetchJson(`/api/monitor/farms?limit=200&q=${encodeURIComponent(q)}`); // 前端分頁
      if (q !== state.search) return;
      state.searchResult = result;
      renderFarms();
    } catch (err) {
      showError(`搜尋失敗：${err.message}`);
    }
  }

  function onSnapshot(data) {
    showError("");
    document.body.classList.remove("stale");
    // 伺服器沿用上一份快照（這段期間沒有任何遊戲操作）：只更新時間，不重繪也不重新載入分頁資料
    const unchanged = state.snapshot && data.generated_at && data.generated_at === state.snapshot.generated_at;
    const first = !state.snapshot; // 第一份快照：init 已經載入過分頁資料，不再重複要一次（2026-12-21）
    state.snapshot = data;
    state.serverOffsetMs = new Date(data.server_time).getTime() - Date.now();
    state.lastSync = new Date();
    $("last-sync").textContent = dtFmt.format(state.lastSync);
    setStatus("ok", "已連線・即時更新中");
    if (unchanged) return;
    renderSummary(data.summary);
    renderTransactions(data.transactions);
    renderCropChart(data.charts.crops);
    renderActivityChart(data.charts.activity, data.charts.has_history);
    renderGoldChart(data.charts.activity, data.charts.has_history);
    if (state.search) loadSearch(); else renderFarms();
    loadDetail();
    if (!first) refreshExtras();
  }

  // ---------- 群組、排行榜、偷菜紀錄、背包 ----------
  const extra = {
    players: [],
    groups: [],
    selectedGroupId: null,
    lbScope: "global",
    lbKind: "money",
    lbPeriod: "all",
    lbGroupId: null,
    bpPlayerId: null,
    admin: { enabled: false, loggedIn: false, username: null },
  };
  const playerLabel = (p) => `#${p.player_id} ${p.player_name}`;

  // ---------- 作物品質與突變 ----------
  const genetics = { data: null, formBuilt: false };
  const pctText = (bp) => `${(bp / 100).toFixed(2)}%`;
  const mulText = (pct) => `×${(pct / 100).toFixed(2)}`;

  function geneticsLabel(labels, quality, mutation) {
    const parts = [labels.qualities[quality] || quality];
    if (mutation && mutation !== "none") parts.push(labels.mutations[mutation] || mutation);
    return parts.join("・");
  }

  function numberInput(id, label, value, step, min, max) {
    const input = el("input");
    input.type = "number";
    input.id = id;
    input.step = String(step);
    input.min = String(min);
    input.max = String(max);
    input.value = String(value);
    return el("label", { text: label }, [input]);
  }

  // 表單以「%」與「倍」輸入，送出前轉成後端使用的整數（萬分比、百分比）
  function buildGeneticsForm(d) {
    const s = d.settings;
    const q = d.labels.qualities;
    const m = d.labels.mutations;
    const fields = [];
    for (const code of Object.keys(q)) {
      fields.push(numberInput(`gf-q-${code}`, `${q[code]}機率（%）`, s.quality_bp[code] / 100, 0.01, 0, 100));
    }
    for (const code of Object.keys(q)) {
      fields.push(numberInput(`gf-qp-${code}`, `${q[code]}售價倍率（倍）`, s.quality_price_pct[code] / 100, 0.01, 0.5, 10));
    }
    for (const code of ["giant", "golden", "fast", "variant"]) {
      fields.push(numberInput(`gf-m-${code}`, `${m[code]}機率（%）`, s.mutation_bp[code] / 100, 0.01, 0, 20));
    }
    fields.push(numberInput("gf-giant", "巨型作物數量倍率（倍，整數）", s.giant_multiplier, 1, 1, 5));
    fields.push(numberInput("gf-golden", "黃金作物售價倍率（倍）", s.golden_price_pct / 100, 0.01, 1, 10));
    fields.push(numberInput("gf-fast", "快速生長減少秒數", s.fast_reduction_seconds, 1, 0, 604800));
    fields.push(numberInput("gf-variant", "珍稀變種售價倍率（倍）", s.variant_price_pct / 100, 0.01, 1, 20));
    fields.push(numberInput("gf-level", "每級品質加成（%）", s.level_bonus_bp / 100, 0.01, 0, 2));
    fields.push(numberInput("gf-level-max", "品質加成上限（%）", s.level_bonus_max_bp / 100, 0.01, 0, 20));
    $("genetics-form").replaceChildren(...fields);
    checkGeneticsForm();
  }

  const toInt = (id, scale) => Math.round(Number($(id).value) * scale);

  function readGeneticsForm() {
    const q = Object.keys(genetics.data.labels.qualities);
    return {
      quality_bp: Object.fromEntries(q.map((c) => [c, toInt(`gf-q-${c}`, 100)])),
      quality_price_pct: Object.fromEntries(q.map((c) => [c, toInt(`gf-qp-${c}`, 100)])),
      mutation_bp: Object.fromEntries(["giant", "golden", "fast", "variant"].map((c) => [c, toInt(`gf-m-${c}`, 100)])),
      giant_multiplier: toInt("gf-giant", 1),
      golden_price_pct: toInt("gf-golden", 100),
      fast_reduction_seconds: toInt("gf-fast", 1),
      variant_price_pct: toInt("gf-variant", 100),
      level_bonus_bp: toInt("gf-level", 100),
      level_bonus_max_bp: toInt("gf-level-max", 100),
    };
  }

  // 前端只做即時提示；是否有效以後端驗證為準
  function checkGeneticsForm() {
    const body = readGeneticsForm();
    const total = Object.values(body.quality_bp).reduce((a, b) => a + b, 0);
    const mutTotal = Object.values(body.mutation_bp).reduce((a, b) => a + b, 0);
    const ok = total === 10000;
    $("genetics-form-check").textContent =
      `品質機率總和 ${pctText(total)}${ok ? "" : "（必須為 100%）"}；突變機率總和 ${pctText(mutTotal)}（上限 50%）`;
    $("genetics-submit").disabled = !ok;
  }

  function statList(id, rows, labels, render) {
    $(id).replaceChildren(...(rows.length
      ? rows.map((r) => el("li", { text: `${geneticsLabel(labels, r.quality, r.mutation)}：${render(r)}` }))
      : [el("li", { className: "muted", text: "目前沒有紀錄" })]));
  }

  async function loadGenetics() {
    document.querySelectorAll("#genetics-form-box").forEach((n) => { n.hidden = !extra.admin.loggedIn; });
    try {
      const [d, stats] = await Promise.all([fetchJson("/api/monitor/genetics"), fetchJson("/api/monitor/genetics/stats")]);
      genetics.data = d;
      const s = d.settings;
      const last = d.history[0];
      $("genetics-meta").textContent =
        `目前設定版本 ${d.version}${last ? `（${last.created_by}，${fmtTime(last.created_at)}）` : "（預設值）"}；`
        + `最終單價 = 基本售價 × 品質倍率 × 突變售價倍率（無條件捨去）；農場每高 1 級品質加成 ${pctText(s.level_bonus_bp)}，`
        + `上限 ${pctText(s.level_bonus_max_bp)}。`;
      $("gen-quality-rows").replaceChildren(...Object.entries(d.labels.qualities).map(([code, name]) => el("tr", {}, [
        td(name), td(pctText(s.quality_bp[code]), "num"), td(mulText(s.quality_price_pct[code]), "num"),
      ])));
      const effects = {
        giant: `收成數量 ×${s.giant_multiplier}`,
        golden: `基本售價 ${mulText(s.golden_price_pct)}`,
        fast: `基本生長時間減少 ${fmtDuration(s.fast_reduction_seconds)}（最短 ${fmtDuration(d.min_grow_seconds)}，仍需澆水）`,
        variant: `獨立的珍稀作物，基本售價 = 原作物 ${mulText(s.variant_price_pct)}`,
      };
      $("gen-mutation-rows").replaceChildren(...["giant", "golden", "fast", "variant"].map((code) => el("tr", {}, [
        td(d.labels.mutations[code]), td(pctText(s.mutation_bp[code]), "num"), td(effects[code], "wrap"),
      ])));
      $("gen-crop-rows").replaceChildren(...d.crops.map((c) => el("tr", {}, [
        td(`${c.name}（${c.code}）`), td(`${c.grow_seconds}（${fmtDuration(c.grow_seconds)}）`, "num"),
        td(c.sell_price, "num"), td("在「遊戲管理 → 作物種類」修改", "muted"),
      ])));
      if (extra.admin.loggedIn && !genetics.formBuilt) {
        buildGeneticsForm(d);
        genetics.formBuilt = true;
      }
      const L = d.labels;
      statList("gen-stat-planted", stats.planted, L, (r) => `${r.plots} 格`);
      statList("gen-stat-harvested", stats.harvested, L, (r) => `${r.count} 次，共 ${fmtNum(r.quantity)} 個`);
      statList("gen-stat-stolen", stats.stolen, L, (r) => `${r.count} 次，共 ${fmtNum(r.quantity)} 個`);
      statList("gen-stat-sold", stats.sold, L, (r) => `${r.count} 筆，${fmtNum(r.quantity)} 個，收入 ${fmtNum(r.income)}`);
      $("gen-stat-holdings").replaceChildren(...(stats.holdings.length
        ? stats.holdings.map((h) => el("li", { text: `${h.item_code}（${geneticsLabel(L, h.quality, h.mutation)}）× ${fmtNum(h.quantity)}` }))
        : [el("li", { className: "muted", text: "目前沒有紀錄" })]));
    } catch (err) {
      $("genetics-meta").textContent = `品質與突變資料載入失敗：${err.message}`;
    }
  }

  function initGenetics() {
    $("genetics-form").addEventListener("input", checkGeneticsForm);  // 只註冊一次（表單內容可重建）
    $("genetics-submit").addEventListener("click", async () => {
      if (!validateForm($("genetics-form"))) return;
      const answer = await confirmDialog({
        title: "套用新的品質與突變設定",
        message: "會建立新的設定版本，只影響之後播種的作物與之後的販售單價；已種下的作物不變。",
        confirmText: "套用設定",
      });
      if (!answer.ok) return;
      try {
        const res = await adminRequest("PUT", "/api/admin/genetics", readGeneticsForm());
        genetics.formBuilt = false;
        clearDirty("genetics-form-box");
        await loadGenetics();
        $("genetics-form-check").textContent = `已套用設定版本 ${res.version}。`;
        toast(`已套用品質與突變設定版本 ${res.version}。`, "good");
      } catch (err) {
        $("genetics-form-check").textContent = `設定未套用：${err.message}`;
        toast(`設定未套用：${err.message}`, "bad");
      }
    });
  }

  // ---------- 群組任務與競賽 ----------
  const community = { questId: null, compId: null };
  const ACTION_LABELS = {
    market_shop_close: "關閉賣場", market_shop_reopen: "重新開放賣場", market_shop_reset_title: "重設賣場標題",
    create_quest: "建立任務", cancel_quest: "取消任務", create_competition: "建立競賽",
    cancel_competition: "取消競賽", settle_competition: "結算競賽",
    update_genetics: "調整品質設定", update_crop_grow_time: "調整生長時間",
    create_crop: "新增作物", update_crop: "修改作物", enable_crop: "啟用作物", disable_crop: "停用作物", delete_crop: "刪除作物",
    create_animal_type: "新增動物", update_animal_type: "修改動物", enable_animal_type: "啟用動物",
    disable_animal_type: "停用動物", delete_animal_type: "刪除動物",
    create_event: "新增活動", update_event: "修改活動", enable_event: "啟用活動", disable_event: "停用活動", delete_event: "刪除活動",
    set_inventory: "調整背包", add_plots: "新增土地", delete_plot: "刪除土地", plant_for_player: "代為種植",
    clear_plot: "清除作物", add_building: "新增設施", delete_building: "刪除設施", add_animals: "新增動物給玩家",
    delete_animal: "刪除玩家動物", set_farm_values: "調整金幣與等級",
    create_ranking_rule: "新增排名獎勵", update_ranking_rule: "修改排名獎勵", enable_ranking_rule: "啟用排名獎勵",
    disable_ranking_rule: "停用排名獎勵", delete_ranking_rule: "刪除排名獎勵", settle_ranking: "結算排名獎勵",
    world_boss_create: "建立世界 Boss", world_boss_update: "修改世界 Boss", world_boss_settings: "調整 Boss 補給",
    world_boss_rewards: "調整 Boss 獎勵", world_boss_start: "開始世界 Boss", world_boss_pause: "暫停世界 Boss",
    world_boss_resume: "繼續世界 Boss", world_boss_end: "結束世界 Boss",
    create_fish_type: "新增魚類", update_fish_type: "修改魚類", enable_fish_type: "啟用魚類", disable_fish_type: "停用魚類",
    create_fishing_gear: "新增釣具", update_fishing_gear: "修改釣具", enable_fishing_gear: "啟用釣具",
    disable_fishing_gear: "停用釣具", update_fishing_settings: "調整釣魚設定",
    transfer_farm_group: "轉移農場群組", update_feature_settings: "修改新功能設定", reset_feature_settings: "新功能設定還原預設",
    world_boss_schedule_create: "新增 Boss 排程", world_boss_schedule_update: "修改 Boss 排程",
    world_boss_schedule_delete: "刪除 Boss 排程", world_boss_schedule_enable: "啟用 Boss 排程",
    world_boss_schedule_disable: "停用 Boss 排程",
    create_race_meet: "排一期動物競賽", update_race_meet: "修改動物競賽時間", cancel_race_meet: "取消動物競賽",
    replan_race_meets: "重排動物競賽", set_race_fund: "調整競賽保底基金",
    set_greenhouse_level: "調整溫室等級", set_pet_level: "調整寵物等級", grant_title: "給予稱號", revoke_title: "移除稱號",
    set_active_title: "設定使用中稱號", set_checkin_streak: "調整連續簽到", set_achievement_claimed: "調整成就領取",
    set_codex_entry: "調整圖鑑", reset_weekly_purchases: "重設每週特賣購買量",
  };
  // 管理操作紀錄的對象類型
  const TARGET_LABELS = {
    quest: "任務", competition: "競賽", crop: "作物", crop_genetics: "作物品質", animal_type: "動物", fish_type: "魚類",
    fishing_gear: "釣具", fishing_settings: "釣魚設定", event: "活動", player: "玩家", ranking_rule: "排名獎勵",
    ranking_settlement: "排名結算", world_boss: "世界 Boss", world_boss_schedule: "Boss 排程", feature_settings: "新功能設定",
    race_meet: "動物競賽", race_fund: "競賽保底基金",
  };
  // 紀錄內容的常見欄位名稱
  const DETAIL_LABELS = {
    name: "名稱", key: "設定", farm_id: "農場", group_id: "群組", crop: "作物", animal: "動物", fish: "魚類", gear: "釣具",
    before: "調整前", after: "調整後", time: "時間", interval_days: "間隔天數", anchor_date: "起算日",
    duration_minutes: "持續分鐘", max_hp: "最大 HP", enabled: "啟用", skip_cooldown: "略過冷卻",
  };
  const actionTarget = (a) => {
    const type = TARGET_LABELS[a.target_type] || a.target_type || "—";
    return a.target_id === null || a.target_id === undefined ? type : `${type} #${a.target_id}`;
  };
  // 將紀錄內容轉為「欄位: 值」的簡短摘要（過長以 … 截斷）
  function actionSummary(details) {
    const d = details || {};
    if (d.reason) return `原因：${d.reason}`;
    const short = (v) => {
      if (v === null || v === undefined) return "—";
      if (typeof v === "boolean") return v ? "是" : "否";
      if (typeof v === "object") return Array.isArray(v) ? `${v.length} 項` : "（多項）";
      return String(v);
    };
    const first = (k) => (k === "name" || k === "key" ? 0 : 1); // 名稱與設定項目排在最前面
    const parts = Object.entries(d).sort((x, y) => first(x[0]) - first(y[0])).map(([k, v]) => {
      if (k === "key" && features.data) {
        const found = features.data.keys.find((x) => x.key === v);
        if (found) v = found.label;
      }
      return `${DETAIL_LABELS[k] || k}: ${short(v)}`;
    });
    const text = parts.join("、") || "—";
    return text.length > 80 ? `${text.slice(0, 79)}…` : text;
  }

  // datetime-local 預設值：現在與 7 天後（本機時間）
  function localInput(date) {
    const pad = (n) => String(n).padStart(2, "0");
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
  }

  function isoFromLocal(value) {
    return value ? new Date(value).toISOString() : null; // 轉成含時區的 ISO，交由後端驗證
  }

  async function cancelEvent(kind, id, name) {
    const what = kind === "quests" ? "任務" : "競賽";
    const answer = await confirmDialog({
      title: `取消${what}「${name}」`,
      message: `取消後${what}會立即結束且無法恢復，已發出的獎勵不會收回。`,
      confirmText: `確認取消${what}`,
      danger: true,
      reason: { label: "取消原因（必填，2–200 字，會寫入管理操作紀錄）", min: 2, max: 200 },
    });
    if (!answer.ok) return;
    try {
      await adminRequest("POST", `/api/admin/${kind}/${id}/cancel`, { reason: answer.reason });
      toast(`已取消${what}「${name}」。`, "good");
      await loadCommunity();
    } catch (err) {
      toast(`取消${what}失敗：${err.message}`, "bad");
    }
  }

  function cancelButton(kind, id, name) {
    const btn = el("button", { className: "danger", text: "取消" });
    btn.type = "button";
    btn.addEventListener("click", (e) => { e.stopPropagation(); cancelEvent(kind, id, name); });
    return el("td", {}, extra.admin.loggedIn ? [btn] : []);
  }

  async function loadQuestDetail() {
    const id = community.questId;
    if (id === null) { $("quest-detail").hidden = true; return; }
    try {
      const q = await fetchJson(`/api/monitor/quests/${encodeURIComponent(id)}`);
      if (id !== community.questId) return;
      $("quest-detail").hidden = false;
      $("quest-detail-title").textContent = `任務 #${q.quest_id}「${q.name}」（${q.state_label}）`;
      $("quest-detail-meta").textContent =
        `${q.group_name}｜${q.goal_text}｜進度 ${q.progress}/${q.target}｜${q.reward_text}｜`
        + `${fmtTime(q.starts_at)} ～ ${fmtTime(q.ends_at)}${q.cancel_reason ? `｜取消原因：${q.cancel_reason}` : ""}`;
      $("quest-contributors").replaceChildren(...(q.contributors.length
        ? q.contributors.map((c) => el("li", { text: `${c.player_name}：${c.amount}` }))
        : [el("li", { text: "尚無貢獻" })]));
      $("quest-claims").replaceChildren(...(q.claims.length
        ? q.claims.map((c) => el("li", { text: `${c.player_name}：${c.amount}（${fmtTime(c.claimed_at)}）` }))
        : [el("li", { text: "尚無領取" })]));
    } catch (err) {
      $("quest-detail").hidden = true;
    }
  }

  async function loadCompDetail() {
    const id = community.compId;
    if (id === null) { $("comp-detail").hidden = true; return; }
    try {
      const c = await fetchJson(`/api/monitor/competitions/${encodeURIComponent(id)}`);
      if (id !== community.compId) return;
      $("comp-detail").hidden = false;
      $("comp-detail-title").textContent =
        `競賽 #${c.competition_id}「${c.name}」${c.final ? "最終排名" : "即時排名"}（${c.state_label}）`;
      $("comp-detail-meta").textContent = `${c.type_name}｜${c.scoring_rule}${c.cancel_reason ? `｜取消原因：${c.cancel_reason}` : ""}`;
      $("comp-ranking").replaceChildren(...(c.ranking.length
        ? c.ranking.map((r) => el("li", { text: `${r.group_name}：${fmtNum(r.score)} 分（${r.contributors} 人貢獻）` }))
        : [el("li", { text: "尚無群組得分" })]));
      $("comp-players").replaceChildren(...(c.top_players.length
        ? c.top_players.map((p) => el("li", { text: `${p.player_name}（${p.group_name}）：${fmtNum(p.points)} 分` }))
        : [el("li", { text: "尚無貢獻" })]));
      $("comp-awards").replaceChildren(...(c.awards.length
        ? c.awards.map((a) => el("li", { text: `第 ${a.rank} 名 ${a.player_name}：${fmtNum(a.gold)} 金幣` }))
        : [el("li", { text: c.final ? "無人獲獎" : "結算後發放" })]));
    } catch (err) {
      $("comp-detail").hidden = true;
    }
  }

  function progressTd(progress, target, percent) {
    const bar = el("span", { className: "progress" }, [el("span", { className: "progress-fill" })]);
    bar.firstChild.style.width = `${Math.min(100, percent)}%`;
    return el("td", { className: "num" }, [el("span", { className: "small", text: `${progress}/${target}` }), bar]);
  }

  async function loadCommunity() {
    fillSelect($("qf-group"), extra.groups.map((g) => [g.group_id, `#${g.group_id} ${g.name}`]), "選擇群組…");
    try {
      const [quests, comps, actions] = await Promise.all([
        fetchJson("/api/monitor/quests?limit=200"), fetchJson("/api/monitor/competitions?limit=200"),
        fetchJson("/api/monitor/admin-actions?limit=100"),
      ]);
      const questRows = quests.map((q) => {
        const tr = el("tr", { className: "clickable" }, [
          td(q.quest_id, "num"), td(q.group_name), td(q.name), td(q.goal_text),
          progressTd(q.progress, q.target, q.percent), statusTd(q.state_label), td(q.reward_text, "wrap"),
          td(fmtTime(q.ends_at)),
          q.state === "active" || q.state === "scheduled" ? cancelButton("quests", q.quest_id, q.name) : td(""),
        ]);
        if (q.quest_id === community.questId) tr.classList.add("selected");
        tr.addEventListener("click", () => { community.questId = q.quest_id; loadCommunity(); });
        return tr;
      });
      replaceRows($("quest-rows"), questRows, "目前沒有任務", 9);
      const compRows = comps.map((c) => {
        const tr = el("tr", { className: "clickable" }, [
          td(c.competition_id, "num"), td(c.name), td(c.type_name), statusTd(c.state_label),
          td(`${fmtTime(c.starts_at)} ～ ${fmtTime(c.ends_at)}`), td(c.rewards.map((g) => fmtNum(g)).join(" / ")),
          c.state === "active" || c.state === "scheduled" ? cancelButton("competitions", c.competition_id, c.name) : td(""),
        ]);
        if (c.competition_id === community.compId) tr.classList.add("selected");
        tr.addEventListener("click", () => { community.compId = c.competition_id; loadCommunity(); });
        return tr;
      });
      replaceRows($("comp-rows"), compRows, "目前沒有競賽", 7);
      const actionRows = actions.map((a) => el("tr", {}, [
        td(fmtTime(a.created_at)), td(a.actor), td(ACTION_LABELS[a.action] || a.action),
        td(actionTarget(a)),
        td(actionSummary(a.details), "wrap"),
      ]));
      replaceRows($("admin-action-rows"), actionRows, "目前沒有管理操作紀錄", 5);
    } catch (err) {
      for (const id of ["quest-rows", "comp-rows", "admin-action-rows"]) {
        replaceRows($(id), [], `任務與競賽資料載入失敗：${err.message}`, 9);
      }
    }
    await Promise.all([loadQuestDetail(), loadCompDetail()]);
  }

  function initCommunity() {
    const now = new Date();
    for (const [start, end] of [["qf-start", "qf-end"], ["cf-start", "cf-end"]]) {
      $(start).value = localInput(now);
      $(end).value = localInput(new Date(now.getTime() + 7 * 86400000));
    }
    $("qf-submit").addEventListener("click", async () => {
      const filter = $("qf-filter").value;
      const body = {
        group_id: Number($("qf-group").value), name: $("qf-name").value.trim(), description: $("qf-desc").value.trim(),
        quest_type: $("qf-type").value, metric: $("qf-metric").value, item_filter: filter || null,
        target: Number($("qf-target").value), reward_mode: $("qf-mode").value, reward_type: $("qf-reward").value,
        reward_amount: Number($("qf-amount").value),
        starts_at: isoFromLocal($("qf-start").value), ends_at: isoFromLocal($("qf-end").value),
      };
      if (!validateForm($("quest-form-box"))) return;
      if (body.ends_at && body.starts_at && body.ends_at <= body.starts_at) {
        toast("截止時間必須晚於開始時間。", "bad");
        $("qf-end").focus();
        return;
      }
      try {
        const q = await adminRequest("POST", "/api/admin/quests", body);
        community.questId = q.quest_id;
        $("qf-name").value = "";
        $("qf-desc").value = "";
        clearDirty("quest-form-box");
        toast(`已建立任務 #${q.quest_id}「${body.name}」。`, "good");
        await loadCommunity();
      } catch (err) {
        toast(`建立任務失敗：${err.message}`, "bad");
      }
    });
    $("cf-submit").addEventListener("click", async () => {
      const body = {
        name: $("cf-name").value.trim(), description: $("cf-desc").value.trim(), comp_type: $("cf-type").value,
        rewards: ["cf-r1", "cf-r2", "cf-r3"].map((id) => Number($(id).value || 0)),
        starts_at: isoFromLocal($("cf-start").value), ends_at: isoFromLocal($("cf-end").value),
      };
      if (!validateForm($("comp-form-box"))) return;
      if (body.ends_at && body.starts_at && body.ends_at <= body.starts_at) {
        toast("截止時間必須晚於開始時間。", "bad");
        $("cf-end").focus();
        return;
      }
      try {
        const c = await adminRequest("POST", "/api/admin/competitions", body);
        community.compId = c.competition_id;
        $("cf-name").value = "";
        $("cf-desc").value = "";
        clearDirty("comp-form-box");
        toast(`已建立競賽 #${c.competition_id}「${body.name}」。`, "good");
        await loadCommunity();
      } catch (err) {
        toast(`建立競賽失敗：${err.message}`, "bad");
      }
    });
    $("comp-settle").addEventListener("click", async () => {
      const answer = await confirmDialog({
        title: "結算到期競賽",
        message: "會結算所有已截止但尚未結算的競賽並立即發放獎勵；同一競賽只會發獎一次。",
        confirmText: "開始結算",
      });
      if (!answer.ok) return;
      try {
        const res = await adminRequest("POST", "/api/admin/competitions/settle-due");
        toast(res.settled.length ? `已結算 ${res.settled.length} 個競賽。` : "目前沒有需要結算的競賽。",
          res.settled.length ? "good" : "info");
        await loadCommunity();
      } catch (err) {
        toast(`結算失敗：${err.message}`, "bad");
      }
    });
  }

  // ---------- 管理員登入（session 存在 HttpOnly cookie，JS 無法讀取） ----------
  function renderAdmin() {
    const a = extra.admin;
    $("admin-login").hidden = !a.enabled || a.loggedIn;
    $("admin-bar").hidden = !a.loggedIn;
    document.querySelectorAll(".admin-only").forEach((n) => { n.hidden = !a.loggedIn; });
    document.querySelectorAll(".guest-only").forEach((n) => { n.hidden = a.loggedIn; });
    $("admin-menu").classList.toggle("logged-in", a.loggedIn);
    $("admin-trigger-text").textContent = a.loggedIn ? a.username || "管理員" : a.enabled ? "管理員登入" : "檢視模式";
    $("admin-name").textContent = a.username || "";
    setAdminNote(!a.enabled
      ? "未設定管理員帳號，管理功能停用（僅能檢視）。"
      : a.loggedIn ? "" : "登入後可管理任務、競賽、作物、動物、活動與玩家資料。");
  }

  // 登入區的說明文字；錯誤時改用醒目的錯誤樣式並以 role="alert" 通知輔助科技
  function setAdminNote(text, isError = false) {
    const note = $("admin-note");
    note.textContent = text;
    note.className = isError ? "form-note bad" : "muted small";
    if (isError) note.setAttribute("role", "alert");
    else note.removeAttribute("role");
  }

  async function loadAuth() {
    try {
      const me = await fetchJson("/api/auth/me");
      extra.admin = { enabled: me.enabled, loggedIn: me.logged_in, username: me.username };
    } catch (err) {
      extra.admin = { enabled: false, loggedIn: false, username: null };
    }
    renderAdmin();
    // 需要管理員的分頁（例如新功能設定）在確認登入狀態後才能載入；快照沒變時不會再觸發分頁載入
    if (extra.admin.loggedIn && state.tab === "features") loadFeatureSettings(false);
    if (state.tab === "fisheco") loadFishEconomy(); // 登入／登出後重新載入釣魚經濟（2026-12-21）
  }

  async function adminLogin() {
    const username = $("admin-user").value.trim();
    const password = $("admin-pass").value;
    $("admin-pass").value = ""; // 不論成功與否都清除密碼欄位
    // 登入結果顯示在登入區塊下方（全域錯誤橫幅會被每次快照清除）
    if (!username || !password) { setAdminNote("請輸入管理員帳號與密碼。", true); return; }
    try {
      await adminRequest("POST", "/api/auth/login", { username, password });
      await loadAuth();
      $("admin-menu").open = false;
      toast(`已登入管理員 ${extra.admin.username || ""}`, "good");
      await Promise.all([loadCommunity(), loadGenetics(), loadCatalog(), loadPlayerAdmin(), loadRankingRewards(),
        loadWorldBoss(), loadFeatureSettings(true)]);
    } catch (err) {
      setAdminNote(`登入失敗：${err.message}`, true);
    }
  }

  async function adminLogout() {
    try {
      await adminRequest("POST", "/api/auth/logout");
    } catch (err) { /* 即使失敗也回到未登入狀態 */ }
    await loadAuth();
    $("admin-menu").open = false;
    toast("已登出管理員", "info");
    genetics.formBuilt = false;
    await Promise.all([loadCommunity(), loadGenetics(), loadCatalog(), loadRankingRewards(), loadWorldBoss()]);
  }

  // 下拉選單：保留目前選擇；選項文字由 Option 建構子設定（純文字，不解析 HTML）
  function fillSelect(select, items, placeholder) {
    const current = select.value;
    const opts = [new Option(placeholder, "")];
    for (const [value, label] of items) opts.push(new Option(label, String(value)));
    select.replaceChildren(...opts);
    if ([...select.options].some((o) => o.value === current)) select.value = current;
  }

  async function adminRequest(method, url, body) {
    const release = markBusy(); // 送出期間停用觸發的按鈕，避免重複提交
    try {
      return await sendAdminRequest(method, url, body);
    } finally {
      release();
    }
  }

  async function sendAdminRequest(method, url, body) {
    let res;
    try {
      res = await fetch(url, {
        method,
        headers: { "X-Farmgm-Admin": "1", "Content-Type": "application/json", Accept: "application/json" },
        body: body ? JSON.stringify(body) : undefined,
      });
    } catch (err) {
      throw new Error("無法連線到伺服器，請確認網路後再試（操作可能未完成，請重新整理確認結果）");
    }
    if (!res.ok) {
      let detail = `HTTP ${res.status}`;
      try {
        const data = await res.json();
        detail = typeof data.detail === "string" ? data.detail : "輸入資料不正確";
      } catch (e) { /* ignore */ }
      // session 過期或被登出：回到未登入畫面（登入請求本身的 401 是帳密錯誤，不需重新整理）
      if (res.status === 401 && !url.startsWith("/api/auth/")) {
        extra.admin.loggedIn = false;
        renderAdmin();
        toast("管理員登入已逾時，請從右上角重新登入後再操作。", "warn");
        detail = "登入已逾時，請重新登入";
      } else if (res.status === 403 && detail === "HTTP 403") {
        detail = "沒有執行此操作的權限";
      }
      throw new Error(detail);
    }
    return res.json();
  }

  async function loadPlayersAndGroups() {
    [extra.players, extra.groups] = await Promise.all([
      fetchJson("/api/monitor/players"), fetchJson("/api/monitor/groups"),
    ]);
    const groupItems = extra.groups.map((g) => [g.group_id, `#${g.group_id} ${g.name}`]);
    fillDatalist("player-options", extra.players);
    fillDatalist("farm-player-options", extra.players.filter((p) => p.farm_id));
    fillSelect($("steal-group"), groupItems, "全部群組");
    fillSelect($("lb-group"), groupItems, "選擇群組…");
    renderGroups();
  }

  function renderGroups() {
    const rows = extra.groups.map((g) => {
      const tr = el("tr", { className: "clickable" }, [
        td(g.group_id, "num"), td(g.name), td(g.member_count, "num"), td(g.discord_guild_id || "—"), td(fmtTime(g.created_at)),
      ]);
      if (g.group_id === extra.selectedGroupId) tr.classList.add("selected");
      tr.tabIndex = 0;
      const pick = () => { extra.selectedGroupId = g.group_id; renderGroups(); loadGroupDetail(); };
      tr.addEventListener("click", pick);
      tr.addEventListener("keydown", (e) => { if (e.key === "Enter") pick(); });
      return tr;
    });
    replaceRows($("group-rows"), rows, "目前沒有群組", 5);
  }

  async function loadGroupDetail() {
    const id = extra.selectedGroupId;
    if (id === null) { $("group-detail").hidden = true; return; }
    try {
      const g = await fetchJson(`/api/monitor/groups/${encodeURIComponent(id)}`);
      if (id !== extra.selectedGroupId) return;
      $("group-detail").hidden = false;
      $("group-detail-title").textContent = `#${g.group_id}「${g.name}」成員（${g.members.length} 人）`;
      const rows = g.members.map((m) => {
        const f = m.farm;
        const cells = f
          ? [td(f.farm_name), td(f.level, "num"), td(fmtNum(f.gold), "num"), td(f.plots, "num"), td(f.waiting_water, "num"),
             td(f.growing, "num"), td(f.ready, "num"), td(f.withered, "num"), td(`${f.warehouse_used}/${f.warehouse_capacity}`, "num"),
             f.ranked_in_group ? statusTd("是")
               : statusTd(f.home_group_id ? `否（主要群組 #${f.home_group_id}）` : "否（農場未設定群組）", "muted")]
          : [el("td", { text: "（尚未建立農場）", colSpan: 10 })];
        return el("tr", {}, [td(playerLabel(m)), ...cells, td(fmtTime(m.joined_at))]);
      });
      replaceRows($("group-member-rows"), rows, "這個群組目前沒有成員", 12);
      loadGroupExtras(id);
    } catch (err) {
      if (err.status === 404) extra.selectedGroupId = null;
      $("group-detail").hidden = true;
      showError(`群組資料載入失敗：${err.message}`);
    }
  }

  // ---------- 群組小鎮（Go 版新增，2026-11-29）----------
  const TOWN_STATES = { empty: "空地", funding: "募集中", active: "運轉中", stalled: "停工", paused: "投票暫停" };
  const TOWN_STATE_TONES = { empty: "muted", funding: "neutral", active: "good", stalled: "bad", paused: "muted" };
  const TOWN_KINDS = { upgrade: "升級募集", upkeep: "維護基金" };
  const TOWN_FUND = { code: "fund", emoji: "🔧", name: "共用維護基金" }; // 2026-12-19 起所有建築共用一份維護基金
  const TOWN_LOGS = { built: "蓋好", upgrade: "升級", stall: "停工", restart: "恢復運轉", downgrade: "降級" };
  const town = { list: [], selected: null };
  const townBuildingName = (list, code) => {
    const b = code === TOWN_FUND.code ? TOWN_FUND : (list || []).find((x) => x.code === code);
    return b ? `${b.emoji} ${b.name}` : code;
  };

  async function loadTowns() {
    try {
      town.list = await fetchJson("/api/monitor/towns");
    } catch (err) {
      showError(`群組小鎮載入失敗：${err.message}`);
      return;
    }
    renderTowns();
    loadTownDetail();
  }

  function renderTowns() {
    const rows = town.list.map((g) => {
      const cell = (code) => {
        const b = g.buildings.find((x) => x.code === code);
        if (!b || (b.level === 0 && b.state === "empty")) return td("—");
        return el("td", {}, [document.createTextNode(`Lv.${b.level} `), badge(TOWN_STATES[b.state], TOWN_STATE_TONES[b.state])]);
      };
      const tr = el("tr", { className: "clickable" }, [
        td(g.group_id, "num"), td(g.name), cell("market"), cell("windmill"), cell("lab"), cell("shrine"), cell("seedlab"),
        td(g.fund_cap ? `${fmtNum(g.fund)}／${fmtNum(g.fund_cap)}` : "—", "num"), td(g.levels, "num"), td(fmtNum(g.week_donated), "num"), td(g.week_rank || "—", "num"),
        td(g.last_week_rank || "—", "num"), td(fmtNum(g.base_sales), "num"), td(fmtNum(g.build_base), "num"),
      ]);
      if (g.group_id === town.selected) tr.classList.add("selected");
      tr.tabIndex = 0;
      const pick = () => { town.selected = g.group_id; renderTowns(); loadTownDetail(); };
      tr.addEventListener("click", pick);
      tr.addEventListener("keydown", (e) => { if (e.key === "Enter") pick(); });
      return tr;
    });
    replaceRows($("town-rows"), rows, "還沒有群組捐款蓋小鎮", 13);
  }

  async function loadTownDetail() {
    const id = town.selected;
    if (id === null) { $("town-detail").hidden = true; return; }
    let d;
    try {
      d = await fetchJson(`/api/monitor/towns/${encodeURIComponent(id)}`);
    } catch (err) {
      if (err.status === 404) town.selected = null;
      $("town-detail").hidden = true;
      showError(`小鎮詳情載入失敗：${err.message}`);
      return;
    }
    if (id !== town.selected) return;
    $("town-detail").hidden = false;
    $("town-detail-title").textContent = `#${d.group_id}「${d.name}」的小鎮`;
    const buildings = plainTable(["建築", "玩家看得到", "等級", "狀態", "加成", "運轉到", "降級時間", "每次維護費", "升級募集"],
      d.buildings.map((b) => el("tr", {}, [
        td(`${b.emoji} ${b.name}`), td(b.open ? "是" : "否（未開放）"), td(`Lv.${b.level}`),
        el("td", {}, [badge(TOWN_STATES[b.state], TOWN_STATE_TONES[b.state]),
          ...(b.paused_at && b.state === "active" ? [document.createTextNode("（已投票暫停，到期不續約）")] : [])]), td(b.level ? b.effect_text : "—"),
        td(fmtTime(b.active_until)), td(fmtTime(b.downgrade_at)), td(b.level ? fmtNum(b.upkeep) : "—", "num"),
        td(b.target ? `${fmtNum(b.progress)}／${fmtNum(b.target)}${b.target_locked ? `（鎖定到 ${fmtTime(b.target_until)}）` : "（估算）"}` : "已是最高等級"),
      ])), "");
    const autopay = plainTable(["農場", "捐給", "每週上限"], d.autopay.map((a) => el("tr", {}, [
      td(`#${a.farm_id} ${a.farm_name}`), td(townBuildingName(d.buildings, a.code)), td(fmtNum(a.weekly_max), "num"),
    ])), "沒有人設定自動捐款");
    const records = plainTable(["時間", "農場", "建築", "用途", "金額", "自動"], d.records.map((r) => el("tr", {}, [
      td(fmtTime(r.created_at)), td(`#${r.farm_id} ${r.farm_name}`), td(townBuildingName(d.buildings, r.code)),
      td(TOWN_KINDS[r.kind] || r.kind), td(fmtNum(r.amount), "num"), td(r.auto ? "是" : ""),
    ])), "還沒有捐款");
    const logs = plainTable(["時間", "建築", "動態", "等級"], d.logs.map((l) => el("tr", {}, [
      td(fmtTime(l.created_at)), td(townBuildingName(d.buildings, l.code)), td(TOWN_LOGS[l.kind] || l.kind), td(`Lv.${l.level}`, "num"),
    ])), "還沒有動態");
    $("town-detail-body").replaceChildren(
      infoLine([["繁榮度", String(d.levels)], ["本週捐款", fmtNum(d.week_donated)], ["本週名次", d.week_rank ? `第 ${d.week_rank} 名` : "—"],
        ["上週名次", d.last_week_rank ? `第 ${d.last_week_rank} 名` : "—"], ["基準銷售額 S（維護費）", fmtNum(d.base_sales)], ["建造費基準 B（成員昨天平均收入）", fmtNum(d.build_base)],
        ["共用維護基金", `${fmtNum(d.fund)}／${fmtNum(d.fund_cap)}`], ["每 7 天維護費合計", fmtNum(d.total_upkeep)]]),
      buildings,
      townAdjustForm(d),
      el("h3", { text: "🔁 自動捐款設定" }), autopay,
      el("h3", { text: `📜 捐款紀錄（最近 ${d.records.length} 筆，共 ${fmtNum(d.records_total)} 筆）` }), records,
      el("h3", { text: "📰 建築動態（最近 50 筆）" }), logs,
    );
  }

  // ---------- 玩家市集（Go 版新增，2026-12-18）----------
  async function loadMarket() {
    let d;
    try {
      d = await fetchJson("/api/monitor/market");
    } catch (err) {
      showError(`玩家市集載入失敗：${err.message}`);
      return;
    }
    const shopState = (s) => s.admin_closed ? badge("管理員關閉", "bad") : s.is_open ? badge("營業中", "good") : badge("休息中", "muted");
    const shops = plainTable(["農場", "標題", "等級", "狀態", "上架中", "7 天賣出", "7 天成交金額", "開店時間", "管理"],
      d.shops.map((s) => el("tr", {}, [
        td(`#${s.farm_id} ${s.farm_name}`), td(s.title), td(s.level ? `Lv.${s.level}` : "免費攤位"), el("td", {}, [shopState(s)]), td(s.active, "num"),
        td(s.sales_7d, "num"), td(fmtNum(s.revenue_7d), "num"), td(fmtTime(s.created_at)), el("td", {}, marketShopButtons(s)),
      ])), "還沒有人開賣場");
    // 收購單（2026-12-25）：官方收購的「已付出」是今天發出去的金幣
    const orders = plainTable(["買家", "收什麼", "最低品質", "收到", "單價", "已付出", "貼出時間", "到期"], d.orders.map((o) => el("tr", {}, [
      td(o.farm_id ? `#${o.farm_id} ${o.farm_name}` : "🏛️ 官方收購"), td(o.item_name),
      td({ good: "優良", rare: "稀有", legendary: "傳說" }[o.quality] || "不限"), td(`${o.qty_total - o.qty_left}／${o.qty_total}`, "num"),
      td(fmtNum(o.unit_price), "num"), td(fmtNum(o.paid), "num"), td(fmtTime(o.created_at)), td(fmtTime(o.expires_at)),
    ])), "沒有開著的收購單");
    const pairs = plainTable(["玩家 A", "玩家 B", "成交筆數", "成交金額"], d.pairs.map((p) => {
      const tr = el("tr", {}, [td(`#${p.a_farm_id} ${p.a}`), td(`#${p.b_farm_id} ${p.b}`), td(p.trades, "num"), td(fmtNum(p.total), "num")]);
      if (p.total >= d.pair_cap * 5) tr.classList.add("selected"); // 7 天內超過單日上限 5 倍，特別標示
      return tr;
    }), "7 天內沒有成交");
    const trades = plainTable(["時間", "賣家", "買家", "群組", "商品", "數量", "單價", "總價", "手續費"], d.trades.map((t) => el("tr", {}, [
      td(fmtTime(t.created_at)), td(`#${t.seller_farm_id} ${t.seller}`), td(`#${t.buyer_farm_id} ${t.buyer}`), td(t.group_name || "—"),
      td(t.item_name), td(t.qty, "num"), td(fmtNum(t.unit_price), "num"), td(fmtNum(t.total), "num"), td(fmtNum(t.fee), "num"),
    ])), "還沒有成交");
    $("market-body").replaceChildren(
      el("h3", { text: `🏪 賣場與攤位（${d.shops.length} 間）` }), shops,
      el("h3", { text: `📢 收購單（${d.orders.length} 張）` }), orders,
      el("h3", { text: `🔍 7 天內成交最多的玩家組合（同一對每天上限 ${fmtNum(d.pair_cap)}，標示的是 7 天超過 5 倍上限）` }), pairs,
      el("h3", { text: `📜 最近成交（${d.trades.length} 筆）` }), trades,
    );
  }

  // 管理員關閉／重新開放賣場、重設標題：送出前要求填寫原因
  function marketShopButtons(s) {
    if (!extra.admin.loggedIn) return [document.createTextNode("—")];
    const action = (label, act, danger) => {
      const b = el("button", { type: "button", text: label, className: danger ? "danger" : "" });
      b.addEventListener("click", async () => {
        const answer = await confirmDialog({
          title: `${label}：#${s.farm_id}「${s.title}」`, confirmText: label, danger,
          message: act === "close" ? "關閉後別人看不到也買不到，店主不能自己改成營業中；已上架的商品照常計時，店主可以下架與取回。"
            : act === "reset_title" ? "標題會改成「農場名稱的賣場」。" : "店主可以再次營業。",
          reason: { label: "原因（會寫進管理紀錄）", min: 1, max: 200 },
        });
        if (!answer.ok) return;
        try {
          await sendAdminRequest("POST", `/api/admin/market/shops/${encodeURIComponent(s.farm_id)}`, { action: act, reason: answer.reason });
          toast(`已${label}。`, "good");
          loadMarket();
        } catch (err) {
          toast(`${label}失敗：${err.message}`, "bad");
        }
      });
      return b;
    };
    return [s.admin_closed ? action("重新開放", "reopen", false) : action("關閉賣場", "close", true), action("重設標題", "reset_title", false)];
  }

  // 管理員調整建築：留空的欄位不改；送出前顯示調整前後並要求填寫原因
  function townAdjustForm(d) {
    if (!extra.admin.loggedIn) return el("p", { className: "muted", text: "登入管理員後可以調整建築的等級、運轉時間、維護基金與募集進度。" });
    const pick = el("select");
    d.buildings.forEach((b) => { const o = el("option", { text: `${b.emoji} ${b.name}（Lv.${b.level}）` }); o.value = b.code; pick.append(o); });
    const field = (placeholder, min, max, step) => {
      const x = el("input");
      x.type = "number"; x.min = String(min); x.max = String(max); x.step = step || "1"; x.placeholder = placeholder;
      return x;
    };
    const level = field("不改", 0, 10), hours = field("不改", 0, 8760, "any"), fund = field("不改", 0, 1000000000000), progress = field("不改", 0, 1000000000000);
    const pause = el("select"); // 投票暫停（2026-12-19）
    [["", "不改"], ["true", "暫停"], ["false", "取消暫停"]].forEach(([v, t]) => { const o = el("option", { text: t }); o.value = v; pause.append(o); });
    const current = () => d.buildings.find((b) => b.code === pick.value);
    const hint = el("p", { className: "muted small" });
    const showHint = () => {
      const b = current();
      hint.textContent = `目前：Lv.${b.level}、${TOWN_STATES[b.state]}${b.paused_at ? `（${fmtTime(b.paused_at)} 投票暫停）` : ""}、運轉到 ${fmtTime(b.active_until)}、升級募集 ${fmtNum(b.progress)}；群組的共用維護基金 ${fmtNum(d.fund)}。` +
        "運轉時間是「從現在起幾小時」，填 0 會立刻停工並從現在開始算降級；改等級會清除鎖定的升級目標（進度保留）；維護基金是整個群組共用的。";
    };
    pick.addEventListener("change", showHint);
    showHint();
    const save = el("button", { className: "primary", text: "調整建築" });
    save.type = "button";
    save.addEventListener("click", async () => {
      const b = current();
      const body = {};
      const diff = [];
      const take = (input, key, label, now, show) => {
        if (input.value.trim() === "") return;
        body[key] = Number(input.value);
        diff.push([label, now, show(body[key])]);
      };
      take(level, "level", "等級", `Lv.${b.level}`, (v) => `Lv.${v}`);
      take(hours, "run_hours", "運轉到", fmtTime(b.active_until), (v) => (v === 0 ? "立刻停工" : `現在起 ${v} 小時`));
      take(fund, "fund", "共用維護基金", fmtNum(d.fund), fmtNum);
      take(progress, "progress", "升級募集進度", fmtNum(b.progress), fmtNum);
      if (pause.value !== "") {
        body.paused = pause.value === "true";
        diff.push(["投票暫停", b.paused_at ? "暫停中" : "沒有暫停", body.paused ? "暫停" : "取消暫停（清空這棟的票）"]);
      }
      if (!diff.length) { toast("沒有要調整的項目。", "warn"); return; }
      const answer = await confirmDialog({
        title: `調整 #${d.group_id}「${d.name}」的${b.emoji} ${b.name}`, diff, confirmText: "確認調整",
        reason: { label: "調整原因（會寫進管理紀錄）", min: 1, max: 200 },
      });
      if (!answer.ok) return;
      body.reason = answer.reason;
      try {
        await sendAdminRequest("PUT", `/api/admin/towns/${encodeURIComponent(d.group_id)}/buildings/${encodeURIComponent(b.code)}`, body);
        toast(`已調整${b.name}。`, "good");
        [level, hours, fund, progress, pause].forEach((x) => { x.value = ""; });
        loadTowns();
      } catch (err) {
        toast(`調整失敗：${err.message}`, "bad");
      }
    });
    return el("div", { className: "subpanel" }, [
      el("h3", { text: "🛠️ 調整建築（管理員）" }),
      el("div", { className: "controls" }, [labeled("建築", pick), labeled("等級（0–10）", level), labeled("運轉時間（小時）", hours),
        labeled("共用維護基金", fund), labeled("升級募集進度", progress), labeled("投票暫停", pause), save]),
      hint,
    ]);
  }

  const LB_PERIODS = { all: "全部期間", day: "本日", week: "本週", month: "本月" };

  function renderLeaderboardHead() {
    const period = extra.lbPeriod !== "all";
    const groups = extra.lbScope === "groups";
    const who = groups ? [["群組", ""], ["成員", "num"]] : [["玩家", ""]];
    let cols;
    if (extra.lbKind === "money") {
      cols = period
        ? [["排名", "num"], ...who, [`${LB_PERIODS[extra.lbPeriod]}農產品販售收入`, "num"], [groups ? "目前金幣加總" : "目前金幣", "num"]]
        : [["排名", "num"], ...who, ...(groups ? [] : [["農場等級", "num"]]), [groups ? "目前金幣加總" : "目前金幣", "num"]];
    } else {
      const span = period ? LB_PERIODS[extra.lbPeriod] : "累積";
      cols = [["排名", "num"], ...who, [`${span}${extra.lbKind === "goods" ? "商品販售數量" : "販售數量"}`, "num"],
        [`${span}販售收入`, "num"], [groups ? "目前金幣加總" : "目前金幣", "num"]];
    }
    $("lb-head").replaceChildren(el("tr", {}, cols.map(([t, c]) => el("th", { text: t, className: c }))));
    return cols.length;
  }

  function leaderboardRow(r) {
    const period = extra.lbPeriod !== "all";
    const who = extra.lbScope === "groups"
      ? [td(`#${r.group_id} ${r.group_name}`), td(r.member_count, "num")] : [td(r.player_name)];
    if (extra.lbKind === "money") {
      if (period) return [td(r.rank, "num"), ...who, td(fmtNum(r.sales_income), "num"), td(fmtNum(r.gold), "num")];
      return [td(r.rank, "num"), ...who, ...(extra.lbScope === "groups" ? [] : [td(r.level, "num")]), td(fmtNum(r.gold), "num")];
    }
    return [td(r.rank, "num"), ...who, td(fmtNum(r.sold_quantity), "num"), td(fmtNum(r.sales_income), "num"),
      td(fmtNum(r.gold), "num")];
  }

  async function loadLeaderboard() {
    const span = renderLeaderboardHead();
    $("lb-group").hidden = extra.lbScope !== "group";
    $("lb-note").textContent = extra.lbScope === "groups"
      ? "群組總排行：主要所屬群組為該群組的成員加總後排名（每座農場只計入一個群組）。期間以台灣時間計算；金幣在期間內為賣出農產品（作物）的收入（買東西不影響）。顯示前 100 名。"
      : "顯示前 100 名。期間以台灣時間計算；金幣在期間內為賣出農產品（作物）的收入（買東西不影響）。";
    if (extra.lbScope === "group" && !extra.lbGroupId) {
      replaceRows($("lb-rows"), [], "請先選擇群組（群組內排行只包含該群組成員）", span);
      return;
    }
    const params = new URLSearchParams({ scope: extra.lbScope, kind: extra.lbKind, period: extra.lbPeriod, limit: "100" });
    if (extra.lbScope === "group") params.set("group_id", extra.lbGroupId);
    try {
      const data = await fetchJson(`/api/monitor/leaderboard?${params}`);
      // 名次與順序完全使用後端結果；前三名只加上視覺標示
      const rows = data.items.map((r) => {
        const cells = leaderboardRow(r);
        if (r.rank <= 3) {
          cells[0].replaceChildren(el("span", { className: `medal m${r.rank}`, text: r.rank }));
          cells[0].setAttribute("aria-label", `第 ${r.rank} 名`);
        }
        return el("tr", { className: r.rank <= 3 ? `rank-${r.rank}` : "" }, cells);
      });
      replaceRows($("lb-rows"), rows, extra.lbScope === "groups" ? "目前沒有群組資料" : "目前沒有玩家資料", span);
    } catch (err) {
      replaceRows($("lb-rows"), [], `排行榜載入失敗：${err.message}`, span);
    }
  }

  async function loadSteals() {
    const params = new URLSearchParams({ limit: "200" });
    const filters = [["group_id", "steal-group"], ["outcome", "steal-outcome"], ["date_from", "steal-from"], ["date_to", "steal-to"]];
    for (const [key, id] of filters) {
      if ($(id).value) params.set(key, $(id).value);
    }
    const pid = pickedPlayerId($("steal-player"), extra.players);
    if (pid === undefined) {
      replaceRows($("steal-rows"), [], "找不到這位玩家，請從建議清單選擇", 8);
      return;
    }
    if (pid) params.set("player_id", pid);
    try {
      const rows = (await fetchJson(`/api/monitor/steals?${params}`)).map((r) => el("tr", {}, [
        td(fmtTime(r.created_at)), td(r.group_name), td(r.thief_name), td(r.victim_name), td(r.crop_name),
        td(r.quantity, "num"), td(r.plot_number, "num"),
        statusTd(r.outcome === "success" ? "偷菜成功" : `被${r.blocked_by_name}阻止`),
      ]));
      replaceRows($("steal-rows"), rows, "沒有符合條件的偷菜紀錄", 8);
    } catch (err) {
      replaceRows($("steal-rows"), [], `偷菜紀錄載入失敗：${err.message}`, 8);
    }
  }

  // 剩餘時間依伺服器回傳的完成時間計算
  const leftText = (readyAt, fallback) => {
    if (!readyAt) return fallback;
    const left = (new Date(readyAt).getTime() - serverNow()) / 1000;
    return left > 0 ? fmtDuration(left) : fallback;
  };

  async function loadRanch() {
    try {
      const [farms, orders] = await Promise.all([
        fetchJson("/api/monitor/ranch"), fetchJson("/api/monitor/craft-orders?limit=200"),
      ]);
      const farmRows = farms.map((f) => el("tr", {}, [
        td(`#${f.player_id} ${f.player_name}`), td(f.farm_name),
        td(Object.entries(f.buildings).map(([n, c]) => `${n}×${c}`).join("、") || "—"),
        td(`${f.animal_count}/${f.capacity}`, "num"), td(f.state_counts.hungry, "num"),
        td(f.state_counts.producing, "num"), td(f.state_counts.ready, "num"),
        td(`${fmtNum(f.feed_cost_hungry)} 金幣`, "num"), td(fmtTime(f.next_ready_at)),
      ]));
      replaceRows($("ranch-rows"), farmRows, "目前沒有農場建造設施或飼養動物", 9);
      const animalRows = farms.flatMap((f) => f.animals.map((a) => el("tr", {}, [
        td(f.player_name), td(a.animal_no, "num"), td(a.name), statusTd(a.state_label),
        td(fmtTime(a.fed_at)), td(fmtTime(a.ready_at)),
        td(a.state === "producing" ? leftText(a.ready_at, "可收集") : "—"),
        td(`${a.product_quantity} 個${a.product_name}`), td(a.cycles_completed, "num"),
      ])));
      replaceRows($("animal-rows"), animalRows, "目前沒有動物", 9);
      const orderRows = orders.map((o) => el("tr", {}, [
        td(`#${o.order_id}`, "num"), td(o.player_name), td(o.building_name), td(`${o.recipe_name}${qualityTag(o.quality)} ×${o.quantity}`),
        td(Object.entries(o.inputs).map(([n, q]) => `${n}×${q}`).join("、")),
        td(`${o.output_quantity} ${o.output_name}`, "num"), td(fmtTime(o.started_at)), td(fmtTime(o.ready_at)),
        td(o.state === "in_progress" ? leftText(o.ready_at, "待領取") : "—"), statusTd(o.state_label),
      ]));
      replaceRows($("order-rows"), orderRows, "目前沒有加工訂單", 10);
    } catch (err) {
      for (const id of ["ranch-rows", "animal-rows", "order-rows"]) {
        replaceRows($(id), [], `養殖與加工資料載入失敗：${err.message}`, 10);
      }
    }
  }

  async function loadDefenses() {
    try {
      const farms = await fetchJson("/api/monitor/defenses");
      const rows = farms.flatMap((f) => f.devices.map((d) => el("tr", {}, [
        td(`#${f.player_id} ${f.player_name}`), td(f.farm_name), td(`${d.name} #${d.slot}`),
        td(`${Math.round(d.chance * 100)}%`, "num"),
        td(d.end_plot === null ? "全部土地" : `第 ${d.start_plot}–${d.end_plot} 格`), td(fmtTime(d.acquired_at)),
      ])));
      replaceRows($("def-rows"), rows, "目前沒有農場持有防守設施", 6);
    } catch (err) {
      replaceRows($("def-rows"), [], `防守資料載入失敗：${err.message}`, 6);
    }
  }

  // 加工品的品質標示（普通不標）
  function qualityTag(q) { return { good: "【優良】", rare: "【稀有】", legendary: "【傳說】" }[q] || ""; }

  function bpSection(title, lines) {
    return el("div", {}, [
      el("h3", { text: title }),
      lines.length ? el("ul", {}, lines.map((t) => el("li", { text: t }))) : el("p", { className: "muted", text: "無" }),
    ]);
  }

  const EFFECT_LABELS = { inactive: "未啟用", active: "有效中", expired: "已過期" };

  function effectLine(e) {
    if (e.status === "inactive") return `${e.name}：未啟用`;
    const left = e.status === "active" ? fmtDuration(e.remaining_seconds) : "0 秒";
    return `${e.name}：${EFFECT_LABELS[e.status]}｜開始 ${fmtTime(e.started_at)}｜到期 ${fmtTime(e.expires_at)}`
      + `｜剩餘 ${left}｜生長時間 ×${e.multiplier}`;
  }

  async function loadBackpack() {
    const id = extra.bpPlayerId;
    const body = $("bp-body");
    if (!id) { body.replaceChildren(el("p", { className: "muted", text: "請選擇玩家查看背包。" })); return; }
    try {
      const bp = await fetchJson(`/api/monitor/players/${encodeURIComponent(id)}/backpack`);
      if (id !== extra.bpPlayerId) return;
      const header = el("p", { className: "muted", text: `${bp.farm_name}｜倉庫 ${bp.used}/${bp.capacity}` });
      if (bp.is_empty) {
        body.replaceChildren(header, el("p", { text: "目前背包是空的" }));
        return;
      }
      const toolLine = (t) => `${t.name}：${t.owned ? `已永久持有，${t.enabled ? "已啟用" : "已停用"}` : "尚未購買"}`;
      body.replaceChildren(
        header,
        bpSection("種子", bp.seeds.map((x) => `${x.name} × ${x.quantity}（商店售價 ${x.price}）`)),
        bpSection("農產品", bp.produce.map((x) => {
          const tags = [x.quality && x.quality !== "normal" ? { good: "優良", rare: "稀有", legendary: "傳說" }[x.quality] : "",
            x.mutation && !["none", "variant"].includes(x.mutation)
              ? { giant: "巨型作物", golden: "黃金作物", fast: "快速生長" }[x.mutation] : ""].filter(Boolean);
          return `${x.name}${tags.length ? `【${tags.join("・")}】` : ""} × ${x.quantity}（單價 ${x.price}）`;
        })),
        bpSection("動物產品與加工品", (bp.goods || []).map((x) => `${x.name}${qualityTag(x.quality)} × ${x.quantity}（售價 ${x.price}）`)),
        bpSection("消耗型道具", bp.consumables.map((x) => `${x.name} × ${x.quantity}：${x.description}`)),
        bpSection("永久工具", bp.tools.map(toolLine)),
        bpSection("限時效果", bp.effects.map(effectLine)),
      );
    } catch (err) {
      body.replaceChildren(el("p", { className: "muted", text: `背包載入失敗：${err.message}` }));
    }
  }

  // ---------- 遊戲管理：限時活動、作物與動物種類、調整玩家 ----------
  // 表格每次快照都會重新整理（只含按鈕）；表單與「調整玩家」區塊不會被自動更新覆蓋。
  const manage = { catalog: null, editEventId: null, editCrop: null, editAnimal: null, playerId: null };
  const WEEKDAYS = ["週一", "週二", "週三", "週四", "週五", "週六", "週日"];
  const QUALITY_NAMES = { normal: "普通", good: "優良", rare: "稀有", legendary: "傳說" };
  const MUTATION_NAMES = { none: "無", giant: "巨型作物", golden: "黃金作物", fast: "快速生長", variant: "珍稀變種" };
  const ITEM_KIND_NAMES = {
    seed: "種子", produce: "農產品", variant: "珍稀變種", animal_product: "動物產品", goods: "加工品", item: "道具",
  };

  function smallButton(text, onClick, className) {
    const btn = el("button", { text, className });
    btn.type = "button";
    btn.addEventListener("click", (e) => { e.stopPropagation(); onClick(); });
    return btn;
  }

  const actionsTd = (buttons) => el("td", {}, [el("div", { className: "controls" }, buttons)]);
  const hhmm = (m) => `${String(Math.floor(m / 60)).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`;

  // 送出管理操作：成功後重新載入目錄；note 為顯示結果的元素 ID
  async function manageAction(noteId, method, url, body, okText) {
    try {
      const res = await adminRequest(method, url, body);
      setNote(noteId, okText, "good");
      toast(okText, "good");
      await loadCatalog();
      return res;
    } catch (err) {
      setNote(noteId, `失敗：${err.message}`, "bad");
      toast(err.message, "bad");
      return null;
    }
  }

  // 停用／啟用、刪除等重要操作的確認
  async function confirmToggle(kindLabel, name, enabled, extraNote) {
    const answer = await confirmDialog({
      title: `${enabled ? "停用" : "啟用"}${kindLabel}「${name}」`,
      message: enabled ? `停用後${extraNote}` : `啟用後玩家即可再次使用這個${kindLabel}。`,
      confirmText: enabled ? "確認停用" : "確認啟用",
      danger: enabled,
    });
    return answer.ok;
  }

  async function confirmDelete(title, message) {
    const answer = await confirmDialog({ title, message: `${message}\n此操作無法復原。`, confirmText: "確認刪除", danger: true });
    return answer.ok;
  }

  async function loadCatalog() {
    try {
      const c = await fetchJson("/api/monitor/catalog");
      manage.catalog = c;
      renderEvents(c);
      renderCropAdmin(c);
      renderAnimalAdmin(c);
      fillSelect($("ef-crop"), c.crops.map((x) => [x.code, `${x.name}（${x.code}）${x.active ? "" : "【停用】"}`]), "全部作物");
      fillSelect($("qf-filter"), c.animals.map((a) => [a.product_code, a.product_name]), "全部");
    } catch (err) {
      for (const id of ["event-rows", "crop-admin-rows", "animal-admin-rows"]) {
        replaceRows($(id), [], `管理資料載入失敗：${err.message}`, 10);
      }
    }
  }

  // ----- 限時活動 -----
  function renderEvents(c) {
    const admin = extra.admin.loggedIn;
    const rows = c.events.map((e) => {
      // 狀態以後端的 active_now 為準；不在時段內時再依實際起訖時間區分已排程／已結束
      const now = serverNow();
      const notStarted = e.starts_at && new Date(e.starts_at).getTime() > now;
      const ended = e.ends_at && new Date(e.ends_at).getTime() <= now;
      const status = !e.enabled ? badge("已停用", "muted")
        : e.active_now ? badge("生效中", "good")
          : ended ? badge("已結束", "muted")
            : notStarted ? badge("已排程", "info") : badge("未在時段內", "neutral");
      const cells = [
        td(e.id, "num"), td(e.name), td(e.crop_code ? cropName(c, e.crop_code) : "全部作物"),
        td(e.effects_text, "wrap"), td(e.schedule_text, "wrap"), el("td", {}, [status]),
      ];
      if (admin) {
        cells.push(actionsTd([
          smallButton("編輯", () => fillEventForm(e)),
          smallButton(e.enabled ? "停用" : "啟用", async () => {
            if (!await confirmToggle("活動", e.name, e.enabled, "活動立即失效，之後的播種、澆水與販售不再套用加成。")) return;
            manageAction("ef-note", "PUT", `/api/admin/events/${e.id}/enabled`,
              { enabled: !e.enabled }, `活動 #${e.id} 已${e.enabled ? "停用" : "啟用"}。`);
          }),
          smallButton("刪除", async () => {
            if (!await confirmDelete(`刪除活動「${e.name}」`, "歷史交易紀錄會保留活動名稱。")) return;
            if (manage.editEventId === e.id) resetEventForm();
            manageAction("ef-note", "DELETE", `/api/admin/events/${e.id}`, null, `活動 #${e.id} 已刪除。`);
          }, "danger"),
        ]));
      }
      return el("tr", {}, cells);
    });
    replaceRows($("event-rows"), rows, "目前沒有限時活動", 7);
    const cap = c.event_caps;
    $("ev-help").textContent = "活動在操作當下判斷是否生效：播種時決定品質、突變與收成量；澆水時決定生長時間；販售作物時決定單價；開始加工、開始研究時決定時間；釣到魚時決定稀有度。"
      + `多個活動同時生效時加成相加，上限：售價 +${cap.sell_price_pct}%、生長時間 -${cap.grow_reduction_pct}%、`
      + `品質 +${cap.quality_bonus_bp / 100}%、突變 +${cap.mutation_bonus_bp / 100}%、收成 +${cap.harvest_bonus_pct}%、加工時間 -${cap.craft_cut_pct}%、研究時間 -${cap.lab_time_pct}%、釣魚稀有度 +${cap.fish_luck_bp / 100}%。每日／每週時段以台灣時間計算。`;
  }

  const cropName = (c, code) => (c.crops.find((x) => x.code === code) || { name: code }).name;

  function updateEventScheduleFields() {
    const kind = $("ef-schedule").value;
    document.querySelectorAll("[data-ef-window]").forEach((n) => { n.hidden = kind === "once"; });
    $("ef-weekdays").hidden = kind !== "weekly";
  }

  function resetEventForm() {
    manage.editEventId = null;
    $("ef-title").textContent = "新增活動";
    $("ef-submit").textContent = "新增活動";
    for (const id of ["ef-name", "ef-desc", "ef-start", "ef-end", "ef-time-start", "ef-time-end"]) $(id).value = "";
    $("ef-crop").value = "";
    $("ef-sell").value = "1";
    for (const id of ["ef-grow", "ef-quality", "ef-mutation", "ef-harvest", "ef-wind", "ef-craft", "ef-lab", "ef-fish"]) $(id).value = "0";
    $("ef-free-water").checked = false;
    $("ef-schedule").value = "once";
    $("ef-enabled").checked = true;
    document.querySelectorAll("#ef-weekdays input").forEach((n) => { n.checked = false; });
    updateEventScheduleFields();
  }

  function fillEventForm(e) {
    manage.editEventBase = null;
    manage.editEventId = e.id;
    $("event-form-box").open = true;
    $("ef-title").textContent = `編輯活動 #${e.id}`;
    $("ef-submit").textContent = "儲存變更";
    $("ef-name").value = e.name;
    $("ef-desc").value = e.description;
    $("ef-crop").value = e.crop_code || "";
    $("ef-sell").value = String(e.sell_price_pct / 100);
    $("ef-grow").value = String(e.grow_reduction_pct);
    $("ef-quality").value = String(e.quality_bonus_bp / 100);
    $("ef-mutation").value = String(e.mutation_bonus_bp / 100);
    $("ef-harvest").value = String(e.harvest_bonus_pct);
    $("ef-wind").value = String(e.harvest_loss);
    $("ef-craft").value = String(e.craft_cut_pct);
    $("ef-lab").value = String(e.lab_time_pct);
    $("ef-fish").value = String(e.fish_luck_bp / 100);
    $("ef-free-water").checked = Boolean(e.free_water);
    $("ef-schedule").value = e.schedule_type;
    $("ef-start").value = e.starts_at ? localInput(new Date(e.starts_at)) : "";
    $("ef-end").value = e.ends_at ? localInput(new Date(e.ends_at)) : "";
    $("ef-time-start").value = e.start_minute === null ? "" : hhmm(e.start_minute);
    $("ef-time-end").value = e.end_minute === null ? "" : hhmm(e.end_minute);
    document.querySelectorAll("#ef-weekdays input").forEach((n) => {
      n.checked = Boolean(e.weekdays && e.weekdays & (1 << Number(n.value)));
    });
    $("ef-enabled").checked = e.enabled;
    $("ef-note").textContent = "";
    updateEventScheduleFields();
    manage.editEventBase = readEventForm(); // 儲存前比對修改了哪些欄位（2026-11-16）
    $("event-form-box").scrollIntoView({ block: "nearest" });
  }

  function readEventForm() {
    const kind = $("ef-schedule").value;
    const windowed = kind !== "once";
    return {
      name: $("ef-name").value.trim(),
      description: $("ef-desc").value.trim(),
      crop_code: $("ef-crop").value || null,
      sell_price_pct: Math.round(Number($("ef-sell").value) * 100),
      grow_reduction_pct: Math.round(Number($("ef-grow").value)),
      quality_bonus_bp: Math.round(Number($("ef-quality").value) * 100),
      mutation_bonus_bp: Math.round(Number($("ef-mutation").value) * 100),
      harvest_bonus_pct: Math.round(Number($("ef-harvest").value)),
      harvest_loss: Math.round(Number($("ef-wind").value)),
      craft_cut_pct: Math.round(Number($("ef-craft").value)),
      lab_time_pct: Math.round(Number($("ef-lab").value)),
      fish_luck_bp: Math.round(Number($("ef-fish").value) * 100),
      free_water: $("ef-free-water").checked ? 1 : 0,
      schedule_type: kind,
      starts_at: isoFromLocal($("ef-start").value),
      ends_at: isoFromLocal($("ef-end").value),
      start_time: windowed ? $("ef-time-start").value.trim() || null : null,
      end_time: windowed ? $("ef-time-end").value.trim() || null : null,
      weekdays: kind === "weekly"
        ? [...document.querySelectorAll("#ef-weekdays input:checked")].map((n) => Number(n.value)) : [],
      enabled: $("ef-enabled").checked,
    };
  }

  // 活動表單欄位 → [名稱, 格式化]；用於編輯時顯示修改前後
  const EVENT_FIELDS = [
    ["name", "名稱"], ["description", "說明"],
    ["crop_code", "指定作物", (v) => (v ? ($("ef-crop").querySelector(`option[value="${CSS.escape(v)}"]`)?.textContent || v) : "全部作物")],
    ["sell_price_pct", "售價倍率", (v) => `×${v / 100}`], ["grow_reduction_pct", "生長時間減少", (v) => `${v}%`],
    ["quality_bonus_bp", "品質加成", (v) => `${v / 100}%`], ["mutation_bonus_bp", "突變加成", (v) => `${v / 100}%`],
    ["harvest_bonus_pct", "收成加成", (v) => `${v}%`], ["harvest_loss", "收成損失", (v) => String(v)],
    ["craft_cut_pct", "加工時間減少", (v) => `${v}%`], ["lab_time_pct", "研究時間減少", (v) => `${v}%`],
    ["fish_luck_bp", "釣魚稀有度", (v) => `${v / 100}%`],
    ["free_water", "免費澆水", (v) => (v ? "是" : "否")],
    ["schedule_type", "排程", (v) => $("ef-schedule").querySelector(`option[value="${CSS.escape(v)}"]`)?.textContent || v],
    ["starts_at", "開始", fmtTime], ["ends_at", "結束", fmtTime],
    ["start_time", "每天開始", (v) => v || "—"], ["end_time", "每天結束", (v) => v || "—"],
    ["weekdays", "星期", (v) => (v.length ? v.map((d) => WEEKDAYS[d]).join("、") : "—")],
    ["enabled", "啟用", (v) => (v ? "是" : "否")],
  ];

  function eventDiff(before, after) {
    const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
    return EVENT_FIELDS.filter(([k]) => !same(before[k], after[k]))
      .map(([k, label, fmt]) => [label, fmt ? fmt(before[k]) : String(before[k] ?? "—"), fmt ? fmt(after[k]) : String(after[k] ?? "—")]);
  }

  async function submitEvent() {
    const body = readEventForm();
    if (!validateForm($("event-form-box"))) return;
    if (body.schedule_type === "once" && (!body.starts_at || !body.ends_at)) {
      setNote("ef-note", "單次活動必須填寫開始與結束時間。", "bad");
      (body.starts_at ? $("ef-end") : $("ef-start")).focus();
      return;
    }
    if (body.starts_at && body.ends_at && body.ends_at <= body.starts_at) {
      setNote("ef-note", "結束時間必須晚於開始時間。", "bad");
      $("ef-end").focus();
      return;
    }
    if (body.schedule_type === "weekly" && !body.weekdays.length) {
      setNote("ef-note", "每週活動請至少勾選一個星期。", "bad");
      return;
    }
    const id = manage.editEventId;
    if (id !== null && manage.editEventBase) {
      const diff = eventDiff(manage.editEventBase, body);
      if (!diff.length) { setNote("ef-note", "活動內容沒有變更。", "bad"); return; }
      const answer = await confirmDialog({ title: `修改活動 #${id}「${manage.editEventBase.name}」`, diff,
        message: "儲存後立即生效（Bot 最晚 10 秒內套用）。", confirmText: "儲存變更" });
      if (!answer.ok) return;
    }
    const res = id === null
      ? await manageAction("ef-note", "POST", "/api/admin/events", body, "活動已新增。")
      : await manageAction("ef-note", "PUT", `/api/admin/events/${id}`, body, `活動 #${id} 已更新。`);
    if (res) {
      const note = $("ef-note").textContent;
      resetEventForm();
      clearDirty("event-form-box");
      setNote("ef-note", note, "good");
    }
  }

  // ----- 季節／時段限定（作物與魚共用） -----
  const SEASON_ORDER = ["spring", "summer", "autumn", "winter"];
  const SEASON_LABELS = { spring: "🌸春", summer: "☀️夏", autumn: "🍂秋", winter: "❄️冬" };
  const hh = (n) => `${String(n).padStart(2, "0")}:00`;

  function limitText(x) {
    const parts = [];
    if (x.seasons && x.seasons.length) parts.push(x.seasons.map((s) => SEASON_LABELS[s] || s).join("、"));
    if (x.hour_start !== null && x.hour_start !== undefined && x.hour_end !== null && x.hour_end !== undefined) {
      parts.push(`${hh(x.hour_start)}–${hh(x.hour_end)}`);
    }
    return parts.join("　") || "不限";
  }

  function readLimits(prefix) {
    const seasons = SEASON_ORDER.filter((s) => $(`${prefix}-s-${s}`).checked);
    const hs = $(`${prefix}-hs`).value.trim();
    const he = $(`${prefix}-he`).value.trim();
    if ((hs === "") !== (he === "")) return { error: "時段的開始與結束要一起填（或都留空）。" };
    if (hs !== "" && hs === he) return { error: "時段的開始與結束不能相同。" };
    return { limits: { seasons, hour_start: hs === "" ? null : Number(hs), hour_end: he === "" ? null : Number(he) } };
  }

  function fillLimits(prefix, x) {
    for (const s of SEASON_ORDER) $(`${prefix}-s-${s}`).checked = (x.seasons || []).includes(s);
    $(`${prefix}-hs`).value = x.hour_start === null || x.hour_start === undefined ? "" : String(x.hour_start);
    $(`${prefix}-he`).value = x.hour_end === null || x.hour_end === undefined ? "" : String(x.hour_end);
  }

  function resetLimits(prefix) {
    fillLimits(prefix, { seasons: [], hour_start: null, hour_end: null });
  }

  // ----- 作物種類 -----
  function renderCropAdmin(c) {
    const admin = extra.admin.loggedIn;
    const rows = c.crops.map((x) => {
      const cells = [
        td(x.code), td(x.name), td(fmtNum(x.seed_price), "num"), td(fmtDuration(x.grow_seconds), "num"),
        td(x.harvest_quantity, "num"), td(fmtNum(x.sell_price), "num"), td(`${x.variant_name}（${x.variant_code}）`),
        td(limitText(x)), el("td", {}, [x.active ? badge("啟用", "good") : badge("已停用", "muted")]),
      ];
      if (admin) {
        cells.push(actionsTd([
          smallButton("編輯", () => fillCropForm(x)),
          smallButton(x.active ? "停用" : "啟用", async () => {
            if (!await confirmToggle("作物", x.name, x.active, "玩家不能購買種子或種植；已種下、已持有的仍可收成與販售。")) return;
            manageAction("crf-note", "PUT", `/api/admin/crops/${encodeURIComponent(x.code)}/active`, { active: !x.active },
              `${x.name}已${x.active ? "停用" : "啟用"}。`);
          }),
          smallButton("刪除", async () => {
            if (!await confirmDelete(`刪除作物「${x.name}」`, "只有從未被使用的作物可以刪除；已被使用的請改用停用。")) return;
            manageAction("crf-note", "DELETE", `/api/admin/crops/${encodeURIComponent(x.code)}`, null, `${x.name}已刪除。`);
          }, "danger"),
        ]));
      }
      return el("tr", {}, cells);
    });
    replaceRows($("crop-admin-rows"), rows, "目前沒有作物", 10);
  }

  const CROP_FIELDS = [
    ["crf-name", "name"], ["crf-seed", "seed_price"], ["crf-grow", "grow_seconds"], ["crf-qty", "harvest_quantity"],
    ["crf-sell", "sell_price"], ["crf-vname", "variant_name"],
  ];

  // 生長秒數旁即時顯示換算（例如「= 2 小時」）
  function updateGrowText() {
    const v = Number($("crf-grow").value);
    $("crf-grow-text").textContent = Number.isFinite(v) && v > 0 ? `= ${fmtDuration(v).replace(/ 0 分| 0 秒/g, "")}` : "";
  }

  function resetCropForm() {
    manage.editCrop = null;
    $("crf-title").textContent = "新增作物";
    $("crf-submit").textContent = "新增作物";
    for (const id of ["crf-code", "crf-vcode", "crf-name", "crf-vname"]) $(id).value = "";
    $("crf-code").disabled = $("crf-vcode").disabled = false;
    resetLimits("crf");
    updateGrowText();
  }

  function fillCropForm(x) {
    manage.editCrop = x.code;
    $("crop-form-box").open = true;
    $("crf-title").textContent = `編輯作物 ${x.name}（${x.code}）`;
    $("crf-submit").textContent = "儲存變更";
    $("crf-code").value = x.code;
    $("crf-vcode").value = x.variant_code;
    $("crf-code").disabled = $("crf-vcode").disabled = true; // 代碼不可修改
    for (const [id, key] of CROP_FIELDS) $(id).value = String(x[key]);
    updateGrowText();
    fillLimits("crf", x);
    $("crf-note").textContent = "";
    $("crop-form-box").scrollIntoView({ block: "nearest" });
  }

  // 修改既有資料時列出變更前後，確認後才送出
  function changedFields(fields, labels, before, body) {
    return fields.filter(([, key]) => String(before[key]) !== String(body[key]))
      .map(([, key]) => [labels[key] || key, String(before[key]), String(body[key])]);
  }

  const CROP_LABELS = {
    name: "名稱", seed_price: "種子價格", grow_seconds: "生長秒數", harvest_quantity: "收成數量",
    sell_price: "售價", variant_name: "珍稀變種名稱",
  };

  async function submitCrop() {
    if (!validateForm($("crop-form-box"))) return;
    const body = {};
    for (const [id, key] of CROP_FIELDS) body[key] = key.endsWith("name") ? $(id).value.trim() : Number($(id).value);
    const lim = readLimits("crf");
    if (lim.error) { setNote("crf-note", `失敗：${lim.error}`, "bad"); return; }
    body.limits = lim.limits;
    const code = manage.editCrop;
    let res;
    if (code === null) {
      Object.assign(body, { code: $("crf-code").value.trim(), variant_code: $("crf-vcode").value.trim() });
      res = await manageAction("crf-note", "POST", "/api/admin/crops", body, `已新增作物 ${body.name}。`);
    } else {
      const before = manage.catalog.crops.find((x) => x.code === code);
      const diff = before ? changedFields(CROP_FIELDS, CROP_LABELS, before, body) : [];
      if (before && limitText(before) !== limitText(body.limits)) diff.push(["季節／時段", limitText(before), limitText(body.limits)]);
      if (before && !diff.length) { setNote("crf-note", "沒有任何變更。", "bad"); return; }
      const answer = await confirmDialog({
        title: `儲存作物「${before ? before.name : code}」的變更`,
        message: "價格變更立即生效；生長時間只影響之後澆水的作物。",
        diff: diff.length ? diff : null,
        confirmText: "儲存變更",
      });
      if (!answer.ok) return;
      res = await manageAction("crf-note", "PUT", `/api/admin/crops/${encodeURIComponent(code)}`, body, `${body.name}已更新。`);
    }
    if (res) {
      const note = $("crf-note").textContent;
      resetCropForm();
      clearDirty("crop-form-box");
      setNote("crf-note", note, "good");
      loadGenetics();
    }
  }

  // ----- 動物種類 -----
  function renderAnimalAdmin(c) {
    const admin = extra.admin.loggedIn;
    const rows = c.animals.map((a) => {
      const cells = [
        td(a.code), td(a.name), td(fmtNum(a.price), "num"), td(fmtNum(a.feed_cost), "num"),
        td(fmtDuration(a.cycle_seconds), "num"), td(`${a.product_name}（${a.product_code}）`),
        td(a.product_quantity, "num"), td(fmtNum(a.product_price), "num"),
        el("td", {}, [a.active ? badge("啟用", "good") : badge("已停用", "muted")]),
      ];
      if (admin) {
        cells.push(actionsTd([
          smallButton("編輯", () => fillAnimalForm(a)),
          smallButton(a.active ? "停用" : "啟用", async () => {
            if (!await confirmToggle("動物", a.name, a.active, "玩家不能再購買；已飼養的仍可餵食、收集與販售產品。")) return;
            manageAction("atf-note", "PUT", `/api/admin/animal-types/${encodeURIComponent(a.code)}/active`, { active: !a.active },
              `${a.name}已${a.active ? "停用" : "啟用"}。`);
          }),
          smallButton("刪除", async () => {
            if (!await confirmDelete(`刪除動物「${a.name}」`, "只有從未被使用的動物可以刪除；已被使用的請改用停用。")) return;
            manageAction("atf-note", "DELETE", `/api/admin/animal-types/${encodeURIComponent(a.code)}`, null, `${a.name}已刪除。`);
          }, "danger"),
        ]));
      }
      return el("tr", {}, cells);
    });
    replaceRows($("animal-admin-rows"), rows, "目前沒有動物種類", 10);
  }

  const ANIMAL_FIELDS = [
    ["atf-name", "name"], ["atf-price", "price"], ["atf-feed", "feed_cost"], ["atf-cycle", "cycle_seconds"],
    ["atf-pname", "product_name"], ["atf-pqty", "product_quantity"], ["atf-pprice", "product_price"],
  ];

  function resetAnimalForm() {
    manage.editAnimal = null;
    $("atf-title").textContent = "新增動物";
    $("atf-submit").textContent = "新增動物";
    for (const id of ["atf-code", "atf-pcode", "atf-name", "atf-pname"]) $(id).value = "";
    $("atf-code").disabled = $("atf-pcode").disabled = false;
  }

  function fillAnimalForm(a) {
    manage.editAnimal = a.code;
    $("animal-form-box").open = true;
    $("atf-title").textContent = `編輯動物 ${a.name}（${a.code}）`;
    $("atf-submit").textContent = "儲存變更";
    $("atf-code").value = a.code;
    $("atf-pcode").value = a.product_code;
    $("atf-code").disabled = $("atf-pcode").disabled = true;
    for (const [id, key] of ANIMAL_FIELDS) $(id).value = String(a[key]);
    $("atf-note").textContent = "";
    $("animal-form-box").scrollIntoView({ block: "nearest" });
  }

  const ANIMAL_LABELS = {
    name: "名稱", price: "購買價格", feed_cost: "餵食費用", cycle_seconds: "生產週期秒數",
    product_name: "產品名稱", product_quantity: "每次產量", product_price: "產品售價",
  };

  async function submitAnimal() {
    if (!validateForm($("animal-form-box"))) return;
    const body = {};
    for (const [id, key] of ANIMAL_FIELDS) body[key] = key.endsWith("name") ? $(id).value.trim() : Number($(id).value);
    const code = manage.editAnimal;
    let res;
    if (code === null) {
      Object.assign(body, { code: $("atf-code").value.trim(), product_code: $("atf-pcode").value.trim() });
      res = await manageAction("atf-note", "POST", "/api/admin/animal-types", body, `已新增動物 ${body.name}。`);
    } else {
      const before = manage.catalog.animals.find((x) => x.code === code);
      const diff = before ? changedFields(ANIMAL_FIELDS, ANIMAL_LABELS, before, body) : [];
      if (before && !diff.length) { setNote("atf-note", "沒有任何變更。", "bad"); return; }
      const answer = await confirmDialog({
        title: `儲存動物「${before ? before.name : code}」的變更`,
        message: "價格變更立即生效；生產週期從下次餵食起生效。",
        diff: diff.length ? diff : null,
        confirmText: "儲存變更",
      });
      if (!answer.ok) return;
      res = await manageAction("atf-note", "PUT", `/api/admin/animal-types/${encodeURIComponent(code)}`, body,
        `${body.name}已更新。`);
    }
    if (res) {
      const note = $("atf-note").textContent;
      resetAnimalForm();
      clearDirty("animal-form-box");
      setNote("atf-note", note, "good");
    }
  }

  // ----- 調整玩家 -----
  function selectEl(id, items, value) {
    const select = el("select");
    if (id) select.id = id;
    select.replaceChildren(...items.map(([v, label]) => new Option(label, v)));
    if (value !== undefined) select.value = value;
    return select;
  }

  function numInput(id, value, min, max) {
    const input = el("input", { className: "qty" });
    input.type = "number";
    if (id) input.id = id;
    input.min = String(min);
    if (max !== undefined) input.max = String(max);
    input.step = "1";
    input.value = String(value);
    return input;
  }

  function checkLabel(id, text) {
    const input = el("input");
    input.type = "checkbox";
    input.id = id;
    const label = el("label", { className: "check" }, [input]);
    label.append(` ${text}`);
    return label;
  }

  async function playerAction(method, path, body, okText) {
    const pid = manage.playerId;
    if (!pid) return;
    try {
      await adminRequest(method, `/api/admin/players/${encodeURIComponent(pid)}${path}`, body);
      setNote("pa-note", okText, "good");
      toast(okText, "good");
    } catch (err) {
      setNote("pa-note", `失敗：${err.message}`, "bad");
      toast(err.message, "bad");
    }
    await loadPlayerAdmin();
  }

  // 玩家資料調整：一律先顯示調整前後並確認
  async function confirmPlayerChange(title, diff, message, danger = false) {
    const answer = await confirmDialog({
      title, diff, danger,
      message: message || "調整會寫入玩家交易紀錄（管理員調整）與管理操作紀錄。",
      confirmText: danger ? "確認執行" : "確認調整",
    });
    return answer.ok;
  }

  const genLabel = (q, m) => [q !== "normal" ? QUALITY_NAMES[q] : "", m !== "none" ? MUTATION_NAMES[m] : ""]
    .filter(Boolean).join("・") || "—";

  function inventoryBlock(f, c) {
    const rows = f.inventory.map((i) => {
      const qty = numInput(null, i.quantity, 0, 100000);
      // expect_quantity：畫面上的數量；載入後玩家的數量有變動時伺服器會拒絕，請重新整理（2026-11-16）
      const set = (n, reason) => playerAction("PUT", "/inventory",
        { item_code: i.item_code, quality: i.quality, mutation: i.mutation, quantity: n, expect_quantity: i.quantity, reason },
        `${i.name}（${genLabel(i.quality, i.mutation)}）已設為 ${n}。`);
      const label = `${i.name}（${genLabel(i.quality, i.mutation)}）`;
      return el("tr", {}, [
        td(`${i.name}（${i.item_code}）`), td(genLabel(i.quality, i.mutation)),
        el("td", { className: "num" }, [qty]),
        actionsTd([
          smallButton("儲存", async () => {
            const n = Number(qty.value);
            if (!checkField(qty)) { qty.focus(); return; }
            if (n === i.quantity) { setNote("pa-note", `${label}的數量沒有變更。`, "bad"); return; }
            const answer = await confirmPlayerChangeWithReason(`調整 ${f.player_name} 的背包`,
              [[label, fmtNum(i.quantity), `${fmtNum(n)}（${signed(n - i.quantity)}）`]]);
            if (answer.ok) set(n, answer.reason);
          }),
          smallButton("刪除", async () => {
            const answer = await confirmPlayerChangeWithReason(`刪除 ${f.player_name} 的物品`, [[label, fmtNum(i.quantity), "0（刪除）"]],
              "物品會從玩家背包移除，並寫入管理員調整紀錄。", true);
            if (answer.ok) set(0, answer.reason);
          }, "danger"),
        ]),
      ]);
    });
    const table = el("table", {}, [
      el("thead", {}, [el("tr", {}, ["物品", "品質／突變", "數量", ""].map((t) => el("th", { text: t })))]),
      el("tbody", {}, rows.length ? rows : [emptyRow("背包是空的", 4)]),
    ]);
    const items = c.items.map((i) => [i.code, `${ITEM_KIND_NAMES[i.kind] || i.kind}：${i.name}（${i.code}）`]);
    const item = selectEl("pa-item", items);
    const quality = selectEl("pa-quality", Object.entries(QUALITY_NAMES));
    const mutation = selectEl("pa-mutation", Object.entries(MUTATION_NAMES));
    const qtyMode = selectEl("pa-qty-mode", [["add", "增加"], ["sub", "減少"], ["set", "設為"]], "add");
    qtyMode.setAttribute("aria-label", "數量調整方式");
    const qty = numInput("pa-qty", 1, 0, 100000);
    const add = smallButton("送出", async () => {
      if (!checkField(qty)) { qty.focus(); return; }
      const n = Number(qty.value);
      const current = f.inventory.find((x) => x.item_code === item.value && x.quality === quality.value
        && x.mutation === mutation.value);
      const have = current ? current.quantity : 0;
      const delta = qtyMode.value === "add" ? n : qtyMode.value === "sub" ? -n : n - have;
      const after = have + delta;
      if (delta === 0) { setNote("pa-note", "數量沒有變更。", "bad"); return; }
      if (after < 0) { setNote("pa-note", `玩家目前只有 ${fmtNum(have)} 個，不能減少 ${fmtNum(n)} 個。`, "bad"); return; }
      const label = `${item.options[item.selectedIndex].text}（${genLabel(quality.value, mutation.value)}）`;
      const answer = await confirmPlayerChangeWithReason(`調整 ${f.player_name} 的物品數量`,
        [[label, fmtNum(have), `${after === 0 ? "0（刪除）" : fmtNum(after)}（${signed(delta)}）`]],
        qtyMode.value === "set"
          ? "「設為」以畫面上的數量為準；載入後數量有變動時會被拒絕，請重新整理後再調整。"
          : "增減以伺服器上的最新數量計算（上表的調整後數量是以畫面上的數量估計）。");
      if (!answer.ok) return;
      const body = { item_code: item.value, quality: quality.value, mutation: mutation.value, reason: answer.reason };
      if (qtyMode.value === "set") Object.assign(body, { quantity: n, expect_quantity: have });
      else body.delta = delta;
      playerAction("PUT", "/inventory", body, "背包已更新。");
    }, "primary");
    return el("div", {}, [
      el("h3", { text: `背包（${f.used}/${f.capacity}）` }),
      el("div", { className: "table-wrap" }, [table]),
      el("p", { className: "muted small", text: "增加、減少或設定某物品（同一品質／突變）的數量；結果為 0 時刪除。只有農產品可設定品質與突變，珍稀變種的突變固定為「珍稀變種」。" }),
      el("div", { className: "controls" }, [item, quality, mutation, qtyMode, qty, add]),
    ]);
  }

  function plotsBlock(f, c) {
    const rows = f.plots.map((p) => {
      const buttons = p.crop_code
        ? [smallButton("清除作物", async () => {
          if (await confirmPlayerChange(`清除第 ${p.plot_number} 格作物`,
            [[`第 ${p.plot_number} 格`, `${p.crop_name}（${p.state_label}）`, "空地"]], "作物會直接移除，不會進入背包。", true)) {
            playerAction("DELETE", `/plots/${p.plot_number}/crop`, null, `已清除第 ${p.plot_number} 格。`);
          }
        }, "danger")]
        : [smallButton("刪除土地", async () => {
          if (await confirmPlayerChange(`刪除第 ${p.plot_number} 格土地`,
            [["土地數量", fmtNum(f.plots.length), fmtNum(f.plots.length - 1)]], "刪除後偷菜歷史紀錄會保留。", true)) {
            playerAction("DELETE", `/plots/${p.plot_number}`, null, `已刪除第 ${p.plot_number} 格土地。`);
          }
        }, "danger")];
      return el("tr", {}, [
        td(p.plot_number, "num"), statusTd(p.state_label), td(p.crop_name || "—"),
        td(p.crop_code ? genLabel(p.quality, p.mutation) : "—"), td(p.remaining_quantity ?? "—", "num"), actionsTd(buttons),
      ]);
    });
    const table = el("table", {}, [
      el("thead", {}, [el("tr", {}, ["土地", "狀態", "作物", "品質／突變", "數量", ""].map((t) => el("th", { text: t })))]),
      el("tbody", {}, rows),
    ]);
    const empty = f.plots.filter((p) => !p.crop_code).map((p) => [p.plot_number, `第 ${p.plot_number} 格`]);
    const plot = selectEl("pa-plot", empty.length ? empty : [["", "（沒有空地）"]]);
    const crop = selectEl("pa-crop", c.crops.filter((x) => x.active).map((x) => [x.code, x.name]));
    const quality = selectEl("pa-plant-quality", Object.entries(QUALITY_NAMES));
    const mutation = selectEl("pa-plant-mutation", Object.entries(MUTATION_NAMES));
    const watered = checkLabel("pa-watered", "已澆水");
    const ready = checkLabel("pa-ready", "立即成熟");
    const plant = smallButton("種下", async () => {
      if (!plot.value) { setNote("pa-note", "沒有空地可種植。", "bad"); return; }
      const cropText = crop.options[crop.selectedIndex] ? crop.options[crop.selectedIndex].text : crop.value;
      if (!await confirmPlayerChange(`代 ${f.player_name} 種植`,
        [[`第 ${plot.value} 格`, "空地", `${cropText}（${genLabel(quality.value, mutation.value)}）`]])) return;
      playerAction("PUT", `/plots/${plot.value}/crop`, {
        crop_code: crop.value, quality: quality.value, mutation: mutation.value,
        watered: $("pa-watered").checked, ready_now: $("pa-ready").checked,
      }, `已在第 ${plot.value} 格種下作物。`);
    }, "primary");
    const count = numInput("pa-plot-count", 1, 1, 100);
    const addPlots = smallButton("新增土地", async () => {
      if (!checkField(count)) { count.focus(); return; }
      const n = Number(count.value);
      if (!await confirmPlayerChange(`為 ${f.player_name} 新增土地`,
        [["土地數量", fmtNum(f.plots.length), fmtNum(f.plots.length + n)]])) return;
      playerAction("POST", "/plots", { count: n }, "已新增土地。");
    });
    return el("div", {}, [
      el("h3", { text: `土地與作物（${f.plots.length} 格）` }),
      el("div", { className: "table-wrap" }, [table]),
      el("div", { className: "controls" }, [plot, crop, quality, mutation, watered, ready, plant]),
      el("div", { className: "controls" }, [count, addPlots]),
      el("p", { className: "muted small", text: "只能刪除空地；有作物時請先清除。刪除土地後偷菜歷史紀錄會保留。" }),
    ]);
  }

  function ranchBlock(f, c) {
    const busy = new Set(f.busy_buildings);
    const buildingRows = f.buildings.map((b) => el("tr", {}, [
      td(`${b.name} #${b.slot}`), td(busy.has(b.code) ? "有未領取的加工訂單" : "—"),
      actionsTd([smallButton("刪除", async () => {
        if (await confirmPlayerChange(`刪除${b.name} #${b.slot}`, [["設施", `${b.name} #${b.slot}`, "（刪除）"]],
          "有未領取加工訂單的設施、或動物超過畜舍容量時，伺服器會拒絕刪除。", true)) {
          playerAction("DELETE", `/buildings/${encodeURIComponent(b.code)}/${b.slot}`, null, `已刪除${b.name} #${b.slot}。`);
        }
      }, "danger")]),
    ]));
    const buildingSel = selectEl("pa-building", c.buildings.map((b) => [b.code, `${b.name}（上限 ${b.max}）`]));
    const addBuilding = smallButton("新增設施", async () => {
      const name = buildingSel.options[buildingSel.selectedIndex].text;
      if (!await confirmPlayerChange(`為 ${f.player_name} 新增設施`, [["建築數量", fmtNum(f.buildings.length), `${fmtNum(f.buildings.length + 1)}（+ ${name}）`]])) return;
      playerAction("POST", "/buildings", { building_code: buildingSel.value }, "已新增設施。");
    }, "primary");
    const animalRows = f.animals.map((a) => el("tr", {}, [
      td(`#${a.animal_no}`, "num"), td(a.name), statusTd(a.state_label),
      actionsTd([smallButton("刪除", async () => {
        if (await confirmPlayerChange(`刪除 ${a.name}#${a.animal_no}`, [["動物數量", fmtNum(f.animals.length), fmtNum(f.animals.length - 1)]],
          "未收集的產品會一併消失。", true)) {
          playerAction("DELETE", `/animals/${a.animal_no}`, null, `已刪除 ${a.name}#${a.animal_no}。`);
        }
      }, "danger")]),
    ]));
    const animalSel = selectEl("pa-animal", c.animals.filter((a) => a.active).map((a) => [a.code, a.name]));
    const animalQty = numInput("pa-animal-qty", 1, 1, 12);
    const addAnimals = smallButton("新增動物", async () => {
      if (!checkField(animalQty)) { animalQty.focus(); return; }
      const n = Number(animalQty.value);
      const name = animalSel.options[animalSel.selectedIndex] ? animalSel.options[animalSel.selectedIndex].text : animalSel.value;
      if (!await confirmPlayerChange(`為 ${f.player_name} 新增動物`,
        [["動物數量", `${fmtNum(f.animals.length)} / ${f.animal_capacity}`, `${fmtNum(f.animals.length + n)}（+ ${name} × ${n}）`]])) return;
      playerAction("POST", "/animals", { animal_code: animalSel.value, quantity: n }, "已新增動物。");
    }, "primary");
    const table = (heads, rows, emptyText) => el("div", { className: "table-wrap" }, [el("table", {}, [
      el("thead", {}, [el("tr", {}, heads.map((t) => el("th", { text: t })))]),
      el("tbody", {}, rows.length ? rows : [emptyRow(emptyText, heads.length)]),
    ])]);
    return el("div", {}, [
      el("h3", { text: "建築" }),
      table(["設施", "狀態", ""], buildingRows, "沒有建築"),
      el("div", { className: "controls" }, [buildingSel, addBuilding]),
      el("h3", { text: `動物（${f.animals.length}/${f.animal_capacity}）` }),
      table(["編號", "動物", "狀態", ""], animalRows, "沒有動物"),
      el("div", { className: "controls" }, [animalSel, animalQty, addAnimals]),
      el("p", { className: "muted small", text: "動物需要畜舍容量（每座畜舍 4 隻）；動物超過容量時不能刪除畜舍，有未領取訂單的加工設施也不能刪除。" }),
    ]);
  }

  // 玩家資料調整（金幣、物品）：顯示調整前後、要求填寫原因（記在管理操作紀錄）
  const REASON = { label: "調整原因（會記在管理操作紀錄，玩家看不到）", min: 1, max: 200 };

  async function confirmPlayerChangeWithReason(title, diff, message, danger = false) {
    return confirmDialog({
      title, diff, danger, reason: REASON,
      message: message || "調整會寫入玩家交易紀錄（管理員調整）與管理操作紀錄。",
      confirmText: danger ? "確認執行" : "確認調整",
    });
  }

  const signed = (n) => `${n > 0 ? "+" : n < 0 ? "-" : "±"}${fmtNum(Math.abs(n))}`;

  // 金幣與等級（2026-11-16）：金幣可以「設為」或「增加／減少」；送出前重新讀取最新數值，
  // 「設為」時附上畫面看到的數值，伺服器發現已變動會拒絕，不會蓋掉玩家剛才的收支。
  function farmValuesBlock(f) {
    const mode = selectEl("pa-gold-mode", [["set", "設為"], ["add", "增加"], ["sub", "減少"]], "set");
    mode.setAttribute("aria-label", "金幣調整方式");
    const gold = numInput("pa-gold", f.gold, 0, 1000000000000);
    gold.classList.add("wide-num");
    gold.setAttribute("aria-label", "金幣");
    mode.addEventListener("change", () => { gold.value = mode.value === "set" ? String(f.gold) : "0"; });
    const level = numInput("pa-level", f.level, 1, 100);
    const save = smallButton("儲存金幣與等級", async () => {
      const amount = Number(gold.value);
      const lvl = Number(level.value);
      if (!Number.isInteger(amount) || !Number.isInteger(lvl) || amount < 0 || lvl < 1 || lvl > 100) {
        setNote("pa-note", "金幣必須是 0 以上的整數，等級必須是 1–100 的整數。", "bad");
        checkField(gold);
        checkField(level);
        return;
      }
      let cur;
      try {
        cur = await fetchJson(`/api/monitor/players/${encodeURIComponent(f.player_id)}/admin-farm`);
      } catch (err) {
        setNote("pa-note", `讀取最新數值失敗：${err.message}`, "bad");
        return;
      }
      const delta = mode.value === "add" ? amount : mode.value === "sub" ? -amount : amount - cur.gold;
      const target = cur.gold + delta;
      const levelChanged = lvl !== cur.level;
      if (delta === 0 && !levelChanged) { setNote("pa-note", "金幣與等級沒有變更。", "bad"); return; }
      if (target < 0) { setNote("pa-note", `玩家目前只有 ${fmtNum(cur.gold)} 金幣，不能減少 ${fmtNum(amount)}。`, "bad"); return; }
      const diff = [];
      if (delta !== 0) diff.push(["金幣", fmtNum(cur.gold), `${fmtNum(target)}（${signed(delta)}）`]);
      if (levelChanged) diff.push(["農場等級", String(cur.level), String(lvl)]);
      const moved = cur.gold !== f.gold || cur.level !== f.level;
      const notes = ["金幣差額會記入玩家交易紀錄（管理員調整）；等級只影響品質加成，不會自動增減土地。"];
      if (moved) {
        notes.unshift(`⚠️ 畫面載入後玩家的數值已經變動（金幣 ${fmtNum(f.gold)} → ${fmtNum(cur.gold)}、等級 ${f.level} → ${cur.level}），下表是最新數值。`
          + (mode.value === "set" && delta !== 0 ? "「設為」會蓋掉這段期間的收支，請確認目標金額。" : ""));
      }
      const answer = await confirmPlayerChangeWithReason(`調整 ${f.player_name} 的金幣與等級`, diff, notes.join("\n"));
      if (!answer.ok) return;
      const body = { reason: answer.reason };
      if (delta !== 0) {
        if (mode.value === "set") Object.assign(body, { gold: amount, expect_gold: cur.gold });
        else body.gold_delta = delta;
      }
      if (levelChanged) Object.assign(body, { level: lvl, expect_level: cur.level });
      playerAction("PUT", "/farm", body, "金幣與農場等級已更新。");
    }, "primary");
    return el("div", { className: "subpanel" }, [
      el("h3", { text: "金幣與農場等級" }),
      el("div", { className: "controls" }, [
        el("label", { className: "inline", text: "金幣 " }, [mode, gold]),
        el("label", { className: "inline", text: "農場等級 " }, [level]),
        save,
      ]),
      el("p", { className: "muted small", text: "金幣可以直接設為某個數值，或增加／減少（建議用增減，不會蓋掉玩家這段期間的收支）；差額會記入玩家交易紀錄。等級只影響品質加成，不會自動增減土地（土地請在下方調整）。送出前會重新讀取最新數值，並要求填寫原因。" }),
    ]);
  }

  function transferBlock(f) {
    const others = extra.groups.filter((g) => g.group_id !== f.home_group_id)
      .map((g) => [g.group_id, `#${g.group_id} ${g.name}`]);
    const target = selectEl("pa-transfer-group", [["", "選擇目標群組…"], ...others], "");
    const reason = el("input");
    reason.type = "text";
    reason.maxLength = 200;
    reason.placeholder = "轉移原因（必填，會寫入管理操作紀錄）";
    reason.className = "reason-input";
    const skip = checkLabel("pa-transfer-skip", "略過 7 天冷卻（仍會留下紀錄）");
    const home = f.home_group_id ? `#${f.home_group_id} ${f.home_group_name}` : "未設定";
    const save = smallButton("轉移所屬群組", async () => {
      const groupId = Number(target.value);
      const text = reason.value.trim();
      if (!groupId) { setNote("pa-note", "請選擇目標群組。", "bad"); target.focus(); return; }
      if (!text) { setNote("pa-note", "請填寫轉移原因（會寫入管理操作紀錄）。", "bad"); reason.focus(); return; }
      const skipCooldown = $("pa-transfer-skip").checked;
      const label = target.options[target.selectedIndex].text;
      if (!await confirmPlayerChange(`轉移 ${f.player_name} 的所屬群組`, [["所屬群組", home, label]],
        `原因：${text}${skipCooldown ? "\n將略過 7 天冷卻（仍會留下紀錄）。" : ""}`, true)) return;
      playerAction("POST", "/transfer-group", { group_id: groupId, reason: text, skip_cooldown: skipCooldown },
        "農場所屬群組已轉移。");
    }, "danger");
    const cooldown = f.next_group_transfer_at ? `冷卻中，玩家下次可轉移：${fmtTime(f.next_group_transfer_at)}` : "玩家目前可自行轉移";
    return el("div", { className: "subpanel" }, [
      el("h3", { text: "所屬群組" }),
      el("p", { className: "muted small", text: `目前：${home}｜上次轉移：${fmtTime(f.last_group_transfer_at)}｜${cooldown}` }),
      el("div", { className: "controls" }, [target, reason, skip, save]),
      el("p", { className: "muted small", text: "只變更農場所屬群組，不影響金幣、物品與土地；歷史交易、任務、競賽與排名獎勵紀錄不改寫。" }),
    ]);
  }

  async function loadPlayerAdmin() {
    const body = $("pa-body");
    body.classList.remove("dirty"); // 重建畫面：未儲存的修改一併清除（離開前已確認）
    const pid = manage.playerId;
    if (!pid) { body.replaceChildren(el("p", { className: "muted", text: "請輸入玩家名稱或 ID，從建議清單選擇。" })); return; }
    try {
      if (!manage.catalog) await loadCatalog();
      const [f, p, g] = await Promise.all([
        fetchJson(`/api/monitor/players/${encodeURIComponent(pid)}/admin-farm`),
        sendAdminRequest("GET", `/api/admin/players/${encodeURIComponent(pid)}/progress`).catch((err) => err),
        sendAdminRequest("GET", `/api/admin/players/${encodeURIComponent(pid)}/go-features`).catch((err) => err),
      ]);
      if (pid !== manage.playerId) return;
      const progress = p instanceof Error
        ? [el("p", { className: "is-error", text: `新功能資料載入失敗：${p.message}` })]
        : progressBlocks(f, p);
      const chip = (label, value) => el("span", {}, [document.createTextNode(`${label} `), el("strong", { text: value })]);
      body.replaceChildren(
        el("div", { className: "pa-summary" }, [
          chip("玩家", `#${f.player_id} ${f.player_name}`), chip("農場", f.farm_name), chip("等級", String(f.level)),
          chip("金幣", fmtNum(f.gold)), chip("所屬群組", f.home_group_id ? `#${f.home_group_id} ${f.home_group_name}` : "未設定"),
          ...(f.external_user_id ? [chip("Discord", f.external_user_id)] : []),
        ]),
        farmValuesBlock(f),
        transferBlock(f),
        el("div", { className: "pa-grid" }, [inventoryBlock(f, manage.catalog), plotsBlock(f, manage.catalog), ranchBlock(f, manage.catalog)]),
        el("h2", { text: "新功能（溫室、寵物、稱號、簽到、成就、圖鑑）" }),
        ...progress,
        el("h2", { text: "Go 版新增功能（唯讀）" }),
        ...(g instanceof Error ? [el("p", { className: "is-error", text: `Go 版新增功能資料載入失敗：${g.message}` })] : goFeatureBlocks(g)),
      );
    } catch (err) {
      body.replaceChildren(el("p", { className: "is-error", text: `玩家資料載入失敗：${err.message}` }));
    }
  }

  // ---------- Go 版新增功能（唯讀檢視，2026-11-16） ----------
  function plainTable(heads, rows, emptyText) {
    return el("div", { className: "table-wrap" }, [el("table", {}, [
      el("thead", {}, [el("tr", {}, heads.map((t) => el("th", { text: t })))]),
      el("tbody", {}, rows.length ? rows : [emptyRow(emptyText, heads.length)]),
    ])]);
  }

  const infoLine = (pairs) => el("p", { className: "info-line" },
    pairs.filter(Boolean).flatMap(([k, v], i) => [
      ...(i ? [document.createTextNode("　")] : []),
      document.createTextNode(`${k} `), el("strong", { text: v }),
    ]));

  const LAB_KINDS = { cross: "🧬 雜交", mutate: "☢️ 突變研究", clone: "🌱 育苗" };
  const readyText = (ready, at) => (ready ? "✅ 完成，等待領取" : `${fmtTime(at)} 完成`);

  function goFeatureBlocks(g) {
    const section = (key, title, build) => {
      const box = el("div", {}, [el("h3", { text: title })]);
      if (g.errors[key]) box.append(el("p", { className: "is-error", text: `讀取失敗：${g.errors[key]}` }));
      else box.append(...build());
      return box;
    };
    const lab = () => {
      const l = g.lab;
      if (!l.unlocked) return [el("p", { className: "muted", text: `尚未解鎖（農場 Lv.${l.unlock_level} 開放）。` })];
      if (!l.built) return [el("p", { className: "muted", text: "已解鎖，尚未建造實驗室。" })];
      return [
        infoLine([["研究等級", `Lv.${l.lab_level}`], ["經驗", l.next_exp ? `${fmtNum(l.exp)} / ${fmtNum(l.next_exp)}` : `${fmtNum(l.exp)}（已滿級）`],
          ["研究槽", `${l.slots - l.free_slots} / ${l.slots}（加購 ${l.extra_slots}）`],
          ["種子庫", `${l.seeds.length} / ${l.capacity}（擴充 Lv.${l.library_level}）`], ["今天已分享", `${l.sent_today} 次`]]),
        el("h4", { text: "研究槽" }),
        plainTable(["槽", "類型", "種子", "結果", "狀態"], l.jobs.map((j) => el("tr", {}, [
          td(`#${j.slot}`), td(LAB_KINDS[j.kind] || j.kind),
          td(j.father ? `${j.mother} × ${j.father}` : j.mother, "wrap"),
          td(j.kind === "clone" ? `${j.batches} 次` : j.result_name || "—"), td(readyText(j.ready, j.ready_at)),
        ])), "沒有進行中的研究"),
        el("h4", { text: "種子庫" }),
        plainTable(["#", "種子", "基因", "代數", "突變", "狀態"], l.seeds.map((x) => el("tr", {}, [
          td(x.id, "num"), td(x.hybrid ? `${x.crop_name}（雜交）` : x.crop_name), td(`${x.genes}（合計 ${x.gene_total}）`, "wrap"),
          td(x.generation, "num"), td(x.mutation_name || "—"), td(x.busy ? "培育中" : "—"),
        ])), "種子庫是空的"),
      ];
    };
    const cellar = () => {
      const c = g.cellar;
      if (!c.unlocked) return [el("p", { className: "muted", text: `尚未解鎖（農場 Lv.${c.unlock_level} 開放）。` })];
      return [
        infoLine([["木屑", fmtNum(c.sawdust)], ["加速沙漏", fmtNum(c.hourglasses)]]),
        plainTable(["菇床", "投入木屑", "狀態"], c.beds.map((b) => el("tr", {}, [
          td(`#${b.no}`), td(b.sawdust, "num"), td(readyText(b.ready, b.ready_at)),
        ])), "沒有種菇"),
      ];
    };
    const exploration = () => {
      const x = g.exploration;
      const t = x.trip;
      return [
        el("p", { text: t ? `${t.emoji} ${t.area_name}：${t.finished ? "✅ 已回來，等待查看結果" : `探險中，${fmtTime(t.ends_at)} 回來`}` : "沒有進行中的探險。" }),
        plainTable(["區域", "狀態", "探索次數", "下次可出發"], x.areas.map((a) => el("tr", {}, [
          td(`${a.emoji} ${a.name}`), td(a.unlocked ? "已解鎖" : `Lv.${a.unlock_level} 開放`),
          td(a.explore_count, "num"), td(a.next_at ? fmtTime(a.next_at) : "—"),
        ])), "沒有區域"),
      ];
    };
    const machines = () => [plainTable(["機器", "狀態"], g.machines.map((m) => el("tr", {}, [
      td(`${m.emoji} ${m.name}`),
      td(!m.owned ? (m.unlocked ? "未製作" : "未解鎖") : m.enabled ? "✅ 啟用" : "⏸️ 停用"),
    ])), "沒有機器")];
    const decor = () => [plainTable(["裝飾", "等級", "位置"], g.decor.map((d) => el("tr", {}, [
      td(`${d.emoji} ${d.name}`), td(d.tier), td(d.slot || "收起來"),
    ])), "沒有任何裝飾")];
    const fish = () => {
      const b = g.fish_basket;
      const a = b.auto_fish;
      let status = "沒有自動釣魚機";
      if (a.owned) {
        status = !a.enabled ? "⏸️ 停用" : a.paused ? "⚠️ 魚簍滿了，暫停中" : a.no_bait ? "⚠️ 沒有魚餌，暫停中"
          : `✅ 運作中${a.next_at ? `，下一條 ${fmtTime(a.next_at)}` : ""}`;
      }
      return [
        infoLine([["魚簍", `${fmtNum(b.count)} / ${fmtNum(b.capacity)} 條`], ["總價值", `${fmtNum(b.total_value)} 金`]]),
        infoLine([["自動釣魚機", status],
          a.owned ? ["加速", `Lv.${a.speed_level}`] : null,
          a.owned ? ["魚餌", a.bait_name ? `${a.bait_name}（${a.bait_left < 0 ? "不消耗" : `還能釣 ${a.bait_left} 條`}）` : "沒有裝備"] : null,
          a.owned && a.auto_sell ? ["自動販售", "開啟"] : null]),
        ...(a.caught ? [el("p", { className: "muted small", text: `上面的魚簍數量已包含這次讀取時補算的 ${a.caught} 條（玩家下次打開面板時才會真的寫入）。` })] : []),
      ];
    };
    return [
      el("p", { className: "muted small", text: `以玩家下次打開面板時會看到的狀態計算（自動化會先模擬結算），不會寫入資料庫。讀取時間 ${fmtTime(g.read_at)}。` }),
      el("div", { className: "pa-grid" }, [
        section("lab", "🧪 種子實驗室", lab),
        section("cellar", "🍄 地下菇房", cellar),
        section("exploration", "⛰️ 山洞探險", exploration),
        section("machines", "🔧 機器", machines),
        section("decor", "🎨 庭院擺設", decor),
        section("fish_basket", "🎣 魚簍與自動釣魚機", fish),
      ]),
    ];
  }

  // ---------- 群組：古代遺跡與日報（需要登入，2026-11-16） ----------
  async function loadGroupExtras(id) {
    const box = $("group-extras");
    if (!extra.admin.loggedIn) {
      box.replaceChildren(el("p", { className: "muted", text: "登入管理員後可以查看這個群組的古代遺跡與昨天的日報。" }));
      return;
    }
    box.replaceChildren(el("p", { className: "muted", text: "讀取中…" }));
    let x;
    try {
      x = await sendAdminRequest("GET", `/api/admin/groups/${encodeURIComponent(id)}/extras`);
    } catch (err) {
      if (id === extra.selectedGroupId) box.replaceChildren(el("p", { className: "is-error", text: `遺跡與日報載入失敗：${err.message}` }));
      return;
    }
    if (id !== extra.selectedGroupId) return;
    const ruins = el("div", {}, [el("h3", { text: "🏛️ 古代遺跡" })]);
    if (x.errors.ruins) ruins.append(el("p", { className: "muted", text: x.errors.ruins }));
    else {
      const r = x.ruins;
      ruins.append(infoLine([
        ["進度", r.completed ? `✅ 已修復（${fmtTime(r.completed_at)}）` : `第 ${r.stage + 1} / ${r.stages} 階段「${r.stage_name || ""}」${r.percent}%`],
        r.collapsed_at ? ["崩壞", fmtTime(r.collapsed_at)] : null,
      ]));
      if (r.materials.length) {
        ruins.append(plainTable(["材料", "已捐獻", "需要"], r.materials.map((m) => el("tr", {}, [
          td(m.name), td(fmtNum(m.donated), "num"), td(fmtNum(m.need), "num"),
        ])), ""));
      }
      ruins.append(el("h4", { text: "捐獻排行" }), plainTable(["農場", "稱號", "捐獻"], r.top.map((c) => el("tr", {}, [
        td(c.Name), td(c.Title || "—"), td(fmtNum(c.Quantity), "num"),
      ])), "還沒有人捐獻"));
      const gd = r.guardian;
      if (gd) {
        ruins.append(el("h4", { text: `🗿 ${gd.name}` }), infoLine([
          ["狀態", gd.defeated ? "已擊敗" : gd.active ? "本週出現中" : "尚未出現"],
          gd.active ? ["血量", `${fmtNum(Math.max(0, gd.hp_max - gd.damage))} / ${fmtNum(gd.hp_max)}`] : null,
          gd.active ? ["本週結束", fmtTime(gd.ends_at)] : null,
        ]));
        if (gd.top.length) {
          ruins.append(plainTable(["農場", "傷害"], gd.top.map((h) => el("tr", {}, [td(h.Name), td(fmtNum(h.Damage), "num")])), ""));
        }
      }
    }
    const news = el("div", {}, [el("h3", { text: "📰 昨天的日報" })]);
    if (x.errors.news) news.append(el("p", { className: "is-error", text: `讀取失敗：${x.errors.news}` }));
    else if (!x.news || x.news.empty) news.append(el("p", { className: "muted", text: "昨天沒有值得上報的消息。" }));
    else news.append(el("p", { className: "muted small", text: `${dateFmt(x.news.day)}（玩家在 Discord 看到的內容，Markdown 原文）` }),
      el("pre", { className: "news-text", text: x.news.text }));
    box.replaceChildren(el("div", { className: "pa-grid" }, [ruins, news]));
  }

  const dateFmt = (iso) => new Intl.DateTimeFormat("zh-TW", { timeZone: TZ, year: "numeric", month: "2-digit", day: "2-digit" })
    .format(new Date(iso));

  function initManage() {
    $("ef-weekdays").append(...WEEKDAYS.map((name, i) => {
      const input = el("input");
      input.type = "checkbox";
      input.value = String(i);
      const label = el("label", {}, [input]);
      label.append(` ${name}`);
      return label;
    }));
    $("ef-schedule").addEventListener("change", updateEventScheduleFields);
    $("ef-submit").addEventListener("click", submitEvent);
    $("ef-reset").addEventListener("click", () => { resetEventForm(); clearDirty("event-form-box"); setNote("ef-note", ""); });
    $("crf-submit").addEventListener("click", submitCrop);
    $("crf-grow").addEventListener("input", updateGrowText);
    $("crf-reset").addEventListener("click", () => { resetCropForm(); clearDirty("crop-form-box"); setNote("crf-note", ""); });
    $("atf-submit").addEventListener("click", submitAnimal);
    $("atf-reset").addEventListener("click", () => { resetAnimalForm(); clearDirty("animal-form-box"); setNote("atf-note", ""); });
    $("catalog-refresh").addEventListener("click", loadCatalog);
    $("pa-refresh").addEventListener("click", async () => {
      if (await confirmDiscard($("pa-body"), "重新載入")) loadPlayerAdmin();
    });
    // 重新載入會重建所有卡片：有未儲存的修改時先確認，避免直接丟掉
    $("fs-refresh").addEventListener("click", async () => {
      const dirty = [...document.querySelectorAll("details.feature-card.dirty")];
      if (dirty.length) {
        const names = dirty.map((d) => d.querySelector("summary strong")?.textContent.trim() || "").filter(Boolean);
        const answer = await confirmDialog({
          title: "放棄未儲存的修改？",
          message: `${names.length ? names.join("、") : `${dirty.length} 張卡片`}有還沒儲存的修改，重新載入後這些修改會消失。`,
          confirmText: "放棄修改並重新載入", danger: true,
        });
        if (!answer.ok) return;
      }
      loadFeatureSettings(true);
    });
    $("pa-player").addEventListener("focus", (e) => { manage.playerInput = e.target.value; });
    $("pa-player").addEventListener("change", async (e) => {
      if (!await confirmDiscard($("pa-body"), "換一位玩家")) {
        e.target.value = manage.playerInput || ""; // 取消：恢復原本的玩家
        return;
      }
      manage.playerInput = e.target.value;
      const pid = pickedPlayerId(e.target, extra.players);
      manage.playerId = pid || null;
      setNote("pa-note", pid === undefined ? "找不到這位玩家，請從建議清單選擇。" : "", pid === undefined ? "bad" : undefined);
      loadPlayerAdmin();
    });
    resetEventForm();
  }

  // ---------- 排名獎勵 ----------
  const rewardsState = { editId: null, settlementId: null };
  const REWARD_TYPES = { gold: "金幣", fertilizer: "化肥", earthworm: "人工養殖蚯蚓", patrol_ticket: "巡查券" };

  function rewardRow(rank, reward) {
    const type = selectEl(null, Object.entries(REWARD_TYPES), reward.reward_type);
    type.className = "rr-type";
    const amount = numInput(null, reward.amount, 1, 10000000);
    amount.classList.add("rr-amount", "wide-num");
    return el("div", { className: "controls rr-rank" }, [el("span", { text: `第 ${rank} 名` }), type, amount]);
  }

  function setRewardRows(rewards) {
    $("rr-rewards").replaceChildren(...rewards.map((r, i) => rewardRow(i + 1, r)));
  }

  function readRewardRows() {
    return [...document.querySelectorAll("#rr-rewards .rr-rank")].map((row) => ({
      reward_type: row.querySelector(".rr-type").value,
      amount: Number(row.querySelector(".rr-amount").value),
    }));
  }

  function resetRuleForm() {
    rewardsState.editId = null;
    $("rr-form-title").textContent = "新增排名獎勵規則";
    $("rr-submit").textContent = "新增規則";
    $("rr-name").value = "";
    $("rr-scope").value = "group";
    $("rr-metric").value = "money";
    $("rr-period").value = "weekly";
    $("rr-enabled").checked = true;
    setRewardRows([{ reward_type: "gold", amount: 2000 }]);
  }

  function fillRuleForm(r) {
    rewardsState.editId = r.id;
    $("rr-form-box").open = true;
    $("rr-form-title").textContent = `編輯規則 #${r.id}`;
    $("rr-submit").textContent = "儲存變更";
    $("rr-name").value = r.name;
    $("rr-scope").value = r.scope;
    $("rr-metric").value = r.metric;
    $("rr-period").value = r.period;
    $("rr-enabled").checked = r.enabled;
    setRewardRows(r.rewards);
    $("rr-note").textContent = "";
    $("rr-form-box").scrollIntoView({ block: "nearest" });
  }

  async function rewardsAction(method, url, body, okText) {
    try {
      const res = await adminRequest(method, url, body);
      setNote("rr-note", okText, "good");
      if (okText) toast(okText, "good");
      await loadRankingRewards();
      return res;
    } catch (err) {
      setNote("rr-note", `失敗：${err.message}`, "bad");
      toast(err.message, "bad");
      return null;
    }
  }

  async function submitRule() {
    const body = {
      name: $("rr-name").value.trim(), scope: $("rr-scope").value, metric: $("rr-metric").value,
      period: $("rr-period").value, rewards: readRewardRows(), enabled: $("rr-enabled").checked,
    };
    if (!validateForm($("rr-form-box"))) return;
    if (body.rewards.some((r) => !Number.isInteger(r.amount) || r.amount < 1)) {
      setNote("rr-note", "每個名次的獎勵數量必須是 1 以上的整數。", "bad");
      document.querySelectorAll("#rr-rewards .rr-amount").forEach((n) => checkField(n));
      return;
    }
    const id = rewardsState.editId;
    if (id !== null) {
      const answer = await confirmDialog({
        title: `儲存規則 #${id} 的變更`,
        message: "修改獎勵從下一次結算起生效；停用或改週期後從現在起算，不回溯補發。",
        confirmText: "儲存變更",
      });
      if (!answer.ok) return;
    }
    const res = id === null
      ? await rewardsAction("POST", "/api/admin/ranking-rules", body, "規則已新增。")
      : await rewardsAction("PUT", `/api/admin/ranking-rules/${id}`, body, `規則 #${id} 已更新。`);
    if (res) {
      const note = $("rr-note").textContent;
      resetRuleForm();
      clearDirty("rr-form-box");
      setNote("rr-note", note, "good");
    }
  }

  async function loadSettlementDetail() {
    const id = rewardsState.settlementId;
    const box = $("rs-detail");
    if (!id) { box.hidden = true; return; }
    try {
      const d = await fetchJson(`/api/monitor/ranking-settlements/${encodeURIComponent(id)}`);
      if (id !== rewardsState.settlementId) return;
      const group = d.scope === "group";
      const ranking = d.ranking.slice(0, 10).map((r) => `${r.rank}. ${group ? `#${r.group_id} ${r.group_name}` : r.player_name}：${fmtNum(r.score)}`);
      const awards = d.awards.map((a) => `第 ${a.rank} 名｜${a.player_name}：${a.reward_text}`);
      box.hidden = false;
      box.replaceChildren(
        el("h3", { text: `結算 #${d.id}「${d.rule_name}」｜${d.summary}` }),
        el("div", { className: "bp-grid" }, [
          bpSection("當期排名（前 10）", ranking),
          bpSection(`得獎名單（${awards.length} 人次）`, awards),
        ]),
      );
    } catch (err) {
      box.hidden = false;
      box.replaceChildren(el("p", { className: "muted", text: `結算紀錄載入失敗：${err.message}` }));
    }
  }

  async function loadRankingRewards() {
    try {
      const data = await fetchJson("/api/monitor/ranking-rewards?limit=100");
      const admin = extra.admin.loggedIn;
      const rows = data.rules.map((r) => {
        const cells = [
          td(r.id, "num"), td(r.name), td(r.scope_label), td(r.metric_label), td(r.period_label), td(r.rewards_text, "wrap"),
          td(`${fmtTime(r.current_period_start)} ～ ${fmtTime(r.current_period_end)}`), td(fmtTime(r.next_settle_at)),
          el("td", {}, [r.enabled ? badge("啟用", "good") : badge("已停用", "muted")]),
        ];
        if (admin) {
          cells.push(actionsTd([
            smallButton("編輯", () => fillRuleForm(r)),
            smallButton(r.enabled ? "停用" : "啟用", async () => {
              if (!await confirmToggle("排名獎勵規則", r.name, r.enabled, "之後的期間不再結算與發獎；已發出的獎勵會保留。")) return;
              rewardsAction("PUT", `/api/admin/ranking-rules/${r.id}/enabled`,
                { enabled: !r.enabled }, `規則 #${r.id} 已${r.enabled ? "停用" : "啟用"}。`);
            }),
            smallButton("刪除", async () => {
              if (!await confirmDelete(`刪除規則「${r.name}」`, "已結算的紀錄與發出的獎勵會保留。")) return;
              if (rewardsState.editId === r.id) resetRuleForm();
              rewardsAction("DELETE", `/api/admin/ranking-rules/${r.id}`, null, `規則 #${r.id} 已刪除。`);
            }, "danger"),
          ]));
        }
        return el("tr", {}, cells);
      });
      replaceRows($("rr-rows"), rows, "目前沒有排名獎勵規則", 10);
      const settleRows = data.settlements.map((s) => {
        const top = s.ranking[0];
        const winner = top && top.score > 0 ? (s.scope === "group" ? top.group_name : top.player_name) : "（無人得獎）";
        const tr = el("tr", { className: "clickable" }, [
          td(s.id, "num"), td(s.rule_name), td(s.summary), td(winner), td(s.award_count, "num"),
          td(fmtTime(s.settled_at)), td(s.settled_by),
        ]);
        if (s.id === rewardsState.settlementId) tr.classList.add("selected");
        tr.tabIndex = 0;
        const pick = () => { rewardsState.settlementId = s.id; loadRankingRewards(); };
        tr.addEventListener("click", pick);
        tr.addEventListener("keydown", (e) => { if (e.key === "Enter") pick(); });
        return tr;
      });
      replaceRows($("rs-rows"), settleRows, "尚未有結算紀錄", 7);
    } catch (err) {
      for (const id of ["rr-rows", "rs-rows"]) replaceRows($(id), [], `排名獎勵資料載入失敗：${err.message}`, 10);
    }
    await loadSettlementDetail();
  }

  function initRankingRewards() {
    $("rr-add-rank").addEventListener("click", () => {
      const rows = readRewardRows();
      if (rows.length >= 10) { $("rr-note").textContent = "最多設定 10 個名次。"; return; }
      setRewardRows([...rows, { reward_type: "gold", amount: 1000 }]);
    });
    $("rr-remove-rank").addEventListener("click", () => {
      const rows = readRewardRows();
      if (rows.length > 1) setRewardRows(rows.slice(0, -1));
    });
    $("rr-submit").addEventListener("click", submitRule);
    $("rr-reset").addEventListener("click", () => { resetRuleForm(); clearDirty("rr-form-box"); setNote("rr-note", ""); });
    $("rr-settle").addEventListener("click", async () => {
      const answer = await confirmDialog({
        title: "立即結算到期期間",
        message: "會結算所有已結束但尚未結算的排名期間並立即發獎；同一期間只會發獎一次。",
        confirmText: "開始結算",
      });
      if (!answer.ok) return;
      const res = await rewardsAction("POST", "/api/admin/ranking-rules/settle-due", null, "");
      if (res) {
        const text = res.settled.length ? `已結算 ${res.settled.length} 個期間。` : "目前沒有到期需要結算的期間。";
        setNote("rr-note", text, res.settled.length ? "good" : undefined);
        toast(text, res.settled.length ? "good" : "info");
      }
    });
    resetRuleForm();
  }

  // ---------- 釣魚管理：數據總覽、玩家紀錄（伺服器端搜尋與分頁）、魚類／釣具管理、機率設定 ----------
  // 表格每次自動更新都會重建；表單（魚類、釣具、機率設定）不會被自動更新覆蓋。
  const fish = {
    catalog: null, q: "", offset: 0, limit: 20, total: 0, playerId: null, editFish: null, editGear: null,
    settingsFilled: false, loading: false, loadedAt: 0,
  };
  // 自動更新（有遊戲操作時每幾秒一次）最短間隔：釣魚統計要整理全部的釣魚紀錄，太頻繁會拖慢網站
  const FISH_AUTO_REFRESH_MS = 60000;
  const RARITY_KEYS = ["common", "rare", "epic", "legendary"];
  const fishWeight = (g) => (g >= 1000 ? `${(g / 1000).toFixed(2)} kg` : `${g} g`);
  const fishRarity = (c, r) => `${c.labels.rarity_emoji[r] || ""} ${c.labels.rarities[r] || r}`;

  // force：切換到釣魚分頁時立即重新載入；自動更新則距離上次載入滿 FISH_AUTO_REFRESH_MS 才載入，上一次還沒完成時略過
  async function loadFishing(force = false) {
    if (fish.loading || (!force && Date.now() - fish.loadedAt < FISH_AUTO_REFRESH_MS)) return;
    fish.loading = true;
    try {
      await Promise.all([loadFishSummary(), loadFishPlayers(), loadFishCatalog(), loadFishPlayerDetail()]);
    } finally {
      fish.loading = false;
      fish.loadedAt = Date.now();
    }
  }

  // 選取玩家：只切換列表的反白並載入明細，不重新查詢整個玩家列表
  function selectFishPlayer(playerId) {
    fish.playerId = playerId;
    for (const tr of $("fish-player-rows").querySelectorAll("tr[data-player]")) {
      tr.classList.toggle("selected", Number(tr.dataset.player) === playerId);
    }
    loadFishPlayerDetail();
  }

  async function loadFishSummary() {
    try {
      const s = await fetchJson("/api/monitor/fishing/summary");
      const set = (id, v, sub) => { setNumber($(id), v); $(`${id}-sub`).textContent = sub; };
      set("fs-sessions", s.sessions, `進行中 ${fmtNum(s.active)}・設定版本 v${s.settings_version}`);
      set("fs-landed", s.landed, s.success_rate === null ? "尚無結束的釣魚" : `整體成功率 ${s.success_rate}%（基礎 ${s.base_success_pct}%）`);
      set("fs-failed", s.failed, Object.entries(s.by_status).filter(([k]) => !["landed", "casting", "fighting"].includes(k))
        .map(([k, n]) => `${(fish.catalog && fish.catalog.labels.statuses[k]) || k} ${n}`).join("・") || "沒有失敗紀錄");
      set("fs-gold", s.sell_gold, `售出 ${fmtNum(s.fish_sold)} 隻・購買釣具花費 ${fmtNum(s.gear_spent)}`);
      set("fs-legendary", s.legendary_caught, `魚簍中 ${fmtNum(s.in_baskets)} 隻・分享 ${fmtNum(s.shares)} 次`);
      set("fs-players", s.players, "有釣魚紀錄的農場數");
      const rows = RARITY_KEYS.map((r) => {
        const st = s.by_rarity[r] || { sessions: 0, landed: 0 };
        const rate = st.sessions ? `${((st.landed * 100) / st.sessions).toFixed(1)}%` : "—";
        const label = fish.catalog ? fishRarity(fish.catalog, r) : r;
        return el("tr", {}, [td(label), td(`${(s.rarity_bp[r] / 100).toFixed(2)}%`, "num"), td(fmtNum(st.sessions), "num"),
          td(fmtNum(st.landed), "num"), td(rate, "num")]);
      });
      replaceRows($("fish-rarity-rows"), rows, "尚無釣魚紀錄", 5);
    } catch (err) {
      replaceRows($("fish-rarity-rows"), [], `釣魚統計載入失敗：${err.message}`, 5);
    }
  }

  async function loadFishPlayers() {
    const params = new URLSearchParams({ limit: String(fish.limit), offset: String(fish.offset) });
    if (fish.q) params.set("q", fish.q);
    try {
      const data = await fetchJson(`/api/monitor/fishing/players?${params}`);
      fish.total = data.total;
      const rows = data.items.map((p) => {
        const eq = p.equipped || {};
        const tr = el("tr", { className: fish.playerId === p.player_id ? "clickable selected" : "clickable" }, [
          td(`#${p.player_id}`, "num"), td(p.player_name), td(p.discord_user_id || "—"), td(fmtNum(p.sessions), "num"),
          td(fmtNum(p.landed), "num"), td(fmtNum(p.failed), "num"), td(fmtNum(p.legendary), "num"),
          td(`${fmtNum(p.sold)}（${fmtNum(p.sold_gold)}）`, "num"), td(fmtNum(p.basket), "num"), td(fmtNum(p.shares), "num"),
          td([eq.rod, eq.line, eq.bait].filter(Boolean).join("／") || "未裝備", "wrap"), td(fmtTime(p.last_at)),
        ]);
        tr.dataset.player = String(p.player_id);
        tr.addEventListener("click", () => selectFishPlayer(p.player_id));
        return tr;
      });
      replaceRows($("fish-player-rows"), rows, fish.q ? "沒有符合搜尋的玩家" : "還沒有玩家釣魚", 12);
      const pages = Math.max(1, Math.ceil(data.total / fish.limit));
      const page = Math.floor(fish.offset / fish.limit) + 1;
      $("fish-player-info").textContent = data.total ? `第 ${page} / ${pages} 頁・共 ${fmtNum(data.total)} 位玩家` : "";
      $("fish-player-prev").disabled = fish.offset <= 0;
      $("fish-player-next").disabled = fish.offset + fish.limit >= data.total;
    } catch (err) {
      replaceRows($("fish-player-rows"), [], `玩家釣魚紀錄載入失敗：${err.message}`, 12);
    }
  }

  async function loadFishPlayerDetail() {
    const box = $("fish-player-detail");
    if (!fish.playerId) { box.hidden = true; return; }
    try {
      const d = await fetchJson(`/api/monitor/fishing/players/${encodeURIComponent(fish.playerId)}`);
      renderFishPlayerDetail(d);
      box.hidden = false;
    } catch (err) {
      $("fish-player-detail-body").replaceChildren(el("p", { className: "muted", text: `玩家明細載入失敗：${err.message}` }));
      box.hidden = false;
    }
  }

  function renderFishPlayerDetail(d) {
    const c = fish.catalog;
    const rarity = (r) => (c ? fishRarity(c, r) : r);
    const status = (s) => (c ? c.labels.statuses[s] || s : s);
    const name = d.summary ? d.summary.player_name : `#${d.player_id}`;
    $("fish-player-detail-title").textContent = `玩家釣魚明細：${name}（#${d.player_id}）`;
    const table = (heads, rows, emptyText) => el("div", { className: "table-wrap" }, [el("table", {}, [
      el("thead", {}, [el("tr", {}, heads.map((h) => el("th", { text: h })))]),
      el("tbody", {}, rows.length ? rows : [emptyRow(emptyText, heads.length)]),
    ])]);
    const catches = d.catches.map((f) => el("tr", {}, [
      td(`#${f.id}`, "num"), td(`${f.emoji} ${f.name}`), td(rarity(f.rarity)), td(fishWeight(f.weight_g), "num"),
      td(fmtNum(f.price), "num"), td(fmtTime(f.caught_at)),
      td(f.sold_at ? `已售 ${fmtNum(f.sold_price)}（${fmtTime(f.sold_at)}）` : "在魚簍"),
    ]));
    const sessions = d.sessions.map((s) => el("tr", {}, [
      td(`#${s.id}`, "num"), td(fmtTime(s.started_at)), statusTd(status(s.status), s.status === "landed" ? "good"
        : ["casting", "fighting"].includes(s.status) ? "info" : "bad"),
      td(rarity(s.rarity)), td(s.turns, "num"), td([s.rod, s.line, s.bait].filter(Boolean).join("／"), "wrap"),
      td(`v${s.settings_version}`),
    ]));
    const txs = d.transactions.map((t) => el("tr", {}, [
      td(fmtTime(t.created_at)), td(EVENT_LABELS[t.event_type] || t.event_type), goldCell(t.gold_delta), td(t.description, "wrap"),
    ]));
    const shares = d.shares.map((s) => el("tr", {}, [
      td(fmtTime(s.shared_at)), td(s.fish_name), td(rarity(s.rarity)), td(fishWeight(s.weight_g), "num"),
      td(s.group_name || (s.group_id ? `#${s.group_id}` : "—")),
    ]));
    const gear = d.gear.map((g) => el("tr", {}, [
      td(c ? c.labels.kinds[g.kind] : g.kind), td(g.name), td(g.kind === "bait" ? fmtNum(g.quantity) : "—", "num"),
      el("td", {}, [g.equipped ? badge("裝備中", "good") : badge("未裝備", "muted")]),
    ]));
    $("fish-player-detail-body").replaceChildren(
      el("h3", { text: "目前釣具" }), table(["類型", "名稱", "數量", "狀態"], gear, "沒有釣具"),
      el("h3", { text: "魚類捕獲紀錄（最近 30 筆）" }),
      table(["編號", "魚類", "稀有度", "重量", "價值", "捕獲時間", "狀態"], catches, "沒有捕獲紀錄"),
      el("h3", { text: "釣魚紀錄（最近 30 次）" }),
      table(["編號", "開始時間", "結果", "稀有度", "操作次數", "裝備", "設定"], sessions, "沒有釣魚紀錄"),
      el("h3", { text: "魚類販售與釣具購買" }), table(["時間", "類型", "金幣", "說明"], txs, "沒有交易"),
      el("h3", { text: "分享紀錄" }), table(["時間", "魚類", "稀有度", "重量", "群組"], shares, "沒有分享紀錄"),
    );
  }

  async function loadFishCatalog() {
    try {
      const c = await fetchJson("/api/monitor/fishing/catalog");
      fish.catalog = c;
      renderFishAdmin(c);
      renderGearAdmin(c);
      $("fset-version").textContent = `目前版本：v${c.settings_version}` + (c.history.length
        ? `（${c.history[0].created_by}・${fmtTime(c.history[0].created_at)}）` : "（尚未調整，使用預設值）");
      if (!fish.settingsFilled && !$("fish-settings-box").classList.contains("dirty")) {
        fillFishSettings(c.settings);
        fish.settingsFilled = true;
      }
      setFishSettingsEnabled(extra.admin.loggedIn);
      if (!fish.editGear && !$("gtf-effects").children.length) renderGearEffects($("gtf-kind").value, null);
    } catch (err) {
      for (const id of ["fish-admin-rows", "gear-admin-rows"]) replaceRows($(id), [], `釣魚目錄載入失敗：${err.message}`, 10);
    }
  }

  async function fishAction(noteId, method, url, body, okText) {
    try {
      const res = await adminRequest(method, url, body);
      setNote(noteId, okText, "good");
      toast(okText, "good");
      await loadFishCatalog();
      return res;
    } catch (err) {
      setNote(noteId, `失敗：${err.message}`, "bad");
      toast(err.message, "bad");
      return null;
    }
  }

  // ----- 魚類 -----
  function renderFishAdmin(c) {
    const admin = extra.admin.loggedIn;
    const rows = c.fish.map((f) => {
      const cells = [
        td(f.code), td(`${f.emoji} ${f.name}`), td(f.spot_name || ""), td(fishRarity(c, f.rarity)), td(`${f.min_price}–${f.max_price}`, "num"),
        td(`${fishWeight(f.min_weight_g)}–${fishWeight(f.max_weight_g)}`, "num"), td(f.difficulty, "num"),
        td(fishLimitText(c, f), "wrap"), td(fmtNum(f.caught), "num"), el("td", {}, [f.active ? badge("啟用", "good") : badge("已停用", "muted")]),
      ];
      if (admin) {
        cells.push(actionsTd([
          smallButton("編輯", () => fillFishForm(f)),
          smallButton(f.active ? "停用" : "啟用", async () => {
            if (!await confirmToggle("魚類", f.name, f.active, "這種魚不會再被釣到；已釣到的魚仍可販售。")) return;
            fishAction("ftf-note", "PUT", `/api/admin/fish-types/${encodeURIComponent(f.code)}/active`, { active: !f.active },
              `${f.name}已${f.active ? "停用" : "啟用"}。`);
          }),
        ]));
      }
      return el("tr", {}, cells);
    });
    replaceRows($("fish-admin-rows"), rows, "目前沒有魚類", 11);
    renderBaitChecks(c);
  }

  function baitNames(c, codes) {
    const names = Object.fromEntries(c.gear.map((g) => [g.code, `${g.emoji} ${g.name}`]));
    return (codes || []).map((code) => names[code] || code);
  }

  function fishLimitText(c, f) {
    const baits = baitNames(c, f.required_baits);
    const limit = limitText(f);
    const parts = [];
    if (baits.length) parts.push(`需要${baits.join("或")}`);
    if (limit !== "不限") parts.push(limit);
    return parts.join("；") || "不限";
  }

  // 指定魚餌的勾選框：依目前的魚餌清單建立；清單沒變時不重建（保留使用者正在勾選的狀態）
  function renderBaitChecks(c) {
    const box = $("ftf-baits");
    const baits = c.gear.filter((g) => g.kind === "bait");
    const key = baits.map((g) => g.code).join(",");
    if (box.dataset.codes === key) return;
    const checked = new Set(readBaits());
    for (const node of [...box.querySelectorAll("label")]) node.remove();
    for (const g of baits) {
      const input = el("input", {});
      input.type = "checkbox";
      input.dataset.bait = g.code;
      input.checked = checked.has(g.code);
      box.appendChild(el("label", {}, [input, document.createTextNode(` ${g.emoji} ${g.name}（${g.code}）`)]));
    }
    box.dataset.codes = key;
  }

  function readBaits() {
    return [...$("ftf-baits").querySelectorAll("input[data-bait]")].filter((x) => x.checked).map((x) => x.dataset.bait);
  }

  function fillBaits(codes) {
    for (const x of $("ftf-baits").querySelectorAll("input[data-bait]")) x.checked = (codes || []).includes(x.dataset.bait);
  }

  const FISH_FIELDS = [
    ["ftf-name", "name"], ["ftf-emoji", "emoji"], ["ftf-rarity", "rarity"], ["ftf-pmin", "min_price"],
    ["ftf-pmax", "max_price"], ["ftf-wmin", "min_weight_g"], ["ftf-wmax", "max_weight_g"], ["ftf-diff", "difficulty"],
    ["ftf-desc", "description"], ["ftf-sort", "sort_order"],
    // 釣點與習性（2026-12-21）
    ["ftf-spot", "spot"], ["ftf-temper", "temper"], ["ftf-layer", "layer"], ["ftf-bite", "bite"], ["ftf-tide", "tide"],
  ];
  const FISH_TEXT = new Set(["name", "emoji", "rarity", "description", "temper", "layer", "bite", "tide"]);
  const FISH_LABELS = {
    name: "名稱", emoji: "圖示", rarity: "稀有度", min_price: "最低售價", max_price: "最高售價", min_weight_g: "最小重量（g）",
    max_weight_g: "最大重量（g）", difficulty: "掙扎難度", description: "說明", sort_order: "排序",
    spot: "釣點", temper: "個性", layer: "水層", bite: "咬餌方式", tide: "潮汐", predator: "掠食魚",
  };

  function resetFishForm() {
    fish.editFish = null;
    $("ftf-title").textContent = "新增魚類";
    $("ftf-submit").textContent = "新增魚類";
    for (const id of ["ftf-code", "ftf-name", "ftf-desc"]) $(id).value = "";
    $("ftf-code").disabled = false;
    resetLimits("ftf");
    fillBaits([]);
    // 釣點與習性回到資料庫預設值（Migration 0063、0064）
    for (const [id, value] of [["ftf-spot", "0"], ["ftf-temper", "school"], ["ftf-layer", "mid"], ["ftf-bite", "nibble"],
      ["ftf-tide", ""], ["ftf-predator", "false"]]) $(id).value = value;
  }

  function fillFishForm(f) {
    fish.editFish = f.code;
    $("fish-form-box").open = true;
    $("ftf-title").textContent = `編輯魚類 ${f.name}（${f.code}）`;
    $("ftf-submit").textContent = "儲存變更";
    $("ftf-code").value = f.code;
    $("ftf-code").disabled = true;
    for (const [id, key] of FISH_FIELDS) $(id).value = String(f[key] ?? "");
    $("ftf-predator").value = String(!!f.predator);
    fillLimits("ftf", f);
    fillBaits(f.required_baits);
    $("ftf-note").textContent = "";
    $("fish-form-box").scrollIntoView({ block: "nearest" });
  }

  async function submitFish() {
    if (!validateForm($("fish-form-box"))) return;
    const body = {};
    for (const [id, key] of FISH_FIELDS) body[key] = FISH_TEXT.has(key) ? $(id).value.trim() : Number($(id).value);
    body.predator = $("ftf-predator").value === "true";
    if (body.min_price > body.max_price) {
      setNote("ftf-note", "失敗：最低售價不可高於最高售價。", "bad");
      return;
    }
    const lim = readLimits("ftf");
    if (lim.error) { setNote("ftf-note", `失敗：${lim.error}`, "bad"); return; }
    body.limits = lim.limits;
    body.required_baits = readBaits();
    const code = fish.editFish;
    let res;
    if (code === null) {
      body.code = $("ftf-code").value.trim();
      res = await fishAction("ftf-note", "POST", "/api/admin/fish-types", body, `已新增魚類 ${body.name}。`);
    } else {
      const before = fish.catalog.fish.find((x) => x.code === code);
      const diff = before ? changedFields([...FISH_FIELDS, ["ftf-predator", "predator"]], FISH_LABELS, before, body) : [];
      if (before) {
        const baitsBefore = baitNames(fish.catalog, before.required_baits).join("、") || "任何魚餌";
        const baitsAfter = baitNames(fish.catalog, body.required_baits).join("、") || "任何魚餌";
        if (baitsBefore !== baitsAfter) diff.push(["指定魚餌", baitsBefore, baitsAfter]);
        if (limitText(before) !== limitText(body.limits)) diff.push(["季節／時段", limitText(before), limitText(body.limits)]);
      }
      if (before && !diff.length) { setNote("ftf-note", "沒有任何變更。", "bad"); return; }
      const answer = await confirmDialog({
        title: `儲存魚類「${before ? before.name : code}」的變更`,
        message: "下一次拋竿起生效；已釣到的魚保留捕獲當下的稀有度與價值。",
        diff: diff.length ? diff : null, confirmText: "儲存變更",
      });
      if (!answer.ok) return;
      res = await fishAction("ftf-note", "PUT", `/api/admin/fish-types/${encodeURIComponent(code)}`, body, `${body.name}已更新。`);
    }
    if (res) {
      const note = $("ftf-note").textContent;
      resetFishForm();
      clearDirty("fish-form-box");
      setNote("ftf-note", note, "good");
    }
  }

  // ----- 釣具 -----
  function renderGearAdmin(c) {
    const admin = extra.admin.loggedIn;
    const rows = c.gear.map((g) => {
      const cells = [
        td(g.code), td(c.labels.kinds[g.kind]), td(`${g.emoji} ${g.name}`), td(fmtNum(g.price), "num"), td(g.required_level, "num"),
        td(g.stock === null ? "不限量" : fmtNum(g.stock), "num"), td(g.effects_text, "wrap"), td(fmtNum(g.owners), "num"),
        el("td", {}, [g.active ? badge("販售中", "good") : badge("已停用", "muted")]),
      ];
      if (admin) {
        cells.push(actionsTd([
          smallButton("編輯", () => fillGearForm(g)),
          smallButton(g.active ? "停用" : "啟用", async () => {
            if (!await confirmToggle("釣具", g.name, g.active, "商店不再販售；玩家已持有的仍可裝備使用。")) return;
            fishAction("gtf-note", "PUT", `/api/admin/fishing-gear/${encodeURIComponent(g.code)}/active`, { active: !g.active },
              `${g.name}已${g.active ? "停用" : "啟用"}。`);
          }),
        ]));
      }
      return el("tr", {}, cells);
    });
    replaceRows($("gear-admin-rows"), rows, "目前沒有釣具", 10);
  }

  function renderGearEffects(kind, effects) {
    const c = fish.catalog;
    if (!c) return;
    const limits = c.ranges.effects[kind];
    $("gtf-effects").replaceChildren(...Object.entries(limits).map(([key, [min, max]]) => {
      const input = el("input");
      input.type = "number";
      input.id = `gtf-eff-${key}`;
      input.min = String(min);
      input.max = String(max);
      input.step = "1";
      input.required = true;
      input.dataset.effect = key;
      input.value = String(effects && effects[key] !== undefined ? effects[key] : min);
      const label = el("label", { className: "req" }, []);
      label.append(`${c.labels.effects[key] || key}（${min}–${max}） `, input);
      return label;
    }));
  }

  const GEAR_FIELDS = [
    ["gtf-name", "name"], ["gtf-emoji", "emoji"], ["gtf-price", "price"], ["gtf-level", "required_level"],
    ["gtf-stock", "stock"], ["gtf-sort", "sort_order"], ["gtf-desc", "description"],
  ];
  const GEAR_TEXT = new Set(["name", "emoji", "description"]);
  const GEAR_LABELS = {
    name: "名稱", emoji: "圖示", price: "價格", required_level: "需要等級", stock: "庫存", sort_order: "排序", description: "說明",
    effects: "效果",
  };

  function resetGearForm() {
    fish.editGear = null;
    $("gtf-title").textContent = "新增釣具";
    $("gtf-submit").textContent = "新增釣具";
    for (const id of ["gtf-code", "gtf-name", "gtf-desc", "gtf-stock"]) $(id).value = "";
    $("gtf-code").disabled = $("gtf-kind").disabled = false;
    renderGearEffects($("gtf-kind").value, null);
  }

  function fillGearForm(g) {
    fish.editGear = g.code;
    $("gear-form-box").open = true;
    $("gtf-title").textContent = `編輯釣具 ${g.name}（${g.code}）`;
    $("gtf-submit").textContent = "儲存變更";
    $("gtf-code").value = g.code;
    $("gtf-kind").value = g.kind;
    $("gtf-code").disabled = $("gtf-kind").disabled = true;
    for (const [id, key] of GEAR_FIELDS) $(id).value = g[key] === null ? "" : String(g[key]);
    renderGearEffects(g.kind, g.effects);
    $("gtf-note").textContent = "";
    $("gear-form-box").scrollIntoView({ block: "nearest" });
  }

  async function submitGear() {
    if (!validateForm($("gear-form-box"))) return;
    const body = { effects: {} };
    for (const [id, key] of GEAR_FIELDS) {
      const v = $(id).value.trim();
      body[key] = GEAR_TEXT.has(key) ? v : key === "stock" && v === "" ? null : Number(v);
    }
    $("gtf-effects").querySelectorAll("input[data-effect]").forEach((i) => { body.effects[i.dataset.effect] = Number(i.value); });
    const code = fish.editGear;
    let res;
    if (code === null) {
      Object.assign(body, { code: $("gtf-code").value.trim(), kind: $("gtf-kind").value });
      res = await fishAction("gtf-note", "POST", "/api/admin/fishing-gear", body, `已新增釣具 ${body.name}。`);
    } else {
      const before = fish.catalog.gear.find((x) => x.code === code);
      const diff = before ? changedFields(GEAR_FIELDS, GEAR_LABELS, before, body) : [];
      if (before) {
        for (const [k, v] of Object.entries(body.effects)) {
          if (before.effects[k] !== v) diff.push([fish.catalog.labels.effects[k] || k, String(before.effects[k]), String(v)]);
        }
      }
      if (before && !diff.length) { setNote("gtf-note", "沒有任何變更。", "bad"); return; }
      const answer = await confirmDialog({
        title: `儲存釣具「${before ? before.name : code}」的變更`,
        message: "價格與庫存立即生效；效果從下一次拋竿起生效（進行中的釣魚不受影響）。",
        diff: diff.length ? diff : null, confirmText: "儲存變更",
      });
      if (!answer.ok) return;
      res = await fishAction("gtf-note", "PUT", `/api/admin/fishing-gear/${encodeURIComponent(code)}`, body, `${body.name}已更新。`);
    }
    if (res) {
      const note = $("gtf-note").textContent;
      resetGearForm();
      clearDirty("gear-form-box");
      setNote("gtf-note", note, "good");
    }
  }

  // ----- 機率設定 -----
  function settingInput(id, value, min, max, step = "1") {
    const input = el("input");
    input.type = "number";
    input.id = id;
    input.min = String(min);
    input.max = String(max);
    input.step = step;
    input.required = true;
    input.value = String(value);
    return input;
  }

  function fillFishSettings(s) {
    const c = fish.catalog;
    $("fset-rarity").replaceChildren(...RARITY_KEYS.map((r) => {
      const input = settingInput(`fset-bp-${r}`, (s.rarity_bp[r] / 100).toFixed(2), 0, 100, "0.01");
      input.addEventListener("input", updateFishSum);
      const label = el("label", { className: "req" }, []);
      label.append(`${fishRarity(c, r)} `, input);
      return label;
    }));
    $("fset-basic").replaceChildren(...Object.entries(c.ranges.settings).map(([key, [min, max]]) => {
      const label = el("label", { className: "req" }, []);
      label.append(`${c.labels.settings[key]}（${min}–${max}） `, settingInput(`fset-${key}`, s[key], min, max));
      return label;
    }));
    const keys = Object.keys(c.ranges.difficulty);
    $("fset-diff-head").replaceChildren(el("tr", {}, [el("th", { text: "稀有度" }),
      ...keys.map((k) => el("th", { text: `${c.labels.difficulty[k]}（${c.ranges.difficulty[k].join("–")}）` }))]));
    $("fset-diff-rows").replaceChildren(...RARITY_KEYS.map((r) => el("tr", {}, [td(fishRarity(c, r)),
      ...keys.map((k) => {
        const [min, max] = c.ranges.difficulty[k];
        const input = settingInput(`fset-d-${r}-${k}`, s.difficulty[r][k], min, max);
        input.className = "qty";
        input.setAttribute("aria-label", `${c.labels.rarities[r]}${c.labels.difficulty[k]}`);
        return el("td", {}, [input]);
      })])));
    updateFishSum();
    setFishSettingsEnabled(extra.admin.loggedIn);
  }

  function setFishSettingsEnabled(on) {
    $("fish-settings-box").querySelectorAll("input").forEach((i) => { i.disabled = !on; });
  }

  function updateFishSum() {
    const sum = RARITY_KEYS.reduce((acc, r) => acc + Math.round(Number($(`fset-bp-${r}`).value) * 100), 0);
    setNote("fset-sum", sum === 10000 ? "✓ 合計 100%" : `✕ 合計 ${(sum / 100).toFixed(2)}%，必須剛好是 100%`, sum === 10000 ? "good" : "bad");
    return sum;
  }

  function readFishSettings() {
    const c = fish.catalog;
    const body = { rarity_bp: {}, difficulty: {} };
    for (const r of RARITY_KEYS) body.rarity_bp[r] = Math.round(Number($(`fset-bp-${r}`).value) * 100);
    for (const key of Object.keys(c.ranges.settings)) body[key] = Number($(`fset-${key}`).value);
    for (const r of RARITY_KEYS) {
      body.difficulty[r] = {};
      for (const k of Object.keys(c.ranges.difficulty)) body.difficulty[r][k] = Number($(`fset-d-${r}-${k}`).value);
    }
    return body;
  }

  async function submitFishSettings() {
    if (!validateForm($("fish-settings-box"))) return;
    if (updateFishSum() !== 10000) { setNote("fset-note", "失敗：稀有度出現機率合計必須是 100%。", "bad"); return; }
    const c = fish.catalog;
    const body = readFishSettings();
    const before = c.settings;
    const diff = [];
    for (const r of RARITY_KEYS) {
      if (before.rarity_bp[r] !== body.rarity_bp[r]) {
        diff.push([`${c.labels.rarities[r]}出現機率`, `${before.rarity_bp[r] / 100}%`, `${body.rarity_bp[r] / 100}%`]);
      }
    }
    for (const key of Object.keys(c.ranges.settings)) {
      if (before[key] !== body[key]) diff.push([c.labels.settings[key], String(before[key]), String(body[key])]);
    }
    for (const r of RARITY_KEYS) {
      for (const k of Object.keys(c.ranges.difficulty)) {
        if (before.difficulty[r][k] !== body.difficulty[r][k]) {
          diff.push([`${c.labels.rarities[r]}${c.labels.difficulty[k]}`, String(before.difficulty[r][k]), String(body.difficulty[r][k])]);
        }
      }
    }
    if (!diff.length) { setNote("fset-note", "沒有任何變更。", "bad"); return; }
    const answer = await confirmDialog({
      title: "儲存釣魚設定（新增版本）",
      message: "只影響之後開始的釣魚；進行中的釣魚仍使用開始時的設定。稀有度機率與基礎成功率互相獨立。",
      diff, confirmText: "儲存設定",
    });
    if (!answer.ok) return;
    try {
      const res = await adminRequest("PUT", "/api/admin/fishing-settings", body);
      setNote("fset-note", `已儲存為版本 v${res.version}。`, "good");
      toast(`釣魚設定已更新為 v${res.version}。`, "good");
      clearDirty("fish-settings-box");
      fish.settingsFilled = false;
      await loadFishCatalog();
      loadFishSummary();
    } catch (err) {
      setNote("fset-note", `失敗：${err.message}`, "bad");
      toast(err.message, "bad");
    }
  }

  function initFishing() {
    let debounce = null;
    $("fish-player-search").addEventListener("input", (e) => {
      clearTimeout(debounce);
      debounce = setTimeout(() => { fish.q = e.target.value.trim().slice(0, 40); fish.offset = 0; loadFishPlayers(); }, 300);
    });
    $("fish-player-prev").addEventListener("click", () => { fish.offset = Math.max(0, fish.offset - fish.limit); loadFishPlayers(); });
    $("fish-player-next").addEventListener("click", () => { fish.offset += fish.limit; loadFishPlayers(); });
    $("fish-player-close").addEventListener("click", () => selectFishPlayer(null));
    $("ftf-submit").addEventListener("click", submitFish);
    $("ftf-reset").addEventListener("click", () => { resetFishForm(); clearDirty("fish-form-box"); setNote("ftf-note", ""); });
    $("gtf-submit").addEventListener("click", submitGear);
    $("gtf-reset").addEventListener("click", () => { resetGearForm(); clearDirty("gear-form-box"); setNote("gtf-note", ""); });
    $("gtf-kind").addEventListener("change", (e) => renderGearEffects(e.target.value, null));
    $("fset-submit").addEventListener("click", submitFishSettings);
    $("fset-reset").addEventListener("click", () => {
      if (!fish.catalog) return;
      fillFishSettings(fish.catalog.settings);
      clearDirty("fish-settings-box");
      setNote("fset-note", "已還原為目前設定。");
    });
    $("fset-defaults").addEventListener("click", () => {
      if (!fish.catalog) return;
      fillFishSettings(fish.catalog.defaults);
      setNote("fset-note", "已填入預設值，按「儲存設定」才會生效。");
    });
  }

  // ---------- 世界 Boss：活動列表、詳情（補給、排行、捐獻與領獎紀錄）與管理表單 ----------
  const boss = { selected: null, data: null, detail: null, formsFor: null, scheduleId: null, scheduleFilled: false };
  const BOSS_SUPPLIES = ["food", "medical", "combat", "equipment"];
  const BOSS_OUTCOMES = { victory: "勝利", participation: "參與" };
  const BOSS_END_REASONS = { defeated: "Boss 被擊敗", timeout: "時間到", admin: "管理員結束" };

  function bossItemsText(items) {
    return Object.entries(items || {}).map(([code, qty]) => `${code}×${qty}`).join(", ");
  }

  // 「crystal×1, gear*2」→ {crystal: 1, gear: 2}；格式錯誤時丟出可讀的錯誤
  function parseBossItems(text, label) {
    const out = {};
    for (const raw of text.split(/[,，\n]/)) {
      const part = raw.trim();
      if (!part) continue;
      const m = part.match(/^([a-z][a-z0-9_]{1,31})\s*[×x*]\s*(\d+)$/);
      if (!m) throw new Error(`${label}「${part}」格式不正確，請用「代碼×數量」。`);
      out[m[1]] = Number(m[2]);
    }
    return out;
  }

  function bossActionButtons(e) {
    if (!extra.admin.loggedIn || e.state === "ended" || e.state === "defeated") return el("td");
    const actions = [];
    if (e.state === "scheduled") actions.push(["start", "立即開始", ""]);
    if (e.state === "active") actions.push(["pause", "暫停", ""]);
    if (e.state === "paused") actions.push(["resume", "繼續", ""]);
    actions.push(["end", "結束", "danger"]);
    return el("td", {}, actions.map(([action, label, cls]) => {
      const btn = el("button", { className: cls, text: label });
      btn.type = "button";
      btn.addEventListener("click", (ev) => { ev.stopPropagation(); bossAction(e, action, label); });
      return btn;
    }));
  }

  async function bossAction(e, action, label) {
    const messages = {
      start: "活動會立即開始，玩家可以開始捐獻。",
      pause: "暫停期間 Boss 不會受到傷害，玩家也不能捐獻；活動結束時間不變。",
      resume: "繼續後恢復自動作戰與捐獻。",
      end: "結束後無法恢復；玩家可以依目前結果領取獎勵（未擊敗則發參與獎勵）。",
    };
    const answer = await confirmDialog({
      title: `${label}「${e.name}」`, message: messages[action], confirmText: label, danger: action === "end",
    });
    if (!answer.ok) return;
    try {
      await adminRequest("POST", `/api/admin/world-boss/${e.event_id}/${action}`);
      toast(`已${label}世界 Boss「${e.name}」。`, "good");
      await loadWorldBoss();
    } catch (err) {
      toast(`${label}失敗：${err.message}`, "bad");
    }
  }

  async function loadWorldBoss() {
    const scopes = extra.groups.map((g) => [g.group_id, `🏠 #${g.group_id} ${g.name}`]);
    fillSelect($("wbf-group"), scopes, "🌏 全服（所有玩家）");
    fillSelect($("wsc-group"), scopes, "🌏 全服（所有玩家）");
    try {
      boss.data = await fetchJson("/api/monitor/world-boss?limit=200");
    } catch (err) {
      replaceRows($("wb-rows"), [], `世界 Boss 資料載入失敗：${err.message}`, 9);
      return;
    }
    const d = boss.data.defaults;
    if (!$("wbf-name").value) $("wbf-name").value = d.name;
    if (!$("wbf-hp").value) $("wbf-hp").value = d.max_hp;
    if (!$("wbf-start").value) {
      const now = new Date();
      $("wbf-start").value = localInput(now);
      $("wbf-end").value = localInput(new Date(now.getTime() + d.duration_hours * 3600000));
    }
    $("wbs-codes").textContent = "可捐獻代碼：" + d.donatable.map((x) => `${x.code}（${x.name}）`).join("、");
    const rows = boss.data.events.map((e) => {
      const tr = el("tr", { className: "clickable" }, [
        td(e.event_id, "num"), td(e.group_name), td(e.schedule_id ? `${e.name}（排程）` : e.name), statusTd(e.state_label),
        progressTd(fmtNum(e.hp), fmtNum(e.max_hp), e.hp_pct), td(fmtNum(e.participants), "num"),
        td(fmtNum(e.total_quantity), "num"), td(`${fmtTime(e.starts_at)} ～ ${fmtTime(e.ends_at)}`),
        bossActionButtons(e),
      ]);
      if (e.event_id === boss.selected) tr.classList.add("selected");
      tr.addEventListener("click", () => { boss.selected = e.event_id; boss.formsFor = null; loadWorldBoss(); });
      return tr;
    });
    replaceRows($("wb-rows"), rows, "目前沒有世界 Boss 活動", 9);
    replaceRows($("wbsch-rows"), scheduleRows(boss.data.schedules), "目前沒有排程", 9);
    if (!boss.scheduleFilled) { boss.scheduleFilled = true; fillScheduleForm(null); }
    await loadWorldBossDetail();
  }

  async function loadWorldBossDetail() {
    const box = $("wb-detail");
    if (!boss.selected) { box.hidden = true; return; }
    let v;
    try {
      v = await fetchJson(`/api/monitor/world-boss/${boss.selected}`);
    } catch (err) {
      box.hidden = true;
      return;
    }
    boss.detail = v;
    box.hidden = false;
    $("wb-detail-title").textContent = `#${v.event_id} ${v.name}（${v.scope_label}）`;
    $("wb-detail-meta").textContent = `${v.state_label}・HP ${fmtNum(v.hp)} / ${fmtNum(v.max_hp)}（${v.hp_pct}%）・`
      + `${fmtTime(v.starts_at)} ～ ${fmtTime(v.ends_at)}・建立者 ${v.created_by}`;
    $("wb-supplies").replaceChildren(...v.supplies.map((s) => el("li", {
      text: `${s.emoji} ${s.name}（${s.effect}）：${fmtNum(s.progress)} / ${fmtNum(s.target)}（${s.ratio_pct}%）`,
    })));
    const status = [
      `攻擊倍率 ×${v.attack_mult}・出勤率 ${v.uptime_pct}%・每小時傷害 ${fmtNum(v.damage_per_hour)}`,
      `活躍參與人數 ${fmtNum(v.participants)}・捐獻 ${fmtNum(v.donations)} 次`,
      `活動總捐獻量 ${fmtNum(v.total_quantity)} 個・總積分 ${fmtNum(v.total_points)}`,
      v.ended_at ? `已結束：${fmtTime(v.ended_at)}（${BOSS_END_REASONS[v.end_reason] || v.end_reason}）` : "尚未結算",
      v.settled_at ? `結算確認：${fmtTime(v.settled_at)}・已領獎 ${fmtNum(v.claims)} 人` : "獎勵：活動結束後開放領取",
    ];
    if (v.paused_at) status.push(`暫停於 ${fmtTime(v.paused_at)}`);
    $("wb-status").replaceChildren(...status.map((t) => el("li", { text: t })));
    const r = v.rewards_text;
    const rewardLines = [`勝利：${r.victory}`, `參與：${r.participation}`];
    if (r.min_points) rewardLines.unshift(`參與門檻：積分 ≥ ${fmtNum(r.min_points)}（未達沒有任何獎勵）`);
    if (r.bonus_points) rewardLines.push(`積分 ≥ ${fmtNum(r.bonus_points)}：${r.bonus}`);
    r.rank.forEach((t, i) => rewardLines.push(`第 ${i + 1} 名：${t}`));
    if (r.title) rewardLines.push(`稱號「${r.title}」：擊敗時前 ${r.title_top} 名`);
    $("wb-reward-list").replaceChildren(...rewardLines.map((t) => el("li", { text: t })));
    replaceRows($("wb-rank-rows"), v.ranking.map((x) => el("tr", {}, [
      td(x.rank, "num"), td(x.player_name), td(fmtNum(x.points), "num"), td(fmtNum(x.quantity), "num"),
      td(fmtNum(x.donations), "num"), td(fmtTime(x.first_at)),
    ])), "還沒有玩家捐獻", 6);
    replaceRows($("wb-log-rows"), v.contributions.map((c) => el("tr", {}, [
      td(fmtTime(c.created_at)), td(c.player_name), td(c.category_name), td(c.item_name), td(fmtNum(c.quantity), "num"),
      td(c.supply), td(fmtNum(c.points), "num"), td(fmtNum(c.damage), "num"),
    ])), "沒有捐獻紀錄", 8);
    replaceRows($("wb-claim-rows"), v.claim_rows.map((c) => el("tr", {}, [
      td(fmtTime(c.claimed_at)), td(c.player_name), td(c.rank, "num"), td(fmtNum(c.points), "num"),
      td(BOSS_OUTCOMES[c.outcome] || c.outcome), td(fmtNum(c.gold), "num"), td(c.items_text, "wrap"), td(c.title || "—"),
    ])), "沒有獎勵發放紀錄", 8);
    if (boss.formsFor !== v.event_id) fillBossForms(v);
  }

  // 只在切換活動時填入表單，避免自動更新覆蓋正在編輯的內容
  function fillBossForms(v) {
    boss.formsFor = v.event_id;
    $("wbb-name").value = v.name;
    $("wbb-hp").value = v.max_hp;
    $("wbb-start").value = localInput(new Date(v.starts_at));
    $("wbb-end").value = localInput(new Date(v.ends_at));
    const s = v.settings;
    $("wbs-dph").value = s.base_damage_per_hour;
    $("wbs-instant").value = s.instant_damage_per_point;
    $("wbs-gpp").value = s.gold_per_point;
    $("wbs-sgpp").value = s.special_crop_gold_per_point ?? 50;
    $("wbs-crop").value = s.crop_supply;
    $("wbs-fish").value = s.fish_supply;
    for (const code of BOSS_SUPPLIES) $(`wbs-t-${code}`).value = s.supply_targets[code];
    $("wbs-cap").value = s.effects.ratio_cap_pct;
    $("wbs-uptime").value = s.effects.base_uptime_pct;
    $("wbs-medical").value = s.effects.medical_recovery_pct;
    $("wbs-combat").value = s.effects.combat_attack_pct;
    $("wbs-equipment").value = s.effects.equipment_attack_pct;
    $("wbs-per-item").value = s.limits.per_item_max;
    $("wbs-per-action").value = s.limits.per_action_max;
    $("wbs-items").replaceChildren(...Object.entries(s.items).map(([code, x]) => bossItemRow(code, x.supply, x.points)));
    fillBossRewards("wbr", v.rewards);
    for (const id of ["wb-basic-box", "wb-settings-box", "wb-rewards-box"]) clearDirty(id);
  }

  // 指定物品的一列：物品＋補給類型＋積分（送出格式與原本相同：{代碼: {supply, points}}）
  const BOSS_SUPPLY_OPTIONS = [["food", "糧食"], ["medical", "醫療"], ["combat", "戰鬥"], ["equipment", "裝備"]];
  function bossItemRow(code, supply = "food", points = 1) {
    const list = (boss.data && boss.data.defaults.donatable) || [];
    const options = list.map((x) => [x.code, `${x.name}（${x.code}）`]);
    if (code && !list.some((x) => x.code === code)) options.unshift([code, code]); // 保留清單外的既有代碼
    const item = selectEl(null, options, code || (options[0] && options[0][0]));
    item.className = "wbs-item-code";
    item.setAttribute("aria-label", "物品");
    const kind = selectEl(null, BOSS_SUPPLY_OPTIONS, supply);
    kind.className = "wbs-item-supply";
    kind.setAttribute("aria-label", "補給類型");
    const pts = numInput(null, points, 0, 100000);
    pts.classList.add("wbs-item-points");
    pts.setAttribute("aria-label", "積分");
    const row = el("div", { className: "controls wbs-item-row" }, [item, kind, el("span", { className: "muted small", text: "積分" }), pts]);
    row.appendChild(smallButton("移除", () => {
      row.remove();
      $("wb-settings-box").classList.add("dirty");
    }, "danger"));
    return row;
  }

  function bossSettingsBody() {
    const items = {};
    $("wbs-items").querySelectorAll(".wbs-item-row").forEach((row, i) => {
      const code = row.querySelector(".wbs-item-code").value;
      const pts = row.querySelector(".wbs-item-points");
      const points = Number(pts.value);
      if (!code) throw new Error(`指定物品第 ${i + 1} 列請選擇物品。`);
      if (pts.value === "" || !Number.isInteger(points) || points < 0 || points > 100000) {
        pts.focus();
        throw new Error(`指定物品第 ${i + 1} 列的積分必須是 0–100,000 的整數。`);
      }
      if (items[code]) throw new Error(`指定物品「${code}」重複了，請移除其中一列。`);
      items[code] = { supply: row.querySelector(".wbs-item-supply").value, points };
    });
    const num = (id) => Number($(id).value);
    return {
      base_damage_per_hour: num("wbs-dph"), instant_damage_per_point: num("wbs-instant"), gold_per_point: num("wbs-gpp"),
      special_crop_gold_per_point: num("wbs-sgpp"),
      crop_supply: $("wbs-crop").value, fish_supply: $("wbs-fish").value,
      supply_targets: Object.fromEntries(BOSS_SUPPLIES.map((c) => [c, num(`wbs-t-${c}`)])),
      effects: {
        ratio_cap_pct: num("wbs-cap"), base_uptime_pct: num("wbs-uptime"), medical_recovery_pct: num("wbs-medical"),
        combat_attack_pct: num("wbs-combat"), equipment_attack_pct: num("wbs-equipment"),
      },
      limits: { per_item_max: num("wbs-per-item"), per_action_max: num("wbs-per-action") },
      items,
    };
  }

  // 獎勵表單（活動的 wbr-*、排程的 wsr-* 共用）
  function bossRewardsBody(p = "wbr") {
    const rank = $(`${p}-rank`).value.split("\n").map((l) => l.trim()).filter(Boolean).map((line, i) => {
      const [gold, ...rest] = line.split(/\s+/);
      if (!/^\d+$/.test(gold)) throw new Error(`排名獎勵第 ${i + 1} 行要以金幣數字開頭。`);
      return { gold: Number(gold), items: parseBossItems(rest.join(","), `第 ${i + 1} 名獎勵`) };
    });
    const part = (k, label) => ({ gold: Number($(`${p}-${k}-gold`).value), items: parseBossItems($(`${p}-${k}-items`).value, label) });
    return {
      min_points: Number($(`${p}-min-points`).value),
      victory: part("v", "勝利獎勵"), participation: part("p", "參與獎勵"),
      bonus_points: Number($(`${p}-b-points`).value), bonus: part("b", "達標獎勵"),
      rank, title: $(`${p}-title`).value.trim(), title_top: Number($(`${p}-title-top`).value),
    };
  }

  function fillBossRewards(p, r) {
    for (const [k, key] of [["v", "victory"], ["p", "participation"], ["b", "bonus"]]) {
      $(`${p}-${k}-gold`).value = r[key].gold;
      $(`${p}-${k}-items`).value = bossItemsText(r[key].items);
    }
    $(`${p}-b-points`).value = r.bonus_points;
    $(`${p}-min-points`).value = r.min_points ?? 0;
    $(`${p}-rank`).value = r.rank.map((x) => `${x.gold} ${bossItemsText(x.items).replace(/, /g, " ")}`.trim()).join("\n");
    $(`${p}-title`).value = r.title;
    $(`${p}-title-top`).value = r.title_top;
  }

  // ---------- 世界 Boss 排程 ----------
  function scheduleRows(list) {
    return list.map((s) => {
      const btns = [];
      if (extra.admin.loggedIn) {
        const toggle = el("button", { text: s.enabled ? "停用" : "啟用" });
        toggle.type = "button";
        toggle.addEventListener("click", (ev) => { ev.stopPropagation(); toggleSchedule(s); });
        const del = el("button", { className: "danger", text: "刪除" });
        del.type = "button";
        del.addEventListener("click", (ev) => { ev.stopPropagation(); deleteSchedule(s); });
        btns.push(toggle, del);
      }
      const next = s.next_event ? `#${s.next_event.event_id} ${fmtTime(s.next_event.starts_at)}` : "—";
      const tr = el("tr", { className: "clickable" }, [
        td(s.schedule_id, "num"), td(s.name), td(s.group_name), td(s.time_text, "wrap"), td(fmtNum(s.max_hp), "num"),
        td(next), td(s.upcoming_slots.slice(0, 3).map(fmtTime).join("、") || "—", "wrap"),
        statusTd(s.enabled ? "啟用中" : "已停用", s.enabled ? "good" : "muted"), el("td", {}, btns),
      ]);
      if (s.schedule_id === boss.scheduleId) tr.classList.add("selected");
      tr.addEventListener("click", () => fillScheduleForm(s));
      return tr;
    });
  }

  function fillScheduleForm(s) {
    boss.scheduleId = s ? s.schedule_id : null;
    const d = boss.data.defaults.schedule;
    const v = s || d;
    $("wbsch-form-title").textContent = s ? `修改排程 #${s.schedule_id}「${s.name}」` : "新增排程";
    $("wsc-name").value = v.name;
    $("wsc-group").value = v.group_id ? String(v.group_id) : "";
    $("wsc-interval").value = v.interval_days;
    $("wsc-time").value = `${String(v.spawn_hour).padStart(2, "0")}:${String(v.spawn_minute).padStart(2, "0")}`;
    $("wsc-anchor").value = v.anchor_date;
    $("wsc-duration").value = v.duration_minutes;
    $("wsc-hp").value = v.max_hp;
    $("wsc-enabled").value = !s || s.enabled ? "1" : "0";
    for (const code of BOSS_SUPPLIES) $(`wsc-t-${code}`).value = v.settings.supply_targets[code];
    fillBossRewards("wsr", v.rewards);
    if (s) $("wbsch-form-box").open = true;
    clearDirty("wbsch-form-box");
    if (boss.data) replaceRows($("wbsch-rows"), scheduleRows(boss.data.schedules), "目前沒有排程", 9);
  }

  async function toggleSchedule(s) {
    const label = s.enabled ? "停用" : "啟用";
    const answer = await confirmDialog({ title: `${label}排程「${s.name}」`, confirmText: label,
      message: s.enabled ? "停用後不再產生新的一場；已建立的下一場保留，可在活動列表結束。" : "啟用後會立即建立下一場。" });
    if (!answer.ok) return;
    try {
      await adminRequest("PUT", `/api/admin/world-boss-schedules/${s.schedule_id}/enabled`, { enabled: !s.enabled });
      toast(`已${label}排程「${s.name}」。`, "good");
      await loadWorldBoss();
    } catch (err) {
      toast(`${label}失敗：${err.message}`, "bad");
    }
  }

  async function deleteSchedule(s) {
    const answer = await confirmDialog({ title: `刪除排程「${s.name}」`, confirmText: "刪除", danger: true,
      message: "刪除後不再出現；尚未結束的那一場會一起結束，已產生的活動、捐獻與領獎紀錄都會保留。" });
    if (!answer.ok) return;
    try {
      await adminRequest("DELETE", `/api/admin/world-boss-schedules/${s.schedule_id}`);
      if (boss.scheduleId === s.schedule_id) boss.scheduleId = null;
      toast(`已刪除排程「${s.name}」。`, "good");
      await loadWorldBoss();
    } catch (err) {
      toast(`刪除失敗：${err.message}`, "bad");
    }
  }

  function scheduleBody() {
    const [hour, minute] = $("wsc-time").value.split(":").map(Number);
    const base = boss.scheduleId ? boss.data.schedules.find((x) => x.schedule_id === boss.scheduleId) : null;
    const settings = JSON.parse(JSON.stringify((base || boss.data.defaults.schedule).settings));
    for (const code of BOSS_SUPPLIES) settings.supply_targets[code] = Number($(`wsc-t-${code}`).value);
    return {
      name: $("wsc-name").value.trim(), group_id: $("wsc-group").value ? Number($("wsc-group").value) : null,
      interval_days: Number($("wsc-interval").value), spawn_hour: hour, spawn_minute: minute,
      anchor_date: $("wsc-anchor").value, duration_minutes: Number($("wsc-duration").value),
      max_hp: Number($("wsc-hp").value), enabled: $("wsc-enabled").value === "1",
      settings, rewards: bossRewardsBody("wsr"),
    };
  }

  function initWorldBoss() {
    $("wbf-submit").addEventListener("click", async () => {
      if (!validateForm($("wb-form-box"))) return;
      const body = {
        group_id: $("wbf-group").value ? Number($("wbf-group").value) : null, name: $("wbf-name").value.trim(),
        max_hp: Number($("wbf-hp").value), starts_at: isoFromLocal($("wbf-start").value),
        ends_at: isoFromLocal($("wbf-end").value),
      };
      if (body.ends_at <= body.starts_at) { toast("結束時間必須晚於開始時間。", "bad"); $("wbf-end").focus(); return; }
      try {
        const v = await adminRequest("POST", "/api/admin/world-boss", body);
        boss.selected = v.event_id;
        boss.formsFor = null;
        clearDirty("wb-form-box");
        toast(`已建立世界 Boss #${v.event_id}「${v.name}」。`, "good");
        await loadWorldBoss();
      } catch (err) {
        toast(`建立世界 Boss 失敗：${err.message}`, "bad");
      }
    });
    $("wbb-submit").addEventListener("click", async () => {
      const v = boss.detail;
      if (!v || !validateForm($("wb-basic-box"))) return;
      const body = {
        name: $("wbb-name").value.trim(), max_hp: Number($("wbb-hp").value),
        starts_at: isoFromLocal($("wbb-start").value), ends_at: isoFromLocal($("wbb-end").value),
      };
      const answer = await confirmDialog({
        title: `修改「${v.name}」`, confirmText: "儲存",
        diff: [["名稱", v.name, body.name], ["HP 上限", fmtNum(v.max_hp), fmtNum(body.max_hp)],
          ["開始", fmtTime(v.starts_at), fmtTime(body.starts_at)], ["結束", fmtTime(v.ends_at), fmtTime(body.ends_at)]],
      });
      if (!answer.ok) return;
      try {
        await adminRequest("PUT", `/api/admin/world-boss/${v.event_id}`, body);
        boss.formsFor = null;
        toast("已更新世界 Boss。", "good");
        await loadWorldBoss();
      } catch (err) {
        toast(`更新失敗：${err.message}`, "bad");
      }
    });
    $("wbs-item-add").addEventListener("click", () => {
      const box = $("wbs-items");
      if (box.children.length >= 60) { toast("指定物品最多 60 項。", "bad"); return; }
      const row = bossItemRow("", "food", 1);
      box.appendChild(row);
      $("wb-settings-box").classList.add("dirty");
      row.querySelector("select").focus();
    });
    $("wbs-submit").addEventListener("click", async () => {
      const v = boss.detail;
      if (!v || !validateForm($("wb-settings-box"))) return;
      let body;
      try { body = bossSettingsBody(); } catch (err) { toast(err.message, "bad"); return; }
      const answer = await confirmDialog({
        title: `更新「${v.name}」的補給設定`, confirmText: "儲存",
        message: "會先以目前設定結算到現在的傷害，之後的戰鬥與捐獻改用新設定。",
      });
      if (!answer.ok) return;
      try {
        await adminRequest("PUT", `/api/admin/world-boss/${v.event_id}/settings`, body);
        boss.formsFor = null;
        toast("已更新補給設定。", "good");
        await loadWorldBoss();
      } catch (err) {
        toast(`更新補給設定失敗：${err.message}`, "bad");
      }
    });
    $("wsc-new").addEventListener("click", () => fillScheduleForm(null));
    $("wsc-submit").addEventListener("click", async () => {
      if (!boss.data || !validateForm($("wbsch-form-box"))) return;
      let body;
      try { body = scheduleBody(); } catch (err) { toast(err.message, "bad"); return; }
      const editing = boss.scheduleId;
      const answer = await confirmDialog({
        title: editing ? `修改排程「${body.name}」` : `新增排程「${body.name}」`, confirmText: "儲存",
        message: "儲存後套用到之後新建立的場次；已建立的下一場請在活動列表個別修改。",
      });
      if (!answer.ok) return;
      try {
        const s = editing
          ? await adminRequest("PUT", `/api/admin/world-boss-schedules/${editing}`, body)
          : await adminRequest("POST", "/api/admin/world-boss-schedules", body);
        boss.scheduleId = s.schedule_id;
        clearDirty("wbsch-form-box");
        toast(`已儲存排程「${s.name}」。`, "good");
        await loadWorldBoss();
      } catch (err) {
        toast(`儲存排程失敗：${err.message}`, "bad");
      }
    });
    $("wbr-submit").addEventListener("click", async () => {
      const v = boss.detail;
      if (!v || !validateForm($("wb-rewards-box"))) return;
      let body;
      try { body = bossRewardsBody(); } catch (err) { toast(err.message, "bad"); return; }
      const answer = await confirmDialog({ title: `更新「${v.name}」的獎勵設定`, confirmText: "儲存",
        message: "已有玩家領獎後不能再修改。" });
      if (!answer.ok) return;
      try {
        await adminRequest("PUT", `/api/admin/world-boss/${v.event_id}/rewards`, body);
        boss.formsFor = null;
        toast("已更新獎勵設定。", "good");
        await loadWorldBoss();
      } catch (err) {
        toast(`更新獎勵設定失敗：${err.message}`, "bad");
      }
    });
  }

  // ---------- 新功能設定（每日簽到、寵物、特賣與升級、成就）：存在資料庫，儲存後網站立即生效、Bot 最晚 10 秒內套用 ----------
  const features = { data: null };

  const itemName = (code) => {
    const found = features.data && features.data.items.find((i) => i.code === code);
    return found ? found.name : code;
  };
  const itemsText = (items) => Object.entries(items || {}).map(([c, q]) => `${itemName(c)} ×${q}`).join("、") || "—";
  const listText = (list) => (list || []).map((n) => fmtNum(n)).join(" → ");

  // 「10000, 20000」→ [10000, 20000]；格式不對回傳 null
  function parseIntList(text) {
    const parts = String(text).split(/[,，、\s]+/).filter(Boolean);
    if (!parts.length || parts.some((p) => !/^\d+$/.test(p))) return null;
    return parts.map(Number);
  }

  function textInput(value, maxLength, placeholder) {
    const input = el("input");
    input.type = "text";
    input.value = value || "";
    if (maxLength) input.maxLength = maxLength;
    if (placeholder) input.placeholder = placeholder;
    return input;
  }

  // 道具獎勵編輯：最多 maxKinds 組「道具＋數量」，read() 回傳 {代碼: 數量}
  function itemsEditor(items, maxKinds = 3) {
    const entries = Object.entries(items || {});
    const options = [["", "（無道具）"], ...features.data.items.map((i) => [i.code, i.name])];
    const pairs = [];
    for (let i = 0; i < maxKinds; i += 1) {
      const [code, qty] = entries[i] || ["", 1];
      const sel = selectEl(null, options, code);
      const num = numInput(null, qty, 1, 999);
      pairs.push([sel, num]);
    }
    const node = el("div", { className: "controls" }, pairs.flatMap(([s, n]) => [s, n]));
    const read = () => {
      const out = {};
      for (const [s, n] of pairs) {
        if (!s.value) continue;
        const q = Number(n.value);
        if (!Number.isInteger(q) || q < 1) throw fieldError(`${itemName(s.value)}的數量必須是 1 以上的整數。`, n);
        out[s.value] = (out[s.value] || 0) + q;
      }
      return out;
    };
    return { node, read };
  }

  const featureKey = (key) => features.data.keys.find((k) => k.key === key);

  // 設定區塊的結果訊息：顯示在該區塊內（長區塊捲到底也看得到），錯誤同時跳出提示；有指定欄位時捲動並聚焦
  function featureNote(card, text, kind, field) {
    const note = card && card.querySelector(".fs-card-note");
    if (note) {
      note.textContent = text;
      note.classList.toggle("ok", kind === "good");
      note.classList.toggle("bad", kind === "bad");
    } else {
      setNote("fs-note", text, kind);
    }
    if (kind !== "bad") return;
    toast(text, "bad");
    const target = field && field.isConnected ? field : note;
    if (!target) return;
    if (field && field.isConnected) {
      field.classList.add("invalid");
      field.setAttribute("aria-invalid", "true");
    }
    target.scrollIntoView({ block: "center", behavior: "smooth" });
    if (field && field.isConnected) field.focus({ preventScroll: true });
  }
  // 區塊內新增／移除列等按鈕的錯誤：顯示在最近點擊的設定區塊
  const featureError = (text, field) => featureNote(features.activeCard, text, "bad", field);
  // 錯誤訊息附上對應的輸入欄位，方便捲動並聚焦
  const fieldError = (message, field) => Object.assign(new Error(message), { field });
  const featureCardEl = (key) => document.querySelector(`[data-feature-key="${key}"]`);
  const FEATURE_ELSEWHERE = new Set(["race"]); // 放在專屬分頁的設定（2026-12-10）

  async function saveFeature(key, value, diff) {
    const k = featureKey(key);
    if (!diff.length) { featureNote(featureCardEl(key), `「${k.label}」沒有變更。`, "bad"); return; }
    const answer = await confirmDialog({
      title: `儲存「${k.label}」設定`, diff,
      message: "儲存後網站立即生效，Discord Bot 最晚 10 秒內套用；只影響之後的操作，已發出的獎勵不變。",
      confirmText: "確認儲存",
    });
    if (!answer.ok) return;
    try {
      await adminRequest("PUT", `/api/admin/feature-settings/${key}`, value);
    } catch (err) {
      featureNote(featureCardEl(key), `失敗：${err.message}`, "bad");
      return;
    }
    setNote("fs-note", `「${k.label}」設定已儲存。`, "good");
    toast(`「${k.label}」設定已儲存。`, "good");
    await refreshFeatureCard(key, `「${k.label}」設定已儲存。`);
  }

  async function resetFeature(key) {
    const k = featureKey(key);
    const answer = await confirmDialog({
      title: `「${k.label}」還原成預設值`, danger: true, confirmText: "確認還原",
      message: "會刪除目前的自訂設定，改回程式內的預設值（已發出的獎勵不變）。",
    });
    if (!answer.ok) return;
    try {
      await adminRequest("DELETE", `/api/admin/feature-settings/${key}`);
    } catch (err) {
      featureNote(featureCardEl(key), `失敗：${err.message}`, "bad");
      return;
    }
    setNote("fs-note", `「${k.label}」已還原成預設值。`, "good");
    toast(`「${k.label}」已還原成預設值。`, "good");
    await refreshFeatureCard(key, `「${k.label}」已還原成預設值。`);
  }

  // 每個設定區塊：標題、狀態、內容與「儲存／還原預設」；collect() 回傳 [送出的值, 調整前後]，格式錯誤時丟出 Error
  function featureCard(key, description, body, collect) {
    const k = featureKey(key);
    const meta = k.is_default ? "目前使用預設值" : `已自訂・上次修改 ${fmtTime(k.updated_at)}（${k.updated_by}）`;
    const save = smallButton("儲存", () => {
      if (!validateForm(card)) return;
      let result;
      try { result = collect(); } catch (err) { featureNote(card, err.message, "bad", err.field); return; }
      saveFeature(key, result[0], result[1]);
    }, "primary");
    const reset = smallButton("還原預設值", () => resetFeature(key), "danger");
    reset.disabled = k.is_default;
    const note = el("p", { className: "form-note fs-card-note" });
    note.setAttribute("role", "status");
    note.setAttribute("aria-live", "polite");
    const card = el("details", { className: "subpanel feature-card" }, [
      el("summary", {}, [el("strong", { text: k.label }), document.createTextNode(" "), badge(k.is_default ? "預設" : "已自訂", k.is_default ? "muted" : "info")]),
      el("p", { className: "muted small", text: `${description}（${meta}）` }),
      body,
      note,
      el("div", { className: "controls" }, [save, reset]),
    ]);
    card.dataset.featureKey = key;
    // 記住最近操作的區塊（錯誤訊息顯示位置）；區塊內新增／移除列也算未儲存的變更
    card.addEventListener("click", (e) => {
      features.activeCard = card;
      if (body.contains(e.target) && e.target.closest("button")) card.classList.add("dirty");
    }, true);
    return card;
  }

  const diffRow = (label, before, after) => (before === after ? null : [label, before, after]);

  function checkinCard() {
    const k = featureKey("checkin");
    let days = k.current.rewards.map((r) => ({ ...r }));
    const rowsBox = el("div");
    let editors = [];
    const readDays = () => editors.map(({ gold, items }, i) => {
      const g = Number(gold.value);
      if (!Number.isInteger(g) || g < 0) throw fieldError(`第 ${i + 1} 天的金幣必須是 0 以上的整數。`, gold);
      return { gold: g, items: items.read() };
    });
    const render = () => {
      editors = days.map((d) => ({ gold: numInput(null, d.gold, 0, 1000000), items: itemsEditor(d.items) }));
      rowsBox.replaceChildren(el("div", { className: "table-wrap" }, [el("table", {}, [
        el("thead", {}, [el("tr", {}, ["天數", "金幣", "道具（最多 3 種）"].map((t) => el("th", { text: t })))]),
        el("tbody", {}, editors.map((e, i) => el("tr", {}, [td(`第 ${i + 1} 天`), el("td", {}, [e.gold]), el("td", {}, [e.items.node])]))),
      ])]));
    };
    render();
    const limit = features.data.limits.checkin_days;
    const add = smallButton("新增一天", () => {
      try { days = readDays(); } catch (err) { featureError(err.message, err.field); return; }
      if (days.length >= limit) { featureError(`最多 ${limit} 天一輪。`); return; }
      days.push({ gold: 0, items: {} });
      render();
    });
    const remove = smallButton("移除最後一天", () => {
      try { days = readDays(); } catch (err) { featureError(err.message, err.field); return; }
      if (days.length <= 1) { featureError("至少要有 1 天。"); return; }
      days.pop();
      render();
    });
    const body = el("div", {}, [rowsBox, el("div", { className: "controls" }, [add, remove])]);
    return featureCard("checkin", "每天第一次開面板自動簽到；連續簽到依這張表循環發獎，中斷一天從第 1 天重新算。道具放不進倉庫時改發等值金幣", body, () => {
      const value = { rewards: readDays() };
      const fmt = (r) => [r.gold ? `${fmtNum(r.gold)} 金幣` : "", itemsText(r.items) !== "—" ? itemsText(r.items) : ""].filter(Boolean).join("、") || "無";
      const before = k.current.rewards;
      const diff = [diffRow("循環天數", String(before.length), String(value.rewards.length))];
      value.rewards.forEach((r, i) => diff.push(diffRow(`第 ${i + 1} 天`, before[i] ? fmt(before[i]) : "—", fmt(r))));
      before.slice(value.rewards.length).forEach((r, i) => diff.push([`第 ${value.rewards.length + i + 1} 天`, fmt(r), "（移除）"]));
      return [value, diff.filter(Boolean)];
    });
  }

  // 寵物：每種寵物分開設定領養價格、升級價格、Lv0 加成與每級加成（2026-11-22；之前是所有寵物共用一組）
  function petsCard() {
    const c = featureKey("pets").current;
    const lim = features.data.limits.pet_levels;
    const per = c.per_pet || {};
    const rows = (features.data.pets || []).map((pet) => {
      const cur = Object.assign({ buy_price: c.buy_price, upgrade_prices: c.upgrade_prices, base_pct: c.base_pct, pct_per_level: c.pct_per_level }, per[pet.code] || {});
      const buy = numInput(null, cur.buy_price, 1, 100000000);
      buy.classList.add("wide-num");
      const prices = listBox(cur.upgrade_prices, "例如 10000, 20000, 30000, 40000");
      const base = numInput(null, cur.base_pct, 0, 100);
      const step = numInput(null, cur.pct_per_level, 0, 100);
      const preview = el("span", { className: "muted small" });
      const update = () => {
        const list = parseIntList(prices.value);
        const top = list ? Number(base.value) + list.length * Number(step.value) : NaN;
        preview.textContent = list ? `Lv0 ${base.value}% → Lv${list.length} ${top}%${top > 100 ? "（不可超過 100%）" : ""}` : "升級價格格式不正確";
      };
      for (const n of [prices, base, step]) n.addEventListener("input", update);
      update();
      return { pet, cur, buy, prices, base, step, preview };
    });
    const body = el("div", {}, [
      miniTable(["寵物", "領養價格", `升級價格（Lv0→1、1→2…，最多 ${lim} 級）`, "Lv0 加成 %", "每級再加 %", "加成範圍"],
        rows.map((r) => el("tr", {}, [
          td(`${r.pet.emoji} ${r.pet.name}：${r.pet.effect}`), el("td", {}, [r.buy]), el("td", {}, [r.prices]),
          el("td", {}, [r.base]), el("td", {}, [r.step]), el("td", {}, [r.preview]),
        ])), "沒有寵物"),
      el("p", { className: "muted small", text: "X 是寵物的加成 %：Lv0 加成 + 等級 × 每級再加，最高等級不可超過 100%。寵物零食生效時加成 ×1.5。降低最高等級時，已超過的寵物以新的最高等級計算，等級不會被收回。" }),
    ]);
    return featureCard("pets", "🐾 寵物：每種寵物的領養價格、升級價格與加成", body, () => {
      const value = { buy_price: c.buy_price, upgrade_prices: c.upgrade_prices, base_pct: c.base_pct, pct_per_level: c.pct_per_level, per_pet: {} };
      const diff = [];
      for (const r of rows) {
        const name = r.pet.name;
        const v = {
          buy_price: intIn(r.buy, `${name}的領養價格`, 1, 100000000),
          upgrade_prices: listIn(r.prices, `${name}的升級價格`, 1, 100000000, 1, lim),
          base_pct: intIn(r.base, `${name}的 Lv0 加成`, 0, 100),
          pct_per_level: intIn(r.step, `${name}的每級加成`, 0, 100),
        };
        if (v.base_pct + v.upgrade_prices.length * v.pct_per_level > 100) throw fieldError(`${name}最高等級的加成超過 100%。`, r.step);
        value.per_pet[r.pet.code] = v;
        diff.push(
          diffRow(`${name}領養價格`, fmtNum(r.cur.buy_price), fmtNum(v.buy_price)),
          diffRow(`${name}升級價格`, listText(r.cur.upgrade_prices), listText(v.upgrade_prices)),
          diffRow(`${name} Lv0 加成`, `${r.cur.base_pct}%`, `${v.base_pct}%`),
          diffRow(`${name}每級再加`, `${r.cur.pct_per_level}%`, `${v.pct_per_level}%`),
        );
      }
      return [value, diff.filter(Boolean)];
    });
  }


  function specialShopCard() {
    const c = featureKey("special_shop").current;
    const lim = features.data.limits;
    const ghPrices = textInput(c.greenhouse_prices.join(", "), 200, "例如 5000, 15000, 40000");
    ghPrices.classList.add("reason-input");
    const ghPct = numInput(null, c.greenhouse_pct_per_level, 0, 50);
    const deals = numInput(null, c.normal_deals, 0, 10);
    const discount = numInput(null, c.normal_discount_pct, 0, 90);
    const normalLimit = numInput(null, c.normal_limit, 1, 9999);
    const rarePct = numInput(null, c.rare_price_pct, 1, 10000);
    const rareLimit = numInput(null, c.rare_limit, 1, 9999);
    let titles = c.titles.map((t) => ({ ...t }));
    let titleEditors = [];
    const titleBox = el("div");
    // 2026-11-19：每個稱號可以設定販售期間（開始／結束日期，含當天；留空 = 一般稱號）
    const dateInput = (v) => { const x = el("input"); x.type = "date"; x.value = v || ""; return x; };
    const rawTitles = () => titleEditors.map((x) => ({ title: x.name.value, price: Number(x.price.value) || 1, start: x.start.value, end: x.end.value }));
    const readTitles = () => titleEditors.map(({ name, price, start, end }, i) => {
      const p = Number(price.value);
      if (!name.value.trim()) throw new Error(`第 ${i + 1} 個商店稱號不可空白。`);
      if (!Number.isInteger(p) || p < 1) throw new Error(`稱號「${name.value.trim()}」的價格必須是 1 以上的整數。`);
      if (start.value && end.value && end.value < start.value) throw new Error(`稱號「${name.value.trim()}」的結束日期不能早於開始日期。`);
      const out = { title: name.value.trim(), price: p };
      if (start.value) out.start = start.value;
      if (end.value) out.end = end.value;
      return out;
    });
    const renderTitles = () => {
      titleEditors = titles.map((t) => ({ name: textInput(t.title, lim.title_max_len), price: numInput(null, t.price, 1, 1000000000),
        start: dateInput(t.start), end: dateInput(t.end) }));
      titleEditors.forEach((t) => t.price.classList.add("wide-num"));
      titleBox.replaceChildren(el("div", { className: "table-wrap" }, [el("table", {}, [
        el("thead", {}, [el("tr", {}, ["稱號", "價格（金幣）", "開始販售", "結束販售（含當天）", ""].map((t) => el("th", { text: t })))]),
        el("tbody", {}, titleEditors.length ? titleEditors.map((t, i) => el("tr", {}, [
          el("td", {}, [t.name]), el("td", {}, [t.price]), el("td", {}, [t.start]), el("td", {}, [t.end]),
          actionsTd([smallButton("移除", () => {
            try { titles = readTitles(); } catch (err) { /* 未填完的列直接移除 */ titles = rawTitles(); }
            titles.splice(i, 1);
            renderTitles();
          }, "danger")]),
        ])) : [emptyRow("稱號商店沒有商品", 5)]),
      ])]));
    };
    renderTitles();
    const addTitle = smallButton("新增稱號", () => {
      titles = rawTitles();
      titles.push({ title: "", price: 100000 });
      renderTitles();
    });
    const body = el("div", {}, [
      el("h4", { text: "🏡 溫室" }),
      el("label", { className: "inline", text: `升級價格（第 1、2…級，最多 ${lim.greenhouse_levels} 級） ` }, [ghPrices]),
      el("div", { className: "controls" }, [el("label", { className: "inline", text: "每級減少生長時間 % " }, [ghPct])]),
      el("h4", { text: "🌰 每週特賣（每週一 00:00 換一批）" }),
      el("div", { className: "controls" }, [
        el("label", { className: "inline", text: "打折種子數 " }, [deals]),
        el("label", { className: "inline", text: "折扣 % " }, [discount]),
        el("label", { className: "inline", text: "每人每週限購 " }, [normalLimit]),
      ]),
      el("div", { className: "controls" }, [
        el("label", { className: "inline", text: "稀有種子價格（種子價 %） " }, [rarePct]),
        el("label", { className: "inline", text: "稀有種子限購 " }, [rareLimit]),
      ]),
      el("h4", { text: "🎖️ 稱號商店" }),
      titleBox,
      el("div", { className: "controls" }, [addTitle]),
      el("p", { className: "muted small", text: "商店稱號不可和成就稱號重複。改名或移除只影響之後的購買，已買到的稱號會保留在玩家的稱號清單。有填開始或結束日期的是限定稱號（台灣日期），只在期間內出現在商店，例如每月限定「2026 冬至農夫」。" }),
    ]);
    return featureCard("special_shop", "商店第三個分頁「特賣與升級」。降低溫室最高等級時，已超過的玩家以新的最高等級計算", body, () => {
      const gh = parseIntList(ghPrices.value);
      if (!gh) throw new Error("溫室升級價格請用逗號分隔的整數，例如 5000, 15000。");
      const value = {
        greenhouse_prices: gh, greenhouse_pct_per_level: Number(ghPct.value), normal_deals: Number(deals.value),
        normal_discount_pct: Number(discount.value), normal_limit: Number(normalLimit.value),
        rare_price_pct: Number(rarePct.value), rare_limit: Number(rareLimit.value), titles: readTitles(),
      };
      const period = (t) => (t.start || t.end ? `（${t.start || "…"}～${t.end || "…"}）` : "");
      const titleList = (ts) => ts.map((t) => `${t.title} ${fmtNum(t.price)}${period(t)}`).join("、") || "（無）";
      return [value, [
        diffRow("溫室升級價格", listText(c.greenhouse_prices), listText(value.greenhouse_prices)),
        diffRow("溫室每級加速", `${c.greenhouse_pct_per_level}%`, `${value.greenhouse_pct_per_level}%`),
        diffRow("打折種子數", String(c.normal_deals), String(value.normal_deals)),
        diffRow("一般種子折扣", `${c.normal_discount_pct}%`, `${value.normal_discount_pct}%`),
        diffRow("一般種子限購", String(c.normal_limit), String(value.normal_limit)),
        diffRow("稀有種子價格", `${c.rare_price_pct}%`, `${value.rare_price_pct}%`),
        diffRow("稀有種子限購", String(c.rare_limit), String(value.rare_limit)),
        diffRow("稱號商店", titleList(c.titles), titleList(value.titles)),
      ].filter(Boolean)];
    });
  }

  function achievementsCard() {
    const list = features.data.achievements;
    const maxLen = features.data.limits.title_max_len;
    const editors = list.map((a) => {
      const target = numInput(null, a.current.target, 1, a.max_target);
      target.classList.add("wide-num");
      const gold = numInput(null, a.current.gold, 0, 10000000);
      gold.classList.add("wide-num");
      return { a, target, gold, items: itemsEditor(a.current.items), title: textInput(a.current.title, maxLen, "（無稱號）") };
    });
    const same = (x, y) => JSON.stringify(x) === JSON.stringify(y);
    const rows = editors.map(({ a, target, gold, items, title }) => el("tr", {}, [
      td(a.category_name), td(`${a.emoji} ${a.name}`),
      el("td", {}, [document.createTextNode(`${a.metric}（${a.unit}） `), target]),
      el("td", {}, [gold]), el("td", {}, [items.node]), el("td", {}, [title]),
      el("td", {}, [badge(same(a.current, a.default) ? "預設" : "已修改", same(a.current, a.default) ? "muted" : "info")]),
    ]));
    const body = el("div", { className: "table-wrap" }, [el("table", {}, [
      el("thead", {}, [el("tr", {}, ["分類", "成就", "門檻", "金幣", "道具（最多 3 種）", "稱號", ""].map((t) => el("th", { text: t })))]),
      el("tbody", {}, rows),
    ])]);
    return featureCard("achievements", "成就代碼與指標固定，可調整門檻與獎勵。改稱號名稱只影響之後領取的人；調低門檻後，已達成的玩家可以直接領取", body, () => {
      const items = {};
      const diff = [];
      const fmt = (v) => [`門檻 ${fmtNum(v.target)}`, v.gold ? `${fmtNum(v.gold)} 金幣` : "", itemsText(v.items) !== "—" ? itemsText(v.items) : "", v.title ? `稱號「${v.title}」` : ""].filter(Boolean).join("、");
      for (const { a, target, gold, items: it, title } of editors) {
        const v = { target: Number(target.value), gold: Number(gold.value), items: it.read(), title: title.value.trim() || null };
        if (!Number.isInteger(v.target) || v.target < 1) throw new Error(`「${a.name}」的門檻必須是 1 以上的整數。`);
        if (!Number.isInteger(v.gold) || v.gold < 0) throw new Error(`「${a.name}」的金幣必須是 0 以上的整數。`);
        items[a.code] = v;
        if (!same(v, a.current)) diff.push([`${a.emoji} ${a.name}`, fmt(a.current), fmt(v)]);
      }
      return [{ items }, diff];
    });
  }

  // ----- 探險（Go 版新增）：區域、掉落池、特殊事件、獎勵類型機率、木屑與其他數值 -----
  const clone = (v) => JSON.parse(JSON.stringify(v));
  // 比較時忽略物件鍵的順序（伺服器回傳的 JSON 依字母排序）
  const canon = (v) => (Array.isArray(v) ? v.map(canon) : v && typeof v === "object"
    ? Object.fromEntries(Object.keys(v).sort().map((k) => [k, canon(v[k])])) : v);
  const sameJSON = (a, b) => JSON.stringify(canon(a)) === JSON.stringify(canon(b));
  const intIn = (input, label, min, max) => {
    const n = Number(input.value);
    if (!Number.isInteger(n) || n < min || (max !== undefined && n > max)) {
      throw fieldError(`${label}必須是 ${fmtNum(min)}${max !== undefined ? `–${fmtNum(max)}` : " 以上"} 的整數。`, input);
    }
    return n;
  };
  const labeled = (text, input) => el("label", { className: "inline", text: `${text} ` }, [input]);
  const miniTable = (heads, rows, emptyText) => el("div", { className: "table-wrap" }, [el("table", {}, [
    el("thead", {}, [el("tr", {}, heads.map((t) => el("th", { text: t })))]),
    el("tbody", {}, rows.length ? rows : [emptyRow(emptyText, heads.length)]),
  ])]);

  // 掉落池：物品、需要等級、權重、數量範圍；read() 回傳 [{item, min_level, weight, qty: [lo, hi]}]
  function dropEditor(list, label) {
    const meta = features.data.exploration;
    const options = meta.drop_items.map((i) => [i.code, `${i.name}（${i.code}）`]);
    let rows = clone(list || []);
    let eds = [];
    const box = el("div");
    const snapshot = () => eds.map((e) => ({ item: e.item.value, min_level: Number(e.lv.value) || 1,
      weight: Number(e.w.value) || 0, qty: [Number(e.q0.value) || 1, Number(e.q1.value) || 1] }));
    const render = () => {
      eds = rows.map((d) => ({ item: selectEl(null, options, d.item), lv: numInput(null, d.min_level, 1, 100),
        w: numInput(null, d.weight, 0, 10000), q0: numInput(null, d.qty[0], 1, 999), q1: numInput(null, d.qty[1], 1, 999) }));
      const totalW = rows.reduce((s, d) => s + (Number(d.weight) || 0), 0);
      box.replaceChildren(miniTable(["物品", "需要等級", "權重", "數量（最少–最多）", "約佔（全部解鎖時）", ""], eds.map((e, i) => el("tr", {}, [
        el("td", {}, [e.item]), el("td", {}, [e.lv]), el("td", {}, [e.w]),
        el("td", {}, [el("div", { className: "controls" }, [e.q0, document.createTextNode("–"), e.q1])]),
        td(totalW ? `${Math.round((rows[i].weight / totalW) * 1000) / 10}%` : "—"),
        actionsTd([smallButton("移除", () => { rows = snapshot(); rows.splice(i, 1); render(); }, "danger")]),
      ])), `${label}沒有物品（抽到時改給其他類型）`));
      for (const e of eds) e.w.addEventListener("change", () => { rows = snapshot(); render(); });
    };
    render();
    const add = smallButton(`新增${label}`, () => {
      rows = snapshot();
      if (rows.length >= 30) { featureError(`${label}最多 30 項。`); return; }
      rows.push({ item: options[0][0], min_level: 1, weight: 1, qty: [1, 1] });
      render();
    });
    const read = (areaName) => eds.map((e, i) => {
      const where = `${areaName}「${label}」第 ${i + 1} 項`;
      const qty = [intIn(e.q0, `${where}的最少數量`, 1, 999), intIn(e.q1, `${where}的最多數量`, 1, 999)];
      if (qty[0] > qty[1]) throw new Error(`${where}的最少數量不可大於最多數量。`);
      return { item: e.item.value, min_level: intIn(e.lv, `${where}的需要等級`, 1, 100),
        weight: intIn(e.w, `${where}的權重`, 0, 10000), qty };
    });
    return { node: el("div", {}, [box, el("div", { className: "controls" }, [add])]), read };
  }

  // 特殊事件：名稱、說明、需要等級、權重、假幣範圍、額外抽獎（最多 5 次）
  function eventEditor(list) {
    const kinds = [["", "—"], ...features.data.exploration.bonus_kinds.map((k) => [k.code, k.name])];
    let rows = clone(list || []);
    let eds = [];
    const box = el("div");
    const snapshot = () => eds.map((e) => ({ code: e.code, name: e.name.value, description: e.desc.value,
      min_level: Number(e.lv.value) || 1, weight: Number(e.w.value) || 0,
      fake_coins: [Number(e.f0.value) || 0, Number(e.f1.value) || 0], bonus: e.bonus.map((s) => s.value).filter(Boolean) }));
    const render = () => {
      eds = rows.map((ev) => {
        const desc = textInput(ev.description, 200);
        desc.classList.add("reason-input");
        return { code: ev.code, name: textInput(ev.name, 20), desc, lv: numInput(null, ev.min_level, 1, 100),
          w: numInput(null, ev.weight, 0, 10000), f0: numInput(null, ev.fake_coins[0], 0, 999), f1: numInput(null, ev.fake_coins[1], 0, 999),
          bonus: [0, 1, 2, 3, 4].map((i) => selectEl(null, kinds, ev.bonus[i] || "")) };
      });
      box.replaceChildren(miniTable(["名稱／說明", "需要等級", "權重", "假幣", "額外抽獎", ""], eds.map((e, i) => el("tr", {}, [
        el("td", {}, [e.name, e.desc]), el("td", {}, [e.lv]), el("td", {}, [e.w]),
        el("td", {}, [el("div", { className: "controls" }, [e.f0, document.createTextNode("–"), e.f1])]),
        el("td", {}, [el("div", { className: "controls" }, e.bonus)]),
        actionsTd([smallButton("移除", () => { rows = snapshot(); rows.splice(i, 1); render(); }, "danger")]),
      ])), "沒有特殊事件（抽到「特殊事件」時改給普通素材）"));
    };
    render();
    const add = smallButton("新增特殊事件", () => {
      rows = snapshot();
      if (rows.length >= 10) { featureError("特殊事件最多 10 個。"); return; }
      let n = rows.length + 1;
      while (rows.some((r) => r.code === `event_${n}`)) n += 1;
      rows.push({ code: `event_${n}`, name: "✨ 新事件", description: "", min_level: 1, weight: 1, fake_coins: [0, 0], bonus: ["rare"] });
      render();
    });
    const read = (areaName) => eds.map((e, i) => {
      const where = `${areaName}第 ${i + 1} 個特殊事件`;
      if (!e.name.value.trim()) throw new Error(`${where}的名稱不可空白。`);
      const fake = [intIn(e.f0, `${where}的最少假幣`, 0, 999), intIn(e.f1, `${where}的最多假幣`, 0, 999)];
      if (fake[0] > fake[1]) throw new Error(`${where}的最少假幣不可大於最多假幣。`);
      return { code: e.code, name: e.name.value.trim(), description: e.desc.value.trim(),
        min_level: intIn(e.lv, `${where}的需要等級`, 1, 100), weight: intIn(e.w, `${where}的權重`, 0, 10000),
        fake_coins: fake, bonus: e.bonus.map((s) => s.value).filter(Boolean) };
    });
    return { node: el("div", {}, [box, el("div", { className: "controls" }, [add])]), read };
  }

  // 等級說明：每行「等級: 說明」
  const notesText = (notes) => (notes || []).map((n) => `${n.level}: ${n.text}`).join("\n");
  function parseNotes(text, areaName) {
    return text.split("\n").map((l) => l.trim()).filter(Boolean).map((line, i) => {
      const m = /^(\d+)\s*[:：]\s*(.+)$/.exec(line);
      if (!m) throw new Error(`${areaName}的等級說明第 ${i + 1} 行格式不正確，請用「等級: 說明」。`);
      return { level: Number(m[1]), text: m[2].trim() };
    });
  }

  function areaEditor(meta, a) {
    const name = textInput(a.name, 20);
    const desc = textInput(a.description, 200);
    desc.classList.add("reason-input");
    const unlock = numInput(null, a.unlock_level, 1, 100);
    const minutes = numInput(null, Math.round(a.duration_seconds / 60), 1, 7 * 24 * 60);
    minutes.classList.add("wide-num");
    const rolls = numInput(null, a.rolls, 1, 20);
    const adv = numInput(null, a.advanced_level, 1, 101);
    const s0 = numInput(null, a.sawdust[0], 0, 50);
    const s1 = numInput(null, a.sawdust[1], 0, 50);
    const notes = el("textarea");
    notes.rows = Math.max(3, (a.level_notes || []).length + 1);
    notes.value = notesText(a.level_notes);
    notes.classList.add("reason-input");
    const pools = {};
    for (const k of features.data.exploration.pool_kinds) pools[k.code] = dropEditor(a.pools[k.code], k.name);
    const events = eventEditor(a.events);
    const node = el("details", { className: "subpanel" }, [
      el("summary", {}, [el("strong", { text: `${meta.emoji} ${a.name}` }), document.createTextNode(meta.needs_ruins ? "（群組修好遺跡後的額外探索）" : "")]),
      el("div", { className: "controls" }, [labeled("名稱", name), labeled("說明", desc)]),
      el("div", { className: "controls" }, [
        labeled("解鎖等級", unlock), labeled(meta.needs_ruins ? "冷卻（分鐘）" : "探險時間（分鐘）", minutes),
        labeled("每次抽獎次數", rolls), labeled("高級探索等級（101 = 永不）", adv),
      ]),
      el("div", { className: "controls" }, [labeled("每次固定帶回木屑", s0), document.createTextNode("–"), s1]),
      el("label", { className: "inline", text: "等級說明（介面顯示用，每行「等級: 說明」） " }, [notes]),
      ...features.data.exploration.pool_kinds.flatMap((k) => [el("h4", { text: `掉落池：${k.name}` }), pools[k.code].node]),
      el("h4", { text: "特殊事件" }),
      events.node,
    ]);
    const read = () => {
      const label = name.value.trim() || a.name;
      if (!name.value.trim()) throw new Error(`${a.name}的名稱不可空白。`);
      const sawdust = [intIn(s0, `${label}的最少木屑`, 0, 50), intIn(s1, `${label}的最多木屑`, 0, 50)];
      if (sawdust[0] > sawdust[1]) throw new Error(`${label}的最少木屑不可大於最多木屑。`);
      const out = { name: name.value.trim(), description: desc.value.trim(), unlock_level: intIn(unlock, `${label}的解鎖等級`, 1, 100),
        duration_seconds: intIn(minutes, `${label}的時間`, 1, 7 * 24 * 60) * 60, rolls: intIn(rolls, `${label}的抽獎次數`, 1, 20),
        advanced_level: intIn(adv, `${label}的高級探索等級`, 1, 101), sawdust, level_notes: parseNotes(notes.value, label),
        pools: {}, events: events.read(label) };
      for (const k of features.data.exploration.pool_kinds) out.pools[k.code] = pools[k.code].read(label);
      return out;
    };
    return { node, read };
  }

  function explorationCard() {
    const k = featureKey("exploration");
    const c = k.current;
    const meta = features.data.exploration;
    const bag = numInput(null, c.material_bag_capacity, 1, 100000);
    const fake = numInput(null, c.fake_coin_value, 1, 100000);
    const r0 = numInput(null, c.ruins_extra_rolls[0], 0, 20);
    const r1 = numInput(null, c.ruins_extra_rolls[1], 0, 20);
    // 獎勵類型機率：以 % 輸入（小數兩位），送出時換成萬分比
    const pctIn = (bp) => { const n = numInput(null, bp / 100, 0, 100); n.step = "0.01"; return n; };
    const bpEd = { normal: {}, advanced: {} };
    const sums = { normal: el("strong"), advanced: el("strong") };
    const updateSums = () => {
      for (const key of ["normal", "advanced"]) {
        const s = Object.values(bpEd[key]).reduce((t, n) => t + Math.round(Number(n.value) * 100), 0);
        sums[key].textContent = `${s / 100}%`;
        sums[key].className = s === 10000 ? "" : "is-error";
      }
    };
    const typeRows = meta.reward_types.map((t) => {
      bpEd.normal[t.code] = pctIn(c.reward_types.normal[t.code]);
      bpEd.advanced[t.code] = pctIn(c.reward_types.advanced[t.code]);
      bpEd.normal[t.code].addEventListener("input", updateSums);
      bpEd.advanced[t.code].addEventListener("input", updateSums);
      return el("tr", {}, [td(t.name), el("td", {}, [bpEd.normal[t.code]]), el("td", {}, [bpEd.advanced[t.code]])]);
    });
    typeRows.push(el("tr", {}, [td("合計（必須 100%）"), el("td", {}, [sums.normal]), el("td", {}, [sums.advanced])]));
    updateSums();
    const areas = meta.areas.map((m) => ({ code: m.code, ed: areaEditor(m, c.areas[m.code]) }));
    const body = el("div", {}, [
      el("div", { className: "controls" }, [labeled("素材背包上限", bag), labeled("1 個假幣 = 金幣", fake),
        labeled("遺跡每次額外多抽", r0), document.createTextNode("–"), r1, document.createTextNode(" 份")]),
      el("h4", { text: "🎲 每次抽獎的類型機率（%）" }),
      miniTable(["類型", "普通探索", "高級探索"], typeRows, ""),
      el("p", { className: "muted small", text: "抽到的類型在該區域、該等級沒有可掉落的物品時，依序改給稀有素材 → 普通素材，不會落空。" }),
      el("h4", { text: "🗺️ 區域" }),
      ...areas.map((a) => a.ed.node),
      el("p", { className: "muted small", text: "權重是同一個掉落池裡的相對機率（只計算玩家等級已達「需要等級」的項目）。區域代碼、emoji、素材種類與機器固定；同一物品可以在不同等級各列一筆來提高機率。改探險時間只影響之後出發的探險。" }),
    ]);
    return featureCard("exploration", "⛰️ 山洞冒險與古代遺跡的所有數值：區域、掉落、特殊事件、機率、木屑、背包上限與假幣匯率", body, () => {
      const reward = { normal: {}, advanced: {} };
      for (const key of ["normal", "advanced"]) {
        let sum = 0;
        for (const t of meta.reward_types) {
          const bp = Math.round(Number(bpEd[key][t.code].value) * 100);
          if (!Number.isFinite(bp) || bp < 0 || bp > 10000) throw new Error(`${t.name}的機率必須是 0–100%。`);
          reward[key][t.code] = bp;
          sum += bp;
        }
        if (sum !== 10000) throw new Error(`${key === "normal" ? "普通" : "高級"}探索的類型機率合計必須是 100%（目前 ${sum / 100}%）。`);
      }
      const extra = [intIn(r0, "遺跡額外抽獎（最少）", 0, 20), intIn(r1, "遺跡額外抽獎（最多）", 0, 20)];
      if (extra[0] > extra[1]) throw new Error("遺跡額外抽獎的最少份數不可大於最多份數。");
      const value = { material_bag_capacity: intIn(bag, "素材背包上限", 1, 100000), fake_coin_value: intIn(fake, "假幣兌換金額", 1, 100000),
        ruins_extra_rolls: extra, reward_types: reward, areas: {} };
      for (const a of areas) value.areas[a.code] = a.ed.read();
      const pctList = (m) => meta.reward_types.map((t) => `${t.name} ${m[t.code] / 100}%`).join("、");
      const diff = [
        diffRow("素材背包上限", fmtNum(c.material_bag_capacity), fmtNum(value.material_bag_capacity)),
        diffRow("假幣匯率", `${fmtNum(c.fake_coin_value)} 金`, `${fmtNum(value.fake_coin_value)} 金`),
        diffRow("遺跡額外抽獎", c.ruins_extra_rolls.join("–"), value.ruins_extra_rolls.join("–")),
        diffRow("普通探索機率", pctList(c.reward_types.normal), pctList(value.reward_types.normal)),
        diffRow("高級探索機率", pctList(c.reward_types.advanced), pctList(value.reward_types.advanced)),
      ];
      const fields = [["name", "名稱", (v) => v], ["description", "說明", (v) => v || "（空白）"],
        ["unlock_level", "解鎖等級", (v) => `Lv.${v}`], ["duration_seconds", "時間", (v) => fmtDuration(v)],
        ["rolls", "抽獎次數", String], ["advanced_level", "高級探索", (v) => `Lv.${v}`], ["sawdust", "木屑", (v) => `${v[0]}–${v[1]} 個`]];
      for (const m of meta.areas) {
        const before = c.areas[m.code];
        const after = value.areas[m.code];
        for (const [f, label, show] of fields) {
          if (!sameJSON(before[f], after[f])) diff.push([`${m.emoji} ${before.name} ${label}`, show(before[f]), show(after[f])]);
        }
        if (!sameJSON(before.level_notes, after.level_notes)) diff.push([`${m.emoji} ${before.name} 等級說明`, `${before.level_notes.length} 條`, `${after.level_notes.length} 條（已修改）`]);
        for (const kd of meta.pool_kinds) {
          if (!sameJSON(before.pools[kd.code], after.pools[kd.code])) {
            diff.push([`${m.emoji} ${before.name} ${kd.name}`, `${before.pools[kd.code].length} 項`, `${after.pools[kd.code].length} 項（已修改）`]);
          }
        }
        if (!sameJSON(before.events, after.events)) diff.push([`${m.emoji} ${before.name} 特殊事件`, `${before.events.length} 個`, `${after.events.length} 個（已修改）`]);
      }
      return [value, diff.filter(Boolean)];
    });
  }

  // ----- 地下菇房（Go 版新增）：開放等級、生長時間、收成朵數、稀有機率、養分對應的作物 -----
  function mushroomCard() {
    const k = featureKey("mushroom");
    const c = k.current;
    const meta = features.data.mushroom;
    const unlock = numInput(null, c.unlock_level, 1, 100);
    const minutes = numInput(null, Math.round(c.grow_seconds / 60), 1, 7 * 24 * 60);
    minutes.classList.add("wide-num");
    const yieldIn = numInput(null, c.yield_per_bed, 1, 20);
    const rare = c.rare_pct.map((p) => numInput(null, p, 0, 100));
    const guarantee = el("input");
    guarantee.type = "checkbox";
    guarantee.checked = c.full_guarantee;
    const nutrientOf = {};
    for (const n of meta.nutrients) for (const code of c.nutrient_crops[n.code] || []) nutrientOf[code] = n.code;
    const nutrientName = (code) => (meta.nutrients.find((n) => n.code === code) || meta.nutrients[0]).name;
    const optionsOf = (cr) => [["", `（未指定：算${nutrientName(cr.fallback || meta.default_nutrient)}）`], ...meta.nutrients.map((n) => [n.code, `${n.name} → ${n.common_name}／✨${n.rare_name}`])];
    const known = new Set(meta.crops.map((cr) => cr.code));
    const cropEds = meta.crops.map((cr) => ({ cr, sel: selectEl(null, optionsOf(cr), nutrientOf[cr.code] || "") }));
    const body = el("div", {}, [
      el("div", { className: "controls" }, [labeled("開放等級", unlock), labeled("每批生長（分鐘）", minutes), labeled("每床每批收成（朵）", yieldIn)]),
      el("p", { className: "muted small", text: `菇床固定 ${meta.bed_count} 個（圖片版面），每床每批最多投入 ${meta.max_sawdust} 個木屑。改生長時間會立即套用到正在生長的菇床。` }),
      el("h4", { text: "🪵 投入木屑時，每朵是稀有菇的機率（%）" }),
      miniTable(rare.map((_, i) => `${i} 個`), [el("tr", {}, rare.map((r) => el("td", {}, [r])))], ""),
      el("label", { className: "check" }, [guarantee, document.createTextNode(` 投入滿 ${meta.max_sawdust} 個時保證至少一半是稀有菇`)]),
      el("h4", { text: "🌱 養分：上方農田的作物 → 長出的菇" }),
      miniTable(["作物", "狀態", "養分"], cropEds.map(({ cr, sel }) => el("tr", {}, [td(`${cr.name}（${cr.code}）`), td(cr.active ? "開放中" : "已停用"), el("td", {}, [sel])])), "沒有作物"),
      el("p", { className: "muted small", text: "每一朵菇在收成當下依各養分的農田格數加權擲骰；完全沒有作物時算穀物養分。菇與料理的售價在程式內固定。" }),
    ]);
    return featureCard("mushroom", "🍄 地下菇房：開放等級、生長時間、收成量、木屑的稀有機率與養分對應的作物", body, () => {
      const crops = {};
      for (const n of meta.nutrients) crops[n.code] = (c.nutrient_crops[n.code] || []).filter((code) => !known.has(code)); // 保留已刪除作物的設定
      for (const { cr, sel } of cropEds) if (sel.value) crops[sel.value].push(cr.code);
      const value = { unlock_level: intIn(unlock, "開放等級", 1, 100), grow_seconds: intIn(minutes, "生長時間", 1, 7 * 24 * 60) * 60,
        yield_per_bed: intIn(yieldIn, "每床收成朵數", 1, 20), rare_pct: rare.map((r, i) => intIn(r, `投入 ${i} 個木屑的稀有機率`, 0, 100)),
        full_guarantee: guarantee.checked, nutrient_crops: crops };
      const cropText = (m) => meta.nutrients.map((n) => `${n.name}：${(m[n.code] || []).length} 種`).join("、");
      return [value, [
        diffRow("開放等級", `Lv.${c.unlock_level}`, `Lv.${value.unlock_level}`),
        diffRow("生長時間", fmtDuration(c.grow_seconds), fmtDuration(value.grow_seconds)),
        diffRow("每床收成", `${c.yield_per_bed} 朵`, `${value.yield_per_bed} 朵`),
        diffRow("稀有機率", c.rare_pct.map((p) => `${p}%`).join(" / "), value.rare_pct.map((p) => `${p}%`).join(" / ")),
        diffRow("投滿保證一半稀有", c.full_guarantee ? "是" : "否", value.full_guarantee ? "是" : "否"),
        sameJSON(c.nutrient_crops, value.nutrient_crops) ? null : ["養分對應的作物", cropText(c.nutrient_crops), `${cropText(value.nutrient_crops)}（已修改）`],
      ].filter(Boolean)];
    });
  }

  // ----- 種子實驗室（Go 版新增）：建造、鑑定、培育時間、機率、基因效果、分享、研究經驗、各雜交組合 -----
  // 機率在伺服器以萬分比（bp）存放，這裡以「%」顯示與輸入（可到小數兩位）
  const SEEDLAB_GROUPS = [
    ["🏗️ 開放與建造", [["unlock_level", "開放等級", 1, 100], ["build_gold", "建造費用（金幣）", 0, 100000000],
      ["library_capacity", "種子庫上限（顆，最多 200；超過 25 顆時 Discord 會分頁顯示）", 1, 200]]],
    ["🔬 鑑定", [["identify_fee_multiplier", "鑑定費（種子價格的倍數）", 0, 100], ["identify_fee_min", "最低鑑定費（金幣）", 0, 1000000]]],
    ["⏱️ 時間", [["same_species_minutes", "同品種培育（分鐘）", 1, 1440], ["mutate_minutes", "突變研究（分鐘）", 1, 1440],
      ["herb_time_pct", "藥草縮短時間（%）", 0, 90]]],
    ["🧬 雜交與基因", [["resin_success_bp", "樹脂提高成功率（%）", 0, 10000, true], ["catalyst_up_bp", "水晶催化提高升級機率（%）", 0, 10000, true],
      ["gene_up_bp", "基因升級機率（%）", 0, 10000, true], ["gene_down_bp", "基因退化機率（%）", 0, 10000, true],
      ["dominant_bp", "優勢遺傳：直接繼承較高親本的機率（%）", 0, 10000, true],
      ["inherit_mutation_bp", "雙親有突變時遺傳機率（%）", 0, 10000, true],
      ["cross_mutation_per_level_bp", "每級突變基因的自然突變（%）", 0, 2000, true]]],
    ["☢️ 突變研究", [["mutate_crystal", "需要的水晶（個）", 0, 100], ["mutate_base_bp", "基礎成功率（%）", 0, 10000, true],
      ["mutate_per_level_bp", "突變基因每級 +（%）", 0, 10000, true], ["mutate_max_bp", "成功率上限（%）", 0, 10000, true]]],
    ["✨ 種子帶的突變（每次種下時）", [["variant_express_bp", "珍稀變種出現的機率（%）", 0, 10000, true],
      ["glow_express_bp", "夜光作物出現的機率（%）", 0, 10000, true]]],
    ["🌱 基因效果（每高 1 級）", [["growth_pct_per_level", "生長時間減少（%）", 0, 20], ["yield_pct_per_level", "產量：收成數量增加（%，無條件進位）", 0, 50],
      ["quality_bp_per_level", "品質加成（%）", 0, 1000, true], ["mutation_bp_per_level", "突變加成（%）", 0, 1000, true],
      ["inherit_bp", "收成時取回種子（%）", 0, 10000, true]]],
    ["🌱 育苗（複製同基因的種子，每次 1–3 顆）", [["clone_fee_pct", "每次費用：一次收成售價（售價 × 收成數量）的 %", 0, 1000],
      ["clone_grow_pct", "每次育苗時間：作物生長時間的 %", 1, 500], ["clone_min_minutes", "每次最短（分鐘）", 1, 1440],
      ["clone_max_minutes", "每次最長（分鐘）", 1, 10080],
      ["clone_max_batches", "一次最多排程幾次", 1, 50],
      ["clone_mutation_bp", "原本有突變時，每顆複製突變的機率（%）", 0, 10000, true],
      ["clone_two_bp", "得到 2 顆以上的機率（%）", 0, 10000, true], ["clone_three_bp", "得到 3 顆以上的機率（%）", 0, 10000, true],
      ["clone_herb", "加藥草（選用）時每次用掉幾個", 1, 100], ["clone_herb_bonus_bp", "加藥草增加的機率（2 顆以上、3 顆各 +%）", 0, 10000, true]]],
    ["🌰 擴充", [["library_step", "種子庫每次擴充的格數", 1, 100]]],
    ["🎁 分享", [["share_send_per_day", "每人每天最多送出（顆）", 0, 100], ["share_receive_senders", "每人每天最多收幾位玩家", 1, 100]]],
    ["📈 研究經驗", [["exp_identify", "鑑定", 0, 10000], ["exp_cross", "雜交成功", 0, 10000], ["exp_cross_fail", "雜交失敗", 0, 10000],
      ["exp_mutate", "突變研究", 0, 10000], ["exp_clone", "育苗", 0, 10000], ["level2_exp", "Lv.2 需要（2 個研究槽）", 1, 1000000], ["level3_exp", "Lv.3 需要（3 個研究槽）", 1, 1000000]]],
  ];
  const bpInput = (bp, maxBp) => {
    const input = numInput(null, bp / 100, 0, maxBp / 100);
    input.step = "0.01";
    return input;
  };
  const bpIn = (input, label, maxBp) => {
    const n = Number(input.value);
    if (!Number.isFinite(n) || n < 0 || n > maxBp / 100 || Math.abs(n * 100 - Math.round(n * 100)) > 1e-6) {
      throw new Error(`${label}必須是 0–${fmtNum(maxBp / 100)} 之間的數字（最多小數兩位）。`);
    }
    return Math.round(n * 100);
  };
  const fieldText = (f, v) => (f[4] ? `${v / 100}%` : fmtNum(v));

  // ----- 自動釣魚與魚簍（Go 版新增，2026-11-15）：自動釣魚機的價格與間隔、自動販售機賣魚、魚簍各級容量與價格 -----
  function autofishCard() {
    const c = featureKey("autofish").current;
    const maxLevels = features.data.limits.fish_basket_levels || 10;
    const price = numInput(null, c.machine_price, 1, 1000000000);
    price.classList.add("wide-num");
    const interval = numInput(null, c.interval_minutes, 1, 1440);
    const maxHours = numInput(null, c.auto_sell_max_hours, 1, 720);
    const consume = el("input");
    consume.type = "checkbox";
    consume.checked = c.consume_bait !== 0;
    const perCatch = numInput(null, c.bait_per_catch || 1, 1, 10);
    const speedIntervals = textInput((c.speed_intervals || []).join(", "), 100, "例如 4, 3");
    const speedPrices = textInput((c.speed_prices || []).join(", "), 200, "例如 50000, 120000");
    speedPrices.classList.add("reason-input");
    const sell = el("input");
    sell.type = "checkbox";
    sell.checked = c.auto_sell_fish === 1;
    let tiers = c.basket_capacities.map((cap, i) => ({ capacity: cap, price: c.basket_prices[i] }));
    let editors = [];
    const box = el("div");
    const readTiers = () => editors.map(({ capacity, price: p }, i) => {
      const cap = Number(capacity.value), pr = Number(p.value);
      if (!Number.isInteger(cap) || cap < 5 || cap > 500) throw new Error(`魚簍第 ${i + 1} 級的容量必須是 5–500 的整數。`);
      if (!Number.isInteger(pr) || pr < 1) throw new Error(`魚簍第 ${i + 1} 級的價格必須是 1 以上的整數。`);
      if (i > 0 && cap <= Number(editors[i - 1].capacity.value)) throw new Error(`魚簍第 ${i + 1} 級的容量要比第 ${i} 級大。`);
      return { capacity: cap, price: pr };
    });
    const loose = () => editors.map(({ capacity, price: p }) => ({ capacity: Number(capacity.value) || 5, price: Number(p.value) || 1 }));
    const render = () => {
      editors = tiers.map((t) => ({ capacity: numInput(null, t.capacity, 5, 500), price: numInput(null, t.price, 1, 1000000000) }));
      editors.forEach((e) => e.price.classList.add("wide-num"));
      box.replaceChildren(el("div", { className: "table-wrap" }, [el("table", {}, [
        el("thead", {}, [el("tr", {}, ["等級", "容量（格）", "升到這一級的價格（金幣）", ""].map((t) => el("th", { text: t })))]),
        el("tbody", {}, editors.length ? editors.map((e, i) => el("tr", {}, [
          td(`第 ${i + 1} 級`), el("td", {}, [e.capacity]), el("td", {}, [e.price]),
          actionsTd([smallButton("移除", () => { tiers = loose(); tiers.splice(i, 1); render(); }, "danger")]),
        ])) : [emptyRow("沒有升級（魚簍固定用釣魚設定的容量）", 4)]),
      ])]));
    };
    render();
    // 組件（2026-12-21 釣魚深化第 4 批）：依 導航 I、省餌、省油、導航 II、冷藏 的順序
    const modLists = [["module_prices", "各組件金幣", 0, 1000000000, "例如 300000, 400000, 500000, 1000000, 800000"],
      ["module_gears", "各組件 🔩 防鏽齒輪", 0, 999, "例如 20, 10, 20, 10, 0"], ["module_motors", "各組件 ⚙️ 防水馬達", 0, 999, "例如 0, 10, 8, 10, 3"],
      ["module_cores", "各組件 💠 深海晶核", 0, 999, "例如 0, 0, 0, 5, 13"]]
      .map(([key, label, min, max, hint]) => ({ key, label, min, max, input: textInput((c[key] || []).join(", "), 200, hint) }));
    modLists.forEach((l) => l.input.classList.add("reason-input"));
    const modFields = [["order_part_pct", "NPC 訂單掉零件的機率 %", 0, 100], ["order_part_min", "NPC 訂單一次最少幾個零件", 1, 99],
      ["order_part_max", "NPC 訂單一次最多幾個零件", 1, 99], ["sea_price_pct", "海上售價 %", 1, 100], ["cold_price_pct", "冷藏模組售價 %", 1, 100],
      ["offshore_minutes", "外海幾分鐘 1 條（還沒加速時）", 1, 1440], ["fuel", "外海每條油錢", 0, 1000000], ["fuel_saver_pct", "省油模組油錢 −%", 0, 100],
      ["bait_saver_pct", "省餌模組不耗餌機率 %", 0, 100]];
    const modInputs = modFields.map(([k, , lo, hi]) => numInput(null, c[k], lo, hi));
    const add = smallButton("新增一級", () => {
      tiers = loose();
      if (tiers.length >= maxLevels) { featureError(`魚簍最多 ${maxLevels} 級。`); return; }
      const last = tiers[tiers.length - 1] || { capacity: 20, price: 10000 };
      tiers.push({ capacity: last.capacity + 20, price: last.price * 2 });
      render();
    });
    const body = el("div", {}, [
      el("h4", { text: "🤖 自動釣魚機" }),
      el("div", { className: "controls" }, [
        el("label", { className: "inline", text: "價格（金幣） " }, [price]),
        el("label", { className: "inline", text: "每幾分鐘釣 1 條 " }, [interval]),
      ]),
      el("div", { className: "controls" }, [
        el("label", { className: "inline", text: "自動販售機也啟用時，直接賣掉自動釣到的魚 " }, [sell]),
        el("label", { className: "inline", text: "自動販售最多補算（小時） " }, [maxHours]),
      ]),
      el("div", { className: "controls" }, [
        el("label", { className: "inline", text: "每釣 1 條消耗裝備中的魚餌 " }, [consume]),
        el("label", { className: "inline", text: "每條消耗幾個 " }, [perCatch]),
      ]),
      el("p", { className: "muted small", text: "魚簍滿了或魚餌用完就暫停（不會累積）。釣到的魚跟手動釣魚一樣依魚餌決定（稀有度加成、特定魚餌的魚），不算進釣魚排行榜。" }),
      el("h4", { text: "⚡ 自動釣魚機加速" }),
      el("label", { className: "inline", text: "各級的間隔（分鐘，要一級比一級短，而且比上面的間隔短） " }, [speedIntervals]),
      el("label", { className: "inline", text: "各級的價格 " }, [speedPrices]),
      el("h4", { text: "🧺 魚簍升級" }),
      box,
      el("div", { className: "controls" }, [add]),
      el("p", { className: "muted small", text: "沒有升級的玩家用釣魚設定的魚簍容量。減少等級時，已超過的玩家以新的最高等級計算。" }),
      el("h4", { text: "🔧 組件（導航 I、省餌、省油、導航 II、冷藏，各 5 個數字）" }),
      ...modLists.map((l) => el("div", { className: "controls" }, [labeled(l.label, l.input)])),
      el("div", { className: "controls" }, modFields.map(([, label], i) => labeled(label, modInputs[i]))),
      el("p", { className: "muted small", text: "零件的掉落機率在「釣魚深化（漁船）」卡片。導航 I 可以去海岸、導航 II 可以去外海；釣魚機到不了深海。" }),
    ]);
    return featureCard("autofish", "自動釣魚機（商店的工具）與魚簍升級（魚簍頁的「升級魚簍」）", body, () => {
      const list = readTiers();
      const value = {
        machine_price: Number(price.value), interval_minutes: Number(interval.value), auto_sell_fish: sell.checked ? 1 : 0,
        auto_sell_max_hours: Number(maxHours.value),
        basket_capacities: list.map((t) => t.capacity), basket_prices: list.map((t) => t.price),
        consume_bait: consume.checked ? 1 : 0, bait_per_catch: Number(perCatch.value),
        speed_intervals: speedIntervals.value.trim() ? parseIntList(speedIntervals.value) : [],
        speed_prices: speedPrices.value.trim() ? parseIntList(speedPrices.value) : [],
      };
      modLists.forEach((l) => { value[l.key] = listIn(l.input, `${l.label}（要 5 個）`, l.min, l.max, 5, 5); });
      modFields.forEach(([k, label, lo, hi], i) => { value[k] = intIn(modInputs[i], label, lo, hi); });
      if (!value.speed_intervals || !value.speed_prices) throw new Error("加速的間隔與價格請用逗號分隔的整數。");
      if (value.speed_intervals.length !== value.speed_prices.length) throw new Error("加速的間隔與價格數量要一樣。");
      const tierText = (caps, prices) => caps.map((cap, i) => `${cap} 格 ${fmtNum(prices[i])}`).join("、") || "（無）";
      return [value, [
        diffRow("自動釣魚機價格", fmtNum(c.machine_price), fmtNum(value.machine_price)),
        diffRow("每幾分鐘釣 1 條", String(c.interval_minutes), String(value.interval_minutes)),
        diffRow("自動販售機賣魚", c.auto_sell_fish ? "是" : "否", value.auto_sell_fish ? "是" : "否"),
        diffRow("自動販售最多補算", `${c.auto_sell_max_hours} 小時`, `${value.auto_sell_max_hours} 小時`),
        diffRow("魚簍升級", tierText(c.basket_capacities, c.basket_prices), tierText(value.basket_capacities, value.basket_prices)),
        diffRow("消耗魚餌", c.consume_bait ? `是（每條 ${c.bait_per_catch} 個）` : "否", value.consume_bait ? `是（每條 ${value.bait_per_catch} 個）` : "否"),
        diffRow("加速", (c.speed_intervals || []).map((m, i) => `${m} 分 ${fmtNum(c.speed_prices[i])}`).join("、") || "（無）",
          value.speed_intervals.map((m, i) => `${m} 分 ${fmtNum(value.speed_prices[i])}`).join("、") || "（無）"),
        ...modLists.map((l) => diffRow(l.label, listText(c[l.key]), listText(value[l.key]))),
        ...modFields.map(([k, label]) => diffRow(label, fmtNum(c[k]), fmtNum(value[k]))),
      ].filter(Boolean)];
    });
  }

  function seedlabCard() {
    const k = featureKey("seedlab");
    const c = k.current;
    const meta = features.data.seedlab;
    const inputs = {};
    const sections = SEEDLAB_GROUPS.map(([title, fields]) => {
      const controls = fields.map((f) => {
        const [key, label, min, max, pct] = f;
        inputs[key] = pct ? bpInput(c[key], max) : numInput(null, c[key], min, max);
        if (!pct && max >= 10000) inputs[key].classList.add("wide-num");
        return labeled(label, inputs[key]);
      });
      return [el("h4", { text: title }), el("div", { className: "controls" }, controls)];
    }).flat();
    const libPrices = textInput((c.library_prices || []).join(", "), 200, "例如 10000, 20000, 40000, 80000");
    libPrices.classList.add("reason-input");
    const slotPrices = textInput((c.extra_slot_prices || []).join(", "), 200, "例如 100000");
    slotPrices.classList.add("reason-input");
    const hybridEds = meta.hybrids.map((h) => {
      const cur = c.hybrids[h.code];
      return { h, success: bpInput(cur.success_bp, 10000), minutes: numInput(null, cur.minutes, 1, 1440) };
    });
    const body = el("div", {}, [
      ...sections,
      el("label", { className: "inline", text: "種子庫擴充價格（第 1、2…次，逗號分隔，最多 10 次） " }, [libPrices]),
      el("label", { className: "inline", text: "研究槽擴充價格（第 1、2…個，研究 Lv.3 才能買，最多 5 個） " }, [slotPrices]),
      el("p", { className: "muted small", text: "清空表示不開放擴充。減少級數時，已經買過的玩家以新的最高級計算。" }),
      el("h4", { text: "🌈 雜交組合（組合本身固定；售價請到「作物目錄」調整）" }),
      miniTable(["雙親", "雜交作物", "成功率（%）", "培育（分鐘）", "目前售價", "公式售價（雙親 × 1.5）"], hybridEds.map(({ h, success, minutes }) => el("tr", {}, [
        td(`${h.a_name} × ${h.b_name}`), td(`${h.name}（${h.code}）`), el("td", {}, [success]), el("td", {}, [minutes]),
        td(fmtNum(h.sell_price), "num"), td(fmtNum(h.formula_price), "num"),
      ])), "沒有雜交組合"),
      el("p", { className: "muted small", text: "同品種配對一定成功；成功率是不加樹脂時的基礎值。研究等級上限 Lv.3（研究槽 1–3 個）、基因 1–5 級與突變種類固定。" }),
    ]);
    return featureCard("seedlab", "🧪 種子實驗室：建造費用、鑑定、培育時間、各種機率、基因效果、分享上限、研究經驗與雜交組合", body, () => {
      const value = {};
      const diff = [];
      for (const [, fields] of SEEDLAB_GROUPS) {
        for (const f of fields) {
          const [key, label, min, max, pct] = f;
          value[key] = pct ? bpIn(inputs[key], label, max) : intIn(inputs[key], label, min, max);
          diff.push(diffRow(label, fieldText(f, c[key]), fieldText(f, value[key])));
        }
      }
      if (value.gene_up_bp + value.gene_down_bp > 10000) throw new Error("基因升級與退化機率加起來不能超過 100%。");
      if (value.clone_three_bp > value.clone_two_bp) throw new Error("育苗得到 3 顆以上的機率不能高於 2 顆以上的機率。");
      if (value.level3_exp <= value.level2_exp) throw new Error("Lv.3 需要的經驗必須大於 Lv.2。");
      const optList = (input, label, maxLen) => {
        if (!input.value.trim()) return [];
        const list = parseIntList(input.value);
        if (!list || list.some((n) => n < 1)) throw new Error(`${label}請用逗號分隔的正整數，例如 10000, 20000。`);
        if (list.length > maxLen) throw new Error(`${label}最多 ${maxLen} 個。`);
        return list;
      };
      value.library_prices = optList(libPrices, "種子庫擴充價格", 20);
      value.extra_slot_prices = optList(slotPrices, "研究槽擴充價格", 5);
      diff.push(diffRow("種子庫擴充價格", listText(c.library_prices), listText(value.library_prices)));
      diff.push(diffRow("研究槽擴充價格", listText(c.extra_slot_prices), listText(value.extra_slot_prices)));
      value.hybrids = {};
      for (const { h, success, minutes } of hybridEds) {
        const v = { success_bp: bpIn(success, `${h.name}的成功率`, 10000), minutes: intIn(minutes, `${h.name}的培育時間`, 1, 1440) };
        value.hybrids[h.code] = v;
        const cur = c.hybrids[h.code];
        diff.push(diffRow(`${h.name}`, `${cur.success_bp / 100}%・${cur.minutes} 分`, `${v.success_bp / 100}%・${v.minutes} 分`));
      }
      return [value, diff.filter(Boolean)];
    });
  }

  // ----- 加速沙漏（Go 版新增，2026-11-15）-----
  function hourglassCard() {
    const c = featureKey("hourglass").current;
    const price = numInput(null, c.price, 1, 100000000);
    const cut = numInput(null, c.cut_pct, 1, 99);
    const minSec = numInput(null, c.min_seconds, 0, 86400);
    const body = el("div", {}, [
      el("div", { className: "controls" }, [
        el("label", { className: "inline", text: "價格（金幣） " }, [price]),
        el("label", { className: "inline", text: "剩餘時間減少 % " }, [cut]),
        el("label", { className: "inline", text: "剩餘少於幾秒不能用 " }, [minSec]),
      ]),
      el("p", { className: "muted small", text: "在種子實驗室的研究槽（雜交、突變研究、育苗）、地下菇房或農業學院的研究使用；菇房一次對所有生長中的菇床生效。" }),
    ]);
    return featureCard("hourglass", "道具商店的消耗品「⏳ 加速沙漏」", body, () => {
      const value = { price: intIn(price, "價格", 1, 100000000), cut_pct: intIn(cut, "剩餘時間減少", 1, 99), min_seconds: intIn(minSec, "最短剩餘時間", 0, 86400) };
      return [value, [
        diffRow("價格", fmtNum(c.price), fmtNum(value.price)),
        diffRow("剩餘時間減少", `${c.cut_pct}%`, `${value.cut_pct}%`),
        diffRow("剩餘少於幾秒不能用", String(c.min_seconds), String(value.min_seconds)),
      ].filter(Boolean)];
    });
  }

  // ----- 送禮與互助（Go 版新增，2026-11-17）-----
  const AID_FIELDS = [
    ["min_level", "等級門檻（雙方）", 1, 100], ["min_farm_days", "農場至少建立幾天", 0, 365],
    ["gift_send_per_day", "每天最多送出幾份禮物", 0, 20], ["gift_receive_per_day", "每天最多收到幾份禮物", 0, 20],
    ["gift_max_quantity", "一份最多幾個作物", 1, 100], ["gift_max_value", "一份的價值上限（金幣）", 1, 1000000],
    ["gift_reward_gold", "送禮雙方各得金幣", 0, 10000],
    ["water_send_per_day", "每天最多幫幾位玩家拔草", 0, 20],
    ["water_reward_gold", "幫忙拔草雙方各得金幣", 0, 10000],
  ];
  function aidCard() {
    const c = featureKey("aid").current;
    const inputs = AID_FIELDS.map(([key, , low, high]) => numInput(null, c[key], low, high));
    const body = el("div", {}, [
      el("div", { className: "controls" }, AID_FIELDS.map(([, label], i) => el("label", { className: "inline", text: label + " " }, [inputs[i]]))),
      el("p", { className: "muted small", text: "同群組的玩家互送作物（只限普通品質、沒有突變）或幫忙拔草（對方生長中作物的剩餘生長時間 -10%，每人每天只能被拔草一次），雙方各拿金幣獎勵。等級、農場天數與每日上限用來防止小號洗錢；同一對玩家同一種互助每天只能一次。獎勵不算進「淨賺金幣」排行。" }),
    ]);
    return featureCard("aid", "🤝 送禮與互助", body, () => {
      const value = {};
      AID_FIELDS.forEach(([key, label, low, high], i) => { value[key] = intIn(inputs[i], label, low, high); });
      return [value, AID_FIELDS.map(([key, label]) => diffRow(label, fmtNum(c[key]), fmtNum(value[key]))).filter(Boolean)];
    });
  }

  // ----- 改名與擴充（Go 版新增，2026-11-19，金幣回收第二波）-----
  const EXPANSION_FIELDS = [
    ["rename_first_free", "第 1 次改名免費（1 = 是、0 = 否）", 0, 1],
    ["rename_base", "改名第 2 次的價格（之後每次 ×2）", 1, 100000000], ["rename_max", "改名價格上限", 1, 1000000000],
    ["rename_decay_days", "幾天沒改名降一級", 1, 365],
    ["land_max", "土地上限（16–32 格）", 16, 32], ["land_base", "第 17 格的價格", 1, 1000000000],
    ["land_growth_pct", "第 17 格以後每格倍率（%，130 = ×1.3）", 100, 1000],
    ["warehouse_step", "倉庫每次擴充 +幾格", 1, 1000],
    ["warehouse_max", "倉庫上限（300 以上）", 300, 5000],
    ["warehouse_late_base", "倉庫 300 格後第 1 次的價格", 1, 1000000000],
    ["warehouse_late_growth_pct", "倉庫後段每次倍率（%，160 = ×1.6）", 100, 1000],
    ["material_bag_levels", "素材背包可擴充幾級（0–10）", 0, 10], ["material_bag_step", "素材背包每級 +幾格", 1, 10000],
    ["material_bag_base", "素材背包第 1 級的價格", 1, 1000000000],
    ["material_bag_growth_pct", "素材背包每級倍率（%，180 = ×1.8）", 100, 1000],
  ];
  // 逗號分隔的整數清單（2026-11-21：設施與擴充的各級價格）
  const listBox = (list, placeholder) => {
    const x = textInput((list || []).join(", "), 400, placeholder);
    x.classList.add("reason-input");
    return x;
  };
  const listIn = (input, label, low, high, minLen, maxLen) => {
    const list = parseIntList(input.value);
    if (!list || list.length < minLen || list.length > maxLen || list.some((n) => n < low || n > high)) {
      throw fieldError(`${label}請用逗號分隔 ${minLen}–${maxLen} 個 ${fmtNum(low)}–${fmtNum(high)} 的整數。`, input);
    }
    return list;
  };

  function expansionCard() {
    const c = featureKey("expansion").current;
    const inputs = EXPANSION_FIELDS.map(([key, , low, high]) => numInput(null, c[key], low, high));
    const landPrices = listBox(c.land_prices, "例如 500, 1000, 2000");
    const whPrices = listBox(c.warehouse_prices, "例如 4000, 20000, 50000");
    const body = el("div", {}, [
      el("div", { className: "controls" }, EXPANSION_FIELDS.map(([, label], i) => el("label", { className: "inline", text: label + " " }, [inputs[i]]))),
      labeled("土地第 5～16 格每格的價格（依序，最多 12 個）", landPrices),
      labeled("倉庫 300 格以內每次擴充的價格（依序）", whPrices),
      el("p", { className: "muted small", text: "改名費逐次加價：次數從交易紀錄計算，久沒改名每過設定的天數降一級（最低回到第 2 次的價格）。價格清單比級數短時，之後都用最後一個價格。第 17 格以上是第二塊農田，畫在農田圖下方。倉庫 300 格以內用上面的價格清單，超過 300 格用後段的價格與倍率。素材背包＝探險素材與所有種子的容量。降低上限不會收回玩家已經擁有的土地、倉庫或背包格數。" }),
    ]);
    return featureCard("expansion", "✏️ 改名與擴充：改名費、土地、倉庫、素材背包的價格與擴充格數", body, () => {
      const value = {};
      EXPANSION_FIELDS.forEach(([key, label, low, high], i) => { value[key] = intIn(inputs[i], label, low, high); });
      if (value.rename_max < value.rename_base) throw new Error("改名價格上限不能低於第 2 次的價格。");
      value.land_prices = listIn(landPrices, "土地第 5～16 格的價格", 1, 1000000000, 1, 12);
      value.warehouse_prices = listIn(whPrices, "倉庫 300 格以內的價格", 1, 1000000000, 1, 50);
      return [value, [...EXPANSION_FIELDS.map(([key, label]) => diffRow(label, fmtNum(c[key]), fmtNum(value[key]))),
        diffRow("土地第 5～16 格的價格", listText(c.land_prices), listText(value.land_prices)),
        diffRow("倉庫 300 格以內的價格", listText(c.warehouse_prices), listText(value.warehouse_prices))].filter(Boolean)];
    });
  }

  // ----- 設施與道具價格（Go 版新增，2026-11-21）-----
  const UPGRADES_FIELDS = [
    ["beehive_move_fee", "蜂箱搬家費", 0, 1000000000], ["beehive_hours", "每幾小時產一次蜂蜜", 1, 168],
    ["beehive_honey", "Lv.1 每次產幾罐", 1, 100], ["beehive_honey_step", "每升 1 級每次多產幾罐", 0, 100],
    ["beehive_capacity", "Lv.1 最多存幾罐", 1, 1000], ["beehive_cap_step", "每升 1 級多存幾罐", 0, 1000],
  ];
  function upgradesCard() {
    const c = featureKey("upgrades").current;
    const data = features.data;
    const bPrices = listBox(c.building_prices, "例如 15000, 50000, 100000");
    const bCut = listBox(c.building_cut_pct, "例如 15, 40, 60");
    const hPrices = listBox(c.beehive_prices, "例如 8000, 20000, 50000");
    const hMut = listBox(c.beehive_mutation_bp, "例如 100, 150, 200");
    const hYield = listBox(c.beehive_yield_pct, "例如 8, 10, 13, 16, 20");
    const hSting = listBox(c.beehive_sting_bp, "例如 1500, 2000, 2500");
    const inputs = UPGRADES_FIELDS.map(([key, , low, high]) => numInput(null, c[key], low, high));
    // 價格表：道具（只列這裡可以調整的）、防守設施、建築
    const groups = [
      ["item_prices", "🧪 道具與工具", (data.items || []).filter((it) => c.item_prices && it.code in c.item_prices)],
      ["defense_prices", "🛡️ 防守設施", data.defenses || []],
      ["building_build", "🏗️ 建築（建造價格）", data.buildings || []],
    ].map(([key, title, items]) => ({ key, title, items, inputs: items.map((it) => {
      const x = numInput(null, (c[key] || {})[it.code] ?? it.price, 1, 1000000000);
      x.classList.add("wide-num");
      return x;
    }) }));
    const body = el("div", {}, [
      el("h4", { text: "🏭 加工設施升級（磨坊、烘焙坊、果醬工坊、乳品工坊）" }),
      labeled("升到 Lv.1、Lv.2…的價格（最多 3 級）", bPrices),
      labeled("各級縮短的加工時間 %（和價格一樣多級）", bCut),
      el("h4", { text: "🐝 蜂箱" }),
      labeled("各級價格（第 1 個是放置費，之後是升到 Lv.2、Lv.3…，最多 10 級）", hPrices),
      labeled("各級周圍作物的突變加成（萬分比，100 = +1%）", hMut),
      labeled("各級周圍作物的收成加成 %（蜂箱放好之後種下的作物才算）", hYield),
      labeled("各級叮跑小偷的機率（萬分比，1500 = 15%）", hSting),
      el("div", { className: "controls" }, UPGRADES_FIELDS.map(([, label], i) => labeled(label, inputs[i]))),
      ...groups.map((g) => [el("h4", { text: g.title }), miniTable(["項目", "價格（金幣）"], g.items.map((it, i) => el("tr", {}, [
        td(`${it.name}（${it.code}）`), el("td", {}, [g.inputs[i]]),
      ])), "沒有項目")]).flat(),
      el("p", { className: "muted small", text: "降低加工設施或蜂箱的等級數時，已經超過的玩家以新的最高等級計算效果，等級不會被收回；已排隊的加工訂單時間不變。蜂箱的價格、突變加成、收成加成、叮小偷機率要一樣多級。自動釣魚機與加速沙漏的價格在各自的設定區塊。" }),
    ]);
    return featureCard("upgrades", "🏭 設施與道具價格：加工設施升級、蜂箱、道具／防守設施／建築的價格", body, () => {
      const value = {
        building_prices: listIn(bPrices, "加工設施升級價格", 1, 1000000000, 1, 3),
        building_cut_pct: listIn(bCut, "加工設施縮短的加工時間", 0, 90, 1, 3),
        beehive_prices: listIn(hPrices, "蜂箱各級價格", 1, 1000000000, 1, 10),
        beehive_mutation_bp: listIn(hMut, "蜂箱突變加成", 0, 5000, 1, 10),
        beehive_yield_pct: listIn(hYield, "蜂箱收成加成", 0, 100, 1, 10),
        beehive_sting_bp: listIn(hSting, "蜂箱叮小偷機率", 0, 10000, 1, 10),
      };
      if (value.building_cut_pct.length !== value.building_prices.length) throw fieldError("加工設施的升級價格與縮短時間要一樣多級。", bCut);
      const n = value.beehive_prices.length;
      if (value.beehive_mutation_bp.length !== n || value.beehive_sting_bp.length !== n || value.beehive_yield_pct.length !== n) throw fieldError("蜂箱的價格、突變加成、收成加成、叮小偷機率要一樣多級。", hMut);
      UPGRADES_FIELDS.forEach(([key, label, low, high], i) => { value[key] = intIn(inputs[i], label, low, high); });
      const diff = [
        diffRow("加工設施升級價格", listText(c.building_prices), listText(value.building_prices)),
        diffRow("加工設施縮短時間 %", listText(c.building_cut_pct), listText(value.building_cut_pct)),
        diffRow("蜂箱各級價格", listText(c.beehive_prices), listText(value.beehive_prices)),
        diffRow("蜂箱突變加成", listText(c.beehive_mutation_bp), listText(value.beehive_mutation_bp)),
        diffRow("蜂箱收成加成 %", listText(c.beehive_yield_pct), listText(value.beehive_yield_pct)),
        diffRow("蜂箱叮小偷機率", listText(c.beehive_sting_bp), listText(value.beehive_sting_bp)),
        ...UPGRADES_FIELDS.map(([key, label]) => diffRow(label, fmtNum(c[key]), fmtNum(value[key]))),
      ];
      for (const g of groups) {
        value[g.key] = {};
        g.items.forEach((it, i) => {
          value[g.key][it.code] = intIn(g.inputs[i], `${it.name}的價格`, 1, 1000000000);
          diff.push(diffRow(it.name, fmtNum((c[g.key] || {})[it.code] ?? it.price), fmtNum(value[g.key][it.code])));
        });
      }
      return [value, diff.filter(Boolean)];
    });
  }

  // ----- 外觀收藏：名牌、主題、寵物帽子與顏色的價格（Go 版新增，2026-11-19）-----
  function cosmeticsCard() {
    const c = featureKey("cosmetics").current;
    const kinds = features.data.cosmetics || [];
    const eds = kinds.map((k) => ({ k, inputs: k.items.map((it) => {
      const x = numInput(null, (c[k.key] || {})[it.code] ?? 0, 0, 1000000000);
      x.classList.add("wide-num");
      return x;
    }) }));
    const body = el("div", {}, [
      ...eds.map(({ k, inputs }) => [el("h4", { text: k.label }),
        miniTable(["商品", "價格（金幣，0 = 不在商店販售）", "其他取得方式"], k.items.map((it, i) => el("tr", {}, [
          td(`${it.emoji} ${it.name}（${it.code}）`), el("td", {}, [inputs[i]]), td(it.how || "—"),
        ])), "沒有商品")]).flat(),
      el("p", { className: "muted small", text: "只改外觀、沒有加成。名牌顯示在排行榜、日報與世界 Boss 排行的名字前面；主題換掉整座農場的地面與外圍點綴；帽子與顏色所有寵物共用。價格設為 0 表示不在商店販售（名牌可以從農場聲望或每週拍賣取得）；已經擁有的玩家不受影響。" }),
    ]);
    return featureCard("cosmetics", "🎨 外觀收藏：名牌、農場主題、寵物帽子與顏色的價格", body, () => {
      const value = {};
      const diff = [];
      for (const { k, inputs } of eds) {
        value[k.key] = {};
        k.items.forEach((it, i) => {
          value[k.key][it.code] = intIn(inputs[i], `${it.name}的價格`, 0, 1000000000);
          diff.push(diffRow(`${it.emoji} ${it.name}`, fmtNum((c[k.key] || {})[it.code] ?? 0), fmtNum(value[k.key][it.code])));
        });
      }
      return [value, diff.filter(Boolean)];
    });
  }

  // ----- 農場聲望（Go 版新增，2026-11-19；2026-12-25 起捐給小鎮時累積）-----
  const REPUTATION_FIELDS = [
    ["level_base", "Lv.1 需要的聲望", 1, 1000000000], ["level_exp_pct", "等級指數（%，150 = 1.5 次方）", 100, 300],
  ];
  function reputationCard() {
    const c = featureKey("reputation").current;
    const inputs = REPUTATION_FIELDS.map(([key, , low, high]) => numInput(null, c[key], low, high));
    const body = el("div", {}, [
      el("div", { className: "controls" }, REPUTATION_FIELDS.map(([, label], i) => el("label", { className: "inline", text: label + " " }, [inputs[i]]))),
      el("p", { className: "muted small", text: "玩家捐金幣給群組小鎮時，1 金 = 1 聲望點（一次最少、每天上限用小鎮的設定）。第 N 級需要的累積聲望 = Lv.1 需要的聲望 × N^指數。等級獎勵（Lv.5、15、20、30、50、75 稱號；Lv.10、25、40 名牌）固定。調整等級公式會讓所有玩家的等級重新計算，已拿到的獎勵保留。" }),
    ]);
    return featureCard("reputation", "🏛️ 農場聲望", body, () => {
      const value = {};
      REPUTATION_FIELDS.forEach(([key, label, low, high], i) => { value[key] = intIn(inputs[i], label, low, high); });
      return [value, REPUTATION_FIELDS.map(([key, label]) => diffRow(label, fmtNum(c[key]), fmtNum(value[key]))).filter(Boolean)];
    });
  }

  // ----- 每週拍賣（Go 版新增，2026-11-19）-----
  const AUCTION_FIELDS = [
    ["start_price", "起標價", 1, 1000000000], ["min_increment_pct", "每次最少加價（%）", 1, 100],
    ["extend_minutes", "結標前出價延長（分鐘）", 1, 60], ["end_hour", "週日幾點結標（0–23）", 0, 23],
  ];
  function auctionCard() {
    const c = featureKey("auction").current;
    const inputs = AUCTION_FIELDS.map(([key, , low, high]) => numInput(null, c[key], low, high));
    const items = textInput((c.items || []).join(", "), 2000, "例如 pack:sailing, decor:golden_windmill, badge:dragon, title:拍賣之王");
    items.classList.add("reason-input");
    const body = el("div", {}, [
      el("div", { className: "controls" }, AUCTION_FIELDS.map(([, label], i) => el("label", { className: "inline", text: label + " " }, [inputs[i]]))),
      el("label", { className: "inline", text: "拍賣品輪替順序（逗號分隔） " }, [items]),
      el("p", { className: "muted small", text: "每週一 00:00 開一場，依週次輪流拍上面的商品；流標時下週換下一件。可以拍的商品：pack:sailing（出航補給箱）／speed（加速補給箱）／treasure（尋寶補給箱）、decor:golden_windmill／crystal_fountain／rainbow_arch／dragon_statue（拍賣限定裝飾）、badge:名牌代碼（例如 dragon、unicorn）、title:稱號（最多 20 字，不可和其他稱號重複）。起標價與加價比例在開拍時記下，改設定只影響之後開的拍賣。" }),
    ]);
    return featureCard("auction", "🔨 每週拍賣", body, () => {
      const value = {};
      AUCTION_FIELDS.forEach(([key, label, low, high], i) => { value[key] = intIn(inputs[i], label, low, high); });
      value.items = items.value.split(/[,，]/).map((x) => x.trim()).filter(Boolean);
      if (!value.items.length) throw new Error("拍賣品至少要有 1 件。");
      return [value, [...AUCTION_FIELDS.map(([key, label]) => diffRow(label, fmtNum(c[key]), fmtNum(value[key]))),
        diffRow("拍賣品", (c.items || []).join("、"), value.items.join("、"))].filter(Boolean)];
    });
  }

  // ----- 魚塘、消耗品每日加價（Go 版新增，2026-11-24）-----
  const POND_FIELDS = [
    ["unlock_level", "開放的農場等級", 1, 100], ["grow_pct", "每 12 小時成長（佔重量區間 %）", 1, 100],
    ["epic_share_pct", "史詩魚最多佔容量 %", 0, 100], ["sunny_pct", "晴天成長倍率 %", 0, 500],
    ["cloudy_pct", "陰天成長倍率 %", 0, 500], ["rainy_pct", "雨天成長倍率 %", 0, 500],
    ["storm_pct", "暴風成長倍率 %", 0, 500], ["drought_pct", "乾旱（連續晴天）成長倍率 %", 0, 500],
    ["feed_slots", "飼料槽（容量的幾倍）", 1, 50], ["breed_min", "繁殖需要的同種魚隻數", 2, 100],
    ["breed_weight", "繁殖的重量門檻 %", 0, 100], ["breed_common_bp", "普通魚繁殖機率（萬分比）", 0, 10000],
    ["breed_rare_bp", "稀有魚繁殖機率（萬分比）", 0, 10000], ["breed_epic_bp", "史詩魚繁殖機率（萬分比）", 0, 10000],
    ["breed_per_day", "每天最多繁殖幾隻", 0, 100], ["catchup_days", "最多回推幾天", 1, 60],
  ];
  function pondCard() {
    const c = featureKey("fish_pond").current;
    const lists = [
      ["prices", "各級價格（第 1 個是建造費）", 1, 1000000000, "例如 20000, 50000"],
      ["capacities", "各級容量（隻）", 1, 100, "例如 10, 14"],
      ["grow_bonus_pct", "各級成長加成 %", 0, 1000, "例如 0, 20"],
      ["premium_pct", "各級池養極品倍率（最高價的 %）", 100, 500, "例如 170, 190"],
      ["rare_slots", "各級 🌟 珍稀魚名額（傳說、外海、深海的魚；0 = 不能放）", 0, 100, "例如 0, 0, 0, 0, 0, 2, 4"],
      ["rare_premium_pct", "各級 🌟 珍稀魚極品倍率（最高價的 %）", 100, 500, "例如 100, 100, 100, 100, 100, 200, 230"],
    ].map(([key, label, min, max, hint]) => ({ key, label, min, max, input: textInput((c[key] || []).join(", "), 200, hint) }));
    lists.forEach((l) => l.input.classList.add("reason-input"));
    const inputs = POND_FIELDS.map(([key, , low, high]) => numInput(null, c[key], low, high));
    const body = el("div", {}, [
      el("p", { className: "muted small", text: "入口在釣魚中心，不佔農田。等級的數值都要有同樣的個數；降低級數時，已經超過的魚塘以新的最高等級計算。魚飼料的價格在「設施與道具價格」。" }),
      ...lists.map((l) => el("div", { className: "controls" }, [labeled(l.label, l.input)])),
      el("div", { className: "controls" }, POND_FIELDS.map(([, label], i) => labeled(label, inputs[i]))),
    ]);
    return featureCard("fish_pond", "釣魚中心的「🐟 魚塘」：放魚、加飼料、養大後以池養極品價賣出", body, () => {
      const value = {};
      const prices = listIn(lists[0].input, lists[0].label, lists[0].min, lists[0].max, 1, 10);
      value.prices = prices;
      lists.slice(1).forEach((l) => { value[l.key] = listIn(l.input, `${l.label}（要和價格一樣 ${prices.length} 級）`, l.min, l.max, prices.length, prices.length); });
      POND_FIELDS.forEach(([key, label, low, high], i) => { value[key] = intIn(inputs[i], label, low, high); });
      return [value, [
        ...lists.map((l) => diffRow(l.label, listText(c[l.key]), listText(value[l.key]))),
        ...POND_FIELDS.map(([key, label]) => diffRow(label, fmtNum(c[key]), fmtNum(value[key]))),
      ].filter(Boolean)];
    });
  }

  // 釣魚深化（2026-12-21）：漁船各級、各釣點機率與拉扯加難、連竿品相、出航與海上傳說魚
  const BOAT_LISTS = [
    ["prices", "漁船各級價格（Lv.1–6）", 1, 1000000000, 6, "例如 150000, 200000, 450000, 800000, 1700000, 3000000"],
    ["farm_levels", "各級需要的農場等級", 1, 100, 6, "例如 10, 11, 12, 13, 14, 16"],
    ["coast_bp", "🌊 海岸稀有度（普通、稀有、史詩、傳說，萬分比，合計 10000）", 0, 10000, 4, "例如 7000, 2000, 800, 200"],
    ["offshore_bp", "⛵ 外海稀有度（傳說那一格是海上傳說魚的固定機率）", 0, 10000, 4, "例如 5700, 2800, 1400, 100"],
    ["abyss_bp", "🌀 深海稀有度", 0, 10000, 4, "例如 5200, 3100, 1600, 100"],
    ["legend_bp", "🌠 傳說海域魚影的稀有度（傳說那一格是固定機率）", 0, 10000, 4, "例如 4500, 3500, 1650, 350"],
    ["legend_bet_pct", "🌌 傳說海域星光：亮起來的機率 %（🎈 隨波輕漂、⚓ 沉入星溝、🎣 追逐極光）", 0, 100, 3, "例如 100, 50, 20"],
    ["legend_bet_win", "🌌 星光亮起來時，售價變成幾 %", 1, 2000, 3, "例如 100, 160, 400"],
    ["legend_bet_lose", "🌌 星光暗下去時，售價變成幾 %", 1, 2000, 3, "例如 100, 50, 30"],
    ["near_school_minutes", "🧭 魚群幾分鐘換一次地方（海岸、外海）", 1, 1440, 2, "例如 10, 5"],
    ["near_match_rare_bp", "🧭 跟對釣法：稀有 +（海岸、外海，萬分比）", 0, 10000, 2, "例如 500, 500"],
    ["near_match_epic_bp", "🧭 跟對釣法：史詩 +（海岸、外海，萬分比）", 0, 10000, 2, "例如 300, 500"],
    ["near_match_wait_pct", "🧭 跟對釣法：上鉤等待 −%（海岸、外海）", 0, 80, 2, "例如 10, 10"],
    ["extra_pulls", "各釣點多拉幾下（小溪、海岸、外海、深海）", 0, 10, 4, "例如 0, 1, 1, 2"],
    ["extra_dodges", "各釣點多幾次竄動", 0, 5, 4, "例如 0, 0, 1, 1"],
    ["trip_fees", "出航費（外海、深海）", 0, 1000000000, 2, "例如 5000, 15000"],
    ["item_prices", "道具價格（🍤 誘魚粉、🔦 集魚燈、🧊 冰鮮箱、🧑‍🏫 釣魚師傅支援）", 1, 1000000000, 4, "例如 3000, 10000, 15000, 5000"],
    ["bottle_weights", "漂流瓶開出的權重（🛟 保險扣、🪝 三叉鉤、🌟 幸運浮標、🗺️ 海圖）", 0, 10000, 4, "例如 45, 35, 19, 1"],
    ["event_weights", "🎲 隨機事件權重（💰寶箱、🛥️觀光客、🐬海豚、🐟魚群、🐦海鷗、🧑‍🍳大盤商、🕸️網子、🌈彩虹、🔥手感、⛵順風、🦭海獅、🌊大浪、🪼水母、🔧引擎；0 = 關掉）", 0, 10000, 14, "例如 12, 10, 12, 10, 8, 8, 10, 8, 8, 6, 8, 8, 6, 6"],
    ["event_chest_gold", "💰 漂流寶箱金幣（海岸最少、最多、外海最少、最多、深海最少、最多）", 0, 1000000000, 6, "例如 1300, 3900, 5200, 13000, 7800, 19500"],
    ["event_engine_fees", "🔧 引擎故障修理費（外海、深海）", 0, 1000000000, 2, "例如 1500, 4000"],
    ["encounter_bp", "🎲 遭遇：每條魚遇到的機率（小溪、海岸、外海與深海、傳說海域，萬分比；0 = 關掉）", 0, 10000, 4, "例如 400, 500, 600, 1500"],
    ["encounter_weights", "🎲 遭遇權重（📦漂流箱、🐙章魚、🦦水獺、🧓老漁夫、🌫️起霧、🐢海龜、🧜歌聲、🌠流星、只在傳說海域的 🗝️寶箱、🗿石門、⚖️天秤、🐋鯨魚、👻貝殼、🪞鏡子；0 = 不會遇到）", 0, 10000, 14, "例如 12, 14, 10, 14, 14, 10, 12, 8, 16, 16, 12, 14, 14, 14"],
    ["encounter_gold", "🎲 遭遇的金幣（小溪最少、最多、海岸、外海、深海；各遭遇再乘自己的倍率）", 0, 1000000000, 8, "例如 100, 300, 600, 1800, 3000, 8000, 6000, 14000"],
    ["habit_move_pct", "🐟 魚的個性招式機率（🪨鑽洞、🚀衝刺、🐬跳躍、🖤噴墨，每回合 %）", 0, 100, 4, "例如 20, 20, 15, 20"],
    ["giant_weight_pct", "🐋 巨物重量（最大重量的 %，最少、最多）", 100, 1000, 2, "例如 120, 150"],
    ["scare_seconds", "🎐 拉太早被嚇跑：重新等幾秒（最少、最多）", 1, 60, 2, "例如 3, 5"],
    ["quest_gold_creek", "📜 委託金幣：只到 🏞️ 小溪的玩家（最少、最多）", 0, 1000000, 2, "例如 300, 800"],
    ["quest_gold_coast", "📜 委託金幣：到 🌊 海岸的玩家（最少、最多）", 0, 1000000, 2, "例如 3000, 6000"],
    ["quest_gold_sea", "📜 委託金幣：到 ⛵ 外海以上的玩家（最少、最多）", 0, 1000000, 2, "例如 6000, 12000"],
    ["quest_item_pct", "📜 委託另外給漂流瓶或材料的機率 %（小溪、海岸、外海以上）", 0, 100, 3, "例如 10, 20, 30"],
    ["quest_reroll_cost", "📜 每天第 1～5 次換委託的費用（之後照第 5 次）", 0, 10000000, 5, "例如 0, 1000, 2000, 4000, 8000"],
    ["service_fees", "🔧 漁船保養費（最後一次去外海、深海；傳說海域和深海相同）", 0, 1000000000, 2, "例如 25000, 75000"],
    ["hold_prices", "👥 共用魚艙升級價格（Lv.1–6）", 1, 1000000000, 6, "例如 50000, 100000, 200000, 400000, 800000, 1000000"],
  ];
  const BOAT_FIELDS = [
    "🪵 造船材料",
    ["plank_qty", "專業漁船要的防水船板", 0, 999], ["plank_bp", "防水船板掉落（萬分比）", 0, 10000], ["plank_pity", "防水船板保底（條）", 1, 10000],
    ["hull_qty", "深海探測要的耐壓艙板", 0, 999], ["hull_bp", "耐壓艙板掉落（萬分比）", 0, 10000], ["hull_pity", "耐壓艙板保底（條）", 1, 10000],
    "🚤 漁船效果",
    ["speed_pct", "快艇上鉤縮短 %", 0, 80], ["cold_pct", "冷藏艙售價 +%", 0, 100],
    "🔥 連竿與 ⭐ 品相",
    ["streak_pct", "每 1 連竿售價 +%", 0, 20], ["streak_max", "連竿加成上限 %", 0, 200], ["streak_idle", "幾分鐘沒拋竿連竿歸零（0 = 不限）", 0, 1440],
    ["star3_pct", "⭐⭐⭐ 售價 +%", 0, 100], ["star2_pct", "⭐⭐ 售價 +%", 0, 100], ["star3_tension", "⭐⭐⭐ 張力上限（%）", 1, 100],
    "⛵ 出航",
    ["trip_minutes", "每次出航幾分鐘", 1, 1440], ["cooldown_minutes", "冷卻（分鐘，從出發算）", 1, 10080],
    ["trips_per_day", "每天最多幾次", 1, 100], ["basket_warn", "魚簍空位提醒（格）", 0, 1000],
    ["merchant_pct", "🧭 航海船商比岸上貴 %", 0, 500],
    ["storm_legend_bp", "暴風天傳說魚（萬分比）", 0, 10000], ["storm_strong_pct", "暴風天強力衝刺 +%", 0, 100],
    "🟡 海上傳說魚",
    ["sea_legend_pulls", "多拉幾下", 0, 10], ["sea_legend_dodges", "多幾次竄動", 0, 5],
    ["sea_legend_stamina", "體力 +%", 0, 500], ["sea_legend_strong", "強力衝刺 +%", 0, 100],
    "🧰 船上道具（海岸以上有效）",
    ["powder_casts", "🍤 誘魚粉有效幾竿", 1, 1000], ["powder_pct", "🍤 誘魚粉上鉤等待 −%", 0, 80],
    ["lamp_minutes", "🔦 集魚燈幾分鐘", 1, 1440], ["lamp_epic_bp", "🔦 史詩 +（萬分比）", 0, 10000],
    ["lamp_legend_bp", "🔦 傳說 +（萬分比，海上改加到史詩）", 0, 10000],
    ["ice_minutes", "🧊 冰鮮箱幾分鐘", 1, 1440], ["ice_pct", "🧊 售價 +%", 0, 200],
    ["master_casts", "🧑‍🏫 釣魚師傅支援有效幾竿", 1, 1000], ["master_slip_pct", "🧑‍🏫 脫鉤機率降到 %", 0, 100],
    ["trident_casts", "🪝 三叉鉤有效幾竿", 1, 1000], ["trident_pct", "🪝 多 1 條的機率 %", 0, 100],
    ["bottle_coast_bp", "🍾 海岸撿到漂流瓶（萬分比）", 0, 10000], ["bottle_trip_bp", "🍾 出航撿到漂流瓶（萬分比）", 0, 10000],
    "🔩 釣魚機零件（只有手動釣魚掉）",
    ["gear_coast_bp", "🔩 防鏽齒輪：海岸（萬分比）", 0, 10000], ["gear_trip_bp", "🔩 防鏽齒輪：出航（萬分比）", 0, 10000],
    ["gear_pity", "🔩 保底（條）", 1, 10000], ["motor_bp", "⚙️ 防水馬達：出航（萬分比）", 0, 10000], ["motor_pity", "⚙️ 保底（條）", 1, 10000],
    ["core_bp", "💠 深海晶核：深海（萬分比）", 0, 10000], ["core_pity", "💠 保底（條）", 1, 10000],
    "🎲 隨機事件（海岸以上手動釣到魚時；小溪、釣魚機不會）",
    ["event_coast_bp", "海岸每條魚觸發（萬分比）", 0, 10000], ["event_trip_bp", "出航每條魚觸發（萬分比）", 0, 10000],
    ["event_tourist_pct", "🛥️ 觀光客出價（售價 %）", 100, 1000], ["event_dolphin_casts", "🐬 海豚幾竿", 1, 100],
    ["event_dolphin_pct", "🐬 上鉤等待 −%", 0, 80], ["event_school_casts", "🐟 魚群幾竿", 1, 100],
    ["event_school_rare_bp", "🐟 稀有 +（萬分比）", 0, 10000], ["event_school_epic_bp", "🐟 史詩 +（萬分比）", 0, 10000],
    ["event_dealer_minutes", "🧑‍🍳 大盤商幾分鐘", 1, 1440], ["event_dealer_pct", "🧑‍🍳 售價 +%", 0, 200],
    ["event_hot_hand", "🔥 連竿 +", 0, 50], ["event_tailwind_minutes", "⛵ 順風 +分鐘", 0, 120],
    ["event_sea_lion_pct", "🦭 海獅售價 −%", 0, 100], ["event_wave_bait", "🌊 大浪沖走魚餌", 0, 100],
    ["event_jelly_casts", "🪼 水母幾竿", 1, 100], ["event_jelly_pct", "🪼 上鉤等待 +%", 0, 500],
    "🐟 魚的習性（浮標判讀、個性招式、巨物；所有釣點、只有手動釣魚）",
    ["habit_move_max", "🐟 一場最多出招幾次", 0, 10], ["drag_react_ms", "🐢 慢慢拖走的魚反應時間 +毫秒", 0, 10000],
    ["giant_bp", "🐋 巨物機率（萬分比）", 0, 10000], ["giant_bottom_bp", "🐋 底釣巨物機率（萬分比）", 0, 10000],
    ["giant_price_pct", "🐋 巨物售價（正常售價 %）", 100, 1000], ["giant_pulls", "🐋 巨物多拉幾下", 0, 20],
    ["giant_dodges", "🐋 巨物多竄幾次", 0, 10],
    "📜 漁會委託",
    ["quest_deliver_pct", "交魚委託的收購價 %（150 = 賣價的 1.5 倍）", 100, 500],
    "🔧 漁船保養",
    ["service_every", "每出航幾次要保養一次（外海、深海一起算；0 = 不用保養）", 0, 1000],
    "👥 組隊出航（出航券用「調整背包」發：ticket_offshore、ticket_abyss、ticket_legend）",
    ["party_max_crew", "最多幾個人（含船長）", 1, 10], ["party_recruit_minutes", "招募幾分鐘沒出發就解散", 1, 1440],
    ["party_grace_minutes", "回航後最多再等幾分鐘就結算", 0, 60], ["party_share_pct", "船員賣魚分給船長的 %", 0, 100], ["party_share_low_pct", "船長可以改選的低分成 %", 0, 100],
    ["hold_base", "📦 魚艙基礎容量", 1, 10000], ["hold_step", "📦 魚艙每級多幾格", 0, 10000],
    ["party_result_days", "結算畫面保留幾天", 1, 90],
    "🌠 傳說海域（只能組隊，每人每天 1 次；魚影的稀有度在上面）",
    ["legend_fee", "出航費", 0, 1000000000], ["legend_max_crew", "最多幾個人（含船長）", 1, 10],
    ["legend_crew_level", "船員的農場等級（船長看漁船 Lv.6 的等級）", 1, 100],
    ["legend_pulls", "多拉幾下", 0, 10], ["legend_dodges", "多幾次竄動", 0, 5],
    ["legend_storm_bp", "暴風天傳說魚影（萬分比）", 0, 10000], ["legend_combo", "🔮 共鳴幾格換史詩以上的魚影（0 = 關掉）", 0, 100],
    ["keel_qty", "🌠 星海方舟要的星海龍骨", 0, 999], ["keel_bp", "🌠 龍骨掉落（深海、傳說海域，萬分比）", 0, 10000],
    ["keel_pity", "🌠 龍骨保底（條）", 1, 10000], ["keel_per_day", "🌠 龍骨每人每天最多幾個", 0, 1000],
    "🌀 深海的魚群動向（跟著換釣法；海岸、外海的在上面）",
    ["abyss_school_minutes", "幾分鐘換一次地方", 1, 1440], ["abyss_match_rare_bp", "跟對：稀有 +（萬分比）", 0, 10000],
    ["abyss_match_epic_bp", "跟對：史詩 +（萬分比）", 0, 10000], ["abyss_match_wait_pct", "跟對：上鉤等待 −%", 0, 80],
    ["abyss_miss_wait_pct", "沒跟對：上鉤等待 +%", 0, 500], ["school_skills", "跟對時拉扯能用幾次絕招（海岸、外海、深海；0 = 沒有）", 0, 5],
    "🎯 釣法與 🌊 潮汐（潮汐只有海岸）",
    ["method_layer_weight", "🎈 浮釣上層魚／⚓ 底釣底層魚權重 ×", 1, 20], ["method_predator_weight", "🎣 路亞掠食魚權重 ×", 1, 20],
    ["lure_other_pct", "🎣 路亞非掠食魚權重 %", 0, 100], ["lure_pulls", "🎣 路亞多拉幾下", 0, 10],
    ["bottom_wait_pct", "⚓ 底釣上鉤等待 +%", 0, 200], ["lure_wait_pct", "🎣 路亞上鉤等待 −%", 0, 80],
    ["tide_weight", "🌊 漲潮魚／退潮魚權重 ×", 1, 20], ["tide_rare_bp", "🌊 漲潮稀有 +（萬分比）", 0, 5000],
    ["tide_epic_bp", "🌊 漲潮史詩 +（萬分比）", 0, 5000], ["tide_wait_pct", "🏖️ 退潮上鉤等待 −%", 0, 80],
  ];

  function boatCard() {
    const c = featureKey("fishing_boat").current;
    const lists = BOAT_LISTS.map(([key, label, min, max, count, hint]) => {
      const input = textInput((c[key] || []).join(", "), 200, hint);
      input.classList.add("reason-input");
      return { key, label, min, max, count, input };
    });
    const fields = BOAT_FIELDS.filter((f) => typeof f !== "string");
    const inputs = fields.map(([key, , low, high]) => numInput(null, c[key], low, high));
    const groups = [];
    let n = 0;
    for (const f of BOAT_FIELDS) {
      if (typeof f === "string") { groups.push([f, []]); continue; }
      groups[groups.length - 1][1].push(labeled(f[1], inputs[n]));
      n += 1;
    }
    const body = el("div", {}, [
      el("p", { className: "muted small", text: "小溪的稀有度用「釣魚設定」。稀有度每一列合計要是 10000。改設定不影響進行中的釣魚與已經出發的出航（暴風天、海上傳說魚的難度在拋竿時決定）。道具的次數、時間在玩家按「使用」時決定；冰鮮箱、三叉鉤在拋竿時決定。" }),
      ...lists.map((l) => el("div", { className: "controls" }, [labeled(l.label, l.input)])),
      ...groups.flatMap(([head, items]) => [el("h4", { text: head }), el("div", { className: "controls" }, items)]),
    ]);
    return featureCard("fishing_boat", "釣魚中心的「🚤 漁船」：海岸、出航到外海、深海與傳說海域、連竿與品相", body, () => {
      const value = {};
      lists.forEach((l) => { value[l.key] = listIn(l.input, `${l.label}（要 ${l.count} 個）`, l.min, l.max, l.count, l.count); });
      fields.forEach(([key, label, low, high], i) => { value[key] = intIn(inputs[i], label, low, high); });
      return [value, [
        ...lists.map((l) => diffRow(l.label, listText(c[l.key]), listText(value[l.key]))),
        ...fields.map(([key, label]) => diffRow(label, fmtNum(c[key]), fmtNum(value[key]))),
      ].filter(Boolean)];
    });
  }

  function dailyPriceCard() {
    const k = featureKey("daily_price");
    const c = k.current;
    const codes = [...new Set([...Object.keys(k.defaults.free || {}), ...Object.keys(c.free || {}), "fish_feed"])];
    const step = numInput(null, c.step_pct, 0, 1000);
    const cap = numInput(null, c.max_pct, 100, 10000);
    const rows = codes.map((code) => {
      const on = el("input");
      on.type = "checkbox";
      on.checked = Object.prototype.hasOwnProperty.call(c.free || {}, code);
      const free = numInput(null, (c.free || {})[code] ?? (k.defaults.free || {})[code] ?? 10, 0, 100000);
      const open = el("input");
      open.type = "checkbox";
      open.checked = (c.uncapped || []).includes(code);
      return { code, on, free, open };
    });
    const body = el("div", {}, [
      el("div", { className: "controls" }, [labeled("超過後每多買 1 個加原價的 %", step), labeled("單價最多是原價的 %", cap)]),
      el("div", { className: "table-wrap" }, [el("table", {}, [
        el("thead", {}, [el("tr", {}, ["道具", "加價", "每天用原價的數量", "單價沒有上限"].map((t) => el("th", { text: t })))]),
        el("tbody", {}, rows.map((r) => el("tr", {}, [td(itemName(r.code)), el("td", {}, [r.on]), el("td", {}, [r.free]), el("td", {}, [r.open])]))),
      ])]),
      el("p", { className: "muted small", text: "每座農場每天（台灣時間 00:00 歸零）在道具商店買超過免加價數量後，單價逐個提高。例如原價 500、前 5 個原價、每個 +10%：第 6 個 550、第 7 個 600。" }),
    ]);
    return featureCard("daily_price", "道具商店消耗品的當天逐次加價（金幣回收）", body, () => {
      const value = { step_pct: intIn(step, "每多買 1 個加價", 0, 1000), max_pct: intIn(cap, "單價上限", 100, 10000), free: {},
        uncapped: rows.filter((r) => r.open.checked).map((r) => r.code) };
      const openText = (list) => (list || []).map(itemName).join("、") || "（沒有）";
      rows.forEach((r) => { if (r.on.checked) value.free[r.code] = intIn(r.free, `${itemName(r.code)}每天用原價的數量`, 0, 100000); });
      const freeText = (m) => Object.entries(m || {}).map(([code, n]) => `${itemName(code)} ${fmtNum(n)}`).join("、") || "（不加價）";
      return [value, [
        diffRow("每多買 1 個加價", `${c.step_pct}%`, `${value.step_pct}%`),
        diffRow("單價上限", `${c.max_pct}%`, `${value.max_pct}%`),
        diffRow("每天用原價的數量", freeText(c.free), freeText(value.free)),
        diffRow("單價沒有上限的道具", openText(c.uncapped), openText(value.uncapped)),
      ].filter(Boolean)];
    });
  }

  // ----- 群組小鎮（Go 版新增，2026-11-29）-----
  const TOWN_FIELDS = [
    ["min_level", "農場幾級以上才能捐", 1, 100], ["min_donation", "一次最少捐多少", 1, 1000000000],
    ["daily_cap", "每天手動捐款上限（0 = 不限）", 0, 1000000000000], ["growth_pct", "建造費每級倍率（%）", 100, 500],
    ["min_build", "Lv.1 最低建造費", 1, 1000000000], ["min_upkeep_pct", "最低維護費（最低建造費的 %）", 0, 1000], ["upkeep_scale_pct", "維護費倍率（%，套在全部維護費上）", 0, 1000],
    ["run_days", "每次續約運轉幾天", 1, 60], ["fund_weeks", "共用維護基金最多存幾次（所有建築維護費合計）", 1, 52],
    ["stall_days", "連續停工幾天降一級", 1, 365], ["lock_days", "升級目標鎖定幾天", 1, 365],
    ["gold_per_point", "捐多少金幣得 1 點建設點", 1, 1000000000], ["point_value", "1 點建設點換價值多少金幣的道具", 1, 1000000000],
    ["rank_bonus_1", "繁榮榜第 1 名建設點加碼（%）", 0, 1000], ["rank_bonus_2", "第 2 名加碼（%）", 0, 1000],
    ["rank_bonus_3", "第 3 名加碼（%）", 0, 1000],
    ["seedlab_cross_pct", "種子實驗室：雜交成功率加成（育苗加成的 %）", 0, 200],
    ["seedlab_time_per_level", "種子實驗室：每級縮短研究時間（%）", 0, 8],
    ["seedlab_three_pct", "種子實驗室：3 顆以上的機率加成（2 顆加成的 %）", 0, 100],
    ["seedlab_four_pct", "種子實驗室：4 顆的機率（2 顆加成的 %）", 0, 100],
    ["vote_needed", "暫停／恢復建築需要幾票", 1, 25],
    ["vote_hours", "暫停／恢復的投票有效幾小時", 1, 720],
  ];
  const TOWN_BUILDINGS = [
    ["market", "🏪 市集", "售價 %", 200], ["windmill", "🌬️ 風車", "生長時間 -%", 75],
    ["lab", "🔬 研究所", "品質萬分比", 3000], ["shrine", "⛩️ 豐收祭壇", "突變萬分比", 3000],
    ["seedlab", "🧪 種子實驗室", "育苗 2 顆以上機率萬分比", 5000],
  ];
  // 建設點商店的限定商品（2026-12-26）：[設定鍵, 名稱, 上限, 幾個數值]
  const TOWN_LISTS = [
    ["special_points", "限量道具的點數（🛟 保險扣、🪝 三叉鉤、🌟 幸運浮標、🧩 藏寶圖碎片、🗺️ 海圖；0 = 不賣）", 1000000, 5],
    ["special_weekly", "限量道具每人每週最多換幾個（順序相同；0 = 不賣）", 1000, 5],
    ["souvenir_points", "小鎮收藏的點數（🏘️ 名牌小鎮居民、🎖️ 稱號小鎮功臣、👑 稱號榮譽鎮長；0 = 不賣）", 1000000, 3],
  ];
  function townCard() {
    const c = featureKey("town").current;
    const check = (on) => { const x = el("input"); x.type = "checkbox"; x.checked = !!on; return x; };
    const enabled = check(c.enabled), anonymous = check(c.anonymous);
    const redeem = textInput((c.redeem_items || []).join(", "), 500, "道具代碼，逗號分隔，例如 fertilizer, earthworm, hourglass");
    redeem.classList.add("reason-input");
    const redeemNames = (list) => (list || []).map((x) => itemName(x)).join("、");
    const inputs = TOWN_FIELDS.map(([key, , low, high]) => numInput(null, c[key], low, high));
    const lists = TOWN_LISTS.map(([key]) => textInput((c[key] || []).join(", "), 200, "例如 3, 3, 5"));
    const rows = TOWN_BUILDINGS.map(([code, name, unit, max]) => {
      const effects = textInput((c[code + "_effects"] || []).join(", "), 200, "10 級，例如 3, 5, 7, 8, 9, 10, 11, 12, 13, 14");
      effects.classList.add("reason-input");
      return {
        code, name, unit, max, effects,
        open: code === "lab" || code === "shrine" || code === "seedlab" ? check(c["open_" + code]) : null,
        bp: numInput(null, c[code + "_build_bp"], 1, 1000000),
        upkeep: numInput(null, c[code + "_upkeep_pct"], 0, 1000),
        maxTotal: numInput(null, c[code + "_max_total"] || 0, 0, 1000000000000),
      };
    });
    const body = el("div", {}, [
      el("div", { className: "controls" }, [labeled("開放群組小鎮", enabled), labeled("繁榮榜匿名顯示其他群組", anonymous)]),
      el("div", { className: "controls" }, [labeled("建設點商店的道具（顯示順序）", redeem)]),
      el("p", { className: "muted small", text: `目前：${redeemNames(c.redeem_items)}。只能放消耗型道具（化肥 fertilizer、蚯蚓 earthworm、加速沙漏 hourglass、雨衣稻草人 storm_guard、灑水器 sprinkler、魚飼料 fish_feed、巡查券 patrol_ticket 等），最多 25 種、不能重複；1 份換多少依「1 點建設點換價值多少金幣的道具」和道具目前的商店價計算。` }),
      el("div", { className: "controls" }, TOWN_LISTS.map(([, label], i) => labeled(label, lists[i]))),
      el("div", { className: "controls" }, TOWN_FIELDS.map(([, label], i) => labeled(label, inputs[i]))),
      ...rows.map((r) => el("div", { className: "controls" }, [
        el("b", { text: r.name + " " }),
        ...(r.open ? [labeled("開放", r.open)] : []),
        labeled(`每級加成（${r.unit}，10 級）`, r.effects),
        labeled("建造費率（B 的萬分比）", r.bp),
        labeled("維護比例（加成收入的 %）", r.upkeep),
        labeled("建造費合計上限（0 = 不限）", r.maxTotal),
      ])),
      el("p", { className: "muted small", text: "B＝群組成員昨天的平均收入（淨賺金幣，負的算 0；每天更新，2026-12-21 起建造費看 B）；S＝群組上週作物銷售額與最近 28 天週平均取大的（每週一結算，維護費看 S）。建造費（升到 Lv.n）＝max(最低建造費 × 倍率^(n−1), B × 建造費率 × 倍率^(n−1))，預設費率 9441 時 Lv.1～10 合計約 B × 107；維護費（每次續約）＝max(最低建造費 × 倍率^(n−1) × 最低維護費 %, S × 維護比例 × 該級加成) × 維護費倍率。所有建築共用一份維護基金（上限＝所有蓋好的建築維護費合計 × 最多存幾次），每棟到期時各自扣自己的維護費。建造費合計上限：依 B 算出的 Lv.1～10 建造費合計超過時，各級按比例壓低（種子實驗室預設 1,000 萬）。種子實驗室的加成是育苗得到 2 顆以上的機率（3 顆以上、4 顆依設定的 %），另外附帶雜交成功率（育苗加成 × 設定的 %）與研究時間（每級 −設定的 %）。關閉時加成消失、背景結算（續約、自動捐款、降級）也暫停。研究所、豐收祭壇、種子實驗室可以個別關閉。" }),
    ]);
    return featureCard("town", "🏘️ 群組小鎮", body, () => {
      const value = { enabled: enabled.checked ? 1 : 0, anonymous: anonymous.checked ? 1 : 0 };
      value.redeem_items = redeem.value.split(/[,，、\s]+/).map((x) => x.trim()).filter(Boolean);
      if (!value.redeem_items.length) throw new Error("建設點商店至少要有 1 種道具。");
      TOWN_FIELDS.forEach(([key, label, low, high], i) => { value[key] = intIn(inputs[i], label, low, high); });
      TOWN_LISTS.forEach(([key, label, high, n], i) => { value[key] = listIn(lists[i], label, 0, high, n, n); });
      rows.forEach((r) => {
        value[r.code + "_effects"] = listIn(r.effects, `${r.name}每級加成`, 1, r.max, 10, 10);
        value[r.code + "_build_bp"] = intIn(r.bp, `${r.name}建造費率`, 1, 1000000);
        value[r.code + "_upkeep_pct"] = intIn(r.upkeep, `${r.name}維護比例`, 0, 1000);
        value[r.code + "_max_total"] = intIn(r.maxTotal, `${r.name}建造費合計上限`, 0, 1000000000000);
        if (r.open) value["open_" + r.code] = r.open.checked ? 1 : 0;
      });
      const flag = (v) => (v ? "是" : "否");
      return [value, [
        diffRow("開放群組小鎮", flag(c.enabled), flag(value.enabled)),
        diffRow("繁榮榜匿名", flag(c.anonymous), flag(value.anonymous)),
        diffRow("建設點商店的道具", redeemNames(c.redeem_items), redeemNames(value.redeem_items)),
        ...TOWN_FIELDS.map(([key, label]) => diffRow(label, fmtNum(c[key]), fmtNum(value[key]))),
        ...TOWN_LISTS.map(([key, label]) => diffRow(label, listText(c[key]), listText(value[key]))),
        ...rows.flatMap((r) => [
          diffRow(`${r.name}每級加成`, listText(c[r.code + "_effects"]), listText(value[r.code + "_effects"])),
          diffRow(`${r.name}建造費率`, fmtNum(c[r.code + "_build_bp"]), fmtNum(value[r.code + "_build_bp"])),
          diffRow(`${r.name}維護比例`, fmtNum(c[r.code + "_upkeep_pct"]), fmtNum(value[r.code + "_upkeep_pct"])),
          diffRow(`${r.name}建造費合計上限`, fmtNum(c[r.code + "_max_total"] || 0), fmtNum(value[r.code + "_max_total"])),
          ...(r.open ? [diffRow(`${r.name}開放`, flag(c["open_" + r.code]), flag(value["open_" + r.code]))] : []),
        ]),
      ].filter(Boolean)];
    });
  }

  // ----- 新鮮收成（Go 版新增，2026-12-04）-----
  function freshnessCard() {
    const c = featureKey("freshness").current;
    const flag = (v) => (v ? "是" : "否");
    const check = (on) => { const x = el("input"); x.type = "checkbox"; x.checked = !!on; return x; };
    const enabled = check(c.enabled);
    const win = numInput(null, c.window_minutes, 1, 1440);
    const pct = numInput(null, c.upgrade_pct, 0, 100);
    const minGrow = numInput(null, c.min_grow_minutes, 0, 10080);
    const body = el("div", {}, [
      el("div", { className: "controls" }, [
        labeled("開放新鮮收成", enabled),
        el("label", { className: "inline", text: "新鮮期（成熟後幾分鐘） " }, [win]),
        el("label", { className: "inline", text: "品質提升一級機率 % " }, [pct]),
        el("label", { className: "inline", text: "作物基本生長時間至少幾分鐘 " }, [minGrow]),
      ]),
      el("p", { className: "muted small", text: "只有玩家手動收成（單格、一鍵收成、收成並重種）才算；自動收割機、偷菜不算。和刺蝟分開擲骰，兩個都中可以升兩級。" }),
    ]);
    return featureCard("freshness", "作物成熟後一段時間內手動收成，有機率品質提升一級", body, () => {
      const value = { enabled: enabled.checked ? 1 : 0, window_minutes: intIn(win, "新鮮期", 1, 1440),
        upgrade_pct: intIn(pct, "品質提升機率", 0, 100), min_grow_minutes: intIn(minGrow, "最短生長時間", 0, 10080) };
      return [value, [
        diffRow("開放新鮮收成", flag(c.enabled), flag(value.enabled)),
        diffRow("新鮮期（分鐘）", String(c.window_minutes), String(value.window_minutes)),
        diffRow("品質提升機率", `${c.upgrade_pct}%`, `${value.upgrade_pct}%`),
        diffRow("最短生長時間（分鐘）", String(c.min_grow_minutes), String(value.min_grow_minutes)),
      ].filter(Boolean)];
    });
  }

  // ----- 回歸禮包（Go 版新增，2026-12-04）-----
  function comebackCard() {
    const c = featureKey("comeback").current;
    const flag = (v) => (v ? "是" : "否");
    const check = (on) => { const x = el("input"); x.type = "checkbox"; x.checked = !!on; return x; };
    const enabled = check(c.enabled), refund = check(c.refund_withered);
    const minLevel = numInput(null, c.min_level, 1, 100);
    const minDays = numInput(null, c.min_farm_days, 0, 3650);
    const minCheckins = numInput(null, c.min_checkins, 0, 3650);
    const cooldown = numInput(null, c.cooldown_days, 1, 3650);
    const trackWindow = numInput(null, c.track_window_days, 1, 60);
    const jsonArea = (value) => {
      const x = el("textarea");
      x.value = JSON.stringify(value, null, 1);
      x.rows = 10;
      x.classList.add("reason-input");
      return x;
    };
    const tiers = jsonArea(c.tiers), track = jsonArea(c.track);
    const parseJSON = (area, label) => {
      try { return JSON.parse(area.value); } catch (e) { throw fieldError(`${label}不是正確的 JSON。`, area); }
    };
    const body = el("div", {}, [
      el("div", { className: "controls" }, [labeled("開放回歸禮包", enabled), labeled("乾枯作物退種子", refund)]),
      el("div", { className: "controls" }, [
        el("label", { className: "inline", text: "農場等級門檻 " }, [minLevel]),
        el("label", { className: "inline", text: "農場至少建立幾天 " }, [minDays]),
        el("label", { className: "inline", text: "累計簽到至少幾天 " }, [minCheckins]),
        el("label", { className: "inline", text: "兩次禮包至少間隔幾天 " }, [cooldown]),
        el("label", { className: "inline", text: "7 日禮期限（天） " }, [trackWindow]),
      ]),
      el("p", { className: "muted small", text: "禮包（tiers）：days 離開幾天、gold 固定金幣、gold_per_level 每一農場等級加的金幣、items 道具 {代碼: 數量}、fragments 藏寶圖碎片、rare_seeds 琥珀瓜與月光花種子各幾顆、boost_hours 灑水器＋雨衣稻草人效果、treat_hours 寵物零食效果、sachet_hours 幸運香包效果（小時）、badge 1 = 第一次送名牌「🕊️ 歸來者」。7 日禮（track）每一格的欄位相同（沒有 days、gold_per_level）。" }),
      labeled("禮包（JSON）", tiers),
      labeled("回歸 7 日禮（JSON）", track),
    ]);
    return featureCard("comeback", "很久沒上線的玩家回來時送禮包，之後每天再領一格回歸 7 日禮", body, () => {
      const value = { enabled: enabled.checked ? 1 : 0, refund_withered: refund.checked ? 1 : 0,
        min_level: intIn(minLevel, "農場等級門檻", 1, 100), min_farm_days: intIn(minDays, "農場建立天數", 0, 3650),
        min_checkins: intIn(minCheckins, "累計簽到天數", 0, 3650), cooldown_days: intIn(cooldown, "間隔天數", 1, 3650),
        track_window_days: intIn(trackWindow, "7 日禮期限", 1, 60),
        tiers: parseJSON(tiers, "禮包"), track: parseJSON(track, "回歸 7 日禮") };
      return [value, [
        diffRow("開放回歸禮包", flag(c.enabled), flag(value.enabled)),
        diffRow("乾枯作物退種子", flag(c.refund_withered), flag(value.refund_withered)),
        diffRow("農場等級門檻", String(c.min_level), String(value.min_level)),
        diffRow("農場至少建立幾天", String(c.min_farm_days), String(value.min_farm_days)),
        diffRow("累計簽到至少幾天", String(c.min_checkins), String(value.min_checkins)),
        diffRow("兩次禮包至少間隔幾天", String(c.cooldown_days), String(value.cooldown_days)),
        diffRow("7 日禮期限", String(c.track_window_days), String(value.track_window_days)),
        diffRow("禮包內容", JSON.stringify(c.tiers), JSON.stringify(value.tiers)),
        diffRow("回歸 7 日禮內容", JSON.stringify(c.track), JSON.stringify(value.track)),
      ].filter(Boolean)];
    });
  }

  // ----- 只有開關與整數欄位的設定（Go 版新增，2026-12-04：週末釣魚大賽、參觀按讚、提醒私訊）-----
  // textFields（2026-12-10 動物競賽）：[key, 標籤, 提示文字, 最多幾個字]；格式由後端驗證
  // fields 裡的字串是分類標題（2026-12-10 動物競賽）
  function intFieldsCard(key, enabledLabel, desc, note, allFields, textFields = []) {
    const c = featureKey(key).current;
    const fields = allFields.filter((f) => typeof f !== "string");
    const flag = (v) => (v ? "是" : "否");
    const enabled = el("input");
    enabled.type = "checkbox";
    enabled.checked = !!c.enabled;
    const inputs = fields.map(([k, , lo, hi]) => numInput(null, c[k], lo, hi));
    const texts = textFields.map(([k, , hint, maxLen]) => {
      const x = el("input");
      x.type = "text";
      x.value = c[k] == null ? "" : String(c[k]);
      x.placeholder = hint;
      x.maxLength = maxLen;
      x.classList.add("reason-input");
      return x;
    });
    const groups = [[]];
    const heads = [];
    let n = 0;
    for (const f of allFields) {
      if (typeof f === "string") { heads.push(f); groups.push([]); continue; }
      groups[groups.length - 1].push(el("label", { className: "inline", text: f[1] + " " }, [inputs[n]]));
      n += 1;
    }
    const body = el("div", {}, [
      el("div", { className: "controls" }, [labeled(enabledLabel, enabled), ...groups[0]]),
      ...heads.flatMap((h, i) => [el("h4", { text: h }), el("div", { className: "controls" }, groups[i + 1])]),
      ...textFields.map(([, label], i) => labeled(label, texts[i])),
      el("p", { className: "muted small", text: note }),
    ]);
    return featureCard(key, desc, body, () => {
      // 卡片上沒有的欄位照目前的值送出（動物競賽的排程規則在「賽程」的表單，2026-12-10）
      const value = { ...featureKey(key).current, enabled: enabled.checked ? 1 : 0 };
      fields.forEach(([k, label, lo, hi], i) => { value[k] = intIn(inputs[i], label, lo, hi); });
      textFields.forEach(([k], i) => { value[k] = texts[i].value.trim(); });
      return [value, [diffRow(enabledLabel, flag(c.enabled), flag(value.enabled)),
        ...fields.map(([k, label]) => diffRow(label, String(c[k]), String(value[k]))),
        ...textFields.map(([k, label]) => diffRow(label, String(c[k] ?? "") || "（空）", value[k] || "（空）"))].filter(Boolean)];
    });
  }

  // 農業學院、商隊貿易（Go 版新增，2026-12-11）
  function academyCard() {
    return intFieldsCard("academy", "開放研究", "花金幣與山洞素材研究種植、畜牧、加工、釣魚、植物育種家五條路線",
      "關閉後不能開始新的研究，已經學會的效果和進行中的研究照常。第 n 級研究費 = 基本價 × 每級倍率的 (n-1) 次方，時間 n 小時（到上限為止）。" +
      "改效果的數值會立刻影響所有已經研究的玩家。萬分比：100 = 1%。",
      ["💰 研究費與時間",
        ["min_level", "開放等級", 1, 100], ["base_price", "研究費基本價", 1, 10000000], ["growth_pct", "每級價格倍率 %", 100, 200],
        ["hour_cap", "研究時間上限（小時）", 1, 168],
        "📈 每級的效果",
        ["plant_pct", "種植每級收成 +%", 0, 5], ["ranch_pct", "畜牧每級多 1 份的機率 %", 0, 3], ["craft_pct", "加工每級多 1 份的機率 %", 0, 3],
        ["fish_rare_bp", "釣魚每級稀有 +（萬分比）", 0, 100], ["fish_epic_bp", "釣魚每級史詩 +（萬分比）", 0, 50], ["fish_legendary_bp", "釣魚每級傳說 +（萬分比）", 0, 20],
        "🌾 種植的特效",
        ["order_pct", "產地信譽：NPC 訂單的金幣 +%", 0, 100], ["quality_bp", "品質提升（萬分比）", 0, 1000], ["find_pct", "田間拾寶機率 %", 0, 50],
        ["mutation_bp", "突變提升（萬分比）", 0, 1000], ["sell_pct", "產地直銷：作物售價 +%", 0, 50],
        "🐄 畜牧的特效",
        ["manure_pct", "天然堆肥機率 %", 0, 50], ["cycle_pct", "健康牧群：生產時間 -%", 0, 50], ["feed_pct", "省飼料：餵食費用 -%", 0, 50],
        ["treat_pct", "手作零食機率 %", 0, 50],
        "🏭 加工的特效",
        ["refund_pct", "精準下料機率 %", 0, 50], ["full_rolls", "滿載加工：多擲幾次", 0, 5], ["queue_plus", "擴大排程：多幾張", 0, 10],
        ["glass_per_day", "時間管理：每天送幾個沙漏", 0, 5],
        "🎣 釣魚的特效",
        ["bait_pct", "惜餌機率 %", 0, 50], ["bite_pct", "快速上鉤 %", 0, 50], ["fragment_bp", "水底尋寶：碎片 +（萬分比）", 0, 2000],
        ["basket_plus", "大魚簍：容量 +", 0, 500], ["twin_pct", "雙魚上鉤機率 %", 0, 50],
        "👑 大師技能（Lv.30）與農學博士",
        ["feast_days", "豐收祭冷卻（天）", 1, 60], ["feast_mult", "豐收祭倍數", 1, 5], ["barn_slots", "黃金畜舍：每座幾隻", 4, 8], ["craft_lines", "雙生產線：幾條線", 1, 2],
        ["tide_minutes", "大漁汛持續（分鐘）", 1, 240], ["tide_days", "大漁汛每幾天 1 次", 1, 30], ["angler_slip_pct", "真正的釣魚大師：脫鉤機率 %", 0, 100], ["doctor_mult", "農學博士：機率特效 ×", 1, 3],
        "🧬 植物育種家（種子實驗室；不受農學博士加倍，研究槽 +1 在 Lv.30）",
        ["breed_inherit_bp", "育種家每級收成取回 +（萬分比）", 0, 200], ["breed_time_pct", "快速育種：育苗、雜交、突變研究時間 -%", 0, 80],
        ["breed_fee_pct", "育苗補助：育苗費 -%", 0, 80], ["breed_cross_bp", "雜交專精：雜交成功率 +（萬分比）", 0, 5000],
        ["breed_clone_bp", "多產育苗：2 顆以上、3 顆以上機率各 +（萬分比）", 0, 5000], ["breed_mutate_bp", "突變專家：突變研究、育苗複製突變 +（萬分比）", 0, 5000],
        ["breed_slots", "育種大師：研究槽 +", 0, 3],
        "🪨 研究素材（格式：等級:素材數量、素材數量；例如 5:木材5、藥草3；10:木材10）"],
      [["materials_plant", "🌾 種植", "5:木材5、藥草3；10:…", 1000], ["materials_ranch", "🐄 畜牧", "5:木材5、藥草3；10:…", 1000],
        ["materials_craft", "🏭 加工", "5:木材5、藥草3；10:…", 1000], ["materials_fish", "🎣 釣魚", "5:木材5、藥草3；10:…", 1000],
        ["materials_breed", "🧬 植物育種家", "5:藥草5、樹脂3；10:…", 1000]]);
  }

  // 玩家市集與借花粉（Go 版新增，2026-12-18）
  function marketCard() {
    return intFieldsCard("market", "開放玩家市集與借花粉", "玩家開賣場賣作物、加工品、素材與特殊種子；開放種子讓同群組的玩家借花粉雜交",
      "關閉後不能開店、上架、購買、開放或借用花粉；已經上架的商品照常計時，賣家可以下架與取回。" +
      "最高價 = 參考價 × 倍率（特殊種子的參考價是作物基本售價）。每日上限以台灣時間計算。改數值立刻生效，不影響已經成交的紀錄。",
      ["🏪 賣場",
        ["open_gold", "開店費", 0, 100000000], ["base_slots", "Lv.1 的格數", 1, 25], ["slot_step", "每升一級增加幾格", 0, 5],
        ["upgrade_2", "升到 Lv.2", 0, 1000000000], ["upgrade_3", "升到 Lv.3", 0, 1000000000], ["upgrade_4", "升到 Lv.4", 0, 1000000000],
        ["upgrade_5", "升到 Lv.5", 0, 1000000000], ["upgrade_6", "升到 Lv.6", 0, 1000000000], ["upgrade_7", "升到 Lv.7", 0, 1000000000],
        ["title_gold", "改標題費用（每天 1 次）", 0, 1000000], ["stall_slots", "免費小攤位可以放幾件（0 = 關閉）", 0, 5],
        "📢 收購單",
        ["order_slots", "每人最多同時幾張（0 = 關閉）", 0, 10], ["order_hours", "收購單期限（小時）", 1, 720],
        "🏛️ 每日官方收購（會產生金幣；改了隔天生效）",
        ["official_count", "每天幾張（0 = 關閉）", 0, 6], ["official_value", "每張的總價", 100, 10000000],
        ["official_pct", "單價（參考價的 %）", 50, 300], ["official_share_pct", "每人最多交總數的 %", 1, 100],
        "🏷️ 上架與手續費",
        ["list_hours", "上架期限（小時）", 1, 720], ["list_fee_pct", "擺攤費（上架總價的 %）", 0, 50], ["list_fee_min", "擺攤費下限", 0, 1000000],
        ["list_fee_max", "擺攤費上限", 0, 100000000], ["trade_fee_pct", "成交手續費 %", 0, 50],
        "💰 價格",
        ["seed_price_x", "特殊種子最高價（作物基本售價 ×）", 1, 100], ["item_price_x", "其他商品最高價（參考價 ×）", 1, 100],
        ["suggest_low_pct", "建議售價下限（參考價 %）", 1, 1000], ["suggest_high_pct", "建議售價上限（參考價 %）", 1, 1000],
        "🛡️ 防止小號轉金幣",
        ["min_level", "雙方等級門檻", 1, 100], ["min_farm_days", "雙方農場至少建立幾天", 0, 365],
        ["buyer_day_cap", "每人每天買入總額", 0, 1000000000], ["pair_day_cap", "同一對玩家每天成交總額", 0, 1000000000],
        ["resale_hours", "買到的東西幾小時內不能再上架", 0, 720],
        "⛏️ 山洞素材參考價（沒有系統售價，用商隊換算）",
        ["ref_sawdust", "木屑", 1, 10000000], ["ref_wood", "木材", 1, 10000000], ["ref_stone", "石塊", 1, 10000000],
        ["ref_resin", "樹脂", 1, 10000000], ["ref_herb", "藥草", 1, 10000000], ["ref_copper_ore", "銅礦", 1, 10000000],
        ["ref_iron_ore", "鐵礦", 1, 10000000], ["ref_gear", "齒輪", 1, 10000000], ["ref_crystal", "水晶", 1, 10000000],
        ["ref_ancient_core", "古木核心", 1, 10000000], ["ref_machine_core", "機械核心", 1, 10000000],
        "🌸 借花粉（只在雙方共同加入的群組之間）",
        ["pollen_system_fee", "每次借用的固定手續費", 0, 1000000], ["pollen_fee_pct", "另外收謝禮的 %", 0, 100],
        ["pollen_fee_x", "謝禮上限（作物基本售價 ×）", 0, 100], ["pollen_open_max", "每人最多開放幾顆", 0, 25],
        ["pollen_per_seed_day", "每顆種子每天最多借出", 0, 100], ["pollen_per_borrow_day", "每人每天最多借用", 0, 100],
        ["pollen_pair_day", "同一對玩家每天最多", 0, 100]]);
  }

  function caravanCard() {
    return intFieldsCard("caravan", "開放出發", "用作物和加工品組商隊，去三個地方換素材與道具",
      "關閉後不能出發，已經出發的商隊照常領取。每一趟的結果在出發時就決定，改設定不影響已經出發的商隊。抽獎次數 = 1 + 貨物價值 ÷ 每次抽獎的價值。" +
      "獎勵只能填山洞素材、化肥、加速沙漏、幸運香包、寵物零食、藏寶圖碎片、特殊魚餌、深海誘餌、龍涎香餌。",
      ["🐫 商隊",
        ["min_level", "開放等級", 1, 100], ["slot_price", "第 2 支商隊的價格", 1, 1000000000], ["demand_pct", "本週需求的貨物價值 %", 100, 500],
        ["storm_pct", "暴風出發路程時間 +%", 0, 200], ["min_value_pct", "最低貨物價值（每次抽獎價值的 %）", 0, 100],
        "💰 路費與護衛",
        ["toll_min", "最低路費", 0, 1000000], ["toll_pct", "路費（貨物價值的 %）", 0, 100], ["guard_pct", "每一級護衛（貨物價值的 %）", 0, 50],
        "🦝 盜賊",
        ["rob_0", "沒有護衛的盜賊機率 %", 0, 100], ["rob_1", "1 級護衛的盜賊機率 %", 0, 100], ["rob_2", "2 級護衛的盜賊機率 %", 0, 100], ["rob_3", "3 級護衛的盜賊機率 %", 0, 100],
        ["loss_min", "被搶最少少掉 %", 0, 100], ["loss_max", "被搶最多少掉 %", 0, 100],
        "🛒 馬車",
        ["wagon_price", "馬車升級基本價", 1, 10000000], ["wagon_growth_pct", "馬車每級價格倍率 %", 100, 300], ["cap_base", "載貨量基本值", 1, 1000],
        ["cap_per_level", "馬車每級載貨量 +", 0, 1000],
        "🏜️ 沙漠綠洲",
        ["oasis_hours", "時間（小時）", 1, 168], ["oasis_level", "開放等級", 1, 100], ["oasis_unit", "每次抽獎的價值", 100, 10000000],
        "🏔️ 雪山小城",
        ["snow_hours", "時間（小時）", 1, 168], ["snow_level", "開放等級", 1, 100], ["snow_unit", "每次抽獎的價值", 100, 10000000],
        "⛵ 港口大城",
        ["port_hours", "時間（小時）", 1, 168], ["port_level", "開放等級", 1, 100], ["port_unit", "每次抽獎的價值", 100, 10000000],
        "🎁 獎勵（格式：名稱:權重:最少-最多，用；隔開；例如 樹脂:35:2-4；藥草:35:3-5）"],
      [["oasis_drops", "🏜️ 沙漠綠洲", "樹脂:35:2-4；藥草:35:3-5", 1000], ["snow_drops", "🏔️ 雪山小城", "鐵礦:40:2-4；齒輪:25:1-2", 1000],
        ["port_drops", "⛵ 港口大城", "水晶:45:2-3；古木核心:20:1-1", 1000]]);
  }

  // ----- 動物競賽（Go 版新增，2026-12-10；同日改成專屬分頁「動物競賽」）-----
  const RACE_STATUS = { entry: "報名中", betting: "下注中", racing: "比賽日", finished: "已結束", canceled: "已取消" };
  const RACE_STATUS_TONES = { entry: "info", betting: "info", racing: "good", finished: "muted", canceled: "bad" };
  const RACE_PHASE = { waiting: "等待開跑", live: "直播中", judging: "等待結算", settled: "已公布" };
  const RACE_BROADCAST = { no_channel: "未設定頻道", not_posted: "還沒發文", posted: "已發文", done: "直播結束" };
  const RACE_DISTANCES = { "": "隨機（報名截止時抽）", short: "短距離", mid: "中距離", long: "長距離" };
  const RACE_WEATHER = { sunny: "晴天", rainy: "雨天", cloudy: "陰天" };
  const race = { meets: [], stats: null, editing: null };

  // 設定卡片（放在「動物競賽」分頁，不在「新功能設定」）。字串項目是分類標題。
  function raceCard() {
    return intFieldsCard("race", "開放動物競賽", "養選手、報名比賽、押前三名；比賽在官方群組的頻道直播",
      "自動排程的時間規則在上面「賽程」的「📅 自動排程」表單。派彩相關的設定（抽成、保底倍數、權重、保底基金上限）會影響還沒公布的組別，" +
      "請在沒有比賽的期間調整。直播頻道 ID 留空 = 不直播（比賽照常結算）；Bot 在頻道需要「檢視頻道、傳送訊息、嵌入連結、附加檔案」權限。" +
      "邀請連結有填時，開跑前的提醒私訊會附上連結。萬分比：10000 = 100%。",
      ["🐾 選手",
        ["min_level", "開放等級", 1, 100], ["racer_price", "選手價格", 1, 10000000], ["rename_price", "改名費", 0, 1000000],
        ["potential_min", "潛力最低", 1, 200], ["potential_max", "潛力最高", 1, 200], ["potential_limit", "潛力上限（含傳承）", 1, 200],
        ["legacy_pct", "每隻退休選手讓下一隻潛力 +", 0, 50], ["legacy_max", "傳承加成上限", 0, 100],
        ["retire_races", "跑幾場退休", 1, 200], ["new_condition", "新選手初始狀態", 0, 100],
        "💪 訓練、狀態、裝備",
        ["train_base", "訓練基本費", 1, 1000000], ["train_growth_bp", "訓練費每點能力倍率（萬分比）", 0, 5000],
        ["train_free", "每天前幾次訓練原價", 0, 20], ["train_gain_min", "每次訓練最少 +", 1, 50], ["train_gain_max", "每次訓練最多 +", 1, 50],
        ["feed_gain", "每個作物加多少狀態", 1, 100], ["feed_max", "一次最多餵幾個", 1, 100], ["decay_per_day", "狀態每天下降", 0, 100],
        ["condition_low_pct", "狀態 0 時實力 %", 10, 100], ["condition_high_pct", "狀態 100 時實力 %", 100, 300],
        ["gear_price", "裝備價格", 1, 10000000], ["gear_uses", "裝備可用場數", 1, 50], ["gear_pct", "裝備加成 %", 0, 50],
        "🏁 比賽與勝率",
        ["entry_fee", "報名費", 0, 10000000], ["entry_fund_pct", "報名費進保底基金 %", 0, 100],
        ["heat_min", "每組最少（開賽門檻）", 2, 8], ["heat_max", "每組最多", 2, 11], ["npc_fill", "報名不夠時每組用 NPC 補到幾隻（0 = 不補）", 0, 11], ["style_pct", "跑法與距離相合加成 %", 0, 50],
        ["pony_sunny_pct", "小馬晴天加成 %", 0, 100], ["pig_long_pct", "賽豬長距離加成 %", 0, 100], ["duck_rainy_pct", "賽鴨雨天加成 %", 0, 100],
        ["floor_cap_bp", "保底勝率上限（萬分比）", 0, 5000], ["floor_ratio_pct", "保底勝率 = 平均勝率的 %", 0, 100],
        ["ticket_1", "第 1 名得訓練券", 0, 50], ["ticket_2", "第 2 名得訓練券", 0, 50], ["ticket_3", "第 3 名得訓練券", 0, 50],
        "🏆 名次獎金（依同組隻數：5 隻與 10 隻時的金額之間照比例算，例如預設 8 隻 = 72,000／44,000／22,000；記成「競賽獎勵」）",
        ["prize5_1", "5 隻時第 1 名", 0, 100000000], ["prize5_2", "5 隻時第 2 名", 0, 100000000], ["prize5_3", "5 隻時第 3 名", 0, 100000000],
        ["prize10_1", "10 隻時第 1 名", 0, 100000000], ["prize10_2", "10 隻時第 2 名", 0, 100000000], ["prize10_3", "10 隻時第 3 名", 0, 100000000],
        "💰 下注與派彩",
        ["bet_min", "最少押多少", 100, 1000000], ["bet_max_per_meet", "每人每期最多押多少", 100, 1000000000],
        ["cut_pct", "下注抽成 %", 1, 50], ["cut_burn_pct", "抽成裡銷毀的 %", 0, 100],
        ["min_mult_1", "第 1 名保底倍數 %", 101, 1000], ["min_mult_2", "第 2 名保底倍數 %", 101, 1000],
        ["min_mult_3", "第 3 名保底倍數 %", 101, 1000], ["weight_1", "第 1 名分紅權重", 1, 100],
        ["weight_2", "第 2 名分紅權重", 1, 100], ["weight_3", "第 3 名分紅權重", 1, 100],
        ["fund_cap", "保底基金上限", 0, 1000000000],
        "📺 官方頻道"],
      [["broadcast_channel_id", "官方直播頻道 ID", "留空 = 不直播（Discord 頻道的數字 ID）", 21],
        ["official_invite_url", "官方群組邀請連結", "留空 = 不顯示（https://discord.gg/…）", 100]]);
  }

  async function loadRace() {
    let stats, meets;
    try {
      [stats, meets] = await Promise.all([fetchJson("/api/monitor/race"), fetchJson("/api/monitor/race/meets")]);
    } catch (err) {
      showError(`動物競賽載入失敗：${err.message}`);
      return;
    }
    race.stats = stats;
    race.meets = meets;
    renderRaceStatus();
    renderRaceMeets();
    if (extra.admin.loggedIn) {
      if (!$("race-meet-form").firstChild) renderRaceForm();
      loadRaceSettings().then(() => { if (!$("race-auto").firstChild) renderRaceAuto(); });
    }
  }

  function renderRaceStatus() {
    const s = race.stats;
    const box = [
      infoLine([["狀態", s.enabled ? "開放中" : "暫停"], ["排程", s.auto_schedule ? "自動" : "只有自己排的期別"],
        ["保底基金", `${fmtNum(s.fund)} 金`], ["累計銷毀", `${fmtNum(s.burned_total)} 金`], ["現役選手", `${fmtNum(s.racers)} 隻`],
        ["直播頻道", s.broadcast_channel_set ? "已設定" : "未設定（不直播）"]]),
    ];
    if (s.meet_id) {
      box.push(el("h3", { text: `第 ${s.meet_id} 期：${RACE_STATUS[s.status] || s.status}` }));
      box.push(infoLine([["報名", `${fmtNum(s.entrants)} 隻`], ["下注", `${fmtNum(s.bettors)} 人`],
        ["距離", s.distance ? RACE_DISTANCES[s.distance] || s.distance : "報名截止時決定"],
        ["天氣", s.weather ? RACE_WEATHER[s.weather] || s.weather : "—"], ["開跑", fmtTime(s.race_at)]]));
      if ((s.heats || []).length) {
        box.push(plainTable(["組", "隻數", "開跑", "狀態", "獎池", "基金額度", "直播", "結果"], s.heats.map((h) => el("tr", {}, [
          td(String.fromCharCode(64 + h.heat_no)), td(h.entrants, "num"), td(fmtTime(h.start_at)), td(RACE_PHASE[h.phase] || h.phase),
          td(fmtNum(h.pool), "num"), td(fmtNum(h.fund_quota), "num"), td(RACE_BROADCAST[h.broadcast] || h.broadcast),
          td(h.phase === "settled" ? `押中 ${fmtNum(h.winners)} 人、派彩 ${fmtNum(h.paid)}、銷毀 ${fmtNum(h.burned)}、` +
            `從基金補 ${fmtNum(h.from_fund)}、進基金 ${fmtNum(h.to_fund)}` : "—"),
        ])), ""));
      }
    }
    if (extra.admin.loggedIn) box.push(raceFundForm());
    $("race-status").replaceChildren(...box);
  }

  function raceFundForm() {
    const input = numInput(null, race.stats.fund, 0, 1000000000);
    const save = smallButton("設定保底基金", async () => {
      const v = Number(input.value);
      if (!Number.isInteger(v) || v < 0) { toast("保底基金必須是 0 以上的整數。", "bad"); return; }
      const answer = await confirmDialog({
        title: "調整保底基金", diff: [["保底基金", fmtNum(race.stats.fund), fmtNum(v)]], confirmText: "確認調整",
        reason: { label: "原因（會寫進管理紀錄）", min: 1, max: 200 },
      });
      if (!answer.ok) return;
      try {
        await sendAdminRequest("PUT", "/api/admin/race/fund", { balance: v, reason: answer.reason });
        toast("已調整保底基金。", "good");
        loadRace();
      } catch (err) {
        toast(`調整失敗：${err.message}`, "bad");
      }
    }, "primary");
    return el("div", { className: "controls" }, [labeled("保底基金（不能超過設定的上限）", input), save]);
  }

  function renderRaceMeets() {
    const rows = race.meets.map((m) => {
      const ops = [];
      if (extra.admin.loggedIn && m.phase) ops.push(smallButton("修改", () => editRaceMeet(m)));
      if (extra.admin.loggedIn && m.cancelable) ops.push(smallButton("取消", () => cancelRaceMeet(m), "danger"));
      let status = RACE_STATUS[m.status] || m.status;
      if (m.status === "entry" && m.phase === "new") status = "已排定";
      if (m.status === "canceled") status += m.canceled_by ? `（${m.canceled_by}）` : "（報名不足）";
      const tr = el("tr", {}, [
        td(m.id, "num"), td(m.manual ? "自訂" : "自動"), el("td", {}, [badge(status, m.phase === "new" ? "neutral" : RACE_STATUS_TONES[m.status] || "muted")]),
        td(fmtTime(m.starts_at)), td(fmtTime(m.entry_close_at)), td(fmtTime(m.bet_close_at)), td(fmtTime(m.race_at)),
        td(m.distance ? RACE_DISTANCES[m.distance] : "隨機"), td(fmtNum(m.entrants), "num"), td(fmtNum(m.heats), "num"),
        td(m.bettors ? `${fmtNum(m.bettors)} 人／${fmtNum(m.bet_total)}` : "—", "num"), el("td", {}, ops),
      ]);
      if (race.editing && race.editing.id === m.id) tr.classList.add("selected");
      return tr;
    });
    replaceRows($("race-meet-rows"), rows, "還沒有任何一期", 12);
  }

  // ----- 自動排程的規則（2026-12-10 使用者要求「自動排程也可以編輯」）-----
  // 時間的算法和 Go 的 race.Config.Times／NextStart／NextAuto 相同（台灣時間 UTC+8，沒有日光節約）
  const RACE_DAY = 86400000, TAIPEI_OFFSET = 8 * 3600000;
  const raceMidnight = (t) => Math.floor((t + TAIPEI_OFFSET) / RACE_DAY) * RACE_DAY - TAIPEI_OFFSET;
  function raceTimes(r, start) {
    const raceAt = start + (r.cycle_days - 1) * RACE_DAY + r.race_hour * 3600000;
    return { start, entryClose: start + r.entry_close_hours * 3600000, betClose: raceAt - r.bet_close_minutes * 60000,
      raceAt, end: start + r.cycle_days * RACE_DAY };
  }
  function raceNextAuto(r, prevEnd, now) {
    const cycle = r.cycle_days * RACE_DAY;
    let start;
    if (!prevEnd) {
      start = raceMidnight(now);
    } else {
      start = prevEnd;
      if (raceMidnight(start) !== start) start = raceMidnight(start) + RACE_DAY;
      const behind = now - start;
      if (behind >= cycle) start += Math.floor(behind / cycle) * cycle;
    }
    let m = raceTimes(r, start);
    while (now >= m.entryClose) m = raceTimes(r, m.start + cycle);
    return m;
  }
  const RACE_WEEKDAY = "日一二三四五六";
  function raceDay(t) {
    const d = new Date(t + TAIPEI_OFFSET);
    const p = (n) => String(n).padStart(2, "0");
    return `${d.getUTCMonth() + 1}/${d.getUTCDate()}（${RACE_WEEKDAY[d.getUTCDay()]}）${p(d.getUTCHours())}:${p(d.getUTCMinutes())}`;
  }

  const RACE_AUTO_FIELDS = [
    ["plan_ahead", "預先排好幾期（含目前這一期）", 1, 10], ["cycle_days", "一期幾天", 1, 7],
    ["entry_close_hours", "開放報名後幾小時截止", 1, 160], ["race_hour", "最後一天幾點開跑（台灣時間）", 0, 23],
    ["bet_close_minutes", "開跑前幾分鐘停止下注", 5, 720], ["heat_gap_minutes", "各組間隔（分鐘）", 3, 60],
    ["tick_seconds", "直播每回合秒數", 5, 30],
  ];

  function renderRaceAuto() {
    const c = featureKey("race").current;
    const auto = el("input");
    auto.type = "checkbox";
    auto.checked = !!c.auto_schedule;
    const inputs = RACE_AUTO_FIELDS.map(([k, , lo, hi]) => numInput(null, c[k], lo, hi));
    const replan = el("input");
    replan.type = "checkbox";
    replan.checked = true;
    const preview = el("div", { className: "muted small" });
    const read = () => {
      const r = {};
      RACE_AUTO_FIELDS.forEach(([k], i) => { r[k] = Number(inputs[i].value); });
      return r;
    };
    // 會被重排的期別：還沒開放報名、不是管理員排的或改過的
    const replanned = () => race.meets.filter((m) => m.phase === "new" && !m.manual);
    const update = () => {
      const r = read();
      if (RACE_AUTO_FIELDS.some(([k, , lo, hi]) => !Number.isInteger(r[k]) || r[k] < lo || r[k] > hi)) {
        preview.replaceChildren(document.createTextNode("數值超出範圍。"));
        return;
      }
      const hh = (h) => `${String(h).padStart(2, "0")}:00`;
      const ec = r.entry_close_hours, raceMin = r.race_hour * 60 - r.bet_close_minutes;
      const lines = [`規則：每 ${r.cycle_days} 天一期，第 1 天 00:00 開放報名 → 第 ${Math.floor(ec / 24) + 1} 天 ${hh(ec % 24)} 報名截止 → ` +
        `第 ${r.cycle_days} 天 ${raceMin >= 0 ? `${String(Math.floor(raceMin / 60)).padStart(2, "0")}:${String(raceMin % 60).padStart(2, "0")}` : "（前一天）"} 停止下注、` +
        `${hh(r.race_hour)} 開跑。`];
      const skip = new Set(replanned().map((m) => m.id));
      let prevEnd = 0;
      for (const m of race.meets) {
        if (skip.has(m.id)) continue;
        prevEnd = Math.max(prevEnd, new Date(m.ends_at).getTime());
      }
      const pending = race.meets.filter((m) => ["entry", "betting", "racing"].includes(m.status) && !skip.has(m.id)).length;
      const n = Math.max(0, r.plan_ahead - pending);
      const now = Date.now();
      for (let i = 0; i < n; i += 1) {
        const m = raceNextAuto(r, prevEnd, now);
        lines.push(`・${raceDay(m.start)} 開放報名、${raceDay(m.entryClose)} 截止、${raceDay(m.raceAt)} 開跑`);
        prevEnd = m.end;
      }
      if (n === 0) lines.push("・目前排好的期別已經夠了，不會再開新的一期。");
      preview.replaceChildren(...lines.map((t) => el("div", { text: t })));
    };
    inputs.forEach((x) => x.addEventListener("input", update));
    const n = replanned().length;
    const save = smallButton("儲存排程規則", async () => {
      const r = read();
      for (const [k, label, lo, hi] of RACE_AUTO_FIELDS) {
        if (!Number.isInteger(r[k]) || r[k] < lo || r[k] > hi) { toast(`${label}要是 ${lo}～${hi} 的整數。`, "bad"); return; }
      }
      const cur = featureKey("race").current; // 數值設定卡片可能剛儲存過，用最新的設定
      const value = { ...cur, ...r, auto_schedule: auto.checked ? 1 : 0 };
      const diff = [diffRow("自動排程", cur.auto_schedule ? "開" : "關", value.auto_schedule ? "開" : "關"),
        ...RACE_AUTO_FIELDS.map(([k, label]) => diffRow(label, String(cur[k]), String(value[k])))].filter(Boolean);
      const doReplan = replan.checked && n > 0;
      if (!diff.length && !doReplan) { toast("排程規則沒有變更。", "bad"); return; }
      const answer = await confirmDialog({
        title: "儲存自動排程規則", diff,
        message: doReplan ? `另外會把還沒開放報名的 ${n} 期自動期別照新規則重排時間（管理員排的或改過的期別不動）。`
          : "已經排好的期別不變；之後新開的期別照新規則。",
        confirmText: "確認儲存", reason: { label: "原因（選填，會寫進管理紀錄）", min: 0, max: 200 },
      });
      if (!answer.ok) return;
      try {
        if (diff.length) await sendAdminRequest("PUT", "/api/admin/feature-settings/race", value);
        if (doReplan) {
          const v = await sendAdminRequest("POST", "/api/admin/race/meets/replan", { reason: answer.reason || "" });
          toast(`已儲存排程規則，重排了 ${v.replanned} 期。`, "good");
        } else {
          toast("已儲存排程規則。", "good");
        }
      } catch (err) {
        toast(`儲存失敗：${err.message}`, "bad");
        return;
      }
      await refreshFeatureCard("race", "排程規則已儲存。");
      $("race-auto").replaceChildren();
      loadRace();
    }, "primary");
    update();
    $("race-auto").replaceChildren(el("div", { className: "subpanel" }, [
      el("h3", { text: "📅 自動排程" }),
      el("div", { className: "controls" }, [
        el("label", { className: "check" }, [auto, document.createTextNode(" 開啟自動排程（關閉時只有自己排的期別，已經排好的期別照舊）")])]),
      el("div", { className: "controls" }, RACE_AUTO_FIELDS.map(([, label], i) => labeled(label, inputs[i]))),
      preview,
      el("div", { className: "controls" }, [
        el("label", { className: "check" }, [replan, document.createTextNode(
          n ? ` 同時把還沒開放報名的 ${n} 期自動期別照新規則重排` : " 同時重排還沒開放報名的自動期別（目前沒有）")]),
        save]),
      el("p", { className: "muted small", text: "自動排程會讓「還沒結束的期別」保持「預先排好幾期」，新的一期接在最晚結束的那一期之後。" +
        "排好的期別在上面的賽程表可以個別修改或取消；取消預先排好的一期等於跳過那個時段。改過時間的期別會標成「自訂」，重排時不會動。" +
        "排程規則儲存後，進行中的期別照舊。" }),
    ]));
  }

  // 排一期／修改：預設值照目前的自動排程設定（報名到明天、後天晚上開跑）
  function renderRaceForm() {
    const datetime = () => { const x = el("input"); x.type = "datetime-local"; return x; };
    const start = datetime(), entry = datetime(), betClose = datetime(), raceAt = datetime();
    const startNow = el("input");
    startNow.type = "checkbox";
    const gap = numInput(null, 5, 3, 60), tick = numInput(null, 10, 5, 30);
    const dist = selectEl(null, Object.entries(RACE_DISTANCES), "");
    const title = el("h3");
    const hint = el("p", { className: "muted small" });
    const submit = el("button", { className: "primary" });
    submit.type = "button";
    const stop = smallButton("放棄修改", () => { race.editing = null; reset(); renderRaceMeets(); });
    const syncStart = () => { start.disabled = startNow.checked; };
    startNow.addEventListener("change", syncStart);

    const reset = () => {
      const now = new Date();
      const day = (n, h) => { const d = new Date(now); d.setDate(d.getDate() + n); d.setHours(h, 0, 0, 0); return d; };
      startNow.checked = true;
      start.value = localInput(now);
      entry.value = localInput(day(1, 12));
      betClose.value = localInput(day(2, 20));
      raceAt.value = localInput(day(2, 21));
      gap.value = "5"; tick.value = "10"; dist.value = "";
      [start, startNow, entry, dist].forEach((x) => { x.disabled = false; });
      syncStart();
      title.textContent = "➕ 排一期";
      submit.textContent = "排定";
      stop.hidden = true;
      hint.textContent = "勾「現在開放報名」時立刻可以報名；也可以指定以後的時間，到時間才會出現在玩家的面板。" +
        "報名截止到停止下注至少 10 分鐘；各組依序開跑，間隔要夠一組直播播完（入場 60 秒＋19 回合 × 每回合秒數＋30 秒）。";
    };
    race.fillForm = (m) => {
      startNow.checked = false;
      start.value = localInput(new Date(m.starts_at));
      entry.value = localInput(new Date(m.entry_close_at));
      betClose.value = localInput(new Date(m.bet_close_at));
      raceAt.value = localInput(new Date(m.race_at));
      gap.value = String(m.heat_gap_minutes); tick.value = String(m.tick_seconds); dist.value = m.distance || "";
      syncStart();
      start.disabled = startNow.disabled = m.phase !== "new";
      entry.disabled = dist.disabled = m.phase === "betting";
      title.textContent = `✏️ 修改第 ${m.id} 期`;
      submit.textContent = "儲存修改";
      stop.hidden = false;
      hint.textContent = m.phase === "betting"
        ? "已分組：只能改停止下注、開跑時間與直播節奏，各組的開跑時間會跟著改。"
        : m.phase === "entry" ? "報名中：開放報名的時間不能改，其他都可以改。" : "還沒開放報名：所有時間都可以改。";
    };

    submit.addEventListener("click", async () => {
      const m = race.editing;
      const iso = (x, label) => {
        if (!x.value) throw new Error(`請填寫${label}。`);
        return isoFromLocal(x.value);
      };
      let body;
      try {
        body = {
          starts_at: startNow.checked ? null : iso(start, "開放報名時間"),
          entry_close_at: iso(entry, "報名截止"), bet_close_at: iso(betClose, "停止下注"), race_at: iso(raceAt, "開跑時間"),
          heat_gap_minutes: intIn(gap, "各組間隔", 3, 60), tick_seconds: intIn(tick, "每回合秒數", 5, 30), distance: dist.value,
        };
      } catch (err) {
        toast(err.message, "bad");
        return;
      }
      const show = (v) => (v ? fmtTime(v) : "現在");
      const diff = [["開放報名", m ? fmtTime(m.starts_at) : "—", show(body.starts_at)],
        ["報名截止", m ? fmtTime(m.entry_close_at) : "—", fmtTime(body.entry_close_at)],
        ["停止下注", m ? fmtTime(m.bet_close_at) : "—", fmtTime(body.bet_close_at)],
        ["開跑", m ? fmtTime(m.race_at) : "—", fmtTime(body.race_at)],
        ["各組間隔", m ? `${m.heat_gap_minutes} 分` : "—", `${body.heat_gap_minutes} 分`],
        ["每回合", m ? `${m.tick_seconds} 秒` : "—", `${body.tick_seconds} 秒`],
        ["距離", m ? RACE_DISTANCES[m.distance || ""] : "—", RACE_DISTANCES[body.distance]]];
      const answer = await confirmDialog({
        title: m ? `修改第 ${m.id} 期` : "排一期動物競賽", diff: m ? diff.filter(([, a, b]) => a !== b) : diff,
        confirmText: m ? "確認修改" : "確認排定", reason: { label: "原因（選填，會寫進管理紀錄）", min: 0, max: 200 },
      });
      if (!answer.ok) return;
      body.reason = answer.reason || "";
      try {
        if (m) {
          await sendAdminRequest("PUT", `/api/admin/race/meets/${encodeURIComponent(m.id)}`, body);
          toast(`已修改第 ${m.id} 期。`, "good");
        } else {
          const v = await sendAdminRequest("POST", "/api/admin/race/meets", body);
          toast(`已排定第 ${v.id} 期。`, "good");
        }
        race.editing = null;
        reset();
        loadRace();
      } catch (err) {
        toast(`${m ? "修改" : "排期"}失敗：${err.message}`, "bad");
      }
    });

    reset();
    $("race-meet-form").replaceChildren(el("div", { className: "subpanel" }, [
      title,
      el("div", { className: "controls" }, [
        el("label", { className: "check" }, [startNow, document.createTextNode(" 現在開放報名")]),
        labeled("開放報名", start), labeled("報名截止", entry), labeled("停止下注", betClose), labeled("開跑", raceAt)]),
      el("div", { className: "controls" }, [labeled("各組間隔（分鐘）", gap), labeled("直播每回合秒數", tick), labeled("距離", dist), submit, stop]),
      hint,
    ]));
  }

  function editRaceMeet(m) {
    if (!race.fillForm) renderRaceForm();
    race.editing = m;
    race.fillForm(m);
    renderRaceMeets();
    $("race-meet-form").scrollIntoView({ block: "center", behavior: "smooth" });
  }

  async function cancelRaceMeet(m) {
    const answer = await confirmDialog({
      title: `取消第 ${m.id} 期`,
      message: `報名費（${fmtNum(m.entrants)} 隻）與下注（${fmtNum(m.bettors)} 人、${fmtNum(m.bet_total)} 金）會全額退回，` +
        "已經用掉的裝備場數還原；取消後無法恢復。",
      confirmText: "確認取消", danger: true,
      reason: { label: "取消原因（必填，會寫進管理紀錄）", min: 1, max: 200 },
    });
    if (!answer.ok) return;
    try {
      await sendAdminRequest("POST", `/api/admin/race/meets/${encodeURIComponent(m.id)}/cancel`, { reason: answer.reason });
      toast(`已取消第 ${m.id} 期，報名費與下注已退回。`, "good");
      if (race.editing && race.editing.id === m.id) { race.editing = null; $("race-meet-form").replaceChildren(); }
      loadRace();
    } catch (err) {
      toast(`取消失敗：${err.message}`, "bad");
    }
  }

  // 設定卡片只在第一次進入分頁（或儲存後）建立，自動更新不會蓋掉正在編輯的內容
  async function loadRaceSettings() {
    if ($("race-settings").querySelector("[data-feature-key]")) return;
    try {
      if (!features.data) features.data = await sendAdminRequest("GET", "/api/admin/feature-settings");
      const card = raceCard();
      card.open = true;
      $("race-settings").replaceChildren(card);
    } catch (err) {
      $("race-settings").replaceChildren(el("p", { className: "is-error", text: `數值設定載入失敗：${err.message}` }));
    }
  }

  function fishcupCard() {
    return intFieldsCard("fishcup", "開放週末釣魚大賽", "每週六、日自動舉辦，全伺服器一起比指定魚種手動釣到的最重一條（2027-01-02 那一場起，之前是各伺服器自己比）",
      "指定魚種每週由程式決定（普通或稀有、不需要特定魚餌、沒有時段限制、整個週末都在季節內）。每週一背景結算，獎金與出航券記成「競賽獎勵」。" +
      "一場最多發出：冠亞季軍獎金合計＋參加人數 × 參加獎金幣（海岸週 ×2、外海週 ×4；出航券不乘）。",
      [["prize_1", "冠軍獎金", 0, 1000000], ["prize_2", "亞軍獎金", 0, 1000000], ["prize_3", "季軍獎金", 0, 1000000],
        ["legend_1", "冠軍 🎫 傳說海域出航券", 0, 20], ["legend_2", "亞軍 🎫 傳說海域出航券", 0, 20], ["legend_3", "季軍 🎫 傳說海域出航券", 0, 20],
        ["abyss_1", "冠軍 🎫 深海出航券", 0, 20], ["abyss_2", "亞軍 🎫 深海出航券", 0, 20], ["abyss_3", "季軍 🎫 深海出航券", 0, 20],
        ["offshore_1", "冠軍 🎫 外海出航券", 0, 20], ["offshore_2", "亞軍 🎫 外海出航券", 0, 20], ["offshore_3", "季軍 🎫 外海出航券", 0, 20],
        ["min_participants", "頒發前三名的最低人數", 1, 100], ["participation_gold", "參加獎金幣", 0, 10000],
        ["fragments", "參加獎藏寶圖碎片", 0, 5], ["max_groups", "每輪最多結算幾場", 1, 5000]]);
  }

  function visitCard() {
    return intFieldsCard("visit", "開放參觀按讚", "參觀同伺服器玩家的完整農場、按讚，每週人氣王名牌",
      "被讚的人只加人氣、不給金幣（避免開小號互刷）。按讚的金幣記成「參觀按讚」，不算淨賺金幣。按讚明細保留 35 天。",
      [["min_level", "按讚的最低農場等級", 1, 100], ["min_days", "農場建立滿幾天才能按讚", 0, 365],
        ["likes_per_day", "每天最多按讚幾次", 1, 50], ["like_gold", "每次按讚得到的金幣", 0, 1000],
        ["king_min_likers", "人氣王最少要幾人按讚", 1, 100]]);
  }

  function reminderCard() {
    const card = reminderSettingsCard();
    // 目前狀態（唯讀統計；卡片重建時重新讀取）
    const stats = el("p", { className: "muted small", text: "提醒統計載入中…" });
    card.querySelector("summary").nextElementSibling.after(stats);
    fetchJson("/api/monitor/reminders").then((s) => {
      stats.textContent = `目前狀態：開啟中 ${fmtNum(s.enabled)} 人（暫停 ${fmtNum(s.paused)}、送信失敗等待重試 ${fmtNum(s.failing)}）・` +
        `今天送出 ${fmtNum(s.sent_today)} 則・最近 7 天收到私訊 ${fmtNum(s.sent_week)} 人・已到檢查時間還沒處理 ${fmtNum(s.due)} 座農場・` +
        `自動關閉：對方關閉私訊 ${fmtNum(s.dm_closed)} 人、連續送信失敗 ${fmtNum(s.dm_failed)} 人`;
    }).catch((err) => {
      stats.textContent = `提醒統計載入失敗：${err.message}`;
      stats.classList.add("is-error");
    });
    return card;
  }

  function reminderSettingsCard() {
    return intFieldsCard("reminder", "開放提醒私訊", "作物成熟、快乾枯、探險回來等事件時私訊玩家（玩家自己開啟）",
      "關閉時 Bot 不再檢查、也不送私訊（玩家的設定保留）。Discord 會監控大量發私訊的 Bot，送信速度與每人每天上限請保守設定。",
      [["batch_size", "每批幾座農場", 50, 2000], ["max_per_round", "每分鐘最多檢查幾座農場", 50, 50000],
        ["max_interval_minutes", "同一座農場最久多久檢查一次（分鐘）", 5, 240], ["min_gap_minutes", "兩則私訊最短間隔（分鐘）", 0, 1440],
        ["daily_max", "每人每天最多幾則", 1, 50], ["online_minutes", "幾分鐘內有上線就不提醒", 0, 120],
        ["rate_per_sec", "全 Bot 每秒最多送幾則", 1, 40]]);
  }

  function stewCard() {
    return intFieldsCard("stew_pot", "開放大鍋菜", "群組小鎮的「🍲 大鍋菜」：同伺服器的人一起放食材，煮好後各盛一碗得到增益",
      "份量依伺服器活躍人數決定（人數 × 每人食材價值，平均分 4 格），開鍋時就固定。調整增益會馬上影響已經吃過的人；調整其他設定從下一鍋開始。",
      [["min_level", "農場等級門檻", 1, 100], ["per_player", "每位活躍玩家的食材價值", 1, 1000000], ["min_players", "至少算幾人", 1, 100],
        ["max_players", "最多算幾人", 1, 100], ["player_cap", "每人每鍋最多放的價值", 1, 1000000], ["relax_days", "開鍋滿幾天後不再限制每人份量", 1, 365],
        ["special_pct", "今日特選的份量倍率（%）", 100, 1000],
        "🥣 盛一碗",
        ["bowl_value", "放多少價值可以盛一碗", 1, 1000000], ["bowl_value_novice", "新手的門檻", 1, 1000000], ["novice_level", "農場幾級以下算新手", 0, 100],
        ["eat_hours", "煮好後幾小時內可以盛", 1, 168],
        "✨ 增益",
        ["buff_hours", "持續幾小時", 1, 48], ["harvest_pct", "🥗 田園鍋：每格多收 1 個的機率（%）", 0, 100], ["explore_rolls", "🥘 山珍鍋：探險多抽幾份", 0, 10],
        ["craft_cut_pct", "🍛 奶油燉菜：加工時間 −%", 0, 90], ["bite_pct", "🍲 海鮮鍋：上鉤等待 −%", 0, 80]]);
  }

  function blackMarketCard() {
    return intFieldsCard("black_market", "開放黑市商人與賄賂嚮導", "⛰️ 山洞的「🕶️ 黑市商人」與出發前的「🤝 賄賂嚮導」：都只收假幣",
      "價格的單位是假幣，價格或每週上限設成 0 就不賣；每週上限在台灣時間週一 00:00 重置。稀有素材每週輪流是鐵礦、齒輪、水晶（全服相同），" +
      "可以上架市集、賣給官方收購，每週上限調高前請先考慮。1 個假幣可以換多少金幣在「山洞冒險」的卡片調整。",
      [["piece_cost", "🧩 藏寶圖碎片：價格", 0, 10000], ["piece_weekly", "每人每週上限", 0, 1000],
        ["amber_cost", "🍈 琥珀瓜種子：價格", 0, 10000], ["amber_weekly", "每人每週上限", 0, 1000],
        ["moon_cost", "🌙 月光花種子：價格", 0, 10000], ["moon_weekly", "每人每週上限", 0, 1000],
        ["material_cost", "💎 稀有素材：價格", 0, 10000], ["material_weekly", "每人每週上限", 0, 1000],
        "🏅 黑市收藏（每人 1 次）",
        ["badge_cost", "🕶️ 名牌黑市熟客：價格", 0, 10000], ["title_cost", "🎩 稱號黑市大亨：價格", 0, 10000],
        "🤝 賄賂嚮導",
        ["guide_cost", "一趟要幾個假幣（0 = 關閉）", 0, 10000], ["guide_rolls", "多抽幾份獎勵", 0, 10]]);
  }

  const FEATURE_CARDS = [["checkin", checkinCard], ["pets", petsCard], ["special_shop", specialShopCard],
    ["achievements", achievementsCard], ["exploration", explorationCard], ["mushroom", mushroomCard],
    ["seedlab", seedlabCard], ["autofish", autofishCard], ["hourglass", hourglassCard], ["aid", aidCard],
    ["expansion", expansionCard], ["upgrades", upgradesCard], ["cosmetics", cosmeticsCard], ["reputation", reputationCard],
    ["auction", auctionCard],
    ["fish_pond", pondCard], ["fishing_boat", boatCard], ["daily_price", dailyPriceCard], ["town", townCard], ["freshness", freshnessCard], ["comeback", comebackCard],
    ["fishcup", fishcupCard], ["visit", visitCard], ["stew_pot", stewCard], ["reminder", reminderCard], ["academy", academyCard], ["caravan", caravanCard], ["market", marketCard], ["race", raceCard],
    ["black_market", blackMarketCard]];

  // 新功能設定依分類排列，上方有搜尋、「只看已自訂」與全部展開／收合（2026-12-18：二十幾張卡片排成一長串不好找）
  const FEATURE_GROUPS = [
    ["🌱 種植與培育", ["seedlab", "mushroom", "hourglass", "freshness", "academy"]],
    ["💰 經濟、商店與交易", ["daily_price", "special_shop", "upgrades", "expansion", "cosmetics", "auction", "market", "caravan", "black_market"]],
    ["🎣 探險與釣魚", ["exploration", "autofish", "fish_pond", "fishing_boat", "fishcup"]],
    ["👥 群組與互動", ["town", "stew_pot", "aid", "reputation", "visit"]],
    ["🎁 獎勵與回流", ["checkin", "achievements", "pets", "comeback", "reminder"]],
  ];

  function renderFeatureSettings() {
    const builders = new Map(FEATURE_CARDS.filter(([k]) => !FEATURE_ELSEWHERE.has(k)));
    const groups = FEATURE_GROUPS.map(([name, keys]) => [name, keys.filter((k) => builders.has(k))]);
    const placed = new Set(groups.flatMap(([, keys]) => keys));
    const rest = [...builders.keys()].filter((k) => !placed.has(k));
    if (rest.length) groups.push(["📦 其他", rest]);
    const search = el("input", { className: "fs-search" });
    search.type = "search";
    search.placeholder = "搜尋設定，例如：維護費、擺攤、育苗";
    search.maxLength = 40;
    search.setAttribute("aria-label", "搜尋設定");
    const onlyCustom = el("input");
    onlyCustom.type = "checkbox";
    const jump = groups.map(([name], i) => {
      const a = el("a", { className: "fs-jump", text: name });
      a.href = `#fs-group-${i}`;
      a.addEventListener("click", (e) => { e.preventDefault(); $(`fs-group-${i}`).scrollIntoView({ block: "start", behavior: "smooth" }); });
      return a;
    });
    const setAll = (open) => $("fs-body").querySelectorAll(".feature-card:not([hidden])").forEach((c) => { c.open = open; });
    const toolbar = el("div", { className: "fs-toolbar" }, [
      el("div", { className: "controls" }, [search, labeled("只看已自訂", onlyCustom),
        smallButton("全部展開", () => setAll(true)), smallButton("全部收合", () => setAll(false))]),
      el("nav", { className: "fs-jumps" }, jump),
      el("p", { className: "muted small fs-count", text: "" }),
    ]);
    const sections = groups.map(([name, keys], i) => {
      const sec = el("section", { className: "fs-group" }, [
        el("h3", { className: "fs-group-title", text: `${name}（${keys.length}）` }),
        ...keys.map((k) => builders.get(k)()),
      ]);
      sec.id = `fs-group-${i}`;
      return sec;
    });
    $("fs-body").replaceChildren(toolbar, ...sections,
      el("p", { className: "muted small", text: "動物競賽的設定在「動物競賽」分頁。" }));
    features.filter = () => {
      const words = search.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
      let shown = 0;
      $("fs-body").querySelectorAll(".feature-card").forEach((card) => {
        const k = featureKey(card.dataset.featureKey);
        const text = `${card.textContent} ${card.dataset.featureKey}`; // 標題、說明與欄位名稱都比對
        const ok = words.every((w) => text.toLowerCase().includes(w)) && (!onlyCustom.checked || (k && !k.is_default));
        card.hidden = !ok;
        if (ok) shown += 1;
        if (ok && words.length) card.open = true;
      });
      $("fs-body").querySelectorAll(".fs-group").forEach((g) => { g.hidden = !g.querySelector(".feature-card:not([hidden])"); });
      toolbar.querySelector(".fs-count").textContent = words.length || onlyCustom.checked ? `符合 ${shown} 張設定卡。` : "";
    };
    search.addEventListener("input", () => features.filter());
    onlyCustom.addEventListener("change", () => features.filter());
  }

  // 儲存／還原後重新讀取設定：該區塊與其他沒有未儲存修改的區塊都更新（保留展開狀態），有未儲存修改的區塊不受影響
  async function refreshFeatureCard(key, message) {
    try {
      features.data = await sendAdminRequest("GET", "/api/admin/feature-settings");
    } catch (err) {
      featureNote(featureCardEl(key), `已送出，但重新載入設定失敗：${err.message}`, "bad");
      return;
    }
    const old = featureCardEl(key);
    const entry = FEATURE_CARDS.find(([k]) => k === key);
    if (!old || !entry) { renderFeatureSettings(); return; }
    // 儲存的那張一定重建；其他沒有未儲存修改的卡片也換成最新設定（例如別的管理員剛改過），
    // 有未儲存修改的卡片保留使用者正在編輯的內容，只提示不是最新設定。展開狀態都保留。
    for (const [k, build] of FEATURE_CARDS) {
      const card = featureCardEl(k);
      if (!card) continue;
      if (k !== key && card.classList.contains("dirty")) {
        featureNote(card, "這張卡有未儲存的修改，畫面上不是最新設定；儲存或按「重新載入」後會更新。", "");
        continue;
      }
      const fresh = build();
      fresh.open = card.open;
      card.replaceWith(fresh);
      if (features.activeCard === card) features.activeCard = fresh;
      if (k === key) featureNote(fresh, message, "good");
    }
    if (features.filter) features.filter();
  }

  async function loadFeatureSettings(force = false) {
    if (!extra.admin.loggedIn) return;
    // 表單只在進入分頁或按「重新載入」時建立，自動更新不會蓋掉正在編輯的內容
    // （「動物競賽」分頁可能已經先讀過設定，這時還要建立這一頁的表單）
    if (features.data && !force && $("fs-body").querySelector("[data-feature-key]")) return;
    try {
      features.data = await sendAdminRequest("GET", "/api/admin/feature-settings");
      renderFeatureSettings();
    } catch (err) {
      $("fs-body").replaceChildren(el("p", { className: "is-error", text: `新功能設定載入失敗：${err.message}` }));
    }
  }

  // ----- 玩家調整：新功能（溫室、寵物、稱號、簽到、成就、圖鑑、每週特賣） -----
  function progressBlocks(f, p) {
    const sub = (title, children) => el("div", { className: "subpanel" }, [el("h3", { text: title }), ...children]);
    const table = (heads, rows, emptyText) => el("div", { className: "table-wrap" }, [el("table", {}, [
      el("thead", {}, [el("tr", {}, heads.map((t) => el("th", { text: t })))]),
      el("tbody", {}, rows.length ? rows : [emptyRow(emptyText, heads.length)]),
    ])]);

    // 溫室與寵物
    const gh = numInput(null, p.greenhouse.level, 0, p.greenhouse.max);
    const ghSave = smallButton("設定溫室等級", async () => {
      if (!checkField(gh)) { gh.focus(); return; }
      const n = Number(gh.value);
      if (n === p.greenhouse.level) { setNote("pa-note", "溫室等級沒有變更。", "bad"); return; }
      if (await confirmPlayerChange(`調整 ${f.player_name} 的溫室`, [["溫室等級", String(p.greenhouse.level), String(n)]])) {
        playerAction("PUT", "/greenhouse", { level: n }, "溫室等級已更新。");
      }
    }, "primary");
    const petControls = p.pets.map((pet) => {
      const levelText = (lv) => (lv === null ? "沒有" : `Lv${lv}`);
      const options = [["", "沒有（移除）"], ...Array.from({ length: pet.max + 1 }, (_, i) => [String(i), `Lv${i}`])];
      const sel = selectEl(null, options, pet.level === null ? "" : String(Math.min(pet.level, pet.max)));
      const save = smallButton(`設定${pet.name}`, async () => {
        const level = sel.value === "" ? null : Number(sel.value);
        if (level === pet.level) { setNote("pa-note", `${pet.name}沒有變更。`, "bad"); return; }
        if (await confirmPlayerChange(`調整 ${f.player_name} 的${pet.name}`, [[pet.name, levelText(pet.level), levelText(level)]],
          level === null ? "移除後不退費，並寫入管理員調整紀錄。" : null, level === null)) {
          playerAction("PUT", `/pets/${pet.code}`, { level }, `${pet.name}已更新。`);
        }
      }, "primary");
      return el("label", { className: "inline", text: `${pet.emoji} ${pet.name}（目前 ${levelText(pet.level)}${pet.level !== null ? `，+${pet.pct}%` : ""}） ` }, [sel, save]);
    });
    const ghBox = sub("溫室與寵物", [
      el("div", { className: "controls" }, [el("label", { className: "inline", text: `溫室等級（0–${p.greenhouse.max}，目前 -${p.greenhouse.pct}% 生長時間） ` }, [gh]), ghSave]),
      el("div", { className: "controls" }, petControls),
    ]);

    // 稱號
    const titleRows = p.titles.owned.map((t) => el("tr", {}, [
      td(t.title), td(t.source), td(fmtTime(t.obtained_at)),
      td(p.titles.current === t.title ? "顯示中" : "—"),
      actionsTd([
        smallButton("設為顯示", async () => {
          if (await confirmPlayerChange(`設定 ${f.player_name} 顯示的稱號`, [["顯示稱號", p.titles.current || "無", t.title]])) {
            playerAction("PUT", "/title", { title: t.title }, "顯示稱號已更新。");
          }
        }),
        smallButton("移除", async () => {
          if (await confirmPlayerChange(`移除 ${f.player_name} 的稱號`, [["稱號", t.title, "（移除）"]], "移除後玩家要重新取得才會再擁有（成就稱號不會因此重發）。", true)) {
            playerAction("POST", "/titles/revoke", { title: t.title }, `已移除稱號「${t.title}」。`);
          }
        }, "danger"),
      ]),
    ]));
    const newTitle = textInput("", 20, "輸入或選擇稱號");
    const listId = "pa-title-options";
    newTitle.setAttribute("list", listId);
    const datalist = el("datalist", {}, p.titles.known.map((t) => { const o = el("option"); o.value = t; return o; }));
    datalist.id = listId;
    const grant = smallButton("給予稱號", async () => {
      const t = newTitle.value.trim();
      if (!t) { setNote("pa-note", "請輸入稱號。", "bad"); newTitle.focus(); return; }
      if (await confirmPlayerChange(`給予 ${f.player_name} 稱號`, [["稱號", "—", t]])) {
        playerAction("POST", "/titles", { title: t }, `已給予稱號「${t}」。`);
      }
    }, "primary");
    const hide = smallButton("不顯示稱號", async () => {
      if (!p.titles.current) { setNote("pa-note", "玩家目前沒有顯示稱號。", "bad"); return; }
      if (await confirmPlayerChange(`取消 ${f.player_name} 顯示的稱號`, [["顯示稱號", p.titles.current, "無"]])) {
        playerAction("PUT", "/title", { title: null }, "已取消顯示稱號。");
      }
    });
    const titleBox = sub(`稱號（顯示中：${p.titles.current || "無"}）`, [
      table(["稱號", "來源", "取得時間", "狀態", ""], titleRows, "沒有稱號"),
      el("div", { className: "controls" }, [newTitle, datalist, grant, hide]),
    ]);

    // 每日簽到與每週特賣
    const c = p.checkin;
    const streak = numInput(null, Math.max(1, c.streak || 1), 1, 10000);
    const setStreak = smallButton("設定連續天數", async () => {
      if (!checkField(streak)) { streak.focus(); return; }
      const n = Number(streak.value);
      const how = c.last_day && c.last_day >= c.today ? "直接改今天的簽到紀錄" : (c.streak ? "直接改昨天的簽到紀錄" : "補登一筆昨天的簽到（不發獎），玩家今天簽到就會接續");
      if (await confirmPlayerChange(`設定 ${f.player_name} 的連續簽到`, [["連續天數", String(c.streak), String(n)]], `${how}。`)) {
        playerAction("PUT", "/checkin", { streak: n }, "連續簽到天數已更新。");
      }
    }, "primary");
    const weeklyRows = p.weekly.purchases.map((x) => el("tr", {}, [td(x.name), td(fmtNum(x.quantity), "num")]));
    const resetWeekly = smallButton("重設本週購買量", async () => {
      if (!p.weekly.purchases.length) { setNote("pa-note", "玩家本週沒有買過特賣商品。", "bad"); return; }
      if (await confirmPlayerChange(`重設 ${f.player_name} 的本週特賣購買量`, p.weekly.purchases.map((x) => [x.name, fmtNum(x.quantity), "0"]), "玩家可以重新買到本週的限購數量。")) {
        playerAction("DELETE", "/weekly-purchases", null, "本週特賣購買量已重設。");
      }
    }, "danger");
    const checkinBox = sub("每日簽到與每週特賣", [
      el("p", { className: "muted small", text: `${c.checked_today ? "今天已簽到" : "今天還沒簽到"}｜最近簽到：${c.last_day || "從未"}｜目前連續 ${c.streak} 天｜下一次獎勵：${c.next_reward_text}` }),
      el("div", { className: "controls" }, [el("label", { className: "inline", text: "連續天數 " }, [streak]), setStreak]),
      el("p", { className: "muted small", text: "斷簽時（例如 Bot 停機）可以補回：最近一次簽到是今天或昨天就直接修改，否則補登一筆昨天的簽到（不發獎）。" }),
      el("h4", { text: `本週特賣購買量（${p.weekly.week_start} 起）` }),
      table(["商品", "已購買"], weeklyRows, "本週沒有購買"),
      el("div", { className: "controls" }, [resetWeekly]),
    ]);

    // 成就
    const STATES = { claimed: ["已領取", "good"], ready: ["可領取", "info"], progress: ["進行中", "muted"] };
    const achRows = p.achievements.map((a) => {
      const [label, tone] = STATES[a.state] || [a.state, "muted"];
      const button = a.state === "claimed"
        ? smallButton("重設為未領取", async () => {
          if (await confirmPlayerChange(`重設 ${f.player_name} 的成就`, [[a.name, "已領取", "未領取"]], "玩家達成條件後可以再領一次獎勵；已給的稱號不會收回。", true)) {
            playerAction("PUT", `/achievements/${encodeURIComponent(a.code)}`, { claimed: false }, `成就「${a.name}」已重設。`);
          }
        }, "danger")
        : smallButton("標記已領取", async () => {
          if (await confirmPlayerChange(`標記 ${f.player_name} 的成就`, [[a.name, label, "已領取（不發獎）"]])) {
            playerAction("PUT", `/achievements/${encodeURIComponent(a.code)}`, { claimed: true }, `成就「${a.name}」已標記為已領取。`);
          }
        });
      return el("tr", {}, [td(`${a.emoji} ${a.name}`), td(`${fmtNum(a.value)} / ${fmtNum(a.target)} ${a.unit}`), statusTd(label, tone), td(a.reward_text, "wrap"), actionsTd([button])]);
    });
    const done = p.achievements.filter((a) => a.state === "claimed").length;
    const achBox = sub(`成就（已領取 ${done}/${p.achievements.length}）`, [
      table(["成就", "進度", "狀態", "獎勵", ""], achRows, "沒有成就"),
    ]);

    // 圖鑑
    const codexParts = p.codex.map((cat) => {
      if (!cat.editable) {
        return el("p", { className: "muted small", text: `${cat.name}：${cat.discovered}/${cat.total}（來自魚簍紀錄，不能在這裡調整）` });
      }
      const rows = cat.entries.map((e) => {
        const qty = numInput(null, e.quantity, 0, 1000000000000);
        qty.classList.add("wide-num");
        const qual = selectEl(null, p.quality_names.map((n, i) => [String(i), n]), String(e.best_quality));
        const save = smallButton("儲存", async () => {
          if (!checkField(qty)) { qty.focus(); return; }
          const n = Number(qty.value);
          const qn = Number(qual.value);
          if (n === e.quantity && (n === 0 || qn === e.best_quality)) { setNote("pa-note", `${e.name}沒有變更。`, "bad"); return; }
          const fmt = (q, b) => (q ? `${fmtNum(q)}（${p.quality_names[b]}）` : "未取得");
          if (await confirmPlayerChange(`調整 ${f.player_name} 的圖鑑`, [[e.name, fmt(e.quantity, e.best_quality), fmt(n, qn)]], "會影響圖鑑與以圖鑑計算的成就進度。")) {
            playerAction("PUT", `/codex/${encodeURIComponent(e.code)}`, { quantity: n, best_quality: qn }, `圖鑑「${e.name}」已更新。`);
          }
        });
        return el("tr", {}, [td(e.name), statusTd(e.got ? "已取得" : "未取得", e.got ? "good" : "muted"), el("td", {}, [qty]), el("td", {}, [qual]), actionsTd([save])]);
      });
      return el("details", {}, [
        el("summary", { text: `${cat.name}：${cat.discovered}/${cat.total}` }),
        table(["項目", "狀態", "累計數量", "最高品質", ""], rows, "沒有項目"),
      ]);
    });
    const codexBox = sub("圖鑑", [
      ...codexParts,
      el("p", { className: "muted small", text: "數量設為 0 = 改回未取得。圖鑑也會影響「收成作物」「圖鑑完成度」等成就的進度。" }),
    ]);
    return [ghBox, titleBox, checkinBox, achBox, codexBox];
  }

  // ---------- 自動更新：只更新目前分頁；使用者操作中暫停，避免下拉選單、輸入與按鈕被重建 ----------
  const EDIT_PAUSE_MS = 20000;
  let lastInteraction = 0;
  // ---------- 📊 釣魚經濟（2026-12-21 釣魚深化第 10 批）：ECharts，第一次打開這頁才載入程式庫 ----------
  const fishEco = { days: 14, charts: {}, lib: null, at: 0 };

  function loadEcharts() {
    if (window.echarts) return Promise.resolve(window.echarts);
    if (!fishEco.lib) {
      fishEco.lib = new Promise((resolve, reject) => {
        const s = document.createElement("script");
        s.src = "/static/vendor/echarts.min.js"; // 放在自己的網站（CSP 只允許同網域的程式）
        s.onload = () => resolve(window.echarts);
        s.onerror = () => { fishEco.lib = null; reject(new Error("圖表程式庫載入失敗")); };
        document.head.appendChild(s);
      });
    }
    return fishEco.lib;
  }

  function fishEcoNote(text) {
    $("fisheco-note").textContent = text;
    $("fisheco-note").hidden = !text;
    $("fisheco-body").hidden = Boolean(text);
  }

  async function loadFishEconomy(force = true) {
    if (!extra.admin.loggedIn) {
      fishEcoNote("請先從右上角登入管理員帳號");
      fishEco.at = 0;
      return;
    }
    // 自動更新（資料有變就會觸發）最多 1 分鐘查一次：這個查詢會掃好幾天的交易紀錄
    if (!force && Date.now() - fishEco.at < 60_000) return;
    fishEco.at = Date.now();
    let d, echarts;
    try {
      [d, echarts] = await Promise.all([sendAdminRequest("GET", `/api/admin/fishing-economy?days=${fishEco.days}`), loadEcharts()]);
    } catch (err) {
      fishEcoNote(`釣魚經濟載入失敗：${err.message}`);
      return;
    }
    fishEcoNote("");
    renderFishEconomy(d, echarts);
  }

  function renderFishEconomy(d, echarts) {
    $("fe-today").textContent = fmtNum(d.today_sales);
    $("fe-today-sub").textContent = `上週同一天 ${fmtNum(d.last_week_sales)}`;
    const pct = d.change_pct;
    $("fe-change").textContent = pct == null ? "—" : `${pct >= 0 ? "+" : ""}${pct.toFixed(1)}%`;
    $("fe-change-sub").textContent = pct == null ? "上週同一天沒有賣魚紀錄" : pct >= 0 ? "比上週多" : "比上週少";
    const css = getComputedStyle(document.documentElement);
    const v = (name) => css.getPropertyValue(name).trim();
    const text = v("--text-secondary"), grid = v("--grid");
    const palette = [v("--series-1"), v("--series-2"), v("--info"), v("--gold"), v("--critical"), v("--soil"), v("--text-muted")];
    const days = d.days.map((s) => s.slice(5)); // MM-DD
    const money = (n) => (Math.abs(n) >= 10000 ? `${+(n / 10000).toFixed(1)}萬` : fmtNum(n));
    const base = {
      color: palette,
      textStyle: { color: text },
      grid: { left: 56, right: 16, top: 40, bottom: 28 },
      // richText：提示框畫在畫布上，不插入 HTML（符合 CSP、不會有 XSS）
      tooltip: { trigger: "axis", renderMode: "richText", valueFormatter: (n) => fmtNum(Math.round(n)) },
      legend: { top: 0, type: "scroll", textStyle: { color: text } },
      xAxis: { type: "category", data: days, axisLabel: { color: text }, axisLine: { lineStyle: { color: grid } } },
      yAxis: { type: "value", axisLabel: { color: text, formatter: money }, splitLine: { lineStyle: { color: grid } } },
    };
    const chart = (id, option) => {
      let c = fishEco.charts[id];
      if (!c || c.isDisposed()) c = fishEco.charts[id] = echarts.init($(id), null, { renderer: "canvas" });
      c.setOption({ ...base, ...option }, true);
      c.resize();
    };
    // 收入是折線（0 以上），支出是堆疊長條畫在 0 以下（顏色和收入分開，一眼看出賺多少、花多少）
    const spend = d.expense.filter((s) => s.values.some((x) => x));
    const spendColors = [v("--critical"), v("--soil"), v("--gold"), v("--text-muted"), v("--bad-text"), v("--warn-text"), v("--border-strong")];
    chart("fe-flow", {
      color: [palette[0], palette[1], palette[2], ...spendColors],
      tooltip: { ...base.tooltip, valueFormatter: (n) => fmtNum(Math.abs(Math.round(n))) },
      series: [
        ...d.income.map((s) => ({ name: `收入・${s.label}`, type: "line", smooth: true, symbolSize: 5, z: 3, data: s.values })),
        ...spend.map((s) => ({ name: `支出・${s.label}`, type: "bar", stack: "spend", barMaxWidth: 18, data: s.values.map((x) => -x) })),
      ],
    });
    chart("fe-spots", { series: d.spot_sales.map((s) => ({ name: s.label, type: "bar", stack: "spot", data: s.values })) });
    chart("fe-counts", {
      yAxis: { ...base.yAxis, minInterval: 1, axisLabel: { color: text } },
      tooltip: { ...base.tooltip, valueFormatter: (n) => `${fmtNum(n)} 次` },
      series: d.counts.map((s) => ({ name: s.label, type: "bar", data: s.values })),
    });
    chart("fe-box", {
      legend: { show: false },
      tooltip: {
        trigger: "item", renderMode: "richText",
        formatter: (p) => {
          const b = d.boxes[p.dataIndex];
          if (!b.samples) return `${b.label}：沒有資料`;
          const [lo, q1, mid, q3, hi] = b.box;
          return `${b.label}（${fmtNum(b.samples)} 筆）\n最少 ${fmtNum(lo)}\n中間一半 ${fmtNum(q1)}～${fmtNum(q3)}\n中位數 ${fmtNum(mid)}\n最多 ${fmtNum(hi)}`;
        },
      },
      xAxis: { ...base.xAxis, data: d.boxes.map((b) => b.label), axisLabel: { color: text, interval: 0 } },
      series: [{ name: "每人每天釣魚收入", type: "boxplot", data: d.boxes.map((b) => b.box), itemStyle: { color: v("--primary-soft"), borderColor: palette[0] } }],
    });
  }

  function initFishEconomy() {
    document.querySelectorAll("[data-fe-days]").forEach((b) => b.addEventListener("click", () => {
      fishEco.days = Number(b.dataset.feDays);
      document.querySelectorAll("[data-fe-days]").forEach((x) => x.classList.toggle("on", x === b));
      loadFishEconomy();
    }));
    window.addEventListener("resize", () => Object.values(fishEco.charts).forEach((c) => c.isDisposed() || c.resize()));
  }

  const TAB_LOADERS = {
    overview: [loadOverview],
    groups: [loadGroupDetail],
    town: [loadTowns],
    market: [loadMarket], // 玩家市集（2026-12-18）
    leaderboard: [loadLeaderboard],
    steals: [loadSteals, loadDefenses],
    ranch: [loadRanch],
    fishing: [loadFishing],
    fisheco: [(force) => loadFishEconomy(force)], // 釣魚經濟儀表板（2026-12-21）
    community: [loadCommunity, loadCatalog],
    worldboss: [loadWorldBoss],  // 目錄提供任務表單的動物產品選項
    race: [loadRace], // 動物競賽（2026-12-10）
    genetics: [loadGenetics],
    backpack: [loadBackpack],
    events: [loadCatalog],
    crops: [loadCatalog],
    animals: [loadCatalog],
    players: [loadCatalog],
    features: [() => loadFeatureSettings(false)],
    rewards: [loadRankingRewards],
    logs: [loadCommunity],
  };

  function userBusy() {
    const active = document.activeElement;
    const typing = active && active.matches("input, select, textarea") && active.closest("main, .tabs");
    return Boolean(typing) || Date.now() - lastInteraction < EDIT_PAUSE_MS;
  }

  function initEditGuard() {
    const mark = () => { lastInteraction = Date.now(); };
    const main = document.querySelector("main");
    for (const type of ["input", "change", "keydown", "pointerdown", "focusin"]) main.addEventListener(type, mark);
    // 滑鼠停在按鈕、選單或表單上（準備點擊）時也暫停，避免按鈕在點下前被重建
    main.addEventListener("pointerover", (e) => {
      if (e.target.closest("button, select, input, textarea, summary, label, details")) mark();
    });
  }

  async function refreshExtras(force = false) {
    const busy = !force && userBusy();
    $("edit-pause").hidden = !busy;
    if (busy) return;
    try {
      await loadPlayersAndGroups();
    } catch (err) {
      showError(`群組資料載入失敗：${err.message}`);
      return;
    }
    await Promise.all((TAB_LOADERS[state.tab] || []).map((fn) => fn(force)));
  }

  function initExtras() {
    initEditGuard();
    trackClicks();
    initFormValidation();
    initCommunity();
    initGenetics();
    initManage();
    initRankingRewards();
    initFishing();
    initFishEconomy();
    initWorldBoss();
    loadAuth();
    $("admin-login-btn").addEventListener("click", adminLogin);
    $("admin-pass").addEventListener("keydown", (e) => { if (e.key === "Enter") adminLogin(); });
    $("admin-logout").addEventListener("click", adminLogout);
    document.querySelectorAll("[data-lb-scope]").forEach((b) => b.addEventListener("click", () => {
      extra.lbScope = b.dataset.lbScope;
      document.querySelectorAll("[data-lb-scope]").forEach((x) => x.classList.toggle("on", x === b));
      loadLeaderboard();
    }));
    document.querySelectorAll("[data-lb-kind]").forEach((b) => b.addEventListener("click", () => {
      extra.lbKind = b.dataset.lbKind;
      document.querySelectorAll("[data-lb-kind]").forEach((x) => x.classList.toggle("on", x === b));
      loadLeaderboard();
    }));
    $("lb-group").addEventListener("change", (e) => { extra.lbGroupId = e.target.value || null; loadLeaderboard(); });
    document.querySelectorAll("[data-lb-period]").forEach((b) => b.addEventListener("click", () => {
      extra.lbPeriod = b.dataset.lbPeriod;
      document.querySelectorAll("[data-lb-period]").forEach((x) => x.classList.toggle("on", x === b));
      loadLeaderboard();
    }));
    for (const id of ["steal-group", "steal-player", "steal-outcome", "steal-from", "steal-to"]) {
      $(id).addEventListener("change", loadSteals);
    }
    // 清除搜尋欄（按 ×）時也要重新查詢
    $("steal-player").addEventListener("search", loadSteals);
    $("bp-player").addEventListener("change", (e) => {
      const pid = pickedPlayerId(e.target, extra.players);
      extra.bpPlayerId = pid || null;
      if (pid === undefined) {
        $("bp-body").replaceChildren(el("p", { className: "muted", text: "找不到這位玩家，請從建議清單選擇。" }));
        return;
      }
      loadBackpack();
    });
  }

  function init() {
    initTabs();
    initExtras();
    const proto = location.protocol === "https:" ? "wss" : "ws";
    const conn = new MonitorConnection({
      url: `${proto}://${location.host}/ws/monitor`,
      WebSocketImpl: window.WebSocket,
      setTimeoutImpl: window.setTimeout.bind(window),
      clearTimeoutImpl: window.clearTimeout.bind(window),
      onStatus: (status, delay) => {
        if (status === "connecting") setStatus("wait", "連線中…");
        else if (status === "reconnecting") setStatus("wait", "重新連線中…");
        else if (status === "open") setStatus("ok", "已連線・同步資料中");
        else if (status === "paused") setStatus("wait", "分頁在背景，已暫停同步");
        else if (status === "closed") {
          setStatus("bad", `連線中斷・${Math.round(delay / 1000)} 秒後重連`);
          document.body.classList.add("stale"); // 保留最後一次真實資料，但標示為過期
          showError("與監控伺服器的連線中斷，畫面資料可能已過期，正在自動重新連線。");
        }
      },
      onMessage: (msg) => {
        if (msg.type === "snapshot") onSnapshot(msg.data);
        else if (msg.type === "error") {
          setStatus("bad", "資料載入失敗");
          showError(msg.message || "資料載入失敗");
          clearData("資料暫時無法取得");
        }
      },
    });
    state.ready = true;
    refreshExtras(true);
    conn.connect();
    // 分頁在背景超過 30 秒才暫停（短暫切換分頁不必斷線重連）；回到前景立即恢復
    let hideTimer = null;
    document.addEventListener("visibilitychange", () => {
      clearTimeout(hideTimer);
      if (document.hidden) hideTimer = setTimeout(() => conn.pause(), 30000);
      else conn.resume();
    });

    let debounce = null;
    $("farm-search").addEventListener("input", (e) => {
      clearTimeout(debounce);
      debounce = setTimeout(() => {
        state.search = e.target.value.trim().slice(0, 40);
        loadSearch();
      }, 300);
    });
    $("detail-close").addEventListener("click", () => {
      state.selectedFarmId = null;
      state.detail = null;
      renderDetail();
      renderFarms();
    });
    setInterval(renderPlots, 1000);
  }

  document.addEventListener("DOMContentLoaded", init);
}
