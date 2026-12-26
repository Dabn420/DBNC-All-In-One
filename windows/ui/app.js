"use strict";
const T = location.hash.slice(1), $ = id => document.getElementById(id);
let S = {}, R = {}, W = {}, wname = "", mode = "", first = "", last = 0, lastText = -1, tab = "", timer = 0, tick = 0, wordStep = "";

async function api(path, body) {
  const r = await fetch("/api/" + path, { method: body ? "POST" : "GET", headers: { "X-Token": T, "Content-Type": "application/json" }, body: body ? JSON.stringify(body) : undefined });
  let o = {}; try { o = await r.json(); } catch { }
  if (r.status === 401) { await gate(); throw new Error("locked"); }
  if (!r.ok) throw Object.assign(new Error(o.error || "Something went wrong."), { wait: o.wait || 0 });
  return o;
}
// Everything is put on the page as text, never as HTML.
function el(tag, cls, text, ...kids) { const e = document.createElement(tag); if (cls) e.className = cls; if (text != null) e.textContent = text; e.append(...kids.filter(Boolean)); return e; }
const kv = (k, v, cls) => { const d = el("div", "kv"); d.append(el("span", "", k), el("b", cls, v)); return d; };
const btn = (t, f, cls) => { const b = el("button", cls, t); b.type = "button"; b.onclick = f; return b; };
const row = (...b) => el("div", "row", null, ...b);
const p = (t, cls) => el("p", cls, t);
// A card isn't drawn again while someone types in it, and the pressed button keeps its place.
function card(id, title, ...kids) {
  const c = $(id), at = document.activeElement; if (c.contains(at) && /INPUT|SELECT|TEXTAREA/.test(at.tagName)) return;
  const had = c.contains(at) && at.tagName === "BUTTON" ? at.textContent : "", y = [...c.querySelectorAll("pre.tall")].map(x => x.scrollTop);
  c.hidden = false; c.replaceChildren(...(title ? [el("h2", "", title)] : []), ...kids.filter(Boolean));
  if (had) { const b = [...c.querySelectorAll("button")].find(x => x.textContent === had); if (b) b.focus({ preventScroll: true }); }
  c.querySelectorAll("pre.tall").forEach((x, i) => x.scrollTop = y[i] ?? x.scrollHeight);
}
const num = (n, d = 0) => Number(n || 0).toLocaleString("en-US", { maximumFractionDigits: d, minimumFractionDigits: d });
const speed = h => h >= 1000 ? num(h / 1000, 2) + " kH/s" : num(h, h < 100 ? 1 : 0) + " H/s";
const plural = (n, w) => num(n) + " " + w + (n === 1 ? "" : "s");
const coins = v => Number(v || 0).toLocaleString("en-US", { maximumFractionDigits: 8, minimumFractionDigits: 2 });
function ago(ms) { const s = (Date.now() - ms) / 1000; return s < 60 ? "just now" : s < 3600 ? Math.floor(s / 60) + " min ago" : s < 86400 ? Math.floor(s / 3600) + " h ago" : new Date(ms).toLocaleDateString("en-US", { month: "short", day: "numeric", year: "numeric" }); }
function lasted(s) { const m = Math.floor(s / 60); return m < 120 ? m + " min" : m < 2880 ? Math.floor(m / 60) + " hours" : Math.floor(m / 1440) + " days"; }
function toast(t) { const e = $("toast"); e.textContent = t; e.classList.add("on"); clearTimeout(timer); timer = setTimeout(() => e.classList.remove("on"), Math.max(4000, t.length * 70)); }
const oops = x => { if (x.message !== "locked") toast(x.message + (x.wait > 0 ? ` Wait ${x.wait} s.` : "")); };
function ask(title, text, yes = "OK", body = []) {
  return new Promise(done => { const d = $("dlg"); $("d-title").textContent = title; $("d-text").textContent = text; $("d-text").hidden = !text; $("d-yes").textContent = yes; $("d-body").replaceChildren(...body.filter(Boolean)); d.returnValue = "no"; d.onclose = () => done(d.returnValue === "yes"); d.showModal(); });
}
const inp = (v = "", o = {}) => Object.assign(el("input"), { value: v, spellcheck: false, autocomplete: "off" }, o);
const field = (t, i) => { const l = el("label", "f", t); l.append(i); return l; };
const secret = q => inp("", { type: "password", inputMode: "numeric", maxLength: 12, ariaLabel: q });
const lock = b => { b.disabled = b.disabled || !!S.busy; return b; };
function sw(text, on, f) { const l = el("label", "sw"), c = el("input"); c.type = "checkbox"; c.checked = on; c.onchange = () => { c.blur(); f(c.checked); }; l.append(c, el("span", "", text)); return l; }
const go = async (path, body, said) => { try { const r = await api(path, body || {}); if (said) toast(said); return r; } catch (x) { oops(x); return null; } finally { refresh(); } };
const copy = async t => { try { await navigator.clipboard.writeText(t); } catch { const i = inp(t); document.body.append(i); i.select(); document.execCommand("copy"); i.remove(); } toast("Copied."); };
const link = (where, id) => go("link", { where, id });

