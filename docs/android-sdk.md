# Sonoryx SDK для Android

Библиотека `sonoryx.aar` — клиент голосового сервера Sonoryx для Android: голос по
защищённому UDP, каналы, чат, файлы, администрирование и сигнализация демонстрации
экрана. Логика клиента (шифрование, кодек Opus, шумоподавление RNNoise, восстановление
потерь, переподключение, хранение настроек) работает внутри библиотеки. Приложение
отвечает за интерфейс, микрофон и динамик.

Библиотека собрана из Go-пакета `sdk/mobile` инструментом
[gomobile](https://pkg.go.dev/golang.org/x/mobile/cmd/gomobile). Знать Go для работы
с ней не нужно.

## Содержание

1. [Сборка AAR](#сборка-aar)
2. [Подключение к проекту](#подключение-к-проекту)
3. [Общие правила API](#общие-правила-api)
4. [Быстрый старт](#быстрый-старт)
5. [Звук: AudioDevice](#звук-audiodevice)
6. [Ключ клиента: KeyStore](#ключ-клиента-keystore)
7. [События: Listener](#события-listener)
8. [Жизненный цикл приложения](#жизненный-цикл-приложения)
9. [Справочник методов](#справочник-методов)
10. [Форматы JSON](#форматы-json)
11. [Ошибки и коды событий](#ошибки-и-коды-событий)
12. [Лицензии](#лицензии)

## Сборка AAR

Готовая сборка прикладывается к каждому релизу на GitHub: `android-sdk.zip` содержит
`sonoryx.aar`, `sonoryx-sources.jar` (исходники Java-обёрток с комментариями, удобно
подключить для подсказок в Android Studio), это руководство и лицензии.
Библиотека содержит нативный код для `arm64-v8a`, `armeabi-v7a`, `x86` и `x86_64`,
минимальная версия Android — 8.0 (API 26).

Собрать архив самому можно скриптом `scripts/build-android-sdk.sh` (Linux, macOS,
Git Bash на Windows). Нужны Go из `go.mod`, JDK 17+ и Android SDK с NDK:
`ANDROID_HOME` указывает на SDK, NDK берётся из `ANDROID_NDK_HOME` или самый новый
из `$ANDROID_HOME/ndk`. Из корня репозитория:

```powershell
npm run build:android
```

На Windows команда запускает скрипт через Git Bash; если `ANDROID_HOME` не задан,
берётся папка Android Studio по умолчанию `%LOCALAPPDATA%\Android\Sdk`.
Пример если sdk установлен в другом месте: 
`[Environment]::SetEnvironmentVariable('ANDROID_HOME', 'D:\_android\AndroidSdk', 'User')`
Вместо npm можно использовать `task sdk:android`. 
Результат — `bin/android-sdk.zip`. Скрипт скачивает исходники RNNoise, собирает их
под каждую ABI (готовые библиотеки `go-rnnoise` есть только для x86) и запускает
`gomobile bind`; `go.mod` он не меняет.

Проверка SDK без сборки AAR (сборка под все платформы и тесты):

```powershell
task sdk:check
```

## Подключение к проекту

Положите `sonoryx.aar` в `app/libs/` и подключите его в `app/build.gradle.kts`:

```kotlin
android {
    defaultConfig {
        minSdk = 26
    }
}

dependencies {
    implementation(files("libs/sonoryx.aar"))
}
```

Разрешения в `AndroidManifest.xml`:

```xml
<uses-permission android:name="android.permission.INTERNET" />
<uses-permission android:name="android.permission.RECORD_AUDIO" />
<uses-permission android:name="android.permission.MODIFY_AUDIO_SETTINGS" />
<!-- Голос в фоне: foreground service с типом microphone (Android 14+) -->
<uses-permission android:name="android.permission.FOREGROUND_SERVICE" />
<uses-permission android:name="android.permission.FOREGROUND_SERVICE_MICROPHONE" />
<uses-permission android:name="android.permission.POST_NOTIFICATIONS" />
```

`RECORD_AUDIO` запрашивается у пользователя во время работы приложения. Без него
можно подключаться и слушать: вызовите `setMicrophoneAvailable(false)`, и клиент не
будет отправлять голос.

Чтобы разговор не обрывался, когда приложение свёрнуто, держите клиент в foreground
service с `android:foregroundServiceType="microphone"` и уведомлением.

## Общие правила API

**Имена.** Классы лежат в пакете `io.uniclog.sonoryx`. Функции верхнего уровня —
статические методы класса `Sonoryx` (`Sonoryx.newClient`, `Sonoryx.version`,
`Sonoryx.queryServer` и т. д.), константы — его поля (`Sonoryx.SampleRate`). Методы
начинаются со строчной буквы: Go-метод `SetMuted` в Kotlin — `setMuted`.

**Типы.** Go `string` → `String`, `bool` → `Boolean`, `float32` → `Float`,
`int` и `int64` → `Long`, `[]byte` → `ByteArray`.

**Идентификаторы** (сессии, каналы, пользователи, вложения, потоки) передаются
**десятичными строками**: идентификатор сессии занимает все 64 бита без знака и не
помещается в `Long`.

**Сложные данные** передаются строками JSON. Их форматы описаны в разделе
[Форматы JSON](#форматы-json). Разбирайте их любой библиотекой: `kotlinx.serialization`,
Moshi, Gson. Неизвестные поля игнорируйте: новые версии SDK могут их добавлять.

**Ошибки.** Метод, который в Go возвращает `error`, в Kotlin бросает `Exception`.
Текст исключения (`message`) — стабильный код или английское описание (см.
[Ошибки](#ошибки-и-коды-событий)). Показывайте пользователю свой текст, а код
используйте для выбора сообщения.

**Потоки.** Методы, которые обращаются к серверу, блокируют вызывающий поток до 10 с
(сигнализация экрана — до 20 с). Вызывайте их не из главного потока, например через
`withContext(Dispatchers.IO)`. Быстрые методы (`state`, `setMuted`, сеттеры настроек,
`connect`) можно вызывать откуда угодно: `connect` только начинает подключение и
возвращается сразу. Все методы `Client` потокобезопасны.

## Быстрый старт

```kotlin
import io.uniclog.sonoryx.Client
import io.uniclog.sonoryx.Listener
import io.uniclog.sonoryx.Sonoryx

class VoiceRepository(context: Context, scope: CoroutineScope) {
    private val main = Handler(Looper.getMainLooper())

    private val listener = object : Listener {
        override fun onStateChanged(stateJSON: String) {
            val state = json.decodeFromString<State>(stateJSON)
            main.post { _state.value = state }
        }
        override fun onEvent(eventJSON: String) { /* журнал событий */ }
        override fun onMemberJoined(eventJSON: String) { /* «Пользователь вошёл в канал» */ }
        override fun onServerKeyChanged(changeJSON: String) { /* показать диалог */ }
        override fun onFilesChanged(tasksJSON: String) { /* прогресс файлов */ }
    }

    // keys = null: ключ клиента хранится в dataDir.
    val client: Client = Sonoryx.newClient(
        context.filesDir.absolutePath,
        AndroidAudioDevice(),
        null,
        listener,
    )

    fun connect(name: String, server: String, password: String) {
        Sonoryx.validateServerAddress(server)   // бросает исключение для неверного адреса
        client.connect(name, server, password)  // результат придёт в onStateChanged
    }

    suspend fun join(channelId: String) = withContext(Dispatchers.IO) {
        client.joinChannel(channelId)
    }

    suspend fun send(channelId: String, text: String) = withContext(Dispatchers.IO) {
        client.sendChat("channel", channelId, text)
    }
}
```

После `connect` состояние проходит `connecting` → `connected`. Если подключение не
удалось, статус возвращается в `disconnected`, а `client.lastError()` объясняет почему.
После обрыва связи клиент сам переподключается (`reconnecting`) и возвращается в
прежний канал.

## Звук: AudioDevice

SDK не работает с микрофоном и динамиком напрямую: приложение реализует интерфейс
`AudioDevice`. Так вы сами выбираете API (AudioRecord/AudioTrack, AAudio, Oboe),
аудиорежим, маршрут (динамик, гарнитура, Bluetooth) и обработку прерываний.

Формат всегда один: **PCM 16 бит, little-endian, моно, 48 000 Гц, кадр 20 мс** —
960 сэмплов, 1920 байт (`Sonoryx.SampleRate`, `Sonoryx.Channels`,
`Sonoryx.FrameSamples`, `Sonoryx.FrameBytes`).

| Метод | Когда вызывается | Что сделать |
|---|---|---|
| `startCapture()` | начало голосовой сессии или проверки микрофона | запустить запись |
| `readFrame(): ByteArray` | 50 раз в секунду из потока SDK | **заблокироваться** до готовности следующего кадра и вернуть ровно 1920 байт |
| `stopCapture()` | конец сессии | остановить запись; ожидающий `readFrame` должен бросить исключение |
| `startPlayback()` | начало голосовой сессии | запустить воспроизведение |
| `writeFrame(pcm: ByteArray)` | 50 раз в секунду из потока SDK | поставить кадр в очередь; блокироваться, пока буфер выхода полон |
| `setDeafened(deafened: Boolean)` | пользователь выключил звук | сбросить буфер выхода, чтобы звук прекратился сразу |
| `stopPlayback()` | конец сессии | остановить воспроизведение |

`readFrame` и `writeFrame` вызываются из потоков SDK. В них нельзя ждать главный поток.
Не храните переданный в `writeFrame` массив: SDK переиспользует его.

Если микрофон пропал (пользователь отозвал разрешение, отключилась гарнитура),
вызовите `client.setMicrophoneAvailable(false)`: сессия продолжится без отправки
голоса. Когда микрофон вернётся — `setMicrophoneAvailable(true)`.

Пример на AudioRecord и AudioTrack (без NDK):

```kotlin
import android.media.*
import io.uniclog.sonoryx.AudioDevice
import io.uniclog.sonoryx.Sonoryx

class AndroidAudioDevice : AudioDevice {
    private val rate = Sonoryx.SampleRate.toInt()
    private val frameBytes = Sonoryx.FrameBytes.toInt()

    @Volatile private var record: AudioRecord? = null
    private val reading = Any() // release() не должен совпасть с read() в другом потоке
    @Volatile private var track: AudioTrack? = null
    private val writing = Any()

    @SuppressLint("MissingPermission") // RECORD_AUDIO запрошено до подключения
    override fun startCapture() {
        val min = AudioRecord.getMinBufferSize(rate, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT)
        val r = AudioRecord(
            MediaRecorder.AudioSource.VOICE_COMMUNICATION, // системное эхоподавление
            rate, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT,
            maxOf(min, frameBytes * 4),
        )
        check(r.state == AudioRecord.STATE_INITIALIZED) { "microphone unavailable" }
        r.startRecording()
        record = r
    }

    override fun readFrame(): ByteArray {
        val frame = ByteArray(frameBytes)
        var read = 0
        synchronized(reading) {
            while (read < frameBytes) {
                val r = record ?: throw IllegalStateException("capture stopped")
                val n = r.read(frame, read, frameBytes - read) // блокирует до появления данных
                if (n <= 0) throw IllegalStateException("capture stopped: $n")
                read += n
            }
        }
        return frame
    }

    override fun stopCapture() {
        val r = record ?: return
        record = null
        r.stop()                          // прерывает ожидающий read()
        synchronized(reading) { r.release() } // после выхода из read()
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
        if (deafened) track?.let { it.pause(); it.flush(); it.play() }
    }

    override fun stopPlayback() {
        val t = track ?: return
        track = null
        t.pause(); t.flush()                 // прерывает ожидающий write()
        synchronized(writing) { t.release() }
    }
}
```

На время разговора переведите `AudioManager` в `MODE_IN_COMMUNICATION` и выберите
устройство вывода (`setCommunicationDevice` на Android 12+). Это зона приложения,
SDK её не трогает.

## Ключ клиента: KeyStore

Сервер узнаёт пользователя по 32-байтному ключу Ed25519, а не по паролю: тот же ключ —
тот же аккаунт, его права и история. Без `KeyStore` (передан `null`) SDK хранит ключ в
`dataDir/client.seed`.

Чтобы защитить ключ Android Keystore или переносить его между устройствами,
реализуйте `KeyStore`:

```kotlin
class SecureKeyStore(private val prefs: SharedPreferences, private val cipher: KeyCipher) : KeyStore {
    // null или пустой массив: ключа ещё нет, SDK создаст новый и вызовет saveSeed.
    override fun loadSeed(): ByteArray? =
        prefs.getString("seed", null)?.let { cipher.decrypt(Base64.decode(it, Base64.NO_WRAP)) }

    override fun saveSeed(seed: ByteArray) {
        prefs.edit().putString("seed", Base64.encodeToString(cipher.encrypt(seed), Base64.NO_WRAP)).commit()
    }
}
```

Потеря ключа означает новый аккаунт на сервере: старые права и личные сообщения
останутся у прежнего ключа.

## События: Listener

Все методы `Listener` вызываются из потоков SDK, по одному вызову каждого вида за раз.
Переносите обработку в главный поток (`Handler`, `Dispatchers.Main`) и не блокируйте
поток SDK долгой работой.

| Метод | Что приходит |
|---|---|
| `onStateChanged(stateJSON)` | полное состояние [State](#state) после любого изменения, не чаще раза в 50 мс |
| `onEvent(eventJSON)` | одна запись журнала [Event](#event) |
| `onMemberJoined(eventJSON)` | другой участник вошёл в ваш канал ([MemberEvent](#memberevent)) |
| `onServerKeyChanged(changeJSON)` | ключ сервера изменился ([ServerKeyChange](#serverkeychange)); подключение ждёт решения пользователя |
| `onFilesChanged(tasksJSON)` | список передач файлов ([Task](#task)[]) после изменения, не чаще раза в 200 мс |

`onStateChanged` всегда присылает всё состояние целиком. Интерфейс просто заменяет
им старое, сравнивать изменения не нужно. То же состояние можно получить в любой момент
через `client.state()`.

**Смена ключа сервера.** Если сервер представил другой ключ, чем при прошлом
подключении, это может быть переустановка сервера или подмена. Покажите пользователю
оба отпечатка (`previousFingerprint`, `newFingerprint`) и по его решению вызовите
`client.trustServerKey(endpoint, newFingerprint)` или `client.disconnect()`.

## Жизненный цикл приложения

| Момент | Что вызвать |
|---|---|
| запуск | `Sonoryx.newClient(...)` — один клиент на приложение |
| вход | `connect(name, server, password)`; пустое имя — сохранённое (`setDisplayName`) |
| смена сети (Wi-Fi ↔ мобильная) | `networkChanged()` из `ConnectivityManager.NetworkCallback.onAvailable` / `onLost`: клиент переподключится на новом сокете и вернётся в канал за долю секунды, не дожидаясь таймаута |
| приложение уходит в фон | `flushPreferences()`: записать настройки, ожидающие отложенного сохранения |
| выход с сервера | `disconnect()` |
| завершение | `close()`; после него клиент использовать нельзя |

Настройки (имя, звук, громкости участников, история серверов) SDK хранит в
`dataDir/settings.json` и применяет при создании клиента. Сохранять их вручную не
нужно.

## Справочник методов

Методы `Client`, если не сказано иное. ID — десятичные строки.

### Подключение и состояние

| Метод | Описание |
|---|---|
| `connect(name, server, password)` | начать подключение; `server` — `"IP"` (порт 9000) или `"IP:port"`, IPv6 — `"[IP]:port"`; пароль `""`, если сервер без пароля |
| `disconnect()` | отключиться |
| `close()` | отключиться и освободить клиент |
| `networkChanged()` | переподключиться после смены сети |
| `state(): String` | [State](#state) |
| `lastError(): String` | почему закончилось последнее подключение, или `""` |
| `pendingServerKey(): String` | ожидающая смена ключа ([ServerKeyChange](#serverkeychange)) или `""` |
| `trustServerKey(endpoint, fingerprint)` | принять новый ключ сервера |
| `joinChannel(channelId)` | перейти в канал |
| `stats(): String` | статистика сети ([Stats](#stats)) |
| `audioMeter(): String` | уровни микрофона ([AudioMeter](#audiometer)); опрашивайте для индикатора |
| `Sonoryx.version()` | версия клиента, которую видит сервер |
| `Sonoryx.validateServerAddress(server)` | проверить адрес так же, как `connect` |
| `Sonoryx.queryServer(server): String` | состояние сервера без подключения ([ServerStatus](#serverstatus)), до 2 с; не из главного потока |

### Голос

| Метод | Описание |
|---|---|
| `setMuted(muted)` | микрофон; не сохраняется между запусками |
| `setDeafened(deafened)` | выключить весь звук; сохраняется |
| `setAway(away)` | статус «Отошёл» |
| `wake(sessionId)` | позвать отошедшего участника звуковым сигналом |
| `setMuteOnAway(value)`, `setDeafenOnAway(value)` | выключать микрофон / звук на время «Отошёл» |
| `setParticipantVolume(sessionId, volume)` | громкость участника: 0…9, 1 — как есть |
| `setRememberVolumes(remember)` | запоминать громкости по аккаунтам участников |
| `setMicrophoneAvailable(available)` | микрофон пропал или вернулся |
| `setMicrophoneGain(value)` | усиление микрофона, 0…2 |
| `setNoiseSuppression(enabled)`, `setNoiseStrength(value)` | шумоподавление RNNoise и его сила 0…1; `Sonoryx.noiseSuppressionAvailable()` — есть ли RNNoise в сборке |
| `setVADEnabled(enabled)` | голосовой порог |
| `setVADMode(mode)` | `"level"` (по уровню), `"vad"` (по речи), `"hybrid"` (вместе, по умолчанию) |
| `setVADSensitivity(value)` | чувствительность порога 0…1; выше — открывается раньше |
| `setVoiceReserveKiB(value)` | сколько КиБ/с канала оставлять голосу при передаче файлов и экрана: 1…1048576, по умолчанию 128 |
| `testMicrophone()` | проверка микрофона без подключения; **блокирует** до `stopMicrophoneTest`, `connect` или `close`, уровни — через `audioMeter()` |
| `stopMicrophoneTest()` | остановить проверку |

### Звуки и озвучка

| Метод | Описание |
|---|---|
| `setSoundPack(id)` | набор сигналов: `short`, `soft`, `low`, `double`, `signal` |
| `setSoundVolume(value)` | громкость сигналов и фраз, 0…1 |
| `setSoundCue(id, on)` | включить или выключить отдельный сигнал; ID — `Sonoryx.soundCues()` |
| `setAnnouncements(json)` | озвучка входа, выхода, «Отошёл», «Вернулся» ([Announcements](#announcements)) |
| `previewSounds()`, `previewAnnouncements()` | прослушать набор сигналов или фразы; **блокируют** до конца или `stopSoundPreview()` |
| `messageReceived()` | сыграть сигнал входящего сообщения; какие сообщения новые, решает приложение |

### Настройки и серверы

| Метод | Описание |
|---|---|
| `preferences(): String` | сохранённые настройки ([Preferences](#preferences)) |
| `setDisplayName(name)` | имя по умолчанию для `connect` |
| `setLocale(locale)` | язык интерфейса (`ru`, `en`, `ky`); от него зависит язык озвучки по умолчанию |
| `flushPreferences()` | записать отложенные настройки |
| `servers(): String` | история серверов ([Server](#server)[]): избранные, затем 30 последних |
| `setServerFavorite(address, favorite)`, `setServerAlias(address, alias)`, `deleteServer(address)` | правка истории |
| `serverNetworkAddress(address): String` | адрес сервера для `Friends.addServer`; нужен хотя бы один прошлый вход |

### Личные сообщения

Класс `Friends` работает без `Client` и без входа в пространство. Создай его через `Sonoryx.newFriends(dataDir, keys, listener)` с теми же `dataDir` и `KeyStore`. Изменения приходят в `FriendsListener.onFriendsEvent`: JSON с полями `kind` (`message`, `status`, `contacts`, `state`), `contact` и `message`.

| Метод | Описание |
|---|---|
| `contact(): String` | свой контакт `sono:…` |
| `state(): String` | подключения, серверы и `replaced`, если ключ работает на другом устройстве |
| `addServer(server)`, `removeServer(server)`, `takeOver()` | серверы и возврат работы на это устройство |
| `contacts(): String` | друзья, запросы (`request`) и заблокированные |
| `addContact(contact, name)`, `renameContact(contact, name)`, `removeContact(contact)`, `block(contact)`, `unblock(contact)` | добавить или принять запрос, изменить, удалить |
| `send(contact, text): String`, `resend(number)` | отправить; повторить неудачное |
| `history(contact, before, limit): String` | сообщения перед номером `before`, новые первыми; `0` — с конца |
| `markRead(contact)`, `deleteMessage(number)`, `deleteHistory(contact)` | только на этом устройстве |
| `backup(password): ByteArray` | копия ключа, контактов и серверов без истории |
| `Sonoryx.restoreFriends(dataDir, keys, copied, password, replace)` | восстановление; сначала закрой `Friends` и `Client`. При `replace` метод `saveSeed` должен заменить старый ключ |

### Чат

| Метод | Описание |
|---|---|
| `sendChat(kind, targetId, text): String` | отправить текст в канал (`kind = "channel"`, ID канала) или лично (`"direct"`, ID пользователя); вернёт [Page](#page) |
| `sendChatWithFiles(kind, targetId, text, attachmentIdsJSON): String` | то же с готовыми вложениями (`["123","456"]`, не больше 4) |
| `chat(requestJSON): String` | любая операция чата ([Request](#request)) → [Page](#page) |
| `chatContext(): String` | метка сервера и аккаунта; используйте как ключ кэша сообщений |

Сообщения не приходят событием. Когда меняется `chatRevision` в [State](#state),
запросите новые: `chat` с операцией `history` и `forward: true` от последнего известного
ID. Затем вызовите `messageReceived()`, если среди них есть чужие.

### Файлы

Передачи идут в фоне, переживают переподключение и перезапуск приложения. Прогресс
приходит в `onFilesChanged`.

| Метод | Описание |
|---|---|
| `uploadFile(kind, targetId, path): String` | загрузить файл по пути → [Task](#task) |
| `beginUpload(): String` → `writeUpload(stageId, offset, data)` → `finishUpload(stageId, kind, targetId, name): String` | загрузка из байтов, для `content://` URI и выбора фото; `cancelUpload(stageId)` — отмена |
| `downloadFile(attachmentId, path): String` | скачать вложение в файл → [Task](#task) |
| `controlFile(taskId, action)` | `"pause"`, `"resume"`, `"cancel"`, `"remove"` |
| `files(): String` | список передач ([Task](#task)[]) |
| `fileMetadata(idsJSON): String` | описание вложений по ID ([Attachment](#attachment)[], до 64) |
| `filePreview(attachmentId): ByteArray` | маленький JPEG-эскиз изображения |
| `fileImage(attachmentId): ByteArray` | изображение целиком (PNG, JPEG, WebP, до 32 МиБ), проверенное по хешу |
| `fileLimits(): String` | лимиты сервера (`maxFileBytes` и др.); исключение — передача файлов выключена |

Отправка вложения: загрузка (`uploadFile`) → состояние задачи `ready` и её
`attachmentId` → `sendChatWithFiles` с этим ID.

### Демонстрация экрана

Видео идёт по WebRTC между приложением и медиасервером Sonoryx (на Android — libwebrtc).
SDK передаёт только сигнализацию. SDP передаётся как JSON
`{"type": "offer", "sdp": "…"}`.

| Метод | Описание |
|---|---|
| `mediaIdentity(): String` | ключ медиасервера ([MediaIdentity](#mediaidentity)) |
| `trustMediaServer(identityJSON)` | закрепить ключ, который подтвердил пользователь; нужно один раз на сервер |
| `screenCapabilities(): String` | настройки экрана сервера (кодеки, лимиты) |
| `watchScreen(streamId, subscriberId, offerJSON): String` | смотреть поток из `State.screenStreams`; `subscriberId` — случайная строка на каждый просмотр; вернёт answer |
| `stopWatching(streamId, subscriberId)` | закончить просмотр |
| `shareScreen(offerJSON): String` | показать свой экран → `{"streamId": "…", "answer": {…}}` |
| `stopSharing(streamId)` | закончить показ |

### Модерация и администрирование

Права текущего пользователя — битовая маска `permissions` в [State](#state):
1 — выгнать, 2 — забанить, 4 — перетаскивать, 8 — администратор, 16 — владелец.
Сервер проверяет права на каждую операцию.

| Метод | Описание |
|---|---|
| `kick(sessionId)`, `ban(sessionId)` | выгнать или забанить участника |
| `move(sessionId, channelId)` | перетащить участника в канал |
| `adminAccounts(cursor): String` | аккаунты ([AccountPage](#accountpage)); `cursor` `""` — первая страница |
| `adminSetPermission(accountId, permission, enabled): String` | выдать или снять право 1, 2, 4 или 8 → [Account](#account) |
| `adminSetJoinLevel(accountId, level): String` | уровень доступа к каналам 0…65535 → [Account](#account) |
| `adminSetBan(accountId, banned, reason): String` | бан аккаунта → [Account](#account) |
| `adminDeleteAccount(accountId)` | удалить аккаунт |
| `adminAudit(cursor): String` | журнал администрирования ([AuditPage](#auditpage)) |
| `adminCreateChannel(channelJSON): String` | создать канал ([Channel](#admin-channel)) → ID |
| `adminUpdateChannel(channelId, channelJSON)` | изменить канал, включая родителя и позицию |
| `adminSetChannelJoinLevel(channelId, level)`, `adminDeleteChannel(channelId)` | порог входа, удаление |
| `adminServerPassword(): Boolean`, `adminSetServerPassword(password)` | пароль сервера (только владелец); `""` снимает пароль |
| `fileRights(accountId): String`, `fileAdmin(cursor, inputJSON): String` | права на файлы и файловая администрация сервера |

## Форматы JSON

ID в JSON — строки, время — миллисекунды Unix.

### State

```json
{
  "status": "connected",
  "server": { "name": "Sonoryx", "version": "1.4.0", "defaultChannelId": "1" },
  "revision": "42",
  "fresh": true,
  "sessionId": "9223372036854775809",
  "userId": "7",
  "channelId": "1",
  "joinLevel": 0,
  "permissions": 0,
  "chatRevision": "15",
  "channels": [
    {
      "id": "1", "parentId": "0", "name": "Общий", "topic": "", "description": "",
      "position": 0, "maxUsers": 0, "minJoinLevel": 0,
      "audio": { "codec": "opus", "sampleRate": 48000, "channels": 1, "frameDurationMs": 20, "bitrate": 32000, "application": "voip" }
    }
  ],
  "participants": [
    {
      "sessionId": "9223372036854775809", "userId": "7", "name": "Алиса", "channelId": "1",
      "self": true, "muted": false, "deafened": false, "away": false, "speaking": true, "volume": 1
    }
  ],
  "screenStreams": [ { "id": "5", "ownerSessionId": "9223372036854775809", "channelId": "1" } ],
  "audio": {
    "muted": false, "deafened": false, "captureAvailable": true,
    "noiseSuppression": true, "noiseStrength": 1, "microphoneGain": 1,
    "vadEnabled": true, "vadMode": "hybrid", "vadSensitivity": 0.5, "vadOpen": true,
    "soundPack": "soft", "soundVolume": 0.7, "soundCues": { "mic-off": true },
    "muteOnAway": true, "deafenOnAway": false
  }
}
```

- `status`: `disconnected`, `connecting`, `connected`, `reconnecting`. Во время
  `reconnecting` показывайте последнее состояние: клиент восстанавливает сессию сам.
- `fresh`: после (пере)подключения пришло полное состояние сервера. До этого списки
  могут быть прежними.
- `parentId` `"0"` — канал верхнего уровня; дерево строится по `parentId` и `position`.
- `channel.audio.application`: `voip` — речь, `audio` — музыка.
- `minJoinLevel` больше вашего `joinLevel` — войти в канал нельзя.
- `revision` растёт с каждым изменением на сервере, `chatRevision` — с изменением
  чата.

### Event

```json
{ "sequence": "12", "timeMs": 1765900000000, "kind": "connection", "code": "connection.lost",
  "params": { "error": "timeout", "delay_ms": "2000" }, "message": "Связь потеряна…", "revision": "40" }
```

`kind` — группа события: `connection`, `reconnect`, `error`, `server`, `audio`,
`channel`, `participant`. `message` — готовый текст на русском. Для своего перевода
используйте `code` и `params` ([коды](#коды-событий)).

### MemberEvent

```json
{ "kind": "joined", "sessionId": "9223372036854775810", "name": "Боб", "channelId": "1" }
```

### ServerKeyChange

```json
{ "endpoint": "203.0.113.5:9000", "previousFingerprint": "AB:CD:…", "newFingerprint": "12:34:…" }
```

### Stats

```json
{
  "status": "connected", "sessionId": "…", "generation": "1",
  "pingMs": 38.5, "pingVariationMs": 2.1, "pingAvailable": true, "pingVariationAvailable": true,
  "incomingLoss": 0.01, "incomingKnown": true, "outgoingLoss": 0, "outgoingKnown": true,
  "recoveredLoss": 0.01, "concealedLoss": 0,
  "lossBurstsSingle": 3, "lossBurstsDouble": 0, "lossBurstsLong": 0,
  "voice": {
    "receivedCopies": 1200,
    "incoming": { "known": true, "desired": 1, "allowed": 2, "actual": 1, "reason": 0, "limited": false, "restored": 4, "late": 0, "plc": 1 },
    "outgoing": { "known": true, "desired": 1, "allowed": 2, "actual": 1, "reason": 0, "limited": false, "restored": 0, "late": 0, "plc": 0 },
    "drops": { "size": 0, "protocol": 0, "budget": 0, "repairBudget": 0, "queue": 0, "write": 0 }
  }
}
```

Потери — доли от 0 до 1. Показывайте значение, только когда соответствующий флаг
`…Available` / `…Known` равен `true`.

### AudioMeter

```json
{ "input": 0.42, "processed": 0.35, "transmitted": 0.35, "sequence": "1834" }
```

Уровни 0…1: на входе, после шумоподавления и то, что ушло в сеть (0, если голосовой
порог закрыт или микрофон выключен).

### ServerStatus

```json
{ "online": true, "participants": 5, "version": "1.4.0", "pingMs": 41 }
```

Недоступный сервер или сервер со скрытым статусом — `online: false`, без исключения.

### Server

```json
{ "address": "203.0.113.5:9000", "alias": "Домашний", "version": "1.4.0", "favorite": true, "lastVisited": 1765900000000, "current": false }
```

### Preferences

```json
{
  "displayName": "Алиса", "locale": "ru", "deafened": false,
  "noiseSuppression": true, "noiseStrength": 1, "microphoneGain": 1,
  "vadEnabled": true, "vadMode": "hybrid", "vadSensitivity": 0.5,
  "soundPack": "soft", "soundVolume": 0.7, "soundCues": { "mic-off": true, "user-join": true },
  "muteOnAway": true, "deafenOnAway": false, "voiceReserveKiB": 128,
  "announcements": { "join": true, "leave": true, "away": true, "returned": true, "voice": "female", "language": "" },
  "rememberVolumes": true
}
```

### Announcements

```json
{ "join": true, "leave": true, "away": false, "returned": false, "voice": "female", "language": "ru" }
```

`voice`: `female` или `male`. `language`: `ru`, `en`, `ky` или `""` — по языку
интерфейса (`setLocale`).

### Request

```json
{ "operation": "history", "target": { "kind": "channel", "id": "1" }, "cursor": "0", "forward": false }
```

| `operation` | Поля | Что делает |
|---|---|---|
| `send` | `target`, `clientId`, `text`, `attachmentIds` | отправить; `clientId` — 32 hex-цифры, одинаковый при повторе (не задвоит сообщение) |
| `history` | `target`, `cursor`, `forward` | страница сообщений: `forward: false` — старше `cursor` (`"0"` — последние), `true` — новее |
| `changes` | `target`, `cursor`, `forward` | `forward: false` — правки, удаления и реакции после ревизии `cursor`; `forward: true` (с `cursor` `"0"`) — текущая ревизия изменений, от которой потом спрашивать |
| `dialogs` | — | личные диалоги |
| `read` | `target`, `cursor` | отметить прочитанным до сообщения `cursor` |
| `delete` | `target`, `cursor` | удалить сообщение `cursor` |
| `delete-file` | `target`, `cursor`, `attachmentIds` | удалить из сообщения `cursor` одно вложение: `attachmentIds` — массив из одного ID |
| `react` | `target`, `cursor`, `text`, `forward` | реакция `text` (эмодзи) на сообщение `cursor`: добавить (`true`) или снять |
| `pin` | `target`, `cursor`, `forward` | закрепить (`true`) или открепить сообщение |
| `pins` | `target`, `cursor`, `forward` | `forward: true` — ID закреплённых, иначе страница закреплённых сообщений |

`target.kind`: `channel` (ID канала; писать можно только в свой текущий канал) или
`direct` (ID пользователя).

Необязательное поле `context` (значение `chatContext()`) заставляет запрос
завершиться ошибкой, если сервер или аккаунт сменились, пока пользователь читал
кэш. Так кэш одного сервера не смешается с другим.

### Page

```json
{
  "userId": "8", "unread": 0, "latestId": "120", "readId": "118",
  "cursor": "101", "hasMore": true,
  "messages": [
    {
      "id": "120", "revision": "130", "channelId": "1", "senderId": "8", "recipientId": "0",
      "clientId": "…", "senderName": "Боб", "text": "Привет", "sentAtMs": 1765900000000,
      "deleted": false, "attachmentIds": ["55"], "reactions": [ { "emoji": "👍", "count": 2, "mine": true } ]
    }
  ],
  "dialogs": [ { "userId": "8", "displayName": "Боб", "latestId": "120", "readId": "118", "unread": 2 } ],
  "pinnedIds": ["100"]
}
```

`cursor` — граница для следующего запроса (не включается в ответ). `hasMore` — есть
ещё страницы в этом направлении.

### Task

```json
{
  "id": "…", "direction": "upload", "target": { "kind": "channel", "id": "1" },
  "name": "photo.jpg", "path": "/data/…/photo.jpg", "size": 204800, "offset": 102400,
  "attachmentId": "0", "state": "running", "error": "", "attempts": 0, "retryAt": 0
}
```

`state`: `queued`, `running`, `paused`, `verifying`, `ready` (загрузка готова к
отправке в сообщении, `attachmentId` заполнен), `done`, `cancelled`, `error`.
Прогресс — `offset / size`.

### Attachment

```json
{ "id": "55", "userId": "8", "target": { "kind": "channel", "id": "1" }, "name": "photo.jpg",
  "size": 204800, "sha256": "…", "messageId": "120", "deleted": false, "created": 1765900000000 }
```

### MediaIdentity

```json
{ "server": "203.0.113.5:9000", "sessionId": "…", "fingerprint": "AB:CD:…",
  "previousFingerprint": "", "trusted": false, "known": false }
```

- `trusted: true` — ключ уже подтверждён, экран работает.
- `known: false` — сервер новый: покажите `fingerprint` и вызовите
  `trustMediaServer` с этим же JSON.
- `known: true, trusted: false` — ключ сменился: предупредите пользователя.

### Account

```json
{ "id": "7", "name": "Алиса", "fingerprint": "…", "joinLevel": 10, "permissions": 9,
  "owner": false, "banned": false, "online": true, "banReason": "" }
```

### AccountPage

```json
{ "accounts": [ /* Account */ ], "next": "8" }
```

`next` `"0"` — последняя страница; иначе передайте его как `cursor`.

### AuditPage

```json
{ "entries": [ { "id": "31", "happenedAtMs": 1765900000000, "actor": "Алиса", "action": "ban", "targetUserId": "9", "detail": "спам" } ], "next": "30" }
```

### Admin Channel

```json
{ "parentId": "0", "name": "Музыка", "topic": "", "description": "", "position": 2,
  "maxUsers": 0, "minJoinLevel": 0, "bitrate": 96000, "application": "audio" }
```

`application`: `voip` (речь, по умолчанию) или `audio` (музыка). `bitrate` `0` —
значение по умолчанию. `maxUsers` `0` — без ограничения.

## Ошибки и коды событий

### lastError

`lastError()` возвращает причину, по которой закончилось подключение. Строка может
содержать код сервера:

| Подстрока | Значение |
|---|---|
| `server-password-required` | сервер просит пароль |
| `server-password-incorrect` | неверный пароль |
| `server is full`, `too many sessions` | на сервере нет мест |
| `too many new accounts`, `too many authentication`, `too many pending` | сервер временно ограничил подключения с этого адреса |

### Исключения

| Текст | Значение |
|---|---|
| `client is not connected` | операция требует подключения |
| `a connection is already active` | `connect` при активном подключении: сначала `disconnect` |
| `client application is closed` | клиент закрыт `close()` |
| `the microphone is in use by the voice session` | `testMicrophone` во время разговора |
| `server-password-invalid` | пароль сервера не подходит по формату |
| `media-key-confirmation-required` | ключ медиасервера не подтверждён: `mediaIdentity` → `trustMediaServer` |
| `media-key-confirmation-expired` | сессия или ключ сменились, пока пользователь подтверждал: запросите `mediaIdentity` снова |
| `media-key-changed-again` | медиасервер снова сменил ключ |
| `attention-locked…` | `wake` слишком часто; сервер называет срок блокировки |

Остальные отказы сервера приходят его текстом (например, нет прав на операцию).

### Коды событий

`code` в [Event](#event) и его `params`:

| Код | Параметры | Событие |
|---|---|---|
| `connection.connecting` | `server` | начало подключения |
| `connection.connected` | — | подключено |
| `connection.restored` | — | связь восстановлена после обрыва |
| `connection.disconnected` | — | отключено |
| `connection.failed` | `error` | подключиться не удалось |
| `connection.server_unreachable` | `delay_ms` | сервер не отвечает, повтор через `delay_ms` |
| `connection.lost` | `error`, `delay_ms` | связь потеряна, повтор через `delay_ms` |
| `server_key.changed` | `endpoint` | ключ сервера изменился |
| `server_key.trusted` | `endpoint` | новый ключ принят |
| `channel.access_denied` | `channel` | нет доступа к каналу |
| `channel.join_failed` | `channel`, `error` | не удалось войти в канал |
| `audio.device_changed` | — | сменилось аудиоустройство |
| `participant.notice`, `channel.notice`, `server.notice` | `text` | сообщение сервера |

### ID сигналов

`Sonoryx.soundCues()` возвращает список. Сейчас это `mic-off`, `mic-on`, `speaker-off`,
`speaker-on`, `away`, `returned`, `message-sent`, `screen-start`, `screen-stop`,
`channel`, `user-join`, `user-leave`.

## Лицензии

Библиотека содержит сторонний код (Opus, RNNoise и другие). Передавайте вместе с AAR
файл `THIRD_PARTY_NOTICES.md` из корня репозитория и укажите эти лицензии в разделе
«О приложении».
