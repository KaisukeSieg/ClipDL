// KasumiDL - service worker : relaie les demandes vers l'appli KasumiDL (http://127.0.0.1:47391)
const API = "http://127.0.0.1:47391";
const FORMATS = [
  ["auto", "Auto (meilleur format)"],
  ["mp4", "Vidéo MP4"],
  ["mkv", "Vidéo MKV"],
  ["gif", "GIF animé"],
  ["mp3", "Audio MP3"],
];
const CONTEXTS = ["page", "link", "image", "video", "audio", "selection"];

// ------------------------------------------------------------------ menus
function buildMenus() {
  chrome.contextMenus.removeAll(() => {
    chrome.contextMenus.create({ id: "clipdl", title: "Télécharger avec KasumiDL", contexts: CONTEXTS });
    for (const [id, title] of FORMATS) {
      chrome.contextMenus.create({ id: "clipdl-" + id, parentId: "clipdl", title, contexts: CONTEXTS });
    }
  });
}
chrome.runtime.onInstalled.addListener(() => { buildMenus(); syncPixiv(); });
chrome.runtime.onStartup.addListener(() => { buildMenus(); syncPixiv(); });

// dernier clic droit : URL "intelligente" calculee par content.js (post X, œuvre Pixiv…)
const lastCtx = new Map();

chrome.contextMenus.onClicked.addListener((info, tab) => {
  const format = String(info.menuItemId).replace("clipdl-", "");
  if (!FORMATS.some(([id]) => id === format)) return;
  const c = tab && lastCtx.get(tab.id);
  const fresh = c && Date.now() - c.t < 20000 ? c.best : null;
  const http = (u) => (u && /^https?:/i.test(u) ? u : null);
  const fromSel = info.selectionText && (info.selectionText.match(/https?:\/\/\S+/) || [])[0];
  const url = fresh || http(info.linkUrl) || http(info.srcUrl) || fromSel || info.pageUrl;
  send(url, format, tab && tab.id);
});

chrome.commands.onCommand.addListener(async (cmd) => {
  if (cmd !== "download-page") return;
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  if (tab && /^https?:/.test(tab.url)) send(tab.url, "auto", tab.id);
});

chrome.runtime.onMessage.addListener((msg, sender, reply) => {
  if (msg.type === "ctx" && sender.tab) {
    lastCtx.set(sender.tab.id, { best: msg.best, t: Date.now() });
    return;
  }
  if (msg.type === "download") {
    send(msg.url, msg.format || "auto", sender.tab ? sender.tab.id : msg.tabId).then(reply);
    return true;
  }
  if (msg.type === "launch") {
    launchApp(msg.tabId).then(reply);
    return true;
  }
});

// ------------------------------------------------------------------ appli
async function ping() {
  try {
    const r = await fetch(API + "/api/ping", { signal: AbortSignal.timeout(1500) });
    return (await r.text()).trim() === "clipdl";
  } catch {
    return false;
  }
}

async function post(path, data) {
  const r = await fetch(API + path, {
    method: "POST",
    headers: { "X-ClipDL": "1", "Content-Type": "application/json" },
    body: JSON.stringify(data),
    signal: AbortSignal.timeout(8000),
  });
  if (!r.ok) throw new Error("HTTP " + r.status);
  return r.json().catch(() => ({}));
}

// Lance ClipDL via le protocole clipdl:// (Chrome demande confirmation la premiere fois)
async function launchApp(tabId) {
  if (await ping()) return { ok: true };
  try {
    if (tabId) await chrome.tabs.update(tabId, { url: "clipdl://start" });
    else await chrome.tabs.create({ url: "clipdl://start", active: true });
  } catch {}
  for (let i = 0; i < 40; i++) { // jusqu'a ~30 s le temps d'accepter la fenetre de Chrome
    await new Promise((r) => setTimeout(r, 750));
    if (await ping()) { syncPixiv(); return { ok: true }; }
  }
  return { ok: false };
}

async function cookiesFor(url) {
  try {
    const list = await chrome.cookies.getAll({ url });
    return list.map((c) => ({
      domain: c.domain, path: c.path, name: c.name, value: c.value, secure: c.secure,
      httpOnly: c.httpOnly, hostOnly: c.hostOnly, expirationDate: c.expirationDate || 0,
    }));
  } catch {
    return [];
  }
}

async function send(url, format, tabId) {
  if (!url || !/^https?:/i.test(url)) {
    badge(tabId, "!", "#c0392b");
    return { ok: false, msg: "Rien à télécharger ici." };
  }
  const data = { text: url, format, cookies: await cookiesFor(url) };
  let res = null;
  try { res = await post("/api/add", data); } catch {}
  if (!res) {
    const l = await launchApp(tabId);
    if (l.ok) { try { res = await post("/api/add", data); } catch {} }
  }
  if (!res) {
    badge(tabId, "!", "#c0392b");
    notify("KasumiDL ne répond pas", "Lance l'appli KasumiDL puis réessaie.");
    return { ok: false, msg: "KasumiDL ne répond pas" };
  }
  if (!res.found) {
    badge(tabId, "?", "#c0392b");
    return { ok: false, msg: "Aucun lien trouvé" };
  }
  badge(tabId, res.added ? "✓" : "=", "#b3214f");
  return { ok: true, added: res.added, msg: res.added ? "Envoyé à KasumiDL ✓" : "Déjà dans KasumiDL" };
}

