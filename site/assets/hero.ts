// Ares: a hero of green sound bars and drifting notes, and a toy that signs
// a real catalog record in the browser and lets you try to fool a listener.

const reduce = matchMedia("(prefers-reduced-motion: reduce)").matches;
const GREEN = "#30d158", MINT = "#a8f0b9", RED = "#ff453a";

function fit(cv: HTMLCanvasElement, ctx: CanvasRenderingContext2D) {
  const dpr = Math.min(2, devicePixelRatio || 1);
  const w = cv.clientWidth, h = cv.clientHeight;
  cv.width = Math.max(1, w * dpr); cv.height = Math.max(1, h * dpr);
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  return { w, h };
}

/* ---------- hero: a spectrum that breathes, with notes rising ---------- */
function hero(cv: HTMLCanvasElement) {
  const ctx = cv.getContext("2d")!;
  let w = 0, h = 0, run = true;
  let seed = 3;
  const rnd = () => { const x = Math.sin(++seed * 12.9898) * 43758.5453; return x - Math.floor(x); };
  type P = { x: number; y: number; v: number; r: number; ph: number; k: number };
  let parts: P[] = [];
  const calm = (x: number) => {
    if (w < 900) return 0.2;
    const a = Math.min(1, Math.max(0, (x - w * 0.4) / (w * 0.18)));
    return 0.1 + 0.9 * a * a * (3 - 2 * a);
  };
  const layout = () => {
    ({ w, h } = fit(cv, ctx));
    seed = 3;
    parts = [];
    const n = w >= 900 ? 46 : 20;
    for (let i = 0; i < n; i++) parts.push({ x: rnd() * w, y: rnd() * h, v: 0.012 + rnd() * 0.03, r: 1 + rnd() * 2.2, ph: rnd() * 6.28, k: rnd() < 0.2 ? 1 : 0 });
  };
  layout();
  addEventListener("resize", layout);
  new IntersectionObserver(([e]) => { run = e.isIntersecting; if (run) requestAnimationFrame(draw); }).observe(cv);
  let last = performance.now();
  const draw = (t: number) => {
    if (!run) return;
    const dt = Math.min(50, t - last); last = t;
    ctx.clearRect(0, 0, w, h);
    const tt = reduce ? 4000 : t;
    // bars
    const bw = w >= 900 ? 9 : 7, gap = w >= 900 ? 5 : 4, count = Math.ceil(w / (bw + gap));
    const base = h * 0.9;
    for (let i = 0; i < count; i++) {
      const x = i * (bw + gap);
      const f = i / count;
      const e = 0.5 + 0.5 * Math.sin(f * 9 + tt / 900) * Math.sin(f * 23 - tt / 1300) + 0.25 * Math.sin(f * 61 + tt / 400);
      const hh = Math.max(4, (0.12 + 0.5 * Math.max(0, e)) * h * 0.55);
      const a = calm(x + bw / 2);
      const g = ctx.createLinearGradient(0, base - hh, 0, base);
      g.addColorStop(0, `rgba(168,240,185,${0.55 * a})`);
      g.addColorStop(1, `rgba(48,209,88,${0.08 * a})`);
      ctx.fillStyle = g;
      ctx.beginPath(); ctx.roundRect(x, base - hh, bw, hh, bw / 2); ctx.fill();
      // reflection
      ctx.fillStyle = `rgba(48,209,88,${0.06 * a})`;
      ctx.beginPath(); ctx.roundRect(x, base + 4, bw, hh * 0.25, bw / 2); ctx.fill();
    }
    // a slow scan line, like a playhead
    if (!reduce) {
      const px = ((t / 9000) % 1) * w, a = calm(px);
      const g = ctx.createLinearGradient(px - 80, 0, px, 0);
      g.addColorStop(0, "rgba(48,209,88,0)"); g.addColorStop(1, `rgba(48,209,88,${0.22 * a})`);
      ctx.fillStyle = g; ctx.fillRect(px - 80, h * 0.25, 80, base - h * 0.25);
      ctx.fillStyle = `rgba(168,240,185,${0.7 * a})`; ctx.fillRect(px, h * 0.25, 1.5, base - h * 0.25);
    }
    // particles and notes
    for (const p of parts) {
      if (!reduce) { p.y -= p.v * dt; p.x += Math.sin(t / 1400 + p.ph) * 0.06 * dt / 16; }
      if (p.y < -20) { p.y = h + 10; p.x = rnd() * w; }
      const a = calm(p.x) * (0.4 + 0.6 * Math.sin(t / 900 + p.ph) ** 2);
      if (p.k) {
        ctx.font = `${12 + p.r * 4}px system-ui, sans-serif`;
        ctx.fillStyle = `rgba(168,240,185,${0.5 * a})`;
        ctx.fillText(p.r > 2 ? "♫" : "♪", p.x, p.y);
      } else {
        ctx.fillStyle = `rgba(48,209,88,${0.8 * a})`;
        ctx.shadowColor = GREEN; ctx.shadowBlur = 10;
        ctx.beginPath(); ctx.arc(p.x, p.y, p.r, 0, Math.PI * 2); ctx.fill();
        ctx.shadowBlur = 0;
      }
    }
    if (!reduce) requestAnimationFrame(draw);
  };
  requestAnimationFrame(draw);
}

