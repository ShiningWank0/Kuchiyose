// 表紙の四隅の検出(internal/web/static/js/crop-detect.js)の精度を、合成した写真で確かめる。
// 私的な写真は使わない。乱数の種を決めてあるので、毎回同じ画像になる。
//
//   node tools/opencv-js/detect_test.mjs                 # OpenCV を使わない関数だけ
//   node tools/opencv-js/detect_test.mjs <opencv.js>     # 作った OpenCV.js で検出まで
//
// 合成する写真: 机の上の本を斜め上から撮ったもの。表紙は遠近で歪んだ四角形(回転・台形)で、
// 中に題名の帯や絵の四角を置く。背景は木目・布・無地のどれか。表紙の下に柔らかい影を落とし、
// 全体を少しぼかして、雑音を足す。
import { createRequire } from "node:module";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { homography, apply } from "../../internal/web/static/js/crop-math.js";
import { detectCorners, edgeContrast, orderCorners, plausibleQuad, polygonArea, refineCorners } from "../../internal/web/static/js/crop-detect.js";

let failures = 0;
function check(ok, message) {
  if (!ok) {
    failures++;
    console.error("FAIL", message);
  }
}

// ---- OpenCV を使わない関数 ----

{
  const q = [{ x: 10, y: 10 }, { x: 90, y: 12 }, { x: 95, y: 140 }, { x: 8, y: 130 }];
  for (const perm of [[2, 0, 3, 1], [3, 2, 1, 0], [1, 3, 0, 2]]) {
    const got = orderCorners(perm.map((i) => q[i]));
    check(JSON.stringify(got) === JSON.stringify(q), `orderCorners ${perm} -> ${JSON.stringify(got)}`);
  }
  check(polygonArea([{ x: 0, y: 0 }, { x: 4, y: 0 }, { x: 4, y: 3 }, { x: 0, y: 3 }]) === 12, "polygonArea");
  check(plausibleQuad([{ x: 100, y: 80 }, { x: 400, y: 90 }, { x: 390, y: 500 }, { x: 110, y: 480 }], 0, 600, 600), "plausible quad");
  check(!plausibleQuad([{ x: 0, y: 0 }, { x: 599, y: 0 }, { x: 599, y: 599 }, { x: 0, y: 599 }], 0, 600, 600), "image frame is not a cover");
  check(!plausibleQuad([{ x: 100, y: 100 }, { x: 150, y: 100 }, { x: 150, y: 150 }, { x: 100, y: 150 }], 0, 600, 600), "too small");
  check(!plausibleQuad([{ x: 100, y: 100 }, { x: 500, y: 100 }, { x: 110, y: 500 }, { x: 500, y: 500 }], 0, 600, 600), "crossed");
  // 角の丸い長方形の輪郭から、角を当て直す。
  const pts = [];
  const r = 12, L = 100, T = 50, R = 400, B = 500;
  for (let x = L + r; x <= R - r; x++) pts.push(x, T, x, B);
  for (let y = T + r; y <= B - r; y++) pts.push(L, y, R, y);
  for (let a = 0; a < 90; a += 3) {
    const c = Math.cos((a * Math.PI) / 180) * r, s = Math.sin((a * Math.PI) / 180) * r;
    pts.push(R - r + c, T + r - s, L + r - c, T + r - s, R - r + c, B - r + s, L + r - c, B - r + s);
  }
  const rough = [{ x: L + 4, y: T + 4 }, { x: R - 4, y: T + 4 }, { x: R - 4, y: B - 4 }, { x: L + 4, y: B - 4 }];
  const fine = refineCorners(rough, pts);
  const want = [{ x: L, y: T }, { x: R, y: T }, { x: R, y: B }, { x: L, y: B }];
  check(fine.every((p, i) => Math.hypot(p.x - want[i].x, p.y - want[i].y) < 0.5), `refineCorners -> ${JSON.stringify(fine)}`);
  // 暗い四角(表紙)の縁の差は、薄い影の縁より大きい。
  const W = 200, H = 200, gray = new Uint8Array(W * H).fill(200);
  for (let y = 0; y < H; y++) for (let x = 0; x < W; x++) {
    if (x >= 60 && x < 150 && y >= 60 && y < 150) gray[y * W + x] = 170; // 影
    if (x >= 50 && x < 140 && y >= 50 && y < 140) gray[y * W + x] = 40; // 表紙
  }
  const quad = (l, t, r, b) => [{ x: l, y: t }, { x: r, y: t }, { x: r, y: b }, { x: l, y: b }];
  check(edgeContrast(gray, W, H, quad(50, 50, 140, 140)) > edgeContrast(gray, W, H, quad(50, 50, 150, 150)), "edgeContrast prefers the cover edge");
}

