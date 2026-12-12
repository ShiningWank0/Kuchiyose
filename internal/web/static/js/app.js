// kuchiyose の画面の動き(素の ES モジュール)。今は部品の共通の動きだけを持つ。
// 本の機能の動きは、その画面の PR で別のモジュールに足し、要る画面でだけ読み込む。

// data-open-dialog="<id>" のボタンで、その <dialog> を開く。
// シートの外(背景)を押したら閉じる。
document.addEventListener("click", (e) => {
  const opener = e.target.closest("[data-open-dialog]");
  if (opener) {
    document.getElementById(opener.dataset.openDialog)?.showModal();
    return;
  }
  if (e.target instanceof HTMLDialogElement && e.target.open) {
    const r = e.target.getBoundingClientRect();
    const inside = e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom;
    if (!inside) e.target.close();
  }
});

/**
 * 下に短い通知を出す。action を渡すと、取り消しなどのボタンを付ける。
 * @param {string} message
 * @param {{label: string, onClick: () => void}} [action]
 */
export function toast(message, action) {
  const region = document.getElementById("toast-region");
  if (!region) return;
  const el = document.createElement("div");
  el.className = "toast";
  el.setAttribute("role", "status");
  const text = document.createElement("span");
  text.textContent = message;
  el.append(text);
  if (action) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn btn-text";
    b.textContent = action.label;
    b.addEventListener("click", () => {
      el.remove();
      action.onClick();
    });
    el.append(b);
  }
  region.append(el);
  setTimeout(() => el.remove(), action ? 6000 : 3000);
}
