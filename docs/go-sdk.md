# Sonoryx SDK для Go

Пакет `uniclog.io/sonoryx/sdk` — клиент голосового сервера Sonoryx для программ на Go:
ботов (Telegram-мосты, модераторы, оповещения), утилит и собственных клиентов на
Linux, macOS и Windows. Это та же реализация протокола, на которой работают десктоп,
веб-шлюз и мобильная библиотека: защищённое рукопожатие, переподключение,
синхронизация состояния, голосовой тракт, чат, файлы и администрирование.

SDK подключается как обычный Go-модуль из исходников. Собирать библиотеку заранее
не нужно.

## Содержание

1. [Подключение модуля](#подключение-модуля)
2. [Быстрый старт](#быстрый-старт)
3. [Устройство SDK](#устройство-sdk)
4. [Config: данные, звук, ключ](#config-данные-звук-ключ)
5. [Подключение и состояние](#подключение-и-состояние)
6. [Чат](#чат)
7. [Файлы](#файлы)
8. [Голос и звуки](#голос-и-звуки)
9. [Модерация и администрирование](#модерация-и-администрирование)
10. [Демонстрация экрана](#демонстрация-экрана)
11. [Личные сообщения](#личные-сообщения)
12. [Диагностика и журнал](#диагностика-и-журнал)
13. [Ошибки](#ошибки)
14. [Пример: бот-эхо](#пример-бот-эхо)
15. [Мост в Telegram](#мост-в-telegram)
16. [Сборка, версии, лицензия](#сборка-версии-лицензия)

## Подключение модуля

Код открыт на GitHub: `github.com/uniclog/govts_app` (лицензия MIT). Модуль называется
`uniclog.io/sonoryx`, версии — теги репозитория (`v0.9.2` и далее). Нужен Go не ниже
версии из `go.mod` (сейчас 1.27.1): с `GOTOOLCHAIN=auto` Go скачает её сам.

Пока сайт `uniclog.io` не отвечает Go на `?go-get=1`, подключайте модуль через
`replace` в `go.mod` своей программы:

```go
require uniclog.io/sonoryx v0.9.2

replace uniclog.io/sonoryx => github.com/uniclog/govts_app v0.9.2
```

и импортируйте пакеты как обычно:

```go
import "uniclog.io/sonoryx/sdk"
```

Когда `https://uniclog.io/sonoryx` начнёт отдавать для всех путей под ним
meta-тег

```html
<meta name="go-import" content="uniclog.io/sonoryx git https://github.com/uniclog/govts_app">
```

строка `replace` станет не нужна: `go get uniclog.io/sonoryx/sdk@latest`, а описание
пакетов появится на pkg.go.dev.

Модуль содержит и сервер, и десктоп, но в программу попадают только пакеты, которые
она импортирует. Пакеты `internal/` недоступны снаружи: весь публичный API — это
`sdk` и его подпакеты.

## Быстрый старт

Программа без звука подключается, ждёт состояние сервера и пишет в свой канал:

```go
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/chat"
)

func main() {
	client, err := sdk.New(sdk.Config{DataDir: "sonoryx-data", Audio: sdk.NullAudio{}})
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close(context.Background())

	if err := client.Connect(sdk.ConnectOptions{Name: "Bot", Server: "203.0.113.5:9000"}); err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	state, err := waitConnected(ctx, client)
	if err != nil {
		log.Fatal(err)
	}

	channel := chat.Target{Kind: chat.Channel, ID: int64(state.ChannelID)}
	if _, err := client.Chat().Send(ctx, channel, "Hello from the Go SDK"); err != nil {
		log.Fatal(err)
	}
}

// waitConnected ждёт первое полное состояние после Connect. Отказ сервера
// заканчивается StatusDisconnected с причиной в LastError.
func waitConnected(ctx context.Context, client *sdk.Client) (sdk.State, error) {
	changes, unsubscribe := client.Subscribe(ctx)
	defer unsubscribe()
	for {
		state := client.State()
		if state.Status == sdk.StatusConnected && state.Fresh {
			return state, nil
		}
		if state.Status == sdk.StatusDisconnected && client.LastError() != "" {
			return state, fmt.Errorf("connection refused: %s", client.LastError())
		}
		select {
		case <-ctx.Done():
			return state, ctx.Err()
		case <-changes:
		}
	}
}
```

Этот же код лежит в `sdk/example_test.go` (`Example`, `ExampleClient_Subscribe`).
Полный бот — в [sdk/examples/echobot](../sdk/examples/echobot/main.go).

## Устройство SDK

`*sdk.Client` подключается к одному серверу за раз и сам переподключается после
обрыва. Всё остальное разложено по подпакетам и доступно через методы клиента:

| Метод | Пакет | Что внутри |
|---|---|---|
| `Voice()` | `sdk/voice` | микрофон, звук, «Отошёл», шумоподавление, усиление, голосовой порог, громкости участников, проверка микрофона |
| `Sound()` | `sdk/sound` | набор сигналов, громкость, отдельные сигналы, озвучка, прослушивание, сигналы переключателей |
| `Servers()` | `sdk/servers` | история серверов; в пакете — `Parse`, `Validate`, `Query` (статус без подключения) |
| `Chat()` | `sdk/chat` | сообщения, история, личные диалоги, реакции, закрепления |
| `Files()` | `sdk/files` | очередь загрузок и скачиваний, эскизы, лимиты |
| `Screen()` | `sdk/screen` | сигнализация демонстрации экрана для своего WebRTC |
| `Admin()` | `sdk/admin` | выгнать, забанить, перетащить; аккаунты, каналы, аудит, пароль сервера, права на файлы |
| `Diag()` | `sdk/diag` | статистика сети и голоса, уровни микрофона, журнал событий |

Интерфейсы звука — в `sdk/device`, для удобства они же доступны в `sdk`
(`sdk.AudioDevice`, `sdk.NullAudio`).

Все методы `Client` и подпакетов потокобезопасны. Методы с `context.Context`
обращаются к серверу и ждут ответа; остальные возвращаются сразу.

## Config: данные, звук, ключ

```go
client, err := sdk.New(sdk.Config{
	DataDir:  "/var/lib/mybot",    // обязательно
	Audio:    sdk.NullAudio{},      // обязательно
	Identity: nil,                  // nil: ключ в DataDir/client.seed
	Logger:   log.Default(),        // nil: диагностика не пишется
})
```

**DataDir** — приватный каталог клиента. В нём лежат:

- `client.seed` — ключ клиента (если не задан `Identity`);
- `voice-pins.json` — закреплённые ключи серверов;
- `settings.json` — имя, язык, настройки звука, громкости участников, история
  серверов, ключи медиасерверов;
- `file-queue.json` и `file-staging/` — очередь передач файлов.

**Сохраняйте DataDir между запусками.** Сервер узнаёт клиента по 32-байтному ключу
Ed25519, а не по паролю: тот же ключ — тот же аккаунт с его правами, банами и личной
перепиской. Новый каталог — новый пользователь. Не открывайте один каталог двумя
клиентами одновременно: они перезапишут настройки друг друга.

**Audio** — микрофон и динамик:

- `sdk.NullAudio{}` — без звука: бот не слышит и не говорит, но видит, кто говорит, и
  пользуется чатом. Cgo для такого клиента не нужен.
- Свой `sdk.AudioDevice` — для бота, который передаёт голос (например, проигрывает
  голосовые сообщения из Telegram в канал). Формат всегда
  `sdk.DefaultAudioFormat()`: 16 бит, моно, 48 кГц, кадр 20 мс (960 сэмплов).

```go
type AudioDevice interface {
	OpenRecorder(AudioFormat) (Recorder, error) // начало голосовой сессии
	OpenPlayer(AudioFormat) (Player, error)
}

type Recorder interface {
	Read(samples []int16) (int, error) // блокирует, пока не заполнит samples
	Close() error                      // должен прервать ожидающий Read
}

type Player interface {
	Write(samples []int16) error  // блокирует, пока буфер выхода полон
	SetDeafened(bool) error       // пользователь выключил звук: сбросить буфер
	Close() error                 // должен прервать ожидающий Write
}
```

`Recorder` может дополнительно реализовать `sdk.CaptureAvailability`
(`Available`, `SetAvailabilityHandler`): тогда при пропаже микрофона сессия не
рвётся, а перестаёт отправлять голос.

**Identity** — где хранить ключ, если файл в `DataDir` не подходит (секрет-хранилище,
переменная окружения):

```go
type IdentityStore interface {
	LoadSeed() ([]byte, error) // nil, nil — ключа ещё нет, SDK создаст и сохранит
	SaveSeed(seed []byte) error
}
```

`sdk.FileIdentityStore{Path: "..."}` хранит ключ в файле в формате десктопа
(base64). Через него можно запустить бота с ключом, созданным заранее.

## Подключение и состояние

```go
err := client.Connect(sdk.ConnectOptions{
	Name:             "Bot",              // пустое — сохранённое имя
	Server:           "203.0.113.5:9000", // "IP" (порт 9000), "IP:port", "[IPv6]:port"
	Password:         "",                 // пароль сервера, если он есть
	SkipHistory:      true,               // не записывать сервер в историю
	MinServerVersion: "",                 // например "1.2.0": отказать старым серверам
})
```

`Connect` только начинает подключение и возвращается сразу. Результат видно в
состоянии:

| Метод | Что делает |
|---|---|
| `State() sdk.State` | снимок состояния: статус, сервер, свой ID, каналы, участники, экраны, звук |
| `Subscribe(ctx) (<-chan struct{}, func())` | сигнал на каждое изменение; сигналы сливаются — после каждого читайте `State()` |
| `SubscribeMembers(ctx)` | кто-то вошёл в ваш канал (`sdk.MemberEvent`) |
| `LastError() string` | почему закончилось последнее подключение |
| `Wait(ctx) error` | ждать, пока текущее подключение закончится |
| `JoinChannel(ctx, channelID)` | перейти в канал |
| `NetworkChanged(ctx)` | переподключиться на новом сокете (смена сети) и вернуться в канал |
| `Disconnect(ctx)`, `Close(ctx)` | отключиться; закрыть клиент навсегда |

Статусы `State.Status`: `StatusDisconnected`, `StatusConnecting`, `StatusConnected`,
`StatusReconnecting`. После обрыва клиент сам переходит в `reconnecting`,
восстанавливает сессию и возвращается в прежний канал. Отказ сервера (неверный
пароль, бан, нет мест) заканчивается `disconnected`, причина — в `LastError()`.

`State.Fresh` становится `true`, когда после (пере)подключения пришло полное
состояние сервера. До этого списки каналов и участников могут быть прежними.

Состояние меняется часто: каждый раз, когда кто-то начинает или заканчивает
говорить. Бот, которому нужен только чат, сравнивает `State.ChatRevision` с
прошлым значением и игнорирует остальные изменения.

**Смена ключа сервера.** Если сервер представил другой ключ, чем при прошлом
подключении, подключение ждёт, а `PendingServerKey()` возвращает старый и новый
отпечатки. Принять новый ключ — `TrustServerKey(endpoint, newFingerprint)`,
отказаться — `Disconnect`. Бот без человека обычно отказывается и пишет об этом в лог:
ключ меняется при переустановке сервера, но так же выглядит и подмена.

**Настройки клиента:** `Preferences()`, `SetDisplayName`, `SetLocale`
(`ru`, `en`, `ky`), `FlushPreferences()`. SDK сохраняет их в `settings.json` сам,
через 400 мс после изменения, и окончательно — при `Close`.

## Чат

```go
channel := chat.Target{Kind: chat.Channel, ID: int64(state.ChannelID)}
direct := chat.Target{Kind: chat.Direct, ID: userID}

page, err := client.Chat().Send(ctx, channel, "текст")          // отправить
page, err = client.Chat().History(ctx, channel, 0)              // последние сообщения
page, err = client.Chat().Dialogs(ctx)                          // личные диалоги
page, err = client.Chat().MarkRead(ctx, direct, lastMessageID)  // отметить прочитанным
```

Писать в канал можно только в тот, где вы сейчас находитесь; личные сообщения —
любому пользователю по его `UserID` (поле участника в `State.Participants`).

**Новые сообщения** не приходят событием. Когда меняется `State.ChatRevision`,
запросите сообщения новее последнего известного ID:

```go
page, err := client.Chat().Do(ctx, chat.Request{
	Operation: chat.History,
	Target:    channel,
	Cursor:    lastID, // последнее обработанное сообщение
	Forward:   true,   // новее cursor, по возрастанию ID
})
for _, m := range page.Messages {
	lastID = max(lastID, m.ID)
	// m.SenderID == state.UserID — это ваше сообщение
}
// повторяйте с новым lastID, пока страница не придёт пустой
```

`History(ctx, target, 0)` отдаёт последнюю страницу, а `page.LatestID` — ID самого
нового сообщения: с него удобно начинать, чтобы не обрабатывать старую историю.

Страница истории — до 17 сообщений, меньше, если сообщения длинные. Догоняя
новые сообщения, запрашивайте страницы, пока не придёт пустая: для `History` сервер
сейчас выставляет `HasMore` только когда обрезал страницу по размеру пакета.

`Do` выполняет любую операцию:

| `Operation` | Поля `Request` | Что делает |
|---|---|---|
| `Send` | `Target`, `ClientID`, `Text`, `AttachmentIDs` | отправить; одинаковый `ClientID` (32 hex-цифры, `chat.NewClientID()`) не задвоит сообщение при повторе |
| `History` | `Target`, `Cursor`, `Forward` | страница: `Forward: false` — старше `Cursor` (0 — последние), `true` — новее |
| `Changes` | `Target`, `Cursor`, `Forward` | `Forward: false` — правки, удаления и реакции после ревизии `Cursor`; `true` с `Cursor: 0` — текущая ревизия |
| `Dialogs` | — | личные диалоги с числом непрочитанных |
| `Read` | `Target`, `Cursor` | прочитано до сообщения `Cursor` |
| `Delete` | `Target`, `Cursor` | удалить сообщение |
| `DeleteFile` | `Target`, `Cursor`, `AttachmentIDs` | удалить из сообщения одно вложение |
| `React` | `Target`, `Cursor`, `Text`, `Forward` | поставить (`true`) или снять реакцию-эмодзи |
| `Pin` | `Target`, `Cursor`, `Forward` | закрепить или открепить |
| `Pins` | `Target`, `Cursor`, `Forward` | `Forward: true` — ID закреплённых, иначе страница закреплённых |

`Request.Context` (значение `Chat().Context()`) делает запрос ошибочным, если сервер
или аккаунт сменились: так кэш сообщений одного сервера не смешается с другим.

`chat.ValidateText(text)` проверяет текст до отправки. `Chat().MessageReceived()`
играет сигнал входящего сообщения — только клиентам со звуком.

## Файлы

Передачи идут в фоне, переживают переподключение и перезапуск программы.

| Метод `Files()` | Что делает |
|---|---|
| `Upload(target, path) (Task, error)` | загрузить файл с диска |
| `BeginUpload(ctx)` → `WriteUpload(stageID, offset, data)` → `FinishUpload(stageID, target, name)` | загрузить из памяти (например, файл, скачанный из Telegram); `CancelUpload` — отмена |
| `Download(ctx, attachmentID, path) (Task, error)` | скачать вложение в файл |
| `Control(taskID, action)` | `files.Pause`, `files.Resume`, `files.Cancel`, `files.Remove` |
| `List() []Task`, `Subscribe(ctx)` | передачи и сигнал об их изменении |
| `Metadata(ctx, ids...)` | описание вложений (до 64) |
| `Preview(ctx, id)`, `Image(ctx, id)` | JPEG-эскиз; изображение целиком (до 32 МиБ), проверенное по хешу |
| `Limits(ctx)` | лимиты сервера; ошибка — передача файлов на сервере выключена |

Отправка файла в чат: `Upload` → дождаться `Task.State == "ready"` (через
`Files().Subscribe`) → `Chat().Send(ctx, target, text, task.AttachmentID)`. В
сообщении не больше `files.MaxAttachments` (4) вложений.

Состояния `Task.State`: `queued`, `running`, `paused`, `verifying`, `ready`, `done`,
`cancelled`, `error`.

## Голос и звуки

Для клиента со звуком (`Audio` — не `NullAudio`):

| `Voice()` | |
|---|---|
| `SetMuted`, `SetDeafened` | микрофон; весь звук (сохраняется) |
| `SetAway`, `ToggleAway`, `Wake` | «Отошёл»; позвать участника сигналом |
| `SetMuteOnAway`, `SetDeafenOnAway` | выключать микрофон или звук на время «Отошёл» |
| `ParticipantVolume`, `SetParticipantVolume` | громкость участника 0…`voice.MaxParticipantVolume` (9), 1 — как есть |
| `SetRememberVolumes` | запоминать громкости по аккаунтам |
| `SetMicrophoneGain` | усиление 0…`voice.MaxMicrophoneGain` (2) |
| `SetNoiseSuppression`, `SetNoiseStrength` | RNNoise и его сила 0…1 |
| `SetVADEnabled`, `SetVADMode`, `SetVADSensitivity` | голосовой порог: `voice.VADModeLevel`, `VADModeVAD`, `VADModeHybrid` |
| `SetVoiceReserveKiB` | полоса для голоса при передаче файлов, 1…1048576 КиБ/с |
| `TestMicrophone(ctx)`, `StopMicrophoneTest` | проверка микрофона без подключения; уровни — `Diag().AudioMeter()` |

`Sound()`: `SetPack` (`sound.PackShort`, `PackSoft`, `PackLow`, `PackDouble`,
`PackSignal`), `SetVolume`, `SetCue` (ID — `sound.Cues()`), `SetAnnouncements`,
`Preview`, `PreviewAnnouncements`, `Play`/`Lead` — сигналы своих переключателей
для клиентов, которые рисуют кнопки сами.

## Модерация и администрирование

Права — битовая маска `State.Permissions`: `admin.PermissionKick`, `PermissionBan`,
`PermissionDrag`, `PermissionAdmin`, `PermissionOwner`. Сервер проверяет права на
каждую операцию; бот получает их, как любой пользователь, от администратора сервера.

| `Admin()` | |
|---|---|
| `Kick`, `Ban`, `Move` | по ID сессии участника |
| `Accounts(ctx, cursor)` | аккаунты постранично; `page.Next == 0` — последняя страница |
| `SetPermission`, `SetJoinLevel`, `SetBan`, `DeleteAccount` | управление аккаунтом |
| `Audit(ctx, cursor)` | журнал администрирования |
| `CreateChannel`, `UpdateChannel`, `SetChannelJoinLevel`, `DeleteChannel` | каналы; `admin.Channel{Application: admin.ChannelVoice или ChannelMusic}` |
| `ServerPassword`, `SetServerPassword` | пароль сервера (только владелец) |
| `FileRights`, `FileSettings` | права и настройки передачи файлов |

## Демонстрация экрана

`Screen()` передаёт только сигнализацию: видео идёт по WebRTC между вашей программой
(например, через `github.com/pion/webrtc`) и медиасервером Sonoryx.

1. `Identity(ctx)` — ключ медиасервера. При первом подключении к серверу покажите
   `Fingerprint` и вызовите `Trust(ctx, identity)`.
2. `Share(ctx, offer)` → ID потока и answer; `StopSharing`.
3. `Watch(ctx, streamID, subscriberID, offer)` → answer, поток — из
   `State.ScreenStreams`; `StopWatching`.
4. `Capabilities(ctx)` — кодеки и лимиты сервера (JSON).

## Личные сообщения

Пакет `sdk/network/friends` работает отдельно от `sdk.Client`: подключение к пространству не нужно. Аккаунт на сервере должен уже существовать, то есть к его пространству нужно хотя бы раз подключиться.

```go
server, err := voice.Servers().NetworkAddress("203.0.113.5:9000") // voice — *sdk.Client
me, err := friends.Open(friends.Config{
	DataDir: dataDir, // тот же, что у sdk.Client
	Event: func(e friends.Event) {
		if e.Kind == friends.EventMessage && !e.Message.Mine {
			fmt.Println(e.Message.Text)
		}
	},
})
defer me.Close()
err = me.AddServer(server)
err = me.AddContact("sono:…", "Игорь")
message, err := me.Send("sono:…", "Привет!")
```

- Сообщение сохраняется до отправки. Программу можно закрыть: оно уйдёт после следующего `Open`.
- Статусы: `waiting`, `sent` (сохранил Mailbox), `delivered`, `failed` (30 дней без подтверждения, есть `Resend`).
- Сообщения незнакомых приходят от контакта с состоянием `request`. `AddContact` принимает запрос, `RemoveContact` отклоняет. `SelfName` никто не проверял.
- `Backup` и `Restore` переносят ключ, контакты и серверы, но не историю. Перед `Restore` закрой оба клиента.
- `State().Replaced`: ключ работает на другом устройстве. `TakeOver` возвращает работу сюда.

## Диагностика и журнал

| `Diag()` | |
|---|---|
| `Stats()` | пинг, потери (доли 0…1), восстановленные кадры, кадры в пакете |
| `AudioMeter()` | уровни микрофона: вход, после шумоподавления, отправлено |
| `Events(after)`, `SubscribeEvents(ctx)` | журнал событий с `Sequence` больше `after` |

У события есть `Code` и `Params` для своего текста и готовое русское `Message`.
Коды — константы `diag.Event*`: `EventConnecting`, `EventConnected`, `EventRestored`,
`EventDisconnected`, `EventFailed`, `EventServerUnreachable`, `EventConnectionLost`,
`EventServerKeyChanged`, `EventServerKeyTrusted`, `EventChannelDenied`,
`EventChannelJoinFailed`, `EventAudioDevice`, `EventParticipantNotice`,
`EventChannelNotice`, `EventServerNotice`.

## Ошибки

| Ошибка | Значение |
|---|---|
| `sdk.ErrNotConnected` | операция требует подключения |
| `sdk.ErrAlreadyConnected` | `Connect` при активном подключении |
| `sdk.ErrClosed` | клиент закрыт |
| `sdk.ServerErrorMessage(err)` | текст отказа сервера, если `err` — отказ (нет прав, неверные данные) |
| `voice.ErrMicrophoneBusy` | проверка микрофона во время разговора |
| `servers.ErrUnknown` | адреса нет в истории |
| `screen.ErrUntrusted`, `ErrExpired`, `ErrKeyChanged` | ключ медиасервера не подтверждён, устарел или снова сменился |

Проверяйте их через `errors.Is`. Строка `LastError()` может содержать коды сервера:
`server-password-required`, `server-password-incorrect`, `server is full`,
`too many sessions`, `too many new accounts`, `too many authentication`.

## Пример: бот-эхо

[sdk/examples/echobot](../sdk/examples/echobot/main.go) — бот без звука, который
отвечает в своём канале и в личных сообщениях тем же текстом. Около 240 строк,
только публичные пакеты SDK.

```powershell
go run ./sdk/examples/echobot -server 203.0.113.5:9000 -name EchoBot -channel Lobby
```

| Флаг | По умолчанию | |
|---|---|---|
| `-server` | — | адрес сервера (обязателен) |
| `-name` | `EchoBot` | имя |
| `-password` | `""` | пароль сервера |
| `-channel` | `""` | имя или ID канала; пусто — канал по умолчанию |
| `-data` | `echobot-data` | каталог ключа и настроек |
| `-prefix` | `echo: ` | текст перед ответом |

Что в нём стоит посмотреть:

- **реакция только на чат:** бот читает сообщения, лишь когда изменился
  `State.ChatRevision` или канал;
- **без старой истории:** в новом канале он запоминает `page.LatestID` и отвечает
  только на то, что пришло после;
- **постранично:** `History` с `Forward: true` от последнего обработанного ID, пока
  не придёт пустая страница;
- **личные сообщения:** `Dialogs` → непрочитанные → ответ → `MarkRead`;
- **не отвечает себе** (`SenderID == State.UserID`);
- **повтор:** сообщение считается обработанным только после успешного ответа, так что
  ответ на него будет отправлен при следующем изменении;
- **вход в канал** — после каждого переподключения, по имени или ID.

Тест `sdk/examples/echobot/main_test.go` запускает настоящий сервер в процессе и
проверяет ответы в канале и в личке.

## Мост в Telegram

Мост — тот же бот, у которого вместо эха вторая сторона. Схема:

```go
// Sonoryx → Telegram: новые сообщения канала, как в echobot.
for _, m := range page.Messages {
	if m.SenderID != state.UserID {
		telegram.Send(chatID, m.SenderName+": "+m.Text)
	}
}

// Telegram → Sonoryx: сообщение из Telegram в текущий канал бота.
func onTelegramMessage(from, text string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	state := client.State()
	target := chat.Target{Kind: chat.Channel, ID: int64(state.ChannelID)}
	_, err := client.Chat().Send(ctx, target, from+": "+text)
	if errors.Is(err, sdk.ErrNotConnected) {
		// переподключение: сохраните сообщение и отправьте позже
	}
}
```

Что учесть:

- **Свои сообщения.** Ответы моста в Sonoryx приходят и в его собственную историю —
  отсекайте по `SenderID == State.UserID`, иначе сообщение уйдёт обратно в Telegram.
- **Повторы.** Если отправка в Sonoryx не дошла из-за обрыва, повторите её с тем же
  `ClientID` (`chat.Request{Operation: chat.Send, ClientID: …}`): сервер не создаст
  дубль.
- **Файлы и фото.** Скачанный из Telegram файл отправляется через
  `Files().BeginUpload` / `WriteUpload` / `FinishUpload` без записи на диск; вложения
  Sonoryx в Telegram — через `Files().Download` или `Files().Image`.
- **Голосовые сообщения.** Нужна своя реализация `AudioDevice`: декодировать Ogg/Opus
  из Telegram в PCM 48 кГц моно и отдавать через `Recorder.Read` кадрами по 20 мс.
- **Участники.** Кто в канале и кто говорит — `State.Participants`; вход в канал —
  `SubscribeMembers`.
- **Права.** Чтобы мост мог модерировать, администратор сервера выдаёт права его
  аккаунту (ключу из `DataDir`).

## Сборка, версии, лицензия

- **Cgo.** Клиент с `NullAudio` собирается без cgo (`CGO_ENABLED=0`), в том числе
  кросс-компиляцией под Linux. Шумоподавление RNNoise требует cgo; без него голос
  проходит без обработки, что сообщает `voice.NoiseSuppressionAvailable()`.
- **Платформы.** SDK собирается под Linux, macOS и Windows (проверка — `task sdk:check`
  в репозитории).
- **Версии.** До 1.0 API может меняться между версиями: фиксируйте тег и читайте
  изменения перед обновлением. Сервер сообщает свою версию в `State.Server.Version`;
  `ConnectOptions.MinServerVersion` отказывает серверам старее нужной.
- **Лицензия.** MIT; сторонние компоненты (Opus, RNNoise и другие) перечислены в
  `THIRD_PARTY_NOTICES.md`.
