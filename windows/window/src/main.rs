// KasumiDL — fenêtres natives (Tauri 2).
//
// Le moteur de KasumiDL (Go : téléchargements, presse-papiers, icône près de l'horloge…)
// tourne en arrière-plan et sert l'interface sur http://127.0.0.1:47391.
// Ce petit programme affiche cette interface dans de vraies fenêtres Windows (WebView2),
// avec l'icône chibi, au lieu d'une fenêtre de navigateur.
//
// Utilisation (lancé par le moteur) :
//   KasumiDL-Window.exe --label main --url http://127.0.0.1:47391/ --w 940 --h 720
//   KasumiDL-Window.exe --label mini --url http://127.0.0.1:47391/mini --w 380 --h 300 --ontop
//   KasumiDL-Window.exe --close done-12
//   KasumiDL-Window.exe --quit
// Une seule instance : les lancements suivants transmettent leur demande à la première.

#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use std::collections::HashMap;
use std::path::PathBuf;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::Duration;
use tauri::{AppHandle, Manager, PhysicalPosition, Url, WebviewUrl, WebviewWindow, WebviewWindowBuilder, WindowEvent};

// Mêmes options pour toutes les fenêtres (WebView2 l'exige) : celles de Tauri par défaut
// + le son autorisé sans clic (petits bruitages des compagnons).
const BROWSER_ARGS: &str = "--disable-features=msWebOOUI,msPdfOOUI,msSmartScreenProtection --autoplay-policy=no-user-gesture-required";

const BUDDY_W: f64 = 460.0;
const BUDDY_H: f64 = 360.0;

// Place la fenêtre des compagnons dans le coin, juste au-dessus de la barre des tâches.
fn place_buddy(w: &WebviewWindow, corner: &str) {
    let mon = w.primary_monitor().ok().flatten().or_else(|| w.current_monitor().ok().flatten());
    let Some(m) = mon else { return };
    let scale = m.scale_factor();
    let (mx, my, mw, mh) = (m.position().x as f64, m.position().y as f64, m.size().width as f64, m.size().height as f64);
    let (bw, bh) = (BUDDY_W * scale, BUDDY_H * scale);
    let taskbar = 48.0 * scale;
    let x = if corner == "bl" { mx + 8.0 * scale } else { mx + mw - bw - 8.0 * scale };
    let y = my + mh - taskbar - bh;
    let _ = w.set_position(PhysicalPosition::new(x.round() as i32, y.round() as i32));
}

// ------------------------------------------------------------------ taille et position mémorisées
// Fichier texte dans le dossier de KasumiDL : une ligne par fenêtre « label largeur hauteur x y agrandie ».

#[derive(Clone, Copy)]
struct Geo { w: f64, h: f64, x: f64, y: f64, max: bool }

static GEO_GEN: AtomicU64 = AtomicU64::new(0);

fn geo_file() -> Option<PathBuf> {
    let base = std::env::var_os("CLIPDL_DATA").map(PathBuf::from)
        .or_else(|| std::env::var_os("LOCALAPPDATA").map(|d| PathBuf::from(d).join("KasumiDL")))?;
    Some(base.join("fenetres.txt"))
}

fn geo_load() -> HashMap<String, Geo> {
    let mut m = HashMap::new();
    let Some(f) = geo_file() else { return m };
    let Ok(txt) = std::fs::read_to_string(f) else { return m };
    for line in txt.lines() {
        let p: Vec<&str> = line.split_whitespace().collect();
        if p.len() != 6 { continue; }
        let n = |i: usize| p[i].parse::<f64>().ok();
        if let (Some(w), Some(h), Some(x), Some(y)) = (n(1), n(2), n(3), n(4)) {
            if w >= 320.0 && h >= 200.0 && w < 20000.0 && h < 20000.0 {
                m.insert(p[0].to_string(), Geo { w, h, x, y, max: p[5] == "1" });
            }
        }
    }
    m
}

fn remembered(label: &str) -> bool {
    label != "buddy" && !label.starts_with("done-")
}

