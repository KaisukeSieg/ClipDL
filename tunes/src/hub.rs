// « Espace KasumiTunes » : statistiques, historique, thèmes et paramètres affichés DANS la fenêtre
// YouTube Music (panneau intégré, comme Prism), au lieu de petites fenêtres séparées.
//
// La page envoie l'évènement « kt-hub » ({op, …}) ; l'appli répond en appelant window.__kt.hubData(…).
// Tout passe par l'IPC de Tauri : aucune requête de la page vers 127.0.0.1.

use crate::state::St;
use crate::{server, theme, PORT};
use serde_json::{json, Value};
use tauri::AppHandle;

/// Ouvre l'espace KasumiTunes sur une page (now, stats, history, themes, settings, about).
pub fn open(app: &AppHandle, page: &str) {
    crate::show_main(app);
    crate::page_call(app, "hub", &json!(page));
}

pub fn handle(app: &AppHandle, st: &St, v: &Value) {
    match v["op"].as_str().unwrap_or("") {
        "load" => push(app, st, true),
        "status" => push(app, st, false),
        "set" => {
            if let Some(obj) = v["set"].as_object() {
                let res = server::update_settings(st, &Value::Object(obj.clone()));
                crate::apply_settings(app, st);
                if let Err(e) = res {
                    crate::toast(app, &e);
                }
            }
            push_settings(app, st);
        }
        "theme-add" => {
            let (app, st) = (app.clone(), st.clone());
            std::thread::spawn(move || match server::add_custom_theme(&st) {
                Ok(_) => {
                    crate::apply_settings(&app, &st);
                    push(&app, &st, true);
                    crate::toast(&app, "Thème ajouté ✓");
                }
                Err(e) => crate::toast(&app, &format!("Thème : {}", e)),
            });
        }
        "theme-remove" => {
            server::remove_custom_theme(st, v["id"].as_str().unwrap_or(""));
            crate::apply_settings(app, st);
            push(app, st, true);
        }
        "history-clear" => {
            if let Ok(mut g) = st.lock() {
                g.history.clear();
                let dir = g.data_dir.clone();
                crate::state::save_history(&dir, &[]);
            }
            push(app, st, true);
            crate::toast(app, "Historique effacé");
        }
        "open" => {
            if let Some(u) = v["url"].as_str() {
                if u.starts_with("https://") {
                    crate::open_external(u);
                }
            }
        }
        "cmd" => crate::command(app, st, v["cmd"].as_str().unwrap_or(""), v["arg"].as_f64()),
        _ => {}
    }
}

/// Réglages seulement (après un changement) : léger.
fn push_settings(app: &AppHandle, st: &St) {
    let v = match st.lock() {
        Ok(g) => json!({ "settings": g.settings, "historyCount": g.history.len() }),
        Err(_) => return,
    };
    crate::page_call(app, "hubData", &v);
}

/// État complet (full) ou juste l'état qui bouge (mise à jour, minuteur).
fn push(app: &AppHandle, st: &St, full: bool) {
    let v = match st.lock() {
        Ok(g) => {
            let (a1, a2, _) = theme::palette(&g.settings);
            let mut v = json!({
                "settings": g.settings,
                "version": env!("CARGO_PKG_VERSION"),
                "update": g.update,
                "sleep": crate::extras::sleep_left(&g),
                "historyCount": g.history.len(),
                "port": PORT,
                "a1": a1, "a2": a2,
            });
            if full {
                let mut themes: Vec<Value> = theme::BUILTIN
                    .iter()
                    .map(|b| {
                        let thumb = if b.image { theme::image_data(b.id, &g.settings, &g.data_dir, true) } else { None };
                        json!({ "id": b.id, "name": b.name, "a1": b.a1, "a2": b.a2, "thumb": thumb, "custom": false })
                    })
                    .collect();
                for c in &g.settings.custom_themes {
                    let thumb = theme::image_data(&c.id, &g.settings, &g.data_dir, true);
                    themes.push(json!({ "id": c.id, "name": c.name, "a1": "#F07A1E", "a2": "#B3214F", "thumb": thumb, "custom": true }));
                }
                v["themes"] = json!(themes);
                v["history"] = json!(g.history);
                v["icon"] = json!(theme::data_url(server::ICON, "image/png"));
            }
            v
        }
        Err(_) => return,
    };
    crate::page_call(app, "hubData", &v);
}
