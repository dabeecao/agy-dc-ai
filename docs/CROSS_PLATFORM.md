# Cross-Platform Guide (Linux / macOS / Windows)

## Default Paths by OS

| Component | Linux | macOS | Windows |
|---|---|---|---|
| Config Vault | `~/.config/agy-dc-ai/config.json` | `~/Library/Application Support/agy-dc-ai/config.json` | `%AppData%\agy-dc-ai\config.json` |
| Telemetry Store | `~/.config/agy-dc-ai/data/metrics.json` | `~/Library/Application Support/agy-dc-ai/data/metrics.json` | `%AppData%\agy-dc-ai\data\metrics.json` |
| Antigravity CLI Settings | `~/.gemini/antigravity-cli/settings.json` | `~/.gemini/antigravity-cli/settings.json` | `%USERPROFILE%\.gemini\antigravity-cli\settings.json` |
| Antigravity Plugin | `~/.gemini/config/plugins/agy-dc-ai` | `~/.gemini/config/plugins/agy-dc-ai` | `%USERPROFILE%\.gemini\config\plugins\agy-dc-ai` |
| Background Service | `~/.config/systemd/user/agy-dc-ai.service` | `~/Library/LaunchAgents/io.agy.dcai.plist` | `%AppData%\Microsoft\Windows\Start Menu\Programs\Startup\agy-dc-ai.vbs` |
| Desktop Hook / Launcher | `~/.config/agy-dc-ai/env.sh` + Shell RC | `~/Library/Application Support/agy-dc-ai/env.sh` + Shell RC | `%AppData%\agy-dc-ai\launch-antigravity.cmd` |

> Set `AGY_DC_AI_CONFIG_DIR` to override the config & telemetry directory on any OS.

---

## Linux

1. **Install binary:**
   ```bash
   make install-local
   ```
   Ensure `~/.local/bin` is in your `PATH`.
2. **Install background daemon & plugin:**
   ```bash
   agy-dc-ai install
   agy-dc-ai install-plugin
   ```
   Then open **DC AI Studio** in Antigravity (or run `agy-dc-ai login`) to connect your DC AI API key.
3. **Inspect service & logs:**
   ```bash
   systemctl --user status agy-dc-ai.service
   journalctl --user -u agy-dc-ai.service -n 50 --no-pager
   ```

---

## macOS (Apple Silicon & Intel)

1. **Build & install binary:**
   ```bash
   go build -trimpath -ldflags="-s -w" -o agy-dc-ai ./cmd/agy-dc-ai
   mkdir -p ~/.local/bin
   install -m 755 agy-dc-ai ~/.local/bin/agy-dc-ai
   ```
2. **Install LaunchAgent & plugin:**
   ```bash
   agy-dc-ai install
   agy-dc-ai install-plugin
   ```
   - `agy-dc-ai install` writes `~/Library/LaunchAgents/io.agy.dcai.plist` (XML-escaped for special characters in paths) and loads it via `launchctl bootstrap` (with `launchctl load` fallback).
   - Gateway logs are written to `~/Library/Logs/agy-dc-ai.log`.
3. **Zsh / `$ZDOTDIR` handling:**
   - `sync-antigravity` honors `$ZDOTDIR` when set, backs up existing RC files to `.agy-dc-ai.bak`, writes atomically while preserving file permissions, and restores `AGY_DC_AI_ORIG_*` variables in child terminals.

---

## Windows

1. **Prepare binary:**
   Build on Windows (`go build -trimpath -ldflags="-s -w" -o agy-dc-ai.exe .\cmd\agy-dc-ai`) or rename `dist/agy-dc-ai-windows-amd64.exe` to `agy-dc-ai.exe` in a directory on your User `PATH`.
2. **Install & start background gateway:**
   ```powershell
   agy-dc-ai.exe install
   agy-dc-ai.exe install-plugin
   agy-dc-ai.exe doctor
   ```
   - `install` writes `%APPDATA%\Microsoft\Windows\Start Menu\Programs\Startup\agy-dc-ai.vbs` (runs hidden without a console window) and launches the gateway immediately.
3. **Launch Antigravity Desktop via gateway:**
   - `sync-antigravity` generates `%APPDATA%\agy-dc-ai\launch-antigravity.cmd`, which automatically checks:
     - `%LOCALAPPDATA%\Programs\Antigravity\Antigravity.exe`
     - `%LOCALAPPDATA%\Antigravity\Antigravity.exe`
     - `%ProgramFiles%\Antigravity\Antigravity.exe`
   - Create a shortcut to `launch-antigravity.cmd` to start Antigravity Desktop pre-routed through `http://127.0.0.1:24190` without altering global system environment variables.

---

## Repair and Clean Uninstall

Quit Antigravity before running one of these commands. Restart it afterwards.

```bash
# Restore the plugin, service and integration, preserving saved credentials:
agy-dc-ai repair

# Remove background service, plugin, desktop hooks, and DC AI entries in settings.json:
agy-dc-ai uninstall

# Permanently delete saved credentials, metrics, managed backups and standard Unix CLI too:
agy-dc-ai uninstall --purge --yes
```

On Windows, close any manually launched or legacy gateway first. Remove the CLI executable manually after purge exits.
