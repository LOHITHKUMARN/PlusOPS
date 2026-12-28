#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 ]]; then
  echo "Usage: sudo $0 <ENROLLMENT_TOKEN> [API_URL]"
  exit 1
fi

TOKEN="$1"
API_URL="${2:-https://pulseops.local:8080}"
BINARY_SRC="${BINARY_SRC:-./bin/pulseops-agent-linux-amd64}"
INSTALL_BIN="/usr/local/bin/pulseops-agent"
CONFIG_DIR="/etc/pulseops-agent"
STATE_DIR="/var/lib/pulseops-agent"

install -d -m 0755 "$CONFIG_DIR" "$STATE_DIR"
install -m 0755 "$BINARY_SRC" "$INSTALL_BIN"

cat > "$CONFIG_DIR/agent.env" <<EOF
PULSEOPS_API_URL=$API_URL
PULSEOPS_AGENT_TOKEN=$TOKEN
PULSEOPS_STATE_DIR=$STATE_DIR
PULSEOPS_INTERVAL_SEC=10
EOF
chmod 0600 "$CONFIG_DIR/agent.env"

cat > /etc/systemd/system/pulseops-agent.service <<'EOF'
[Unit]
Description=PulseOps Monitoring Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
EnvironmentFile=/etc/pulseops-agent/agent.env
ExecStart=/usr/local/bin/pulseops-agent
Restart=always
RestartSec=5
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/var/lib/pulseops-agent

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now pulseops-agent
echo "PulseOps Agent installed and started via systemd."
