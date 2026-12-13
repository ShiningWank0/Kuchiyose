// 表紙の切り取り(§9)の計算。画面に触らない素の関数だけを置く(crop.js から使う)。
//
// 四隅は [左上, 右上, 右下, 左下] の順の {x, y}(元の画像の画素の座標)。
// 出す画像の (u, v) から元の画像の (x, y) への射影変換 H を解き、出す画像の各画素から
// 元の画像を双線形の補間で引く。

/**
 * 出す画像の大きさ。向かい合う辺の長いほうを幅・高さにし、長辺を maxLong 以下に縮める(広げない)。
 * @param {{x:number,y:number}[]} c 四隅
 * @param {number} maxLong
 * @returns {{width:number,height:number}}
 */
export function outputSize(c, maxLong) {
  const d = (a, b) => Math.hypot(a.x - b.x, a.y - b.y);
  const w = Math.max(d(c[0], c[1]), d(c[3], c[2]));
  const h = Math.max(d(c[0], c[3]), d(c[1], c[2]));
  const k = Math.min(1, maxLong / Math.max(w, h, 1));
  return { width: Math.max(1, Math.round(w * k)), height: Math.max(1, Math.round(h * k)) };
}

/**
 * 四隅が凸の四角形か(点が入れ替わったり、辺が交わったりしていないか)。
 * @param {{x:number,y:number}[]} c
 */
export function isConvex(c) {
  let sign = 0;
  for (let i = 0; i < 4; i++) {
    const a = c[i], b = c[(i + 1) % 4], p = c[(i + 2) % 4];
    const z = (b.x - a.x) * (p.y - b.y) - (b.y - a.y) * (p.x - b.x);
    if (Math.abs(z) < 1e-9) return false;
    const s = Math.sign(z);
    if (sign && s !== sign) return false;
    sign = s;
  }
  return true;
}

/**
 * 出す画像の四隅 (0,0)・(w,0)・(w,h)・(0,h) を、元の画像の四隅 c に移す射影変換。
 * 3×3 の行列を長さ 9 の配列(h[8] = 1)で返す。解けなければ null。
 * @param {{x:number,y:number}[]} c
 * @param {number} w
 * @param {number} h
 * @returns {number[]|null}
 */
export function homography(c, w, h) {
  const dst = [[0, 0], [w, 0], [w, h], [0, h]];
  // 8 つの未知数の連立方程式 A·x = b。
  const A = [];
  for (let i = 0; i < 4; i++) {
    const [u, v] = dst[i];
    const { x, y } = c[i];
    A.push([u, v, 1, 0, 0, 0, -u * x, -v * x, x]);
    A.push([0, 0, 0, u, v, 1, -u * y, -v * y, y]);
  }
  // 部分ピボットの消去法。
  for (let col = 0; col < 8; col++) {
    let p = col;
    for (let r = col + 1; r < 8; r++) if (Math.abs(A[r][col]) > Math.abs(A[p][col])) p = r;
    if (Math.abs(A[p][col]) < 1e-12) return null;
    [A[col], A[p]] = [A[p], A[col]];
    for (let r = 0; r < 8; r++) {
      if (r === col) continue;
      const f = A[r][col] / A[col][col];
      if (f === 0) continue;
      for (let k = col; k < 9; k++) A[r][k] -= f * A[col][k];
    }
  }
  const H = A.map((row, i) => row[8] / row[i]);
  H.push(1);
  return H;
}

/**
 * H で (u, v) を移した点。
 * @param {number[]} H
 */
export function apply(H, u, v) {
  const z = H[6] * u + H[7] * v + H[8];
  return { x: (H[0] * u + H[1] * v + H[2]) / z, y: (H[3] * u + H[4] * v + H[5]) / z };
}

/**
 * 元の画像 src(RGBA)から、四隅 c の中を w×h の長方形に直して切り出す(双線形の補間)。
 * 使うメモリーは、出す画像の大きさの分だけ。
 * @param {{data:Uint8ClampedArray,width:number,height:number}} src
 * @param {{x:number,y:number}[]} c
 * @param {number} w
 * @param {number} h
 * @returns {Uint8ClampedArray|null} 長さ w*h*4。解けなければ null
 */
export function warp(src, c, w, h) {
  const H = homography(c, w, h);
  if (!H) return null;
  const { data, width: W, height: SH } = src;
  const out = new Uint8ClampedArray(w * h * 4);
  let o = 0;
  for (let j = 0; j < h; j++) {
    const v = j + 0.5;
    for (let i = 0; i < w; i++) {
      const u = i + 0.5;
      const z = H[6] * u + H[7] * v + H[8];
      // 画素の中心どうしを合わせる(元の画像の画素 (x, y) の中心は x + 0.5)。
      let x = (H[0] * u + H[1] * v + H[2]) / z - 0.5;
      let y = (H[3] * u + H[4] * v + H[5]) / z - 0.5;
      x = Math.min(Math.max(x, 0), W - 1);
      y = Math.min(Math.max(y, 0), SH - 1);
      const x0 = Math.floor(x), y0 = Math.floor(y);
      const x1 = Math.min(x0 + 1, W - 1), y1 = Math.min(y0 + 1, SH - 1);
      const fx = x - x0, fy = y - y0;
      const p00 = (y0 * W + x0) * 4, p10 = (y0 * W + x1) * 4;
      const p01 = (y1 * W + x0) * 4, p11 = (y1 * W + x1) * 4;
      for (let k = 0; k < 4; k++) {
        const top = data[p00 + k] + (data[p10 + k] - data[p00 + k]) * fx;
        const bot = data[p01 + k] + (data[p11 + k] - data[p01 + k]) * fx;
        out[o++] = top + (bot - top) * fy;
      }
    }
  }
  return out;
}
