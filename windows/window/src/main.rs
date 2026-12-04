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

use tauri::{AppHandle, Manager, Url, WebviewUrl, WebviewWindowBuilder};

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
        app.exit(0);
        return true;
    }
    if let Some(label) = &r.close {
        if let Some(w) = app.get_webview_window(label) {
            let _ = w.close();
        }
        return false;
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
    let mut b = WebviewWindowBuilder::new(app, &r.label, WebviewUrl::External(url))
        .title(&r.title)
        .inner_size(r.w, r.h)
        .min_inner_size(320.0, 200.0)
        .always_on_top(r.ontop)
        .disable_drag_drop_handler() // laisse la page recevoir les liens glissés
        .focused(true);
    if r.label == "main" {
        b = b.center();
    }
    match b.build() {
        Ok(w) => {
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
