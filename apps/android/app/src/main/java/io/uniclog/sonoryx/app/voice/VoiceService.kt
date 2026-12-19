package io.uniclog.sonoryx.app.voice

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.SonoryxApp
import io.uniclog.sonoryx.app.ui.MainActivity
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch

/**
 * Keeps the voice session alive while the app is in the background: a
 * foreground service of type microphone with an ongoing notification. It stops
 * itself when the client disconnects.
 */
class VoiceService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
    private var started = false

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val voice = (application as SonoryxApp).voice
        when (intent?.action) {
            ACTION_SHARE -> sharing = true
            ACTION_UNSHARE -> sharing = false
        }
        if (started) {
            // Same service, new types: add or drop mediaProjection for a screen.
            runCatching { ServiceCompat.startForeground(this, NOTIFICATION_ID, notification(voice.state.value), types(voice)) }
                .onFailure { Log.w(TAG, "service types refused: ${it.message}") }
            projection.value = sharing && started
            return START_NOT_STICKY
        }
        createChannel()
        try {
            ServiceCompat.startForeground(this, NOTIFICATION_ID, notification(voice.state.value), types(voice))
        } catch (e: Exception) {
            // Android 12+ refuses when the app is not in the foreground, and 14+
            // when RECORD_AUDIO is missing. The session goes on without the service.
            Log.w(TAG, "foreground service refused: ${e.message}")
            stopSelf()
            return START_NOT_STICKY
        }
        started = true
        projection.value = sharing
        scope.launch {
            voice.state.collect { state ->
                if (state.status == Status.DISCONNECTED) {
                    stopSelf()
                } else {
                    getSystemService(NotificationManager::class.java)
                        .notify(NOTIFICATION_ID, notification(state))
                }
            }
        }
        return START_NOT_STICKY
    }

    override fun onDestroy() {
        projection.value = false
        scope.cancel()
        super.onDestroy()
    }

    private fun types(voice: VoiceRepository): Int {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return 0
        var types = 0
        if (voice.hasMicrophonePermission) types = types or ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE
        if (sharing) types = types or ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION
        return if (types == 0) ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE else types
    }

    private fun notification(state: State) = NotificationCompat.Builder(this, CHANNEL_ID)
        .setSmallIcon(R.drawable.ic_notification)
        .setContentTitle(getString(R.string.notification_title))
        .setContentText(getString(R.string.notification_text, describe(state)))
        .setOngoing(true)
        .setOnlyAlertOnce(true)
        .setSilent(true)
        .setCategory(NotificationCompat.CATEGORY_CALL)
        .setContentIntent(
            PendingIntent.getActivity(
                this, 0,
                Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
            )
        )
        .build()

    private fun describe(state: State): String {
        val channel = state.channels.firstOrNull { it.id == state.channelId }?.name.orEmpty()
        val server = state.server?.name.orEmpty()
        return listOf(server, channel).filter { it.isNotEmpty() }.joinToString(" · ")
            .ifEmpty { getString(R.string.status_connecting) }
    }

    private fun createChannel() {
        val channel = NotificationChannel(
            CHANNEL_ID, getString(R.string.notification_channel), NotificationManager.IMPORTANCE_LOW,
        )
        getSystemService(NotificationManager::class.java).createNotificationChannel(channel)
    }

    companion object {
        private const val TAG = "VoiceService"
        private const val CHANNEL_ID = "voice"
        private const val NOTIFICATION_ID = 1
        private const val ACTION_SHARE = "share"
        private const val ACTION_UNSHARE = "unshare"

        @Volatile private var sharing = false

        /** True once the service runs with the mediaProjection type: screen capture may start. */
        val projection = kotlinx.coroutines.flow.MutableStateFlow(false)

        fun share(context: Context, on: Boolean) {
            if (!on) projection.value = false
            try {
                ContextCompat.startForegroundService(context, Intent(context, VoiceService::class.java).setAction(if (on) ACTION_SHARE else ACTION_UNSHARE))
            } catch (e: Exception) {
                Log.w(TAG, "cannot change voice service: ${e.message}")
            }
        }

        fun start(context: Context) {
            try {
                ContextCompat.startForegroundService(context, Intent(context, VoiceService::class.java))
            } catch (e: Exception) {
                Log.w(TAG, "cannot start voice service: ${e.message}")
            }
        }
    }
}
