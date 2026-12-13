package app.kuchiyose.api

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 答えの番号と種類の判定を確かめる。JSON の `user` を読む部分は端末の org.json を使うので、
 * 端末なしの単体テストでは動かせない(所有者が実機で確かめる手順に入れた)。
 */
class SessionTest {
    @Test
    fun acceptsOnly200Json() {
        assertTrue(Session.isJsonOk(200, "application/json; charset=utf-8"))
        assertTrue(Session.isJsonOk(200, "Application/JSON"))
    }

    @Test
    fun rejectsRedirectsErrorsAndHtml() {
        // 認証の画面への転送・断られた答え・認証の画面の HTML・種類のないもの。
        assertFalse(Session.isJsonOk(302, "application/json"))
        assertFalse(Session.isJsonOk(401, "application/json"))
        assertFalse(Session.isJsonOk(403, "application/json"))
        assertFalse(Session.isJsonOk(200, "text/html; charset=utf-8"))
        assertFalse(Session.isJsonOk(200, null))
        assertFalse(Session.isJsonOk(200, "application/jsonp"))
    }
}
