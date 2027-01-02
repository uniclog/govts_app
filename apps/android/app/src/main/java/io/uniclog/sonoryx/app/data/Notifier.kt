package io.uniclog.sonoryx.app.data

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ProcessLifecycleOwner
import io.uniclog.sonoryx.app.bestEffort
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.ui.MainActivity

/** Message and presence notifications, shown only while the app is not on screen. */
class Notifier(private val context: Context) {
    init {
        val manager = context.getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(
            NotificationChannel(MESSAGES, context.getString(R.string.notify_channel_messages), NotificationManager.IMPORTANCE_HIGH)
        )
        manager.createNotificationChannel(
            NotificationChannel(PRESENCE, context.getString(R.string.notify_channel_presence), NotificationManager.IMPORTANCE_DEFAULT)
        )
    }

    val inForeground: Boolean
        get() = ProcessLifecycleOwner.get().lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)

    fun message(tag: String, title: String, text: String) = show(MESSAGES, tag, title, text)

    fun presence(tag: String, title: String, text: String) = show(PRESENCE, tag, title, text)

    private fun show(channel: String, tag: String, title: String, text: String) {
        if (inForeground) return
        if (ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED &&
            android.os.Build.VERSION.SDK_INT >= android.os.Build.VERSION_CODES.TIRAMISU
        ) return
        val open = PendingIntent.getActivity(
            context, tag.hashCode(),
            Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val notification = NotificationCompat.Builder(context, channel)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(title)
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setAutoCancel(true)
            .setContentIntent(open)
            .setCategory(if (channel == MESSAGES) NotificationCompat.CATEGORY_MESSAGE else NotificationCompat.CATEGORY_SOCIAL)
            .build()
        bestEffort("Show notification") { NotificationManagerCompat.from(context).notify(tag, 0, notification) }
    }

    fun clear(tag: String) {
        NotificationManagerCompat.from(context).cancel(tag, 0)
    }

    private companion object {
        const val MESSAGES = "messages"
        const val PRESENCE = "presence"
    }
}
