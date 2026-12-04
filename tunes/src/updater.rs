// Mises à jour directement dans l'appli (comme KasumiDL) : vérification sur GitHub,
// téléchargement de l'installateur, installation silencieuse puis relance.

use crate::state::{St, UpdateInfo};
use crate::toast;
use serde_json::Value;
use std::io::{Read, Write};
use std::time::Duration;
use tauri::AppHandle;

const API: &str = "https://api.github.com/repos/KaisukeSieg/KasumiDL/releases?per_page=40";

fn parse_ver(s: &str) -> Vec<u64> {
    s.split('.').map(|x| x.trim().parse::<u64>().unwrap_or(0)).collect()
}

/// Cherche une version plus récente. Renvoie Ok(true) s'il y en a une.
pub fn check(st: &St) -> Result<bool, String> {
    let res = ureq::get(API)
        .set("Accept", "application/vnd.github+json")
        .set("User-Agent", "KasumiTunes")
        .timeout(Duration::from_secs(20))
        .call()
        .map_err(|e| format!("GitHub injoignable ({})", e))?;
    let list: Value = res.into_json().map_err(|e| e.to_string())?;
    let cur = parse_ver(env!("CARGO_PKG_VERSION"));
    let mut best: Option<(Vec<u64>, UpdateInfo)> = None;
    for r in list.as_array().into_iter().flatten() {
        if r["draft"].as_bool().unwrap_or(false) || r["prerelease"].as_bool().unwrap_or(false) {
            continue;
        }
        let tag = r["tag_name"].as_str().unwrap_or("");
        let v = match tag.strip_prefix("tunes-v") {
            Some(v) => v,
            None => continue,
        };
        let pv = parse_ver(v);
        if pv <= cur || best.as_ref().map_or(false, |b| pv <= b.0) {
            continue;
        }
        let url = r["assets"]
            .as_array()
            .into_iter()
            .flatten()
            .find(|a| a["name"].as_str().unwrap_or("").eq_ignore_ascii_case("KasumiTunes-Setup.exe"))
            .and_then(|a| a["browser_download_url"].as_str())
            .unwrap_or("")
            .to_string();
        if url.is_empty() {
            continue;
        }
        best = Some((
            pv,
            UpdateInfo {
                version: v.to_string(),
                page: r["html_url"].as_str().unwrap_or("").to_string(),
                url,
                state: "available".into(),
                ..Default::default()
            },
        ));
    }
    let mut g = st.lock().map_err(|_| "occupé".to_string())?;
    if let Some(u) = &g.update {
        if u.state == "downloading" || u.state == "installing" {
            return Ok(true);
        }
    }
    g.update = best.map(|b| b.1);
    Ok(g.update.is_some())
}

/// Au démarrage puis toutes les 6 heures.
pub fn start_loop(app: AppHandle, st: St) {
    std::thread::spawn(move || {
        std::thread::sleep(Duration::from_secs(25));
        let mut told = String::new();
        loop {
            if let Ok(true) = check(&st) {
                let v = st.lock().ok().and_then(|g| g.update.as_ref().map(|u| u.version.clone())).unwrap_or_default();
                if !v.is_empty() && v != told {
                    told = v.clone();
                    toast(&app, &format!("KasumiTunes {} est disponible ✨ (Paramètres ou lecteur compact)", v));
                    crate::buddy::scene(&app, &st, "tunes.update", serde_json::json!({ "version": v }), 0);
                }
            }
            std::thread::sleep(Duration::from_secs(6 * 3600));
        }
    });
}

fn set(st: &St, f: impl FnOnce(&mut UpdateInfo)) {
    if let Ok(mut g) = st.lock() {
        if let Some(u) = g.update.as_mut() {
            f(u);
        }
    }
}

/// Télécharge l'installateur, le lance en silencieux, puis KasumiTunes redémarre tout seul.
pub fn install(app: AppHandle, st: St) {
    std::thread::spawn(move || {
        let url = match st.lock().ok().and_then(|g| g.update.as_ref().map(|u| u.url.clone())) {
            Some(u) if !u.is_empty() => u,
            _ => {
                if check(&st).unwrap_or(false) {
                    st.lock().ok().and_then(|g| g.update.as_ref().map(|u| u.url.clone())).unwrap_or_default()
                } else {
                    toast(&app, "KasumiTunes est à jour ✓");
                    return;
                }
            }
        };
        set(&st, |u| {
            u.state = "downloading".into();
            u.pct = 0.0;
            u.err.clear();
        });
        match download(&st, &url) {
            Ok(path) => {
                set(&st, |u| u.state = "installing".into());
                if let Err(e) = run_installer(&path) {
                    set(&st, |u| {
                        u.state = "error".into();
                        u.err = e;
                    });
                    return;
                }
                std::thread::sleep(Duration::from_millis(300));
                app.exit(0);
            }
            Err(e) => {
                set(&st, |u| {
                    u.state = "error".into();
                    u.err = e.clone();
                });
                toast(&app, &format!("Mise à jour impossible : {}", e));
            }
        }
    });
}

fn download(st: &St, url: &str) -> Result<std::path::PathBuf, String> {
    let resp = ureq::get(url)
        .set("User-Agent", "KasumiTunes")
        .timeout(Duration::from_secs(600))
        .call()
        .map_err(|e| format!("téléchargement : {}", e))?;
    let total = resp.header("Content-Length").and_then(|s| s.parse::<u64>().ok()).unwrap_or(0);
    let path = std::env::temp_dir().join("KasumiTunes-Setup-update.exe");
    let mut f = std::fs::File::create(&path).map_err(|e| e.to_string())?;
    let mut r = resp.into_reader();
    let mut buf = vec![0u8; 64 * 1024];
    let mut done: u64 = 0;
    loop {
        let n = r.read(&mut buf).map_err(|e| format!("connexion perdue ({})", e))?;
        if n == 0 {
            break;
        }
        f.write_all(&buf[..n]).map_err(|e| e.to_string())?;
        done += n as u64;
        if total > 0 {
            let p = done as f64 * 100.0 / total as f64;
            set(st, |u| u.pct = p);
        }
    }
    f.flush().map_err(|e| e.to_string())?;
    if done < 100_000 || (total > 0 && done != total) {
        return Err("fichier incomplet".into());
    }
    Ok(path)
}

#[cfg(windows)]
fn run_installer(path: &std::path::Path) -> Result<(), String> {
    use std::os::windows::process::CommandExt;
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    // petite pause (le temps que KasumiTunes se ferme), installation silencieuse, puis relance
    let script = format!(
        "ping -n 3 127.0.0.1 >nul & \"{}\" /S & start \"\" \"{}\"",
        path.display(),
        exe.display()
    );
    std::process::Command::new("cmd")
        .raw_arg(format!("/S /C \"{}\"", script))
        .creation_flags(0x0800_0000)
        .spawn()
        .map(|_| ())
        .map_err(|e| e.to_string())
}

#[cfg(not(windows))]
fn run_installer(_path: &std::path::Path) -> Result<(), String> {
    Err("Windows uniquement".into())
}