// ---- the lock --------------------------------------------------------------------------------------
async function gate() {
  const s = await api("state");
  $("lockver").textContent = "Version " + s.version;
  if (s.open) { $("lock").hidden = true; $("app").hidden = false; return true; }
  if ($("dlg").open) $("dlg").close("no");
  // Nothing readable stays behind the lock.
  $("app").hidden = true; for (const c of document.querySelectorAll("main .card")) c.replaceChildren(); $("d-body").replaceChildren(); S = {}; R = {}; W = {}; wordStep = "";
  if ($("lock").hidden || !mode) {
    mode = s.pin_set ? "unlock" : "create"; first = "";
    $("locktitle").textContent = s.pin_set ? "DBNC All In One" : "Create a PIN";
    hint(s.pin_set ? "Enter your PIN" : "4 to 12 digits. It opens this program and is asked before coins are sent.");
    $("pin").value = "";
  }
  $("lock").hidden = false; $("pin").focus();
  if (s.wait > 0) countdown(s.wait);
  return false;
}
function hint(t, bad) { $("lockhint").textContent = t; $("lockhint").className = bad ? "bad" : ""; }
function countdown(n) { $("pin").disabled = n > 0; if (n <= 0) { hint("Enter your PIN"); $("pin").focus(); return; } hint(`Too many wrong tries. Try again in ${n} s.`, true); setTimeout(() => countdown(n - 1), 1000); }
$("pin").oninput = () => { $("pin").value = $("pin").value.replace(/\D/g, ""); };
$("pinform").onsubmit = async e => {
  e.preventDefault(); const v = $("pin").value; $("pin").value = "";
  if (v.length < 4) return hint("The PIN has at least 4 digits.", true);
  if (mode === "create") {
    if (!first) { first = v; return hint("Enter it once more"); }
    if (first !== v) { first = ""; return hint("Those two were different. Choose a PIN again.", true); }
  }
  hint("Checking…");
  try { await api(mode, { pin: v }); mode = ""; if (await gate()) start(); }
  catch (x) { x.wait > 0 ? countdown(x.wait) : hint(x.message, true); }
};

