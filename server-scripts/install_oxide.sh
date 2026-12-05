#!/bin/bash
# ============================================================================
# install_oxide.sh — установка Oxide 2.0.6353 + плагина PrimeOptimizer
# на сервер Rust 263 (Windows-сервер под Wine) на VPS.
#
# ЗАПУСК (на VPS, под root или sudo):
#   curl -fsSL -o install_oxide.sh https://raw.githubusercontent.com/WISE321/rust263-files/main/server-scripts/install_oxide.sh
#   bash install_oxide.sh            # установить
#   bash install_oxide.sh --dry-run  # только показать план, ничего не менять
#   bash install_oxide.sh --rollback # откат к последнему бэкапу
#
# Что делает:
#   1. Находит каталог сервера (по RustDedicated.exe).
#   2. Мягко останавливает сервер: server.save → quit в tmux-сессии, ждёт
#      завершения процесса (с принудительным добиванием по таймауту).
#   3. Делает полный бэкап каталога сервера в /opt/rust/backups/.
#   4. Качает Oxide.Rust 2.0.6353 (официальный релиз под протокол 2574.263.1)
#      и распаковывает ПОВЕРХ каталога сервера (документированный способ).
#   5. Кладёт PrimeOptimizer.cs в <сервер>/oxide/plugins/.
#   6. Запускает сервер обратно через /opt/rust/start.sh в tmux-сессии rust.
#   7. Ждёт загрузку и проверяет консоль: версия Oxide, загрузка плагина.
# ============================================================================

set -u

OXIDE_VERSION="2.0.6353"
OXIDE_URL="https://github.com/OxideMod/Oxide.Rust/releases/download/${OXIDE_VERSION}/Oxide.Rust.zip"
PLUGIN_URL="https://raw.githubusercontent.com/WISE321/rust263-files/main/server-plugin/PrimeOptimizer.cs"

SRV="/opt/rust/server/main"      # каталог с RustDedicated.exe (найдётся сам, если здесь пусто)
SESSION="rust"                    # имя tmux-сессии
START="/opt/rust/start.sh"        # скрипт запуска сервера
BACKUP_DIR="/opt/rust/backups"
WAIT_STOP_SEC=120                 # сколько ждать завершения RustDedicated после quit
WAIT_START_SEC=120                # сколько ждать загрузки сервера для проверки

MODE="${1:-install}"

log()  { echo "[install] $*"; }
warn() { echo "[ПРЕДУПРЕЖДЕНИЕ] $*" >&2; }
die()  { echo "[ОШИБКА] $*" >&2; exit 1; }

# ---------------------------------------------------------------- locate
if [ ! -f "$SRV/RustDedicated.exe" ]; then
    found=$(find /opt/rust -maxdepth 4 -name RustDedicated.exe 2>/dev/null | head -1)
    if [ -n "$found" ]; then
        SRV=$(dirname "$found")
        log "Каталог сервера найден автоматически: $SRV"
    else
        die "RustDedicated.exe не найден под /opt/rust — поправь переменную SRV в начале скрипта."
    fi
fi

log "Каталог сервера : $SRV"
log "tmux-сессия     : $SESSION"
log "Скрипт запуска  : $START"
log "Oxide           : $OXIDE_VERSION"
echo

if [ "$MODE" = "--dry-run" ]; then
    log "DRY-RUN: изменений не будет. План: останов → бэкап → Oxide $OXIDE_VERSION → плагин → запуск."
    exit 0
fi

command -v tmux   >/dev/null || die "нет tmux"
command -v curl   >/dev/null || warn "нет curl — проверь, установлен (apt install curl unzip)"
command -v unzip  >/dev/null || die "нет unzip (apt install unzip)"

# ---------------------------------------------------------------- helpers
server_running() {
    pgrep -f "RustDedicated" >/dev/null 2>&1
}

stop_server() {
    if ! server_running; then
        log "Сервер не запущен — останавливать нечего."
        return 0
    fi
    log "Останавливаю сервер: server.save → quit…"
    tmux send-keys -t "$SESSION" "server.save" C-m 2>/dev/null && log "  server.save отправлен"
    sleep 12
    tmux send-keys -t "$SESSION" "quit" C-m 2>/dev/null && log "  quit отправлен"

    for i in $(seq 1 "$WAIT_STOP_SEC"); do
        if ! server_running; then
            log "Сервер завершился корректно за ${i} с."
            return 0
        fi
        sleep 1
    done
    warn "Сервер не завершился за ${WAIT_STOP_SEC} с — добиваю процесс."
    pkill -f "RustDedicated" || true
    sleep 5
    if server_running; then
        pkill -9 -f "RustDedicated" || true
        sleep 3
    fi
    log "Процесс остановлен."
}

