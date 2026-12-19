# Sonoryx для Android

Клиент голосового сервера Sonoryx. Логика связи, шифрование, кодек и
шумоподавление живут в `sonoryx.aar` (Go SDK); приложение отвечает за интерфейс,
микрофон и динамик. API описан в `README.md` внутри `android-sdk.zip`.

## SDK

`npm run build:android` в корне репозитория собирает SDK из Go-ядра и кладёт
`sonoryx.aar` и `sonoryx-sources.jar` в `app/libs/`. После правок в Go запустите его
снова. Можно и взять их из `android-sdk.zip` в релизе. Папка `app/libs/` в git не попадает.

## Сборка

Откройте папку в Android Studio или из терминала:

```powershell
.\gradlew.bat assembleDebug
```

APK лежат в `app/build/outputs/apk/debug/`, по одному на архитектуру: для телефона
`app-arm64-v8a-debug.apk`, для эмулятора `app-x86_64-debug.apk`, `app-universal-debug.apk`
подходит всем, но весит втрое больше. Тесты: `.\gradlew.bat testDebugUnitTest`.

Релиз: `.\gradlew.bat assembleRelease`. Чтобы он был подписан, положите рядом
`keystore.properties` (`storeFile`, `storePassword`, `keyAlias`, `keyPassword`); файл
и ключи в `.gitignore`. Без него получится `app-*-release-unsigned.apk`.

Версия: поле `apps.android` в `version/version.json`
(`versionCode` выводится из неё: `0.1.0` → `1000`). Для нового релиза поднимите его.

В релизе GitHub (`.github/workflows/release.yml`, тег `v*`) CI собирает SDK и APK из
того же коммита, задача `sign-android` подписывает их ключом из секретов окружения
`release` (`ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`,
`ANDROID_KEY_PASSWORD`), в релиз попадают `Sonoryx-arm64-v8a.apk` и
`Sonoryx-armeabi-v7a.apk`.

Нужны JDK 17+ и Android SDK
с платформой **Android 37.1** (её требует Compose 1.13; путь к SDK лежит в
`local.properties`, Android Studio создаёт его сама).

Сервер на эмуляторе — адрес `10.0.2.2:9000` (это `127.0.0.1` компьютера).
На Android 17 подключение к адресам локальной сети (10.x, 192.168.x) требует
разрешения `ACCESS_LOCAL_NETWORK`: приложение спрашивает его перед подключением.
Без него отправка падает с `operation not permitted`, и сервер выглядит недоступным.

## Устройство

| Файл | Что делает |
|---|---|
| `SonoryxApp.kt` | один клиент SDK и репозитории на процесс, уведомления |
| `voice/VoiceRepository.kt` | владеет `Client`, превращает `Listener` в `StateFlow`, режим звука, смена сети |
| `voice/AndroidAudioDevice.kt` | микрофон и динамик на AudioRecord / AudioTrack (PCM 48 кГц, кадр 20 мс) |
| `voice/VoiceService.kt` | foreground service типа microphone (+ mediaProjection при показе экрана): разговор не рвётся в фоне |
| `voice/Models.kt` | JSON-форматы SDK (State, Channel, Participant…) |
| `voice/AudioRouter.kt` | громкая связь, разговорный динамик, Bluetooth и проводные наушники; гарнитура включается сама |
| `voice/KeystoreSeed.kt` | ключ клиента, обёрнутый ключом Android Keystore; старый `client.seed` переносится |
| `files/` | очередь файлов SDK: отправка из content://, метаданные, превью, копия в «Загрузки» |
| `screen/ScreenRepository.kt` | экраны через libwebrtc: просмотр и показ (MediaProjection), ключ медиасервера |
| `voice/WakeGate.kt` | лимит «Разбудить», как `wakeLimit.ts` в вебе |
| `chat/ChatRepository.kt` | история, отправка с повтором, реакции, закрепы, личные переписки |
| `data/AppSettings.kt`, `data/Notifier.kt` | тема и размер текста; уведомления в фоне |
| `ui/theme/` | палитры веба (6 тем), иконки, `SonoryxTheme` |
| `ui/components/` | общие элементы: аватар, карточки, поля, кнопки дока |
| `ui/lobby/` | вход с недавними серверами и экран подключения с журналом |
| `ui/workspace/` | 3 вкладки со свайпом (каналы, голос, чат); `Chrome.kt`: шапки страниц, панель звонка, вкладки, выбор вывода звука; настройки по шестерёнке |
| `ui/chat/` | чат канала, личные сообщения, события; вложения, просмотр фото, передачи |
| `ui/screen/` | окно просмотра экрана, карточки «показывает экран», подтверждение ключа |
| `ui/settings/` | тема, размер текста, микрофон, шумоподавление, порог, звуки |
| `ui/MainActivity.kt` | выбор экрана и диалог смены ключа сервера |

## Что дальше

- Остальные настройки (этап 5): проверка микрофона, язык, озвучка, запоминание громкостей.
- Администрирование (этап 6): аккаунты, каналы, журнал, пароль сервера.
- Звук при показе экрана (AudioPlaybackCapture) и выбор качества.
- Проверка Android в `pr-tests.yml` (только при изменениях в `apps/android/`).
