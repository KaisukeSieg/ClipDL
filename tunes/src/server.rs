// Petit serveur local (127.0.0.1:13091) : mini-lecteur, overlay OBS, paramètres, images des thèmes,
// et canal de secours pour le script injecté dans YouTube Music.

use crate::state::{CustomTheme, Settings, St, Track};
use crate::{theme, PORT};
use serde_json::{json, Value};
use std::io::Read;
use std::thread;
use tauri::AppHandle;
use tiny_http::{Header, Method, Request, Response, Server, StatusCode};

const TRAY: &str = include_str!("../assets/tray.html");
const OBS: &str = include_str!("../assets/obs.html");
const SETTINGS: &str = include_str!("../assets/settings.html");
const HISTORY: &str = include_str!("../assets/history.html");
const BUDDY: &str = include_str!("../assets/buddy.html");
const BUDDY_BASE: &[u8] = include_bytes!("../assets/buddy-base.png");
use crate::theme::{CANAPE, CANAPE_T, PLAGE, PLAGE_T, SIESTE, SIESTE_T};
pub const ICON: &[u8] = include_bytes!("../icons/128x128@2x.png");

pub fn start(app: AppHandle, st: St) {
    thread::spawn(move || {
        let server = match Server::http(("127.0.0.1", PORT)) {
            Ok(s) => s,
            Err(_) => return,
        };
        for req in server.incoming_requests() {
            let app = app.clone();
            let st = st.clone();
            thread::spawn(move || handle(app, st, req));
        }
    });
}

fn header(req: &Request, name: &str) -> String {
    req.headers()
        .iter()
        .find(|h| h.field.as_str().as_str().eq_ignore_ascii_case(name))
        .map(|h| h.value.as_str().to_string())
        .unwrap_or_default()
}

fn respond(req: Request, status: u16, ctype: &str, body: Vec<u8>, extra: &[(&str, &str)]) {
    let mut r = Response::from_data(body).with_status_code(StatusCode(status));
    if let Ok(h) = Header::from_bytes(&b"Content-Type"[..], ctype.as_bytes()) {
        r.add_header(h);
    }
    if let Ok(h) = Header::from_bytes(&b"Cache-Control"[..], &b"no-store"[..]) {
        r.add_header(h);
    }
    for (k, v) in extra {
        if let Ok(h) = Header::from_bytes(k.as_bytes(), v.as_bytes()) {
            r.add_header(h);
        }
    }
    let _ = req.respond(r);
}

fn json_resp(req: Request, v: &Value) {
    respond(req, 200, "application/json; charset=utf-8", v.to_string().into_bytes(), &[]);
}

fn html(req: Request, s: &str) {
    respond(req, 200, "text/html; charset=utf-8", s.as_bytes().to_vec(), &[]);
}

const YTM: &str = "https://music.youtube.com";

fn cors() -> [(&'static str, &'static str); 4] {
    [
        ("Access-Control-Allow-Origin", YTM),
        ("Access-Control-Allow-Methods", "POST, OPTIONS"),
        ("Access-Control-Allow-Headers", "Content-Type"),
        ("Access-Control-Allow-Private-Network", "true"),
    ]
}

