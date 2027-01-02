package io.uniclog.sonoryx.app.voice

import android.content.Context
import android.media.AudioDeviceCallback
import android.media.AudioDeviceInfo
import android.media.AudioManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import androidx.core.content.edit
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

/** Where call audio goes. */
enum class OutputKind { SPEAKER, EARPIECE, BLUETOOTH, WIRED }

/** One output the user can pick; [name] is the device's own name (Bluetooth). */
data class AudioOutput(val kind: OutputKind, val available: Boolean, val name: String = "")

/**
 * Picks the communication device for the call.
 *
 * The user's choice between loudspeaker and earpiece is remembered. A headset
 * (Bluetooth or wired) takes over as soon as it connects, and when it goes
 * away the remembered choice comes back.
 */
class AudioRouter(context: Context) {
    private val audio = context.getSystemService(AudioManager::class.java)
    private val prefs = context.getSharedPreferences("audio", Context.MODE_PRIVATE)
    private val main = Handler(Looper.getMainLooper())

    private var preferred: OutputKind =
        runCatching { OutputKind.valueOf(prefs.getString(KEY, null) ?: "") }.getOrDefault(OutputKind.SPEAKER)
    private var active = false

    private val _selected = MutableStateFlow(preferred)
    /** The output in use (or to be used when a call starts). */
    val selected: StateFlow<OutputKind> = _selected.asStateFlow()

    private val _outputs = MutableStateFlow(scan())
    /** All outputs with whether each one is present now. */
    val outputs: StateFlow<List<AudioOutput>> = _outputs.asStateFlow()

    init {
        audio.registerAudioDeviceCallback(object : AudioDeviceCallback() {
            override fun onAudioDevicesAdded(added: Array<out AudioDeviceInfo>) {
                val headset = added.mapNotNull { kindOf(it) }.firstOrNull { it == OutputKind.BLUETOOTH || it == OutputKind.WIRED }
                refresh(headset)
            }

            override fun onAudioDevicesRemoved(removed: Array<out AudioDeviceInfo>) = refresh(null)
        }, main)
        // A headset already plugged in wins over the remembered choice.
        _outputs.value.firstOrNull { it.available && (it.kind == OutputKind.BLUETOOTH || it.kind == OutputKind.WIRED) }
            ?.let { _selected.value = it.kind }
    }

    /** The user picked an output. */
    fun select(kind: OutputKind) {
        if (_outputs.value.none { it.kind == kind && it.available }) return
        if (kind == OutputKind.SPEAKER || kind == OutputKind.EARPIECE) {
            preferred = kind
            prefs.edit { putString(KEY, kind.name) }
        }
        _selected.value = kind
        apply()
    }

    /** The call started: route audio to the selected output. */
    fun start() {
        active = true
        apply()
    }

    /** The call ended: give routing back to the system. */
    fun stop() {
        active = false
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            audio.clearCommunicationDevice()
        } else {
            @Suppress("DEPRECATION")
            run {
                audio.isSpeakerphoneOn = false
                if (audio.isBluetoothScoOn) { audio.stopBluetoothSco(); audio.isBluetoothScoOn = false }
            }
        }
    }

    private fun refresh(connected: OutputKind?) {
        _outputs.value = scan()
        val present = _outputs.value.filter { it.available }.map { it.kind }
        when {
            connected != null && connected in present -> _selected.value = connected
            _selected.value !in present -> _selected.value = if (preferred in present) preferred else present.firstOrNull() ?: OutputKind.SPEAKER
        }
        apply()
    }

    private fun apply() {
        if (!active) return
        val kind = _selected.value
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            val device = audio.availableCommunicationDevices.firstOrNull { kindOf(it) == kind } ?: return
            audio.setCommunicationDevice(device)
        } else {
            @Suppress("DEPRECATION")
            run {
                val bluetooth = kind == OutputKind.BLUETOOTH
                if (bluetooth && !audio.isBluetoothScoOn) { audio.startBluetoothSco(); audio.isBluetoothScoOn = true }
                if (!bluetooth && audio.isBluetoothScoOn) { audio.stopBluetoothSco(); audio.isBluetoothScoOn = false }
                audio.isSpeakerphoneOn = kind == OutputKind.SPEAKER
            }
        }
    }

    private fun scan(): List<AudioOutput> {
        val devices = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            audio.availableCommunicationDevices
        } else {
            audio.getDevices(AudioManager.GET_DEVICES_OUTPUTS).toList()
        }
        fun find(kind: OutputKind) = devices.firstOrNull { kindOf(it) == kind }
        return OutputKind.entries.mapNotNull { kind ->
            val device = find(kind)
            // A tablet has no earpiece: leave it out rather than show it greyed.
            if (kind == OutputKind.EARPIECE && device == null) return@mapNotNull null
            AudioOutput(kind, available = device != null || kind == OutputKind.SPEAKER, name = device?.productName?.toString().orEmpty())
        }
    }

    private fun kindOf(device: AudioDeviceInfo): OutputKind? = when (device.type) {
        AudioDeviceInfo.TYPE_BUILTIN_SPEAKER -> OutputKind.SPEAKER
        AudioDeviceInfo.TYPE_BUILTIN_EARPIECE -> OutputKind.EARPIECE
        AudioDeviceInfo.TYPE_BLUETOOTH_SCO, AudioDeviceInfo.TYPE_BLE_HEADSET -> OutputKind.BLUETOOTH
        AudioDeviceInfo.TYPE_WIRED_HEADSET, AudioDeviceInfo.TYPE_WIRED_HEADPHONES, AudioDeviceInfo.TYPE_USB_HEADSET -> OutputKind.WIRED
        else -> null
    }

    private companion object {
        const val KEY = "output"
    }
}