// ---- 合成した写真で検出 ----

/** 種を決めた乱数(mulberry32)。 */
function rng(seed) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function gauss(r) {
  return Math.sqrt(-2 * Math.log(r() + 1e-12)) * Math.cos(2 * Math.PI * r());
}

/** 3×3 の逆行列(長さ 9 の配列)。 */
function invert3(m) {
  const [a, b, c, d, e, f, g, h, i] = m;
  const A = e * i - f * h, B = -(d * i - f * g), C = d * h - e * g;
  const det = a * A + b * B + c * C;
  return [A, -(b * i - c * h), b * f - c * e, B, a * i - c * g, -(a * f - c * d), C, -(a * h - b * g), a * e - b * d].map((v) => v / det);
}

const BACKGROUNDS = {
  // 明るい木目の机。
  wood: (x, y, r) => {
    const s = Math.sin(x * 0.045 + Math.sin(y * 0.01) * 3) * 0.5 + 0.5;
    return [190 + 30 * s, 150 + 25 * s, 105 + 15 * s];
  },
  // 暗い布。
  cloth: (x, y) => {
    const s = ((Math.floor(x / 3) + Math.floor(y / 3)) % 2) * 6;
    return [45 + s, 50 + s, 62 + s];
  },
  // 白っぽい無地の机(明るい表紙だと差が小さい)。
  plain: (x, y, r, W, H) => {
    const g = 215 + 20 * (x / W) - 10 * (y / H);
    return [g, g - 2, g - 6];
  },
};

/**
 * 1 枚の写真を作る。
 * @returns {{img:{data:Uint8ClampedArray,width:number,height:number}, corners:{x:number,y:number}[]}}
 */
