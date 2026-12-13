// 設定の画面の「APK を登録」(§19.3)。POST /api/pair/codes で登録コードを作り、
// サーバーのアドレス・コード・有効期限を出す。コードは出すだけで、どこにも残さない。

const button = document.getElementById("pair-create");
const result = document.getElementById("pair-result");
const originEl = document.getElementById("pair-origin");
const codeEl = document.getElementById("pair-code");
const expiryEl = document.getElementById("pair-expiry");
const errorEl = document.getElementById("pair-error");

let timer = 0;

function showError(message) {
  errorEl.textContent = message;
  errorEl.hidden = false;
}

const pad = (n) => String(n).padStart(2, "0");

/** 残りの時間を出す。切れたらコードを消す。 */
function tick(expiresAt) {
  const left = Math.ceil((expiresAt - Date.now()) / 1000);
  if (left <= 0) {
    clearInterval(timer);
    result.hidden = true;
    codeEl.textContent = "";
    showError("登録コードの期限が切れました。もう一度「APK を登録」を押してください。");
    return;
  }
  const at = new Date(expiresAt);
  expiryEl.textContent = `${pad(at.getHours())}:${pad(at.getMinutes())} まで有効(あと ${Math.floor(left / 60)}:${pad(left % 60)})`;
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
    result.hidden = false;
    const expiresAt = Date.parse(body.expires_at);
    clearInterval(timer);
    tick(expiresAt);
    timer = setInterval(() => tick(expiresAt), 1000);
  } catch {
    result.hidden = true;
    showError("登録コードを作れませんでした。少し待ってから、もう一度押してください。");
  } finally {
    button.disabled = false;
  }
});
