package app.kuchiyose.outbox

/** 追加する本(サーバーの `book` の項目)。空の項目は送らない。 */
data class NewBook(
    val isbn: String = "",
    val title: String = "",
    val titleReading: String = "",
    val subtitle: String = "",
    val series: String = "",
    val volume: String = "",
    val editionName: String = "",
    val publisher: String = "",
    val releaseDate: String = "",
    val language: String = "",
    val authors: List<Author> = emptyList(),
    val ownership: TargetOwnership = TargetOwnership.OWNED,
    val formatPaper: Boolean = false,
    val formatEbook: Boolean = false,
    val isRead: Boolean = false,
    val copies: Int = 0,
    val location: String = "",
    val memo: String = "",
    val tags: List<String> = emptyList(),
) {
    data class Author(val name: String, val role: String = "")

    /** 書誌の項目(タイトル・著者など)があるか。ISBN だけの追加には入れられない。 */
    val hasBibliography: Boolean
        get() = title.isNotEmpty() || titleReading.isNotEmpty() || subtitle.isNotEmpty() || series.isNotEmpty() ||
            volume.isNotEmpty() || editionName.isNotEmpty() || publisher.isNotEmpty() || releaseDate.isNotEmpty() ||
            language.isNotEmpty() || authors.isNotEmpty()

    fun toJson(): String {
        val j = JsonText()
        fun s(key: String, v: String) {
            if (v.isNotEmpty()) j.string(key, v)
        }
        s("isbn", isbn)
        s("title", title)
        s("title_reading", titleReading)
        s("subtitle", subtitle)
        s("series", series)
        s("volume", volume)
        s("edition_name", editionName)
        s("publisher", publisher)
        s("release_date", releaseDate)
        s("language", language)
        if (authors.isNotEmpty()) {
            j.raw(
                "authors",
                authors.joinToString(",", "[", "]") { a ->
                    JsonText().string("name", a.name).also { if (a.role.isNotEmpty()) it.string("role", a.role) }.build()
                },
            )
        }
        j.string("ownership", ownership.wire)
        if (formatPaper) j.bool("format_paper", true)
        if (formatEbook) j.bool("format_ebook", true)
        if (isRead) j.bool("is_read", true)
        if (copies > 0) j.number("copies", copies.toLong())
        s("location", location)
        s("memo", memo)
        if (tags.isNotEmpty()) j.strings("tags", tags)
        return j.build()
    }

    fun summary() = AddSummary(isbn, title, volume, ownership, formatPaper, formatEbook, isRead)
}
