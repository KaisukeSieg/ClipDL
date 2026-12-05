// Compagnons : Béatrix et Kasumi en chibi au coin de l'écran, qui réagissent à la musique
// (lecture, pause, morceau suivant, j'aime, volume, minuteur, paroles…), avec onomatopées et petits bruitages.
//
// Fenêtre transparente (les clics passent au travers) qui charge assets/buddy.html depuis le petit serveur local.
// Les poses viennent du dossier « chibis » des données de l'appli ; s'il en manque, l'image duo de base les remplace.

use crate::state::{St, Track};
use crate::PORT;
use serde_json::{json, Value};
use std::collections::HashMap;
use std::sync::Mutex;
use std::time::{SystemTime, UNIX_EPOCH};
use tauri::{AppHandle, Manager, PhysicalPosition, Url, WebviewUrl, WebviewWindow, WebviewWindowBuilder};

pub const BROWSER_ARGS: &str = "--disable-features=msWebOOUI,msPdfOOUI,msSmartScreenProtection --autoplay-policy=no-user-gesture-required";
const W: f64 = 460.0;
const H: f64 = 360.0;

struct Mem {
    last: HashMap<String, u64>,
    corner: String,
    artists: Vec<String>,
    play_ms: u64,  // temps d'écoute continu (pour le verre d'eau)
    last_tick: u64,
    sleep_warned: bool,
}

static MEM: Mutex<Option<Mem>> = Mutex::new(None);

// Volume : on attend la fin du réglage (curseur de la mini fenêtre, de YouTube Music ou raccourcis)
// puis une seule scène selon le niveau de départ et d'arrivée.
static VOL: Mutex<(Option<f64>, u64)> = Mutex::new((None, 0));

fn eff_vol(t: &Track) -> f64 {
    if t.muted { 0.0 } else { t.volume }
}

fn volume_changed(app: &AppHandle, st: &St, from: f64) {
    let gen = {
        let mut g = VOL.lock().unwrap_or_else(|e| e.into_inner());
        if g.0.is_none() { g.0 = Some(from); }
        g.1 += 1;
        g.1
    };
    let (app, st) = (app.clone(), st.clone());
    std::thread::spawn(move || {
        std::thread::sleep(std::time::Duration::from_millis(700));
        let start = {
            let mut g = VOL.lock().unwrap_or_else(|e| e.into_inner());
            if g.1 != gen { return; }
            g.0.take()
        };
        let (Some(start), Some(end)) = (start, st.lock().ok().map(|g| eff_vol(&g.track))) else { return };
        if (end - start).abs() < 1.0 || end <= 0.0 { return; } // couper le son a sa propre scène
        let id = if end >= 100.0 && start < 100.0 { "tunes.volmax" } else if end > start { "tunes.volup" } else { "tunes.voldown" };
        scene(&app, &st, id, json!({ "v": end.round() }), 1200);
    });
}

fn now_ms() -> u64 {
    SystemTime::now().duration_since(UNIX_EPOCH).map(|d| d.as_millis() as u64).unwrap_or(0)
}

fn with_mem<R>(f: impl FnOnce(&mut Mem) -> R) -> R {
    let mut g = MEM.lock().unwrap_or_else(|e| e.into_inner());
    let m = g.get_or_insert_with(|| Mem {
        last: HashMap::new(),
        corner: String::new(),
        artists: vec![],
        play_ms: 0,
        last_tick: 0,
        sleep_warned: false,
    });
    f(m)
}

#[cfg(windows)]
fn fullscreen_busy() -> bool {
    #[link(name = "shell32")]
    extern "system" {
        fn SHQueryUserNotificationState(p: *mut i32) -> i32;
    }
    let mut s = 0i32;
    // SAFETY : appel Windows simple qui écrit un entier.
    let r = unsafe { SHQueryUserNotificationState(&mut s) };
    r == 0 && matches!(s, 1 | 2 | 3 | 4) // verrouillé, plein écran, Direct3D plein écran, présentation
}
#[cfg(not(windows))]
fn fullscreen_busy() -> bool {
    false
}

fn place(w: &WebviewWindow, corner: &str) {
    let mon = w.primary_monitor().ok().flatten().or_else(|| w.current_monitor().ok().flatten());
    let Some(m) = mon else { return };
    let s = m.scale_factor();
    let (mx, my, mw, mh) = (m.position().x as f64, m.position().y as f64, m.size().width as f64, m.size().height as f64);
    let x = if corner == "bl" { mx + 8.0 * s } else { mx + mw - W * s - 8.0 * s };
    let y = my + mh - 48.0 * s - H * s;
    let _ = w.set_position(PhysicalPosition::new(x.round() as i32, y.round() as i32));
}

