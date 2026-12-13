package app.kuchiyose.ui

import android.content.Context
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Path
import android.graphics.RectF
import android.graphics.Outline
import android.graphics.Typeface
import android.util.AttributeSet
import android.view.View
import android.view.ViewOutlineProvider
import app.kuchiyose.R
import app.kuchiyose.library.Cloth
import app.kuchiyose.text.Tate
import java.util.Locale

/**
 * 布装の無地の表紙(DESIGN.md の「布装の表紙」)。表紙の画像が無い本に使う。
 * 縦横 2:3、背の側(左)の角 3dp・反対側 5dp。内側に細い枠、左に背の影。
 * 題名は明朝で、日本語(かな・漢字を含む)は縦組み、そうでなければ横組み。縦組みでは 1〜2 桁の数字と
 * 「!」「?」を縦中横で立て、ほかの英数字と長音・括弧などは横に寝かせる。
 * 同じ題名を表紙の下か横に必ず文字で出すので、表紙そのものは読み上げない。
 */
class ClothCoverView @JvmOverloads constructor(context: Context, attrs: AttributeSet? = null) : View(context, attrs) {
    private var title = ""
    private var cloth = Cloth.AI

    private val density = resources.displayMetrics.density
    private val fill = Paint(Paint.ANTI_ALIAS_FLAG)
    private val frame = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = density
    }
    private val spine = Paint().apply { color = Color.argb(36, 0, 0, 0) }
    private val text = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        typeface = Typeface.create(Typeface.SERIF, 600, false)
        textLocale = Locale.JAPANESE
    }
    private val path = Path()
    private val rect = RectF()

    init {
        importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
        // 影(elevation)の形を表紙の角に合わせる。
        outlineProvider = object : ViewOutlineProvider() {
            override fun getOutline(view: View, outline: Outline) {
                outline.setRoundRect(0, 0, view.width, view.height, 5 * density)
            }
        }
        val onCloth = context.getColor(R.color.on_cloth)
        text.color = onCloth
        frame.color = Color.argb(89, Color.red(onCloth), Color.green(onCloth), Color.blue(onCloth))
    }

    fun set(bookId: String, title: String) {
        this.title = title
        cloth = Cloth.of(bookId)
        invalidate()
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val w = MeasureSpec.getSize(widthMeasureSpec)
        setMeasuredDimension(w, w * 3 / 2)
    }

    override fun onDraw(canvas: Canvas) {
        val w = width.toFloat()
        val h = height.toFloat()
        if (w <= 0f || h <= 0f) return
        val spineR = 3 * density
        val edgeR = 5 * density
        path.reset()
        rect.set(0f, 0f, w, h)
        path.addRoundRect(rect, floatArrayOf(spineR, spineR, edgeR, edgeR, edgeR, edgeR, spineR, spineR), Path.Direction.CW)
        fill.color = context.getColor(colorOf(cloth))
        canvas.save()
        canvas.clipPath(path)
        canvas.drawRect(rect, fill)
        canvas.drawRect(0f, 0f, 6 * density * (w / (120 * density)).coerceIn(0.5f, 1f), h, spine)
        canvas.restore()
        val inset = (5 * density).coerceAtMost(w * 0.05f)
        rect.set(inset, inset, w - inset, h - inset)
        canvas.drawRoundRect(rect, 2 * density, 2 * density, frame)

        // 文字の大きさは表紙の幅に合わせる(一覧の 3 列で 13sp 前後、本の画面で大きく)。
        text.textSize = (w * 0.12f).coerceIn(8 * density, 22 * density)
        if (isJapanese(title)) drawVertical(canvas, w, h) else drawHorizontal(canvas, w, h)
    }

    /** 縦組み。右の列から左へ、上から下へ。入りきらない分は省く。 */
    private fun drawVertical(canvas: Canvas, w: Float, h: Float) {
        val size = text.textSize
        val step = size * 1.12f // 字の送り(字間 0.12em)
        val colStep = size * 1.5f // 行の送り(行の高さ 1.5)
        val top = h * 0.12f
        val bottom = h * 0.88f
        val right = w * 0.92f
        val left = w * 0.08f
        var x = right - size / 2 // 今の列の中心
        var y = top
        fun newColumn(): Boolean {
            x -= colStep
            y = top
            return x - size / 2 >= left
        }
        for (cell in cells(title)) {
            if (y + step > bottom && !newColumn()) return
            when (cell) {
                is Cell.Upright -> drawCentered(canvas, cell.text, x, y + step / 2, rotate = false, squeeze = true)
                is Cell.Sideways -> drawCentered(canvas, cell.text, x, y + step / 2, rotate = true, squeeze = false)
                is Cell.Comma -> {
                    // 句読点は字の枠の右上に寄せる。
                    val m = text.measureText(cell.text)
                    canvas.drawText(cell.text, x + size * 0.5f - m, y + size * 0.6f, text)
                }
                Cell.Space -> Unit
            }
            y += step
        }
    }

    private fun drawCentered(canvas: Canvas, s: String, cx: Float, cy: Float, rotate: Boolean, squeeze: Boolean) {
        val fm = text.fontMetrics
        val m = text.measureText(s)
        canvas.save()
        canvas.translate(cx, cy)
        if (rotate) canvas.rotate(90f)
        // 縦中横の 2 字は、1 字分の幅に収まるよう横だけ縮める。
        if (squeeze && m > text.textSize) canvas.scale(text.textSize / m, 1f)
        canvas.drawText(s, -m / 2, -(fm.ascent + fm.descent) / 2, text)
        canvas.restore()
    }

    /** 横組み(洋書など)。幅で折り返し、入りきらない行は省く。 */
    private fun drawHorizontal(canvas: Canvas, w: Float, h: Float) {
        val left = w * 0.14f
        val maxW = w * 0.74f
        val line = text.textSize * 1.4f
        var y = h * 0.16f + text.textSize
        var start = 0
        while (start < title.length && y <= h * 0.86f) {
            val n = text.breakText(title, start, title.length, true, maxW, null).coerceAtLeast(1)
            canvas.drawText(title, start, start + n, left, y, text)
            start += n
            y += line
        }
    }

    private sealed interface Cell {
        class Upright(val text: String) : Cell
        class Sideways(val text: String) : Cell
        class Comma(val text: String) : Cell
        object Space : Cell
    }

    /** 題名を縦組みの字の枠に分ける。 */
    private fun cells(s: String): List<Cell> = buildList {
        for (run in Tate.runs(s)) {
            if (run.up) {
                add(Cell.Upright(run.text))
                continue
            }
            var i = 0
            val t = run.text
            while (i < t.length) {
                val cp = t.codePointAt(i)
                val ch = String(Character.toChars(cp))
                i += Character.charCount(cp)
                add(
                    when {
                        cp == ' '.code -> Cell.Space
                        cp in COMMAS -> Cell.Comma(ch)
                        cp < 0x2E80 || cp in SIDEWAYS -> Cell.Sideways(ch)
                        else -> Cell.Upright(ch)
                    },
                )
            }
        }
    }

    companion object {
        // 縦組みで右上に寄せる句読点。
        private val COMMAS = setOf('、'.code, '。'.code, '，'.code, '．'.code)

        // 縦組みで横に寝かせる記号(長音・波線・括弧・ダッシュ・三点リーダー)。
        private val SIDEWAYS = "ー〜～…‥―－「」『』（）【】〈〉《》〔〕［］｛｝＜＞".map { it.code }.toSet()

        /** かな・漢字を含めば日本語として縦組みにする(写しは言語を持たないため、字で見分ける)。 */
        fun isJapanese(s: String): Boolean = s.any { it in '぀'..'ヿ' || it in '㐀'..'鿿' || it in '豈'..'﫿' }

        fun colorOf(c: Cloth): Int = when (c) {
            Cloth.AI -> R.color.cloth_ai
            Cloth.SHU -> R.color.cloth_shu
            Cloth.CHA -> R.color.cloth_cha
            Cloth.MOE -> R.color.cloth_moe
            Cloth.KIN -> R.color.cloth_kin
        }
    }
}
