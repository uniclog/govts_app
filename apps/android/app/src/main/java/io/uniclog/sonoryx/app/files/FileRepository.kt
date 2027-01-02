package io.uniclog.sonoryx.app.files

import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.graphics.BitmapFactory
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.MediaStore
import android.provider.OpenableColumns
import android.util.Log
import android.util.LruCache
import android.webkit.MimeTypeMap
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.core.content.FileProvider
import io.uniclog.sonoryx.Client
import io.uniclog.sonoryx.app.bestEffort
import io.uniclog.sonoryx.app.chat.ChatTarget
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.serializer
import kotlinx.serialization.json.Json
import java.io.File

/**
 * Attachments on top of the SDK file queue.
 *
 * The queue itself (resume after reconnects, hashes, retries) lives in the
 * SDK; this class feeds it from content:// URIs, keeps attachment metadata
 * and image previews for the chat, and copies finished downloads into the
 * public Downloads folder.
 */
class FileRepository(
    private val context: Context,
    private val client: Client,
    private val scope: CoroutineScope,
) {
    private val json = Json { ignoreUnknownKeys = true; coerceInputValues = true }

    private val _tasks = MutableStateFlow<List<FileTask>>(emptyList())
    /** Uploads and downloads of this server and account. */
    val tasks: StateFlow<List<FileTask>> = _tasks.asStateFlow()

    private val _metadata = MutableStateFlow<Map<String, Attachment>>(emptyMap())
    /** Attachment metadata by ID, filled on demand by [need]. */
    val metadata: StateFlow<Map<String, Attachment>> = _metadata.asStateFlow()

    private val _exported = MutableStateFlow<Map<String, Uri>>(emptyMap())
    /** Finished downloads by task ID: where they can be opened from. */
    val exported: StateFlow<Map<String, Uri>> = _exported.asStateFlow()

    private val wanted = LinkedHashSet<String>()
    private val asked = HashSet<String>()
    private val metaLock = Mutex()
    private var metaJob: kotlinx.coroutines.Job? = null

    private val previews = LruCache<String, ImageBitmap>(48)
    private val previewLock = Mutex()

    /** Listener.onFilesChanged: arrives on an SDK thread. */
    fun onTasks(tasksJSON: String) {
        val list = runCatching { json.decodeFromString(ListSerializer(FileTask.serializer()), tasksJSON) }
            .onFailure { Log.w(TAG, "tasks: ${it.message}") }.getOrNull() ?: return
        val before = _tasks.value.associateBy { it.id }
        _tasks.value = list
        list.filter { it.direction == "download" && it.state == "done" && before[it.id]?.state != "done" && it.id !in _exported.value }
            .forEach { export(it) }
    }

    /** Reads the queue now (after a reconnect or on first use). */
    fun refresh() = onTasks(client.files())

    /** Asks for metadata of attachments not yet known, a few at a time. */
    fun need(ids: Collection<String>) {
        synchronized(wanted) {
            val fresh = ids.filter { it !in asked && it !in _metadata.value }
            if (fresh.isEmpty()) return
            wanted += fresh
        }
        if (metaJob?.isActive == true) return
        metaJob = scope.launch {
            delay(60) // gather the IDs of one screen into one request
            metaLock.withLock {
                while (true) {
                    val batch = synchronized(wanted) { wanted.take(64).also { wanted.removeAll(it.toSet()); asked += it } }
                    if (batch.isEmpty()) break
                    runCatching {
                        val ids = json.encodeToString(ListSerializer(String.serializer()), batch)
                        val text = withContext(Dispatchers.IO) { client.fileMetadata(ids) }
                        json.decodeFromString(ListSerializer(Attachment.serializer()), text)
                    }.onSuccess { list ->
                        _metadata.update { map -> map + list.associateBy { it.id } }
                    }.onFailure {
                        Log.w(TAG, "metadata: ${it.message}")
                        // Try again next time the message comes on screen.
                        synchronized(wanted) { asked.removeAll(batch.toSet()) }
                    }
                }
            }
        }
    }

    /** The server's small preview of an image attachment, cached. */
    suspend fun preview(id: String): ImageBitmap? {
        previews.get(id)?.let { return it }
        return previewLock.withLock {
            previews.get(id) ?: withContext(Dispatchers.IO) {
                runCatching { decode(client.filePreview(id), 640) }.getOrNull()
            }?.also { previews.put(id, it) }
        }
    }

    /** The full image, checked against its hash; not cached (up to 32 MiB). */
    suspend fun image(id: String): ImageBitmap? = withContext(Dispatchers.IO) {
        runCatching { decode(client.fileImage(id), 4096) }.onFailure { Log.w(TAG, "image: ${it.message}") }.getOrNull()
    }

    /**
     * Queues a picked file for [target]. The bytes go to the SDK in pieces,
     * so a content:// URI without a file path works too. Returns the task;
     * it becomes "ready" once the server has the whole file.
     */
    suspend fun upload(target: ChatTarget, uri: Uri): FileTask = withContext(Dispatchers.IO) {
        val name = displayName(uri)
        val stage = client.beginUpload()
        try {
            context.contentResolver.openInputStream(uri).use { input ->
                requireNotNull(input) { "cannot open $name" }
                val buffer = ByteArray(CHUNK)
                var offset = 0L
                while (true) {
                    val read = input.read(buffer)
                    if (read < 0) break
                    if (read == 0) continue
                    client.writeUpload(stage, offset, if (read == buffer.size) buffer else buffer.copyOf(read))
                    offset += read
                }
            }
            val task = json.decodeFromString(FileTask.serializer(), client.finishUpload(stage, target.kind, target.id, name))
            _tasks.update { list -> list.filterNot { it.id == task.id } + task }
            task
        } catch (e: Exception) {
            bestEffort("Cancel upload") { client.cancelUpload(stage) }
            throw e
        }
    }

    /** Queues an attachment for saving; when done it is copied to Downloads. */
    suspend fun download(attachment: Attachment): FileTask = withContext(Dispatchers.IO) {
        val dir = context.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS) ?: File(context.filesDir, "downloads")
        dir.mkdirs()
        val file = unique(dir, attachment.name.ifBlank { "file-${attachment.id}" })
        val task = json.decodeFromString(FileTask.serializer(), client.downloadFile(attachment.id, file.absolutePath))
        _tasks.update { list -> list.filterNot { it.id == task.id } + task }
        task
    }

    /** pause, resume, cancel or remove. */
    suspend fun control(taskId: String, action: String) = withContext(Dispatchers.IO) {
        client.controlFile(taskId, action)
        refresh()
    }

    /** Opens a finished download in another app. */
    fun open(task: FileTask): Boolean {
        val uri = _exported.value[task.id] ?: File(task.path).takeIf { it.exists() }?.let {
            FileProvider.getUriForFile(context, "${context.packageName}.files", it)
        } ?: return false
        val intent = Intent(Intent.ACTION_VIEW).setDataAndType(uri, mimeOf(task.name))
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
        return runCatching { context.startActivity(Intent.createChooser(intent, null).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }.isSuccess
    }

    /** The newest download of an attachment, if any. */
    fun downloadOf(attachmentId: String, tasks: List<FileTask>): FileTask? =
        tasks.lastOrNull { it.direction == "download" && it.attachmentId == attachmentId && it.state != "cancelled" }

    /** A copy in the public Downloads folder (Android 10+), so file managers find it. */
    private fun export(task: FileTask) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q) return
        scope.launch(Dispatchers.IO) {
            runCatching {
                val source = File(task.path)
                if (!source.exists()) return@runCatching
                val values = ContentValues().apply {
                    put(MediaStore.Downloads.DISPLAY_NAME, task.name.ifBlank { source.name })
                    put(MediaStore.Downloads.MIME_TYPE, mimeOf(task.name))
                    put(MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS + "/Sonoryx")
                    put(MediaStore.Downloads.IS_PENDING, 1)
                }
                val resolver = context.contentResolver
                val uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values) ?: return@runCatching
                resolver.openOutputStream(uri).use { out -> source.inputStream().use { it.copyTo(requireNotNull(out)) } }
                resolver.update(uri, ContentValues().apply { put(MediaStore.Downloads.IS_PENDING, 0) }, null, null)
                source.delete()
                _exported.update { it + (task.id to uri) }
            }.onFailure { Log.w(TAG, "export ${task.name}: ${it.message}") }
        }
    }

    private fun displayName(uri: Uri): String {
        context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
            if (c.moveToFirst()) c.getString(0)?.takeIf { it.isNotBlank() }?.let { return it }
        }
        return uri.lastPathSegment?.substringAfterLast('/')?.ifBlank { null } ?: "file"
    }

    private fun unique(dir: File, name: String): File {
        val clean = name.replace(Regex("""[\\/:*?"<>|\u0000-\u001f]"""), "_").take(120)
        var file = File(dir, clean)
        val base = clean.substringBeforeLast('.', clean)
        val ext = clean.substringAfterLast('.', "").let { if (it.isEmpty() || it == clean) "" else ".$it" }
        var n = 1
        while (file.exists()) file = File(dir, "$base ($n)$ext").also { n++ }
        return file
    }

    private fun decode(bytes: ByteArray, maxSide: Int): ImageBitmap? {
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
        var sample = 1
        while (bounds.outWidth / sample > maxSide || bounds.outHeight / sample > maxSide) sample *= 2
        val options = BitmapFactory.Options().apply { inSampleSize = sample }
        return BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options)?.asImageBitmap()
    }

    private fun mimeOf(name: String): String =
        MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substringAfterLast('.', "").lowercase()) ?: "application/octet-stream"

    private companion object {
        const val TAG = "FileRepository"
        const val CHUNK = 256 * 1024
    }
}
