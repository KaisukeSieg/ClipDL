// Discord Rich Presence : « Écoute KasumiTunes » avec le titre, l'artiste, la pochette et le temps.
// Protocole IPC de Discord (tube nommé \\.\pipe\discord-ipc-N), sans dépendance externe.

use crate::state::{Settings, St, Track};
use serde_json::{json, Value};
use std::fs::{File, OpenOptions};
use std::io::{self, Read, Write};
use std::sync::mpsc::{channel, RecvTimeoutError, Sender};
use std::sync::{Mutex, OnceLock};
use std::thread;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

static TX: OnceLock<Mutex<Sender<()>>> = OnceLock::new();

/// Demande une mise à jour (le fil Discord compare et n'envoie que ce qui change).
pub fn refresh() {
    if let Some(tx) = TX.get() {
        if let Ok(tx) = tx.lock() {
            let _ = tx.send(());
        }
    }
}

pub fn start(st: St) {
    let (tx, rx) = channel::<()>();
    let _ = TX.set(Mutex::new(tx));
    thread::spawn(move || {
        let mut ipc = Ipc::default();
        loop {
            match rx.recv_timeout(Duration::from_secs(15)) {
                Ok(()) | Err(RecvTimeoutError::Timeout) => {}
                Err(RecvTimeoutError::Disconnected) => return,
            }
            while rx.try_recv().is_ok() {}
            let (s, t) = match st.lock() {
                Ok(g) => (g.settings.clone(), g.track.clone()),
                Err(_) => continue,
            };
            let id = s.discord_id.trim().to_string();
            let on = s.discord && !id.is_empty();
            ipc.update(&id, on, if on { activity(&s, &t) } else { None });
        }
    });
}

fn clip(s: &str, n: usize) -> String {
    let mut x: String = s.chars().take(n).collect();
    while x.chars().count() < 2 {
        x.push(' ');
    }
    x
}

fn now_ms() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as i64)
        .unwrap_or(0)
}

fn activity(s: &Settings, t: &Track) -> Option<Value> {
    if t.title.is_empty() || (!t.playing && s.discord_hide_paused) {
        return None;
    }
    let artist = if t.artist.is_empty() { "YouTube Music" } else { t.artist.as_str() };
    let mut a = json!({
        "type": 2,
        "details": clip(&t.title, 120),
        "state": clip(artist, 120),
    });
    if t.playing && t.duration > 0.0 {
        let start = now_ms() - (t.position * 1000.0) as i64;
        a["timestamps"] = json!({ "start": start, "end": start + (t.duration * 1000.0) as i64 });
    } else if !t.playing {
        a["state"] = json!(clip(&format!("En pause · {}", artist), 120));
    }
    let album = if t.album.is_empty() { "KasumiTunes" } else { t.album.as_str() };
    let mut assets = json!({ "large_text": clip(album, 120) });
    if t.art.starts_with("https://") && t.art.len() <= 256 {
        assets["large_image"] = json!(t.art);
    }
    a["assets"] = assets;
    if t.url.starts_with("https://") {
        a["buttons"] = json!([{ "label": "Écouter sur YouTube Music", "url": t.url }]);
    }
    Some(a)
}

// Même activité ? (le début du morceau peut bouger d'une seconde à chaque envoi)
fn same(a: &Value, b: &Value) -> bool {
    if a.is_null() || b.is_null() {
        return a.is_null() && b.is_null();
    }
    for k in ["details", "state", "assets", "buttons"] {
        if a[k] != b[k] {
            return false;
        }
    }
    let sa = a["timestamps"]["start"].as_i64();
    let sb = b["timestamps"]["start"].as_i64();
    match (sa, sb) {
        (Some(x), Some(y)) => (x - y).abs() < 3000,
        (None, None) => true,
        _ => false,
    }
}

#[derive(Default)]
struct Ipc {
    pipe: Option<File>,
    id: String,
    last: Option<Value>,
    nonce: u64,
}

impl Ipc {
    fn connect(&mut self) -> bool {
        for i in 0..10 {
            let path = format!(r"\\.\pipe\discord-ipc-{}", i);
            if let Ok(mut f) = OpenOptions::new().read(true).write(true).open(&path) {
                let hs = json!({ "v": 1, "client_id": self.id });
                if send(&mut f, 0, &hs).is_ok() {
                    if let Ok((op, _)) = recv(&mut f) {
                        if op == 1 {
                            self.pipe = Some(f);
                            return true;
                        }
                    }
                }
            }
        }
        false
    }

    fn set_activity(&mut self, act: &Value) -> io::Result<()> {
        self.nonce += 1;
        let payload = json!({
            "cmd": "SET_ACTIVITY",
            "args": { "pid": std::process::id(), "activity": act },
            "nonce": format!("kt-{}", self.nonce),
        });
        let f = self.pipe.as_mut().ok_or_else(|| io::Error::new(io::ErrorKind::NotConnected, "discord"))?;
        send(f, 1, &payload)?;
        recv(f).map(|_| ())
    }

    fn update(&mut self, id: &str, enabled: bool, want: Option<Value>) {
        if !enabled {
            if self.pipe.is_some() {
                let _ = self.set_activity(&Value::Null);
            }
            self.pipe = None;
            self.last = None;
            return;
        }
        if id != self.id {
            self.pipe = None;
            self.id = id.to_string();
            self.last = None;
        }
        let wv = want.unwrap_or(Value::Null);
        match &self.last {
            Some(l) if same(l, &wv) => return,
            None if wv.is_null() => return,
            _ => {}
        }
        if self.pipe.is_none() && !self.connect() {
            return; // Discord fermé : on réessaiera
        }
        if self.set_activity(&wv).is_err() {
            self.pipe = None;
            if !(self.connect() && self.set_activity(&wv).is_ok()) {
                return;
            }
        }
        self.last = Some(wv);
    }
}

fn send(f: &mut File, op: u32, v: &Value) -> io::Result<()> {
    let body = v.to_string().into_bytes();
    let mut buf = Vec::with_capacity(8 + body.len());
    buf.extend_from_slice(&op.to_le_bytes());
    buf.extend_from_slice(&(body.len() as u32).to_le_bytes());
    buf.extend_from_slice(&body);
    f.write_all(&buf)?;
    f.flush()
}

fn recv(f: &mut File) -> io::Result<(u32, Value)> {
    let mut h = [0u8; 8];
    f.read_exact(&mut h)?;
    let op = u32::from_le_bytes([h[0], h[1], h[2], h[3]]);
    let len = u32::from_le_bytes([h[4], h[5], h[6], h[7]]) as usize;
    if len > 1 << 20 {
        return Err(io::Error::new(io::ErrorKind::InvalidData, "trame trop grande"));
    }
    let mut b = vec![0u8; len];
    f.read_exact(&mut b)?;
    Ok((op, serde_json::from_slice(&b).unwrap_or(Value::Null)))
}
