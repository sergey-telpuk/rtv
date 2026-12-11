#!/data/data/com.termux/files/usr/bin/bash
# Installs or updates rtv (Telegram bot for a Samsung TV) on an Android phone in Termux.
#
#   curl -fsSL https://raw.githubusercontent.com/sergey-telpuk/rtv/main/scripts/termux-install.sh | bash
#
# Non-interactive: pass TELEGRAM_TOKEN, ALLOWED_USER_IDS and TV_IP (and optionally TV_DRIVER,
# WEB_PORT) as environment variables. RTV_VERSION=v1.2.3 pins a release; RTV_RECONFIGURE=1 asks again.
set -euo pipefail

REPO="sergey-telpuk/rtv"
PREFIX="${PREFIX:-/data/data/com.termux/files/usr}"
APP_DIR="${RTV_HOME:-$HOME/rtv}"
BIN="$APP_DIR/rtv"
ENV_FILE="$APP_DIR/rtv.env"

say() { printf '\033[1;36m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m!!\033[0m %s\n' "$*"; }
die() { printf '\033[1;31mError:\033[0m %s\n' "$*" >&2; exit 1; }

# ask VAR "Prompt" [default] — keeps a value already set in the environment.
ask() {
  local var=$1 prompt=$2 def=${3:-} value=${!1:-}
  if [ -z "$value" ]; then
    [ -r /dev/tty ] || die "$var is not set and there is no terminal to ask for it."
    printf '%s%s: ' "$prompt" "${def:+ [$def]}" > /dev/tty
    IFS= read -r value < /dev/tty || true
    value=${value:-$def}
  fi
  value=$(printf '%s' "$value" | tr -d '[:space:]')
  [ -n "$value" ] || die "$var is required."
  printf -v "$var" '%s' "$value"
}

[ -d "$PREFIX" ] || die "Run this inside Termux (https://f-droid.org/packages/com.termux/)."

say "Installing packages"
if command -v pkg >/dev/null 2>&1; then
  # A partial upgrade leaves curl and openssl out of sync ("cannot locate symbol SSL_set_quic_tls_early_data_enabled"),
  # so upgrade everything first. stdin is redirected so pkg cannot swallow the script when it is piped into bash.
  export DEBIAN_FRONTEND=noninteractive
  pkg upgrade -y -o Dpkg::Options::=--force-confold </dev/null
  pkg install -y curl ca-certificates procps termux-tools </dev/null >/dev/null
fi

case "${RTV_ARCH:-$(uname -m)}" in
  aarch64|arm64) ARCH=termux-arm64 ;;
  armv7l|armv8l|arm) ARCH=termux-armv7 ;;
  x86_64|amd64) ARCH=linux-amd64 ;;
  *) die "Unsupported CPU architecture: $(uname -m)" ;;
esac

mkdir -p "$APP_DIR"
if [ -n "${RTV_VERSION:-}" ]; then
  URL="https://github.com/$REPO/releases/download/$RTV_VERSION/rtv-$ARCH"
else
  URL="https://github.com/$REPO/releases/latest/download/rtv-$ARCH"
fi
say "Downloading $URL"
if curl -fL --retry 3 --progress-bar -o "$BIN.new" "$URL"; then
  chmod 755 "$BIN.new"
