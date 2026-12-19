package io.uniclog.sonoryx.app

import io.uniclog.sonoryx.app.chat.ChatPage
import io.uniclog.sonoryx.app.chat.ChatRequest
import io.uniclog.sonoryx.app.chat.ChatTarget
import io.uniclog.sonoryx.app.chat.idLess
import io.uniclog.sonoryx.app.chat.maxId
import io.uniclog.sonoryx.app.files.Attachment
import io.uniclog.sonoryx.app.files.FileTask
import io.uniclog.sonoryx.app.files.formatBytes
import io.uniclog.sonoryx.app.voice.State
import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Locale

class ModelsTest {
    private val json = Json { ignoreUnknownKeys = true; coerceInputValues = true; explicitNulls = false }

    @Test
    fun idsCompareAsNumbers() {
        assertTrue(idLess("9", "10"))
        assertFalse(idLess("10", "9"))
        assertTrue(idLess("18446744073709551614", "18446744073709551615"))
        assertEquals("10", maxId("9", "10"))
    }

    // chat.Message.AttachmentIDs is []int64 without ",string": numbers in JSON.
    @Test
    fun pageWithAttachmentsDecodes() {
        val page = json.decodeFromString(
            ChatPage.serializer(),
            """{"cursor":"5","messages":[{"id":"5","senderId":"2","text":"","attachmentIds":[7,9007199254740993]}]}""",
        )
        assertEquals(listOf(7L, 9007199254740993L), page.messages.single().attachmentIds)
    }

    @Test
    fun sendRequestCarriesNumbers() {
        val text = json.encodeToString(ChatRequest.serializer(), ChatRequest("send", ChatTarget.channel("3"), text = "hi", attachmentIds = listOf(7L)))
        assertTrue(text, text.contains("\"attachmentIds\":[7]"))
        val plain = json.encodeToString(ChatRequest.serializer(), ChatRequest("send", ChatTarget.channel("3"), text = "hi"))
        assertFalse(plain, plain.contains("attachmentIds"))
    }

    @Test
    fun fileTaskAndAttachment() {
        val task = json.decodeFromString(
            FileTask.serializer(),
            """{"id":"t1","direction":"upload","target":{"kind":"channel","id":"3"},"name":"a.png","size":200,"offset":50,"attachmentId":"11","state":"running"}""",
        )
        assertTrue(task.upload)
        assertTrue(task.active)
        assertEquals(0.25f, task.progress, 0.001f)
        val attachment = json.decodeFromString(Attachment.serializer(), """{"id":"11","name":"Photo.JPG","size":5,"target":{"kind":"channel","id":"3"}}""")
        assertTrue(attachment.image)
        assertFalse(attachment.copy(name = "notes.txt").image)
    }

    @Test
    fun bytes() {
        Locale.setDefault(Locale.US)
        assertEquals("12 B", formatBytes(12))
        assertEquals("1.5 KB", formatBytes(1536))
        assertEquals("340 KB", formatBytes(340 * 1024))
        assertEquals("2.0 MB", formatBytes(2L * 1024 * 1024))
    }

    @Test
    fun roomScreens() {
        val state = json.decodeFromString(
            State.serializer(),
            """{"status":"connected","channelId":"1","screenStreams":[{"id":"5","ownerSessionId":"8","channelId":"1"},{"id":"6","ownerSessionId":"9","channelId":"2"}]}""",
        )
        assertEquals(listOf("5"), state.roomScreens.map { it.id })
    }
}