/// Ouvre / ferme / replace la fenêtre selon les réglages.
pub fn sync(app: &AppHandle, st: &St) {
    let (on, corner) = match st.lock() {
        Ok(g) => (g.settings.buddy, g.settings.buddy_corner.clone()),
        Err(_) => return,
    };
    let existing = app.get_webview_window("buddy");
    if !on {
        if let Some(w) = existing {
            let _ = w.close();
        }
        return;
    }
    if let Some(w) = existing {
        let moved = with_mem(|m| {
            let c = m.corner != corner;
            m.corner = corner.clone();
            c
        });
        if moved {
            let _ = w.close(); // la page lit le coin dans son adresse : on la recrée
            let (app2, st2) = (app.clone(), st.clone());
            std::thread::spawn(move || {
                std::thread::sleep(std::time::Duration::from_millis(400));
                sync(&app2, &st2);
            });
        }
        return;
    }
    let url: Url = match format!("http://127.0.0.1:{}/buddy?app=tunes&corner={}", PORT, corner).parse() {
        Ok(u) => u,
        Err(_) => return,
    };
    with_mem(|m| m.corner = corner.clone());
    // création depuis un autre fil : jamais depuis un gestionnaire d'évènement (blocage possible sous Windows)
    let app = app.clone();
    std::thread::spawn(move || create(&app, url, &corner));
}

fn create(app: &AppHandle, url: Url, corner: &str) {
    if app.get_webview_window("buddy").is_some() {
        return;
    }
    if let Ok(w) = WebviewWindowBuilder::new(app, "buddy", WebviewUrl::External(url))
        .title("KasumiTunes · compagnons")
        .inner_size(W, H)
        .decorations(false)
        .transparent(true)
        .shadow(false)
        .resizable(false)
        .skip_taskbar(true)
        .always_on_top(true)
        .focused(false)
        .additional_browser_args(BROWSER_ARGS)
        .build()
    {
        let _ = w.set_ignore_cursor_events(true);
        place(&w, corner);
    }
}

/// Comme scene(), quand on n'a que l'AppHandle sous la main.
pub fn scene_app(app: &AppHandle, id: &str, data: Value, gap: u64) {
    if let Some(st) = app.try_state::<St>() {
        let st = st.inner().clone();
        scene(app, &st, id, data, gap);
    }
}

/// Joue une scène. gap : délai minimal (ms) entre deux scènes identiques.
pub fn scene(app: &AppHandle, st: &St, id: &str, data: Value, gap: u64) {
    let (on, sfx, sound, vol) = match st.lock() {
        Ok(g) => (g.settings.buddy, g.settings.buddy_sfx.clone(), g.settings.buddy_sound, g.settings.buddy_volume),
        Err(_) => return,
    };
    if !on {
        return;
    }
    let now = now_ms();
    let ok = with_mem(|m| {
        if let Some(t) = m.last.get(id) {
            if now.saturating_sub(*t) < gap {
                return false;
            }
        }
        m.last.insert(id.to_string(), now);
        true
    });
    if !ok || fullscreen_busy() {
        return;
    }
    if let Some(w) = app.get_webview_window("buddy") {
        let msg = json!({ "id": id, "data": data, "cfg": { "sfx": sfx, "sound": sound, "volume": vol } });
        let _ = w.eval(&format!("window.__scene && window.__scene({})", msg));
    }
}

fn since(id: &str) -> u64 {
    let now = now_ms();
    with_mem(|m| m.last.get(id).map(|t| now.saturating_sub(*t)).unwrap_or(u64::MAX))
}

