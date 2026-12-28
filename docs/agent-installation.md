# PulseOps Agent Installation & Operations Guide

## Supported Binaries
- **Windows (`amd64`):** `bin/pulseops-agent-windows-amd64.exe`
- **Linux (`amd64`):** `bin/pulseops-agent-linux-amd64`
- **Checksums:** `bin/checksums.txt` (SHA-256)

## Installation

### Windows (PowerShell as Administrator)
```powershell
.\scripts\install-agent.ps1 -Token "po_agt_..." -ApiUrl "https://your-pulseops-host"
Start-Service PulseOpsAgent
```

### Linux (systemd)
```bash
sudo ./scripts/install-agent.sh "po_agt_..." "https://your-pulseops-host"
sudo systemctl status pulseops-agent
```

## Credential & State Persistence
- `machine_id`: Generated once on first run and persisted in `StateDir` (`0600` permissions).
- `runtime_credential`: Bound `po_run_...` credential issued at enrollment and stored in `StateDir` (`0600`).
- `buffer.jsonl`: Bounded, crash-safe offline telemetry buffer (`MaxSamples=2000`, `MaxBytes=5 MiB`).

## Upgrades & Uninstallation
- **Upgrade:** Stop the service, replace the binary, and start the service; `machine_id`, `runtime_credential`, and `buffer.jsonl` are preserved.
- **Uninstall (Windows):** `Stop-Service PulseOpsAgent; sc.exe delete PulseOpsAgent`
- **Uninstall (Linux):** `sudo systemctl disable --now pulseops-agent; sudo rm -f /etc/systemd/system/pulseops-agent.service /usr/local/bin/pulseops-agent`
