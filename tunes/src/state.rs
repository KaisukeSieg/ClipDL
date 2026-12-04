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
}

impl Default for Settings {
    fn default() -> Self {
        Settings {
            theme: "plage".into(),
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
    pub update: Option<(String, String)>, // (version, page)
    pub tray_pinned: bool,
    pub tray_expanded: bool,
}

pub type St = Arc<Mutex<Shared>>;

pub fn load_settings(dir: &Path) -> Settings {
    std::fs::read_to_string(dir.join("settings.json"))
        .ok()
        .and_then(|s| serde_json::from_str::<Settings>(&s).ok())
        .unwrap_or_default()
}

pub fn save_settings(dir: &Path, s: &Settings) {
    if let Ok(b) = serde_json::to_string_pretty(s) {
        let tmp = dir.join("settings.json.tmp");
        if std::fs::write(&tmp, b).is_ok() {
            let _ = std::fs::rename(&tmp, dir.join("settings.json"));
        }
    }
}
