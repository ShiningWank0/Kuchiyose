package app.kuchiyose

import android.app.AlertDialog
import android.content.Intent
import android.os.Bundle
import android.view.View
import android.view.WindowInsets
import android.webkit.CookieManager
import android.webkit.WebStorage
import android.widget.Button
import android.widget.EditText
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import app.kuchiyose.api.ApiClient
import app.kuchiyose.api.Session
import app.kuchiyose.cover.CoverStore
import app.kuchiyose.identity.IdentityClient
import app.kuchiyose.identity.IdentityVerifier
import app.kuchiyose.identity.Origin
import app.kuchiyose.identity.OriginException
import app.kuchiyose.identity.PairingCode
import app.kuchiyose.identity.PairingCodeException
import app.kuchiyose.identity.PairingQr
import app.kuchiyose.identity.Registration
import app.kuchiyose.identity.ServerStore
import app.kuchiyose.library.LibraryDb
import app.kuchiyose.library.LibrarySync
import java.util.Locale
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 最初の画面。サーバーと連携していなければ連携の画面を、連携していれば連携したサーバーとログインの状態を出す。
 * 連携は、QR コードを読むか、アドレスとコードを手で入れ、サーバーの確かめが通ったときだけ保存する。
 * ログインの画面を開く前と、Cookie を付けて問い合わせる前には、毎回サーバーを確かめ直す(新しいナンスの署名)。
 */
class MainActivity : ComponentActivity() {
    private lateinit var store: ServerStore
    private val client = IdentityClient()

    // 通信は画面の外の 1 本の処理で行う。画面を閉じたら止める。
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()