// ---- overview ------------------------------------------------------------------------------------------
const nodeWord = n => !n.ok ? "is starting or stopped" : !n.peers ? "is looking for other nodes" : n.syncing ? `is catching up, ${num(n.height)} of ${num(n.headers)}` : `is ready at block ${num(n.height)}`;
async function status() {
  S = await api("status");
  $("sub").textContent = S.busy || "Node " + nodeWord(S.node);
  if (S.last && S.last.time !== lastText) { if (lastText >= 0) toast(S.last.text); lastText = S.last.time; } else if (lastText < 0) lastText = 0;
}
async function overPage() {
  const n = S.node || {}, c = R.cpu || {}, g = R.gpu || {}, mining = c.on || g.on;
  W = {}; if (n.ok) try { W = await api("wallet", { wallet: "" }); } catch (x) { if (x.message === "locked") throw x; }
  const synced = n.ok && !n.syncing && n.peers > 0, st = (ok, t, d, b) => { const l = el("li", ok ? "done" : ""); l.append(el("b", "", t), p(d), b ? row(b) : ""); return l; };
  $("o-steps").hidden = synced && S.wallet && R.risk;
  if (!$("o-steps").hidden) {
    const ol = el("ol", "steps");
    ol.append(st(synced, "Let the node catch up", synced ? "It has the whole chain." : n.ok ? (n.peers ? `It's at block ${num(n.height)} of ${num(n.headers)}.` : "It's looking for other nodes.") : "It starts by itself."),
      st(S.wallet, "Make your wallet", S.wallet ? "It's ready." : "12 words on paper are the key to your coins.", S.wallet ? null : lock(btn("Make a wallet", () => show("wallet"), n.ok ? "go" : ""))),
      st(R.risk, "Mine, if you want", "You don't have to. Running the node already helps Dabn Coin.", R.risk ? null : btn("About mining", () => show("miner"))));
    card("o-steps", "Three steps", ol);
  }
  const w = (W.wallets || []).find(x => x.name === W.name);
  card("o-wallet", "Wallet", w ? el("p", "speed", coins(w.balance) + " ", el("small", "", "DBNC")) : p(n.ok ? "No wallet yet." : "Shown when the node runs.", "muted"), w && +w.immature ? kv("Mined, still maturing", coins(w.immature)) : null, w && +w.pending ? kv("On its way", coins(w.pending)) : null, row(btn(w ? "Open the wallet" : "Make a wallet", () => show("wallet"))));
  card("o-miner", "Miner", el("p", "speed" + (mining ? "" : " off"), mining ? ((c.hs || 0) + (g.hs || 0) ? speed((c.hs || 0) + (g.hs || 0)) : "Starting…") : "Off"), kv("Blocks found today", num(R.today)), R.gateway ? kv("Blocks found in all", num(R.gateway.gateway.blocks_found)) : null, row(btn("Open the miner", () => show("miner"))));
  card("o-node", "Node", el("p", "speed" + (n.ok ? "" : " off"), n.ok ? num(n.height) : "Off"), kv("Chain", n.ok ? n.syncing ? "catching up" : n.peers ? "up to date" : "not connected yet" : "–", n.ok && !n.syncing && n.peers ? "good" : ""), kv("Connected to", n.ok ? plural(n.peers, "node") : "–"), row(btn("Open the node", () => show("node"))));
  card("o-log", "Latest", el("pre", "", (S.log || []).join("\n") || "Nothing yet."), row(btn("Show more", async () => { const x = el("pre", "tall", (await api("log")).lines.join("\n") || "Nothing yet."); await ask("Everything since it was opened", "", "Close", [x]); })));
}