else
  rm -f "$BIN.new"
  warn "No release binary available, building from source (takes a few minutes)"
  pkg install -y golang git >/dev/null
  SRC="$APP_DIR/src"
  rm -rf "$SRC"
  git clone --depth 1 "https://github.com/$REPO.git" "$SRC"
  (cd "$SRC" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$BIN.new" ./cmd/rtv)
fi

if [ -f "$ENV_FILE" ] && [ -z "${RTV_RECONFIGURE:-}" ]; then
  say "Keeping the existing config $ENV_FILE (RTV_RECONFIGURE=1 to change it)"
else
  echo
  echo "Bot token: Telegram -> @BotFather -> /newbot. Your user ID: Telegram -> @userinfobot."
  echo "TV IP: TV Settings -> General -> Network -> Network Status -> IP settings."
  ask TELEGRAM_TOKEN "Telegram bot token"
  ask ALLOWED_USER_IDS "Allowed Telegram user IDs (comma-separated)"
  ask TV_IP "Samsung TV IP address"
  if [ -z "${TV_DRIVER:-}" ]; then
    if curl -fs -m 4 "http://$TV_IP:8001/api/v2/" -o "$APP_DIR/.tvinfo" 2>/dev/null; then
      TV_DRIVER=samsung
      name=$(sed -n 's/.*"name" *: *"\([^"]*\)".*/\1/p' "$APP_DIR/.tvinfo" | head -n1)
      say "Found TV${name:+: $name} (Tizen, 2016+)"
      # 2018+ models take the remote over wss://:8002 (the app's default); older Tizen only over ws://:8001.
      if [ -z "${TV_USE_TLS:-}" ] && ! timeout 4 bash -c "exec 3<>/dev/tcp/$TV_IP/8002" 2>/dev/null; then
        TV_USE_TLS=false
      fi
    elif timeout 4 bash -c "exec 3<>/dev/tcp/$TV_IP/55000" 2>/dev/null; then
      TV_DRIVER=samsung_legacy
      say "Found an older Samsung TV (2014-2015, port 55000)"
    else
      TV_DRIVER=samsung
      warn "TV at $TV_IP did not answer. Make sure it is on and on the same Wi-Fi; edit $ENV_FILE later if the IP is wrong."
    fi
    rm -f "$APP_DIR/.tvinfo"
  fi
  umask 077
  {
    echo "# rtv config. Edit, then run rtv-restart."
    printf "TELEGRAM_TOKEN='%s'\n" "$TELEGRAM_TOKEN"
    printf "ALLOWED_USER_IDS='%s'\n" "$ALLOWED_USER_IDS"
    printf "TV_DRIVER='%s'\n" "$TV_DRIVER"
    printf "TV_IP='%s'\n" "$TV_IP"
    if [ -n "${TV_USE_TLS:-}" ]; then printf "TV_USE_TLS='%s'\n" "$TV_USE_TLS"; fi
    printf "TV_TOKEN_FILE='%s'\n" "$APP_DIR/.tv_token"
    printf "WEB_PORT='%s'\n" "${WEB_PORT:-8080}"
    echo "# Optional: TV_MAC=aa:bb:cc:dd:ee:ff (Wake-on-LAN), YOUTUBE_API_KEY=..., WEB_URL=http://192.168.1.50:8080"
  } > "$ENV_FILE"
  umask 022
  say "Saved $ENV_FILE"
fi

cat > "$APP_DIR/run.sh" <<EOF
#!$PREFIX/bin/bash
# Keeps rtv running and restarts it if it stops. Started by rtv-start and Termux:Boot.
cd "$APP_DIR" || exit 1
termux-wake-lock 2>/dev/null || true
set -a; . "$ENV_FILE"; set +a
export SSL_CERT_FILE="\${SSL_CERT_FILE:-$PREFIX/etc/tls/cert.pem}"
while true; do
  if [ -f rtv.log ] && [ "\$(wc -c < rtv.log)" -gt 5000000 ]; then mv -f rtv.log rtv.log.1; fi
  echo "\$(date '+%F %T') starting rtv" >> rtv.log
  "$BIN" >> rtv.log 2>&1
  echo "\$(date '+%F %T') rtv exited with code \$?, restarting in 10s" >> rtv.log
  sleep 10
done
EOF
chmod 755 "$APP_DIR/run.sh"

mkdir -p "$PREFIX/bin"
cat > "$PREFIX/bin/rtv-start" <<EOF
#!$PREFIX/bin/bash
if pgrep -f "$APP_DIR/run.sh" >/dev/null; then echo "rtv is already running"; exit 0; fi
nohup "$APP_DIR/run.sh" >/dev/null 2>&1 &
echo "rtv started. Logs: rtv-logs"
EOF
cat > "$PREFIX/bin/rtv-stop" <<EOF
#!$PREFIX/bin/bash
pkill -f "$APP_DIR/run.sh" || true
pkill -f "$BIN\\\$" || true
termux-wake-unlock 2>/dev/null || true
echo "rtv stopped"
EOF
cat > "$PREFIX/bin/rtv-restart" <<EOF
#!$PREFIX/bin/bash
rtv-stop >/dev/null; sleep 1; rtv-start
EOF
cat > "$PREFIX/bin/rtv-logs" <<EOF
#!$PREFIX/bin/bash
exec tail -n 50 -f "$APP_DIR/rtv.log"
EOF
chmod 755 "$PREFIX/bin/rtv-start" "$PREFIX/bin/rtv-stop" "$PREFIX/bin/rtv-restart" "$PREFIX/bin/rtv-logs"

mkdir -p "$HOME/.termux/boot"
cat > "$HOME/.termux/boot/rtv" <<EOF
#!$PREFIX/bin/sh
# Termux:Boot: start rtv after the phone reboots.
termux-wake-lock
exec "$PREFIX/bin/rtv-start"
EOF
chmod 755 "$HOME/.termux/boot/rtv"

"$PREFIX/bin/rtv-stop" >/dev/null 2>&1 || true
mv -f "$BIN.new" "$BIN"
"$PREFIX/bin/rtv-start"
sleep 3
echo
tail -n 5 "$APP_DIR/rtv.log" || true
echo
say "Done. Next steps:"
cat <<'EOF'
  1. In Telegram send /start to your bot — the remote appears.
  2. First key press: approve "Allow" on the TV screen (Samsung asks once).
  3. Send /web for the full web remote (open it on the same Wi-Fi).
  4. Autostart after reboot: install Termux:Boot from F-Droid and open it once.
  5. Settings -> Apps -> Termux -> Battery -> Unrestricted, so Android does not stop the bot.
Commands: rtv-logs, rtv-restart, rtv-stop. Config: ~/rtv/rtv.env
EOF
