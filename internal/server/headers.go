package server

import (
	"net/http"
	"strings"
)

// ContentSecurityPolicy は、すべての応答に付ける Content Security Policy(§21.3)。
// スクリプトは自分のサーバーのものだけ。WebAssembly(バーコード読み取り・表紙の切り取り)のために
// 'wasm-unsafe-eval' だけを許し、'unsafe-eval'・'unsafe-inline' は許さない。
// 画像の blob: は、撮った表紙を送る前に画面に出すため。
var ContentSecurityPolicy = strings.Join([]string{
	"default-src 'self'",
	"script-src 'self' 'wasm-unsafe-eval'",
	"style-src 'self'",
	"img-src 'self' blob:",
	"connect-src 'self'",
	"font-src 'self'",
	"object-src 'none'",
	"base-uri 'none'",
	"form-action 'self'",
	"frame-ancestors 'none'",
}, "; ")

// securityHeaders は、基本の安全のためのヘッダーを、すべての応答(403・404 も)に付ける。
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", ContentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		// カメラはスキャンと表紙の撮影で自分のページだけが使う。
		h.Set("Permissions-Policy", "camera=(self), microphone=(), geolocation=(), payment=(), usb=()")
		// 今ある応答はどれも、その時だけの値(確かめの署名・登録コード・ログインの状態)なので残させない。
		// 画面のファイルを足すときに、そのパスだけ変える。
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