/* ---------- toy: try to fool a listener ---------- */
type Json = null | boolean | number | string | Json[] | { [k: string]: Json };
const canon = (v: Json): string => {
  if (Array.isArray(v)) return "[" + v.map(canon).join(",") + "]";
  if (v && typeof v === "object") return "{" + Object.keys(v).sort().map((k) => JSON.stringify(k) + ":" + canon(v[k])).join(",") + "}";
  return JSON.stringify(v);
};
const enc = new TextEncoder();
const b64 = (b: ArrayBuffer) => btoa(String.fromCharCode(...new Uint8Array(b))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
const hex = (b: ArrayBuffer) => [...new Uint8Array(b)].map((x) => x.toString(16).padStart(2, "0")).join("");
const sha = async (s: string) => hex(await crypto.subtle.digest("SHA-256", enc.encode(s)));
const PREFIX = "ares-record-v1\n";

function fool(root: HTMLElement) {
  const $ = (k: string) => root.querySelector<HTMLElement>(`[data-o="${k}"]`)!;
  const songs = [["First Light", 214000], ["Harbor Drift", 187000], ["Low Tide", 242000], ["Sea Glass", 199000], ["North Pier", 228000], ["Fog Bell", 176000]] as const;
  let alg: "Ed25519" | "ECDSA" = "Ed25519";
  let keys: CryptoKeyPair;
  let artist = "";
  type Rec = { payload: { [k: string]: Json }; sig: string; bytes: Uint8Array };
  let history: Rec[] = [];   // what the artist has signed
  let have: Rec | null = null; // what the listener accepts
  let shown: Rec | null = null;
  let audio: Record<string, string> = {}; // track id -> the real bytes (as text)

  const signParams = () => (alg === "Ed25519" ? { name: "Ed25519" } : { name: "ECDSA", hash: "SHA-256" });
  const sign = async (payload: { [k: string]: Json }) => {
    const bytes = enc.encode(PREFIX + canon(payload));
    const s = await crypto.subtle.sign(signParams(), keys.privateKey, bytes);
    return { payload, sig: b64(s), bytes } as Rec;
  };
  const verify = async (r: Rec) => {
    const bytes = enc.encode(PREFIX + canon(r.payload));
    const raw = Uint8Array.from(atob(r.sig.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));
    return crypto.subtle.verify(signParams(), keys.publicKey, raw, bytes);
  };
  const track = async (i: number) => {
    const [title, ms] = songs[i];
    const id = "t" + (await sha(artist + title)).slice(0, 12);
    const body = `${title} · ${ms} ms of audio`;
    audio[id] = body;
    return { id, title, duration_ms: ms, credits: [{ name: "Glass Harbor", role: "composer" }], rights: "CC BY 4.0", media: { hash: await sha(body), type: "audio/ogg", size: body.length * 2900 } } as { [k: string]: Json };
  };
  const catalog = async (seq: number, n: number) => ({
    type: "ares.catalog", v: 1, artist, catalog: "main", seq, time: 1797000000 + seq * 3600,
    name: "Glass Harbor", endpoints: ["http://glassharbor…onion/"], discoverable: true,
    tracks: await Promise.all(Array.from({ length: n }, (_, i) => track(i))),
  });

  // render the record with highlights: paths in `chg` are red, in `nu` green
  const esc = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;");
  const render = (r: Rec, chg: string[] = [], nu: string[] = []) => {
    const line = (v: Json, path: string, ind: string): string => {
      const mark = (s: string) => chg.includes(path) ? `<span class="chg">${s}</span>` : nu.includes(path) ? `<span class="new">${s}</span>` : s;
      if (Array.isArray(v)) return mark("[\n" + v.map((x, i) => ind + "  " + line(x, `${path}.${i}`, ind + "  ")).join(",\n") + "\n" + ind + "]");
      if (v && typeof v === "object") return mark("{\n" + Object.keys(v).map((k) => `${ind}  <span class="k">"${esc(k)}"</span>: ` + line(v[k], `${path}.${k}`, ind + "  ")).join(",\n") + "\n" + ind + "}");
      if (typeof v === "string") return mark(`<span class="s">${esc(JSON.stringify(v.length > 46 ? v.slice(0, 22) + "…" + v.slice(-12) : v))}</span>`);
      return mark(`<span class="n">${v}</span>`);
    };
    $("rec").innerHTML = line({ payload: r.payload, sig: r.sig } as unknown as Json, "", "");
    $("rhead").textContent = `Signed catalog · seq ${r.payload.seq}`;
    shown = r;
    const pre = $("rec"), hit = pre.querySelector<HTMLElement>(".chg, .new:last-of-type");
    const hits = pre.querySelectorAll<HTMLElement>(".chg, .new");
    const tgt = hits.length ? [...hits].sort((a, b) => b.offsetHeight - a.offsetHeight)[0] : hit;
    pre.scrollTo({ top: tgt ? Math.max(0, tgt.offsetTop - pre.clientHeight / 3) : 0, behavior: reduce ? "auto" : "smooth" });
  };
  const verdict = (ok: boolean, title: string, sub: string, checks: [string, string, boolean | null][]) => {
    const b = $("badge");
    b.classList.toggle("no", !ok);
    b.classList.remove("pop"); void b.offsetWidth; b.classList.add("pop");
    setTimeout(() => b.classList.remove("pop"), 450);
    $("dot").textContent = ok ? "✓" : "✕";
    $("vt").textContent = title; $("vs").textContent = sub;
    $("checks").innerHTML = checks.map(([k, t, s]) => `<li class="${s === null ? "" : s ? "ok" : "no"}"><span><b>${k}</b> ${t}</span></li>`).join("");
  };
  const log = (s: string) => {
    const d = document.createElement("div");
    d.textContent = `› ${s}`;
    $("log").prepend(d);
  };
  // the listener's rules, in Ares's order
  const accept = async (r: Rec, served?: string) => {
    const sigOK = await verify(r);
    const seq = r.payload.seq as number, hseq = (have?.payload.seq as number) ?? 0;
    const newer = seq > hseq;
    const same = seq === hseq && have !== null;
    const conflict = same && canon(r.payload) !== canon(have!.payload);
    let mediaOK: boolean | null = true;
    if (served !== undefined) {
      const t = (r.payload.tracks as { [k: string]: Json }[])[0];
      mediaOK = (await sha(served)) === (t.media as { hash: string }).hash;
    }
    const skip = "not checked, because the signature failed first";
    const c: [string, string, boolean | null][] = !sigOK ? [
      ["Signature", "doesn't match what the artist signed", false],
      ["Sequence", skip, null], ["No conflict", skip, null], ["Audio", skip, null],
    ] : [
      ["Signature", sigOK ? "matches the artist's key" : "doesn't match what the artist signed", sigOK],
      ["Sequence", newer ? `${seq} is newer than ${hseq}` : conflict ? `${seq} isn't newer than the ${hseq} it has` : same ? `${seq} is the one it has` : `${seq} is older than ${hseq}`, sigOK ? newer || (same && !conflict) : null],
      ["No conflict", conflict ? `two different catalogs both claim seq ${seq}` : "with a record it has seen", sigOK ? !conflict : null],
      ["Audio", mediaOK ? "matches the hash and size in the record" : "doesn't match the hash in the record", served === undefined ? (sigOK ? true : null) : mediaOK],
    ];
    return { sigOK, newer, same, conflict, mediaOK, c };
  };

  const act = async (what: string) => {
    if (!keys) return;
    const latest = history[history.length - 1];
    if (what === "reset") return start();
    if (what === "publish") {
      const n = (latest.payload.tracks as Json[]).length;
      if (n >= songs.length) { log("Glass Harbor has no more songs for today."); return; }
      const r = await sign(await catalog((latest.payload.seq as number) + 1, n + 1));
      history.push(r);
      const v = await accept(r);
      render(r, [], [`.payload.seq`, `.payload.time`, `.payload.tracks.${n}`, ".sig"]);
      have = r;
      verdict(true, "Plays the new track", `Seq ${r.payload.seq} is signed by Glass Harbor, so every follower moves to it.`, v.c);
      log(`Artist published seq ${r.payload.seq} with “${songs[n][0]}”. Accepted.`);
    } else if (what === "tamper") {
      const p = structuredClone(have!.payload);
      const t = (p.tracks as { [k: string]: Json }[])[0];
      t.title = "Low Tide (Sponsored)";
      const r: Rec = { payload: p, sig: have!.sig, bytes: new Uint8Array() };
      const v = await accept(r);
      render(r, [".payload.tracks.0.title"]);
      verdict(false, "Refused", "The title changed after signing, so the signature fails. The listener keeps the catalog it had.", v.c);
      log("An index renamed a track. Signature failed; refused.");
      setTimeout(() => have && shown === r && render(have), 2600);
    } else if (what === "swap") {
      const t = (have!.payload.tracks as { [k: string]: Json }[])[0];
      const v = await accept(have!, "a different song with an ad in it");
      render(have!, [".payload.tracks.0.media.hash"]);
      verdict(false, "Host marked bad", `The bytes for “${t.title}” don't match the record's SHA-256. The player stops, marks that host bad and tries the next.`, v.c);
      log("A host served different audio. Hash mismatch; host marked bad.");
    } else if (what === "replay") {
      if (history.length < 2) { log("Publish once first, so there is an older catalog to replay."); return; }
      const r = history[0];
      const v = await accept(r);
      render(r, [".payload.seq"]);
      verdict(false, "Refused as a replay", `It's a real signature, but seq ${r.payload.seq} is older than seq ${have!.payload.seq}. The newest catalog stays.`, v.c);
      log(`An index replayed seq ${r.payload.seq}. Older than ${have!.payload.seq}; refused.`);
      setTimeout(() => have && shown === r && render(have), 2600);
    } else if (what === "fork") {
      const p = structuredClone(have!.payload);
      p.endpoints = ["http://somewhere-else…onion/"];
      const r = await sign(p); // signed with the real key: a leaked key or a bug
      const v = await accept(r);
      render(r, [".payload.endpoints.0", ".sig"]);
      verdict(false, "Conflict", `Both catalogs are signed, but they disagree about seq ${p.seq}. The listener keeps the first one and flags the conflict.`, v.c);
      log(`Two catalogs claim seq ${p.seq}. Conflict; kept the first.`);
      setTimeout(() => have && shown === r && render(have), 3200);
    }
  };

  const start = async () => {
    history = []; have = null; audio = {};
    $("log").innerHTML = "";
    const r = await sign(await catalog(1, 3));
    history.push(r); have = r;
    render(r);
    verdict(true, "Plays", "The listener follows Glass Harbor's key and has seq 1.", (await accept(r)).c.map((x, i) => i === 1 ? ["Sequence", "1 is the first one it has", true] : x));
    log("Glass Harbor signed seq 1 with three tracks.");
  };

  (async () => {
    try {
      keys = (await crypto.subtle.generateKey({ name: "Ed25519" }, true, ["sign", "verify"])) as CryptoKeyPair;
    } catch {
      alg = "ECDSA";
      keys = await crypto.subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, true, ["sign", "verify"]);
      $("alg").textContent = "P-256 (no Ed25519 here)";
    }
    const raw = await crypto.subtle.exportKey("raw", keys.publicKey);
    artist = b64(raw).toLowerCase().replace(/[^a-z0-9]/g, "").slice(0, 52);
    await start();
  })().catch(() => { $("rec").textContent = "This browser can't sign here (it needs a secure page with Web Crypto)."; });

  root.addEventListener("click", (e) => {
    const b = (e.target as HTMLElement).closest<HTMLButtonElement>("[data-act]");
    if (b) act(b.dataset.act!);
  });
}

const cv = document.querySelector<HTMLCanvasElement>("[data-hero]");
if (cv) hero(cv);
const fr = document.querySelector<HTMLElement>("[data-fool]");
if (fr) fool(fr);