fn handle(app: AppHandle, st: St, mut req: Request) {
    // protection contre les sites qui viseraient 127.0.0.1 (DNS rebinding)
    let host = header(&req, "Host");
    if host != format!("127.0.0.1:{}", PORT) && host != format!("localhost:{}", PORT) {
        return respond(req, 403, "text/plain", b"interdit".to_vec(), &[]);
    }
    let path = req.url().split('?').next().unwrap_or("/").to_string();
    let method = req.method().clone();
    let origin = header(&req, "Origin");

    if method == Method::Options {
        return respond(req, 204, "text/plain", vec![], &cors());
    }

    if method == Method::Get {
        return match path.as_str() {
            "/tray" | "/mini" => html(req, TRAY),
            "/obs" => html(req, OBS),
            "/settings" => html(req, SETTINGS),
            "/history" => html(req, HISTORY),
            "/buddy" => html(req, BUDDY),
            "/buddy/base.png" => respond(req, 200, "image/png", BUDDY_BASE.to_vec(), &[]),
            p if p.starts_with("/buddy/pose/") => {
                let name = p["/buddy/pose/".len()..].trim_end_matches(".png").to_string();
                let okname = (3..=40).contains(&name.len()) && name.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-');
                let file = if okname { st.lock().ok().map(|g| g.data_dir.join("chibis").join(format!("{}.png", name))) } else { None };
                match file.and_then(|f| std::fs::read(f).ok()) {
                    Some(b) => respond(req, 200, "image/png", b, &[]),
                    None => match if okname { crate::chibis::get(&name) } else { None } {
                        Some(b) => respond(req, 200, "image/webp", b.to_vec(), &[]),
                        None => respond(req, 404, "text/plain", b"introuvable".to_vec(), &[]),
                    },
                }
            }
            "/api/history" => {
                let v = match st.lock() {
                    Ok(g) => json!({ "history": g.history, "enabled": g.settings.history }),
                    Err(_) => Value::Null,
                };
                json_resp(req, &v)
            }
            "/icon.png" => respond(req, 200, "image/png", ICON.to_vec(), &[]),
            "/theme/plage.jpg" => respond(req, 200, "image/jpeg", PLAGE.to_vec(), &[]),
            "/theme/canape.jpg" => respond(req, 200, "image/jpeg", CANAPE.to_vec(), &[]),
            "/theme/canape_thumb.jpg" => respond(req, 200, "image/jpeg", CANAPE_T.to_vec(), &[]),
            "/theme/sieste.jpg" => respond(req, 200, "image/jpeg", SIESTE.to_vec(), &[]),
            "/theme/plage_thumb.jpg" => respond(req, 200, "image/jpeg", PLAGE_T.to_vec(), &[]),
            "/theme/sieste_thumb.jpg" => respond(req, 200, "image/jpeg", SIESTE_T.to_vec(), &[]),
            "/api/state" => {
                let v = state_json(&st);
                json_resp(req, &v)
            }
            "/api/lyrics" => {
                let v = match st.lock() {
                    Ok(g) => serde_json::to_value(&g.lyrics).unwrap_or(Value::Null),
                    Err(_) => Value::Null,
                };
                json_resp(req, &v)
            }
            "/api/settings" => {
                let v = settings_json(&st);
                json_resp(req, &v)
            }
            p if p.starts_with("/theme/custom/") => {
                let id = &p["/theme/custom/".len()..];
                let file = match st.lock() {
                    Ok(g) => g.settings.custom_themes.iter().find(|c| c.id == id).map(|c| g.data_dir.join("themes").join(&c.file)),
                    Err(_) => None,
                };
                match file.and_then(|f| std::fs::read(f).ok()) {
                    Some(b) => respond(req, 200, "image/jpeg", b, &[]),
                    None => respond(req, 404, "text/plain", b"introuvable".to_vec(), &[]),
                }
            }
            _ => respond(req, 404, "text/plain", b"introuvable".to_vec(), &[]),
        };
    }

    if method != Method::Post {
        return respond(req, 405, "text/plain", vec![], &[]);
    }
    let mut body = String::new();
    let _ = req.as_reader().take(4 << 20).read_to_string(&mut body);
    let b: Value = serde_json::from_str(&body).unwrap_or(Value::Null);

    // canal de secours du script YouTube Music (si l'IPC Tauri n'est pas disponible)
    if path == "/api/push" {
        if origin != YTM {
            return respond(req, 403, "text/plain", vec![], &[]);
        }
        let ev = b["event"].as_str().unwrap_or("");
        let payload = b["payload"].clone();
        if ev == "kt-state" {
            if let Ok(t) = serde_json::from_value::<Track>(payload) {
                crate::on_state(&app, &st, t);
            }
        } else if ev == "kt-cmd" {
            crate::command(&app, &st, payload["cmd"].as_str().unwrap_or(""), payload["arg"].as_f64());
        }
        return respond(req, 204, "text/plain", vec![], &cors());
    }

    // le reste : uniquement nos propres pages (même origine) avec l'en-tête X-Kasumi
    if header(&req, "X-Kasumi") != "1" || (!origin.is_empty() && origin != format!("http://127.0.0.1:{}", PORT)) {
        return respond(req, 403, "text/plain", b"interdit".to_vec(), &[]);
    }
    match path.as_str() {
        "/api/cmd" => {
            crate::command(&app, &st, b["cmd"].as_str().unwrap_or(""), b["arg"].as_f64());
            json_resp(req, &json!({ "ok": true }))
        }
        "/api/settings" => {
            let res = update_settings(&st, &b);
            crate::apply_settings(&app, &st);
            match res {
                Ok(()) => json_resp(req, &settings_json(&st)),
                Err(e) => respond(req, 400, "application/json", json!({ "error": e }).to_string().into_bytes(), &[]),
            }
        }
        "/api/theme/add" => match add_custom_theme(&st) {
            Ok(id) => {
                crate::apply_settings(&app, &st);
                json_resp(req, &json!({ "ok": true, "id": id }))
            }
            Err(e) => respond(req, 400, "application/json", json!({ "error": e }).to_string().into_bytes(), &[]),
        },
        "/api/theme/remove" => {
            remove_custom_theme(&st, b["id"].as_str().unwrap_or(""));
            crate::apply_settings(&app, &st);
            json_resp(req, &settings_json(&st))
        }
        "/api/play" => {
            if let Some(u) = b["url"].as_str() {
                if u.starts_with("https://music.youtube.com/") {
                    crate::play_url(&app, u);
                }
            }
            json_resp(req, &json!({ "ok": true }))
        }
        "/api/history/clear" => {
            if let Ok(mut g) = st.lock() {
                g.history.clear();
                let dir = g.data_dir.clone();
                crate::state::save_history(&dir, &[]);
            }
            json_resp(req, &json!({ "ok": true }))
        }
        "/api/open" => {
            if let Some(u) = b["url"].as_str() {
                if u.starts_with("https://") {
                    crate::open_external(u);
                }
            }
            json_resp(req, &json!({ "ok": true }))
        }
        _ => respond(req, 404, "text/plain", vec![], &[]),
    }
}

