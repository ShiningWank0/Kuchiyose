// 設定の画面の「APK を登録」(§19.3)。POST /api/pair/codes で登録コードを作り、
// QR コード・サーバーのアドレス・コード・有効期限を出す。コードは出すだけで、どこにも残さない。
// QR コードは、サーバーが返す升目を <canvas> に描く(画像の URL を使わないので、CSP の img-src を広げずに済む)。

const button = document.getElementById("pair-create");
const result = document.getElementById("pair-result");
const originEl = document.getElementById("pair-origin");
const codeEl = document.getElementById("pair-code");
const qrEl = document.getElementById("pair-qr");
const expiryEl = document.getElementById("pair-expiry");
const errorEl = document.getElementById("pair-error");

let timer = 0;

function showError(message) {
  errorEl.textContent = message;
  errorEl.hidden = false;
}

const pad = (n) => String(n).padStart(2, "0");

/** QR コードの周りの余白(升の数)。規格で 4 升以上と決まっている。 */
const QUIET_ZONE = 4;
/** 描く大きさの目安(画面の点の数)。升 1 つを整数の点にして、境目をぼかさない。 */
const TARGET_PX = 320;

/**
 * QR コードの升目を描く。qr は { size, rows }。rows[y][x] が "1" なら黒。
 * @param {{size: number, rows: string[]}} qr
 */
function drawQR(qr) {
  const n = qr.size + QUIET_ZONE * 2;
  const scale = Math.max(4, Math.floor(TARGET_PX / n));
  qrEl.width = n * scale;
  qrEl.height = n * scale;
  const ctx = qrEl.getContext("2d");
  ctx.fillStyle = "#ffffff";
  ctx.fillRect(0, 0, qrEl.width, qrEl.height);
  ctx.fillStyle = "#000000";
  qr.rows.forEach((row, y) => {
    for (let x = 0; x < row.length; x++) {
      if (row[x] === "1") ctx.fillRect((x + QUIET_ZONE) * scale, (y + QUIET_ZONE) * scale, scale, scale);
    }
  });
}

/** QR コードを消す(幅 0 にすると、描いたものも消えて隠れる)。 */
function clearQR() {
  qrEl.width = 0;
  qrEl.height = 0;
}

/** 残りの時間を出す。切れたらコードを消す。 */
function tick(expiresAt) {
  const left = Math.ceil((expiresAt - Date.now()) / 1000);
  if (left <= 0) {
    clearInterval(timer);
    result.hidden = true;
    codeEl.textContent = "";
    clearQR();
    showError("連携コードの有効期限が切れました。もう一度「連携コードを発行」を押してください。");
    return;
  }
  const at = new Date(expiresAt);
  expiryEl.textContent = `${pad(at.getHours())}:${pad(at.getMinutes())}まで有効（残り${Math.floor(left / 60)}:${pad(left % 60)}）`;
}

button?.addEventListener("click", async () => {
  button.disabled = true;
  errorEl.hidden = true;
  try {
    const res = await fetch("/api/pair/codes", { method: "POST", headers: { Accept: "application/json" } });
    if (!res.ok) throw new Error(String(res.status));
    const body = await res.json();
    originEl.textContent = body.origin;
    codeEl.textContent = body.display;
    drawQR(body.qr);
    result.hidden = false;
    const expiresAt = Date.parse(body.expires_at);
    clearInterval(timer);
    tick(expiresAt);
    timer = setInterval(() => tick(expiresAt), 1000);
  } catch {
    result.hidden = true;
    codeEl.textContent = "";
    clearQR();
    showError("連携コードを発行できませんでした。しばらく待ってから、もう一度お試しください。");
  } finally {
    button.disabled = false;
  }
});