function badge(tabId, text, color) {
  const opt = tabId ? { tabId } : {};
  chrome.action.setBadgeBackgroundColor({ ...opt, color });
  chrome.action.setBadgeText({ ...opt, text });
  setTimeout(() => chrome.action.setBadgeText({ ...opt, text: "" }), 2500);
}

function notify(title, message) {
  chrome.notifications.create({ type: "basic", iconUrl: "icons/128.png", title, message });
}

// ------------------------------------------------------------------ session Pixiv -> KasumiDL
async function syncPixiv() {
  try {
    const c = await chrome.cookies.get({ url: "https://www.pixiv.net/", name: "PHPSESSID" });
    if (c && c.value.includes("_")) await post("/api/pixiv", { action: "sync", session: c.value });
  } catch {}
}
chrome.cookies.onChanged.addListener((ch) => {
  if (!ch.removed && ch.cookie.name === "PHPSESSID" && ch.cookie.domain.endsWith("pixiv.net")) syncPixiv();
});

// ------------------------------------------------------------------ capture des téléchargements du navigateur
// Ce que tu télécharges dans le navigateur passe par KasumiDL (moteur accéléré, reprise, rangement).
// Si KasumiDL est fermé ou si la capture est désactivée, le navigateur télécharge normalement.
let capCfg = { capture: false, t: 0 };
let pauseUntil = 0;
const letThrough = new Set();

async function captureCfg() {
  if (Date.now() - capCfg.t < 10000) return capCfg;
  try {
    const c = await post("/api/extcfg", {});
    capCfg = { ...c, t: Date.now() };
  } catch {
    capCfg = { capture: false, t: Date.now() };
  }
  return capCfg;
}

function extOf(name, url) {
  const n = (name || "").split(/[\\/]/).pop() || "";
  let m = n.match(/\.([a-z0-9]{1,8})$/i);
  if (!m) { try { m = new URL(url).pathname.match(/\.([a-z0-9]{1,8})$/i); } catch {} }
  return m ? "." + m[1].toLowerCase() : "";
}

async function shouldCapture(item) {
  const url = item.finalUrl || item.url;
  if (!/^https?:/i.test(url) || letThrough.has(url) || Date.now() < pauseUntil) return false;
  if (item.byExtensionId && item.byExtensionId === chrome.runtime.id) return false;
  if (item.incognito) return false;
  const c = await captureCfg();
  if (!c.capture) return false;
  const skip = (c.skip || "").split(/[\s,;]+/).filter(Boolean).map((e) => (e.startsWith(".") ? e : "." + e));
  if (skip.includes(extOf(item.filename, url))) return false;
  if (c.minMB > 0 && item.totalBytes > 0 && item.totalBytes < c.minMB * 1048576) return false;
  return true;
}

chrome.downloads.onDeterminingFilename.addListener((item, suggest) => {
  (async () => {
    let handled = false;
    try {
      if (await shouldCapture(item)) {
        const url = item.finalUrl || item.url;
        const name = (item.filename || "").split(/[\\/]/).pop();
        const res = await post("/api/add", {
          text: url, format: "file", name, referrer: item.referrer || "",
          size: item.totalBytes > 0 ? item.totalBytes : 0, cookies: await cookiesFor(url),
        });
        if (res && res.found) {
          handled = true;
          try { await chrome.downloads.cancel(item.id); } catch {}
          try { await chrome.downloads.erase({ id: item.id }); } catch {}
          badge(null, "⬇", "#b3214f");
        }
      }
    } catch {}
    if (!handled) suggest();
  })();
  return true; // réponse asynchrone
});

// popup : « laisser le navigateur télécharger » pendant 2 minutes
chrome.runtime.onMessage.addListener((msg, sender, reply) => {
  if (msg.type === "capturePause") { pauseUntil = Date.now() + 120000; reply({ ok: true }); }
  if (msg.type === "captureState") { captureCfg().then((c) => reply({ ...c, paused: Date.now() < pauseUntil })); return true; }
});

// clic droit : « Télécharger avec le navigateur » (sans KasumiDL)
chrome.runtime.onInstalled.addListener(() => {
  chrome.contextMenus.create({ id: "clipdl-browser", title: "Télécharger avec le navigateur (sans KasumiDL)", contexts: ["link"] }, () => void chrome.runtime.lastError);
});
chrome.contextMenus.onClicked.addListener((info) => {
  if (info.menuItemId !== "clipdl-browser" || !info.linkUrl) return;
  letThrough.add(info.linkUrl);
  setTimeout(() => letThrough.delete(info.linkUrl), 60000);
  chrome.downloads.download({ url: info.linkUrl });
});
