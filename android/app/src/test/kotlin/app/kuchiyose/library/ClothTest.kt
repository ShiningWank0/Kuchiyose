package app.kuchiyose.library

import org.junit.Assert.assertEquals
import org.junit.Test

/** サーバーの clothOf と同じ色になること。値は Go の hash/fnv(New32a)で計算したもの。 */
class ClothTest {
    @Test
    fun sameColorAsTheServer() {
        for ((id, want) in listOf(
            "" to Cloth.SHU, // 2166136261
            "a" to Cloth.AI, // 3826002220
            "0b8f8a0e-1c2d-4e5f-8a9b-0c1d2e3f4a5b" to Cloth.SHU, // 3512584951
            "9c1e5d2a-7b3f-4c6d-9e8f-1a2b3c4d5e6f" to Cloth.MOE, // 3319000598
            "11111111-2222-3333-4444-555555555555" to Cloth.KIN, // 2418761689
            "ffffffff-ffff-ffff-ffff-ffffffffffff" to Cloth.MOE, // 654879633
        )) {
            assertEquals(id, want, Cloth.of(id))
        }
    }
}
