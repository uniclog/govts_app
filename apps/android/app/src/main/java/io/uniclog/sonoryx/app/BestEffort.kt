package io.uniclog.sonoryx.app

import android.util.Log
import kotlinx.coroutines.CancellationException

/** Report failures without logging message contents, passwords or server addresses. */
internal inline fun bestEffort(operation: String, block: () -> Unit) {
    try {
        block()
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        Log.w("Sonoryx", "$operation failed: ${e.javaClass.simpleName}")
    }
}
