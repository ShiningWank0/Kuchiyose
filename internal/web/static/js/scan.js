// スキャンの画面(§5.1・§8)。バーコードの読み取りの部品(zxing-wasm)は「カメラで読む」を押したときに初めて読む。
// 読んだ ISBN と打ち込んだ ISBN は /scan/lookup で引き、結果の札を上に積む(続けて何冊でも読める)。
// 登録のボタンも、画面を移らずに札を差し替える。JS が動かなくても、フォームはそのまま動く。

const scanner = document.getElementById("scanner");
const results = document.getElementById("scan-results");
const form = document.getElementById("isbn-form");
const input = document.getElementById("isbn-input");
const status = document.getElementById("scan-status");

function setStatus(text) {
  if (status) status.textContent = text;
}

/** HTML の断片を要素にする(サーバーのテンプレートが作ったもの)。 */
function toElement(html) {
  const t = document.createElement("template");
  t.innerHTML = html.trim();
  return t.content.firstElementChild;
}

function pendingCard(text) {
  const el = document.createElement("article");
  el.className = "scan-card scan-pending";
  el.setAttribute("aria-busy", "true");
  el.textContent = text;
  return el;
}

/** card を、サーバーの応答で差し替える。 */
async function replaceWith(card, responsePromise) {
  try {
    const res = await responsePromise;
    const el = toElement(await res.text());
    if (!el) throw new Error("empty response");
    card.replaceWith(el);
  } catch {
    card.classList.remove("scan-pending");
    card.removeAttribute("aria-busy");
    card.textContent = "サーバーにつながりませんでした。もう一度試してください。";
  }
}

function lookup(code) {
  const card = pendingCard(`${code} を調べています…`);
  results.prepend(card);
  replaceWith(card, fetch(`/scan/lookup?isbn=${encodeURIComponent(code)}`, { headers: { Accept: "text/html" } }));
}

form?.addEventListener("submit", (e) => {
  e.preventDefault();
  const code = input.value.trim();
  if (!code) return;
  lookup(code);
  input.value = "";
  input.focus();
});

// 登録のボタン(持っている本として登録・買う予定に入れる)。
results?.addEventListener("submit", (e) => {
  const f = e.target;
  if (!(f instanceof HTMLFormElement) || !f.classList.contains("register-form")) return;
  e.preventDefault();
  const body = new URLSearchParams(new FormData(f, e.submitter));
  body.set("fragment", "1");
  const card = f.closest(".scan-card");
  for (const b of f.querySelectorAll("button")) b.disabled = true;
  replaceWith(card, fetch(f.action, { method: "POST", body }));
});

// パソコンでは打ち込む欄に入れておく(キーボードとして打ち込むバーコードリーダーのため)。
if (input && matchMedia("(pointer: fine)").matches) input.focus();

// ---------- カメラ ----------

/** EAN-13 のチェックディジットが合うか。 */
function validEAN13(s) {
  if (!/^\d{13}$/.test(s)) return false;
  let sum = 0;
  for (let i = 0; i < 12; i++) sum += Number(s[i]) * (i % 2 ? 3 : 1);
  return (10 - (sum % 10)) % 10 === Number(s[12]);
}

const startBtn = document.getElementById("scan-start");
const stopBtn = document.getElementById("scan-stop");
const view = document.getElementById("scan-view");
const video = document.getElementById("scan-video");
let stream = null;
let timer = 0;

function stop() {
  clearTimeout(timer);
  stream?.getTracks().forEach((t) => t.stop());
  stream = null;
  if (view) view.hidden = true;
  if (startBtn) startBtn.hidden = false;
  if (stopBtn) stopBtn.hidden = true;
}

async function start() {
  if (!navigator.mediaDevices?.getUserMedia) {
    setStatus("このブラウザーではカメラを使えません。ISBN を打ち込んでください。");
    return;
  }
  startBtn.disabled = true;
  setStatus("読み取りの部品を読み込んでいます…");
  let zxing;
  try {
    zxing = await import(scanner.dataset.zxing);
    const wasm = scanner.dataset.zxingWasm;
    // WebAssembly は自分のサーバーから読む(既定の CDN には取りにいかせない)。
    await zxing.prepareZXingModule({
      overrides: { locateFile: (path, prefix) => (path.endsWith(".wasm") ? wasm : prefix + path) },
      fireImmediately: true,
    });
    stream = await navigator.mediaDevices.getUserMedia({
      video: { facingMode: { ideal: "environment" }, width: { ideal: 1280 } },
      audio: false,
    });
  } catch (err) {
    startBtn.disabled = false;
    setStatus(
      err?.name === "NotAllowedError"
        ? "カメラの使用が許可されていません。ISBN を打ち込んでください。"
        : "カメラを使えませんでした。ISBN を打ち込んでください。",
    );
    return;
  }
  startBtn.disabled = false;
  startBtn.hidden = true;
  stopBtn.hidden = false;
  view.hidden = false;
  video.srcObject = stream;
  await video.play();
  setStatus("本の裏の、上の段のバーコードを枠に入れてください。");
  loop(zxing);
}

// 読み違いを防ぐため、続けて 2 回同じ値が読めたときだけ採る(§5.1)。採った値は少しの間は採り直さない。
let candidate = "";
let lastTaken = "";
let lastTakenAt = 0;
const canvas = document.createElement("canvas");
const ctx = canvas.getContext("2d", { willReadFrequently: true });

function take(text) {
  if (!validEAN13(text)) return;
  const prefix = text.slice(0, 3);
  if (prefix === "191" || prefix === "192") {
    setStatus("2 段目のバーコードです。上の段のバーコードを読んでください。");
    return;
  }
  if (prefix === "491") {
    setStatus("雑誌のバーコードです。雑誌は登録できません。");
    return;
  }
  if (prefix !== "978" && prefix !== "979") return;
  if (text !== candidate) {
    candidate = text;
    return;
  }
  if (text === lastTaken && Date.now() - lastTakenAt < 4000) return;
  lastTaken = text;
  lastTakenAt = Date.now();
  navigator.vibrate?.(60);
  setStatus(`${text} を読みました。続けて読めます。`);
  lookup(text);
}

async function loop(zxing) {
  if (!stream) return;
  if (video.videoWidth > 0) {
    // 真ん中の横長の帯だけを読む(枠の中)。
    const w = video.videoWidth;
    const h = Math.round(video.videoHeight * 0.4);
    const y = Math.round((video.videoHeight - h) / 2);
    canvas.width = w;
    canvas.height = h;
    ctx.drawImage(video, 0, y, w, h, 0, 0, w, h);
    try {
      const found = await zxing.readBarcodes(ctx.getImageData(0, 0, w, h), {
        formats: ["EAN13"],
        tryHarder: true,
        maxNumberOfSymbols: 1,
      });
      for (const r of found) if (r.isValid) take(r.text);
    } catch {
      // 1 枚読めなくても続ける。
    }
  }
  timer = setTimeout(() => loop(zxing), 150);
}

startBtn?.addEventListener("click", start);
stopBtn?.addEventListener("click", stop);
addEventListener("pagehide", stop);
