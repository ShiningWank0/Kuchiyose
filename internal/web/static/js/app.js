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

// 一覧・シリーズの画面の表紙から、本の画面の表紙へつながる移り変わり(DESIGN.md の 9。CSS の
// @view-transition で画面ごとに移り変わる)。同じ名前が 2 つあると移り変わりが止まるので、名前は移る本の
// 表紙 1 つにだけ、移る直前に付ける(style の属性は CSP で使えないので、JS で付ける)。対応しないブラウザーでは何もしない。
const bookPath = /^\/books\/([^/]+)$/;

/** url が本の画面なら、その本の ID。 */
function bookIdOf(url) {
  try {
    return new URL(url).pathname.match(bookPath)?.[1];
  } catch {
    return undefined;
  }
}

/** この画面で、本 id の表紙(本の画面なら大きな表紙)。 */
function coverFor(id) {
  if (location.pathname.match(bookPath)?.[1] === id) return document.querySelector(".book-cover");
  return document.querySelector(`[data-book="${CSS.escape(id)}"] .cover`);
}

function nameCover(id, transition) {
  const el = id && coverFor(id);
  if (!el) return;
  el.style.viewTransitionName = "book-cover";
  const clear = () => {
    el.style.viewTransitionName = "";
  };
  transition.finished.then(clear, clear);
}

// 移り変わりが取りやめになったとき(画面がもう出ていた、など)の失敗は、そのまま移るだけなので捨てる。
function quiet(transition) {
  transition.updateCallbackDone.catch(() => {});
  transition.ready.catch(() => {});
  transition.finished.catch(() => {});
}

// 出ていく画面: 行き先が本の画面ならその本の表紙、本の画面から戻るならこの画面の表紙。
addEventListener("pageswap", (e) => {
  if (!e.viewTransition) return;
  quiet(e.viewTransition);
  nameCover(bookIdOf(e.activation?.entry?.url) ?? bookIdOf(location.href), e.viewTransition);
});

// 入ってくる画面: 本の画面ならこの本の表紙、本の画面から戻ったならその本のカードの表紙。
addEventListener("pagereveal", (e) => {
  if (!e.viewTransition) return;
  quiet(e.viewTransition);
  const from = globalThis.navigation?.activation?.from?.url;
  nameCover(bookIdOf(location.href) ?? (from && bookIdOf(from)), e.viewTransition);
});
