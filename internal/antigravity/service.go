package antigravity

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// InstallService installs agy-dc-ai as a user-level background daemon for the
// current OS (Linux systemd --user, macOS LaunchAgent, Windows Startup script).
func InstallService(binaryPath string) (string, error) {
	if binaryPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		binaryPath = exe
	}
	absBin, err := filepath.Abs(binaryPath)
	if err != nil {
		return "", err
	}

	switch runtime.GOOS {
	case "linux":
		return installSystemdUser(absBin)
	case "darwin":
		return installLaunchAgent(absBin)
	case "windows":
		return installWindowsStartup(absBin)
	default:
		return "", fmt.Errorf("unsupported OS %q for automatic service installation", runtime.GOOS)
	}
}

func UninstallService() (string, error) {
	if runtime.GOOS == "windows" {
		return uninstallWindowsStartup()
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "linux":
		return uninstallSystemdUser(home)
	case "darwin":
		return uninstallLaunchAgent(home)
	default:
		return "", fmt.Errorf("unsupported OS %q", runtime.GOOS)
	}
}

var runServiceCmd = func(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	return cmd.CombinedOutput()
}

func serviceError(path, command string, out []byte, err error) error {
	return fmt.Errorf("%s: %s failed: %w: %s", path, command, err, formatServiceCmdOutput(out))
}

func removeServiceFile(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("refusing to remove directory %s", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return fmt.Errorf("service file still exists: %s", path)
	}
	return nil
}

const systemdUnit = "agy-dc-ai.service"

func missingSystemdUnit(out []byte) bool {
	s := strings.TrimSuffix(formatServiceCmdOutput(out), ".")
	return s == "Unit "+systemdUnit+" could not be found" ||
		s == "Failed to stop "+systemdUnit+": Unit "+systemdUnit+" not loaded" ||
		s == "Failed to disable unit: Unit file "+systemdUnit+" does not exist" ||
		s == "Failed to disable unit: Unit "+systemdUnit+" does not exist"
}

func uninstallSystemdUser(home string) (string, error) {
	path := filepath.Join(home, ".config", "systemd", "user", systemdUnit)
	// Stop separately: disable --now can skip a still-running unit if its file vanished.
	for _, action := range []string{"stop", "disable"} {
		out, err := runServiceCmd("systemctl", "--user", action, systemdUnit)
		if err != nil && !missingSystemdUnit(out) {
			return "", serviceError(path, "systemctl --user "+action+" "+systemdUnit, out, err)
		}
	}
	if err := removeServiceFile(path); err != nil {
		return "", err
	}
	if out, err := runServiceCmd("systemctl", "--user", "daemon-reload"); err != nil {
		return "", serviceError(path, "systemctl --user daemon-reload", out, err)
	}
	out, err := runServiceCmd("systemctl", "--user", "show", "--property=LoadState,ActiveState,UnitFileState", systemdUnit)
	if !missingSystemdUnit(out) {
		var exit *exec.ExitError
		if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 4) {
			return "", serviceError(path, "systemctl --user show "+systemdUnit, out, err)
		}
		state := make(map[string]string)
		for line := range strings.Lines(string(out)) {
			key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
			state[key] = value
		}
		file := state["UnitFileState"]
		if state["LoadState"] != "not-found" || state["ActiveState"] != "inactive" || (file != "" && file != "disabled" && file != "not-found") {
			return "", fmt.Errorf("cannot verify removal of %s: %s", path, formatServiceCmdOutput(out))
		}
	}
	return "Removed systemd --user unit: " + path, nil
}

func launchDomain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func missingAgent(out []byte) bool {
	s := formatServiceCmdOutput(out)
	return strings.Contains(s, `Could not find service "io.agy.dcai"`) ||
		strings.Contains(s, "Could not find specified service") || s == "Boot-out failed: 3: No such process"
}