fn geo_save(w: &WebviewWindow) {
    let label = w.label().to_string();
    if !remembered(&label) || w.is_minimized().unwrap_or(false) { return; }
    let Ok(scale) = w.scale_factor() else { return };
    let mut all = geo_load();
    let max = w.is_maximized().unwrap_or(false);
    let g = if max {
        // agrandie : on garde la taille « normale » d'avant pour la retrouver en sortant du plein écran
        match all.get(&label) { Some(old) => Geo { max: true, ..*old }, None => return }
    } else {
        let (Ok(sz), Ok(pos)) = (w.inner_size(), w.outer_position()) else { return };
        let sz = sz.to_logical::<f64>(scale);
        let pos = pos.to_logical::<f64>(scale);
        if sz.width < 320.0 || sz.height < 200.0 { return; }
        Geo { w: sz.width, h: sz.height, x: pos.x, y: pos.y, max: false }
    };
    all.insert(label, g);
    let Some(f) = geo_file() else { return };
    let mut out = String::new();
    for (k, g) in &all {
        out.push_str(&format!("{} {:.0} {:.0} {:.0} {:.0} {}\n", k, g.w, g.h, g.x, g.y, if g.max { 1 } else { 0 }));
    }
    if let Some(dir) = f.parent() { let _ = std::fs::create_dir_all(dir); }
    let _ = std::fs::write(f, out);
}

// Enregistre un peu après la fin du redimensionnement / déplacement (pas à chaque pixel).
fn geo_save_later(w: &WebviewWindow) {
    let gen = GEO_GEN.fetch_add(1, Ordering::SeqCst) + 1;
    let w = w.clone();
    std::thread::spawn(move || {
        std::thread::sleep(Duration::from_millis(500));
        if GEO_GEN.load(Ordering::SeqCst) == gen { geo_save(&w); }
    });
}

// Le coin haut-gauche (un peu décalé) est-il sur un écran branché ? Sinon on recentre.
fn on_screen(app: &AppHandle, g: &Geo) -> bool {
    let Ok(mons) = app.available_monitors() else { return false };
    mons.iter().any(|m| {
        let s = m.scale_factor();
        let (mx, my) = (m.position().x as f64 / s, m.position().y as f64 / s);
        let (mw, mh) = (m.size().width as f64 / s, m.size().height as f64 / s);
        let (px, py) = (g.x + 60.0, g.y + 20.0);
        px >= mx && px < mx + mw && py >= my && py < my + mh
    })
}

#[derive(Debug, Clone)]
struct Req {
    label: String,
    url: Option<String>,
    w: f64,
    h: f64,
    title: String,
    ontop: bool,
    close: Option<String>,
    quit: bool,
    buddy: bool,        // fenêtre transparente des compagnons (clics qui passent au travers)
    corner: String,     // br | bl
}

fn parse(args: &[String]) -> Req {
    let mut r = Req {
        label: "main".to_string(),
        url: None,
        w: 940.0,
        h: 720.0,
        title: "KasumiDL".to_string(),
        ontop: false,
        close: None,
        quit: false,
        buddy: false,
        corner: "br".to_string(),
    };
    let mut i = 1; // args[0] = le programme
    while i < args.len() {
        let next = args.get(i + 1).cloned();
        match args[i].as_str() {
            "--label" => {
                if let Some(v) = next {
                    r.label = v;
                }
                i += 1;
            }
            "--url" => {
                r.url = next;
                i += 1;
            }
            "--w" => {
                if let Some(v) = next.and_then(|v| v.parse::<f64>().ok()) {
                    r.w = v;
                }
                i += 1;
            }
            "--h" => {
                if let Some(v) = next.and_then(|v| v.parse::<f64>().ok()) {
                    r.h = v;
                }
                i += 1;
            }
            "--title" => {
                if let Some(v) = next {
                    r.title = v;
                }
                i += 1;
            }
            "--close" => {
                r.close = next;
                i += 1;
            }
            "--corner" => {
                if let Some(v) = next {
                    r.corner = v;
                }
                i += 1;
            }
            "--buddy" => r.buddy = true,
            "--ontop" => r.ontop = true,
            "--quit" => r.quit = true,
            _ => {}
        }
        i += 1;
    }
    r
}

