// KasumiTunes : YouTube Music, édition Béatrix & Kasumi (Tauri 2 / Rust).
//
// - fenêtre principale sur music.youtube.com, avec un script injecté (assets/inject.js) qui
//   renvoie le morceau en cours et pilote la lecture ;
// - Discord Rich Presence, paroles synchronisées (LRCLIB), touches média, icône près de l'horloge,
//   mini-lecteur, overlay OBS, thèmes, envoi du morceau à KasumiDL.

#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod buddy;
mod chibis;
mod discord;
mod extras;
mod hub;
mod lyrics;
mod mixer;
mod server;
mod state;
mod theme;
mod updater;

use serde_json::{json, Value};
use state::{Shared, St, Track};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, SystemTime, UNIX_EPOCH};
use tauri::menu::{Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::webview::PageLoadEvent;
use tauri::{
    AppHandle, Listener, LogicalSize, Manager, PhysicalPosition, Url, WebviewUrl, WebviewWindow, WebviewWindowBuilder,
    WindowEvent,
};
use tauri_plugin_autostart::{MacosLauncher, ManagerExt};
use tauri_plugin_global_shortcut::{Code, GlobalShortcutExt, Modifiers, Shortcut, ShortcutState};
use tauri_plugin_window_state::StateFlags;

pub const PORT: u16 = 13091;
const INJECT: &str = include_str!("../assets/inject.js");
const KASUMIDL: &str = "http://127.0.0.1:47391";

#[cfg(windows)]
fn hidden(cmd: &mut std::process::Command) -> &mut std::process::Command {
    use std::os::windows::process::CommandExt;
    cmd.creation_flags(0x0800_0000) // CREATE_NO_WINDOW
}
#[cfg(not(windows))]
fn hidden(cmd: &mut std::process::Command) -> &mut std::process::Command {
    cmd
}

// ------------------------------------------------------------------ page YouTube Music

pub fn eval_main(app: &AppHandle, js: &str) {
    if let Some(w) = app.get_webview_window("main") {
        let _ = w.eval(js);
    }
}

/// Appelle window.__kt.<f>(arg) dans la page YouTube Music.
pub fn page_call(app: &AppHandle, f: &str, arg: &Value) {
    eval_main(app, &format!("window.__kt && window.__kt.{}({})", f, arg));
}

pub fn toast(app: &AppHandle, text: &str) {
    page_call(app, "toast", &json!(text));
}

/// Ouvre un morceau dans la fenêtre principale (historique).
pub fn play_url(app: &AppHandle, url: &str) {
    eval_main(app, &format!("location.href = {}", json!(url)));
    show_main(app);
}

pub fn open_external(url: &str) {
    let _ = std::process::Command::new("explorer").arg(url).spawn();
}

// Liens autorisés dans la fenêtre (YouTube, connexion Google) ; le reste s'ouvre dans le navigateur.
fn allowed_nav(url: &Url) -> bool {
    if url.scheme() != "http" && url.scheme() != "https" {
        return true;
    }
    let host = url.host_str().unwrap_or("").to_ascii_lowercase();
    let ok = ["youtube.com", "youtu.be", "google.com", "googleusercontent.com", "gstatic.com", "ggpht.com", "googleapis.com"]
        .iter()
        .any(|d| host == *d || host.ends_with(&format!(".{}", d)))
        || host.starts_with("accounts.google.")
        || host.starts_with("www.google.")
        || host == "127.0.0.1";
    if !ok {
        open_external(url.as_str());
    }
    ok
}

pub fn show_main(app: &AppHandle) {
    if let Some(w) = app.get_webview_window("main") {
        let _ = w.unminimize();
        let _ = w.show();
        let _ = w.set_focus();
    }
}

/// Fenêtre locale (mini-lecteur, paramètres) servie par le petit serveur.
pub fn open_local(app: &AppHandle, label: &str, path: &str, size: (f64, f64), title: &str, ontop: bool) {
    if let Some(w) = app.get_webview_window(label) {
        let _ = w.unminimize();
        let _ = w.show();
        let _ = w.set_focus();
        return;
    }
    let url: Url = match format!("http://127.0.0.1:{}{}", PORT, path).parse() {
        Ok(u) => u,
        Err(_) => return,
    };
    let _ = WebviewWindowBuilder::new(app, label, WebviewUrl::External(url))
        .additional_browser_args(buddy::BROWSER_ARGS)
        .title(title)
        .inner_size(size.0, size.1)
        .min_inner_size(300.0, 120.0)
        .always_on_top(ontop)
        .focused(true)
        .build();
}

// ------------------------------------------------------------------ vue « barre des tâches » (comme ytmdesktop2)

const TRAY_W: f64 = 440.0;
const TRAY_H: f64 = 200.0;
const TRAY_H_QUEUE: f64 = 470.0;
static TRAY_HIDDEN_AT: AtomicU64 = AtomicU64::new(0);
static TRAY_ANCHOR: Mutex<Option<(f64, f64)>> = Mutex::new(None);

fn now_ms() -> u64 {
    SystemTime::now().duration_since(UNIX_EPOCH).map(|d| d.as_millis() as u64).unwrap_or(0)
}

static TRAY_GEN: AtomicU64 = AtomicU64::new(0);

// Fondu de sortie (dans la page, fenêtre transparente) puis on cache vraiment la fenêtre.
fn hide_tray(w: &WebviewWindow) {
    if w.is_visible().unwrap_or(false) {
        TRAY_HIDDEN_AT.store(now_ms(), Ordering::Relaxed);
        let gen = TRAY_GEN.fetch_add(1, Ordering::SeqCst) + 1;
        let _ = w.eval("window.__hide && window.__hide()");
        let w2 = w.clone();
        std::thread::spawn(move || {
            std::thread::sleep(Duration::from_millis(150));
            if TRAY_GEN.load(Ordering::SeqCst) == gen {
                let _ = w2.hide();
            }
        });
    }
}

// Place la vue juste au-dessus de l'icône, dans la zone de l'écran où elle a été cliquée.
fn place_tray(w: &WebviewWindow, anchor: Option<(f64, f64)>) {
    let scale = w.scale_factor().unwrap_or(1.0);
    let size = w.outer_size().map(|s| (s.width as f64, s.height as f64)).unwrap_or((TRAY_W * scale, TRAY_H * scale));
    let monitors = w.available_monitors().unwrap_or_default();
    let primary = w.primary_monitor().ok().flatten();
    let pick = |x: f64, y: f64| {
        monitors
            .iter()
            .find(|m| {
                let (p, s) = (m.position(), m.size());
                x >= p.x as f64 && x < p.x as f64 + s.width as f64 && y >= p.y as f64 && y < p.y as f64 + s.height as f64
            })
            .cloned()
    };
    let mon = anchor.and_then(|(x, y)| pick(x, y)).or(primary).or_else(|| monitors.first().cloned());
    let (mx, my, mw, mh) = match &mon {
        Some(m) => (m.position().x as f64, m.position().y as f64, m.size().width as f64, m.size().height as f64),
        None => (0.0, 0.0, 1920.0, 1080.0),
    };
    let gap = 10.0 * scale;
    let taskbar = 48.0 * scale;
    let (ax, ay) = anchor.unwrap_or((mx + mw - 120.0 * scale, my + mh - taskbar / 2.0));
    let x = (ax - size.0 / 2.0).max(mx + gap).min(mx + mw - size.0 - gap);
    let y = if ay > my + mh / 2.0 {
        (ay - size.1 - gap).min(my + mh - taskbar - size.1 - gap) // barre des tâches en bas
    } else {
        ay + gap // barre des tâches en haut
    };
    let _ = w.set_position(PhysicalPosition::new(x.round() as i32, y.round() as i32));
}

/// Ouvre / ferme la vue (clic sur l'icône près de l'horloge, ou bouton dans la barre de lecture).
fn open_tray(app: &AppHandle, st: &St, anchor: Option<(f64, f64)>) {
    if anchor.is_some() {
        if let Ok(mut a) = TRAY_ANCHOR.lock() {
            *a = anchor;
        }
    }
    let w = match app.get_webview_window("tray") {
        Some(w) => w,
        None => {
            let url: Url = match format!("http://127.0.0.1:{}/tray", PORT).parse() {
                Ok(u) => u,
                Err(_) => return,
            };
            let w = match WebviewWindowBuilder::new(app, "tray", WebviewUrl::External(url))
                .additional_browser_args(buddy::BROWSER_ARGS)
                .title("KasumiTunes")
                .inner_size(TRAY_W, TRAY_H)
                .decorations(false)
                .transparent(true)
                .shadow(false)
                .resizable(false)
                .skip_taskbar(true)
                .always_on_top(true)
                .visible(false)
                .build()
            {
                Ok(w) => w,
                Err(_) => return,
            };
            let (w2, st2) = (w.clone(), st.clone());
            w.on_window_event(move |e| {
                if let WindowEvent::Focused(false) = e {
                    let pinned = st2.lock().map(|g| g.tray_pinned).unwrap_or(false);
                    if !pinned {
                        hide_tray(&w2); // clic ailleurs : la vue se referme
                    }
                }
            });
            w
        }
    };
    if w.is_visible().unwrap_or(false) {
        hide_tray(&w);
        return;
    }
    // le clic sur l'icône vient de faire perdre le focus (et donc de fermer) : c'était pour fermer
    if anchor.is_some() && now_ms().saturating_sub(TRAY_HIDDEN_AT.load(Ordering::Relaxed)) < 350 {
        return;
    }
    let expanded = st.lock().map(|g| g.tray_expanded).unwrap_or(false);
    let _ = w.set_size(LogicalSize::new(TRAY_W, if expanded { TRAY_H_QUEUE } else { TRAY_H }));
    let anchor = anchor.or_else(|| TRAY_ANCHOR.lock().ok().and_then(|a| *a));
    place_tray(&w, anchor);
    TRAY_GEN.fetch_add(1, Ordering::SeqCst); // annule une fermeture en cours
    let _ = w.eval("window.__show && window.__show()");
    let _ = w.show();
    let _ = w.set_focus();
}

fn open_mini(app: &AppHandle, st: &St) {
    open_tray(app, st, None);
}

// Affiche / cache la file d'attente (la vue grandit vers le haut).
fn tray_expand(app: &AppHandle, st: &St, on: bool) {
    if let Ok(mut g) = st.lock() {
        g.tray_expanded = on;
    }
    if let Some(w) = app.get_webview_window("tray") {
        let _ = w.set_size(LogicalSize::new(TRAY_W, if on { TRAY_H_QUEUE } else { TRAY_H }));
        let anchor = TRAY_ANCHOR.lock().ok().and_then(|a| *a);
        place_tray(&w, anchor);
    }
}

// ------------------------------------------------------------------ commandes

pub fn command(app: &AppHandle, st: &St, cmd: &str, arg: Option<f64>) {
    match cmd {
        "toggle" | "play" | "pause" | "next" | "prev" | "like" | "dislike" | "mute" | "shuffle" | "repeat" => {
            page_call(app, "cmd", &json!(cmd));
            if cmd == "next" || cmd == "prev" {
                buddy::scene(app, st, if cmd == "next" { "tunes.next" } else { "tunes.prev" }, json!({}), 200);
            }
        }
        "dislike-scene" => {
            let title = st.lock().map(|g| g.track.title.clone()).unwrap_or_default();
            buddy::scene(app, st, "tunes.dislike", json!({ "title": title }), 1500);
        }
        "buddy-test" => buddy::test(app, st, arg.unwrap_or(0.0)),
        "buddy-folder" => {
            if let Ok(g) = st.lock() {
                let d = g.data_dir.join("chibis");
                let _ = std::fs::create_dir_all(&d);
                let _ = std::process::Command::new("explorer").arg(d).spawn();
            }
        }
        "seek" | "volume" | "queue-play" => {
            if let Some(t) = arg {
                if cmd == "volume" {
                    buddy::volume_live(app, st, t, 0); // la valeur exacte du curseur, tout de suite
                }
                eval_main(app, &format!("window.__kt && window.__kt.cmd({}, {})", json!(cmd), t));
            }
        }
        "show" => {
            if let Some(w) = app.get_webview_window("tray") {
                hide_tray(&w);
            }
            show_main(app)
        }
        "pin" => {
            if let Ok(mut g) = st.lock() {
                g.tray_pinned = !g.tray_pinned;
            }
        }
        "queue" => tray_expand(app, st, arg.unwrap_or(0.0) > 0.5),
        "vol+" | "vol-" => {
            let v = st.lock().map(|g| if g.track.muted { 0.0 } else { g.track.volume }).unwrap_or(50.0);
            let nv = if cmd == "vol+" { (v + 10.0).min(100.0) } else { (v - 10.0).max(0.0) };
            eval_main(app, &format!("window.__kt && window.__kt.cmd('volume', {})", nv));
            toast(app, &format!("Volume {} %", nv.round()));
            buddy::volume_live(app, st, nv, 0);
            // la scène des compagnons part toute seule quand le nouveau volume revient de la page
        }
        "sleep" => extras::sleep_cmd(app, st, arg.unwrap_or(0.0)),
        "history" => hub::open(app, "stats"),
        "update-check" => {
            let (app, st) = (app.clone(), st.clone());
            std::thread::spawn(move || match updater::check(&st) {
                Ok(true) => {
                    let v = st.lock().ok().and_then(|g| g.update.as_ref().map(|u| u.version.clone())).unwrap_or_default();
                    toast(&app, &format!("KasumiTunes {} est disponible ✨", v));
                    buddy::scene(&app, &st, "tunes.update", json!({ "version": v }), 0);
                }
                Ok(false) => toast(&app, "KasumiTunes est à jour ✓"),
                Err(e) => toast(&app, &format!("Vérification impossible : {}", e)),
            });
        }
        "update-install" => updater::install(app.clone(), st.clone()),
        "hide-tray" => {
            if let Some(w) = app.get_webview_window("tray") {
                hide_tray(&w);
            }
        }
        "mini" => open_mini(app, st),
        "settings" => hub::open(app, "settings"),
        "hub" => hub::open(app, "now"),
        "obs" => open_local(app, "obs", "/obs?lyrics=1", (640.0, 190.0), "Aperçu de l'overlay OBS", false),
        "kasumidl" => {
            let t = st.lock().map(|g| g.track.clone()).unwrap_or_default();
            let app = app.clone();
            std::thread::spawn(move || send_kasumidl(&app, &t));
        }
        "lyrics" => {
            let t = st.lock().map(|g| g.track.clone()).unwrap_or_default();
            load_lyrics(app, st, t, true);
        }
        _ => {}
    }
}

// Envoie le morceau en cours à KasumiDL (en MP3). KasumiDL fermé : on le lance par son lien clipdl://.
fn send_kasumidl(app: &AppHandle, t: &Track) {
    if t.url.is_empty() {
        return toast(app, "Aucun morceau en cours.");
    }
    let body = json!({ "text": t.url, "format": "mp3", "explicit": true });
    let res = ureq::post(&format!("{}/api/add", KASUMIDL))
        .set("X-ClipDL", "1")
        .timeout(Duration::from_secs(5))
        .send_json(body);
    match res {
        Ok(r) => {
            let v: Value = r.into_json().unwrap_or(Value::Null);
            if v["added"].as_i64().unwrap_or(0) > 0 {
                toast(app, &format!("Envoyé à KasumiDL ⬇  {}", t.title));
                buddy::scene_app(app, "tunes.sentdl", json!({ "title": t.title }), 1500);
            } else {
                toast(app, "Déjà téléchargé dans KasumiDL.");
                buddy::scene_app(app, "tunes.already", json!({ "title": t.title }), 1500);
            }
        }
        Err(_) => {
            let link = format!("clipdl://add?format=mp3&url={}", urlencoding::encode(&t.url));
            open_external(&link);
            toast(app, "Ouverture de KasumiDL…");
        }
    }
}

// ------------------------------------------------------------------ morceau en cours

fn load_lyrics(app: &AppHandle, st: &St, t: Track, force: bool) {
    let enabled = st.lock().map(|g| g.settings.lyrics).unwrap_or(false);
    if (!enabled && !force) || t.id.is_empty() {
        return;
    }
    if let Ok(mut g) = st.lock() {
        if g.lyrics.key == t.id && g.lyrics.status != "loading" && !force {
            return;
        }
        g.lyrics = state::Lyrics { key: t.id.clone(), status: "loading".into(), ..Default::default() };
    }
    page_call(app, "lyrics", &json!({ "key": t.id, "status": "loading" }));
    let app = app.clone();
    let st = st.clone();
    std::thread::spawn(move || {
        let ly = lyrics::fetch(&t);
        let current = st.lock().map(|g| g.track.id.clone()).unwrap_or_default();
        if current != t.id {
            return; // on a changé de morceau entre-temps
        }
        if let Ok(mut g) = st.lock() {
            g.lyrics = ly.clone();
        }
        page_call(&app, "lyrics", &serde_json::to_value(&ly).unwrap_or(Value::Null));
        if force {
            let id = if ly.status == "ok" || ly.status == "plain" { "tunes.lyrics" } else { "tunes.nolyrics" };
            buddy::scene(&app, &st, id, json!({ "title": t.title }), 2000);
        }
    });
}

pub fn on_state(app: &AppHandle, st: &St, mut t: Track) {
    let mut prev = Track::default();
    let changed = match st.lock() {
        Ok(mut g) => {
            let changed = g.track.id != t.id || g.track.title != t.title;
            prev = Track { queue: vec![], ..g.track.clone() };
            if t.queue.is_empty() && t.queue_sig == g.track.queue_sig {
                t.queue = std::mem::take(&mut g.track.queue); // file inchangée : le script ne la renvoie pas
            }
            g.track = t.clone();
            changed
        }
        Err(_) => return,
    };
    extras::on_state(app, st, &prev, &t, changed);
    discord::refresh();
    if changed {
        if let Some(tray) = app.tray_by_id("main") {
            let tip: String = if t.title.is_empty() {
                "KasumiTunes".to_string()
            } else {
                format!("{} — {}", t.title, t.artist).chars().take(120).collect()
            };
            let _ = tray.set_tooltip(Some(tip));
        }
        load_lyrics(app, st, t, false);
    }
}

// ------------------------------------------------------------------ réglages

pub fn apply_settings(app: &AppHandle, st: &St) {
    let (s, t, dir) = match st.lock() {
        Ok(g) => (g.settings.clone(), g.track.clone(), g.data_dir.clone()),
        Err(_) => return,
    };
    page_call(app, "theme", &json!(theme::css(&s, &dir)));
    page_call(app, "options", &json!({ "lyrics": s.lyrics, "dl": s.kasumidl }));
    let gs = app.global_shortcut();
    let _ = gs.unregister_all();
    if s.media_keys {
        for c in [Code::MediaPlayPause, Code::MediaTrackNext, Code::MediaTrackPrevious] {
            let _ = gs.register(Shortcut::new(None, c));
        }
    }
    if s.hotkeys {
        for (_, c) in HOTKEYS {
            let _ = gs.register(Shortcut::new(Some(Modifiers::CONTROL | Modifiers::ALT), *c));
        }
    }
    let al = app.autolaunch();
    if al.is_enabled().unwrap_or(false) != s.autostart {
        let _ = if s.autostart { al.enable() } else { al.disable() };
    }
    discord::refresh();
    buddy::sync(app, st);
    if s.lyrics {
        load_lyrics(app, st, t, false);
    }
}

// Raccourcis globaux Ctrl + Alt + …
const HOTKEYS: &[(&str, Code)] = &[
    ("toggle", Code::Space),
    ("next", Code::ArrowRight),
    ("prev", Code::ArrowLeft),
    ("vol+", Code::ArrowUp),
    ("vol-", Code::ArrowDown),
    ("like", Code::KeyL),
    ("mini", Code::KeyM),
];

fn on_shortcut(app: &AppHandle, shortcut: &Shortcut) {
    let st = match app.try_state::<St>() {
        Some(s) => s.inner().clone(),
        None => return,
    };
    let media = [
        ("toggle", Code::MediaPlayPause),
        ("next", Code::MediaTrackNext),
        ("prev", Code::MediaTrackPrevious),
    ];
    for (c, k) in media {
        if shortcut.matches(Modifiers::empty(), k) {
            return command(app, &st, c, None);
        }
    }
    for (c, k) in HOTKEYS {
        if shortcut.matches(Modifiers::CONTROL | Modifiers::ALT, *k) {
            return command(app, &st, c, None);
        }
    }
}

/// Fenêtre Windows de choix d'image (thème perso).
pub fn pick_image() -> Option<String> {
    let script = "Add-Type -AssemblyName System.Windows.Forms; \
        $d = New-Object System.Windows.Forms.OpenFileDialog; \
        $d.Title = 'Image pour ton thème KasumiTunes'; \
        $d.Filter = 'Images|*.png;*.jpg;*.jpeg;*.webp;*.gif;*.bmp'; \
        [Console]::OutputEncoding = [Text.Encoding]::UTF8; \
        if ($d.ShowDialog() -eq 'OK') { $d.FileName }";
    let out = hidden(std::process::Command::new("powershell").args(["-NoProfile", "-STA", "-Command", script]))
        .output()
        .ok()?;
    let s = String::from_utf8_lossy(&out.stdout).trim().to_string();
    if s.is_empty() {
        None
    } else {
        Some(s)
    }
}

// ------------------------------------------------------------------ démarrage

fn create_main(app: &AppHandle, st: &St, hidden_start: bool) -> tauri::Result<()> {
    let boot = match st.lock() {
        Ok(g) => json!({
            "css": theme::css(&g.settings, &g.data_dir),
            "lyrics": g.settings.lyrics,
            "dl": g.settings.kasumidl,
            "port": PORT,
        }),
        Err(_) => json!({}),
    };
    let script = format!("window.__KT_BOOT = {};\n{}", boot, INJECT);
    let st_load = st.clone();
    let win = WebviewWindowBuilder::new(app, "main", WebviewUrl::External("https://music.youtube.com/".parse().expect("url")))
        .additional_browser_args(buddy::BROWSER_ARGS)
        .title("KasumiTunes")
        .theme(Some(tauri::Theme::Dark)) // barre de titre sombre
        .inner_size(1240.0, 820.0)
        .min_inner_size(760.0, 520.0)
        .center()
        .visible(!hidden_start)
        .initialization_script(&script)
        .on_navigation(|url| allowed_nav(url))
        .on_page_load(move |webview, payload| {
            if payload.event() == PageLoadEvent::Finished {
                // réglages à jour (le script de départ peut dater d'avant un changement)
                if let Ok(g) = st_load.lock() {
                    let js = format!(
                        "window.__kt && (window.__kt.theme({}), window.__kt.options({}))",
                        json!(theme::css(&g.settings, &g.data_dir)),
                        json!({ "lyrics": g.settings.lyrics, "dl": g.settings.kasumidl })
                    );
                    let _ = webview.eval(&js);
                }
            }
        })
        .build()?;
    let w = win.clone();
    let st_close = st.clone();
    win.on_window_event(move |e| {
        if let WindowEvent::CloseRequested { api, .. } = e {
            let tray = st_close.lock().map(|g| g.settings.close_to_tray).unwrap_or(true);
            if tray {
                api.prevent_close();
                let _ = w.hide();
            }
        }
    });
    Ok(())
}

fn build_tray(app: &AppHandle, st: &St) -> tauri::Result<()> {
    let now = MenuItem::with_id(app, "show", "KasumiTunes", true, None::<&str>)?;
    let sep0 = PredefinedMenuItem::separator(app)?;
    let play = MenuItem::with_id(app, "toggle", "⏯  Lecture / Pause", true, None::<&str>)?;
    let next = MenuItem::with_id(app, "next", "⏭  Suivant", true, None::<&str>)?;
    let prev = MenuItem::with_id(app, "prev", "⏮  Précédent", true, None::<&str>)?;
    let sep1 = PredefinedMenuItem::separator(app)?;
    let mini = MenuItem::with_id(app, "mini", "Lecteur compact (barre des tâches)", true, None::<&str>)?;
    let show = MenuItem::with_id(app, "show", "Afficher KasumiTunes", true, None::<&str>)?;
    let dl = MenuItem::with_id(app, "kasumidl", "⬇  Télécharger ce morceau (KasumiDL)", true, None::<&str>)?;
    let sep2 = PredefinedMenuItem::separator(app)?;
    let sleep30 = MenuItem::with_id(app, "sleep30", "🌙  Minuteur : arrêt dans 30 min", true, None::<&str>)?;
    let history = MenuItem::with_id(app, "history", "Statistiques & historique", true, None::<&str>)?;
    let settings = MenuItem::with_id(app, "settings", "Paramètres…", true, None::<&str>)?;
    let update = MenuItem::with_id(app, "update", "Rechercher une mise à jour", true, None::<&str>)?;
    let quit = MenuItem::with_id(app, "quit", "Quitter", true, None::<&str>)?;
    let menu = Menu::with_items(
        app,
        &[&now, &sep0, &play, &next, &prev, &sep1, &mini, &show, &dl, &sleep30, &history, &sep2, &settings, &update, &quit],
    )?;
    app.manage(extras::NowItem(now.clone()));
    let st_menu = st.clone();
    let st_click = st.clone();
    let mut b = TrayIconBuilder::with_id("main")
        .tooltip("KasumiTunes")
        .menu(&menu)
        .menu_on_left_click(false)
        .on_menu_event(move |app, event| match event.id.as_ref() {
            "quit" => app.exit(0),
            "sleep30" => command(app, &st_menu, "sleep", Some(30.0)),
            "update" => {
                let avail = st_menu.lock().map(|g| g.update.is_some()).unwrap_or(false);
                command(app, &st_menu, if avail { "update-install" } else { "update-check" }, None)
            }
            other => command(app, &st_menu, other, None),
        })
        .on_tray_icon_event(move |tray, event| {
            if let TrayIconEvent::Click { button: MouseButton::Left, button_state: MouseButtonState::Up, position, .. } = event {
                open_tray(tray.app_handle(), &st_click, Some((position.x, position.y)));
            }
        });
    if let Some(icon) = app.default_window_icon() {
        b = b.icon(icon.clone());
    }
    b.build(app)?;
    Ok(())
}

fn main() {
    let st: St = Arc::new(Mutex::new(Shared::default()));
    let st_setup = st.clone();
    tauri::Builder::default()
        .plugin(tauri_plugin_single_instance::init(|app, _argv, _cwd| show_main(app)))
        .plugin(
            tauri_plugin_global_shortcut::Builder::new()
                .with_handler(|app, shortcut, event| {
                    if event.state == ShortcutState::Pressed {
                        on_shortcut(app, shortcut);
                    }
                })
                .build(),
        )
        .plugin(tauri_plugin_autostart::init(MacosLauncher::LaunchAgent, Some(vec!["--minimized"])))
        .plugin(tauri_plugin_notification::init())
        .plugin(
            tauri_plugin_window_state::Builder::default()
                .with_denylist(&["tray", "settings", "obs", "history"])
                .with_state_flags(StateFlags::all() & !StateFlags::VISIBLE)
                .build(),
        )
        .setup(move |app| {
            let st = st_setup;
            let handle = app.handle().clone();
            let dir = app
                .path()
                .app_data_dir()
                .unwrap_or_else(|_| std::env::temp_dir().join("KasumiTunes"));
            let _ = std::fs::create_dir_all(dir.join("themes"));
            let mut hidden_start = false;
            if let Ok(mut g) = st.lock() {
                g.settings = state::load_settings(&dir);
                g.history = state::load_history(&dir);
                g.data_dir = dir.clone();
                hidden_start = g.settings.start_minimized && std::env::args().any(|a| a == "--minimized");
            }
            app.manage(st.clone());
            server::start(handle.clone(), st.clone());
            discord::start(st.clone());
            extras::sleep_loop(handle.clone(), st.clone());
            create_main(&handle, &st, hidden_start)?;
            build_tray(&handle, &st)?;
            apply_settings(&handle, &st);

            let (h1, s1) = (handle.clone(), st.clone());
            handle.listen("kt-state", move |ev| {
                if let Ok(t) = serde_json::from_str::<Track>(ev.payload()) {
                    on_state(&h1, &s1, t);
                }
            });
            let (h2, s2) = (handle.clone(), st.clone());
            handle.listen("kt-cmd", move |ev| {
                if let Ok(v) = serde_json::from_str::<Value>(ev.payload()) {
                    command(&h2, &s2, v["cmd"].as_str().unwrap_or(""), v["arg"].as_f64());
                }
            });
            let (h3, s3) = (handle.clone(), st.clone());
            handle.listen("kt-hub", move |ev| {
                if let Ok(v) = serde_json::from_str::<Value>(ev.payload()) {
                    hub::handle(&h3, &s3, &v);
                }
            });
            updater::start_loop(handle.clone(), st.clone());
            mixer::start(handle.clone(), st.clone());
            let (h4, s4) = (handle.clone(), st.clone());
            std::thread::spawn(move || {
                std::thread::sleep(std::time::Duration::from_secs(4));
                buddy::scene(&h4, &s4, "tunes.hello", json!({}), 3_600_000);
                // première ouverture après une mise à jour
                let cur = env!("CARGO_PKG_VERSION");
                let upgraded = match s4.lock() {
                    Ok(mut g) if g.settings.seen_version != cur => {
                        g.settings.seen_version = cur.to_string();
                        state::save_settings(&g.data_dir, &g.settings);
                        true
                    }
                    _ => false,
                };
                if upgraded {
                    std::thread::sleep(std::time::Duration::from_secs(5));
                    buddy::scene(&h4, &s4, "tunes.updated", json!({ "version": cur }), 0);
                }
            });
            Ok(())
        })
        .run(tauri::generate_context!())
        .expect("impossible de démarrer KasumiTunes");
}