func stopLaunchAgent(path string) error {
	// Address the label, not the plist: a deleted plist can leave a KeepAlive job.
	target := launchDomain() + "/io.agy.dcai"
	out, err := runServiceCmd("launchctl", "bootout", target)
	if err != nil && !missingAgent(out) {
		bootErr := serviceError(path, "launchctl bootout "+target, out, err)
		if out, err := runServiceCmd("launchctl", "unload", path); err != nil {
			// A fresh install can return EIO for both commands. Only an
			// explicit missing-service probe proves there is no job to stop.
			if probe, probeErr := runServiceCmd("launchctl", "print", target); probeErr != nil && missingAgent(probe) {
				return nil
			}
			return errors.Join(bootErr, serviceError(path, "launchctl unload", out, err))
		}
	}
	// bootout can return before launchd finishes removing the job.
	deadline := time.Now().Add(5 * time.Second)
	for {
		out, err = runServiceCmd("launchctl", "print", target)
		if err != nil {
			if missingAgent(out) {
				return nil
			}
			return serviceError(path, "launchctl print "+target, out, err)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("LaunchAgent %s still loaded (%s)", target, path)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func uninstallLaunchAgent(home string) (string, error) {
	path := filepath.Join(home, "Library", "LaunchAgents", "io.agy.dcai.plist")
	if err := stopLaunchAgent(path); err != nil {
		return "", err
	}
	if err := removeServiceFile(path); err != nil {
		return "", err
	}
	return "Removed LaunchAgent: " + path, nil
}

func formatServiceCmdOutput(out []byte) string {
	return strings.Join(strings.Fields(strings.TrimSpace(string(out))), " ")
}

func wrapServiceCmdErr(unitKind, path, cmdDesc string, out []byte, err error, hint string) error {
	if detail := formatServiceCmdOutput(out); detail != "" {
		return fmt.Errorf("wrote %s at %s, but %q failed (%w: %s); %s", unitKind, path, cmdDesc, err, detail, hint)
	}
	return fmt.Errorf("wrote %s at %s, but %q failed (%w); %s", unitKind, path, cmdDesc, err, hint)
}

func installSystemdUser(absBin string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		return "", err
	}
	unitPath := filepath.Join(unitDir, "agy-dc-ai.service")
	content := fmt.Sprintf(`[Unit]
Description=Antigravity DCAI Local Gateway (agy-dc-ai)
After=network-online.target

[Service]
Type=simple
ExecStart=%s serve
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=default.target
`, quoteSystemdArg(absBin))
	if err := os.WriteFile(unitPath, []byte(content), 0o644); err != nil {
		return "", err
	}
	if out, err := runServiceCmd("systemctl", "--user", "daemon-reload"); err != nil {
		return "", wrapServiceCmdErr(
			"systemd user unit",
			unitPath,
			"systemctl --user daemon-reload",
			out,
			err,
			`ensure a systemd --user session is active or start the gateway manually with "agy-dc-ai serve"`,
		)
	}
	if out, err := runServiceCmd("systemctl", "--user", "enable", "agy-dc-ai.service"); err != nil {
		return "", wrapServiceCmdErr(
			"systemd user unit",
			unitPath,
			"systemctl --user enable agy-dc-ai.service",
			out,
			err,
			`check "systemctl --user status agy-dc-ai.service" or start the gateway manually with "agy-dc-ai serve"`,
		)
	}
	if out, err := runServiceCmd("systemctl", "--user", "restart", "agy-dc-ai.service"); err != nil {
		return "", wrapServiceCmdErr(
			"systemd user unit",
			unitPath,
			"systemctl --user restart agy-dc-ai.service",
			out,
			err,
			`check "systemctl --user status agy-dc-ai.service" and "journalctl --user -u agy-dc-ai.service", or start the gateway manually with "agy-dc-ai serve"`,
		)
	}
	return fmt.Sprintf("Installed and enabled systemd user service at %s", unitPath), nil
}

func installLaunchAgent(absBin string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	logDir := filepath.Join(home, "Library", "Logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return "", err
	}
	logPath := filepath.Join(logDir, "agy-dc-ai.log")
	plistPath := filepath.Join(dir, "io.agy.dcai.plist")
	if err := stopLaunchAgent(plistPath); err != nil {
		return "", err
	}
	content := buildLaunchAgentPlist(absBin, logPath)
	if err := os.WriteFile(plistPath, []byte(content), 0o644); err != nil {
		return "", err
	}
	domain := launchDomain()
	if bootOut, bootErr := runServiceCmd("launchctl", "bootstrap", domain, plistPath); bootErr != nil {
		if loadOut, loadErr := runServiceCmd("launchctl", "load", plistPath); loadErr != nil {
			return "", fmt.Errorf("%w; bootstrap from a logged-in macOS GUI session or run agy-dc-ai serve (logs: %s)", errors.Join(
				serviceError(plistPath, "launchctl bootstrap "+domain, bootOut, bootErr),
				serviceError(plistPath, "launchctl load", loadOut, loadErr),
			), logPath)
		}
	}
	return fmt.Sprintf("Installed and loaded LaunchAgent at %s (logs: %s)", plistPath, logPath), nil
}

func buildLaunchAgentPlist(absBin, logPath string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>io.agy.dcai</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>serve</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>%s</string>
  <key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`, xmlEscape(absBin), xmlEscape(logPath), xmlEscape(logPath))
}

func windowsStartupPath() (string, error) {
	appData := os.Getenv("APPDATA")
	if !filepath.IsAbs(appData) {
		return "", fmt.Errorf("APPDATA must be an absolute path")
	}
	return filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "Startup", "agy-dc-ai.vbs"), nil
}

func validGatewayPath(bin string) bool {
	return filepath.IsAbs(bin) && strings.EqualFold(filepath.Base(bin), "agy-dc-ai.exe") && !strings.ContainsAny(bin, "\r\n\"%")
}

// Read only our exact template. Never execute the existing script or infer
// ownership from a process name, a listening port, or an untrusted PID.
func stopWindowsStartup(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular Startup launcher: %s", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, tail, _ := strings.Cut(string(raw), `Run """`)
	bin, _, _ := strings.Cut(tail, `"" serve`)
	args := managedServeArgs
	if string(raw) == windowsLauncher(bin, "serve") {
		args = "serve" // Legacy launchers used the bare subcommand.
	}
	if !validGatewayPath(bin) || string(raw) != windowsLauncher(bin, args) {
		return fmt.Errorf("refusing to modify unrecognized Startup launcher: %s", path)
	}
	return windowsGateway(bin, "stop", "$serve='"+args+"'; "+stopWindowsScript)
}

func windowsGateway(bin, action, script string) error {
	encoded := base64.StdEncoding.EncodeToString([]byte(bin))
	command := "$ErrorActionPreference='Stop'; $bin=[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('" + encoded + "')); " + script
	out, err := runServiceCmd("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", command)
	if err != nil {
		return serviceError(bin, "PowerShell "+action+" gateway", out, err)
	}
	return nil
}

const stopWindowsScript = `
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$expected = [string][char]34 + $bin + [char]34 + ' ' + $serve
foreach ($row in (Get-CimInstance Win32_Process -Filter 'Name=''agy-dc-ai.exe''')) {
	if ($row.ExecutablePath -ne $bin) { continue }
	if (!$row.CommandLine) { throw 'Cannot verify gateway command line' }
	if ($row.CommandLine -cne $expected -and $row.CommandLine -cne ($bin + ' ' + $serve)) { continue }
    $owner = Invoke-CimMethod -InputObject $row -MethodName GetOwnerSid
    if ($owner.ReturnValue -ne 0) { throw 'Cannot verify gateway owner' }
	if ($owner.Sid -ne $sid) { continue }
	if ($serve -eq 'serve') { throw 'Legacy gateway cannot be distinguished from a manual run; stop it and retry' }
	try { $p = [Diagnostics.Process]::GetProcessById($row.ProcessId) }
	catch [ArgumentException] { continue }
	# Pin the handle and reject a recycled PID (CIM timestamps have microsecond precision).
	$null = $p.Handle
	if ($p.HasExited) { continue }
	if ($p.Path -ne $bin -or [Math]::Abs(($p.StartTime - $row.CreationDate).Ticks) -ge 10) { throw 'Gateway identity changed' }
    $p.Kill()
    if (!$p.WaitForExit(10000)) { throw 'Gateway still running' }
}`

// The flag terminator keeps the Startup marker out of serve's options.
const managedServeArgs = "serve -- agy-dc-ai-startup"

const startWindowsScript = `
$p = Start-Process -FilePath $bin -ArgumentList '` + managedServeArgs + `' -WindowStyle Hidden -PassThru
if ($p.WaitForExit(500)) { throw ('Gateway exited during startup: ' + $p.ExitCode) }`

func uninstallWindowsStartup() (string, error) {
	path, err := windowsStartupPath()
	if err != nil {
		return "", err
	}
	if err := stopWindowsStartup(path); err != nil {
		return "", err
	}
	if err := removeServiceFile(path); err != nil {
		return "", err
	}
	return "Removed Windows Startup launcher: " + path, nil
}

func installWindowsStartup(absBin string) (string, error) {
	vbsPath, err := windowsStartupPath()
	if err != nil {
		return "", err
	}
	if !validGatewayPath(absBin) {
		return "", fmt.Errorf("expected absolute path to agy-dc-ai.exe: %s", absBin)
	}
	if err := os.MkdirAll(filepath.Dir(vbsPath), 0o755); err != nil {
		return "", err
	}
	if err := stopWindowsStartup(vbsPath); err != nil {
		return "", err
	}
	content := buildWindowsStartupVBS(absBin)
	if err := os.WriteFile(vbsPath, []byte(content), 0o644); err != nil {
		return "", err
	}
	if err := windowsGateway(absBin, "start", startWindowsScript); err != nil {
		return "", fmt.Errorf("wrote %s: %w", vbsPath, err)
	}
	return fmt.Sprintf("Installed and started Windows Startup launcher at %s", vbsPath), nil
}

func buildWindowsStartupVBS(absBin string) string {
	return windowsLauncher(absBin, managedServeArgs)
}

func windowsLauncher(absBin, args string) string {
	escaped := strings.ReplaceAll(absBin, `"`, `""`)
	return fmt.Sprintf("Set WshShell = CreateObject(\"WScript.Shell\")\r\nWshShell.Run \"\"\"%s\"\" %s\", 0, False\r\n", escaped, args)
}

func quoteSystemdArg(s string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + replacer.Replace(s) + `"`
}

func xmlEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}
