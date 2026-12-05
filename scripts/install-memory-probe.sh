#!/usr/bin/env bash
#
# Зонд памяти как служба systemd: одна строка в журнал раз в две минуты.
#
# Зачем. 05.12.2026 система дважды упала в OOM, а разбираться пришлось по
# косвенным следам: kernel пишет только жертву, но не показывает, кто рос.
# sysstat (sar) даёт общий объём, но не разбивку по контейнерам — а утечка
# обычно живёт именно там.
#
# Установка (нужен root). Путь лучше писать целиком: из домашнего каталога
# относительный «./scripts/...» не найдётся — так и вышло при первом запуске.
#   sudo /opt/nvr/scripts/install-memory-probe.sh
#
# Удаление:
#   sudo /opt/nvr/scripts/install-memory-probe.sh --uninstall
#
# Смотреть:
#   tail -f /var/log/nvr-memory.log
#   awk -F'|' '{print $1, $2}' /var/log/nvr-memory.log | tail -60

set -euo pipefail

PROJECT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
SERVICE="/etc/systemd/system/nvr-memory.service"
TIMER="/etc/systemd/system/nvr-memory.timer"
LOG="/var/log/nvr-memory.log"

if [ "$(id -u)" -ne 0 ]; then
    echo "Запустите с правами root: sudo $0" >&2
    echo "(если не находите файл — запустите по полному пути: sudo /opt/nvr/scripts/install-memory-probe.sh)" >&2
    exit 1
fi

if [ "${1:-}" = "--uninstall" ]; then
    systemctl disable --now nvr-memory.timer 2>/dev/null || true
    rm -f "${SERVICE}" "${TIMER}"
    systemctl daemon-reload
    echo "Зонд памяти удалён. Журнал остался: ${LOG}"
    exit 0
fi

if [ ! -x "${PROJECT_DIR}/scripts/memory-log.sh" ]; then
    chmod +x "${PROJECT_DIR}/scripts/memory-log.sh"
fi

cat > "${SERVICE}" <<EOF
[Unit]
Description=NVR memory probe (one line per run)
Documentation=file://${PROJECT_DIR}/scripts/memory-log.sh

[Service]
Type=oneshot
# Скрипт говорит с docker, поэтому запускаем от root: иначе docker stats
# ответит отказом в доступе, и в журнале будут пустые колонки.
ExecStart=${PROJECT_DIR}/scripts/memory-log.sh
Nice=10

[Install]
WantedBy=multi-user.target
EOF

cat > "${TIMER}" <<EOF
[Unit]
Description=NVR memory probe every 2 minutes

[Timer]
# Через минуту после загрузки — чтобы первые часы после перезапуска тоже
# попали в журнал: именно тогда видно, что растёт.
OnBootSec=1min
# Раз в две минуты: сутки — это 720 строк по ~300 байт, меньше мегабайта.
# Чаще не нужно: утечка, которая видна за две минуты, видна и в sar.
OnUnitActiveSec=2min
AccuracySec=15s

[Install]
WantedBy=timers.target
EOF

touch "${LOG}"
chmod 644 "${LOG}"

systemctl daemon-reload
systemctl enable --now nvr-memory.timer

echo "==> Зонд памяти установлен"
systemctl --no-pager --lines=0 status nvr-memory.timer || true
echo
echo "Журнал: ${LOG}"
echo "Первая строка появится в течение двух минут."
