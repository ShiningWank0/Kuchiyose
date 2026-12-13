// 表紙の切り取りの画面(§9)。撮った写真か選んだ画像の上に四隅の点を出し、指・マウス・矢印キーで
// 本の角に合わせる。OpenCV.js がビルドに入っていれば(data-opencv)、画像を読んだときに表紙の角を自動で探して
// 点を置く(crop-detect.js)。見つからなければ内側の枠のまま。手で動かすのは誤差の直しだけにする。
// 確定すると歪みを直して長方形に切り出し、JPEG で POST /api/books/{id}/cover に送る
// (サーバーが長辺 800px の JPEG に書き直す)。元の写真はどこにも残さない。
import { isConvex, outputSize, warp } from "./crop-math.js";
import { detectCorners } from "./crop-detect.js";

// 計算に使う元の画像の長辺。出す画像(長辺 800px)より大きく、大きな写真でも固まらない大きさ。
const WORK_LONG = 1600;
const OUT_LONG = 800;
// 最初の四隅は、画像の端から少し入った所。
const INSET = 0.1;
// 四隅を探すときの画像の長辺(小さいほど速い。角の位置は WORK_LONG の座標に戻す)。
const DETECT_LONG = 640;
// OpenCV.js を待つ時間の上限。
const OPENCV_WAIT_MS = 20000;

const root = document.getElementById("crop");
const stage = document.getElementById("crop-stage");
const canvas = document.getElementById("crop-canvas");
const frame = document.getElementById("crop-frame");
const polygon = frame?.querySelector("polygon");
const handles = [...document.querySelectorAll(".crop-handle")];
const saveButton = document.getElementById("crop-save");
const status = document.getElementById("crop-status");

/** @type {ImageData|null} 計算に使う元の画像(縮めたもの) */
let source = null;
/** @type {{x:number,y:number}[]} 四隅(左上・右上・右下・左下)。元の画像の座標 */
let corners = [];
/** 読んだ画像の番号(探している間に別の画像を読んだら、前の結果を捨てる)。 */
let loadSeq = 0;
/** 読んだ後に、点を手で動かしたか(動かしたら、探した結果で上書きしない)。 */
let touched = false;

/** @type {Promise<any>|null} */
let opencv = null;

/**
 * OpenCV.js を読む(切り取りの画面を開いたときに 1 回だけ)。<script> で同じ場所から読み、
 * WebAssembly は同じフォルダーの opencv_js.wasm を読む(CSP の 'wasm-unsafe-eval' だけで動く)。
 * @returns {Promise<any>|null} ビルドに入っていなければ null
 */
function loadOpenCV() {
  const url = root?.dataset.opencv;
  if (!url) return null;
  opencv ??= new Promise((resolve, reject) => {
    const s = document.createElement("script");
    s.src = url;
    s.async = true;
    s.onload = resolve;
    s.onerror = () => reject(new Error("opencv.js"));
    document.head.append(s);
  }).then(async () => {
    let cv = window.cv;
    if (cv && typeof cv.then === "function") cv = await cv;
    if (!cv?.Mat) {
      await new Promise((resolve) => {
        cv.onRuntimeInitialized = resolve;
      });
    }
    return cv;
  });
  return opencv;
}

function timeout(ms) {
  return new Promise((_, reject) => setTimeout(() => reject(new Error("timeout")), ms));
}

/**
 * 今の画像(canvas)の中の表紙の四隅を探して、見つかれば点を置く。
 * @param {number} seq 読んだ画像の番号
 */
async function autoDetect(seq) {
  const pending = loadOpenCV();
  if (!pending) return;
  say("表紙の角を探しています…");
  let found = null;
  try {
    const cv = await Promise.race([pending, timeout(OPENCV_WAIT_MS)]);
    if (seq !== loadSeq) return;
    const k = Math.min(1, DETECT_LONG / Math.max(canvas.width, canvas.height));
    const small = document.createElement("canvas");
    small.width = Math.max(1, Math.round(canvas.width * k));
    small.height = Math.max(1, Math.round(canvas.height * k));
    const sctx = small.getContext("2d", { willReadFrequently: true });
    sctx.drawImage(canvas, 0, 0, small.width, small.height);
    const quad = detectCorners(cv, sctx.getImageData(0, 0, small.width, small.height));
    if (quad) found = quad.map((p) => ({ x: (p.x * canvas.width) / small.width, y: (p.y * canvas.height) / small.height }));
  } catch {
    // 読めない・時間切れ・検出の失敗は、手で合わせる。
  }
  if (seq !== loadSeq) return;
  if (touched) {
    say("四隅の点を、表紙の角に合わせてください。");
    return;
  }
  if (found) {
    corners = found.map((p) => ({
      x: Math.min(Math.max(p.x, 0), canvas.width),
      y: Math.min(Math.max(p.y, 0), canvas.height),
    }));
    draw();
    say("表紙の角を自動で見つけました。ずれていれば角の点を動かして直せます。");
  } else {
    say("表紙の角を見つけられませんでした。四隅の点を表紙の角に合わせてください。");
  }
}

function say(message, isError = false) {
  status.textContent = message;
  status.classList.toggle("crop-error", isError);
}

