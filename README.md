# rtv — Samsung Smart TV remote: Android app and Telegram bot

Control a Samsung Smart TV from an **Android app** (no accounts, no server) or from a **Telegram bot** with an inline keyboard remote and a web UI.

**Android app:** download [`rtv-remote.apk`](https://github.com/sergey-telpuk/rtv/releases/latest/download/rtv-remote.apk) — see the [Russian install guide](#android-приложение-rtv-remote--установка).

**Live demo (built-in mock TV, no backend required):** https://sergey-telpuk.github.io/rtv/

**Android phone at home (Termux):** `pkg upgrade -y && pkg install -y curl && curl -fsSL https://raw.githubusercontent.com/sergey-telpuk/rtv/main/scripts/termux-install.sh | bash` — see the [Russian setup guide](#установка-на-android-телефон-termux--инструкция-на-русском).

## Features

- **Android remote app** (`android/`): finds the TV on Wi-Fi (SSDP and a subnet scan), pairs once, then works as a full remote with YouTube launch and search. No Telegram or server needed; the APK is built in GitHub Actions and attached to releases.

- **Web remote**: a drawn TV preview (power, channel, volume bar, mute, input source, on-screen key toasts) above a realistic remote (power, volume, mute, channels, D-pad + OK, back, home, menu, source, YouTube, video search). Served by the bot itself on the home network — `/web` replies with a personal link. Optionally a Telegram Mini App (needs HTTPS), and published to GitHub Pages with a built-in demo TV.
- **Runs on an Android phone** in Termux: static release binaries, a one-line installer, wake lock and autostart via Termux:Boot.
- **Inline remote control keyboard**: Power, Source, Mute, Volume `+/-`, Channel `+/-`, directional arrows, `OK`, `Back`, `Home`, `Menu`, `YouTube`.
- **YouTube**: open the YouTube app on the TV, or search videos (`/yt <query>` in the bot, 🔍 **Search** in the web remote) and play the chosen one on the TV. Search works without an API key; set `YOUTUBE_API_KEY` to use the official YouTube Data API instead.
- **Bot commands**:
  - `/start` — welcome message and open remote;
  - `/remote` — open the inline remote control;
  - `/yt <query>` — search YouTube and play a result on the TV;
  - `/web` — personal link to the web remote (same Wi-Fi as the TV);
  - `/help` — show usage and pairing instructions.
- **Access control**: restricted to Telegram user IDs listed in `ALLOWED_USER_IDS`.
- **Pluggable `tv.Controller` interface**:
  - `samsung` *(primary, default)* — Samsung Smart TV network driver using the Tizen WebSocket API (`wss://<ip>:8002` with automatic token pairing, or `ws://<ip>:8001`);
  - `samsung_encrypted` — 2014–2015 Samsung H/J series (Orsay) encrypted PIN pairing on port `8080` (`/ws/pairing`) and encrypted socket.io commands on port `8000`;
  - `samsung_legacy` — TCP remote protocol on port `55000` for older pre-Tizen Samsung Smart TVs (C/D/E/F series, and as a fallback for H/J models);
  - `mock` — in-memory TV emulator for local development and unit tests without hardware.

---

## Android-приложение RTV Remote — установка

Обычное Android-приложение-пульт. Оно само находит телевизор Samsung в вашей Wi-Fi-сети и управляет им напрямую. Telegram, аккаунты, серверы и Termux не нужны.

**Установка в 3 шага**

1. На телефоне откройте ссылку [rtv-remote.apk](https://github.com/sergey-telpuk/rtv/releases/latest/download/rtv-remote.apk) и скачайте файл. Это [последний релиз](https://github.com/sergey-telpuk/rtv/releases/latest).
2. Откройте скачанный файл. Android попросит разрешить установку из этого источника (браузера или «Файлов»): включите разрешение и нажмите «Установить».
3. Включите телевизор и запустите **RTV Remote**. Приложение найдёт ТВ в сети: нажмите на него в списке.
   - Для моделей **2016+ (Tizen)** и **2010–2013** на экране телевизора появится запрос «RTV Remote»: выберите **«Разрешить»** пультом от телевизора.
   - Для моделей **2014–2015 (серии H и J, например UE..H.. / UE..J..)** на экране ТВ появится **4-значный PIN-код**: введите его в приложении и нажмите **Pair**. Если PIN не появился, нажмите **Show PIN again**. Если сопряжение по PIN не сработает, попробуйте **Try legacy mode** (запасной протокол порта `55000`).
   - Статус **Connected** в заголовке появляется только после реального подтверждения связи с ТВ; при ошибке или недоступном ТВ отображается **Not connected**. Это нужно сделать один раз — сопряжение сохраняется.

**Что умеет приложение**

Пульт построен вокруг YouTube (детские мультики) и ничего лишнего не показывает.

- Вверху две большие кнопки: **YouTube** (открывает приложение на ТВ через DIAL) и **Smart Hub**. Smart Hub на ТВ 2014 года шлёт `KEY_CONTENTS`; если у вашего ТВ другая реакция, в **More** есть переключатель **Contents / Smart Hub / W-Link** (`KEY_CONTENTS` / `KEY_SMARTHUB` / `KEY_W_LINK`), выбор запоминается. ТВ не сообщает, что кнопка сработала, так что пробуйте по очереди.
- **Search**: поиск на YouTube прямо в приложении, у результата есть превью, название, канал и длительность. Нажатие запускает видео на ТВ. API-ключ не нужен.
- **Keyboard**: поле ввода с клавиатурой телефона (в том числе кириллица). Кнопка **Send**, переключатель **Send as I type**, **Backspace**, **Clear**, **Enter**. На моделях 2014–2015 (H/J) с PIN-сопряжением ввод текста экспериментальный, и если ТВ его не принимает, приложение честно об этом предупреждает.
- Крупные стрелки, **OK** и **Back**; **Rewind / Play / Pause / Fast-forward**; громкость и **Mute** (аппаратные кнопки громкости телефона тоже работают, пока приложение открыто). Кнопок каналов, Home и Source на главном экране нет.
- **Turn off TV** — маленькая кнопка с подтверждением вторым нажатием в течение 3 секунд.
  - На ТВ Orsay (2014, шифрованный драйвер и порт `55000`) сначала уходит `KEY_POWEROFF`. Если примерно через 1,5 секунды ТВ всё ещё отвечает по сети, приложение отправляет `KEY_POWER`.
  - В уведомлении написано, что именно отправлено и ответил ли ТВ после этого. Приложение не утверждает, что ТВ выключился: если ТВ игнорирует питание с телефона, выключите его своим пультом.
  - Включить ТВ по сети нельзя (Orsay/H-серия).
- **Таймер просмотра** (для ребёнка).
  - Перед запуском видео выбирается длительность: 15 / 30 / 45 / 60 минут или своя; значение по умолчанию запоминается. Таймер стартует вместе с запуском видео и отображается на главном экране обратным отсчётом с кнопками **Cancel** и **+5 min**.
  - Таймер считает Go-программа, он сохраняется на диск и переживает перезапуск приложения. За минуту до конца показывается предупреждение. По окончании приложение посылает `KEY_PAUSE`, `KEY_EXIT` и четыре раза `KEY_RETURN` (с паузой 0,7 с), а затем, если включено «Turn the TV off when the viewing timer ends» в **More**, выключает ТВ тем же способом, что кнопка питания.
  - В **More** есть отдельный **Sleep timer**, который только выключает ТВ.
  - Приложение Android дополнительно ставит будильник и (по желанию) удерживает процесс в фоне, чтобы таймер сработал при выключенном экране телефона.
- **History** (в **More**): список видео, запущенных из приложения, с превью, каналом и временем, по дням, с суммой за день.
  - **Важно:** видео, выбранные на самом ТВ, а также автоматически начавшиеся после запущенного вами, не отслеживаются. Время просмотра — оценка: до следующего запуска из приложения, до выключения ТВ, до остановки таймером или до конца видео (если длительность неизвестна, берётся не больше часа). История хранится только на телефоне, её можно очистить.
- **Viewing time** (в **More** и в History): примерно раз в минуту приложение проверяет, отвечает ли ТВ по сети, и показывает «ТВ включён сегодня / за неделю» и время последнего запуска YouTube из приложения. Это оценка. ТВ в режиме ожидания может продолжать отвечать на сетевые запросы, а Android может приостанавливать фоновые проверки, когда приложение закрыто или экран выключен, поэтому цифры могут отличаться от реальных.
- **More**: Source, Menu, Exit, Picture mode / Sound mode / Info (если ТВ их принимает), другие приложения DIAL (показываются только те, что ТВ действительно ответил, например Netflix или Browser), Sleep timer, **Screen mirroring** (системные настройки трансляции Android), **Send photo / video**, History и Viewing time.
- **Send photo / video** (DLNA/UPnP).
  - Приложение отдаёт выбранный файл ТВ по Wi-Fi: на телефоне поднимается файловый сервер, который выдаёт только папку отправленных файлов (с поддержкой перемотки), и ТВ получает команду `AVTransport` (SetAVTransportURI и Play). Есть панель **Now casting** с Pause / Play / ±10 с / Stop.
  - **Ограничения кодеков:** старые ТВ Samsung надёжно играют H.264 в MP4 и фото JPEG. HEVC (H.265), MKV, WebM и многие видео, снятые на телефон, могут не воспроизводиться или показать чёрный экран. Это ограничение самого ТВ.
- Сменить телевизор можно через шестерёнку в правом верхнем углу. Если ТВ не нашёлся, введите его IP вручную: на ТВ «Настройки → Общие → Сеть → Состояние сети → Настройки IP».

**Требования и ограничения**

- Android 8.0 или новее. Телефон и телевизор должны быть в одной Wi-Fi-сети.
- Поддерживаются Samsung Smart TV на Tizen (2016+), модели **2014–2015 годов (серии H и J, Orsay)** с шифрованным PIN-сопряжением (порты `8080`/`8000`) и модели 2010–2015 годов на Orsay с портом `55000` (включая серию H 2014 года, например `UE22H5600`, а также как запасной режим при сбое PIN). На моделях Orsay запуск YouTube и видео из поиска работает через DIAL (если на ТВ установлен YouTube и включён DIAL). На ТВ 2014 года с PIN-сопряжением (например `UE22H5600`) кнопка YouTube и поиск тоже работают через DIAL, а адрес DIAL приложение находит само (UPnP) при выборе ТВ или при первом запуске YouTube. Кнопки пульта работают и на этих ТВ; «Turn off TV» только выключает ТВ (если ТВ принимает такую команду с телефона), включить его по сети нельзя.
- При подключении по порту `55000` на моделях серии H / Orsay при первом подключении нажмите **«Разрешить» (Allow)** на экране ТВ. Если ранее нажали «Запретить» и запрос больше не появляется, разблокируйте **RTV Remote** в меню телевизора: **Menu › Network › AllShare Settings** (или **Multimedia › Device Connection Manager** — список устройств).
- Включить выключенный ТВ можно, только если на нём включено «Включение с мобильного» (Wake-on-LAN). Без этого (и на моделях Orsay/H-серии по сети) кнопка питания только выключает ТВ.
- Телевизор не сообщает своё состояние (громкость, канал, что сейчас играет), поэтому приложение показывает только то, что отправило само, а нажатия подтверждаются уведомлениями. По той же причине таймер и история знают только о видео, запущенных из приложения.
- Не все модели открывают конкретное видео по команде. Иногда открывается только главный экран YouTube.
- Поиск без ключа работает через неофициальный API YouTube и может перестать работать при изменениях на стороне YouTube.
- APK подписан открытым ключом из репозитория (`android/app/rtv-public.jks`). Благодаря этому новые версии ставятся поверх старых, но подпись не защищает от подделки. Скачивайте APK только со страницы релизов.
- **Таймер в фоне (Android).** Пока идёт таймер просмотра (или включён режим «проверять ТВ в фоне»), приложение показывает уведомление «Viewing timer» с обратным отсчётом и кнопкой **Cancel**, а Go-процесс не останавливается, даже если вы закрыли приложение. За минуту до конца приходит уведомление «1 minute left», в конце — «Time is up — playback stopped». Нужны разрешения: **уведомления** (Android 13+), **«Будильники и напоминания»** (Android 12+; приложение один раз предложит их включить, без них будильник срабатывает неточно, с задержкой до нескольких минут в режиме сна) и по желанию **«Без ограничений» / «Не оптимизировать» в настройках батареи**.
  - **Честные ограничения:** агрессивные «убийцы» фоновых процессов (Xiaomi, Huawei, Honor, Oppo, Samsung «Спящие приложения» и т. п.) могут остановить приложение: тогда сработает только будильник (если он не отменён), а ТВ получит команды только если приложение успеет запустить Go-процесс. Принудительная остановка приложения в настройках отменяет все будильники. Если ТВ выключен или не в сети, остановить его нечем.
  - В **More** можно отправить фото или видео с телефона на ТВ: файл копируется в приложение (хранятся последние 3 файла), а ТВ забирает его по Wi-Fi. Кнопка **Screen mirroring** открывает системные настройки трансляции Android (на Samsung — Smart View). ТВ 2014 года может не принимать Miracast от части телефонов.

**«Allow» («Разрешить») не появляется на телевизоре**

Приложение показывает причину прямо на экране. Если запрос так и не появился, проверьте по порядку:

1. Телевизор включён полностью (не в режиме ожидания), а телефон в той же Wi-Fi-сети, что и ТВ (не в гостевой сети).
2. На ТВ: «Настройки → Общие → Диспетчер внешних устройств → Диспетчер подключения устройств» (Settings › General › External Device Manager › Device Connection Manager). Пункт **«Уведомление о доступе» (Access Notification)** поставьте в **«Только первый раз» (First time only)**. Если там «Выкл.», ТВ молча отклоняет новые устройства и запрос не показывает.
3. В том же разделе откройте **«Список устройств» (Device List)**. Если там есть **RTV Remote** со статусом «Запрещено» (Denied), удалите его или переключите на «Разрешить», затем в приложении нажмите «Try again».
4. «Настройки → Общие → Сеть → Дополнительные настройки» (Expert Settings): включите «Включение с мобильного» (Power On with Mobile / IP Remote).
5. Выберите ТВ заново (шестерёнка в приложении). Запрос живёт около 30 секунд: нажмите **«Разрешить»** пультом ТВ, пока он на экране.

Приложение пробует сначала защищённый порт 8002, затем 8001 (а для серий H/J — шифрованное PIN-сопряжение на портах 8080/8000 с запасным вариантом порта 55000) и показывает точный ответ ТВ: «ТВ отклонил без запроса» (пункты 2–3), «нет ответа», ошибку PIN, ошибку защищённого соединения или закрытые порты.

**Кнопка «Diagnostics».** Если ничего не помогло, в окне «Your TV» (шестерёнка), на экране ввода PIN или на экране сопряжения нажмите **Diagnostics**. Приложение за 15 секунд проверит порты ТВ (8001, 8002, 55000, 8080, 8000, 9197, 7676), прочитает данные ТВ (модель, год, TokenAuthSupport, PowerState), проверит конечные точки `8080 /ws/pairing` и `8000 /socket.io/1/`, попробует каналы 8002/8001 и покажет ответы ТВ дословно (токены скрыты). Пришлите разработчику **скриншот этого экрана** (кнопка **Copy** копирует отчёт текстом), модель ТВ и год выпуска. Если во время проверки на ТВ появится «Allow», выберите «Разрешить».

**Как это устроено.** Приложение — это WebView с тем же веб-пультом, что у бота. Внутри APK лежит Go-программа `cmd/rtv-app`, собранная как `lib/<abi>/librtv.so` для arm64, armv7, x86 и x86_64. Она работает только на `127.0.0.1` с одноразовым ключом, ищет ТВ (SSDP плюс скан /24-подсети по портам 8001/8002/8000/55000), сопрягается с ним и отправляет команды через тот же драйвер Samsung, что и бот. Пока Android не выгрузил приложение, Go-процесс продолжает работать в фоне, и пульт открывается сразу. Если запущен таймер или включён фоновый режим, процесс держит служба переднего плана; иначе при закрытии приложения он останавливается. Когда процесс приложения завершается, Go-программа тоже останавливается.

**Сборка:** `cd android && gradle assembleRelease`. Нужны JDK 17+, Android SDK (platform 35), Gradle 8.10+ и Go в `PATH`. APK появится в `android/app/build/outputs/apk/release/`. В GitHub Actions APK собирается на каждый push (workflow «Android app»), а при теге `v*` прикладывается к релизу. Чтобы подписать своим закрытым ключом, задайте `RTV_KEYSTORE`, `RTV_KEYSTORE_PASSWORD`, `RTV_KEY_ALIAS` и `RTV_KEY_PASSWORD`.

---

## Установка на Android-телефон (Termux) — инструкция на русском

Бот работает на Android-телефоне дома, в той же Wi-Fi-сети, что и телевизор. Телевизором он управляет напрямую по локальной сети (Tizen WebSocket), с Telegram общается через long polling. Серверы, облака, белый IP и аккаунты (кроме Telegram) не нужны.

**Что понадобится**

- Android-телефон (Android 7+, процессор arm64 — это почти все телефоны с 2016 года; для 32-битных есть сборка armv7), постоянно на зарядке и в домашнем Wi-Fi.
- Samsung Smart TV в той же сети: Tizen (2016+) или старые модели 2014–2015 (драйвер `samsung_legacy`, определяется автоматически).
- [Termux](https://f-droid.org/packages/com.termux/) и [Termux:Boot](https://f-droid.org/packages/com.termux.boot/) из **F-Droid** (версия Termux из Google Play устарела и не подходит).

**Шаги**

1. **Бот.** В Telegram откройте [@BotFather](https://t.me/BotFather) → `/newbot` → скопируйте токен вида `123456789:ABC...`.
2. **Ваш ID.** Напишите [@userinfobot](https://t.me/userinfobot) и запомните число `Id`.
3. **IP телевизора.** На ТВ: Настройки → Общие → Сеть → Состояние сети → Настройки IP. Лучше закрепить этот IP за телевизором в роутере (резервирование DHCP), иначе после перезагрузки роутера он может смениться.
4. **Termux.** Установите Termux и Termux:Boot из F-Droid. Откройте Termux:Boot один раз: так Android разрешит ему автозапуск.
5. **Установка.** В Termux вставьте одну строку:

   ```bash
   pkg upgrade -y && pkg install -y curl && curl -fsSL https://raw.githubusercontent.com/sergey-telpuk/rtv/main/scripts/termux-install.sh | bash
   ```

   Скрипт спросит токен бота, ваш ID и IP телевизора, проверит, что ТВ отвечает, скачает бинарник из [последнего релиза](https://github.com/sergey-telpuk/rtv/releases/latest), запустит бота, включит `termux-wake-lock` и автозапуск через Termux:Boot.
6. **Батарея.** Настройки Android → Приложения → Termux → Батарея → «Без ограничений». На Xiaomi, Huawei и Honor дополнительно включите для Termux «Автозапуск». Иначе Android может остановить бота.
7. **Сопряжение с ТВ.** Отправьте боту `/start` и нажмите любую кнопку. На экране телевизора появится запрос `RTV Telegram Bot`: выберите **«Разрешить»** пультом. Это нужно один раз, токен сохранится в `~/rtv/.tv_token`.
8. **Веб-пульт.** Отправьте боту `/web` и откройте ссылку на телефоне или компьютере, подключённом к той же Wi-Fi. В веб-пульте есть нарисованный ТВ, поиск YouTube и запуск видео. Ссылка личная и действует 30 дней; новую можно получить командой `/web`.

**YouTube**: кнопка ▶️ YouTube открывает приложение на ТВ. `/yt запрос` присылает результаты кнопками, нажатие на кнопку запускает видео на ТВ. В веб-пульте то же через кнопку «Search». API-ключ не нужен.

**Команды в Termux**: `rtv-logs` (лог), `rtv-restart`, `rtv-stop`, `rtv-start`. Настройки лежат в `~/rtv/rtv.env`: отредактируйте файл (`pkg install nano`, затем `nano ~/rtv/rtv.env`) и выполните `rtv-restart`. Для обновления повторите команду установки, настройки сохранятся. Чтобы ввести их заново: `RTV_RECONFIGURE=1` перед `bash`.

**Ограничения**

- Веб-пульт открывается только из домашней Wi-Fi: адрес вида `http://192.168.1.23:8080` недоступен из интернета. Вне дома работает пульт из кнопок в чате с ботом, включая YouTube и `/yt`.
- Встроенное в Telegram Mini App окно (кнопка «Open Remote App») требует `https://`. Телефон в домашней сети такой адрес без внешнего сервера или туннеля не получит, поэтому веб-пульт открывается обычной ссылкой в браузере. Страница на GitHub Pages — только демо: из `https`-страницы браузер не пускает запросы на `http`-адрес в домашней сети.
- Реальный телевизор не сообщает громкость и канал, поэтому нарисованный ТВ в веб-пульте показывает только уведомления о нажатиях. Полное состояние отображается в демо и в режиме `TV_DRIVER=mock`.
- Полностью выключенный ТВ не слушает сеть. Кнопка Power включит его, только если указан `TV_MAC` (Wake-on-LAN) и телевизор это поддерживает.
- Видео запускается через deep link `v=<id>`. Если модель ТВ его не поддерживает, YouTube откроется на главной странице.
- Поиск без ключа использует внутренний веб-API YouTube. Если он перестанет работать, укажите `YOUTUBE_API_KEY` (YouTube Data API v3) в `~/rtv/rtv.env`.
- Если IP телефона сменится, `/web` пришлёт ссылку с новым адресом (адрес определяется при каждом запросе). Надёжнее закрепить IP телефона в роутере.

---

## Setup

### 1. Get a Telegram Bot Token

1. Open [@BotFather](https://t.me/BotFather) in Telegram and send `/newbot`.
2. Choose a display name and a username ending with `bot`.
3. Copy the generated token (`123456789:ABCDEF...`) into `TELEGRAM_TOKEN`.

### 2. Find Your Telegram User ID

- Message [@userinfobot](https://t.me/userinfobot) to get your numeric `Id`.
- Or start the bot with a placeholder ID and send `/start`: the bot replies with `Access denied` and prints your Telegram ID.

Set one or more comma-separated IDs in `ALLOWED_USER_IDS`.

### 3. Find Your Samsung TV IP Address

Make sure the TV and the host running the bot are on the same local network.

- **On the TV**: `Settings` → `General` → `Network` → `Network Status` → `IP Settings` (on older models: `Menu` → `Network` → `Network Status`).
- **In your router admin panel**: check the DHCP client list for the Samsung TV. Setting a static DHCP lease for the TV is recommended.

### 4. First-Time Pairing

1. Turn on the TV and start the bot with `TV_DRIVER=samsung` and `TV_IP=<your TV IP>`.
2. Send `/remote` in Telegram and press any button.
3. On the TV screen, approve the connection prompt (`RTV Telegram Bot`) by selecting **Allow** with your physical remote.
4. The TV returns a pairing token that the bot automatically saves to `TV_TOKEN_FILE` (default `.tv_token`) so you won't be prompted again.

> **Tip for older Smart TVs**: if port `8002` (WSS) does not respond, try `TV_USE_TLS=false` (port `8001`) or `TV_DRIVER=samsung_legacy` (port `55000`).
>
> **Note on IR-only TVs**: if a very old non-smart model (such as a non-smart LED22) does not support LAN/Wi-Fi remote control, it only accepts IR and would require a Wi-Fi IR blaster (e.g., Broadlink or Tuya).

---

## Environment Variables

| Variable | Required | Default | Description |
| --- | --- | --- | --- |
| `TELEGRAM_TOKEN` | Yes | — | Telegram bot token from `@BotFather` |
| `ALLOWED_USER_IDS` | Yes | — | Comma-separated allowed Telegram user IDs (e.g. `123456,789012`) |
| `TV_DRIVER` | No | `samsung` | TV driver: `samsung`, `samsung_legacy`, or `mock` |
| `TV_IP` | For `samsung*` | — | Local IP address of the Samsung TV |
| `TV_USE_TLS` | No | `true` | Use WSS (port `8002`) for `samsung`; set `false` for WS (`8001`) |
| `TV_PORT` | No | `8002` / `8001` / `55000` | Override the TV connection port |
| `TV_APP_NAME` | No | `RTV Telegram Bot` | Client name shown on the TV screen during pairing |
| `TV_TOKEN` | No | — | Pre-paired token (if unset, loaded from `TV_TOKEN_FILE`) |
| `TV_TOKEN_FILE` | No | `.tv_token` | File path used to persist the pairing token |
| `TV_MAC` | No | — | TV MAC address for Wake-on-LAN when pressing Power while TV is off |
| `WEB_PORT` | No | `8080` | Port of the built-in HTTP server (web UI + JSON API) |
| `WEB_URL` | No | `http://<LAN IP>:WEB_PORT` | Base URL that `/web` links to. Detected from the host's LAN address (the interface that routes to the TV) when empty; `off` disables `/web` |
| `WEBAPP_URL` | No | — (off) | Public `https://` URL opened by an **Open Remote App** Mini App button, e.g. `https://sergey-telpuk.github.io/rtv/` with `PUBLIC_API_URL`. Hidden when unset |
| `PUBLIC_API_URL` | No | — | Public `https://` URL of this app's HTTP server. When set, the button opens `WEBAPP_URL?api=<PUBLIC_API_URL>` so the Mini App controls the real TV instead of the demo |
| `WEB_CORS_ORIGINS` | No | `https://sergey-telpuk.github.io` | Comma-separated browser origins allowed to call the API (`*` for any) |
| `YOUTUBE_API_KEY` | No | — | YouTube Data API v3 key for video search. Without it, search uses YouTube's public web client API (no key, no quota) |
| `TELEGRAM_API_URL` | No | `https://api.telegram.org` | Telegram Bot API base URL (e.g. a self-hosted Bot API server) |
| `WEB_DEV_MODE` | No | `false` | Allow API calls without Telegram `initData` (plain browser access). **Anyone who can reach the port can control the TV** — use only on a trusted network |

See [`.env.example`](.env.example) for a template.

---

## Web UI and Telegram Mini App

The UI lives in [`web/`](web/) (plain HTML/CSS/JS, no build step). The same files are:

- **embedded into the Go binary** (`go:embed`) and served at `http://<host>:WEB_PORT/` — the main way to use it: send `/web` to the bot and open the personal link on the home Wi-Fi;
- **published to GitHub Pages** at https://sergey-telpuk.github.io/rtv/ by [`.github/workflows/pages.yml`](.github/workflows/pages.yml) on every push to `main` that touches `web/`.

How the UI picks its backend:

1. `?api=<url>` query parameter, or the **API base URL** field in Settings (⚙, saved in `localStorage`) → talks to that `rtv` server;
2. otherwise, if the page is served by the Go app itself → uses the same-origin API;
3. otherwise (e.g. GitHub Pages) → runs a **built-in demo TV** entirely in the browser.

### API

| Method | Path | Description |
| --- | --- | --- |
| `GET` | `/api/state` | Current state: `{"driver":"mock","live":true,"seq":3,"state":{"power":true,"volume":21,"muted":false,"channel":5,"source":"TV"}}`. `live` is `false` (and `state` is `null`) for real TV drivers, which cannot report state |
| `POST` | `/api/key` | Send a key: body `{"key":"KEY_VOLUP"}`. Supported keys: `KEY_POWER`, `KEY_VOLUP`, `KEY_VOLDOWN`, `KEY_MUTE`, `KEY_CHUP`, `KEY_CHDOWN`, `KEY_SOURCE`, `KEY_UP`, `KEY_DOWN`, `KEY_LEFT`, `KEY_RIGHT`, `KEY_ENTER`, `KEY_RETURN`, `KEY_HOME`, `KEY_MENU`, `KEY_0`…`KEY_9` |
| `POST` | `/api/app` | Launch an app: `{"app":"youtube"}`, or play a video: `{"app":"youtube","videoId":"dQw4w9WgXcQ","title":"…"}` (`501` for drivers that cannot launch apps) |
| `GET` | `/api/youtube/search?q=…` | Search YouTube: `{"results":[{"id","title","channel","duration","thumbnail"}]}` |
| `GET` | `/api/events` | Server-sent events stream (`event: state`) pushed after every key press — including presses from the bot's inline keyboard |
| `GET` | `/healthz` | Liveness probe |

**Authentication.** API requests carry one of:

- a **web remote link token** from `/web`: `Authorization: Link <token>`. The link is `http://<host>:WEB_PORT/#k=<userID>.<expires>.<HMAC-SHA256>` signed with a key derived from `TELEGRAM_TOKEN`, valid for 30 days. The token stays in the URL fragment (never sent in HTTP requests or link previews); the UI moves it to `localStorage`;
- Telegram Mini App `initData`: `Authorization: tma <initData>` (or `X-Telegram-Init-Data`), verified [as documented by Telegram](https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app) and rejected after 24 hours.

Either way the user must be in `ALLOWED_USER_IDS`. With `WEB_DEV_MODE=true`, requests without credentials are allowed (credentials that are sent are still verified).

### YouTube

- **Open YouTube**: the ▶️ **YouTube** button (bot keyboard and web remote) launches the YouTube app (Tizen app ID `111299001912`).
- **Search and play**: `/yt <query>` in the bot replies with the top results as buttons; in the web remote tap 🔍 **Search**, pick a video, and it starts playing on the TV.
- **How it reaches the TV**: the `samsung` driver sends the `ed.apps.launch` event over the remote-control WebSocket with `metaTag=v=<videoID>` and falls back to the REST API (`POST http://<TV_IP>:8001/api/v2/applications/111299001912`). The REST fallback can only open the app, not a specific video. The `samsung_legacy` driver (port `55000`) only sends key codes, so it reports app launching as unsupported. The `mock` driver shows the YouTube screen with the playing video's title and thumbnail.
- **Search backend**: without `YOUTUBE_API_KEY`, the server queries YouTube's public web client ("innertube") search endpoint, which needs no key. That endpoint is unofficial and may change; set `YOUTUBE_API_KEY` for the official Data API v3 (100 quota units per search).
- Search runs on the Go server, so on the standalone GitHub Pages demo it is available only after connecting to an `rtv` server (Settings → API base URL). The demo TV can still open the YouTube app.

### Telegram Mini App (optional, needs HTTPS)

Telegram only opens `https://` Mini Apps, and an `https` page cannot call a plain-`http` server on the home network, so the Mini App button is off by default and `/web` links to the UI served over the LAN instead. To get the in-Telegram Mini App:

1. Expose the Go app's HTTP server over HTTPS (a reverse proxy with a certificate, or a tunnel such as `cloudflared tunnel --url http://localhost:8080`).
2. Set `WEBAPP_URL=https://sergey-telpuk.github.io/rtv/` and `PUBLIC_API_URL=https://<your-public-host>`. The button then opens `https://sergey-telpuk.github.io/rtv/?api=https://<your-public-host>`.
3. Keep the Pages origin in `WEB_CORS_ORIGINS` (default). If you host the UI elsewhere, set `WEBAPP_URL` to that `https://` URL and add its origin to `WEB_CORS_ORIGINS`.

Alternatively, point `WEBAPP_URL` straight at the Go app (`WEBAPP_URL=https://<your-public-host>/`) — the UI is then served same-origin and no CORS or `PUBLIC_API_URL` is needed.

> Telegram only opens `https://` Mini App URLs, and web app buttons on inline keyboards work in private chats with the bot.

### GitHub Pages setup

Either Pages source works:

- **GitHub Actions** (recommended): **Settings → Pages → Build and deployment → Source: GitHub Actions**. The workflow publishes `web/` as the site root.
- **Deploy from a branch** (`main`, `/`): the whole repository is published, the UI is at `/rtv/web/`, and the root [`index.html`](index.html) redirects there (keeping the query string and the Telegram init data hash). The workflow detects this mode and skips its deploy.

---

## Running

### Locally (Go 1.22+)

```bash
export TELEGRAM_TOKEN="123456789:ABCDEF..."
export ALLOWED_USER_IDS="123456789"
export TV_DRIVER="samsung"
export TV_IP="192.168.1.50"

go run ./cmd/rtv
```

To test without a physical TV (mock driver):

```bash
TELEGRAM_TOKEN="123456789:ABCDEF..." \
ALLOWED_USER_IDS="123456789" \
TV_DRIVER="mock" \
go run ./cmd/rtv
```

Then send `/start` to the bot, and `/web` for the web remote link. For browser access without a link, add `WEB_DEV_MODE=true`.

### On an Android phone (Termux)

Each [release](https://github.com/sergey-telpuk/rtv/releases) ships static binaries built by [`.github/workflows/release.yml`](.github/workflows/release.yml) when a `v*` tag is pushed: `rtv-termux-arm64`, `rtv-termux-armv7`, `rtv-linux-amd64`. They are plain static Linux executables, which run on Android without root; on Android the app reads DNS servers and CA certificates from Termux (`$PREFIX/etc`) or the system. [`scripts/termux-install.sh`](scripts/termux-install.sh) installs one, writes `~/rtv/rtv.env`, keeps the bot running with `termux-wake-lock` and a restart loop, and registers a Termux:Boot autostart script. See the [Russian setup guide](#установка-на-android-телефон-termux--инструкция-на-русском).

### With Docker

```bash
docker build -t rtv .

docker run -d --name rtv --restart unless-stopped \
  -e TELEGRAM_TOKEN="123456789:ABCDEF..." \
  -e ALLOWED_USER_IDS="123456789" \
  -e TV_DRIVER="samsung" \
  -e TV_IP="192.168.1.50" \
  -p 8080:8080 \
  -v rtv_data:/data \
  rtv
```

*(If you use `TV_MAC` for Wake-on-LAN, run the container with `--network host` so the UDP broadcast reaches your LAN.)*

---

## Testing

```bash
go test -v -race ./...
```