// ---- wallet --------------------------------------------------------------------------------------------------
async function walletPage() {
  try { if (!S.node.ok) throw new Error("off"); W = await api("wallet", { wallet: wname }); }
  catch (x) { if (x.message === "locked") throw x; $("w-new").hidden = $("w-recv").hidden = $("w-txs").hidden = true; card("w-bal", "Wallet", p(S.wallet ? "Your wallet is shown when the node runs." : "You can make a wallet as soon as the node runs."), row(lock(btn("Start the node", () => go("node/start"), "go")))); return; }
  wname = W.name; const ws = W.wallets || [], w = ws.find(x => x.name === wname);
  if (S.wallet) $("w-new").hidden = true; else drawNew(ws.length);
  $("w-bal").hidden = $("w-recv").hidden = $("w-txs").hidden = !w; if (!w) return;
  const s = el("select"); for (const x of ws) s.append(Object.assign(el("option", "", (x.own ? "Your wallet" : x.name || "Classic wallet") + " · " + coins(x.balance) + " DBNC"), { value: x.name })); s.value = wname; s.ariaLabel = "Wallet"; s.onchange = () => { wname = s.value; s.blur(); walletPage().catch(oops); };
  card("w-bal", w.own ? "Your wallet" : w.name || "Classic wallet", ws.length > 1 ? s : null, el("p", "speed", coins(w.balance) + " ", el("small", "", "DBNC")), +w.pending ? kv("On its way", coins(w.pending) + " DBNC") : null, +w.immature ? kv("Mined, still maturing", coins(w.immature) + " DBNC") : null,
    row(w.keys ? lock(btn("Send…", () => sendCoins(w), "go")) : null, w.own ? btn("Show my 12 words…", showWords) : null));
  card("w-recv", "Receive", ...(W.addresses || []).slice(0, 5).map(a => { const d = el("div", "line"); d.append(el("b", a.address === W.mine_to ? "goldt" : "", a.label || "Address"), el("div", "addr", a.address)); const r = row(btn("Copy", () => copy(a.address)), btn("QR code", () => showQR(a.address))); r.classList.add("tight"); d.append(r); return d; }),
    row(btn("New address…", async () => { const l = inp("", { placeholder: "Optional", maxLength: 40 }); if (await ask("New address", "Your old addresses keep working.", "Make it", [field("What it's for", l)])) { const r = await go("wallet/new", { wallet: wname, label: l.value }); if (r) showQR(r.address); } })));
  const t = el("table"), h = el("tr"); h.append(el("th", "", "When"), el("th", "", "What"), el("th", "n", "DBNC"), el("th")); t.append(h);
  const what = { generate: "Mined", immature: "Mined, maturing", orphan: "Mined, not kept", send: "Sent", receive: "Received" };
  for (const x of W.txs || []) { const tr = el("tr"), l = el("td"); l.append(btn("Look", () => link("tx", x.txid))); tr.append(el("td", "muted", x.conf > 0 ? ago(x.time * 1000) : x.conf < 0 ? "–" : "waiting for a block"), el("td", x.kind === "orphan" ? "muted" : "", (what[x.kind] || x.kind) + (x.label ? " · " + x.label : "")), el("td", "n " + (x.amount < 0 || x.kind === "orphan" ? "" : "good"), (x.amount > 0 ? "+" : "") + coins(x.amount)), l); t.append(tr); }
  const sc = el("div", "scroll"); sc.append(t); card("w-txs", "Payments", (W.txs || []).length ? sc : p("No payments yet. Give someone your address, or mine a block.", "muted"));
}
function drawNew(others) {
  if ($("w-new").dataset.step === wordStep + S.busy && !$("w-new").hidden && $("w-new").childNodes.length) return; $("w-new").dataset.step = wordStep + S.busy;
  if (!wordStep) return card("w-new", "Make your wallet", p("Your wallet is 12 words. Whoever has the words has the coins, so write them on paper and keep them safe. The same words open the wallet in DBNC All In One and DBNC Wallet on a phone."), p("Nobody can give the words back to you: not Dabn Coin, not Dabns Domain, nobody."),
    others ? p("The wallets already on this PC are below and stay as they are.", "muted") : null, row(lock(btn("Make a new wallet", async () => { const r = await go("wallet/words"); if (r) { wordStep = "show"; words = r.words; drawNew(); } }, "go")), lock(btn("I have words already", () => { wordStep = "back"; drawNew(); }))));
  if (wordStep === "show") return card("w-new", "Write these 12 words on paper", p("In this order. Don't take a picture and don't put them in a file or an email."), wordList(words), row(btn("I wrote them down", () => { wordStep = "quiz"; drawNew(); }, "go"), btn("Back", () => { wordStep = ""; drawNew(); })));
  if (wordStep === "quiz") {
    const n = [...Array(12).keys()].sort(() => Math.random() - .5).slice(0, 3).sort((a, b) => a - b).map(i => i + 1), f = n.map(() => inp());
    return card("w-new", "Check your paper", p("Type these three words from it."), ...n.map((x, i) => field("Word " + x, f[i])), row(btn("Make my wallet", () => made("wallet/create", { answers: Object.fromEntries(n.map((x, i) => [x, f[i].value])) }), "go"), btn("Show me the words again", () => { wordStep = "show"; drawNew(); })));
  }
  const t = el("textarea"); t.rows = 3; t.spellcheck = false; t.autocomplete = "off";
  card("w-new", "Bring your wallet back", field("Your 12 or 24 words, with spaces between them", t), p("Close DBNC Wallet on the phone or keep both: the same words can be open in two places."), row(btn("Bring it back", () => made("wallet/restore", { words: t.value }), "go"), btn("Back", () => { wordStep = ""; drawNew(); })));
}
let words = [];
async function made(path, body) { try { await api(path, body); wordStep = ""; words = []; document.activeElement.blur(); } catch (x) { oops(x); } refresh(); }
function wordList(w) { const u = el("ol", "words"); w.forEach((x, i) => { const l = el("li"); l.append(el("i", "", i + 1), x); u.append(l); }); return u; }
async function showWords() {
  const pin = secret("PIN"); if (!await ask("Show my 12 words", "Make sure nobody can see your screen.", "Show", [field("Your PIN", pin)])) return;
  try { const r = await api("wallet/show", { pin: pin.value }); await ask("Your words", "Whoever has these has your coins.", "Done", [wordList(r.words)]); $("d-body").replaceChildren(); } catch (x) { oops(x); }
}
async function showQR(a) {
  const r = (await api("wallet/qr", { address: a })).rows || [], ns = "http://www.w3.org/2000/svg", s = document.createElementNS(ns, "svg"), q = document.createElementNS(ns, "path"); let d = "";
  r.forEach((l, y) => [...l].forEach((c, x) => { if (c === "1") d += `M${x} ${y}h1v1h-1z`; })); q.setAttribute("d", d); q.setAttribute("fill", "#000"); s.setAttribute("viewBox", `0 0 ${r.length} ${r.length}`); s.setAttribute("class", "qr"); s.setAttribute("role", "img"); s.setAttribute("aria-label", "QR code of the address"); s.append(q);
  await ask("Receive DBNC", "", "Copy address", [s, p(a, "addr")]) && copy(a);
}
async function sendCoins(w) {
  const to = inp("", { placeholder: "dbnc1…" }), am = inp("", { placeholder: "0.00", inputMode: "decimal" }), all = inp("", { type: "checkbox" }), al = el("label", "sw"); al.append(all, "Send everything in this wallet"); all.onchange = () => am.disabled = all.checked;
  while (await ask("Send DBNC", coins(w.balance) + " DBNC is ready to spend.", "Next", [field("To this address", to), field("Amount in DBNC", am), al])) {
    let v; try { v = await api("wallet/preview", { wallet: w.name, to: to.value, amount: am.value, all: all.checked }); } catch (x) { oops(x); continue; }
    const pin = secret("PIN"), pass = inp("", { type: "password" });
    if (!await ask("Send this?", "A payment can't be taken back. Check the address, first and last letters at least.", "Send " + coins(v.amount) + " DBNC", [p(v.to, "addr"), kv("They get", coins(v.amount) + " DBNC"), kv("Fee", coins(v.fee) + " DBNC"), kv("Leaves your wallet", coins(v.total) + " DBNC", "goldt"), field("Your PIN", pin), w.encrypted && !w.own ? field("This wallet's passphrase", pass) : null])) continue;
    try { await api("wallet/send", { id: v.id, pin: pin.value, pass: pass.value }); toast("Sent."); return refresh(); } catch (x) { oops(x); }
  }
}