// Seules les pages du moteur local sont autorisées.
fn local_url(u: &str) -> Option<Url> {
    let url = Url::parse(u).ok()?;
    match url.host_str() {
        Some("127.0.0.1") | Some("localhost") if url.scheme() == "http" => Some(url),
        _ => None,
    }
}

// Ouvre (ou ramène au premier plan) la fenêtre demandée. Renvoie false s'il n'y avait rien à faire.
fn handle(app: &AppHandle, r: &Req) -> bool {
    if r.quit {
        for w in app.webview_windows().values() {
            geo_save(w);
        }
        app.exit(0);
        return true;
    }
    if let Some(label) = &r.close {
        if let Some(w) = app.get_webview_window(label) {
            let _ = w.close();
        }
        return false;
    }
    if r.buddy {
        if let Some(w) = app.get_webview_window("buddy") {
            place_buddy(&w, &r.corner);
            return true;
        }
        let url = match r.url.as_deref().and_then(local_url) {
            Some(u) => u,
            None => return false,
        };
        let built = WebviewWindowBuilder::new(app, "buddy", WebviewUrl::External(url))
            .title("KasumiDL · compagnons")
            .inner_size(BUDDY_W, BUDDY_H)
            .decorations(false)
            .transparent(true)
            .shadow(false)
            .resizable(false)
            .skip_taskbar(true)
            .always_on_top(true)
            .focused(false)
            .additional_browser_args(BROWSER_ARGS)
            .build();
        return match built {
            Ok(w) => {
                let _ = w.set_ignore_cursor_events(true); // les clics passent au travers
                place_buddy(&w, &r.corner);
                true
            }
            Err(_) => false,
        };
    }
    if let Some(w) = app.get_webview_window(&r.label) {
        let _ = w.unminimize();
        let _ = w.show();
        let _ = w.set_focus();
        return true;
    }
    let url = match r.url.as_deref().and_then(local_url) {
        Some(u) => u,
        None => return false,
    };
    let geo = if remembered(&r.label) { geo_load().get(&r.label).copied() } else { None };
    let (w0, h0) = geo.map(|g| (g.w, g.h)).unwrap_or((r.w, r.h));
    let mut b = WebviewWindowBuilder::new(app, &r.label, WebviewUrl::External(url))
        .title(&r.title)
        .inner_size(w0, h0)
        .min_inner_size(320.0, 200.0)
        .always_on_top(r.ontop)
        .disable_drag_drop_handler() // laisse la page recevoir les liens glissés
        .additional_browser_args(BROWSER_ARGS)
        .focused(true);
    match geo {
        Some(g) if on_screen(app, &g) => b = b.position(g.x, g.y),
        _ if r.label == "main" => b = b.center(),
        _ => {}
    }
    match b.build() {
        Ok(w) => {
            if geo.map(|g| g.max).unwrap_or(false) {
                let _ = w.maximize();
            }
            if remembered(&r.label) {
                let ww = w.clone();
                w.on_window_event(move |e| match e {
                    WindowEvent::Resized(_) | WindowEvent::Moved(_) => geo_save_later(&ww),
                    WindowEvent::CloseRequested { .. } => geo_save(&ww),
                    _ => {}
                });
            }
            let _ = w.set_focus();
            true
        }
        Err(_) => false,
    }
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    let first = parse(&args);
    tauri::Builder::default()
        .plugin(tauri_plugin_single_instance::init(|app, argv, _cwd| {
            let r = parse(&argv);
            handle(app, &r);
        }))
        .setup(move |app| {
            let h = app.handle().clone();
            if !handle(&h, &first) && h.webview_windows().is_empty() {
                h.exit(0); // rien à afficher (ex. --close sans fenêtre ouverte)
            }
            Ok(())
        })
        .build(tauri::generate_context!())
        .expect("impossible de démarrer les fenêtres KasumiDL")
        .run(|_app, _event| {});
}