/** 選んだ画像を読み、長辺 WORK_LONG に縮めて source に置く。 */
async function load(file) {
  const seq = ++loadSeq;
  touched = false;
  say("画像を読み込んでいます…");
  saveButton.disabled = true;
  let bitmap;
  try {
    // 写真の向き(EXIF)はブラウザーが直して読む。
    bitmap = await createImageBitmap(file, { imageOrientation: "from-image" });
  } catch {
    say("この画像は読み込めませんでした。JPEG・PNGなどの写真を選択してください。", true);
    return;
  }
  if (seq !== loadSeq) {
    bitmap.close();
    return;
  }
  const k = Math.min(1, WORK_LONG / Math.max(bitmap.width, bitmap.height));
  const w = Math.max(1, Math.round(bitmap.width * k));
  const h = Math.max(1, Math.round(bitmap.height * k));
  canvas.width = w;
  canvas.height = h;
  const ctx = canvas.getContext("2d", { willReadFrequently: true });
  ctx.imageSmoothingQuality = "high";
  ctx.drawImage(bitmap, 0, 0, w, h);
  bitmap.close();
  source = ctx.getImageData(0, 0, w, h);

  const ix = w * INSET, iy = h * INSET;
  corners = [
    { x: ix, y: iy },
    { x: w - ix, y: iy },
    { x: w - ix, y: h - iy },
    { x: ix, y: h - iy },
  ];
  frame.setAttribute("viewBox", `0 0 ${w} ${h}`);
  stage.hidden = false;
  root.classList.add("crop-ready");
  draw();
  saveButton.disabled = false;
  handles[0].focus({ preventScroll: true });
  if (root.dataset.opencv) {
    await autoDetect(seq);
  } else {
    say("四隅の点を、表紙の角に合わせてください。");
  }
}

/** 枠と点を、今の四隅に合わせて描く。 */
function draw() {
  polygon.setAttribute("points", corners.map((p) => `${p.x},${p.y}`).join(" "));
  handles.forEach((el, i) => {
    el.style.left = `${(corners[i].x / canvas.width) * 100}%`;
    el.style.top = `${(corners[i].y / canvas.height) * 100}%`;
  });
}

function setCorner(i, x, y) {
  corners[i] = {
    x: Math.min(Math.max(x, 0), canvas.width),
    y: Math.min(Math.max(y, 0), canvas.height),
  };
  draw();
}

/** 画面の座標を、元の画像の座標に直す。 */
function toImage(clientX, clientY) {
  const r = canvas.getBoundingClientRect();
  return { x: ((clientX - r.left) / r.width) * canvas.width, y: ((clientY - r.top) / r.height) * canvas.height };
}

handles.forEach((el, i) => {
  el.addEventListener("pointerdown", (e) => {
    e.preventDefault();
    touched = true;
    el.setPointerCapture(e.pointerId);
    el.focus({ preventScroll: true });
  });
  el.addEventListener("pointermove", (e) => {
    if (!el.hasPointerCapture(e.pointerId)) return;
    const p = toImage(e.clientX, e.clientY);
    setCorner(i, p.x, p.y);
  });
  // 矢印キーで動かす。1 回で画面の 1 画素ほど、Shift で 10 倍。
  el.addEventListener("keydown", (e) => {
    const d = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[e.key];
    if (!d) return;
    e.preventDefault();
    touched = true;
    const px = canvas.width / canvas.getBoundingClientRect().width;
    const step = px * (e.shiftKey ? 10 : 1);
    setCorner(i, corners[i].x + d[0] * step, corners[i].y + d[1] * step);
  });
});

for (const input of document.querySelectorAll(".crop-file")) {
  input.addEventListener("change", () => {
    const file = input.files?.[0];
    input.value = "";
    if (file) load(file);
  });
}

// 画像を選ぶ前から読み始めておく(読み終わるまでの待ちを短くする)。
loadOpenCV()?.catch(() => {});

saveButton?.addEventListener("click", async () => {
  if (!source) return;
  if (!isConvex(corners)) {
    say("四隅の順が入れ替わっています。左上・右上・右下・左下の点を、それぞれの角に合わせてください。", true);
    return;
  }
  saveButton.disabled = true;
  say("切り抜いています…");
  const { width, height } = outputSize(corners, OUT_LONG);
  const pixels = warp(source, corners, width, height);
  if (!pixels) {
    say("この四隅では切り抜けません。点を動かしてください。", true);
    saveButton.disabled = false;
    return;
  }
  const out = document.createElement("canvas");
  out.width = width;
  out.height = height;
  out.getContext("2d").putImageData(new ImageData(pixels, width, height), 0, 0);
  const blob = await new Promise((resolve) => out.toBlob(resolve, "image/jpeg", 0.9));
  try {
    const res = await fetch(`/api/books/${encodeURIComponent(root.dataset.book)}/cover`, {
      method: "POST",
      headers: { "Content-Type": "image/jpeg" },
      body: blob,
    });
    if (!res.ok) throw new Error(String(res.status));
    location.assign(`${root.dataset.back}?n=coversaved`);
  } catch {
    say("保存できませんでした。しばらく待ってから、もう一度お試しください。", true);
    saveButton.disabled = false;
  }
});
