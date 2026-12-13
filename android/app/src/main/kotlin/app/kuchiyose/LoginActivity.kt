package app.kuchiyose

import android.annotation.SuppressLint
import android.graphics.Bitmap
import android.net.http.SslError
import android.os.Bundle
import android.view.View
import android.view.WindowInsets
import android.webkit.CookieManager
import android.webkit.SslErrorHandler
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.enableEdgeToEdge
import app.kuchiyose.api.ApiClient
import app.kuchiyose.api.Session
import app.kuchiyose.identity.ServerStore
import app.kuchiyose.login.LoginPolicy
import java.util.Locale
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 認証プロキシのログインを、アプリの中の WebView で通す画面。
 *
 * - 連携したアドレスを開き、そこからの認証の画面(別のホストのこともある)も https なら開く。
 * - 今開いているページのホスト名を、上にいつも出す。
 * - 連携したオリジンのページを読み終えるたびに GET /api/session を問い合わせ、通ったら閉じる。
 * - JavaScript は認証の画面のために動かすが、JavaScript からアプリを呼ぶ口(JavaScript インターフェース)は作らない。
 * - 呼ぶ側は、開く前にサーバーの確かめ(新しいナンスの署名)を済ませておく。
 */
class LoginActivity : ComponentActivity() {
    private lateinit var webView: WebView
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()
    private var checking = false
    private var done = false

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        val registration = ServerStore(this).load()
        if (registration == null) {
            finish()
            return
        }
        val origin = registration.origin
        setContentView(R.layout.activity_login)
        findViewById<View>(R.id.root).setOnApplyWindowInsetsListener { view, insets ->
            val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
            val ime = insets.getInsets(WindowInsets.Type.ime())
            view.setPadding(bars.left, bars.top, bars.right, maxOf(bars.bottom, ime.bottom))
            insets
        }
        listOf(R.id.host_label, R.id.host, R.id.message, R.id.cancel).forEach { findViewById<TextView>(it).textLocale = Locale.JAPANESE }
        findViewById<Button>(R.id.cancel).setOnClickListener { finish() }

        webView = findViewById(R.id.web)
        webView.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = true
            allowFileAccess = false
            allowContentAccess = false
            javaScriptCanOpenWindowsAutomatically = false
            setSupportMultipleWindows(false)
            setGeolocationEnabled(false)
            mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            safeBrowsingEnabled = true
        }
        CookieManager.getInstance().apply {
            setAcceptCookie(true)
            // 別のサイトの中に埋め込まれた所の Cookie は受け付けない。
            setAcceptThirdPartyCookies(webView, false)
        }
        val client = ApiClient(origin, { CookieManager.getInstance().getCookie(it) })
        webView.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean =
                !LoginPolicy.mayOpen(request.url.toString())

            override fun onPageStarted(view: WebView, url: String, favicon: Bitmap?) {
                showHost(url)
            }

            override fun doUpdateVisitedHistory(view: WebView, url: String, isReload: Boolean) {
                showHost(url)
            }

            override fun onPageFinished(view: WebView, url: String) {
                showHost(url)
                if (LoginPolicy.isOrigin(url, origin)) checkSession(client)
            }

            override fun onReceivedSslError(view: WebView, handler: SslErrorHandler, error: SslError) {
                // 証明書の誤りは、いつも先へ進まない。
                handler.cancel()
                showMessage(R.string.pairing_tls)
            }
        }
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                if (webView.canGoBack()) webView.goBack() else finish()
            }
        })
        if (savedInstanceState == null || webView.restoreState(savedInstanceState) == null) {
            webView.loadUrl(origin.value + "/")
        }
    }

    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        if (::webView.isInitialized) webView.saveState(outState)
    }

    override fun onDestroy() {
        worker.shutdownNow()
        if (::webView.isInitialized) webView.destroy()
        super.onDestroy()
    }

    private fun showHost(url: String) {
        findViewById<TextView>(R.id.host).text = LoginPolicy.hostOf(url)
    }

    private fun checkSession(client: ApiClient) {
        if (checking || done) return
        checking = true
        worker.execute {
            val result = client.get(Session.PATH)
            val ok = result is ApiClient.Result.Response && Session.isLoggedIn(result.code, result.contentType, result.body)
            mainExecutor.execute {
                checking = false
                if (isDestroyed || !ok || done) return@execute
                done = true
                CookieManager.getInstance().flush()
                setResult(RESULT_OK)
                finish()
            }
        }
    }

    private fun showMessage(message: Int) {
        findViewById<TextView>(R.id.message).apply {
            setText(message)
            visibility = View.VISIBLE
        }
    }
}
