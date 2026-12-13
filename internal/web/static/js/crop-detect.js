// 表紙の四隅の自動検出(§9)。OpenCV.js(cv)で、写真の中の大きな凸の四角形を探す。
// 見つからなければ null を返し、切り取りの画面は今までの内側の枠を出す(手で合わせる)。
//
// 手順:
// 1. 灰色(明るさ)と、色の強さ(RGB の最大と最小の差)の 2 つの絵をぼかし、それぞれから
//    縁(Canny)と 2 値(大津の方法、明と暗の両方)の絵を作る(明るさが同じで色だけ違う表紙と机にも効くように)。
// 2. それぞれの輪郭の凸包を 4 つの頂点に近づけ(approxPolyDP)、表紙らしい四角形だけを残す
//    (凸・十分に大きい・凸包をほぼ埋める・角が極端でない・画像の縁に沿っていない)。
// 3. いちばん大きな四角形と、それとほぼ重なる四角形(表紙と、影を含んだ表紙など)のうち、
//    辺の内と外の明るさの差がいちばん大きいものを選ぶ。
// 4. 選んだ四角形の 4 辺に、輪郭の点で直線を当て直し、隣り合う直線の交わる点を角にする
//    (本の角が丸くても、角の点が内側に寄らないように)。
//
// cv を引数で受け取り、DOM に触らない(node のテストからも呼べる)。cv の Mat は全部ここで消す。
import { isConvex } from "./crop-math.js";

// 画像の面積に対する、表紙の面積の下限と上限。
const MIN_AREA = 0.08;
const MAX_AREA = 0.97;
// 凸包の面積に対する、四角形の面積の下限(凸包がほぼ四角形であること)。
const MIN_FILL = 0.9;
// 角の大きさの範囲(度)。斜めから撮った表紙も入るように広めにする。
const MIN_ANGLE = 35;
const MAX_ANGLE = 145;

/**
 * 4 つの点を、左上・右上・右下・左下の順に並べる(画像の座標。y は下向き)。
 * @param {{x:number,y:number}[]} pts
 * @returns {{x:number,y:number}[]}
 */
export function orderCorners(pts) {
  const cx = pts.reduce((s, p) => s + p.x, 0) / pts.length;
  const cy = pts.reduce((s, p) => s + p.y, 0) / pts.length;
  // y が下向きなので、角度の小さい順が画面の上で時計回りになる。
  const sorted = [...pts].sort((a, b) => Math.atan2(a.y - cy, a.x - cx) - Math.atan2(b.y - cy, b.x - cx));
  let first = 0;
  for (let i = 1; i < sorted.length; i++) {
    if (sorted[i].x + sorted[i].y < sorted[first].x + sorted[first].y) first = i;
  }
  return sorted.slice(first).concat(sorted.slice(0, first));
}

/**
 * 多角形の面積(靴ひもの公式)。
 * @param {{x:number,y:number}[]} c
 */
export function polygonArea(c) {
  let s = 0;
  for (let i = 0; i < c.length; i++) {
    const a = c[i], b = c[(i + 1) % c.length];
    s += a.x * b.y - b.x * a.y;
  }
  return Math.abs(s) / 2;
}

/**
 * 四角形 q(左上・右上・右下・左下)が、w×h の画像の中の表紙らしいか。
 * @param {{x:number,y:number}[]} q
 * @param {number} hullArea 元の輪郭の凸包の面積
 * @param {number} w
 * @param {number} h
 */
export function plausibleQuad(q, hullArea, w, h) {
  if (q.length !== 4 || !isConvex(q)) return false;
  const area = polygonArea(q);
  if (area < MIN_AREA * w * h || area > MAX_AREA * w * h) return false;
  if (hullArea > 0 && area < MIN_FILL * hullArea) return false;
  for (let i = 0; i < 4; i++) {
    const p = q[(i + 3) % 4], a = q[i], n = q[(i + 1) % 4];
    const v1 = { x: p.x - a.x, y: p.y - a.y }, v2 = { x: n.x - a.x, y: n.y - a.y };
    const cos = (v1.x * v2.x + v1.y * v2.y) / (Math.hypot(v1.x, v1.y) * Math.hypot(v2.x, v2.y) || 1);
    const deg = (Math.acos(Math.min(1, Math.max(-1, cos))) * 180) / Math.PI;
    if (deg < MIN_ANGLE || deg > MAX_ANGLE) return false;
  }
  // 2 つ以上の角が画像の縁に乗っているものは、写真の外枠か、はみ出した表紙なので使わない。
  const m = Math.max(2, 0.004 * Math.max(w, h));
  const onEdge = q.filter((p) => p.x <= m || p.y <= m || p.x >= w - 1 - m || p.y >= h - 1 - m).length;
  return onEdge < 2;
}