/// Réactions aux changements du lecteur (appelé à chaque nouvel état).
pub fn on_state(app: &AppHandle, st: &St, prev: &Track, t: &Track, changed: bool, history_len: Option<usize>) {
    if t.title.is_empty() {
        return;
    }
    let started = !prev.id.is_empty() || !prev.title.is_empty();
    if changed && started {
        // même artiste 3 fois de suite ?
        let same = with_mem(|m| {
            m.artists.push(t.artist.clone());
            if m.artists.len() > 3 {
                m.artists.remove(0);
            }
            m.artists.len() == 3 && !t.artist.is_empty() && m.artists.iter().all(|a| a == &t.artist)
        });
        if same {
            scene(app, st, "tunes.sameartist", json!({ "artist": t.artist }), 30 * 60_000);
        } else if since("tunes.next") > 3000 && since("tunes.prev") > 3000 && since("tunes.dislike") > 4000 {
            scene(app, st, "tunes.track", json!({ "title": t.title, "artist": t.artist }), 4000);
        }
    } else if started && prev.id == t.id {
        if prev.playing != t.playing {
            let id = if t.playing { "tunes.play" } else { "tunes.pause" };
            scene(app, st, id, json!({ "title": t.title }), 1200);
        }
        if prev.liked != t.liked {
            match t.liked.as_str() {
                "LIKE" => scene(app, st, "tunes.like", json!({ "title": t.title }), 1500),
                "DISLIKE" => scene(app, st, "tunes.dislike", json!({ "title": t.title }), 1500),
                _ => {}
            }
        }
        if !prev.muted && t.muted {
            scene(app, st, "tunes.mute", json!({}), 2000);
        }
        if !t.muted && !prev.muted && (prev.volume - t.volume).abs() >= 1.0 {
            volume_changed(app, st, eff_vol(prev));
        }
    }
    // écoute tard dans la nuit, et verre d'eau après une heure de musique
    let now = now_ms();
    let water = with_mem(|m| {
        if t.playing && m.last_tick > 0 {
            m.play_ms += now.saturating_sub(m.last_tick).min(15_000);
        }
        m.last_tick = now;
        if m.play_ms >= 3_600_000 {
            m.play_ms = 0;
            true
        } else {
            false
        }
    });
    if water {
        scene(app, st, "tunes.water", json!({}), 0);
    }
    if t.playing {
        let h = chrono_hour();
        if (2..5).contains(&h) {
            scene(app, st, "tunes.late", json!({}), 3 * 3_600_000);
        }
    }
    if let Some(n) = history_len {
        if [100usize, 250, 500, 1000, 2000, 3000].contains(&n) {
            scene(app, st, "tunes.milestone", json!({ "count": n }), 0);
        }
    }
}

/// Heure locale (0-23) sans dépendance : décalage UTC lu une fois via l'heure Windows.
fn chrono_hour() -> u32 {
    #[cfg(windows)]
    {
        #[repr(C)]
        struct SystemTime16 {
            year: u16,
            month: u16,
            dow: u16,
            day: u16,
            hour: u16,
            minute: u16,
            second: u16,
            ms: u16,
        }
        #[link(name = "kernel32")]
        extern "system" {
            fn GetLocalTime(t: *mut SystemTime16);
        }
        let mut t = SystemTime16 { year: 0, month: 0, dow: 0, day: 0, hour: 0, minute: 0, second: 0, ms: 0 };
        // SAFETY : remplit une structure SYSTEMTIME.
        unsafe { GetLocalTime(&mut t) };
        t.hour as u32
    }
    #[cfg(not(windows))]
    {
        ((now_ms() / 3_600_000) % 24) as u32
    }
}

/// Minuteur : avertissement une minute avant l'arrêt (appelé chaque seconde).
pub fn sleep_tick(app: &AppHandle, st: &St, left_s: i64) {
    if left_s > 0 && left_s <= 60 {
        let warn = with_mem(|m| {
            let w = !m.sleep_warned;
            m.sleep_warned = true;
            w
        });
        if warn {
            scene(app, st, "tunes.sleepsoon", json!({}), 0);
        }
    } else if left_s > 60 || left_s == 0 {
        with_mem(|m| m.sleep_warned = false);
    }
}

/// Test depuis les paramètres : joue une scène d'exemple.
pub fn test(app: &AppHandle, st: &St, which: f64) {
    let ids = ["tunes.like", "tunes.pause", "tunes.track", "tunes.volmax", "tunes.slept"];
    let id = ids[(which.max(0.0) as usize).min(ids.len() - 1)];
    with_mem(|m| {
        m.last.remove(id);
    });
    if app.get_webview_window("buddy").is_none() {
        sync(app, st);
        let (app2, st2) = (app.clone(), st.clone());
        std::thread::spawn(move || {
            std::thread::sleep(std::time::Duration::from_millis(1500));
            scene(&app2, &st2, id, sample(), 0);
        });
        return;
    }
    scene(app, st, id, sample(), 0);
}

fn sample() -> Value {
    json!({ "title": "Brave Shine", "artist": "Aimer", "v": 70, "count": 100, "text": "30 min", "version": env!("CARGO_PKG_VERSION") })
}