fn state_json(st: &St) -> Value {
    let g = match st.lock() {
        Ok(g) => g,
        Err(_) => return Value::Null,
    };
    let (a1, a2, _) = theme::palette(&g.settings);
    json!({
        "track": g.track,
        "lyricsStatus": g.lyrics.status,
        "lyricsKey": g.lyrics.key,
        "a1": a1, "a2": a2,
        "obs": g.settings.obs,
        "pinned": g.tray_pinned,
        "sleep": crate::extras::sleep_left(&g),
        "update": g.update,
        "expanded": g.tray_expanded,
        "kasumidl": g.settings.kasumidl,
        "version": env!("CARGO_PKG_VERSION"),
    })
}

pub(crate) fn settings_json(st: &St) -> Value {
    let g = match st.lock() {
        Ok(g) => g,
        Err(_) => return Value::Null,
    };
    let mut themes: Vec<Value> = theme::BUILTIN
        .iter()
        .map(|b| {
            let thumb = if b.image { format!("/theme/{}_thumb.jpg", b.id) } else { String::new() };
            json!({ "id": b.id, "name": b.name, "a1": b.a1, "a2": b.a2, "thumb": thumb, "custom": false })
        })
        .collect();
    for c in &g.settings.custom_themes {
        themes.push(json!({ "id": c.id, "name": c.name, "a1": "#F07A1E", "a2": "#B3214F", "thumb": format!("/theme/custom/{}", c.id), "custom": true }));
    }
    json!({
        "settings": g.settings,
        "themes": themes,
        "version": env!("CARGO_PKG_VERSION"),
        "update": g.update,
        "historyCount": g.history.len(),
        "port": PORT,
    })
}

pub(crate) fn update_settings(st: &St, b: &Value) -> Result<(), String> {
    let mut g = st.lock().map_err(|_| "occupé".to_string())?;
    let mut cur = serde_json::to_value(&g.settings).map_err(|e| e.to_string())?;
    if let (Some(obj), Some(src)) = (cur.as_object_mut(), b.as_object()) {
        for (k, v) in src {
            if k != "custom_themes" && obj.contains_key(k) {
                obj.insert(k.clone(), v.clone());
            }
        }
    }
    let mut next: Settings = serde_json::from_value(cur).map_err(|_| "réglage invalide".to_string())?;
    next.dim = next.dim.min(100);
    next.buddy_volume = next.buddy_volume.min(100);
    if !["melange", "manga", "comics", "none"].contains(&next.buddy_sfx.as_str()) {
        next.buddy_sfx = "melange".into();
    }
    if next.buddy_corner != "bl" {
        next.buddy_corner = "br".into();
    }
    next.discord_id = next.discord_id.trim().chars().filter(|c| c.is_ascii_digit()).collect();
    let known = theme::BUILTIN.iter().any(|t| t.id == next.theme) || next.custom_themes.iter().any(|c| c.id == next.theme);
    if !known {
        next.theme = "plage".into();
    }
    g.settings = next;
    let dir = g.data_dir.clone();
    crate::state::save_settings(&dir, &g.settings);
    Ok(())
}

// Choix d'une image (fenêtre Windows), copiée dans le dossier de l'appli.
pub(crate) fn add_custom_theme(st: &St) -> Result<String, String> {
    let file = crate::pick_image().ok_or_else(|| "aucune image choisie".to_string())?;
    let src = std::path::PathBuf::from(file.trim());
    let ext = src
        .extension()
        .and_then(|e| e.to_str())
        .map(|e| e.to_ascii_lowercase())
        .unwrap_or_else(|| "jpg".into());
    if !["png", "jpg", "jpeg", "webp", "gif", "bmp"].contains(&ext.as_str()) {
        return Err("format d'image non pris en charge".into());
    }
    let name = src.file_stem().and_then(|s| s.to_str()).unwrap_or("Mon thème").chars().take(40).collect::<String>();
    let id = format!(
        "perso{}",
        std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_millis()).unwrap_or(0)
    );
    let mut g = st.lock().map_err(|_| "occupé".to_string())?;
    let dest = g.data_dir.join("themes").join(format!("{}.{}", id, ext));
    std::fs::copy(&src, &dest).map_err(|e| format!("copie impossible : {}", e))?;
    g.settings.custom_themes.push(CustomTheme { id: id.clone(), name, file: format!("{}.{}", id, ext) });
    g.settings.theme = id.clone();
    let dir = g.data_dir.clone();
    crate::state::save_settings(&dir, &g.settings);
    Ok(id)
}

pub(crate) fn remove_custom_theme(st: &St, id: &str) {
    if let Ok(mut g) = st.lock() {
        if let Some(i) = g.settings.custom_themes.iter().position(|c| c.id == id) {
            let c = g.settings.custom_themes.remove(i);
            let _ = std::fs::remove_file(g.data_dir.join("themes").join(&c.file));
            if g.settings.theme == id {
                g.settings.theme = "plage".into();
            }
            let dir = g.data_dir.clone();
            crate::state::save_settings(&dir, &g.settings);
        }
    }
}
