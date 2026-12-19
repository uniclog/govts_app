package io.uniclog.sonoryx.app.voice

import android.annotation.SuppressLint
import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioRecord
import android.media.AudioTrack
import android.media.MediaRecorder
import io.uniclog.sonoryx.AudioDevice
import io.uniclog.sonoryx.Sonoryx

/**
 * Microphone and speaker for the SDK on AudioRecord / AudioTrack.
 *
 * Format is fixed by the SDK: PCM 16-bit little-endian, mono, 48 kHz, 20 ms
 * frames (960 samples, 1920 bytes). readFrame / writeFrame run on SDK threads
 * 50 times a second and must never wait for the main thread.
 */
class AndroidAudioDevice : AudioDevice {
    private val rate = Sonoryx.SampleRate.toInt()
    private val frameBytes = Sonoryx.FrameBytes.toInt()

    @Volatile private var record: AudioRecord? = null
    private val reading = Any() // release() must not overlap read() on another thread
    @Volatile private var track: AudioTrack? = null
    private val writing = Any()

    @SuppressLint("MissingPermission") // RECORD_AUDIO is requested before connecting
    override fun startCapture() {
        val min = AudioRecord.getMinBufferSize(rate, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT)
        val r = AudioRecord(
            MediaRecorder.AudioSource.VOICE_COMMUNICATION, // system echo cancellation
            rate, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT,
            maxOf(min, frameBytes * 4),
        )
        if (r.state != AudioRecord.STATE_INITIALIZED) {
            r.release()
            throw IllegalStateException("microphone unavailable")
        }
        r.startRecording()
        record = r
    }

    override fun readFrame(): ByteArray {
        val frame = ByteArray(frameBytes)
        var read = 0
        synchronized(reading) {
            while (read < frameBytes) {
                val r = record ?: throw IllegalStateException("capture stopped")
                val n = r.read(frame, read, frameBytes - read) // blocks until data arrives
                if (n <= 0) throw IllegalStateException("capture stopped: $n")
                read += n
            }
        }
        return frame
    }

    override fun stopCapture() {
        val r = record ?: return
        record = null
        r.stop() // wakes a pending read()
        synchronized(reading) { r.release() }
    }

    override fun startPlayback() {
        val min = AudioTrack.getMinBufferSize(rate, AudioFormat.CHANNEL_OUT_MONO, AudioFormat.ENCODING_PCM_16BIT)
        val t = AudioTrack.Builder()
            .setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_VOICE_COMMUNICATION)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                    .build()
            )
            .setAudioFormat(
                AudioFormat.Builder()
                    .setEncoding(AudioFormat.ENCODING_PCM_16BIT)
                    .setSampleRate(rate)
                    .setChannelMask(AudioFormat.CHANNEL_OUT_MONO)
                    .build()
            )
            .setBufferSizeInBytes(maxOf(min, frameBytes * 4))
            .setTransferMode(AudioTrack.MODE_STREAM)
            .setPerformanceMode(AudioTrack.PERFORMANCE_MODE_LOW_LATENCY)
            .build()
        t.play()
        track = t
    }

    override fun writeFrame(pcm: ByteArray) {
        synchronized(writing) {
            val t = track ?: throw IllegalStateException("playback stopped")
            t.write(pcm, 0, pcm.size, AudioTrack.WRITE_BLOCKING)
        }
    }

    override fun setDeafened(deafened: Boolean) {
        // Drop what is queued so the sound stops at once.
        if (deafened) track?.let { it.pause(); it.flush(); it.play() }
    }

    override fun stopPlayback() {
        val t = track ?: return
        track = null
        t.pause(); t.flush() // wakes a pending write()
        synchronized(writing) { t.release() }
    }
}
