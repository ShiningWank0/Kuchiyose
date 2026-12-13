package app.kuchiyose

import android.app.AlertDialog
import android.content.Intent
import android.os.Bundle
import android.view.View
import android.view.WindowInsets
import android.widget.Button
import android.widget.EditText
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import app.kuchiyose.identity.IdentityClient
import app.kuchiyose.identity.IdentityVerifier
import app.kuchiyose.identity.Origin
import app.kuchiyose.identity.OriginException
import app.kuchiyose.identity.PairingCode
import app.kuchiyose.identity.PairingCodeException
import app.kuchiyose.identity.PairingQr
import app.kuchiyose.identity.Registration
import app.kuchiyose.identity.ServerStore
import java.util.Locale
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 最初の画面。サーバーを登録していなければ登録の画面を、登録していれば登録したサーバーを出す。
 * 登録は、QR コードを読むか、アドレスと登録コードを手で入れ、サーバーの確かめが通ったときだけ保存する。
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
            mainExecutor.execute {
                if (isDestroyed) return@execute
                when (outcome) {
                    is Outcome.Paired -> {
                        store.save(outcome.registration)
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
