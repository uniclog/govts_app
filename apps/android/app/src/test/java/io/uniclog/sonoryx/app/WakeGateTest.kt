package io.uniclog.sonoryx.app

import io.uniclog.sonoryx.app.voice.WakeGate
import io.uniclog.sonoryx.app.voice.attentionLockSeconds
import io.uniclog.sonoryx.app.voice.wakeClock
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class WakeGateTest {
    @Test
    fun twoFreeThenLadder() {
        val gate = WakeGate()
        var now = 1_000_000L
        assertNull(gate.decide(now)); gate.sent(now)
        assertNull(gate.decide(now)); gate.sent(now)
        assertEquals(10L, gate.decide(now))
        now += 11_000
        assertNull(gate.decide(now))
    }

    @Test
    fun serverLockWins() {
        val gate = WakeGate()
        val now = 5_000L
        assertNull(gate.decide(now))
        assertEquals(45L, gate.rejected(now, 45))
        assertEquals(now + 45_000, gate.until)
    }

    @Test
    fun lockText() {
        assertEquals(30L, attentionLockSeconds("attention-locked: retry in 30s"))
        assertEquals(10L, attentionLockSeconds("attention-locked"))
        assertNull(attentionLockSeconds("other"))
        assertEquals("1:05", wakeClock(65))
    }
}