    // 登録の QR コードを読む画面の結果。読んだ値は信じず、手で入れたときと同じ確かめを通す。
    private val scan = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        val text = result.data?.getStringExtra(PairingScanActivity.EXTRA_TEXT)
        if (result.resultCode != RESULT_OK || text == null) return@registerForActivityResult
        val pieces = PairingQr.parse(text) ?: return@registerForActivityResult
        // この画面が作り直されて登録の画面でなくなっていれば、登録の画面を出し直す。
        if (findViewById<EditText>(R.id.address) == null) showPairing(null)
        findViewById<EditText>(R.id.address).setText(pieces.address)
        findViewById<EditText>(R.id.code).setText(pieces.code)
        submit(pieces.address, pieces.code)
    }

    // ログインの画面の結果。ログインできたら、状態を問い合わせ直す(連携の仕上げもそこで行う)。
    private val login = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        store.load()?.let { refreshSession(it) }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        // 画面を端まで描く。システムバーとキーボードの分の余白は自分で取る。
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        store = ServerStore(this)
        val registration = store.load()
        if (registration == null) showPairing(null) else showRegistered(registration, justPaired = false)
    }

    override fun onDestroy() {
        worker.shutdownNow()
        super.onDestroy()
    }

    private fun setScreen(layout: Int) {
        setContentView(layout)
        findViewById<View>(R.id.root).setOnApplyWindowInsetsListener { view, insets ->
            val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
            val ime = insets.getInsets(WindowInsets.Type.ime())
            view.setPadding(bars.left, bars.top, bars.right, maxOf(bars.bottom, ime.bottom))
            insets
        }
        // 漢字が中国語の字形にならないよう、文字の言語を日本語にする(DESIGN.md の 3.1)。
        setJapanese(findViewById(R.id.root))
    }

    private fun setJapanese(view: View) {
        if (view is TextView) view.textLocale = Locale.JAPANESE
        if (view is android.view.ViewGroup) for (i in 0 until view.childCount) setJapanese(view.getChildAt(i))
    }

    private fun showRegistered(registration: Registration, justPaired: Boolean) {
        setScreen(R.layout.activity_main)
        findViewById<TextView>(R.id.notice).visibility = if (justPaired) View.VISIBLE else View.GONE
        findViewById<TextView>(R.id.host).text = registration.origin.displayHost + port(registration.origin)
        findViewById<TextView>(R.id.punycode).apply {
            visibility = if (registration.origin.isInternationalized) View.VISIBLE else View.GONE
            text = getString(R.string.registered_punycode, registration.origin.value)
        }
        // 登録し直すときも、新しい確かめが通るまでは今の登録を残す。
        findViewById<Button>(R.id.pair_again).setOnClickListener { showPairing(registration.origin) }
        findViewById<Button>(R.id.book_scan).setOnClickListener { startActivity(Intent(this, BookScanActivity::class.java)) }
        findViewById<Button>(R.id.shelf).setOnClickListener { startActivity(Intent(this, ShelfActivity::class.java)) }
        findViewById<Button>(R.id.login).setOnClickListener { openLogin(registration) }
        findViewById<Button>(R.id.send_settings).setOnClickListener { startActivity(Intent(this, SendSettingsActivity::class.java)) }
        if (justPaired) {
            // 連携の確かめが今通ったばかりなので、そのままログインの画面を開く。
            setSession(R.string.session_checking, error = false, canLogin = false)
            login.launch(Intent(this, LoginActivity::class.java))
        } else {
            refreshSession(registration)
        }
    }

    /** サーバーの確かめの結果(連携した後)。 */
    private enum class Check { OK, CHANGED, UNREACHABLE }

    /** 新しいナンスで問い合わせ、保存した公開鍵で署名を確かめる。画面の外の処理で呼ぶ。 */
    private fun checkServer(registration: Registration): Check {
        val nonce = IdentityVerifier.newNonce()
        return when (val result = client.fetch(registration.origin, nonce)) {
            is IdentityClient.Result.Ok ->
                if (IdentityVerifier.verifyRegistered(registration.origin, nonce, registration.publicKey, result.response)) {
                    Check.OK
                } else {
                    Check.CHANGED
                }
            // 確かめの道がない・形が違うものは、連携したサーバーではない。
            is IdentityClient.Result.Status -> if (result.code == 404) Check.CHANGED else Check.UNREACHABLE
            IdentityClient.Result.Malformed -> Check.CHANGED
            is IdentityClient.Result.Failed -> Check.UNREACHABLE
        }
    }

    private fun apiClient(registration: Registration) =
        ApiClient(registration.origin, { CookieManager.getInstance().getCookie(it) })

    /**
     * ログインしているかを問い合わせる。先にサーバーを確かめ、通ったときだけ Cookie を付けて GET /api/session を呼ぶ。
     * ログインできていて、連携の仕上げが残っていれば POST /api/pair/complete も呼ぶ。
     * ログインできていれば、続けて端末内の蔵書データを取り直す(§17.6。サーバーの確かめは、この問い合わせの前に済んでいる)。
     */
    private fun refreshSession(registration: Registration) {
        setSession(R.string.session_checking, error = false, canLogin = false)
        worker.execute {
            val state = when (checkServer(registration)) {
                Check.CHANGED -> SessionState.CHANGED
                Check.UNREACHABLE -> SessionState.UNREACHABLE
                Check.OK -> {
                    val api = apiClient(registration)
                    val r = api.get(Session.PATH)
                    when {
                        r is ApiClient.Result.Failed -> SessionState.UNREACHABLE
                        r is ApiClient.Result.Response && Session.isLoggedIn(r.code, r.contentType, r.body) -> {
                            if (store.isPairPending()) {
                                val done = api.post(Session.PAIR_COMPLETE_PATH)
                                // 204 は使用済みにできた、409 は有効なコードがもうない(切れた・使用済み)。どちらも仕上げは終わり。
                                if (done is ApiClient.Result.Response && (done.code == 204 || done.code == 409)) {
                                    store.clearPairPending()
                                }
                            }
                            SessionState.LOGGED_IN
                        }
                        else -> SessionState.LOGGED_OUT
                    }
                }
            }
            mainExecutor.execute {
                if (isDestroyed || findViewById<View>(R.id.session) == null) return@execute
                when (state) {
                    SessionState.LOGGED_IN -> {
                        setSession(R.string.session_ok, error = false, canLogin = false)
                        setSync(R.string.sync_running, error = false)
                    }
                    SessionState.LOGGED_OUT -> setSession(R.string.session_needed, error = false, canLogin = true)
                    SessionState.UNREACHABLE -> setSession(R.string.pairing_network, error = true, canLogin = true)
                    SessionState.CHANGED -> setSession(R.string.server_changed, error = true, canLogin = false)
                }
            }
            if (state != SessionState.LOGGED_IN) return@execute
            val sync = LibrarySync(LibraryDb.get(this), apiClient(registration), registration.origin.value).run()
            mainExecutor.execute {
                if (isDestroyed || findViewById<View>(R.id.session) == null) return@execute
                when (sync) {
                    LibrarySync.Result.DONE -> setSync(null, error = false)
                    LibrarySync.Result.FAILED -> setSync(R.string.sync_failed, error = true)
                    LibrarySync.Result.LOGGED_OUT -> {
                        setSync(null, error = false)
                        setSession(R.string.session_needed, error = false, canLogin = true)
                    }
                }
            }
        }
    }

    /** 蔵書データの取り直しの状態。[message] が null なら出さない。 */
    private fun setSync(message: Int?, error: Boolean) {
        findViewById<TextView>(R.id.sync).apply {
            visibility = if (message == null) View.GONE else View.VISIBLE
            if (message != null) setText(message)
            setTextColor(getColor(if (error) R.color.danger else R.color.text_muted))
        }
    }

    private enum class SessionState { LOGGED_IN, LOGGED_OUT, UNREACHABLE, CHANGED }

    /** ログインの画面を開く前に、サーバーを確かめ直す。 */
    private fun openLogin(registration: Registration) {
        setSession(R.string.session_checking, error = false, canLogin = false)
        worker.execute {
            val check = checkServer(registration)
            mainExecutor.execute {
                if (isDestroyed || findViewById<View>(R.id.session) == null) return@execute
                when (check) {
                    Check.OK -> login.launch(Intent(this, LoginActivity::class.java))
                    Check.CHANGED -> setSession(R.string.server_changed, error = true, canLogin = false)
                    Check.UNREACHABLE -> setSession(R.string.pairing_network, error = true, canLogin = true)
                }
            }
        }
    }

    private fun setSession(message: Int, error: Boolean, canLogin: Boolean) {
        findViewById<TextView>(R.id.session).apply {
            setText(message)
            setTextColor(getColor(if (error) R.color.danger else R.color.text_muted))
        }
        findViewById<Button>(R.id.login).visibility = if (canLogin) View.VISIBLE else View.GONE
    }

    private fun port(origin: Origin): String = origin.value.removePrefix("https://").removePrefix(origin.host)

    private fun showPairing(prefill: Origin?) {
        setScreen(R.layout.activity_pairing)
        val address = findViewById<EditText>(R.id.address)
        val code = findViewById<EditText>(R.id.code)
        if (prefill != null) address.setText(prefill.value.removePrefix("https://"))
        findViewById<Button>(R.id.submit).setOnClickListener { submit(address.text.toString(), code.text.toString()) }
        findViewById<Button>(R.id.scan).setOnClickListener { scan.launch(Intent(this, PairingScanActivity::class.java)) }
    }

    private fun submit(addressInput: String, codeInput: String) {
        val origin = try {
            Origin.parse(addressInput)
        } catch (e: OriginException) {
            showError(
                when (e.reason) {
                    OriginException.Reason.EMPTY -> R.string.origin_empty
                    OriginException.Reason.NOT_HTTPS -> R.string.origin_not_https
                    OriginException.Reason.NOT_HOST_ONLY -> R.string.origin_not_host_only
                    OriginException.Reason.BAD_PORT -> R.string.origin_bad_port
                    OriginException.Reason.BAD_HOST -> R.string.origin_bad_host
                },
            )
            return
        }
        val code = try {
            PairingCode.normalize(codeInput)
        } catch (e: PairingCodeException) {
            showError(
                when (e.reason) {
                    PairingCodeException.Reason.LENGTH -> R.string.code_length
                    PairingCodeException.Reason.CHARACTERS -> R.string.code_characters
                },
            )
            return
        }
        if (!origin.isInternationalized) {
            pair(origin, code)
            return
        }
        // 国際化ドメイン名は、元の文字と Punycode の両方を出して確かめてもらう。
        AlertDialog.Builder(this)
            .setTitle(R.string.idn_title)
            .setMessage(getString(R.string.idn_message, origin.displayHost, origin.host))
            .setPositiveButton(R.string.idn_continue) { _, _ -> pair(origin, code) }
            .setNegativeButton(R.string.idn_fix, null)
            .show()
    }

    /** 確かめの結果。 */
    private sealed interface Outcome {
        class Paired(val registration: Registration) : Outcome
        class Error(val message: String) : Outcome
    }

    private fun pair(origin: Origin, code: String) {
        val submit = findViewById<Button>(R.id.submit)
        val scanButton = findViewById<Button>(R.id.scan)
        submit.isEnabled = false
        scanButton.isEnabled = false
        showMessage(getString(R.string.pairing_checking), error = false)
        worker.execute {
            val outcome = verifyServer(origin, code)
            // 連携できたら、前のサーバーの蔵書データを消す(取り直しは、ログインの後に新しいサーバーから行う)。
            // 送信待ちの表紙も、前のサーバーの本に結び付いているので消す。
            if (outcome is Outcome.Paired) {
                LibraryDb.get(this).clear()
                CoverStore.forApp(this).clear()
            }
            mainExecutor.execute {
                if (isDestroyed) return@execute
                when (outcome) {
                    is Outcome.Paired -> {
                        // 前のサーバーのログインの Cookie と WebView の保存したデータは消す。
                        CookieManager.getInstance().removeAllCookies(null)
                        WebStorage.getInstance().deleteAllData()
                        store.save(outcome.registration, pairPending = true)
                        showRegistered(outcome.registration, justPaired = true)
                    }
                    is Outcome.Error -> {
                        submit.isEnabled = true
                        scanButton.isEnabled = true
                        showMessage(outcome.message, error = true)
                    }
                }
            }
        }
    }

    /** 新しいナンスで問い合わせ、署名と登録の証明を確かめる。画面の外の処理で呼ぶ。 */
    private fun verifyServer(origin: Origin, code: String): Outcome {
        val nonce = IdentityVerifier.newNonce()
        val error = when (val result = client.fetch(origin, nonce)) {
            is IdentityClient.Result.Ok -> {
                val publicKey = IdentityVerifier.verifyPairing(origin, nonce, code, result.response)
                if (publicKey != null) return Outcome.Paired(Registration(origin, publicKey))
                getString(R.string.pairing_not_this_server)
            }
            is IdentityClient.Result.Status -> when (result.code) {
                404 -> getString(R.string.pairing_not_found)
                429 -> getString(R.string.pairing_too_many)
                else -> getString(R.string.pairing_status, result.code)
            }
            IdentityClient.Result.Malformed -> getString(R.string.pairing_not_this_server)
            is IdentityClient.Result.Failed ->
                getString(if (result.tls) R.string.pairing_tls else R.string.pairing_network)
        }
        return Outcome.Error(error)
    }

    private fun showError(message: Int) = showMessage(getString(message), error = true)

    private fun showMessage(text: String, error: Boolean) {
        findViewById<TextView>(R.id.message).apply {
            this.text = text
            setTextColor(if (error) getColor(R.color.danger) else getColor(R.color.text_muted))
            visibility = View.VISIBLE
        }
    }
}
