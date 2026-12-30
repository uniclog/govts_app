# Сборка, деплой и ручной запуск Sonoryx

## Локальный запуск на Windows

Запускайте команды из корня репозитория. Для стенда нужны Go, Node.js, C-компилятор для шлюза и Edge или Chrome. Для первой генерации HTTPS-сертификата используется OpenSSL, в том числе из Git for Windows.

```powershell
# Сборка веб-клиента, локальный конфиг и сертификат
powershell.exe -NoProfile -File .\scripts\web-local.ps1 -Mode Prepare

# Терминал 1 — сервер
powershell.exe -NoProfile -File .\scripts\web-local.ps1 -Mode Server

# Терминал 2 — шлюз, после запуска сервера
powershell.exe -NoProfile -File .\scripts\web-local.ps1 -Mode Gateway

# Терминал 3 — отдельный профиль браузера
powershell.exe -NoProfile -File .\scripts\web-local.ps1 -Mode Browser
```

Веб-клиент открывается на [https://127.0.0.1:8443](https://127.0.0.1:8443). Режим `Browser` использует ключ локального сертификата в отдельном профиле браузера. Импорт сертификата в Windows не нужен. Для десктопа запустите `npm run dev:desktop` в отдельном терминале и подключитесь к `127.0.0.1:19000`.

Весь `bin/` исключён из Git. `bin/web-local/web`, журналы и готовые Linux-сборки можно удалить и создать заново. Если нужны данные стенда, сохраните папку `bin/web-local/`. В ней находятся SQLite, файлы, ключи, профили шлюза и профиль браузера. Для чистого стенда остановите локальные процессы, удалите `bin/web-local/` и снова запустите `Prepare`. Исходники запуска лежат в `scripts/web-local.ps1` и `scripts/web-local-key.cjs`.

## С Windows через сценарии

Запускайте команды из корня репозитория. Для сборки нужны Go, а для веб-релиза ещё Node.js, Zig и `tar`. Деплой использует SSH.

| Компонент | Сборка | Деплой |
| --- | --- | --- |
| Сервер Sonoryx | `npm run build:server` | `npm run deploy:server` |
| Веб-шлюз | `npm run build:gateway` | `npm run deploy:gateway` |
| Веб-клиент | `npm run build:web` | `npm run deploy:web` |
| Веб-шлюз и веб-клиент | `npm run build:webgateway` | `npm run deploy:webgateway` |
| Desktop | `npm run build:desktop` | GitHub Releases |
| Сервер, веб-шлюз, веб-клиент и Desktop | `npm run build-all` | `npm run deploy-all` для сервера и веб-релиза |

На Windows x64 полная сборка создаёт `bin/Sonoryx.exe` с RNNoise и AEC3. Скрипт [pack-desktop.ps1](pack-desktop.ps1) скачивает UPX, проверяет контрольную сумму и упаковывает EXE до 15 МБ. При выборе LocalVQE клиент загружает подписанный `LocalVQE.dll` из релиза своей версии. Для сборки библиотеки отдельно запустите `powershell -NoProfile -File scripts/localvqe/prepare.ps1`. Для Desktop нужны MinGW (GCC и G++), CMake и Ninja.

В GitHub Releases основной клиент публикуется как `SRX64.exe`. Для ручной загрузки доступен `Sonoryx-standalone.exe` со встроенными LocalVQE и моделью. В этой версии обновления устанавливаются вручную со страницы релиза.

Перед первым веб-деплоем [настройте HTTPS и установите systemd-сервис](../apps/webgateway/README.md#сборка-и-запуск). Первый веб-релиз разворачивайте целиком. Деплой по отдельности использует второй компонент из текущего веб-релиза и перезапускает шлюз. `deploy-all` сначала обновляет Sonoryx, затем веб-релиз.

Постоянный IPv4 и SSH-пользователь задаются один раз в [deploy-target.ps1](deploy-target.ps1). Для разового деплоя на другой адрес:

```powershell
npm run deploy-all -- -ServerIp 203.0.113.10
```

Этот адрес используется для SSH обоих компонентов и как публичный IP для WebRTC Sonoryx. Отдельный `deploy-server.ps1` принимает `-PublicIp`, если адрес для WebRTC отличается от адреса SSH.

Команда `npm run deploy-all -- -network-bootstrap` явно включает роль bootstrap. Без параметра она включается автоматически для основного сервера. Для нового bootstrap добавьте его адрес и ключ в общий список узлов.

Панель Sono-Net по умолчанию слушает только `127.0.0.1:19100` на сервере. Чтобы открыть её на своём компьютере, запустите `ssh -N -L 19100:127.0.0.1:19100 user@server` и перейдите на http://127.0.0.1:19100. Выбрать другой порт можно командой `npm run deploy-all -- -NetworkPanelPort 19101`. Значение `0` отключает панель.

Команды `powershell.exe -File .\scripts\build-server.ps1` и `powershell.exe -File .\scripts\deploy-server.ps1` тоже доступны. Десктоп собирается через `npm run build:desktop` и получает подписанные обновления из GitHub Releases. Версии приложений заданы в [version.json](../version/version.json).

## Ручной запуск на Linux после копирования файлов

На Windows соберите артефакты и скопируйте их на хост. Замените `SERVER_HOST` своим доменом или IP.

```powershell
npm run build-all
$target = 'admin@SERVER_HOST'
scp bin/sonoryx-server bin/sonoryx-webgateway-linux-amd64.tar.gz configs/webgateway.example.json "${target}:~/"
ssh $target
```

Команды ниже предполагают Linux amd64 и существующий каталог `/opt/sonoryx` с правом записи. На Linux достаточно готовых файлов. Для запуска в переднем плане оставьте SSH-сессию открытой. Чтобы отключиться от SSH и оставить процесс работать, запустите его в `tmux`. Перед ручной заменой работающего компонента остановите его штатно и дождитесь завершения.

**Сервер Sonoryx.** Если он уже работает и нужен только веб, переходите сразу к шлюзу. При ручном обновлении используйте действующие `server.json`, базу, ключи и параметры запуска. Пример с портами из `deploy-server.ps1`:

```sh
cd /opt/sonoryx
install -m 0755 ~/sonoryx-server ./sonoryx-server.manual
./sonoryx-server.manual -config server.json -db sonoryx.db \
  -port 9000 -file-port 9001 -media-port 9002 \
  -media-min-port 20000 -media-max-port 20100 -media-advertised-ip PUBLIC_IP \
  -voice-redundancy -voice-uplink-redundancy -public-status -media-adaptive-bitrate
```

Замените `PUBLIC_IP` публичным IP сервера. Для новой установки возьмите за основу [пример server.json](../configs/server.example.json).

**Веб-шлюз и статика.** На том же хосте распакуйте архив и запустите шлюз:

```sh
cd /opt/sonoryx
mkdir -p webgateway/manual
cd webgateway
tar -xzf ~/sonoryx-webgateway-linux-amd64.tar.gz -C manual
chmod 0755 manual/sonoryx-webgateway
cp -n ~/webgateway.example.json webgateway.manual.json
```

В `webgateway.manual.json` задайте `webRoot` как `manual/web`, `stateDir` как путь к постоянному каталогу данных и `server` как `127.0.0.1:9000`. Укажите действующий `serverKey`, файлы TLS-сертификата и ключа, а для прямого доступа задайте `listen` как `0.0.0.0:8443` и `origin` как `https://ВАШ_ДОМЕН:8443`. Настройте `mediaFingerprint`, если нужна демонстрация экрана. Если Sonoryx защищён паролем, задайте `serverPasswordEnv` и передайте пароль через указанную переменную окружения. При переходе с автоматического деплоя сохраните существующий `stateDir`, чтобы сохранить профили и настройки. [Поля конфигурации](../apps/webgateway/README.md#сборка-и-запуск)

```sh
./manual/sonoryx-webgateway -config webgateway.manual.json
```

Откройте в браузере адрес из `origin`. Для прямого подключения откройте на хосте TCP-порт HTTPS и UDP-диапазон WebRTC шлюза (`21000–21100` в примере конфигурации). Шлюз сам отдаёт веб-клиент из `manual/web`.
