// Paroles synchronisées depuis LRCLIB (gratuit, sans compte).

use crate::state::{LyricLine, Lyrics, Track};
use serde_json::Value;
use std::time::Duration;

const UA: &str = "KasumiTunes/1.0 (https://github.com/KaisukeSieg/KasumiDL)";

pub fn fetch(t: &Track) -> Lyrics {
    let mut out = Lyrics { key: t.id.clone(), status: "none".into(), ..Default::default() };
    if t.title.is_empty() {
        return out;
    }
    let agent = ureq::AgentBuilder::new().timeout(Duration::from_secs(12)).user_agent(UA).build();
    let has = |v: &Value| {
        !v["syncedLyrics"].as_str().unwrap_or("").is_empty() || !v["plainLyrics"].as_str().unwrap_or("").is_empty()
    };

    // 1) correspondance exacte (titre, artiste, album, durée)
    let mut req = agent.get("https://lrclib.net/api/get").query("track_name", &t.title).query("artist_name", &t.artist);
    if !t.album.is_empty() {
        req = req.query("album_name", &t.album);
    }
    let dur = t.duration.round() as i64;
    if dur > 0 {
        req = req.query("duration", &dur.to_string());
    }
    let mut found: Option<Value> = req.call().ok().and_then(|r| r.into_json::<Value>().ok()).filter(|v: &Value| has(v));

    // 2) recherche plus large, en préférant les paroles synchronisées à la bonne durée
    if found.is_none() {
        let q = agent.get("https://lrclib.net/api/search").query("track_name", &t.title).query("artist_name", &t.artist);
        if let Ok(r) = q.call() {
            if let Ok(Value::Array(list)) = r.into_json::<Value>() {
                let score = |v: &Value| {
                    let synced = !v["syncedLyrics"].as_str().unwrap_or("").is_empty();
                    let d = (v["duration"].as_f64().unwrap_or(0.0) - t.duration).abs();
                    (if synced { 0 } else { 100_000 }) + (d * 10.0) as i64
                };
                found = list.iter().filter(|v| has(*v)).min_by_key(|v| score(*v)).cloned();
            }
        }
    }

    if let Some(v) = found {
        let synced = parse_lrc(v["syncedLyrics"].as_str().unwrap_or(""));
        out.plain = v["plainLyrics"].as_str().unwrap_or("").to_string();
        if !synced.is_empty() {
            out.synced = synced;
            out.status = "ok".into();
        } else if !out.plain.is_empty() {
            out.status = "plain".into();
        }
    }
    out
}

fn parse_time(tag: &str) -> Option<f64> {
    let (m, s) = tag.split_once(':')?;
    let m: f64 = m.trim().parse().ok()?;
    let s: f64 = s.trim().parse().ok()?;
    Some(m * 60.0 + s)
}

fn parse_lrc(s: &str) -> Vec<LyricLine> {
    let mut out = Vec::new();
    for line in s.lines() {
        let mut rest = line.trim();
        let mut times = Vec::new();
        while rest.starts_with('[') {
            match rest.find(']') {
                Some(end) => {
                    if let Some(t) = parse_time(&rest[1..end]) {
                        times.push(t);
                    }
                    rest = &rest[end + 1..];
                }
                None => break,
            }
        }
        let text = rest.trim().to_string();
        for t in times {
            out.push(LyricLine { t, text: text.clone() });
        }
    }
    out.sort_by(|a, b| a.t.partial_cmp(&b.t).unwrap_or(std::cmp::Ordering::Equal));
    out
}
