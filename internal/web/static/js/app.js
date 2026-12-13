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

// 開く板(<details class="popover">: 絞り込み・「…」のメニュー)は、外側を押すか Esc で閉じる。
// JS が動かないときも、<details> だけで開け閉めできる。
document.addEventListener("click", (e) => {
  for (const d of document.querySelectorAll("details.popover[open]")) {
    if (!d.contains(e.target)) d.open = false;
  }
});
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  for (const d of document.querySelectorAll("details.popover[open]")) {
    d.open = false;
    d.querySelector("summary")?.focus();
  }
});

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

// 入ってくる画面の移り変わりは、pagereveal の前にブラウザーが取りやめることがある(「Page already revealed」)。
// そのときは pagereveal に viewTransition が渡らず、上の quiet で拾えないので、その失敗だけをここで捨てる。
addEventListener("unhandledrejection", (e) => {
  const r = e.reason;
  if (r instanceof DOMException && r.name === "InvalidStateError" && r.message.startsWith("Transition was aborted")) {
    e.preventDefault();
  }
});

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

// data-hide-on-error の画像は、読み込めなかったら(表紙が無い 404 など)消す。
// 壊れた画像の印や灰色の箱を出さない(DESIGN.md: 灰色の箱は使わない)。error は泡立たないので、捕まえる側で受ける。
document.addEventListener(
  "error",
  (e) => {
    if (e.target instanceof HTMLImageElement && e.target.hasAttribute("data-hide-on-error")) e.target.remove();
  },
  true,
);
// このモジュールより先に読み込みに失敗した画像(ページと一緒に来た札)も消す。
for (const img of document.querySelectorAll("img[data-hide-on-error]")) {
  if (img.complete && img.naturalWidth === 0) img.remove();
}
