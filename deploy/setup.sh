#!/bin/sh
# OpenAtlas bare-metal Linux bootstrap helper (optional; read deploy/README.md first).
# Creates the data dir, sets the admin password (Argon2id) and installs a systemd unit.
# Usage: sudo ./setup.sh /opt/openatlas/openatlas /var/lib/openatlas atlas.example.com
set -eu

BIN="${1:-./openatlas}"
DATA_DIR="${2:-/var/lib/openatlas}"
DOMAIN="${3:-}"
SERVICE_NAME="openatlas"
SERVICE_FILE="/etc/systemd/system/${SERVICE_NAME}.service"

if [ "$(id -u)" -ne 0 ]; then
	echo "Please run as root (sudo)." >&2
	exit 1
fi
if [ ! -f "$BIN" ]; then
	echo "Binary not found: $BIN" >&2
	exit 1
fi

if ! id -u openatlas >/dev/null 2>&1; then
	useradd --system --home-dir "$DATA_DIR" --shell /usr/sbin/nologin openatlas
fi
mkdir -p "$DATA_DIR"
chown -R openatlas:openatlas "$DATA_DIR"
chmod 750 "$DATA_DIR"

echo "Set the OpenAtlas admin password (at least 12 characters, input hidden)."
if [ ! -f "$DATA_DIR/auth.json" ]; then
	"$BIN" passwd --data-dir "$DATA_DIR" --username admin
	chown openatlas:openatlas "$DATA_DIR/auth.json"
	chmod 600 "$DATA_DIR/auth.json"
else
	echo "$DATA_DIR/auth.json already exists; keeping it (delete it to reset the password)."
fi

if [ -z "$DOMAIN" ]; then
	printf "Public domain (leave empty to use server IP / localhost): "
	read -r DOMAIN || true
fi

cat >"$SERVICE_FILE" <<EOF
[Unit]
Description=OpenAtlas - self-hosted GitHub project atlas
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=openatlas
Group=openatlas
WorkingDirectory=$DATA_DIR
ExecStart=$BIN serve --data-dir $DATA_DIR --listen 127.0.0.1:8080
Environment=OPENATLAS_DATA_DIR=$DATA_DIR
Environment=OPENATLAS_ALLOWED_HOSTS=${DOMAIN:-localhost}
Environment=OPENATLAS_TRUST_PROXY=1
Environment=OPENATLAS_TRUSTED_PROXY_CIDRS=127.0.0.1/32,::1/128
Environment=OPENATLAS_COOKIE_SECURE=true
Environment=OPENATLAS_TOTAL_BUDGET_MB=1024
Environment=OPENATLAS_DB_SOFT_LIMIT_MB=700
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=$DATA_DIR
UMask=0077

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now "$SERVICE_NAME"
echo "OpenAtlas installed and started."
echo "Next: put Caddy/Nginx in front on 443 and proxy to http://127.0.0.1:8080"
echo "Then open https://${DOMAIN:-your-domain} and log in with user 'admin'."
echo "Logs: journalctl -u $SERVICE_NAME -f ; data: $DATA_DIR"