start_server() {
    log "Запускаю сервер через $START в tmux-сессии «$SESSION»…"
    tmux kill-session -t "$SESSION" 2>/dev/null || true
    tmux new-session -d -s "$SESSION" "$START"
    sleep 3
    tmux has-session -t "$SESSION" 2>/dev/null && log "tmux-сессия «$SESSION» создана." || die "не удалось создать tmux-сессию"
}

verify() {
    log "Жду загрузку сервера ($WAIT_START_SEC с) и проверяю консоль…"
    sleep "$WAIT_START_SEC"
    local pane
    pane=$(tmux capture-pane -t "$SESSION" -p -S -400 2>/dev/null || true)
    echo
    echo "----- последние строки консоли сервера -----"
    echo "$pane" | tail -25
    echo "--------------------------------------------"
    echo
    if echo "$pane" | grep -qi "Oxide"; then
        log "Oxide виден в консоли — загрузка прошла."
    else
        warn "В консоли не видно «Oxide». Если сервер ещё грузится (карта 4500, бывает 5–10 мин) — проверь позже: tmux attach -t $SESSION"
    fi
    if echo "$pane" | grep -qi "PrimeOptimizer"; then
        log "Плагин PrimeOptimizer загружен."
    else
        warn "PrimeOptimizer в консоли не найден. Проверь: ls -la $SRV/oxide/plugins/"
    fi
    if echo "$pane" | grep -qiE "ошибка|exception|error loading"; then
        warn "В консоли есть строки с ошибками — посмотри вывод выше."
    fi
}

# ---------------------------------------------------------------- rollback
if [ "$MODE" = "--rollback" ]; then
    latest=$(ls -1t "$BACKUP_DIR"/srv-*.tar.gz 2>/dev/null | head -1)
    [ -z "$latest" ] && die "бэкапов нет в $BACKUP_DIR"
    log "Откат из $latest"
    stop_server
    tar xzf "$latest" -C "$SRV" --overwrite
    log "Каталог сервера восстановлен из бэкапа."
    start_server
    verify
    exit 0
fi

# ---------------------------------------------------------------- install
log "Шаг 1/5: останов сервера"
stop_server

log "Шаг 2/5: бэкап $SRV → $BACKUP_DIR"
mkdir -p "$BACKUP_DIR"
BK="$BACKUP_DIR/srv-$(date +%Y%m%d-%H%M%S).tar.gz"
tar czf "$BK" -C "$SRV" --exclude='logs' . 2>/dev/null
[ -s "$BK" ] || die "бэкап не создан — прерываю, ничего не изменено"
log "Бэкап: $BK ($(du -h "$BK" | cut -f1))"
log "(откат в любой момент: bash install_oxide.sh --rollback)"

log "Шаг 3/5: Oxide $OXIDE_VERSION → $SRV"
TMPZIP="/tmp/Oxide.Rust-${OXIDE_VERSION}.zip"
curl -fL --retry 3 -o "$TMPZIP" "$OXIDE_URL" || die "не скачался Oxide.Rust.zip"
log "Скачано: $(du -h "$TMPZIP" | cut -f1)"
unzip -o -q "$TMPZIP" -d "$SRV" || die "не распаковался Oxide zip"
log "Oxide распакован поверх каталога сервера (RustDedicated.exe заменён загрузчиком Oxide)."

log "Шаг 4/5: плагин PrimeOptimizer → $SRV/oxide/plugins/"
mkdir -p "$SRV/oxide/plugins"
curl -fL --retry 3 -o "$SRV/oxide/plugins/PrimeOptimizer.cs" "$PLUGIN_URL" \
  || die "не скачался PrimeOptimizer.cs (проверь URL: $PLUGIN_URL)"
log "Плагин: $(wc -c < "$SRV/oxide/plugins/PrimeOptimizer.cs") байт — ок."

log "Шаг 5/5: запуск сервера"
start_server
verify

echo
log "ГОТОВО. Если всё зелёное — Oxide и плагин работают."
log "Полезное: tmux attach -t $SESSION | optimizer.status | optimizer.clean | optimizer.save"