// ---- miner ---------------------------------------------------------------------------------------------------
const setRig = (o, said) => go("rig/set", o, said);
function setupKids(want) {
  const s = R.setup || {}, k = [];
  if (s.busy) k.push(p(s.text), bar(s.percent));
  else if (s.error) k.push(p("It didn't work: " + s.error + ".", "badt"), /Windows Security/.test(s.error) ? row(btn("What to do", defender)) : null);
  return k;
}
function bar(v) { const b = el("div", "bar"), i = el("i"); i.style.width = v + "%"; b.append(i); return b; }
async function defender() {
  const ol = el("ol"); ol.append(...["Many antivirus programs, Windows Security too, remove every mining program, because criminals hide them on other people's PCs. This one is XMRig, downloaded from its makers on GitHub, and its fingerprint was checked.", "If you want to mine, open Windows Security, then Protection history. Find the XMRig entry and choose Allow or Restore. Only do that if you started this yourself.", "Then press Set up mining here again."].map(t => el("li", "", t)));
  if (await ask("Windows Security stopped the mining program", "This program never changes your antivirus settings by itself. That's your choice.", "Open Windows Security", [ol])) link("security");
}
async function minerPage() {
  R = await api("rig"); const c = R.cpu, g = R.gpu, s = R.setup || {};
  $("m-risk").hidden = R.risk;
  for (const i of ["m-cpu", "m-gpu", "m-pay", "m-lan", "m-out"]) $(i).hidden = !R.risk;
  if (!R.risk) return card("m-risk", "Before you mine", p("Mining runs your PC flat out for hours. It makes the PC hot, uses a lot of electricity, wears parts out faster and can permanently damage your PC. You use mining entirely at your own risk. Dabn Coin (DBNC) and its developers are NOT liable for any damage to your PC, your power bill or anything else."),
    p("What to expect: every block pays 4.2 DBNC to one miner, so with a slow PC you can wait days for a block, or never find one. DBNC has no set price, and nobody promises that it will be worth anything."), p("Don't mine on laptops without good cooling, or on a PC that isn't yours. You don't need to mine to use the node and the wallet."), row(btn("I accept the risk", () => go("rig/risk", { risk: true }), "bad"), btn("Not now", () => show("over"))));
  const pays = R.address ? null : p("First make a wallet, or choose an address under \"Where the coins go\".", "badt"), wait = R.gateway_error ? p("Waiting: " + R.gateway_error + ".", "badt") : null;
  const ck = [];
  if (!c.ready) ck.push(p(`Mining needs one more program, ${R.xmrig}. It's free and open source, about 3 MB, and comes from its makers' page on GitHub.`), ...setupKids(), s.busy ? null : row(btn("Set up mining", () => go("rig/get", {}), "go")));
  else {
    const r = inp(c.percent, { type: "range", min: 10, max: 100, step: 5, ariaLabel: "Percent of the processor" }), out = el("b", "", c.percent + "%"); r.oninput = () => out.textContent = r.value + "%"; r.onchange = () => { r.blur(); setRig({ percent: +r.value }); };
    const k = el("div", "kv"); k.append(el("span", "", "Processor used, at most"), out);
    ck.push(el("p", "speed" + (c.on ? "" : " off"), c.on ? c.hs ? speed(c.hs) : "Starting…" : c.want ? "Waiting" : "Off"), pays, c.want && !c.on ? wait : null, c.error ? p("It can't mine: " + c.error + ".", "badt") : null, c.error && /Windows Security/.test(c.error) ? row(btn("What to do", defender)) : null, c.on ? kv("Shares accepted", num(c.ok) + (c.no ? `, ${num(c.no)} refused` : "")) : null, c.on && c.huge ? kv("Large memory pages", c.huge + "%", c.huge === "100" ? "good" : "") : null, k, r,
      sw("Fast mode", c.fast, v => setRig({ fast: v })), p("Windows asks for permission, once each time. XMRig then uses large memory pages, which RandomX mines faster with. The first time, restart Windows once before they work.", "small muted"),
      row(c.want ? btn("Stop", () => setRig({ cpu: false }), "bad") : Object.assign(btn("Start mining", () => setRig({ cpu: true }), "go"), { disabled: !R.address })), ...setupKids());
  }
  card("m-cpu", "Processor", ...ck);
  const gk = [];
  if (!g.card) gk.push(p("Optional. No NVIDIA graphics card was found in this PC. Cards from AMD and Intel don't work here yet."), row(btn("Look again", () => go("rig/card"))));
  else {
    gk.push(kv("Card", g.card), kv("Driver", g.driver));
    if (g.why) gk.push(p(g.why, "badt"), row(btn("NVIDIA drivers", () => link("driver")), btn("Look again", () => go("rig/card"))));
    else if (!g.ready) gk.push(p(`Optional. Your card needs the ${g.tool} tools, about ${g.size} MB, also from XMRig's makers.`), p("Dabn Coin is made for processors, so a graphics card adds only a little and uses a lot of power.", "muted"), ...(c.ready ? setupKids() : []), s.busy ? null : row(btn("Set up the graphics card", () => go("rig/get", { card: true }))));
    else gk.push(el("p", "speed" + (g.on ? "" : " off"), g.on ? g.hs ? speed(g.hs) : "Starting…" : g.want ? "Waiting" : "Off"), pays, g.want && !g.on ? wait : null, g.error && g.want ? p("It can't mine: " + g.error + ".", "badt") : null, g.now ? kv("Heat and power", `${num(g.now.temp)}°C · fan ${num(g.now.fan)}% · ${num(g.now.watts)} W`) : null, g.on ? kv("Shares accepted", num(g.ok) + (g.no ? `, ${num(g.no)} refused` : "")) : null, kv("Tools", g.tool), p("A graphics card adds only a little DBNC and uses a lot of power.", "small muted"), row(g.want ? btn("Stop", () => setRig({ gpu: false }), "bad") : Object.assign(btn("Start mining", () => setRig({ gpu: true }), "go"), { disabled: !R.address })));
  }
  card("m-gpu", "NVIDIA graphics card", ...gk);
  const gw = R.gateway || {}, gg = gw.gateway || {}, bl = gw.blocks || [];
  card("m-pay", "Where the coins go", R.address ? p(R.address, "addr") : p("Nowhere yet.", "badt"), R.address ? p(R.payout ? "An address you typed." : "Your own wallet here.", "muted") : null, kv("Blocks found today", num(R.today)), kv("Blocks found in all", num(gg.blocks_found)), ...bl.slice(0, 4).map(b => kv("Block " + num(b.height), ago(b.time * 1000))),
    row(btn("Change it…", async () => { const a = inp(R.payout, { placeholder: "dbnc1…" }); if (await ask("Where the coins go", "Every block pays its whole reward straight to this address. Leave it empty to use your own wallet here.", "Save", [field("Address", a)])) go("rig/payout", { address: a.value }, "Saved."); })), p("XMRig itself mines 1% of the time for its makers. Dabns Domain takes nothing.", "small muted"));
  const others = (gw.miners || []).flatMap(m => m.workers).filter(x => x.ip !== "127.0.0.1");
  card("m-lan", "More options", sw("Go on mining when this program opens", R.resume, v => setRig({ resume: v })), sw("Let other PCs on my home network mine through this one", R.lan, v => setRig({ lan: v })), R.lan ? p(`On the other PC, point XMRig at this PC's address, port ${gg.stratum_port || 3333}, algorithm rx/0, with a DBNC address as the user name.`, "small muted") : null, ...others.map(x => kv(x.name + " at " + x.ip, speed(x.hashrate))),
    kv("Name of this miner", R.worker), row(btn("Change the name…", async () => { const n = inp(R.worker, { maxLength: 32 }); if (await ask("Name of this miner", "", "Save", [field("Letters, numbers, - and _", n)])) setRig({ worker: n.value.trim() }, "Saved."); }), btn("About XMRig", () => link("xmrig")), c.ready ? btn("Set up again", async () => { if (await ask("Set up mining again?", "It checks the mining programs and downloads what's missing or damaged.", "Set up again")) { await setRig({ cpu: false, gpu: false }); go("rig/get", { card: !!g.card && !g.why && g.ready }); } }) : null));
  card("m-out", "What the miner says", el("pre", "tall", (R.out || []).join("\n") || "Nothing yet."));
}