function makePhoto(seed, bg, cover) {
  const r = rng(seed);
  const portrait = r() < 0.6;
  const W = portrait ? 480 : 600, H = portrait ? 600 : 480;
  // 表紙(縦長の長方形)を、回転・遠近・平行移動して置く。
  const aspect = 0.62 + r() * 0.2;
  const ch = Math.min(W, H) * (0.6 + r() * 0.3);
  const cw = ch * aspect;
  const ang = ((r() - 0.5) * 50 * Math.PI) / 180;
  const cx = W / 2 + (r() - 0.5) * W * 0.15, cy = H / 2 + (r() - 0.5) * H * 0.15;
  const base = [[-cw / 2, -ch / 2], [cw / 2, -ch / 2], [cw / 2, ch / 2], [-cw / 2, ch / 2]];
  const keystone = (r() - 0.3) * 0.18; // 上が狭い台形(斜め上から撮った形)
  let corners = base.map(([x, y]) => {
    const k = y < 0 ? 1 - keystone : 1 + keystone * 0.3;
    const jx = (r() - 0.5) * cw * 0.05, jy = (r() - 0.5) * ch * 0.05;
    const px = x * k + jx, py = y + jy;
    return { x: px * Math.cos(ang) - py * Math.sin(ang), y: px * Math.sin(ang) + py * Math.cos(ang) };
  });
  // 表紙の全体が写るように(角が画像の端から 4% 以上内側に入るように)、縮めてから置く。
  const xs = corners.map((p) => p.x), ys = corners.map((p) => p.y);
  const fit = Math.min(1, (W * 0.92) / (Math.max(...xs) - Math.min(...xs)), (H * 0.92) / (Math.max(...ys) - Math.min(...ys)));
  corners = corners.map((p) => ({ x: p.x * fit, y: p.y * fit }));
  const ox = Math.min(Math.max(cx, W * 0.04 - Math.min(...corners.map((p) => p.x))), W * 0.96 - Math.max(...corners.map((p) => p.x)));
  const oy = Math.min(Math.max(cy, H * 0.04 - Math.min(...corners.map((p) => p.y))), H * 0.96 - Math.max(...corners.map((p) => p.y)));
  corners = corners.map((p) => ({ x: p.x + ox, y: p.y + oy }));
  const CW = 300, CH = 450; // 表紙の中の座標
  const toImage = homography(corners, CW, CH);
  const toCover = invert3(toImage);
  const shadow = homography(corners.map((p) => ({ x: p.x + 7, y: p.y + 9 })), CW, CH);
  const toShadow = invert3(shadow);
  const inside = (H3, x, y) => {
    const p = apply(H3, x, y);
    return p.x >= 0 && p.x < CW && p.y >= 0 && p.y < CH ? p : null;
  };
  // 表紙の模様: 地の色、題名の帯、絵の四角、細い線(文字のかわり)。
  const blocks = [];
  for (let i = 0; i < 5; i++) {
    const bw = 40 + r() * 200, bh = 8 + r() * (i === 0 ? 60 : 140);
    blocks.push({ x: 20 + r() * (CW - 40 - bw), y: 20 + r() * (CH - 40 - bh), w: bw, h: bh, c: [r() * 255, r() * 255, r() * 255] });
  }
  const coverAt = (u, v) => {
    for (const b of blocks) if (u >= b.x && u < b.x + b.w && v >= b.y && v < b.y + b.h) return b.c;
    if (cover.border && (u < cover.border || v < cover.border || u >= CW - cover.border || v >= CH - cover.border)) return cover.borderColor;
    return cover.color;
  };
  const data = new Float32Array(W * H * 3);
  const SS = 3; // 1 画素を 3×3 に分けて、縁を滑らかにする
  for (let y = 0; y < H; y++) {
    for (let x = 0; x < W; x++) {
      let R = 0, G = 0, B = 0;
      for (let sy = 0; sy < SS; sy++) {
        for (let sx = 0; sx < SS; sx++) {
          const fx = x + (sx + 0.5) / SS, fy = y + (sy + 0.5) / SS;
          const p = inside(toCover, fx, fy);
          let c;
          if (p) {
            c = coverAt(p.x, p.y);
          } else {
            c = BACKGROUNDS[bg](fx, fy, r, W, H);
            if (inside(toShadow, fx, fy)) c = c.map((v) => v * 0.82);
          }
          R += c[0];
          G += c[1];
          B += c[2];
        }
      }
      const o = (y * W + x) * 3, n = SS * SS;
      data[o] = R / n;
      data[o + 1] = G / n;
      data[o + 2] = B / n;
    }
  }
  // 少しぼかし(カメラの柔らかさ)、雑音を足す。
  const out = new Uint8ClampedArray(W * H * 4);
  for (let y = 0; y < H; y++) {
    for (let x = 0; x < W; x++) {
      for (let k = 0; k < 3; k++) {
        let s = 0, n = 0;
        for (let dy = -1; dy <= 1; dy++) {
          for (let dx = -1; dx <= 1; dx++) {
            const xx = Math.min(W - 1, Math.max(0, x + dx)), yy = Math.min(H - 1, Math.max(0, y + dy));
            s += data[(yy * W + xx) * 3 + k];
            n++;
          }
        }
        out[(y * W + x) * 4 + k] = s / n + gauss(r) * 5;
      }
      out[(y * W + x) * 4 + 3] = 255;
    }
  }
  return { img: { data: out, width: W, height: H }, corners };
}

const COVERS = {
  dark: { color: [40, 50, 110] },
  red: { color: [170, 40, 35] },
  light: { color: [235, 228, 210] },
  white: { color: [246, 246, 244], border: 0 },
};

