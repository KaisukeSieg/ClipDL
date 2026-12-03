const API = "http://127.0.0.1:47391";
const $ = (s) => document.querySelector(s);
let tab = null;

function setStatus(ok) {
  $("#dot").className = "dot " + (ok ? "ok" : "bad");
  $("#status").textContent = ok ? "connecté" : "appli fermée";
  $("#launch").style.display = ok ? "none" : "block";
}

const stateText = (j) => {
  if (j.status === "running") {
    if (j.phase && j.phase.startsWith("convert")) return "Conversion…";
    return j.pct >= 0 ? Math.round(j.pct) + " %" : "Analyse…";
  }
  return { pending: "En attente", done: "Terminé ✓", error: "Erreur", canceled: "Annulé" }[j.status] || j.status;
};

function render(S) {
  const p = S.pixiv || {};
  $("#pixiv").textContent = p.connected
    ? `Pixiv : connecté${p.name ? " (" + p.name + ")" : ""}${p.premium ? " · Premium" : ""} ✓`
    : p.checking ? "Pixiv : vérification…" : "Pixiv : non connecté (ouvre pixiv.net et connecte-toi)";
  $("#pixivBtn").hidden = !!p.connected;
  const jobs = [...(S.jobs || [])].reverse().slice(0, 4);
  $("#jobsSec").hidden = !jobs.length;
  $("#jobs").innerHTML = "";
  for (const j of jobs) {
    const d = document.createElement("div");
    d.className = "job " + j.status;
    d.innerHTML = `<div class="t"></div><div class="s"></div>` +
      (j.status === "running" ? `<div class="bar"><i style="width:${j.pct >= 0 ? j.pct : 15}%"></i></div>` : "");
    d.querySelector(".t").textContent = (j.format && j.format !== "auto" ? "[" + j.format.toUpperCase() + "] " : "") + (j.title || j.url);
    d.querySelector(".s").textContent = j.site + " · " + stateText(j);
    $("#jobs").appendChild(d);
  }
}

function connect() {
  const es = new EventSource(API + "/api/events");
  es.onmessage = (e) => { setStatus(true); render(JSON.parse(e.data)); };
  es.onerror = () => { setStatus(false); };
}

async function init() {
  [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  const ok = tab && /^https?:/.test(tab.url);
  $("#page").textContent = ok ? (tab.title || tab.url) : "Cette page ne contient rien à télécharger.";
  $("#page").title = tab ? tab.url : "";
  document.querySelectorAll("button[data-f]").forEach((b) => {
    b.disabled = !ok;
    b.onclick = () => {
      $("#msg").textContent = "Envoi…";
      chrome.runtime.sendMessage({ type: "download", url: tab.url, format: b.dataset.f, tabId: tab.id }, (r) => {
        $("#msg").textContent = r && r.msg ? r.msg : "KasumiDL ne répond pas";
      });
    };
  });
  $("#launchBtn").onclick = () => {
    $("#msg").textContent = "Lancement de KasumiDL… (accepte la demande de Chrome)";
    chrome.runtime.sendMessage({ type: "launch", tabId: tab && tab.id }, (r) => {
      $("#msg").textContent = r && r.ok ? "KasumiDL est lancé ✓" : "Impossible de lancer KasumiDL.";
    });
  };
  $("#open").onclick = () => fetch(API + "/api/open", { method: "POST", headers: { "X-ClipDL": "1" } });
  $("#pixivBtn").onclick = () => chrome.tabs.create({ url: "https://accounts.pixiv.net/login" });
  chrome.storage.local.get({ hover: true }, (v) => ($("#hover").checked = v.hover));
  $("#hover").onchange = (e) => chrome.storage.local.set({ hover: e.target.checked });
  connect();
}
init();