// ---- node ----------------------------------------------------------------------------------------------------
async function nodePage() {
  const n = await api("node");
  card("n-main", "Your node", el("p", "speed" + (n.on ? "" : " off"), n.on ? "Block " + num(n.height) : n.running ? "Starting…" : "Stopped"), ...(n.on ? [n.syncing ? bar(100 * n.height / Math.max(1, n.headers)) : null, kv("Chain", n.syncing ? `catching up to ${num(n.headers)}` : "up to date", n.syncing ? "" : "good"), kv("Newest block", ago(n.time * 1000)), kv("Connected to", plural(n.out, "node") + (n.in ? ` · ${num(n.in)} connected to you` : "")), kv("Network speed", speed(n.speed)), kv("Payments waiting", num(n.pool)), kv("Size on disk", num(n.size / 1e6) + " MB"), kv("Running for", lasted(n.uptime)), kv("Dabn Coin version", n.version), n.classic ? p("The classic Dabn Coin wallet is open, so its node is used.", "muted") : null, n.other ? p("Another program on this PC started this node, and both use it.", "muted") : null] : [p("The wallet and the miner need the node. It checks every block and payment itself, so you don't have to trust anyone.")]),
    row(n.running ? lock(btn("Stop the node", async () => { if (await ask("Stop the node?", "The wallet and the miner need it.", "Stop it")) go("node/stop"); }, "bad")) : lock(btn("Start the node", () => go("node/start"), "go")), btn("Open its folder", () => go("folder", { where: "chain" }))));
  const x = el("textarea"); x.rows = 3; x.placeholder = "192.168.1.23:24200"; x.value = n.extra.join("\n"); x.spellcheck = false;
  const save = l => go("node/set", { nodes: x.value, listen: l }, "Saved.");
  card("n-set", "Help the network", sw("Let other nodes connect to this one", n.listen, save), p(`Windows Firewall asks for permission. For people outside your home, your router also has to send port ${n.port} to this PC.`, "small muted"), el("h3", "", "Extra nodes"), p("Your node finds others by itself. If you know one, like another PC of yours, add it, one per line.", "small muted"), x, row(btn("Save", () => save(n.listen))));
  const t = el("table"), h = el("tr"); h.append(...["Address", "Version", "Who called", "Answer time"].map((q, i) => el("th", i === 3 ? "n" : "", q))); t.append(h);
  for (const q of n.peers || []) { const tr = el("tr"); tr.append(el("td", "addr", q.addr), el("td", "", q.ver), el("td", "", q.in ? "they did" : "you did"), el("td", "n", q.ms ? num(q.ms) + " ms" : "–")); t.append(tr); }
  const sc = el("div", "scroll"); sc.append(t); card("n-peers", "Connected nodes", (n.peers || []).length ? sc : p("None right now.", "muted"));
}