/**
 * 四角形 q の各辺の近くにある輪郭の点 pts に直線を当て直し、隣り合う直線の交わる点を新しい角にする。
 * 当てられない辺があるとき・結果が凸でないとき・元から大きく動くときは q をそのまま返す。
 * @param {{x:number,y:number}[]} q 左上・右上・右下・左下
 * @param {Int32Array|number[]} pts 輪郭の点(x, y, x, y, …)
 */
export function refineCorners(q, pts) {
  const diag = Math.hypot(q[2].x - q[0].x, q[2].y - q[0].y);
  const near = Math.max(2, 0.012 * diag);
  const lines = [];
  for (let i = 0; i < 4; i++) {
    const a = q[i], b = q[(i + 1) % 4];
    const len = Math.hypot(b.x - a.x, b.y - a.y);
    if (len < 1) return q;
    const ux = (b.x - a.x) / len, uy = (b.y - a.y) / len;
    // 辺の両端(角の丸み)を除いた、中ほどの点だけを使う。
    let n = 0, sx = 0, sy = 0;
    const sel = [];
    for (let k = 0; k + 1 < pts.length; k += 2) {
      const dx = pts[k] - a.x, dy = pts[k + 1] - a.y;
      const t = dx * ux + dy * uy;
      if (t < 0.12 * len || t > 0.88 * len) continue;
      if (Math.abs(dx * uy - dy * ux) > near) continue;
      sel.push(pts[k], pts[k + 1]);
      sx += pts[k];
      sy += pts[k + 1];
      n++;
    }
    if (n < 8) return q;
    // 全最小二乗: 点の散らばりの主な向きを直線の向きにする。
    const mx = sx / n, my = sy / n;
    let sxx = 0, syy = 0, sxy = 0;
    for (let k = 0; k < sel.length; k += 2) {
      const dx = sel[k] - mx, dy = sel[k + 1] - my;
      sxx += dx * dx;
      syy += dy * dy;
      sxy += dx * dy;
    }
    const theta = 0.5 * Math.atan2(2 * sxy, sxx - syy);
    lines.push({ px: mx, py: my, dx: Math.cos(theta), dy: Math.sin(theta) });
  }
  const out = [];
  for (let i = 0; i < 4; i++) {
    // 角 i は、辺 i-1(前の角からの辺)と辺 i の交わる点。
    const l1 = lines[(i + 3) % 4], l2 = lines[i];
    const den = l1.dx * l2.dy - l1.dy * l2.dx;
    if (Math.abs(den) < 1e-6) return q;
    const t = ((l2.px - l1.px) * l2.dy - (l2.py - l1.py) * l2.dx) / den;
    const p = { x: l1.px + t * l1.dx, y: l1.py + t * l1.dy };
    if (Math.hypot(p.x - q[i].x, p.y - q[i].y) > 0.05 * diag) return q;
    out.push(p);
  }
  return isConvex(out) ? out : q;
}

/**
 * 四角形 q の辺の、すぐ内側とすぐ外側の明るさの差の平均(灰色の画像 gray、w×h)。
 * 表紙の縁では大きく、影の縁や、表紙の中の模様の縁では小さくなりやすい。
 * @param {Uint8Array|Uint8ClampedArray} gray
 * @param {number} w
 * @param {number} h
 * @param {{x:number,y:number}[]} q 左上・右上・右下・左下
 */
export function edgeContrast(gray, w, h, q) {
  const cx = q.reduce((s, p) => s + p.x, 0) / 4, cy = q.reduce((s, p) => s + p.y, 0) / 4;
  const off = Math.max(2, 0.006 * Math.max(w, h));
  const at = (x, y) => gray[Math.min(h - 1, Math.max(0, Math.round(y))) * w + Math.min(w - 1, Math.max(0, Math.round(x)))];
  let sum = 0, n = 0;
  for (let i = 0; i < 4; i++) {
    const a = q[i], b = q[(i + 1) % 4];
    const len = Math.hypot(b.x - a.x, b.y - a.y) || 1;
    // 辺の法線を、四角形の内側に向ける。
    let nx = -(b.y - a.y) / len, ny = (b.x - a.x) / len;
    const mx = (a.x + b.x) / 2, my = (a.y + b.y) / 2;
    if ((cx - mx) * nx + (cy - my) * ny < 0) {
      nx = -nx;
      ny = -ny;
    }
    for (let t = 0.1; t <= 0.9; t += 0.04) {
      const x = a.x + (b.x - a.x) * t, y = a.y + (b.y - a.y) * t;
      sum += Math.abs(at(x + nx * off, y + ny * off) - at(x - nx * off, y - ny * off));
      n++;
    }
  }
  return n ? sum / n : 0;
}

/** 2 つの四角形の、対応する角の離れ方の最大。 */
function cornerGap(a, b) {
  return Math.max(...a.map((p, i) => Math.hypot(p.x - b[i].x, p.y - b[i].y)));
}

