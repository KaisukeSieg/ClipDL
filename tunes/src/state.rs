// État partagé : morceau en cours, réglages, paroles.

use serde::{Deserialize, Serialize};
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};

#[derive(Serialize, Deserialize, Clone, Default, Debug, PartialEq)]
#[serde(default)]
pub struct Track {
    pub id: String,
    pub title: String,
    pub artist: String,
    pub album: String,
    pub art: String,
    pub duration: f64,
    pub position: f64,
    pub playing: bool,
    pub url: String,
    pub liked: String, // LIKE | DISLIKE | INDIFFERENT
    pub volume: f64,   // 0-100
    pub muted: bool,
    pub repeat: String, // NONE | ALL | ONE (vide si inconnu)
    pub shuffle: bool,
    pub queue: Vec<QueueItem>,
    pub queue_sig: String,
}

#[derive(Serialize, Deserialize, Clone, Default, Debug, PartialEq)]
#[serde(default)]
pub struct QueueItem {
    pub title: String,
    pub artist: String,
    pub art: String,
    pub dur: String,
    pub current: bool,
}

#[derive(Serialize, Deserialize, Clone, Debug)]
pub struct CustomTheme {
    pub id: String,
    pub name: String,
    pub file: String,
}

#[derive(Serialize, Deserialize, Clone, Debug)]
#[serde(default)]
pub struct Settings {
    pub theme: String,
    pub dim: u32, // assombrissement du fond, 0-100
    pub custom_themes: Vec<CustomTheme>,
    pub discord: bool,
    pub discord_id: String,
    pub discord_hide_paused: bool,
    pub lyrics: bool,
    pub media_keys: bool,
    pub obs: bool,
    pub close_to_tray: bool,
    pub kasumidl: bool,
    pub mini_on_top: bool,
    // 1.2
    pub autostart: bool,
    pub start_minimized: bool,
    pub hotkeys: bool,
    pub notify_track: bool,
    pub taskbar_progress: bool,
    pub history: bool,
    // 1.4 : version des thèmes vus (pour proposer une seule fois le nouveau thème par défaut)
    #[serde(default)] // absent des anciens réglages : 0 (et non la valeur par défaut des nouveaux)
    pub theme_v: u32,
    #[serde(default)] // dernière version lancée (scène « mise à jour installée »)
    pub seen_version: String,
    // 1.5 : compagnons chibis
    pub buddy: bool,
    pub buddy_sfx: String, // melange | manga | comics | none
    pub buddy_sound: bool,
    pub buddy_volume: u32,
    pub buddy_corner: String, // br | bl
}

impl Default for Settings {
    fn default() -> Self {
        Settings {
            theme: "canape".into(),
            dim: 55,
            custom_themes: vec![],
            discord: true,
            discord_id: String::new(),
            discord_hide_paused: false,
            lyrics: true,
            media_keys: true,
            obs: true,
            close_to_tray: true,
            kasumidl: true,
            mini_on_top: true,
            autostart: false,
            start_minimized: true,
            hotkeys: true,
            notify_track: false,
            taskbar_progress: true,
            history: true,
            theme_v: 2,
            seen_version: String::new(),
            buddy: true,
            buddy_sfx: "melange".into(),
            buddy_sound: false,
            buddy_volume: 50,
            buddy_corner: "br".into(),
        }
    }
}

#[derive(Serialize, Deserialize, Clone, Default, Debug)]
pub struct LyricLine {
    pub t: f64,
    pub text: String,
}

#[derive(Serialize, Deserialize, Clone, Default, Debug)]
pub struct Lyrics {
    pub key: String,    // id du morceau
    pub status: String, // loading | ok | plain | none
    pub synced: Vec<LyricLine>,
    pub plain: String,
}

#[derive(Default)]
pub struct Shared {
    pub track: Track,
    pub settings: Settings,
    pub lyrics: Lyrics,
    pub data_dir: PathBuf,
    pub update: Option<UpdateInfo>,
    pub tray_pinned: bool,
    pub tray_expanded: bool,
    // minuteur de sommeil
    pub sleep_at: Option<u64>, // heure d'arrêt (ms)
    pub sleep_end_track: bool, // arrêt à la fin du morceau
    // historique d'écoute
    pub history: Vec<HistEntry>,
    pub listened: f64,
    pub recorded: bool,
    pub last_state_ms: u64,
}

#[derive(Serialize, Deserialize, Clone, Default, Debug)]
#[serde(default)]
pub struct HistEntry {
    pub id: String,
    pub title: String,
    pub artist: String,
    pub album: String,
    pub art: String,
    pub dur: f64,
    pub at: u64, // unix (s)
}

pub const HISTORY_MAX: usize = 3000;

pub fn load_history(dir: &Path) -> Vec<HistEntry> {
    std::fs::read_to_string(dir.join("history.json"))
        .ok()
        .and_then(|s| serde_json::from_str::<Vec<HistEntry>>(&s).ok())
        .unwrap_or_default()
}

pub fn save_history(dir: &Path, h: &[HistEntry]) {
    if let Ok(b) = serde_json::to_string(h) {
        let tmp = dir.join("history.json.tmp");
        if std::fs::write(&tmp, b).is_ok() {
            let _ = std::fs::rename(&tmp, dir.join("history.json"));
        }
    }
}

pub type St = Arc<Mutex<Shared>>;

pub fn load_settings(dir: &Path) -> Settings {
    let mut s = std::fs::read_to_string(dir.join("settings.json"))
        .ok()
        .and_then(|s| serde_json::from_str::<Settings>(&s).ok());
    if let Some(cur) = s.as_mut() {
        // une seule fois : le fond « Soirée casque » remplace l'ancien thème par défaut
        if cur.theme_v < 2 {
            if cur.theme == "plage" {
                cur.theme = "canape".into();
            }
            cur.theme_v = 2;
            save_settings(dir, cur);
        }
    }
    s.unwrap_or_default()
}

pub fn save_settings(dir: &Path, s: &Settings) {
    if let Ok(b) = serde_json::to_string_pretty(s) {
        let tmp = dir.join("settings.json.tmp");
        if std::fs::write(&tmp, b).is_ok() {
            let _ = std::fs::rename(&tmp, dir.join("settings.json"));
        }
    }
}

#[derive(Serialize, Deserialize, Clone, Default, Debug)]
pub struct UpdateInfo {
    pub version: String,
    pub page: String,
    pub url: String,   // KasumiTunes-Setup.exe
    pub state: String, // available | downloading | installing | error
    pub pct: f64,
    pub err: String,
}