/**
 * 組み合わせ。strict は必ず見つけて誤差が小さいこと。low は差の小さい組み合わせで、
 * 見つけたときは誤差が小さいこと(見つからなければ手で合わせる)。
 */
const CASES = [
  ["wood", "dark", "strict"], ["wood", "red", "strict"], ["wood", "light", "strict"],
  ["cloth", "dark", "strict"], ["cloth", "red", "strict"], ["cloth", "light", "strict"], ["cloth", "white", "strict"],
  ["plain", "dark", "strict"], ["plain", "red", "strict"], ["plain", "light", "low"], ["plain", "white", "low"],
];

const argv = process.argv.slice(2);
if (argv.length > 0) {
  const require = createRequire(import.meta.url);
  const started = Date.now();
  let cv = require(path.resolve(argv[0]));
  if (cv && typeof cv.then === "function") cv = await cv;
  if (!cv.Mat) await new Promise((resolve) => (cv.onRuntimeInitialized = resolve));
  console.log(`OpenCV.js ready in ${Date.now() - started} ms`);

  const TOL = 0.015; // 長辺に対する、角の誤差の上限
  const rows = [];
  let strictMiss = 0, lowFound = 0, lowTotal = 0;
  for (const [bg, coverName, kind] of CASES) {
    for (let i = 0; i < 4; i++) {
      const seed = 1000 + rows.length * 7919;
      const { img, corners } = makePhoto(seed, bg, COVERS[coverName]);
      const t0 = Date.now();
      const got = detectCorners(cv, img);
      const ms = Date.now() - t0;
      const long = Math.max(img.width, img.height);
      const err = got ? Math.max(...got.map((p, j) => Math.hypot(p.x - corners[j].x, p.y - corners[j].y))) / long : null;
      rows.push({ bg, cover: coverName, kind, seed, err, ms });
      if (kind === "strict") {
        if (err === null || err > TOL) strictMiss++;
        check(err !== null && err <= TOL, `${bg}/${coverName} seed ${seed}: error ${err === null ? "not found" : (err * 100).toFixed(2) + "%"}`);
      } else {
        lowTotal++;
        if (err !== null && err <= TOL) lowFound++;
        // 見つけたと言うときは、外れていないこと。
        check(err === null || err <= 0.04, `${bg}/${coverName} seed ${seed}: wrong corners (${(err * 100).toFixed(2)}%)`);
      }
    }
  }
  // 本の無い写真では、見つけたと言わない。
  for (const bg of ["plain", "cloth"]) {
    const W = 600, H = 480, r = rng(42);
    const data = new Uint8ClampedArray(W * H * 4);
    for (let y = 0; y < H; y++) {
      for (let x = 0; x < W; x++) {
        const c = BACKGROUNDS[bg](x, y, r, W, H);
        for (let k = 0; k < 3; k++) data[(y * W + x) * 4 + k] = c[k] + gauss(r) * 5;
        data[(y * W + x) * 4 + 3] = 255;
      }
    }
    const got = detectCorners(cv, { data, width: W, height: H });
    check(got === null, `${bg} without a book: found ${JSON.stringify(got)}`);
  }
  const errs = rows.filter((x) => x.err !== null).map((x) => x.err).sort((a, b) => a - b);
  const pct = (q) => (errs.length ? (errs[Math.min(errs.length - 1, Math.floor(q * errs.length))] * 100).toFixed(2) + "%" : "-");
  console.log("| 背景 | 表紙 | 種 | 角の誤差(長辺に対して) | 時間 |");
  console.log("|---|---|---|---|---|");
  for (const x of rows) console.log(`| ${x.bg} | ${x.cover} | ${x.seed} | ${x.err === null ? "見つからない" : (x.err * 100).toFixed(2) + "%"} | ${x.ms} ms |`);
  console.log(`\nfound ${errs.length}/${rows.length}; median ${pct(0.5)}, 90th ${pct(0.9)}, max ${pct(1)}; strict misses ${strictMiss}; low contrast found ${lowFound}/${lowTotal}`);
}

if (failures > 0) {
  console.error(`${failures} failure(s)`);
  process.exit(1);
}
console.log("ok");
