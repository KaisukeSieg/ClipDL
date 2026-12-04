// KasumiTunes 1.2 : minuteur de sommeil, historique d'écoute, notifications, progression
// dans la barre des tâches, morceau en cours dans le menu de l'icône.

use crate::state::{self, HistEntry, St, Track};
use crate::{page_call, toast};
use serde_json::json;
use std::time::{Duration, SystemTime, UNIX_EPOCH};
use tauri::menu::MenuItem;
use tauri::window::{ProgressBarState, ProgressBarStatus};
use tauri::{AppHandle, Manager, Wry};
use tauri_plugin_notification::NotificationExt;

pub struct NowItem(pub MenuItem<Wry>);

pub fn now_ms() -> u64 {
    SystemTime::now().duration_since(UNIX_EPOCH).map(|d| d.as_millis() as u64).unwrap_or(0)
}

// ------------------------------------------------------------------ minuteur de sommeil

/// minutes > 0 : arrêt dans N minutes ; -1 : à la fin du morceau ; 0 : annuler.
pub fn sleep_cmd(app: &AppHandle, st: &St, minutes: f64) {
    if let Ok(mut g) = st.lock() {
        g.sleep_at = None;
        g.sleep_end_track = false;
        if minutes > 0.0 {
            g.sleep_at = Some(now_ms() + (minutes * 60_000.0) as u64);
        } else if minutes < 0.0 {
            g.sleep_end_track = true;
        }
    }
    if minutes != 0.0 {
        let text = if minutes > 0.0 { format!("arrêt dans {} min", minutes.round()) } else { "à la fin du morceau".to_string() };
        crate::buddy::scene(app, st, "tunes.sleep", json!({ "text": text }), 0);
    }
    let msg = if minutes > 0.0 {
        format!("Minuteur : arrêt dans {} min 🌙", minutes.round())
    } else if minutes < 0.0 {
        "Minuteur : arrêt à la fin du morceau 🌙".to_string()
    } else {
        "Minuteur annulé".to_string()
    };
    toast(app, &msg);
}

pub fn sleep_loop(app: AppHandle, st: St) {
    std::thread::spawn(move || loop {
        std::thread::sleep(Duration::from_secs(1));
        let due = match st.lock() {
            Ok(mut g) => match g.sleep_at {
                Some(t) if now_ms() >= t => {
                    g.sleep_at = None;
                    true
                }
                _ => false,
            },
            Err(_) => false,
        };
        if due {
            page_call(&app, "cmd", &json!("pause"));
            toast(&app, "Bonne nuit 🌙 La musique est en pause.");
            crate::buddy::scene(&app, &st, "tunes.slept", json!({}), 0);
        } else if let Ok(g) = st.lock() {
            let left = sleep_left(&g);
            drop(g);
            crate::buddy::sleep_tick(&app, &st, left);
        }
    });
}

/// Secondes restantes (-1 = fin du morceau, 0 = aucun minuteur).
pub fn sleep_left(g: &state::Shared) -> i64 {
    if g.sleep_end_track {
        return -1;
    }
    match g.sleep_at {
        Some(t) => ((t.saturating_sub(now_ms())) / 1000) as i64 + 1,
        None => 0,
    }
}

// ------------------------------------------------------------------ à chaque nouvel état du lecteur

pub fn on_state(app: &AppHandle, st: &St, prev: &Track, t: &Track, changed: bool) {
    let now = now_ms();
    let mut pause = false;
    let (settings, record) = match st.lock() {
        Ok(mut g) => {
            // historique : un morceau compte après 30 s d'écoute (ou la moitié s'il est court)
            let gap = if g.last_state_ms > 0 { now.saturating_sub(g.last_state_ms) as f64 / 1000.0 } else { 0.0 };
            g.last_state_ms = now;
            if changed {
                g.listened = 0.0;
                g.recorded = false;
            } else if prev.playing {
                g.listened += gap.min(10.0);
            }
            let need = if t.duration > 0.0 { (t.duration / 2.0).min(30.0) } else { 30.0 };
            let mut record = false;
            if g.settings.history && !g.recorded && g.listened >= need && !t.title.is_empty() {
                g.recorded = true;
                g.history.push(HistEntry {
                    id: t.id.clone(),
                    title: t.title.clone(),
                    artist: t.artist.clone(),
                    album: t.album.clone(),
                    art: t.art.clone(),
                    dur: t.duration,
                    at: now / 1000,
                });
                let n = g.history.len();
                if n > state::HISTORY_MAX {
                    g.history.drain(0..n - state::HISTORY_MAX);
                }
                record = true;
            }
            // minuteur « fin du morceau »
            if g.sleep_end_track && t.playing {
                let near_end = !changed && t.duration > 0.0 && t.position >= t.duration - 1.5;
                let next_started = changed && !prev.id.is_empty();
                if near_end || next_started {
                    g.sleep_end_track = false;
                    pause = true;
                }
            }
            (g.settings.clone(), record)
        }
        Err(_) => return,
    };
    if record {
        if let Ok(g) = st.lock() {
            let (dir, h) = (g.data_dir.clone(), g.history.clone());
            drop(g);
            std::thread::spawn(move || state::save_history(&dir, &h));
        }
    }
    if pause {
        page_call(app, "cmd", &json!("pause"));
        toast(app, "Bonne nuit 🌙 La musique est en pause.");
        crate::buddy::scene(app, st, "tunes.slept", json!({}), 0);
    }
    let hist_len = if record { st.lock().ok().map(|g| g.history.len()) } else { None };
    crate::buddy::on_state(app, st, prev, t, changed, hist_len);

    // progression dans l'icône de la barre des tâches
    if let Some(w) = app.get_webview_window("main") {
        let pb = if !settings.taskbar_progress || t.title.is_empty() {
            ProgressBarState { status: Some(ProgressBarStatus::None), progress: None }
        } else {
            let pct = if t.duration > 0.0 { (t.position / t.duration * 100.0).clamp(0.0, 100.0) as u64 } else { 0 };
            let status = if t.playing { ProgressBarStatus::Normal } else { ProgressBarStatus::Paused };
            ProgressBarState { status: Some(status), progress: Some(pct) }
        };
        let _ = w.set_progress_bar(pb);
    }

    if changed {
        // morceau en cours dans le menu de l'icône
        if let Some(item) = app.try_state::<NowItem>() {
            let text: String = if t.title.is_empty() {
                "KasumiTunes".to_string()
            } else {
                format!("♪ {} — {}", t.title, t.artist).chars().take(60).collect()
            };
            let _ = item.0.set_text(text);
        }
        // notification (seulement si la fenêtre n'est pas déjà devant toi)
        let focused = app.get_webview_window("main").and_then(|w| w.is_focused().ok()).unwrap_or(false);
        if settings.notify_track && t.playing && !focused && !t.title.is_empty() {
            let body = if t.album.is_empty() { t.artist.clone() } else { format!("{} · {}", t.artist, t.album) };
            let _ = app.notification().builder().title(&t.title).body(&body).show();
        }
    }
}
