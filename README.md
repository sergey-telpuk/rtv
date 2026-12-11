# rtv — Telegram Bot for Samsung Smart TV Control

A Go Telegram bot for controlling a Samsung Smart TV from Telegram using an interactive inline keyboard remote and a full-featured Telegram Mini App (web UI).

**Live demo (built-in mock TV, no backend required):** https://sergey-telpuk.github.io/rtv/

## Features

- **Web UI / Telegram Mini App**: a drawn TV preview (power, channel, volume bar, mute, input source, on-screen key toasts) above a realistic remote (power, volume, mute, channels, D-pad + OK, back, home, menu, source, number pad, YouTube, video search). Opens from the bot's **📱 Open Remote App** button, works in a normal browser, and is published to GitHub Pages with a built-in demo TV.
- **Inline remote control keyboard**: Power, Source, Mute, Volume `+/-`, Channel `+/-`, directional arrows, `OK`, `Back`, `Home`, `Menu`, `YouTube`.
- **YouTube**: open the YouTube app on the TV, or search videos (`/yt <query>` in the bot, 🔍 **Search** in the web remote) and play the chosen one on the TV. Search works without an API key; set `YOUTUBE_API_KEY` to use the official YouTube Data API instead.
- **Bot commands**:
  - `/start` — welcome message and open remote;
  - `/remote` — open the inline remote control;
  - `/yt <query>` — search YouTube and play a result on the TV;
  - `/help` — show usage and pairing instructions.
- **Access control**: restricted to Telegram user IDs listed in `ALLOWED_USER_IDS`.
- **Pluggable `tv.Controller` interface**:
  - `samsung` *(primary, default)* — Samsung Smart TV network driver using the Tizen WebSocket API (`wss://<ip>:8002` with automatic token pairing, or `ws://<ip>:8001`);
  - `samsung_legacy` — TCP remote protocol on port `55000` for older pre-Tizen Samsung Smart TVs (C/D/E/F series);
  - `mock` — in-memory TV emulator for local development and unit tests without hardware.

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
| `WEBAPP_URL` | No | `https://sergey-telpuk.github.io/rtv/` | Public `https://` URL opened by the bot's **Open Remote App** button. Set `off` to hide the button |
| `PUBLIC_API_URL` | No | — | Public `https://` URL of this app's HTTP server. When set, the button opens `WEBAPP_URL?api=<PUBLIC_API_URL>` so the Mini App controls the real TV instead of the demo |
| `WEB_CORS_ORIGINS` | No | `https://sergey-telpuk.github.io` | Comma-separated browser origins allowed to call the API (`*` for any) |
| `YOUTUBE_API_KEY` | No | — | YouTube Data API v3 key for video search. Without it, search uses YouTube's public web client API (no key, no quota) |
| `WEB_DEV_MODE` | No | `false` | Allow API calls without Telegram `initData` (plain browser access). **Anyone who can reach the port can control the TV** — use only on a trusted network |

See [`.env.example`](.env.example) for a template.

---

## Web UI and Telegram Mini App

The UI lives in [`web/`](web/) (plain HTML/CSS/JS, no build step). The same files are:

- **embedded into the Go binary** (`go:embed`) and served at `http://<host>:WEB_PORT/`;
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

**Authentication.** API requests must carry the Telegram Mini App `initData` in `Authorization: tma <initData>` (or `X-Telegram-Init-Data`). The server verifies the HMAC-SHA256 signature with `TELEGRAM_TOKEN` [as documented by Telegram](https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app), rejects data older than 24 hours, and only accepts users from `ALLOWED_USER_IDS`. With `WEB_DEV_MODE=true`, requests without `initData` are allowed (requests that do carry `initData` are still verified).

### YouTube

- **Open YouTube**: the ▶️ **YouTube** button (bot keyboard and web remote) launches the YouTube app (Tizen app ID `111299001912`).
- **Search and play**: `/yt <query>` in the bot replies with the top results as buttons; in the web remote tap 🔍 **Search**, pick a video, and it starts playing on the TV.
- **How it reaches the TV**: the `samsung` driver sends the `ed.apps.launch` event over the remote-control WebSocket with `metaTag=v=<videoID>` and falls back to the REST API (`POST http://<TV_IP>:8001/api/v2/applications/111299001912`). The REST fallback can only open the app, not a specific video. The `samsung_legacy` driver (port `55000`) only sends key codes, so it reports app launching as unsupported. The `mock` driver shows the YouTube screen with the playing video's title and thumbnail.
- **Search backend**: without `YOUTUBE_API_KEY`, the server queries YouTube's public web client ("innertube") search endpoint, which needs no key. That endpoint is unofficial and may change; set `YOUTUBE_API_KEY` for the official Data API v3 (100 quota units per search).
- Search runs on the Go server, so on the standalone GitHub Pages demo it is available only after connecting to an `rtv` server (Settings → API base URL). The demo TV can still open the YouTube app.

### Opening the Mini App from the bot

By default `/start` and `/remote` show an **📱 Open Remote App** button pointing at the GitHub Pages UI, which runs the demo TV. To control your TV from the Mini App:

1. Expose the Go app's HTTP server over HTTPS (a reverse proxy with a certificate, or a tunnel such as `cloudflared tunnel --url http://localhost:8080`).
2. Set `PUBLIC_API_URL=https://<your-public-host>`. The button then opens `https://sergey-telpuk.github.io/rtv/?api=https://<your-public-host>`.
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

Then send `/start` to the bot and tap **📱 Open Remote App**, or open http://localhost:8080 in a browser. For browser access without Telegram, add `WEB_DEV_MODE=true`.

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
