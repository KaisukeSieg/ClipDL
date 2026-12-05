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
  let ramping = false, rampTarget = 0; // fondu de volume en cours (voir rampVolume)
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
    if (ramping) volume = rampTarget; // pendant le fondu : la valeur visée, pas les crans intermédiaires
    // répétition (NONE / ALL / ONE) et aléatoire, lus sur la barre du lecteur
    const bar = $("ytmusic-player-bar");
    let repeat = bar ? String(bar.getAttribute("repeat-mode") || bar.repeatMode || "").toUpperCase() : "";
    if (!/^(NONE|ALL|ONE)$/.test(repeat)) {
      const rb = $("ytmusic-player-bar .repeat");
      const l = rb ? ((rb.getAttribute("aria-label") || "") + " " + (rb.getAttribute("title") || "")).toLowerCase().trim() : "";
      repeat = !l ? "" : /\bone\b|un titre|un seul|\b1\b/.test(l) ? "ONE" : /\boff\b|désactiv|desactiv/.test(l) ? "NONE" : "ALL";
    }
    const sb = $("ytmusic-player-bar .shuffle");
    const shuffle = !!(sb && (sb.getAttribute("aria-pressed") === "true" || sb.classList.contains("active") || (bar && bar.hasAttribute("shuffle-on"))));
    const q = queue();
    return {
      id,
      liked, volume, muted, repeat, shuffle,
      queue: q.sig !== lastQueueSig ? q.items : [],
      queue_sig: q.sig,
      title: (md && md.title) || "",
      artist: (md && md.artist) || "",
      album: (md && md.album) || "",
      art,
      duration: pdur(mp, v),
      position: ppos(mp, v),
      playing: !!(v && !v.paused && !v.ended),
      url: id ? "https://music.youtube.com/watch?v=" + id : "",
    };
  }
  // position et durée : l'API du lecteur YouTube d'abord (fiable même s'il y a plusieurs <video> dans la page), sinon la vidéo
  function ppos(mp, v) {
    try { if (mp && mp.getCurrentTime) { const t = mp.getCurrentTime(); if (isFinite(t) && t >= 0) return t; } } catch (e) {}
    return v && isFinite(v.currentTime) ? v.currentTime : 0;
  }
  function pdur(mp, v) {
    try { if (mp && mp.getDuration) { const d = mp.getDuration(); if (isFinite(d) && d > 0) return d; } } catch (e) {}
    return v && isFinite(v.duration) ? v.duration : 0;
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
    const key = JSON.stringify([s.id, s.title, s.artist, s.playing, s.liked, s.volume, s.muted, s.repeat, s.shuffle, s.queue_sig]);
    const now = Date.now();
    if (force || key !== lastKey || (s.playing && now - lastSent > 2000)) {
      lastKey = key; lastSent = now;
      send("kt-state", s);
      lastQueueSig = s.queue_sig;
    }
    syncLyrics(s.position);
  }
  setInterval(() => tick(false), 1000);
  // volume changé dans YouTube Music : on prévient l'appli tout de suite (au plus toutes les 80 ms) pour que les compagnons suivent
  let volT = 0;
  document.addEventListener("volumechange", () => {
    if (volT) return;
    volT = setTimeout(() => { volT = 0; tick(true); }, 80);
  }, true);
  // « Je n'aime pas » : YouTube Music passe au morceau suivant tout de suite, on prévient l'appli au moment du clic
  document.addEventListener("click", (e) => {
    const b = e.target && e.target.closest && e.target.closest("ytmusic-like-button-renderer #button-shape-dislike, ytmusic-like-button-renderer .dislike");
    if (!b) return;
    const lk = $("ytmusic-player-bar ytmusic-like-button-renderer");
    if (lk && lk.getAttribute("like-status") === "DISLIKE") return; // on retire juste le « je n'aime pas »
    const md = navigator.mediaSession && navigator.mediaSession.metadata;
    send("kt-cmd", { cmd: "dislike-scene", title: (md && md.title) || "" });
  }, true);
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
  // Volume en douceur : on glisse du niveau actuel vers la cible en ~180 ms au lieu de sauter d'un coup.
  let rampRaf = 0;
  function getVol() {
    const mp = document.getElementById("movie_player"), v = video();
    try { if (mp && mp.getVolume) return mp.isMuted() ? 0 : mp.getVolume(); } catch (e) {}
    return v ? (v.muted ? 0 : v.volume * 100) : 100;
  }
  function setVol(vol) {
    const mp = document.getElementById("movie_player"), v = video();
    try { if (mp && mp.setVolume) { mp.setVolume(vol); if (vol > 0 && mp.isMuted()) mp.unMute(); } else if (v) { v.volume = vol / 100; v.muted = false; } } catch (e) {}
    const sl = $("ytmusic-player-bar #volume-slider");
    if (sl) { try { sl.value = vol; } catch (e) {} }
  }
  function rampVolume(target) {
    cancelAnimationFrame(rampRaf);
    const from = getVol(), t0 = performance.now(), dur = 180;
    if (Math.abs(target - from) < 1) { setVol(target); setTimeout(() => tick(true), 200); return; }
    ramping = true; rampTarget = target;
    const step = (now) => {
      const k = Math.min(1, (now - t0) / dur), e = 1 - Math.pow(1 - k, 3);
      setVol(Math.round(from + (target - from) * e));
      if (k < 1) rampRaf = requestAnimationFrame(step);
      else { ramping = false; setTimeout(() => tick(true), 120); }
    };
    rampRaf = requestAnimationFrame(step);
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
      case "shuffle": clickBar(".shuffle"); break;
      case "repeat": clickBar(".repeat"); break;
      case "like": case "dislike": {
        const r = $("ytmusic-player-bar ytmusic-like-button-renderer");
        const b = r && (r.querySelector(name === "like" ? "#button-shape-like button" : "#button-shape-dislike button") || r.querySelector(name === "like" ? ".like" : ".dislike"));
        if (b) b.click();
        break;
      }
      case "volume": rampVolume(Math.max(0, Math.min(100, Math.round(arg)))); return;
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
        el("button", { id: "kt-set-btn", title: "Espace KasumiTunes : paroles, stats, historique, thèmes, paramètres (Ctrl + ,)", onclick: (e) => { e.stopPropagation(); hubIsOpen() ? hubClose() : hubOpen("now"); } }, [ico("now", 18)]),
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
        if (ch.closest("ytmusic-player-bar, #kt-hub, ytmusic-player, #movie_player, #kt-lyrics, #kt-toast, tp-yt-paper-dialog, ytmusic-popup-container, #nav-bar-background, #guide-wrapper, #mini-guide-background")) continue;
        const r = ch.getBoundingClientRect();
        if (r.width < vw * 0.55 || r.height < vh * 0.35) continue;
        const cs = getComputedStyle(ch);
        const tag = ch.tagName;
        const paints = (cs.backgroundImage && cs.backgroundImage !== "none") ||
          (cs.backgroundColor && cs.backgroundColor !== "rgba(0, 0, 0, 0)" && cs.backgroundColor !== "transparent");
        // on ne cache jamais rien : on rend seulement transparent le fond peint par YouTube Music
        if (paints && tag !== "IMG" && tag !== "CANVAS" && tag !== "VIDEO" && !ch.querySelector(":scope > video")) {
          ch.style.setProperty("background-color", "transparent", "important");
          if (cs.backgroundImage && cs.backgroundImage.includes("gradient")) ch.style.setProperty("background-image", "none", "important");
        }
      }
    }
  }

  // ---------------------------------------------------------------- espace KasumiTunes (intégré à la fenêtre, façon Prism)
  // Statistiques, historique, thèmes, paramètres : un panneau dans la page au lieu de fenêtres séparées.
  // Construit uniquement avec des éléments DOM (Trusted Types). Les données arrivent par window.__kt.hubData().
  const NS = "http://www.w3.org/2000/svg";
  const IC = {
    now: "M9 18V5l12-2v13|M6 21a3 3 0 1 0 0-6 3 3 0 0 0 0 6z|M18 19a3 3 0 1 0 0-6 3 3 0 0 0 0 6z",
    stats: "M4 20V10|M10 20V4|M16 20v-7|M22 20H2",
    history: "M3 12a9 9 0 1 0 3-6.7L3 8|M3 3v5h5|M12 7v5l3 2",
    themes: "M12 22a10 10 0 1 1 10-10c0 2.5-2 3-3.5 3H16a2 2 0 0 0-1.5 3.3A2 2 0 0 1 12 22z|M7.5 11.5h.01|M10.5 7.5h.01|M15.5 8.5h.01",
    settings: "M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z|M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z",
    about: "M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20z|M12 16v-4|M12 8h.01",
    close: "M18 6 6 18|M6 6l12 12",
    prev: "M19 20 9 12l10-8v16z|M5 19V5",
    next: "M5 4l10 8-10 8V4z|M19 5v14",
    like: "M7 10v12|M15 5.9 14 10h5.8a2 2 0 0 1 2 2.4l-1.4 7A2 2 0 0 1 18.5 21H7V10l4.3-8.5A2.5 2.5 0 0 1 15 5.9z",
    dislike: "M17 14V2|M9 18.1 10 14H4.2a2 2 0 0 1-2-2.4l1.4-7A2 2 0 0 1 5.5 3H17v11l-4.3 8.5A2.5 2.5 0 0 1 9 18.1z",
    dl: "M12 3v12|M7 10l5 5 5-5|M5 21h14",
    mini: "M3 5h18v14H3z|M12 12h7v5h-7z",
    moon: "M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z",
    search: "M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14z|M20 20l-3.5-3.5",
    trash: "M4 7h16|M10 11v6|M14 11v6|M6 7l1 12a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-12|M9 7V4h6v3",
    plus: "M12 5v14|M5 12h14",
  };
  function ico(name, size = 18, fill = false) {
    const s = document.createElementNS(NS, "svg");
    s.setAttribute("viewBox", "0 0 24 24"); s.setAttribute("width", size); s.setAttribute("height", size);
    s.setAttribute("fill", fill ? "currentColor" : "none"); s.setAttribute("stroke", fill ? "none" : "currentColor");
    s.setAttribute("stroke-width", "2"); s.setAttribute("stroke-linecap", "round"); s.setAttribute("stroke-linejoin", "round");
    for (const d of (IC[name] || name).split("|")) { const p = document.createElementNS(NS, "path"); p.setAttribute("d", d); s.appendChild(p); }
    return s;
  }
  function playIco(playing, size) {
    const s = document.createElementNS(NS, "svg");
    s.setAttribute("viewBox", "0 0 24 24"); s.setAttribute("width", size); s.setAttribute("height", size); s.setAttribute("fill", "currentColor");
    const add = (tag, at) => { const e = document.createElementNS(NS, tag); for (const k in at) e.setAttribute(k, at[k]); s.appendChild(e); };
    if (playing) { add("rect", { x: 6, y: 5, width: 4, height: 14, rx: 1 }); add("rect", { x: 14, y: 5, width: 4, height: 14, rx: 1 }); }
    else add("path", { d: "M8 5.5v13a1 1 0 0 0 1.5.86l10.5-6.5a1 1 0 0 0 0-1.72L9.5 4.64A1 1 0 0 0 8 5.5z" });
    return s;
  }
  const clear = (n) => { while (n && n.firstChild) n.removeChild(n.firstChild); return n; };
  const mmss = (s) => { s = Math.max(0, Math.floor(s || 0)); return Math.floor(s / 60) + ":" + String(s % 60).padStart(2, "0"); };
  const durTxt = (s) => { const h = Math.floor(s / 3600), m = Math.round((s % 3600) / 60); return h ? `${h} h ${String(m).padStart(2, "0")}` : `${m} min`; };
  const bgArt = (e, url) => { if (url && /^https:\/\//.test(url)) e.style.backgroundImage = `url("${url.replace(/["\\]/g, "")}")`; return e; };
  const hubSend = (op, extra) => send("kt-hub", Object.assign({ op }, extra || {}));
  const hubCmd = (c, arg) => send("kt-cmd", arg === undefined ? { cmd: c } : { cmd: c, arg });

  const HUB_CSS = `
#kt-hub{position:fixed;left:0;right:0;top:0;bottom:72px;z-index:2050;display:grid;grid-template-columns:240px minmax(0,1fr);gap:12px;padding:12px;
  background:rgba(9,6,15,.62);backdrop-filter:blur(26px) saturate(1.25);color:#f4ecf2;font-family:"YouTube Sans",Roboto,"Segoe UI",system-ui,sans-serif;
  font-size:14px;animation:ktIn .18s ease-out;-webkit-font-smoothing:antialiased}
#kt-hub[hidden]{display:none}
@keyframes ktIn{from{opacity:0;transform:scale(.985)}}
#kt-hub *{box-sizing:border-box}
#kt-hub button{font:inherit;color:inherit;cursor:pointer}
#kt-hub .card{background:rgba(20,13,26,.66);border:1px solid rgba(255,255,255,.08);border-radius:16px}
.kh-side{display:flex;flex-direction:column;min-height:0;overflow:hidden}
.kh-brand{display:flex;align-items:center;gap:11px;padding:16px 16px 12px}
.kh-brand img{width:38px;height:38px;border-radius:11px}
.kh-brand b{display:block;font-size:16.5px;letter-spacing:.2px}
.kh-brand small{display:block;font-size:11.5px;color:#b9a8b6}
.kh-brand small i{font-style:normal;color:var(--kt-a1,#F07A1E)}
.kh-nav{display:flex;flex-direction:column;gap:2px;padding:4px 8px;flex:1;overflow:auto}
.kh-nav .sh{font-size:10.5px;font-weight:700;letter-spacing:1px;color:#a493a2;padding:12px 10px 5px;text-transform:uppercase}
.kh-nav button{display:flex;align-items:center;gap:11px;width:100%;text-align:left;background:transparent;border:0;padding:8px 10px;border-radius:10px;color:#ddd0da;font-size:14px}
.kh-nav button:hover{background:rgba(255,255,255,.07)}
.kh-nav button.on{background:linear-gradient(90deg,color-mix(in srgb,var(--kt-a1,#F07A1E) 30%,transparent),color-mix(in srgb,var(--kt-a2,#B3214F) 12%,transparent));color:#fff;box-shadow:inset 3px 0 0 var(--kt-a1,#F07A1E)}
.kh-nav button span{flex:1}
.kh-nav button em{font-style:normal;font-size:11.5px;color:#a493a2}
.kh-nav button .dot{width:8px;height:8px;border-radius:50%;background:var(--kt-a1,#F07A1E);box-shadow:0 0 8px var(--kt-a1,#F07A1E)}
.kh-mini{margin:8px 10px;padding:10px;border-radius:14px;background:rgba(0,0,0,.28);border:1px solid rgba(255,255,255,.07);cursor:pointer}
.kh-mini .r{display:flex;gap:10px;align-items:center}
.kh-mini .art{width:44px;height:44px;border-radius:9px;background:#2a1826 center/cover;flex:none}
.kh-mini .t{flex:1;min-width:0}
.kh-mini .t b{display:block;font-size:13px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.kh-mini .t span{display:block;font-size:11.5px;color:#b9a8b6;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.kh-mini .pp{width:34px;height:34px;border-radius:50%;border:0;background:#fff;color:#14090f;display:grid;place-items:center;flex:none}
.kh-mini .pb{height:3px;border-radius:3px;background:rgba(255,255,255,.12);margin-top:9px;overflow:hidden}
.kh-mini .pb i{display:block;height:100%;background:linear-gradient(90deg,var(--kt-a1,#F07A1E),var(--kt-a2,#B3214F))}
.kh-foot{display:flex;align-items:center;gap:6px;padding:8px 12px 12px;border-top:1px solid rgba(255,255,255,.07);font-size:12px;color:#a493a2}
.kh-foot .grow{flex:1}
.kh-ib{width:32px;height:32px;border:0;border-radius:9px;background:transparent;display:grid;place-items:center;color:#cdbfca;position:relative}
.kh-ib:hover{background:rgba(255,255,255,.08);color:#fff}
.kh-ib.on{color:var(--kt-a1,#F07A1E)}
.kh-main{display:flex;flex-direction:column;min-width:0;min-height:0}
.kh-head{display:flex;align-items:center;gap:12px;padding:4px 4px 12px}
.kh-head h2{margin:0;font-size:21px;font-weight:700;text-shadow:0 1px 8px #0008}
.kh-head .sub{color:#b9a8b6;font-size:13px}
.kh-head .grow{flex:1}
.kh-body{flex:1;min-height:0;overflow:auto;padding:0 2px 6px}
.kh-body::-webkit-scrollbar{width:10px}.kh-body::-webkit-scrollbar-thumb{background:rgba(255,255,255,.12);border-radius:10px;border:3px solid transparent;background-clip:padding-box}
.kh-seg{display:flex;padding:3px;border-radius:11px;background:rgba(0,0,0,.3);border:1px solid rgba(255,255,255,.08)}
.kh-seg button{border:0;background:transparent;padding:5px 12px;border-radius:8px;font-size:13px;color:#cdbfca}
.kh-seg button.on{background:linear-gradient(135deg,var(--kt-a1,#F07A1E),var(--kt-a2,#B3214F));color:#fff;font-weight:600}
.kh-btn{border:1px solid rgba(255,255,255,.12);background:rgba(255,255,255,.07);padding:7px 14px;border-radius:10px;font-size:13px;display:inline-flex;align-items:center;gap:7px}
.kh-btn:hover{background:rgba(255,255,255,.13)}
.kh-btn.primary{border:0;background:linear-gradient(135deg,var(--kt-a1,#F07A1E),var(--kt-a2,#B3214F));color:#fff;font-weight:600}
.kh-btn.danger{color:#fca5a5}
.kh-search{display:flex;align-items:center;gap:8px;height:36px;padding:0 11px;border-radius:11px;background:rgba(0,0,0,.3);border:1px solid rgba(255,255,255,.1);width:280px;color:#a493a2}
.kh-search input{flex:1;min-width:0;background:transparent;border:0;outline:none;color:#fff;font:inherit;font-size:13.5px}
/* en écoute */
.kh-now{display:grid;grid-template-columns:minmax(300px,1fr) minmax(300px,1.1fr);grid-template-rows:minmax(0,1fr);gap:12px;height:100%;min-height:460px}
.kh-hero{position:relative;overflow:hidden;padding:22px;display:flex;flex-direction:column;align-items:center;justify-content:center;text-align:center;min-height:0}
.kh-hero .blur{position:absolute;inset:-40px;background:center/cover;filter:blur(40px) saturate(1.4);opacity:.45}
.kh-hero>*:not(.blur){position:relative}
.kh-hero .art{width:min(260px,60%,34vh);aspect-ratio:1;flex:none;border-radius:18px;background:#2a1826 center/cover;box-shadow:0 24px 60px rgba(0,0,0,.55)}
.kh-hero h1{margin:20px 0 4px;font-size:24px;line-height:1.2;max-width:100%;overflow:hidden;text-overflow:ellipsis;display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical}
.kh-hero .who{color:#d6c6d2;font-size:14.5px;max-width:100%;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.kh-prog{display:flex;align-items:center;gap:10px;width:100%;max-width:440px;margin-top:20px;font-size:12px;color:#cdbfca;font-variant-numeric:tabular-nums}
.kh-prog .bar{flex:1;height:6px;border-radius:6px;background:rgba(255,255,255,.15);cursor:pointer;position:relative}
.kh-prog .bar i{position:absolute;inset:0 auto 0 0;border-radius:6px;background:linear-gradient(90deg,var(--kt-a1,#F07A1E),var(--kt-a2,#B3214F))}
.kh-ctl{display:flex;align-items:center;gap:10px;margin-top:14px}
.kh-ctl button{border:0;background:transparent;width:44px;height:44px;border-radius:50%;display:grid;place-items:center;color:#eadde6}
.kh-ctl button:hover{background:rgba(255,255,255,.1)}
.kh-ctl button.big{width:62px;height:62px;background:#fff;color:#14090f;box-shadow:0 10px 30px rgba(0,0,0,.4)}
.kh-ctl button.big:hover{background:#fff;transform:scale(1.04)}
.kh-ctl button.on{color:var(--kt-a1,#F07A1E)}
.kh-chips{display:flex;gap:8px;flex-wrap:wrap;justify-content:center;margin-top:16px}
.kh-side2{display:flex;flex-direction:column;min-height:0;overflow:hidden}
.kh-tabs{display:flex;gap:4px;padding:10px 10px 0}
.kh-tabs button{border:0;background:transparent;padding:8px 14px;border-radius:10px 10px 0 0;color:#b9a8b6;font-weight:600;font-size:13.5px;border-bottom:2px solid transparent}
.kh-tabs button.on{color:#fff;border-bottom-color:var(--kt-a1,#F07A1E)}
.kh-lyr{flex:1;min-height:0;overflow:auto;padding:16px 26px 40px;scroll-behavior:smooth}
.kh-lyr .l{color:rgba(255,255,255,.4);font-size:21px;line-height:1.45;font-weight:700;padding:6px 0;cursor:pointer;transition:color .25s,transform .25s;transform-origin:left}
.kh-lyr .l:hover{color:rgba(255,255,255,.75)}
.kh-lyr .l.on{color:#fff;transform:scale(1.035);text-shadow:0 0 22px var(--kt-a1,#F07A1E)}
.kh-lyr .l.past{color:rgba(255,255,255,.62)}
.kh-lyr .p{white-space:pre-wrap;color:rgba(255,255,255,.85);font-size:16px;line-height:1.7}
.kh-msg{color:#b9a8b6;font-size:13.5px;padding:24px 4px;text-align:center}
.kh-q{flex:1;min-height:0;overflow:auto;padding:8px}
.kh-row{display:flex;align-items:center;gap:12px;padding:7px 10px;border-radius:11px;cursor:default}
.kh-row.click{cursor:pointer}
.kh-row.click:hover{background:rgba(255,255,255,.06)}
.kh-row.cur{background:linear-gradient(90deg,color-mix(in srgb,var(--kt-a1,#F07A1E) 24%,transparent),transparent)}
.kh-row .n{width:22px;text-align:right;color:#a493a2;font-size:12.5px;font-variant-numeric:tabular-nums;flex:none}
.kh-row .art{width:42px;height:42px;border-radius:8px;background:#2a1826 center/cover;flex:none}
.kh-row .tx{flex:1;min-width:0}
.kh-row .tx b{display:block;font-size:13.5px;font-weight:600;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.kh-row .tx span{display:block;font-size:12px;color:#b9a8b6;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;margin-top:2px}
.kh-row .tx .bar{height:4px;border-radius:4px;margin-top:6px;background:linear-gradient(90deg,var(--kt-a1,#F07A1E),var(--kt-a2,#B3214F));opacity:.8}
.kh-row .c{color:#cdbfca;font-size:12.5px;font-variant-numeric:tabular-nums;flex:none}
/* stats */
.kh-kpis{display:grid;grid-template-columns:repeat(4,1fr);gap:10px}
.kh-kpi{padding:14px 16px}
.kh-kpi small{color:#a493a2;font-size:11px;font-weight:700;letter-spacing:.8px;text-transform:uppercase}
.kh-kpi b{display:block;font-size:26px;margin-top:4px;font-variant-numeric:tabular-nums}
.kh-kpi span{font-size:12px;color:#b9a8b6}
.kh-grid{display:grid;grid-template-columns:1.3fr 1fr;gap:10px;margin-top:10px}
.kh-card{padding:14px 16px;min-width:0}
.kh-card h3{margin:0 0 10px;font-size:12px;letter-spacing:.9px;text-transform:uppercase;color:var(--kt-a1,#F07A1E)}
.kh-bars{display:flex;align-items:flex-end;gap:4px;height:150px}
.kh-bars div{flex:1;display:flex;flex-direction:column;justify-content:flex-end;align-items:center;gap:5px;height:100%;min-width:0}
.kh-bars i{width:100%;border-radius:5px 5px 2px 2px;background:linear-gradient(180deg,var(--kt-a1,#F07A1E),var(--kt-a2,#B3214F));min-height:2px}
.kh-bars span{font-size:10px;color:#a493a2;white-space:nowrap}
.kh-day{font-size:12px;font-weight:700;letter-spacing:.6px;color:var(--kt-a1,#F07A1E);padding:14px 10px 4px;text-transform:uppercase}
/* thèmes */
.kh-themes{display:grid;grid-template-columns:repeat(auto-fill,minmax(210px,1fr));gap:12px}
.kh-th{position:relative;border:2px solid transparent;border-radius:16px;padding:0;overflow:hidden;background:rgba(20,13,26,.66);text-align:left}
.kh-th .img{height:130px;background:#2a1826 center/cover}
.kh-th .nm{padding:10px 12px;font-size:13.5px;font-weight:600}
.kh-th.on{border-color:var(--kt-a1,#F07A1E);box-shadow:0 0 0 3px color-mix(in srgb,var(--kt-a1,#F07A1E) 30%,transparent)}
.kh-th .x{position:absolute;top:8px;right:8px;width:28px;height:28px;border-radius:50%;border:0;background:rgba(0,0,0,.6);color:#fff}
.kh-th.add{display:grid;place-items:center;min-height:170px;border:2px dashed rgba(255,255,255,.18);color:#cdbfca;background:transparent}
.kh-th.add:hover{border-color:var(--kt-a1,#F07A1E);color:#fff}
/* paramètres */
.kh-sec{padding:6px 18px;margin-bottom:12px}
.kh-sec h3{margin:12px 0 2px;font-size:12px;letter-spacing:.9px;text-transform:uppercase;color:var(--kt-a1,#F07A1E)}
.kh-set{display:flex;align-items:center;gap:16px;padding:13px 0;border-bottom:1px solid rgba(255,255,255,.06)}
.kh-set:last-child{border-bottom:0}
.kh-set .lab{flex:1;min-width:0}
.kh-set .lab b{display:block;font-size:14px;font-weight:600}
.kh-set .lab small{display:block;font-size:12.5px;color:#b9a8b6;margin-top:3px;line-height:1.45}
.kh-set code{font:12px Consolas,"Cascadia Mono",monospace;background:rgba(0,0,0,.35);padding:2px 7px;border-radius:6px;color:#f5d0b5;user-select:all}
.kh-sw{width:44px;height:25px;border-radius:25px;background:rgba(255,255,255,.18);border:0;position:relative;flex:none;transition:background .2s}
.kh-sw::after{content:"";position:absolute;top:3px;left:3px;width:19px;height:19px;border-radius:50%;background:#fff;transition:transform .2s;box-shadow:0 1px 4px rgba(0,0,0,.4)}
.kh-sw.on{background:linear-gradient(135deg,var(--kt-a1,#F07A1E),var(--kt-a2,#B3214F))}
.kh-sw.on::after{transform:translateX(19px)}
.kh-txt{width:230px;background:rgba(0,0,0,.3);border:1px solid rgba(255,255,255,.12);border-radius:10px;color:#fff;padding:8px 11px;font:inherit;font-size:13px;outline:none}
.kh-txt:focus{border-color:var(--kt-a1,#F07A1E)}
.kh-range{width:200px;accent-color:var(--kt-a1,#F07A1E)}
.kh-keys{display:grid;grid-template-columns:auto 1fr;gap:5px 12px;margin-top:8px;font-size:12.5px;color:#cdbfca}
.kh-keys kbd{font:11.5px Consolas,monospace;background:rgba(0,0,0,.35);border:1px solid rgba(255,255,255,.12);border-radius:6px;padding:2px 7px;color:#fff;justify-self:start}
.kh-upd{display:flex;align-items:center;gap:16px;padding:18px}
.kh-upd .big{font-size:30px}
.kh-upd .t{flex:1}
.kh-upd .t b{display:block;font-size:16px}
.kh-upd .t small{display:block;color:#b9a8b6;margin-top:3px}
.kh-upd .pbar{height:5px;border-radius:5px;background:rgba(255,255,255,.12);margin-top:8px;overflow:hidden}
.kh-upd .pbar i{display:block;height:100%;background:linear-gradient(90deg,var(--kt-a1,#F07A1E),var(--kt-a2,#B3214F))}
.kh-pop{position:absolute;bottom:44px;left:6px;z-index:5;padding:6px;border-radius:12px;background:rgba(22,15,28,.98);border:1px solid rgba(255,255,255,.12);box-shadow:0 14px 40px rgba(0,0,0,.6);display:grid;grid-template-columns:repeat(3,64px);gap:4px}
.kh-pop b{grid-column:1/-1;font-size:11.5px;color:#a493a2;padding:2px 4px 4px}
.kh-pop button{border:0;background:rgba(255,255,255,.07);border-radius:8px;padding:6px 0;font-size:12px;font-weight:600}
.kh-pop button:hover{background:color-mix(in srgb,var(--kt-a1,#F07A1E) 35%,transparent)}
.kh-pop button.x{grid-column:1/-1;color:#fca5a5}
/* animations */
#kt-hub{--ease:cubic-bezier(.22,1,.36,1);--spring:cubic-bezier(.34,1.56,.64,1)}
#kt-hub.closing{animation:ktOut .18s ease-in both}
@keyframes ktOut{to{opacity:0;transform:scale(.985)}}
#kt-hub button{transition:background-color .18s var(--ease),color .18s,transform .18s var(--ease),box-shadow .25s var(--ease),border-color .18s}
#kt-hub button:active{transform:scale(.95)}
.kh-nav button:hover{transform:translateX(3px)}
.kh-nav button svg{transition:transform .25s var(--spring)}
.kh-nav button:hover svg,.kh-nav button.on svg{transform:scale(1.15)}
.kh-btn.primary:hover{transform:translateY(-1px);box-shadow:0 8px 22px color-mix(in srgb,var(--kt-a1,#F07A1E) 45%,transparent)}
.kh-body.kh-enter>*{animation:khUp .42s var(--ease) both}
.kh-body.kh-enter>*:nth-child(2){animation-delay:.05s}.kh-body.kh-enter>*:nth-child(3){animation-delay:.1s}.kh-body.kh-enter>*:nth-child(4){animation-delay:.15s}.kh-body.kh-enter>*:nth-child(n+5){animation-delay:.2s}
.kh-body.kh-enter .kh-kpi{animation:khUp .42s var(--ease) both}
.kh-body.kh-enter .kh-kpi:nth-child(2){animation-delay:.05s}.kh-body.kh-enter .kh-kpi:nth-child(3){animation-delay:.1s}.kh-body.kh-enter .kh-kpi:nth-child(4){animation-delay:.15s}
.kh-body.kh-enter .kh-card{animation:khUp .45s var(--ease) both;animation-delay:.12s}
.kh-body.kh-enter .kh-th{animation:khUp .4s var(--ease) both}
.kh-body.kh-enter .kh-bars i{transform-origin:bottom;animation:khBar .7s var(--ease) both;animation-delay:calc(var(--i,0) * 22ms + .15s)}
.kh-body.kh-enter .kh-row .tx .bar{animation:khFill .8s var(--ease) both;animation-delay:.2s}
@keyframes khUp{from{opacity:0;transform:translateY(10px)}}
@keyframes khBar{from{transform:scaleY(0)}}
@keyframes khFill{from{width:0}}
.kh-head h2{transition:opacity .2s}
.kh-kpi,.kh-card,.kh-th{transition:transform .25s var(--ease),box-shadow .25s var(--ease),border-color .2s}
.kh-kpi:hover,.kh-card:hover{transform:translateY(-2px);box-shadow:0 12px 28px rgba(0,0,0,.4)}
.kh-th:hover{transform:translateY(-4px) scale(1.01);box-shadow:0 16px 34px rgba(0,0,0,.5)}
.kh-th .img{transition:transform .5s var(--ease)}
.kh-th:hover .img{transform:scale(1.05)}
.kh-row{transition:background-color .18s,transform .18s var(--ease)}
.kh-row.click:hover{transform:translateX(3px)}
.kh-hero .art{animation:artIn .6s var(--spring) both}
@keyframes artIn{from{opacity:0;transform:scale(.88) rotate(-2deg)}}
.kh-hero .blur{animation:blurIn 1s ease both}
@keyframes blurIn{from{opacity:0}}
.kh-hero h1,.kh-hero .who{animation:khUp .45s var(--ease) both;animation-delay:.08s}
.kh-prog .bar i,.kh-mini .pb i{transition:width .55s linear}
.kh-ctl button.big{transition:transform .2s var(--spring),box-shadow .25s}
.kh-ctl button:hover{transform:scale(1.08)}
.kh-mini{transition:background-color .2s,transform .2s var(--ease)}
.kh-mini:hover{transform:translateY(-2px);background:rgba(0,0,0,.36)}
.kh-mini .art{transition:background-image .4s}
.kh-tabs button{transition:color .2s,border-color .25s var(--ease)}
.kh-q .kh-row{animation:khUp .3s var(--ease) both}
.kh-pop{animation:popIn .2s var(--spring) both;transform-origin:bottom left}
@keyframes popIn{from{opacity:0;transform:scale(.9) translateY(6px)}}
.kh-sw::after{transition:transform .3s var(--spring)}
#kt-toast{transition:opacity .3s var(--ease),transform .35s var(--spring)}
#kt-buttons button{transition:background-color .18s,opacity .18s,transform .18s cubic-bezier(.34,1.56,.64,1)}
#kt-buttons button:hover{transform:scale(1.12)}
#kt-lyrics:not([hidden]){animation:khUp .35s cubic-bezier(.22,1,.36,1) both}
@media (prefers-reduced-motion:reduce){#kt-hub *,#kt-hub{animation-duration:.01ms!important;transition-duration:.01ms!important}}
@media (max-width:1000px){#kt-hub{grid-template-columns:64px minmax(0,1fr)}.kh-brand div,.kh-nav button span,.kh-nav button em,.kh-nav .sh,.kh-mini,.kh-foot .lbl{display:none}.kh-brand{justify-content:center;padding:14px 0}.kh-nav button{justify-content:center}.kh-foot{flex-direction:column}.kh-now{grid-template-columns:1fr;grid-template-rows:auto 420px;height:auto}.kh-kpis{grid-template-columns:repeat(2,1fr)}.kh-grid{grid-template-columns:1fr}}
`;

  const PAGES = [
    ["now", "En écoute"], ["stats", "Statistiques"], ["history", "Historique"],
    ["themes", "Thèmes"], ["settings", "Paramètres"], ["about", "Mises à jour & infos"],
  ];
  const H = { root: null, page: "now", D: { settings: {}, history: null, themes: [] }, days: 7, q: "", tab: "lyrics", refs: {}, nowKey: "", statusT: 0 };

  function hubBuild() {
    if (H.root && document.body.contains(H.root)) return;
    style("kt-hub-css", HUB_CSS);
    const nav = el("nav", { class: "kh-nav" });
    for (const [id, name] of PAGES) {
      if (id === "themes") nav.appendChild(el("div", { class: "sh", text: "Personnaliser" }));
      const b = el("button", { "data-p": id, onclick: () => hubShow(id) }, [ico(id), el("span", { text: name }), el("em")]);
      nav.appendChild(b);
    }
    const icon = el("img", { alt: "" });
    const mini = el("div", { class: "kh-mini", title: "Ouvrir « En écoute »", onclick: () => hubShow("now") }, [
      el("div", { class: "r" }, [el("div", { class: "art" }), el("div", { class: "t" }, [el("b"), el("span")]),
        el("button", { class: "pp", title: "Lecture / Pause", onclick: (e) => { e.stopPropagation(); cmd("toggle"); } })]),
      el("div", { class: "pb" }, [el("i")]),
    ]);
    const moon = el("button", { class: "kh-ib", title: "Minuteur de sommeil", onclick: (e) => { e.stopPropagation(); sleepMenu(); } }, [ico("moon", 17)]);
    const foot = el("div", { class: "kh-foot" }, [moon, el("span", { class: "lbl sl" }), el("span", { class: "grow" }), el("span", { class: "lbl ver" })]);
    const side = el("aside", { class: "kh-side card" }, [
      el("div", { class: "kh-brand" }, [icon, el("div", {}, [el("b", { text: "KasumiTunes" }), el("small", {}, [document.createTextNode("Béatrix "), el("i", { text: "&" }), document.createTextNode(" Kasumi edition")])])]),
      nav, mini, foot,
    ]);
    const head = el("div", { class: "kh-head" }, [el("h2"), el("span", { class: "sub" }), el("span", { class: "grow" }), el("div", { class: "tools", style: "display:flex;gap:8px;align-items:center" }),
      el("button", { class: "kh-ib", title: "Fermer (Échap)", onclick: () => hubClose() }, [ico("close", 18)])]);
    const bodyEl = el("div", { class: "kh-body" });
    H.root = el("div", { id: "kt-hub", hidden: "" }, [side, el("section", { class: "kh-main" }, [head, bodyEl])]);
    H.root.addEventListener("keydown", (e) => e.stopPropagation());
    H.root.addEventListener("keyup", (e) => e.stopPropagation());
    H.root.addEventListener("keypress", (e) => e.stopPropagation());
    H.refs = { nav, icon, mini, foot, moon, head, body: bodyEl };
    document.body.appendChild(H.root);
  }
  function sleepMenu() {
    const f = H.refs.foot;
    const old = f.querySelector(".kh-pop");
    if (old) { old.remove(); return; }
    const pop = el("div", { class: "kh-pop" }, [el("b", { text: "Arrêter la musique…" })]);
    for (const m of [15, 30, 45, 60, 90, 120]) pop.appendChild(el("button", { text: m + " min", onclick: () => { hubCmd("sleep", m); pop.remove(); setTimeout(() => hubSend("status"), 300); } }));
    pop.appendChild(el("button", { style: "grid-column:1/-1", text: "À la fin du morceau", onclick: () => { hubCmd("sleep", -1); pop.remove(); setTimeout(() => hubSend("status"), 300); } }));
    if (H.D.sleep) pop.appendChild(el("button", { class: "x", text: "Annuler le minuteur", onclick: () => { hubCmd("sleep", 0); pop.remove(); setTimeout(() => hubSend("status"), 300); } }));
    f.style.position = "relative";
    f.appendChild(pop);
    setTimeout(() => document.addEventListener("click", function off(e) { if (!pop.contains(e.target)) { pop.remove(); document.removeEventListener("click", off, true); } }, true), 0);
  }
  function placeHub() {
    const bar = $("ytmusic-player-bar");
    let b = 0;
    if (bar) { const r = bar.getBoundingClientRect(); if (r.height > 20 && r.top < innerHeight) b = Math.max(0, innerHeight - r.top); }
    H.root.style.bottom = b + "px";
  }
  function hubOpen(page) {
    hubBuild();
    clearTimeout(H.closeT);
    H.root.classList.remove("closing");
    H.root.hidden = false;
    placeHub();
    hubShow(page || H.page || "now");
    hubSend("load");
    clearInterval(H.statusT);
    H.statusT = setInterval(() => { if (H.root.hidden) return clearInterval(H.statusT); hubSend("status"); }, 4000);
    const b = document.getElementById("kt-set-btn"); if (b) b.classList.add("on");
  }
  function hubClose() {
    if (!H.root || H.root.hidden) return;
    H.root.classList.add("closing");
    H.closeT = setTimeout(() => { H.root.classList.remove("closing"); H.root.hidden = true; }, 170);
    clearInterval(H.statusT);
    const b = document.getElementById("kt-set-btn"); if (b) b.classList.remove("on");
  }
  const hubIsOpen = () => !!(H.root && !H.root.hidden);
  let enterT = 0;
  function hubShow(page) {
    H.page = page;
    H.nowKey = "";
    for (const b of H.refs.nav.querySelectorAll("button")) b.classList.toggle("on", b.dataset.p === page);
    const B = H.refs.body;
    B.classList.remove("kh-enter"); void B.offsetWidth; B.classList.add("kh-enter");
    clearTimeout(enterT); enterT = setTimeout(() => B.classList.remove("kh-enter"), 1100);
    renderPage(true);
    B.scrollTop = 0;
  }
  function setHead(title, sub) {
    const h = H.refs.head;
    h.querySelector("h2").textContent = title;
    h.querySelector(".sub").textContent = sub || "";
    return clear(h.querySelector(".tools"));
  }
  function hubSet(k, v) {
    H.D.settings[k] = v;
    hubSend("set", { set: { [k]: v } });
    renderPage(false);
  }
  function renderSide() {
    const D = H.D, R = H.refs;
    if (D.icon && R.icon.getAttribute("src") !== D.icon) R.icon.setAttribute("src", D.icon);
    const histB = R.nav.querySelector('[data-p="history"] em'); if (histB) histB.textContent = D.historyCount ? String(D.historyCount) : "";
    const ab = R.nav.querySelector('[data-p="about"]');
    if (ab) { const has = !!D.update; let d = ab.querySelector(".dot"); if (has && !d) ab.appendChild(el("i", { class: "dot" })); if (!has && d) d.remove(); }
    R.foot.querySelector(".ver").textContent = D.version ? "v" + D.version : "";
    const sl = D.sleep || 0;
    R.foot.querySelector(".sl").textContent = sl > 0 ? "Arrêt dans " + mmss(sl) : sl < 0 ? "Arrêt fin du morceau" : "";
    R.moon.classList.toggle("on", !!sl);
  }
  function tickHub() {
    if (!hubIsOpen()) return;
    placeHub();
    const s = state(), R = H.refs, m = R.mini;
    bgArt(m.querySelector(".art"), s.art);
    m.querySelector(".t b").textContent = s.title || "Rien en lecture";
    m.querySelector(".t span").textContent = s.artist || "";
    const pp = m.querySelector(".pp"); if (pp.dataset.p !== String(s.playing)) { pp.dataset.p = String(s.playing); clear(pp).appendChild(playIco(s.playing, 16)); }
    m.querySelector(".pb i").style.width = (s.duration ? (s.position / s.duration) * 100 : 0) + "%";
    if (H.page === "now") tickNow(s);
  }

  // ---------- En écoute
  function renderNow() {
    const s = state();
    setHead("En écoute", s.album || "");
    const B = clear(H.refs.body);
    const art = bgArt(el("div", { class: "art" }), s.art), blur = bgArt(el("div", { class: "blur" }), s.art);
    const fill = el("i"), cur = el("span", { text: mmss(s.position) }), tot = el("span", { text: mmss(s.duration) });
    const bar = el("div", { class: "bar", title: "Clique pour te déplacer dans le morceau", onclick: (e) => { const r = bar.getBoundingClientRect(); const v = state(); if (v.duration) cmd("seek", ((e.clientX - r.left) / r.width) * v.duration); } }, [fill]);
    const pbtn = el("button", { class: "big", title: "Lecture / Pause", onclick: () => cmd("toggle") });
    const like = el("button", { title: "J'aime", onclick: () => cmd("like") }, [ico("like", 20)]);
    const dis = el("button", { title: "Je n'aime pas", onclick: () => cmd("dislike") }, [ico("dislike", 20)]);
    const chips = el("div", { class: "kh-chips" });
    if (opts.dl) chips.appendChild(el("button", { class: "kh-btn", onclick: () => hubCmd("kasumidl") }, [ico("dl", 15), document.createTextNode("MP3 avec KasumiDL")]));
    chips.appendChild(el("button", { class: "kh-btn", onclick: () => hubCmd("mini") }, [ico("mini", 15), document.createTextNode("Lecteur compact")]));
    chips.appendChild(el("button", { class: "kh-btn", onclick: (e) => { e.stopPropagation(); sleepMenu(); } }, [ico("moon", 15), document.createTextNode("Minuteur")]));
    const hero = el("div", { class: "kh-hero card" }, [blur, art,
      el("h1", { text: s.title || "Rien en lecture" }),
      el("div", { class: "who", text: [s.artist, s.album].filter(Boolean).join(" · ") || "Lance un morceau dans YouTube Music" }),
      el("div", { class: "kh-prog" }, [cur, bar, tot]),
      el("div", { class: "kh-ctl" }, [dis, el("button", { title: "Précédent", onclick: () => cmd("prev") }, [ico("prev", 22)]), pbtn,
        el("button", { title: "Suivant", onclick: () => cmd("next") }, [ico("next", 22)]), like]),
      chips,
    ]);
    const tabs = el("div", { class: "kh-tabs" });
    const pane = el("div", { style: "flex:1;min-height:0;display:flex;flex-direction:column" });
    for (const [id, name] of [["lyrics", "Paroles"], ["queue", "File d'attente"]]) {
      tabs.appendChild(el("button", { class: H.tab === id ? "on" : "", text: name, onclick: () => { H.tab = id; renderNow(); } }));
    }
    const right = el("div", { class: "kh-side2 card" }, [tabs, pane]);
    B.appendChild(el("div", { class: "kh-now" }, [hero, right]));
    H.refs.now = { fill, cur, tot, pbtn, like, dis, pane, lyrBox: null, cur_i: -2 };
    if (H.tab === "lyrics") {
      if (!opts.lyrics) pane.appendChild(el("div", { class: "kh-msg", text: "Les paroles sont désactivées (Paramètres › Lecture)." }));
      else {
        if (!lyrics.status || lyrics.key !== s.id) send("kt-cmd", { cmd: "lyrics" });
        const box = el("div", { class: "kh-lyr" });
        if (lyrics.status === "ok") lyrics.synced.forEach((ln) => box.appendChild(el("div", { class: "l", text: ln.text || "♪", onclick: () => cmd("seek", ln.t) })));
        else if (lyrics.status === "plain") box.appendChild(el("div", { class: "p", text: lyrics.plain }));
        else box.appendChild(el("div", { class: "kh-msg", text: lyrics.status === "loading" || !lyrics.status ? "Recherche des paroles…" : "Pas de paroles trouvées pour ce morceau." }));
        pane.appendChild(box);
        H.refs.now.lyrBox = box;
      }
    } else {
      const q = queue().items, box = el("div", { class: "kh-q" });
      if (!q.length) box.appendChild(el("div", { class: "kh-msg", text: "La file d'attente apparaît quand une liste ou une radio est lancée." }));
      q.forEach((it, i) => box.appendChild(el("div", { class: "kh-row click" + (it.current ? " cur" : ""), onclick: () => cmd("queue-play", i) }, [
        el("span", { class: "n", text: it.current ? "▶" : String(i + 1) }), bgArt(el("div", { class: "art" }), it.art),
        el("div", { class: "tx" }, [el("b", { text: it.title }), el("span", { text: it.artist })]), el("span", { class: "c", text: it.dur }),
      ])));
      pane.appendChild(box);
      const c = box.querySelector(".cur"); if (c) setTimeout(() => c.scrollIntoView({ block: "center" }), 50);
    }
    H.nowKey = [s.id, s.title, lyrics.status, lyrics.key, H.tab, H.tab === "queue" ? queue().sig : ""].join("|");
    tickNow(s);
  }
  function tickNow(s) {
    const key = [s.id, s.title, lyrics.status, lyrics.key, H.tab, H.tab === "queue" ? queue().sig : ""].join("|");
    if (key !== H.nowKey) return renderNow();
    const N = H.refs.now; if (!N) return;
    N.fill.style.width = (s.duration ? (s.position / s.duration) * 100 : 0) + "%";
    N.cur.textContent = mmss(s.position); N.tot.textContent = mmss(s.duration);
    if (N.pbtn.dataset.p !== String(s.playing)) { N.pbtn.dataset.p = String(s.playing); clear(N.pbtn).appendChild(playIco(s.playing, 26)); }
    N.like.classList.toggle("on", s.liked === "LIKE"); N.dis.classList.toggle("on", s.liked === "DISLIKE");
    if (N.lyrBox && lyrics.status === "ok") {
      let i = -1;
      for (let k = 0; k < lyrics.synced.length; k++) { if (lyrics.synced[k].t <= s.position + 0.25) i = k; else break; }
      if (i !== N.cur_i) {
        N.cur_i = i;
        const rows = N.lyrBox.children;
        for (let k = 0; k < rows.length; k++) { rows[k].classList.toggle("on", k === i); rows[k].classList.toggle("past", k < i); }
        if (i >= 0 && rows[i]) N.lyrBox.scrollTop = rows[i].offsetTop - N.lyrBox.clientHeight / 2 + rows[i].clientHeight / 2;
      }
    }
  }

  // ---------- Statistiques
  function listRow(n, art, title, sub, right, frac, onclick) {
    const tx = el("div", { class: "tx" }, [el("b", { text: title }), el("span", { text: sub })]);
    if (frac != null) tx.appendChild(el("div", { class: "bar", style: `width:${Math.max(4, frac * 100)}%` }));
    return el("div", { class: "kh-row" + (onclick ? " click" : ""), onclick: onclick || (() => {}) }, [
      el("span", { class: "n", text: String(n) }), bgArt(el("div", { class: "art" }), art), tx, el("span", { class: "c", text: right || "" })]);
  }
  const playId = (id) => { if (id) { hubClose(); location.href = "https://music.youtube.com/watch?v=" + encodeURIComponent(id); } };
  function needHistory(B) {
    if (H.D.history) return false;
    B.appendChild(el("div", { class: "kh-msg", text: "Chargement de l'historique…" }));
    return true;
  }
  function renderStats() {
    const tools = setHead("Statistiques", "");
    const seg = el("div", { class: "kh-seg" });
    for (const [d, l] of [[7, "7 jours"], [30, "30 jours"], [0, "Tout"]]) seg.appendChild(el("button", { class: H.days === d ? "on" : "", text: l, onclick: () => { H.days = d; renderPage(true); } }));
    tools.appendChild(seg);
    const B = clear(H.refs.body);
    if (needHistory(B)) return;
    if (!H.D.settings.history) B.appendChild(el("div", { class: "kh-msg card", style: "margin-bottom:10px", text: "L'historique d'écoute est désactivé : active-le dans Paramètres › Historique pour remplir tes stats." }));
    const since = H.days ? Date.now() / 1000 - H.days * 86400 : 0;
    const L = H.D.history.filter((h) => h.at >= since);
    const tracks = new Map(), artists = new Map();
    let time = 0;
    for (const h of L) {
      time += h.dur || 0;
      const k = h.id || h.title + "|" + h.artist;
      const t = tracks.get(k) || { n: 0, h }; t.n++; tracks.set(k, t);
      const a = artists.get(h.artist) || { n: 0, art: h.art, time: 0 }; a.n++; a.time += h.dur || 0; artists.set(h.artist, a);
    }
    const kpi = (l, v, sub) => el("div", { class: "kh-kpi card" }, [el("small", { text: l }), el("b", { text: v }), el("span", { text: sub })]);
    const per = H.days ? `sur ${H.days} jours` : "depuis le début";
    B.appendChild(el("div", { class: "kh-kpis" }, [
      kpi("Temps d'écoute", durTxt(time), per),
      kpi("Écoutes", String(L.length), L.length ? "⌀ " + durTxt(time / Math.max(1, H.days || Math.ceil((Date.now() / 1000 - (L[0] ? L[0].at : 0)) / 86400) || 1)) + " par jour" : "—"),
      kpi("Titres différents", String(tracks.size), tracks.size ? `${Math.round((tracks.size / Math.max(1, L.length)) * 100)} % de découvertes` : "—"),
      kpi("Artistes", String(artists.size), artists.size ? "Top : " + ([...artists.entries()].sort((a, b) => b[1].n - a[1].n)[0][0] || "—") : "—"),
    ]));
    // par jour / par mois
    const buckets = [];
    if (H.days) {
      for (let i = H.days - 1; i >= 0; i--) { const d = new Date(); d.setHours(0, 0, 0, 0); d.setDate(d.getDate() - i);
        buckets.push({ t0: d / 1000, t1: d / 1000 + 86400, l: H.days <= 7 ? d.toLocaleDateString("fr-FR", { weekday: "short" }) : i % 5 === 0 ? d.getDate() + "/" + (d.getMonth() + 1) : "" }); }
    } else {
      for (let i = 11; i >= 0; i--) { const d = new Date(); d.setHours(0, 0, 0, 0); d.setDate(1); d.setMonth(d.getMonth() - i); const e = new Date(d); e.setMonth(e.getMonth() + 1);
        buckets.push({ t0: d / 1000, t1: e / 1000, l: d.toLocaleDateString("fr-FR", { month: "short" }) }); }
    }
    for (const b of buckets) { const x = L.filter((h) => h.at >= b.t0 && h.at < b.t1); b.v = x.reduce((a, h) => a + (h.dur || 0), 0); b.n = x.length; }
    const mx = Math.max(1, ...buckets.map((b) => b.v));
    const bars = el("div", { class: "kh-bars" }, buckets.map((b, bi) => el("div", { title: `${durTxt(b.v)} · ${b.n} écoute${b.n > 1 ? "s" : ""}` }, [el("i", { style: `--i:${bi};height:${(b.v / mx) * 100}%;${b.v ? "" : "opacity:.25"}` }), el("span", { text: b.l })])));
    const hours = new Array(24).fill(0); for (const h of L) hours[new Date(h.at * 1000).getHours()]++;
    const mh = Math.max(1, ...hours);
    const hb = el("div", { class: "kh-bars", style: "height:120px;gap:2px" }, hours.map((v, i) => el("div", { title: `${i} h : ${v} écoute${v > 1 ? "s" : ""}` }, [el("i", { style: `--i:${i};height:${(v / mh) * 100}%;${v ? "" : "opacity:.25"}` }), el("span", { text: i % 6 === 0 ? i + "h" : "" })])));
    const ta = [...artists.entries()].sort((a, b) => b[1].n - a[1].n).slice(0, 10), mxa = ta.length ? ta[0][1].n : 1;
    const tt = [...tracks.values()].sort((a, b) => b.n - a.n).slice(0, 10), mxt = tt.length ? tt[0].n : 1;
    const empty = (t) => el("div", { class: "kh-msg", text: t });
    B.appendChild(el("div", { class: "kh-grid" }, [
      el("div", { class: "kh-card card" }, [el("h3", { text: H.days ? "Temps d'écoute par jour" : "Par mois" }), bars]),
      el("div", { class: "kh-card card" }, [el("h3", { text: "Heures préférées" }), hb]),
      el("div", { class: "kh-card card" }, [el("h3", { text: "Top artistes" }), ...(ta.length ? ta.map(([n, a], i) => listRow(i + 1, a.art, n || "Inconnu", durTxt(a.time), a.n + "×", a.n / mxa)) : [empty("Rien sur cette période.")])]),
      el("div", { class: "kh-card card" }, [el("h3", { text: "Top titres" }), ...(tt.length ? tt.map((t, i) => listRow(i + 1, t.h.art, t.h.title, t.h.artist, t.n + "×", t.n / mxt, () => playId(t.h.id))) : [empty("Écoute un peu de musique 🎧")])]),
    ]));
  }

  // ---------- Historique
  function renderHistory() {
    const tools = setHead("Historique", H.D.history ? `${H.D.history.length} écoutes` : "");
    const inp = el("input", { placeholder: "Rechercher un titre, un artiste…", spellcheck: "false" });
    inp.value = H.q;
    inp.addEventListener("input", () => { H.q = inp.value; fillHistory(); });
    tools.appendChild(el("label", { class: "kh-search" }, [ico("search", 16), inp]));
    tools.appendChild(el("button", { class: "kh-btn danger", title: "Effacer tout l'historique", onclick: () => { if (confirm("Effacer tout l'historique d'écoute ?")) hubSend("history-clear"); } }, [ico("trash", 15), document.createTextNode("Effacer")]));
    const B = clear(H.refs.body);
    if (needHistory(B)) return;
    H.refs.histList = el("div", { class: "card", style: "padding:6px 8px" });
    B.appendChild(H.refs.histList);
    fillHistory();
  }
  function fillHistory() {
    const R = clear(H.refs.histList);
    if (!R || !H.D.history) return;
    const q = H.q.trim().toLowerCase();
    let list = [...H.D.history].reverse();
    if (q) list = list.filter((h) => (h.title + " " + h.artist + " " + h.album).toLowerCase().includes(q));
    if (!list.length) { R.appendChild(el("div", { class: "kh-msg", text: q ? `Rien ne correspond à « ${H.q} ».` : H.D.settings.history ? "Aucune écoute pour l'instant 🎧" : "L'historique est désactivé (Paramètres › Historique)." })); return; }
    let lastDay = "";
    for (const h of list.slice(0, 300)) {
      const d = new Date(h.at * 1000);
      const day = d.toLocaleDateString("fr-FR", { weekday: "long", day: "numeric", month: "long" });
      if (day !== lastDay) { lastDay = day; R.appendChild(el("div", { class: "kh-day", text: day })); }
      R.appendChild(listRow(d.toLocaleTimeString("fr-FR", { hour: "2-digit", minute: "2-digit" }), h.art, h.title, h.artist + (h.album ? " · " + h.album : ""), h.dur ? mmss(h.dur) : "", null, () => playId(h.id)));
    }
    R.querySelectorAll(".n").forEach((n) => (n.style.width = "42px"));
  }

  // ---------- Thèmes
  function renderThemes() {
    setHead("Thèmes", "Le fond et les couleurs de YouTube Music");
    const B = clear(H.refs.body), S = H.D.settings;
    const g = el("div", { class: "kh-themes" });
    for (const t of H.D.themes || []) {
      const img = el("div", { class: "img" });
      if (t.thumb) img.style.backgroundImage = `url("${String(t.thumb).replace(/["\\]/g, "")}")`;
      else img.style.background = t.id === "aucun" ? "linear-gradient(135deg,#212121,#0f0f0f)" : `linear-gradient(135deg,${t.a1},${t.a2})`;
      const b = el("button", { class: "kh-th" + (t.id === S.theme ? " on" : ""), title: t.name, onclick: () => { hubSet("theme", t.id); } }, [img, el("div", { class: "nm", text: (t.id === S.theme ? "✓ " : "") + t.name })]);
      if (t.custom) b.appendChild(el("button", { class: "x", title: "Supprimer ce thème", text: "✕", onclick: (e) => { e.stopPropagation(); if (confirm(`Supprimer le thème « ${t.name} » ?`)) hubSend("theme-remove", { id: t.id }); } }));
      g.appendChild(b);
    }
    g.appendChild(el("button", { class: "kh-th add", title: "Ajouter ton image comme thème", onclick: () => { toast("Choisis une image…"); hubSend("theme-add"); } }, [
      el("div", { style: "display:grid;justify-items:center;gap:8px" }, [ico("plus", 28), el("span", { text: "Ton image" })])]));
    B.appendChild(g);
    const val = el("span", { style: "width:46px;text-align:right;color:#b9a8b6", text: (S.dim ?? 55) + " %" });
    const r = el("input", { type: "range", min: "0", max: "100", step: "5", class: "kh-range" });
    r.value = S.dim ?? 55;
    r.addEventListener("input", () => (val.textContent = r.value + " %"));
    r.addEventListener("change", () => hubSet("dim", Number(r.value)));
    B.appendChild(el("div", { class: "kh-sec card", style: "margin-top:14px" }, [setRow("Assombrir l'image de fond", "Plus sombre = texte plus lisible.", [r, val])]));
  }

  // ---------- Paramètres
  function setRow(title, desc, ctl, extra) {
    const lab = el("div", { class: "lab" }, [el("b", { text: title })]);
    if (desc) lab.appendChild(el("small", { text: desc }));
    if (extra) lab.appendChild(extra);
    return el("div", { class: "kh-set" }, [lab, ...(Array.isArray(ctl) ? ctl : ctl ? [ctl] : [])]);
  }
  const sw = (k) => el("button", { class: "kh-sw" + (H.D.settings[k] ? " on" : ""), title: H.D.settings[k] ? "Activé" : "Désactivé", onclick: () => hubSet(k, !H.D.settings[k]) });
  const swRow = (k, title, desc, extra) => setRow(title, desc, sw(k), extra);
  const sec = (title, rows) => el("div", { class: "kh-sec card" }, [el("h3", { text: title }), ...rows]);
  function renderSettings() {
    setHead("Paramètres", "");
    const B = clear(H.refs.body), D = H.D;
    if (!D.version) { B.appendChild(el("div", { class: "kh-msg", text: "Chargement…" })); return; }
    const did = el("input", { class: "kh-txt", placeholder: "ex. 1312345678901234567", spellcheck: "false" });
    did.value = D.settings.discord_id || "";
    did.addEventListener("change", () => { hubSet("discord_id", did.value.trim()); toast("Enregistré ✓"); });
    const steps = el("small", { text: "discord.com/developers/applications › New Application « KasumiTunes » › copie l'Application ID. Optionnel : ajoute le chibi dans Rich Presence › Art Assets." });
    const keys = el("div", { class: "kh-keys" });
    for (const [k, l] of [["Ctrl Alt Espace", "Lecture / Pause"], ["Ctrl Alt → / ←", "Suivant / Précédent"], ["Ctrl Alt ↑ / ↓", "Volume + / −"], ["Ctrl Alt L", "J'aime"], ["Ctrl Alt M", "Lecteur compact"]]) { keys.appendChild(el("kbd", { text: k })); keys.appendChild(el("span", { text: l })); }
    const base = `http://127.0.0.1:${D.port || PORT}/obs`;
    const urls = el("small", {});
    for (const [u, l] of [[base, "carte simple"], [base + "?lyrics=1", "avec la ligne de paroles"], [base + "?compact=1&pos=right", "compacte, à droite"]]) {
      urls.appendChild(el("div", { style: "margin-top:6px" }, [el("code", { text: u, title: "Clique pour copier", onclick: () => navigator.clipboard.writeText(u).then(() => toast("Adresse copiée ✓")).catch(() => {}) }), document.createTextNode("  " + l)]));
    }
    B.appendChild(sec("Lecture", [
      swRow("lyrics", "Paroles synchronisées", "Bouton 🎤 dans la barre de lecture et onglet Paroles ici. Paroles de LRCLIB qui défilent avec la musique."),
      swRow("notify_track", "Notification à chaque morceau", "Une bulle Windows avec le titre, seulement quand la fenêtre n'est pas devant toi."),
      swRow("kasumidl", "Bouton « MP3 avec KasumiDL »", "⬇ dans la barre de lecture : le morceau part en MP3 dans KasumiDL."),
    ]));
    B.appendChild(sec("Discord", [
      swRow("discord", "Afficher le morceau sur Discord", "« Écoute KasumiTunes » avec le titre, l'artiste, la pochette et le temps."),
      setRow("ID de l'application Discord", "Le nom affiché sur ton profil vient de cette application.", did, steps),
      swRow("discord_hide_paused", "Masquer quand la musique est en pause", ""),
    ]));
    B.appendChild(sec("Démarrage & fenêtre", [
      swRow("autostart", "Lancer au démarrage de Windows", "KasumiTunes s'ouvre avec ta session."),
      swRow("start_minimized", "Démarrer réduit près de l'horloge", "Pas de grande fenêtre au démarrage : clic sur l'icône pour le lecteur compact."),
      swRow("close_to_tray", "Fermer = réduire près de l'horloge", "La musique continue quand tu fermes la fenêtre. Pour quitter : clic droit sur l'icône › Quitter."),
      swRow("taskbar_progress", "Progression dans la barre des tâches", "L'icône se remplit au fil du morceau (jaune en pause)."),
      swRow("mini_on_top", "Lecteur compact toujours visible", "Reste au-dessus des autres fenêtres."),
    ]));
    const seg = (k, opts) => { const box = el("div", { class: "kh-seg" }); for (const [v, l] of opts) box.appendChild(el("button", { class: D.settings[k] === v ? "on" : "", text: l, onclick: () => hubSet(k, v) })); return box; };
    const bvol = el("input", { type: "range", min: "0", max: "100", step: "5", class: "kh-range" }); bvol.value = D.settings.buddy_volume ?? 50;
    const bval = el("span", { style: "width:46px;text-align:right;color:#b9a8b6", text: (D.settings.buddy_volume ?? 50) + " %" });
    bvol.addEventListener("input", () => (bval.textContent = bvol.value + " %"));
    bvol.addEventListener("change", () => hubSet("buddy_volume", Number(bvol.value)));
    const tests = el("div", { style: "display:flex;gap:6px;flex-wrap:wrap" });
    ["J'aime", "Pause", "Morceau", "Volume à fond", "Dodo"].forEach((l, i) => tests.appendChild(el("button", { class: "kh-btn", text: l, onclick: () => { hubCmd("buddy-test", i); toast("Regarde en bas de l'écran 👀"); } })));
    const brows = [swRow("buddy", "Béatrix et Kasumi au coin de l'écran", "Elles réagissent à la musique en chibi : lecture, pause, suivant, j'aime, volume, paroles, minuteur… Les clics passent au travers, et elles se cachent pendant les jeux en plein écran.")];
    if (D.settings.buddy) {
      brows.push(setRow("Onomatopées", "Le gros mot qui jaillit à côté d'elles.", seg("buddy_sfx", [["melange", "Mélange"], ["manga", "Manga"], ["comics", "Comics"], ["none", "Aucune"]])));
      brows.push(swRow("buddy_sound", "Petits bruitages", "Pop, whoosh, carillon… par-dessus ta musique, donc désactivés au départ."));
      if (D.settings.buddy_sound) brows.push(setRow("Volume des bruitages", "", [bvol, bval]));
      brows.push(setRow("Coin de l'écran", "", seg("buddy_corner", [["br", "En bas à droite"], ["bl", "En bas à gauche"]])));
      brows.push(setRow("Essayer", "", tests));
      brows.push(setRow("Vos poses", "Les poses sont incluses dans l'appli. Pour en remplacer une, dépose ici un PNG du même nom (tunes-kasumi-01.png, tunes-beatrix-02.png…) : il passe avant celui de l'appli.", el("button", { class: "kh-btn", text: "Ouvrir le dossier", onclick: () => hubCmd("buddy-folder") })));
    }
    B.appendChild(sec("Compagnons", brows));
    B.appendChild(sec("Raccourcis clavier", [
      swRow("media_keys", "Touches média du clavier", "Lecture/Pause, Suivant, Précédent, même fenêtre cachée."),
      swRow("hotkeys", "Raccourcis globaux Ctrl + Alt", "Marchent partout, même en jeu.", keys),
    ]));
    B.appendChild(sec("Historique d'écoute", [
      swRow("history", "Garder l'historique", "Chaque morceau écouté plus de 30 s, gardé sur ton PC uniquement (3 000 derniers)."),
      setRow(`${D.historyCount || 0} écoutes enregistrées`, "", [el("button", { class: "kh-btn", text: "Voir les stats", onclick: () => hubShow("stats") }), el("button", { class: "kh-btn danger", text: "Effacer", onclick: () => { if (confirm("Effacer tout l'historique d'écoute ?")) hubSend("history-clear"); } })]),
    ]));
    B.appendChild(sec("Overlay OBS", [
      swRow("obs", "Activer l'overlay « en écoute »", "Dans OBS : Source › Navigateur, une des adresses ci-dessous, 600 × 140."),
      setRow("Adresses", "", el("button", { class: "kh-btn", text: "Aperçu", onclick: () => hubCmd("obs") }), urls),
    ]));
  }

  // ---------- Mises à jour & infos
  function renderAbout() {
    setHead("Mises à jour & infos", "");
    const B = clear(H.refs.body), D = H.D, u = D.update;
    const t = el("div", { class: "t" }, [el("b", { text: u ? `KasumiTunes ${u.version} est disponible ✨` : `KasumiTunes v${D.version || "…"}` }),
      el("small", { text: !u ? "À jour. Vérifié au démarrage puis toutes les 6 heures." : u.state === "downloading" ? `Téléchargement… ${Math.floor(u.pct || 0)} %` : u.state === "installing" ? "Installation… KasumiTunes va redémarrer." : u.state === "error" ? "Échec : " + u.err : "Un clic : téléchargement, installation, et KasumiTunes redémarre." })]);
    if (u && u.state === "downloading") t.appendChild(el("div", { class: "pbar" }, [el("i", { style: `width:${u.pct || 0}%` })]));
    if (u && u.notes) t.appendChild(el("small", { style: "white-space:pre-wrap;margin-top:8px", text: String(u.notes).split("\n").slice(0, 8).join("\n") }));
    const acts = [];
    if (!u || u.state === "error") acts.push(el("button", { class: "kh-btn", text: "Rechercher", onclick: () => { toast("Recherche…"); hubCmd("update-check"); setTimeout(() => hubSend("status"), 2500); } }));
    if (u && u.state !== "downloading" && u.state !== "installing") acts.push(el("button", { class: "kh-btn primary", text: "Mettre à jour", onclick: () => { hubCmd("update-install"); toast("Téléchargement de la mise à jour…"); } }));
    B.appendChild(el("div", { class: "kh-upd card" }, [el("span", { class: "big", text: u ? "✨" : "✓" }), t, ...acts]));
    B.appendChild(sec("À propos", [
      setRow("KasumiTunes", "YouTube Music, édition Béatrix & Kasumi. Fait partie du dépôt KasumiDL. Inspiré de ytmdesktop2 (CC0), réécrit en Rust avec Tauri.", el("button", { class: "kh-btn", text: "GitHub", onclick: () => hubSend("open", { url: "https://github.com/KaisukeSieg/KasumiDL" }) })),
      setRow("Paroles", "Fournies par LRCLIB (lrclib.net).", null),
      setRow("Raccourci", "Ctrl + , ouvre cet espace depuis YouTube Music ; Échap le ferme.", null),
    ]));
  }

  function renderPage(force) {
    if (!hubIsOpen()) return;
    renderSide();
    const a = document.activeElement;
    if (!force && a && H.refs.body.contains(a) && a.tagName === "INPUT") return;
    const keep = H.refs.body.scrollTop;
    switch (H.page) {
      case "now": renderNow(); break;
      case "stats": renderStats(); break;
      case "history": renderHistory(); break;
      case "themes": renderThemes(); break;
      case "settings": renderSettings(); break;
      case "about": renderAbout(); break;
    }
    if (!force) H.refs.body.scrollTop = keep;
    tickHub();
  }
  function hubData(d) {
    const had = { h: H.D.history, t: H.D.themes };
    const changedPage = d.history !== undefined || d.themes !== undefined || (d.update !== undefined && JSON.stringify(d.update) !== JSON.stringify(H.D.update)) || (d.settings && JSON.stringify(d.settings) !== JSON.stringify(H.D.settings));
    Object.assign(H.D, d);
    if (!d.history) H.D.history = had.h;
    if (!d.themes) H.D.themes = had.t;
    if (!hubIsOpen()) return;
    if (changedPage && H.page !== "now") renderPage(false);
    else renderSide();
  }
  setInterval(tickHub, 500);
  document.addEventListener("keydown", (e) => {
    if (e.ctrlKey && e.key === ",") { e.preventDefault(); hubIsOpen() ? hubClose() : hubOpen("settings"); }
    else if (e.key === "Escape" && hubIsOpen() && !document.querySelector("tp-yt-paper-dialog[opened], ytmusic-popup-container tp-yt-iron-dropdown:not([aria-hidden])")) { e.preventDefault(); e.stopPropagation(); hubClose(); }
  }, true);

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
    hub(page) { hubOpen(page); },
    hubData,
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