/**
 * 画像 img の中の表紙の四隅を探す。
 * @param {any} cv 読み込みの終わった OpenCV.js
 * @param {{data:Uint8ClampedArray,width:number,height:number}} img RGBA。長辺 600px ほどに縮めたもの
 * @returns {{x:number,y:number}[]|null} 左上・右上・右下・左下(img の座標)。見つからなければ null
 */
export function detectCorners(cv, img) {
  const { width: w, height: h } = img;
  const mats = [];
  const keep = (m) => {
    mats.push(m);
    return m;
  };
  try {
    const rgba = keep(new cv.Mat(h, w, cv.CV_8UC4));
    rgba.data.set(img.data);
    const gray = keep(new cv.Mat());
    cv.cvtColor(rgba, gray, cv.COLOR_RGBA2GRAY);
    cv.GaussianBlur(gray, gray, new cv.Size(5, 5), 0);
    const chroma = keep(new cv.Mat(h, w, cv.CV_8UC1));
    const cd = chroma.data, d = img.data;
    for (let i = 0, j = 0; i < cd.length; i++, j += 4) {
      cd[i] = Math.max(d[j], d[j + 1], d[j + 2]) - Math.min(d[j], d[j + 1], d[j + 2]);
    }
    cv.GaussianBlur(chroma, chroma, new cv.Size(5, 5), 0);

    const found = [];
    const edges = keep(new cv.Mat());
    const bin = keep(new cv.Mat());
    const kernel = keep(cv.Mat.ones(3, 3, cv.CV_8U));
    for (const plane of [gray, chroma]) {
      for (const [lo, hi] of [[30, 90], [60, 180]]) {
        cv.Canny(plane, edges, lo, hi);
        // 縁の切れ目をつなぐ。
        cv.dilate(edges, edges, kernel);
        collect(cv, edges, w, h, found);
      }
      for (const mode of [cv.THRESH_BINARY, cv.THRESH_BINARY_INV]) {
        cv.threshold(plane, bin, 0, 255, mode + cv.THRESH_OTSU);
        collect(cv, bin, w, h, found);
      }
    }
    if (found.length === 0) return null;
    found.sort((a, b) => b.area - a.area);
    const near = 0.03 * Math.max(w, h);
    let best = null, bestContrast = -1;
    for (const f of found) {
      if (cornerGap(f.quad, found[0].quad) > near) continue;
      const c = Math.max(edgeContrast(gray.data, w, h, f.quad), edgeContrast(chroma.data, w, h, f.quad));
      if (c > bestContrast) {
        best = f;
        bestContrast = c;
      }
    }
    return refineCorners(best.quad, best.points);
  } finally {
    for (const m of mats) m.delete();
  }
}

/** bin の輪郭から、表紙らしい四角形を out に足す。 */
function collect(cv, bin, w, h, out) {
  const contours = new cv.MatVector();
  const hierarchy = new cv.Mat();
  try {
    cv.findContours(bin, contours, hierarchy, cv.RETR_LIST, cv.CHAIN_APPROX_NONE);
    const minArea = MIN_AREA * w * h;
    for (let i = 0; i < contours.size(); i++) {
      const c = contours.get(i);
      try {
        // 外接する長方形が小さいものは、凸包を作る前に捨てる(細かい模様の輪郭が多いので)。
        const p = c.data32S;
        let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
        for (let k = 0; k + 1 < p.length; k += 2) {
          if (p[k] < x0) x0 = p[k];
          if (p[k] > x1) x1 = p[k];
          if (p[k + 1] < y0) y0 = p[k + 1];
          if (p[k + 1] > y1) y1 = p[k + 1];
        }
        if ((x1 - x0) * (y1 - y0) < minArea) continue;
        quadOf(cv, c, w, h, out);
      } finally {
        c.delete();
      }
    }
  } finally {
    contours.delete();
    hierarchy.delete();
  }
}

/** 輪郭 c の凸包を 4 つの頂点に近づけ、表紙らしければ out に足す。 */
function quadOf(cv, c, w, h, out) {
  const hull = new cv.Mat();
  try {
    cv.convexHull(c, hull, false, true);
    const hullArea = cv.contourArea(hull);
    if (hullArea < MIN_AREA * w * h) return;
    const peri = cv.arcLength(hull, true);
    for (const k of [0.02, 0.035, 0.05]) {
      const approx = new cv.Mat();
      try {
        cv.approxPolyDP(hull, approx, k * peri, true);
        if (approx.rows !== 4) continue;
        const d = approx.data32S;
        const q = orderCorners([0, 1, 2, 3].map((j) => ({ x: d[2 * j], y: d[2 * j + 1] })));
        if (plausibleQuad(q, hullArea, w, h)) {
          out.push({ quad: q, area: polygonArea(q), points: Int32Array.from(c.data32S) });
        }
        return;
      } finally {
        approx.delete();
      }
    }
  } finally {
    hull.delete();
  }
}
