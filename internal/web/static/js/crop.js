// 表紙の切り取りの画面(§9)。撮った写真か選んだ画像の上に四隅の点を出し、指・マウス・矢印キーで
// 本の角に合わせる。確定すると歪みを直して長方形に切り出し、JPEG で POST /api/books/{id}/cover に送る
// (サーバーが長辺 800px の JPEG に書き直す)。元の写真はどこにも残さない。
import { isConvex, outputSize, warp } from "./crop-math.js";

// 計算に使う元の画像の長辺。出す画像(長辺 800px)より大きく、大きな写真でも固まらない大きさ。
const WORK_LONG = 1600;
const OUT_LONG = 800;
// 最初の四隅は、画像の端から少し入った所。
const INSET = 0.1;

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

function say(message, isError = false) {
  status.textContent = message;
  status.classList.toggle("crop-error", isError);
}

/** 選んだ画像を読み、長辺 WORK_LONG に縮めて source に置く。 */
async function load(file) {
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
  say("四隅の点を、本の表紙の角に合わせてください。");
  handles[0].focus({ preventScroll: true });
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