// ---- links and settings -----------------------------------------------------------------------------------------
function linksPage() {
  if ($("p-links").childNodes.length) return;
  const l = (w, t, d) => { const b = btn("", () => link(w), "linkcard"); b.append(el("b", "", t), el("span", "", d)); return b; }, sec = (t, ...k) => { const c = el("section", "card"); c.append(el("h2", "", t), ...k); return c; };
  $("p-links").append(sec("Dabn Coin", l("site", "Website", "What Dabn Coin is, its rules and the news"), l("explorer", "Explorer", "Look up any block, payment or address"), l("shop", "DBNC Shop", "Things you can buy with DBNC")),
    sec("Learn and get help", l("download", "Newest downloads", "Everything for Windows, Android and Linux"), l("windows", "Windows guide", "Step by step, for the separate programs"), l("node", "Run a node", "Why it helps, and how"), l("mine", "Mining guide", "How mining works, and what it costs you"), l("github", "Source code", "Everything is open: read it, check it, build it"), l("problem", "Report a problem", "On GitHub. Never share your 12 words or PIN")));
}
async function setPage() {
  if ($("p-set").contains(document.activeElement) && /INPUT|SELECT/.test(document.activeElement.tagName)) return;
  const s = await api("settings"), save = o => go("settings", o, "Saved."), sec = (t, ...k) => { const c = el("section", "card"); c.append(el("h2", "", t), ...k.filter(Boolean)); return c; };
  const m = inp(s.lock_min, { type: "number", min: 0, max: 240, ariaLabel: "Minutes" }), ml = el("label", "sw"); m.onchange = () => { m.blur(); save({ lockMin: +m.value }); }; ml.append(m, "minutes without using it, then it locks (0 is never)");
  $("p-set").replaceChildren(
    sec("Starting", sw("Start with Windows", s.startup, v => save({ startup: v })), sw("Go on mining when this program opens", s.resume, v => save({ resume: v })), p("Closing the window stops nothing: the node and the miner go on, with an icon next to the clock. Right-click it and choose Quit to stop everything.", "small muted")),
    sec("Lock", ml, row(btn("Change the PIN…", changePin))),
    sec("Where the chain is", p(s.folder, "addr"), p("The classic Dabn Coin wallet uses the same folder.", "small muted"), row(btn("Open it", () => go("folder", { where: "chain" })), lock(btn("Change it…", async () => { const f = inp(s.folder); if (await ask("Another folder", "Useful when drive C: is almost full. The node downloads the chain again there, unless you moved the old folder yourself." + (s.wallet ? " Your wallet is in the folder too, so move the whole folder first." : ""), "Use this folder", [field("Folder", f)])) go("node/folder", { folder: f.value }); })))),
    sec("Backup", p("Your 12 words are the backup of your wallet. This also copies the wallet files, for their labels and for older wallets without words.", "small muted"), row(lock(btn("Back up the wallet files", () => go("wallet/backup"))), btn("Open the backups", () => go("folder", { where: "backups" })))));
}
async function changePin() {
  const f = [secret("PIN"), secret("New PIN"), secret("New PIN again")];
  if (!await ask("Change the PIN", "", "Change", [field("PIN you have now", f[0]), field("New PIN, 4 to 12 digits", f[1]), field("New PIN once more", f[2])])) return;
  if (f[1].value !== f[2].value) return toast("The two new PINs were different. Nothing was changed.");
  go("pin", { pin: f[0].value, new: f[1].value }, "The PIN is changed.");
}

