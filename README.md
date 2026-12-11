# rtv — Telegram Bot for Samsung Smart TV Control

A Go Telegram bot for controlling a Samsung Smart TV from Telegram using an interactive inline keyboard remote.

## Features

- **Inline remote control keyboard**: Power, Source, Mute, Volume `+/-`, Channel `+/-`, directional arrows, `OK`, `Back`, `Home`, `Menu`.
- **Bot commands**:
  - `/start` — welcome message and open remote;
  - `/remote` — open the inline remote control;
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

See [`.env.example`](.env.example) for a template.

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

### With Docker

```bash
docker build -t rtv .

docker run -d --name rtv --restart unless-stopped \
  -e TELEGRAM_TOKEN="123456789:ABCDEF..." \
  -e ALLOWED_USER_IDS="123456789" \
  -e TV_DRIVER="samsung" \
  -e TV_IP="192.168.1.50" \
  -v rtv_data:/data \
  rtv
```

*(If you use `TV_MAC` for Wake-on-LAN, run the container with `--network host` so the UDP broadcast reaches your LAN.)*

---

## Testing

```bash
go test -v -race ./...
```
