// KasumiTunes — script injecté dans music.youtube.com.
// Renvoie le morceau en cours à l'appli, exécute les commandes (lecture, suivant…),
// applique le thème, affiche les paroles synchronisées et les boutons KasumiTunes.
// YouTube Music impose les « Trusted Types » : aucun innerHTML ici, uniquement des éléments DOM.
(() => {
  if (window.top !== window || window.__kt) return;
  const BOOT = window.__KT_BOOT || {};
  const PORT = BOOT.port || 13091;
  let opts = { lyrics: BOOT.lyrics !== false, dl: BOOT.dl !== false };
  let css = BOOT.css || "";
  let ipcOK = true;

  // ---------------------------------------------------------------- envoi à l'appli
  function httpSend(event, payload) {
    try {
      fetch(`http://127.0.0.1:${PORT}/api/push`, {
        method: "POST", mode: "cors", headers: { "Content-Type": "text/plain" },
        body: JSON.stringify({ event, payload }),
      }).catch(() => {});
    } catch (e) {}
  }
  function send(event, payload) {
    const ipc = window.__TAURI_INTERNALS__;
    if (ipcOK && ipc && ipc.invoke) {
      try {
        ipc.invoke("plugin:event|emit", { event, payload }).catch(() => { ipcOK = false; httpSend(event, payload); });
        return;
      } catch (e) { ipcOK = false; }
    }
    httpSend(event, payload);
  }

  // ---------------------------------------------------------------- utilitaires DOM
  const $ = (s, r = document) => r.querySelector(s);
  function el(tag, props = {}, kids = []) {
    const e = document.createElement(tag);
    for (const [k, v] of Object.entries(props)) {
      if (k === "style") e.style.cssText = v;
      else if (k === "text") e.textContent = v;
      else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
      else e.setAttribute(k, v);
    }
    for (const c of kids) e.appendChild(c);
    return e;
  }
  function style(id, text) {
    let s = document.getElementById(id);
    if (!s) {
      s = el("style", { id });
      (document.head || document.documentElement).appendChild(s);
    }
    s.textContent = text;
  }

  // ---------------------------------------------------------------- morceau en cours
  function video() { return $("video"); }
  function state() {
    const v = video();
    const md = navigator.mediaSession && navigator.mediaSession.metadata;
    const mp = document.getElementById("movie_player");
    let id = "";
    try { id = mp && mp.getVideoData ? (mp.getVideoData().video_id || "") : ""; } catch (e) {}
    if (!id) { const m = location.href.match(/[?&]v=([\w-]{11})/); id = m ? m[1] : ""; }
    let art = "";
    if (md && md.artwork && md.artwork.length) art = md.artwork[md.artwork.length - 1].src || "";
    if (!art) { const img = $("ytmusic-player-bar .image"); art = img ? img.src || "" : ""; }
    let liked = "INDIFFERENT";
    const lk = $("ytmusic-player-bar ytmusic-like-button-renderer");
    if (lk) liked = lk.getAttribute("like-status") || "INDIFFERENT";
    let volume = v ? Math.round(v.volume * 100) : 100, muted = !!(v && v.muted);
    try { if (mp && mp.getVolume) { volume = mp.getVolume(); muted = mp.isMuted(); } } catch (e) {}
    const q = queue();
    return {
      id,
      liked, volume, muted,
      queue: q.sig !== lastQueueSig ? q.items : [],
      queue_sig: q.sig,
      title: (md && md.title) || "",
      artist: (md && md.artist) || "",
      album: (md && md.album) || "",
      art,
      duration: v && isFinite(v.duration) ? v.duration : 0,
      position: v ? v.currentTime : 0,
      playing: !!(v && !v.paused && !v.ended),
      url: id ? "https://music.youtube.com/watch?v=" + id : "",
    };
  }
  // file d'attente (liste de lecture à droite du lecteur)
  let lastQueueSig = "";
  function queueEls() { return Array.from(document.querySelectorAll("ytmusic-player-queue ytmusic-player-queue-item")); }
  function queue() {
    const items = queueEls().slice(0, 80).map((it) => {
      const t = it.querySelector(".song-title"), a = it.querySelector(".byline"), d = it.querySelector(".duration"), img = it.querySelector("img");
      return {
        title: t ? t.textContent.trim() : "",
        artist: a ? a.textContent.trim() : "",
        dur: d ? d.textContent.trim() : "",
        art: img ? img.src || "" : "",
        current: it.hasAttribute("selected") || ["playing", "paused"].includes(it.getAttribute("play-button-state")),
      };
    });
    let h = 0;
    for (const ch of items.map((x) => x.title + "\u0001" + x.artist + (x.current ? "*" : "")).join("|")) h = (h * 31 + ch.charCodeAt(0)) | 0;
    return { items, sig: items.length + ":" + h };
  }
  let lastKey = "";
  let lastSent = 0;
  function tick(force) {
    const s = state();
    if (!s.title && !s.id) return;
    const key = JSON.stringify([s.id, s.title, s.artist, s.playing, s.liked, s.volume, s.muted, s.queue_sig]);
    const now = Date.now();
    if (force || key !== lastKey || (s.playing && now - lastSent > 5000)) {
      lastKey = key; lastSent = now;
      send("kt-state", s);
      lastQueueSig = s.queue_sig;
    }
    syncLyrics(s.position);
  }
  setInterval(() => tick(false), 1000);
  let hooked = null;
  setInterval(() => {
    const v = video();
    if (v && v !== hooked) {
      hooked = v;
      for (const e of ["play", "pause", "seeked", "loadedmetadata", "ended"]) v.addEventListener(e, () => setTimeout(() => tick(true), 150));
      v.addEventListener("timeupdate", () => syncLyrics(v.currentTime));
    }
  }, 1500);

  // ---------------------------------------------------------------- commandes
  function clickBar(sel) {
    const b = $("ytmusic-player-bar " + sel);
    if (b) { b.click(); return true; }
    return false;
  }
  function cmd(name, arg) {
    const v = video();
    switch (name) {
      case "toggle":
        if (!clickBar("#play-pause-button") && v) v.paused ? v.play() : v.pause();
        break;
      case "play": if (v && v.paused) cmd("toggle"); break;
      case "pause": if (v && !v.paused) cmd("toggle"); break;
      case "next": if (!clickBar(".next-button")) { const mp = document.getElementById("movie_player"); mp && mp.nextVideo && mp.nextVideo(); } break;
      case "prev": if (!clickBar(".previous-button")) { const mp = document.getElementById("movie_player"); mp && mp.previousVideo && mp.previousVideo(); } break;
      case "seek": if (v && typeof arg === "number") v.currentTime = arg; break;
      case "like": case "dislike": {
        const r = $("ytmusic-player-bar ytmusic-like-button-renderer");
        const b = r && (r.querySelector(name === "like" ? "#button-shape-like button" : "#button-shape-dislike button") || r.querySelector(name === "like" ? ".like" : ".dislike"));
        if (b) b.click();
        break;
      }
      case "volume": {
        const mp = document.getElementById("movie_player");
        const vol = Math.max(0, Math.min(100, Math.round(arg)));
        try { if (mp && mp.setVolume) { mp.setVolume(vol); if (vol > 0 && mp.isMuted()) mp.unMute(); } else if (v) { v.volume = vol / 100; v.muted = false; } } catch (e) {}
        const sl = $("ytmusic-player-bar #volume-slider");
        if (sl) { try { sl.value = vol; } catch (e) {} }
        break;
      }
      case "mute": {
        const mp = document.getElementById("movie_player");
        try { if (mp && mp.isMuted) { mp.isMuted() ? mp.unMute() : mp.mute(); } else if (v) v.muted = !v.muted; } catch (e) {}
        break;
      }
      case "queue-play": {
        const it = queueEls()[Math.round(arg)];
        if (it) { const b = it.querySelector("ytmusic-play-button-renderer") || it.querySelector(".song-info") || it; b.click(); }
        break;
      }
    }
    setTimeout(() => tick(true), 300);
  }

  // ---------------------------------------------------------------- styles de base (boutons, paroles, toast)
  const BASE = `
#kt-buttons{display:flex;align-items:center;gap:2px;margin-right:6px}
#kt-buttons button{background:transparent;border:0;color:#e9dfe8;font:600 15px/1 system-ui,"Segoe UI",sans-serif;width:36px;height:36px;border-radius:50%;cursor:pointer;opacity:.85;display:grid;place-items:center}
#kt-buttons button:hover{background:rgba(255,255,255,.1);opacity:1}
#kt-buttons button.on{color:var(--kt-a1,#F07A1E);opacity:1}
#kt-lyrics{position:fixed;right:24px;bottom:96px;width:min(420px,40vw);max-height:min(60vh,560px);z-index:9999;
  background:rgba(12,8,18,.78);backdrop-filter:blur(18px) saturate(1.2);border:1px solid rgba(255,255,255,.08);border-radius:18px;
  box-shadow:0 20px 60px rgba(0,0,0,.5);display:flex;flex-direction:column;overflow:hidden;font-family:system-ui,"Segoe UI",sans-serif}
#kt-lyrics[hidden]{display:none}
#kt-lyrics .h{display:flex;align-items:center;gap:8px;padding:12px 14px 8px;color:#fff;font-weight:650;font-size:14px}
#kt-lyrics .h span{flex:1;min-width:0;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
#kt-lyrics .h button{background:transparent;border:0;color:#cbb;font-size:15px;cursor:pointer;border-radius:8px;padding:2px 7px}
#kt-lyrics .h button:hover{background:rgba(255,255,255,.1)}
#kt-lyrics .b{overflow:auto;padding:6px 18px 22px;scroll-behavior:smooth}
#kt-lyrics .l{color:rgba(255,255,255,.42);font-size:18px;line-height:1.45;font-weight:650;padding:5px 0;transition:color .25s,transform .25s;transform-origin:left;cursor:pointer}
#kt-lyrics .l.on{color:#fff;transform:scale(1.04);text-shadow:0 0 18px var(--kt-a1,#F07A1E)}
#kt-lyrics .l.past{color:rgba(255,255,255,.62)}
#kt-lyrics .p{white-space:pre-wrap;color:rgba(255,255,255,.82);font-size:15px;line-height:1.6}
#kt-lyrics .m{color:rgba(255,255,255,.55);font-size:13.5px;padding:18px 0}
#kt-toast{position:fixed;left:50%;bottom:104px;transform:translateX(-50%) translateY(10px);opacity:0;z-index:10000;pointer-events:none;
  background:linear-gradient(135deg,var(--kt-a1,#F07A1E),var(--kt-a2,#B3214F));color:#fff;padding:9px 16px;border-radius:12px;
  font:600 13.5px system-ui,"Segoe UI",sans-serif;box-shadow:0 10px 30px rgba(0,0,0,.4);transition:opacity .25s,transform .25s}
#kt-toast.show{opacity:1;transform:translateX(-50%) translateY(0)}
`;

  // ---------------------------------------------------------------- paroles
  let lyrics = { status: "", synced: [], plain: "", key: "" };
  let panel = null, body = null, head = null, current = -1;
  function ensurePanel() {
    if (panel && document.body.contains(panel)) return;
    head = el("span", { text: "Paroles" });
    body = el("div", { class: "b" });
    panel = el("div", { id: "kt-lyrics", hidden: "" }, [
      el("div", { class: "h" }, [
        head,
        el("button", { title: "Recharger", text: "↻", onclick: () => send("kt-cmd", { cmd: "lyrics" }) }),
        el("button", { title: "Fermer", text: "✕", onclick: () => toggleLyrics(false) }),
      ]),
      body,
    ]);
    document.body.appendChild(panel);
  }
  function renderLyrics() {
    if (!body) return;
    while (body.firstChild) body.removeChild(body.firstChild);
    current = -1;
    const s = state();
    head.textContent = s.title ? `${s.title} · ${s.artist}` : "Paroles";
    if (lyrics.status === "loading") body.appendChild(el("div", { class: "m", text: "Recherche des paroles…" }));
    else if (lyrics.status === "ok") lyrics.synced.forEach((ln) => body.appendChild(el("div", { class: "l", text: ln.text || "♪", onclick: () => cmd("seek", ln.t) })));
    else if (lyrics.status === "plain") body.appendChild(el("div", { class: "p", text: lyrics.plain }));
    else body.appendChild(el("div", { class: "m", text: "Pas de paroles trouvées pour ce morceau." }));
    const v = video();
    if (v) syncLyrics(v.currentTime);
  }
  function syncLyrics(t) {
    if (!panel || panel.hidden || lyrics.status !== "ok" || !body) return;
    let i = -1;
    for (let k = 0; k < lyrics.synced.length; k++) { if (lyrics.synced[k].t <= t + 0.25) i = k; else break; }
    if (i === current) return;
    current = i;
    const rows = body.children;
    for (let k = 0; k < rows.length; k++) { rows[k].classList.toggle("on", k === i); rows[k].classList.toggle("past", k < i); }
    if (i >= 0 && rows[i]) body.scrollTop = rows[i].offsetTop - body.clientHeight / 2 + rows[i].clientHeight / 2;
  }
  function toggleLyrics(show) {
    ensurePanel();
    panel.hidden = show === undefined ? !panel.hidden : !show;
    const b = document.getElementById("kt-lyr-btn");
    if (b) b.classList.toggle("on", !panel.hidden);
    if (!panel.hidden) {
      if (!lyrics.status || lyrics.key !== state().id) send("kt-cmd", { cmd: "lyrics" });
      renderLyrics();
    }
  }

  // ---------------------------------------------------------------- boutons dans la barre de lecture
  function ensureButtons() {
    const bar = $("ytmusic-player-bar .right-controls-buttons") || $("ytmusic-player-bar #right-controls");
    if (!bar) return;
    let box = document.getElementById("kt-buttons");
    if (!box || !bar.contains(box)) {
      if (box) box.remove();
      box = el("div", { id: "kt-buttons" }, [
        el("button", { id: "kt-lyr-btn", title: "Paroles (KasumiTunes)", text: "🎤", onclick: (e) => { e.stopPropagation(); toggleLyrics(); } }),
        el("button", { id: "kt-dl-btn", title: "Télécharger ce morceau en MP3 avec KasumiDL", text: "⬇", onclick: (e) => { e.stopPropagation(); send("kt-cmd", { cmd: "kasumidl" }); } }),
        el("button", { id: "kt-mini-btn", title: "Lecteur compact (comme depuis l'icône près de l'horloge)", text: "▣", onclick: (e) => { e.stopPropagation(); send("kt-cmd", { cmd: "mini" }); } }),
        el("button", { id: "kt-set-btn", title: "Paramètres KasumiTunes", text: "⚙", onclick: (e) => { e.stopPropagation(); send("kt-cmd", { cmd: "settings" }); } }),
      ]);
      bar.insertBefore(box, bar.firstChild);
    }
    document.getElementById("kt-lyr-btn").style.display = opts.lyrics ? "" : "none";
    document.getElementById("kt-dl-btn").style.display = opts.dl ? "" : "none";
  }

  let toastT = 0;
  function toast(text) {
    let t = document.getElementById("kt-toast");
    if (!t) { t = el("div", { id: "kt-toast" }); document.body.appendChild(t); }
    t.textContent = text;
    t.classList.add("show");
    clearTimeout(toastT);
    toastT = setTimeout(() => t.classList.remove("show"), 2800);
  }

  // ---------------------------------------------------------------- fond du thème
  // YouTube Music peint ses propres dégradés (couleurs de la pochette) par-dessus le fond :
  // on rend transparents les grands calques de fond pour laisser voir l'image du thème.
  function scrub() {
    if (!css) return;
    const root = $("ytmusic-app");
    if (!root) return;
    const vw = innerWidth, vh = innerHeight;
    const queue = [[root, 0]];
    let seen = 0;
    while (queue.length && seen < 1500) {
      const [node, depth] = queue.shift();
      seen++;
      for (const ch of node.children) {
        if (depth < 9) queue.push([ch, depth + 1]);
        if (ch.closest("ytmusic-player-bar, #kt-lyrics, #kt-toast, tp-yt-paper-dialog, ytmusic-popup-container, #nav-bar-background, #guide-wrapper, #mini-guide-background")) continue;
        const r = ch.getBoundingClientRect();
        if (r.width < vw * 0.55 || r.height < vh * 0.35) continue;
        const cs = getComputedStyle(ch);
        const tag = ch.tagName;
        const paints = (cs.backgroundImage && cs.backgroundImage !== "none") ||
          (cs.backgroundColor && cs.backgroundColor !== "rgba(0, 0, 0, 0)" && cs.backgroundColor !== "transparent");
        if (paints) {
          ch.style.setProperty("background", "transparent", "important");
        } else if ((tag === "CANVAS" || tag === "IMG" || tag === "YTMUSIC-FULLBLEED-THUMBNAIL-RENDERER") && (cs.position === "absolute" || cs.position === "fixed")) {
          ch.style.setProperty("opacity", "0", "important");
        }
      }
    }
  }

  // ---------------------------------------------------------------- API pour l'appli
  window.__kt = {
    cmd,
    toast,
    theme(c) { css = c || ""; style("kt-theme", css); scrub(); },
    options(o) { opts = Object.assign(opts, o || {}); ensureButtons(); if (!opts.lyrics && panel) panel.hidden = true; },
    lyrics(l) {
      lyrics = Object.assign({ status: "", synced: [], plain: "", key: "" }, l || {});
      if (panel && !panel.hidden) renderLyrics();
    },
    state,
  };

  function boot() {
    style("kt-base", BASE);
    style("kt-theme", css);
    ensureButtons();
    setInterval(ensureButtons, 2000);
    setInterval(scrub, 2500);
    tick(true);
  }
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", boot);
  else boot();
})();
