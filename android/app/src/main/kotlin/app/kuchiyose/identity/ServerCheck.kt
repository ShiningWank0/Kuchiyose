package app.kuchiyose.identity

/** 連携した後の、サーバーの確かめ(§19.6)。 */
object ServerCheck {
    enum class Result { OK, CHANGED, UNREACHABLE }

    /** 新しいナンスで問い合わせ、保存した公開鍵で署名を確かめる。画面の外の処理で呼ぶ。 */
    fun check(client: IdentityClient, registration: Registration): Result {
        val nonce = IdentityVerifier.newNonce()
        return when (val result = client.fetch(registration.origin, nonce)) {
            is IdentityClient.Result.Ok ->
                if (IdentityVerifier.verifyRegistered(registration.origin, nonce, registration.publicKey, result.response)) {
                    Result.OK
                } else {
                    Result.CHANGED
                }
            // 確かめの道がない・形が違うものは、連携したサーバーではない。
            is IdentityClient.Result.Status -> if (result.code == 404) Result.CHANGED else Result.UNREACHABLE
            IdentityClient.Result.Malformed -> Result.CHANGED
            is IdentityClient.Result.Failed -> Result.UNREACHABLE
        }
    }
}
