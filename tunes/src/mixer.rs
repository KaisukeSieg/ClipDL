// Mélangeur de volume Windows : on surveille le curseur de KasumiTunes pour que les compagnons
// réagissent aussi quand on le bouge là-bas.
//
// Le son de la page YouTube Music sort d'un processus WebView2 (msedgewebview2.exe), enfant de
// KasumiTunes. On cherche donc les sessions audio dont le processus descend de KasumiTunes, puis on
// lit leur volume toutes les 120 ms (simple et léger, pas de rappel COM à implémenter).

use crate::state::St;
use tauri::AppHandle;

#[cfg(not(windows))]
pub fn start(_app: AppHandle, _st: St) {}

#[cfg(windows)]
pub fn start(app: AppHandle, st: St) {
    std::thread::spawn(move || unsafe { imp::run(app, st) });
}

#[cfg(windows)]
mod imp {
    use super::*;
    use std::collections::HashMap;
    use std::time::{Duration, Instant};
    use windows::core::Interface;
    use windows::Win32::Foundation::CloseHandle;
    use windows::Win32::Media::Audio::{
        eConsole, eRender, IAudioSessionControl2, IAudioSessionManager2, IMMDeviceEnumerator, ISimpleAudioVolume,
        MMDeviceEnumerator,
    };
    use windows::Win32::System::Com::{CoCreateInstance, CoInitializeEx, CLSCTX_ALL, COINIT_MULTITHREADED};
    use windows::Win32::System::Diagnostics::ToolHelp::{
        CreateToolhelp32Snapshot, Process32FirstW, Process32NextW, PROCESSENTRY32W, TH32CS_SNAPPROCESS,
    };

    // pid -> pid du parent
    unsafe fn parents() -> HashMap<u32, u32> {
        let mut m = HashMap::new();
        let Ok(snap) = CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0) else { return m };
        let mut e = PROCESSENTRY32W { dwSize: std::mem::size_of::<PROCESSENTRY32W>() as u32, ..Default::default() };
        if Process32FirstW(snap, &mut e).is_ok() {
            loop {
                m.insert(e.th32ProcessID, e.th32ParentProcessID);
                if Process32NextW(snap, &mut e).is_err() {
                    break;
                }
            }
        }
        let _ = CloseHandle(snap);
        m
    }

    fn descends_from(pid: u32, me: u32, tree: &HashMap<u32, u32>) -> bool {
        let mut p = pid;
        for _ in 0..6 {
            if p == me {
                return true;
            }
            match tree.get(&p) {
                Some(&pp) if pp != 0 && pp != p => p = pp,
                _ => return false,
            }
        }
        false
    }

    // Les sessions audio (volume réglable) qui appartiennent à KasumiTunes, sur la sortie par défaut.
    unsafe fn our_sessions(me: u32) -> Vec<ISimpleAudioVolume> {
        let mut out = vec![];
        let Ok(en) = CoCreateInstance::<_, IMMDeviceEnumerator>(&MMDeviceEnumerator, None, CLSCTX_ALL) else { return out };
        let Ok(dev) = en.GetDefaultAudioEndpoint(eRender, eConsole) else { return out };
        let Ok(mgr) = dev.Activate::<IAudioSessionManager2>(CLSCTX_ALL, None) else { return out };
        let Ok(list) = mgr.GetSessionEnumerator() else { return out };
        let n = list.GetCount().unwrap_or(0);
        let tree = parents();
        for i in 0..n {
            let Ok(c) = list.GetSession(i) else { continue };
            let Ok(c2) = c.cast::<IAudioSessionControl2>() else { continue };
            let pid = c2.GetProcessId().unwrap_or(0);
            if pid == 0 || !descends_from(pid, me, &tree) {
                continue;
            }
            if let Ok(v) = c.cast::<ISimpleAudioVolume>() {
                out.push(v);
            }
        }
        out
    }

    unsafe fn level(s: &[ISimpleAudioVolume]) -> Option<f64> {
        // plusieurs sessions possibles : on prend la première qui répond (Windows les règle ensemble)
        for v in s {
            if let Ok(x) = v.GetMasterVolume() {
                let muted = v.GetMute().map(|b| b.as_bool()).unwrap_or(false);
                return Some(if muted { 0.0 } else { (x as f64 * 100.0).round() });
            }
        }
        None
    }

    pub unsafe fn run(app: AppHandle, st: St) {
        let _ = CoInitializeEx(None, COINIT_MULTITHREADED);
        let me = std::process::id();
        let mut sessions: Vec<ISimpleAudioVolume> = vec![];
        let mut rescan = Instant::now() - Duration::from_secs(60);
        loop {
            // nouvelle recherche toutes les 4 s si rien trouvé, toutes les 30 s sinon (changement de sortie audio…)
            let every = if sessions.is_empty() { 4 } else { 30 };
            if rescan.elapsed() >= Duration::from_secs(every) {
                sessions = our_sessions(me);
                rescan = Instant::now();
            }
            match level(&sessions) {
                Some(v) => crate::buddy::volume_live(&app, &st, v, 1),
                None => sessions.clear(),
            }
            std::thread::sleep(Duration::from_millis(120));
        }
    }
}
