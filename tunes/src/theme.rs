// Thèmes Béatrix & Kasumi pour l'interface de YouTube Music.

use crate::state::Settings;
use crate::PORT;

pub struct Builtin {
    pub id: &'static str,
    pub name: &'static str,
    pub a1: &'static str,
    pub a2: &'static str,
    pub image: bool,
}

pub const BUILTIN: &[Builtin] = &[
    Builtin { id: "plage", name: "Rendez-vous à la plage", a1: "#F07A1E", a2: "#1FB5A8", image: true },
    Builtin { id: "sieste", name: "Sieste de couple", a1: "#B3214F", a2: "#7B3FC4", image: true },
    Builtin { id: "duo", name: "Duo (couleurs seules)", a1: "#F07A1E", a2: "#B3214F", image: false },
    Builtin { id: "aucun", name: "YouTube Music d'origine", a1: "#FF0033", a2: "#FF0033", image: false },
];

/// Couleurs (a1, a2) et adresse de l'image du thème choisi.
pub fn palette(s: &Settings) -> (String, String, Option<String>) {
    if let Some(b) = BUILTIN.iter().find(|b| b.id == s.theme) {
        let img = if b.image { Some(format!("http://127.0.0.1:{}/theme/{}.jpg", PORT, b.id)) } else { None };
        return (b.a1.into(), b.a2.into(), img);
    }
    if let Some(c) = s.custom_themes.iter().find(|c| c.id == s.theme) {
        return ("#F07A1E".into(), "#B3214F".into(), Some(format!("http://127.0.0.1:{}/theme/custom/{}", PORT, c.id)));
    }
    ("#F07A1E".into(), "#1FB5A8".into(), None)
}

pub fn css(s: &Settings) -> String {
    if s.theme == "aucun" {
        return String::new();
    }
    let (a1, a2, img) = palette(s);
    let k = (s.dim.min(100) as f64) / 100.0;
    let bg = match img {
        Some(u) => format!(
            "linear-gradient(180deg, rgba(8,6,16,{:.2}) 0%, rgba(8,6,16,{:.2}) 45%, rgba(8,6,16,{:.2}) 100%), url(\"{}\") center 30% / cover no-repeat fixed",
            0.35 + 0.5 * k,
            0.55 + 0.4 * k,
            0.75 + 0.22 * k,
            u
        ),
        None => format!(
            "radial-gradient(900px 500px at 0% 0%, {a1}38, transparent 70%), radial-gradient(900px 600px at 100% 100%, {a2}33, transparent 70%), #0e0912"
        ),
    };
    format!(
        r#"
:root, ytmusic-app {{ --kt-a1: {a1}; --kt-a2: {a2}; --ytmusic-brand-background-solid: transparent; }}
html {{ background: {bg} !important; background-color: #0b0710 !important; }}
body {{ background: transparent !important; }}
ytmusic-browse-response > #background, ytmusic-browse-response .background-gradient, ytmusic-browse-response #header-background,
ytmusic-app-layout > #background, .immersive-background {{ display: none !important; }}
ytmusic-app, ytmusic-app-layout, #layout, #content, #contents, ytmusic-browse-response, ytmusic-search-page, ytmusic-player-page,
ytmusic-section-list-renderer, ytmusic-tabbed-search-results-renderer, #background, .background-gradient,
#mini-guide-background, ytmusic-browse-response #background, ytmusic-detail-header-renderer, #header.ytmusic-browse-response {{
  background: transparent !important; background-color: transparent !important; }}
#nav-bar-background, #mini-guide-background, #guide-wrapper, tp-yt-app-drawer #contentContainer {{
  background: rgba(14, 9, 20, .55) !important; backdrop-filter: blur(16px) saturate(1.2); border: 0 !important; }}
#nav-bar-divider {{ display: none !important; }}
ytmusic-player-bar {{ background: rgba(12, 8, 18, .72) !important; backdrop-filter: blur(18px) saturate(1.25);
  border-top: 1px solid rgba(255,255,255,.07); }}
ytmusic-player-page {{ background: rgba(8, 6, 14, .35) !important; }}
#side-panel, ytmusic-player-page #side-panel {{ background: rgba(10, 7, 16, .55) !important; backdrop-filter: blur(14px); border-radius: 14px; }}
#progress-bar.ytmusic-player-bar, tp-yt-paper-slider#progress-bar {{
  --paper-slider-active-color: {a1} !important; --paper-slider-knob-color: {a1} !important;
  --paper-slider-knob-start-color: {a1} !important; --paper-slider-secondary-color: rgba(255,255,255,.28) !important; }}
#progress-bar #primaryProgress, #sliderBar #primaryProgress {{ background: linear-gradient(90deg, {a1}, {a2}) !important; }}
#volume-slider {{ --paper-slider-active-color: {a2} !important; --paper-slider-knob-color: {a2} !important; }}
ytmusic-guide-entry-renderer[active] tp-yt-paper-item, ytmusic-pivot-bar-item-renderer.iron-selected {{
  background: linear-gradient(90deg, {a1}40, {a2}26) !important; border-radius: 10px; }}
ytmusic-chip-cloud-chip-renderer[is-selected] a, ytmusic-chip-cloud-chip-renderer[chip-style="STYLE_PRIMARY"] a {{
  background: linear-gradient(135deg, {a1}, {a2}) !important; color: #fff !important; }}
::selection {{ background: {a1}; color: #fff; }}
::-webkit-scrollbar-thumb {{ background: linear-gradient({a1}88, {a2}88) !important; border-radius: 8px; }}
"#
    )
}
