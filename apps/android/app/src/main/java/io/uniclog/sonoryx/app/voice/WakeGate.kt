package io.uniclog.sonoryx.app.voice

/**
 * Client-side limit for "wake", mirroring the server (apps/server hub.go) like
 * apps/desktop/frontend/src/features/participants/wakeLimit.ts: two free wakes
 * per burst, then growing pauses. A burst with no lock clears after quiet time.
 */
class WakeGate {
    private var used = 0
    private var pending = 0
    private var step = 0
    var until = 0L
        private set
    private var at = 0L

    /** null: send now. A number: paused, seconds to wait; do not send. */
    @Synchronized
    fun decide(now: Long): Long? {
        relax(now)
        if (until > now) return hold(now, 0)
        if (used + pending >= FREE_SENDS) return hold(now, 0)
        pending += 1
        at = now
        return null
    }

    @Synchronized
    fun sent(now: Long) {
        pending = maxOf(0, pending - 1)
        if (until > now) return
        used += 1
    }

    @Synchronized
    fun rejected(now: Long, seconds: Long): Long {
        pending = maxOf(0, pending - 1)
        return hold(now, seconds)
    }

    @Synchronized
    fun failed() {
        pending = maxOf(0, pending - 1)
    }

    @Synchronized
    fun reset() {
        used = 0; pending = 0; step = 0; until = 0; at = 0
    }

    private fun hold(now: Long, seconds: Long): Long {
        val rung = LADDER[step.coerceIn(0, LADDER.lastIndex)]
        val hold = maxOf(rung, seconds)
        until = now + hold * 1000
        step = minOf(step + 1, LADDER.lastIndex)
        used = FREE_SENDS
        pending = 0
        at = now
        return hold
    }

    private fun relax(now: Long) {
        if (until != 0L) {
            if (until > now) return
            used = 0; pending = 0; step = 0; until = 0
            return
        }
        if (used == 0 || pending > 0) return
        val idle = if (used >= FREE_SENDS) LADDER[0] * 1000 else BURST_IDLE_MS
        if (now - at >= idle) {
            used = 0
            step = 0
        }
    }

    private companion object {
        val LADDER = longArrayOf(10, 30, 60, 120, 300, 600)
        const val FREE_SENDS = 2
        const val BURST_IDLE_MS = 2 * 60 * 1000L
    }
}

/** The server's refusal text: "attention-locked…" with the lock in seconds, if any. */
fun attentionLockSeconds(message: String?): Long? {
    if (message == null || !message.contains("attention-locked")) return null
    return Regex("(\\d+)").find(message.substringAfter("attention-locked"))?.value?.toLongOrNull() ?: 10
}

fun wakeClock(seconds: Long): String {
    val safe = maxOf(0, seconds)
    return "%d:%02d".format(safe / 60, safe % 60)
}