// ---- keeping it going ---------------------------------------------------------------------------------------
const pages = { over: overPage, wallet: walletPage, miner: minerPage, node: nodePage, links: linksPage, set: setPage }, tabs = [...document.querySelectorAll("#tabs button")];
async function draw() { try { await pages[tab](); } catch (x) { if (x.message !== "locked") console.error(x); } }
function show(t) { tab = t; for (const b of tabs) { const on = b.dataset.t === t; b.classList.toggle("on", on); on ? b.setAttribute("aria-current", "page") : b.removeAttribute("aria-current"); $("p-" + b.dataset.t).hidden = !on; } scrollTo(0, 0); draw(); }
for (const b of tabs) b.onclick = () => show(b.dataset.t);
async function refresh() { try { await status(); if (tab !== "miner") R = await api("rig"); } catch { return; } if (!$("dlg").open) draw(); }
$("dolock").onclick = async () => { await api("lock", {}); gate(); };
for (const e of ["pointerdown", "pointermove", "keydown", "wheel"]) addEventListener(e, () => { if ($("app").hidden || Date.now() - last < 10000) return; last = Date.now(); api("touch", {}).catch(() => { }); }, { passive: true });
async function start() { lastText = -1; show("over"); refresh(); }
setInterval(() => { if (!$("app").hidden && !document.hidden) refresh(); }, 4000);
gate().then(o => o && start());
