package antigravity

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func setTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", home)
	return home
}

func mockServiceRunner(t *testing.T, fn func(name string, args ...string) ([]byte, error)) {
	t.Helper()
	orig := runServiceCmd
	runServiceCmd = fn
	t.Cleanup(func() {
		runServiceCmd = orig
	})
}

func TestInstallSystemdUserSuccess(t *testing.T) {
	home := setTestHome(t)

	var calls [][]string
	mockServiceRunner(t, func(name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		return nil, nil
	})

	binPath := `/opt/My "Apps"/agy-dc-ai`
	msg, err := installSystemdUser(binPath)
	if err != nil {
		t.Fatalf("installSystemdUser: %v", err)
	}
	unitPath := filepath.Join(home, ".config", "systemd", "user", "agy-dc-ai.service")
	if !strings.Contains(msg, unitPath) {
		t.Fatalf("expected success message to mention %s, got %q", unitPath, msg)
	}
	raw, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("read written unit: %v", err)
	}
	if !strings.Contains(string(raw), `ExecStart="/opt/My \"Apps\"/agy-dc-ai" serve`) {
		t.Fatalf("unexpected unit content:\n%s", raw)
	}

	wantCalls := [][]string{
		{"systemctl", "--user", "daemon-reload"},
		{"systemctl", "--user", "enable", "agy-dc-ai.service"},
		{"systemctl", "--user", "restart", "agy-dc-ai.service"},
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("systemctl calls = %#v, want %#v", calls, wantCalls)
	}
}

func TestInstallSystemdUserFailuresSurfaceActionableErrors(t *testing.T) {
	cases := []struct {
		name      string
		failStep  string
		output    string
		wantCalls int
		wantCmd   string
	}{
		{
			name:      "daemon-reload fails without user bus",
			failStep:  "daemon-reload",
			output:    "Failed to connect to bus: No medium found\n",
			wantCalls: 1,
			wantCmd:   "systemctl --user daemon-reload",
		},
		{
			name:      "enable fails",
			failStep:  "enable",
			output:    "Failed to enable unit: permission denied\n",
			wantCalls: 2,
			wantCmd:   "systemctl --user enable agy-dc-ai.service",
		},
		{
			name:      "restart fails",
			failStep:  "restart",
			output:    "Job for agy-dc-ai.service failed because the control process exited with error code.\n",
			wantCalls: 3,
			wantCmd:   "systemctl --user restart agy-dc-ai.service",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := setTestHome(t)

			sentinel := errors.New("exit status 1")
			callCount := 0
			mockServiceRunner(t, func(name string, args ...string) ([]byte, error) {
				callCount++
				if name == "systemctl" && len(args) >= 2 && args[1] == tc.failStep {
					return []byte(tc.output), sentinel
				}
				return nil, nil
			})

			msg, err := installSystemdUser("/usr/local/bin/agy-dc-ai")
			if err == nil {
				t.Fatalf("expected error when %s fails, got msg=%q", tc.failStep, msg)
			}
			if !errors.Is(err, sentinel) {
				t.Fatalf("expected wrapped sentinel error, got %v", err)
			}
			if callCount != tc.wantCalls {
				t.Fatalf("callCount = %d, want %d", callCount, tc.wantCalls)
			}
			unitPath := filepath.Join(home, ".config", "systemd", "user", "agy-dc-ai.service")
			if _, statErr := os.Stat(unitPath); statErr != nil {
				t.Fatalf("unit file should still be written before failure: %v", statErr)
			}
			errText := err.Error()
			for _, want := range []string{unitPath, tc.wantCmd, strings.TrimSpace(tc.output), "agy-dc-ai serve"} {
				if !strings.Contains(errText, want) {
					t.Fatalf("error %q missing expected detail %q", errText, want)
				}
			}
		})
	}
}

func TestInstallLaunchAgentSuccess(t *testing.T) {
	home := setTestHome(t)

	var calls [][]string
	mockServiceRunner(t, func(name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		if name == "launchctl" && (args[0] == "bootout" || args[0] == "print") {
			return []byte("Could not find specified service"), errors.New("exit status 113")
		}
		return nil, nil
	})

	msg, err := installLaunchAgent("/usr/local/bin/agy-dc-ai")
	if err != nil {
		t.Fatalf("installLaunchAgent: %v", err)
	}
	plistPath := filepath.Join(home, "Library", "LaunchAgents", "io.agy.dcai.plist")
	if !strings.Contains(msg, plistPath) {
		t.Fatalf("expected message to mention %s, got %q", plistPath, msg)
	}
	if _, err := os.Stat(plistPath); err != nil {
		t.Fatalf("expected plist written at %s: %v", plistPath, err)
	}
	// bootstrap succeeded, so legacy load must not be called.
	if len(calls) != 3 || calls[2][1] != "bootstrap" {
		t.Fatalf("expected 3 calls ending in bootstrap, got %#v", calls)
	}
}

func TestInstallLaunchAgentFallbackToLoad(t *testing.T) {
	_ = setTestHome(t)

	var calls [][]string
	mockServiceRunner(t, func(name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		if args[0] == "print" {
			return []byte(`Could not find service "io.agy.dcai"`), errors.New("exit status 113")
		}
		if name == "launchctl" && len(args) > 0 && args[0] == "bootstrap" {
			return []byte("Bootstrap failed: 5: Input/output error"), errors.New("exit status 5")
		}
		return nil, nil
	})

	msg, err := installLaunchAgent("/usr/local/bin/agy-dc-ai")
	if err != nil {
		t.Fatalf("expected fallback load to succeed, got %v", err)
	}
	if !strings.Contains(msg, "io.agy.dcai.plist") {
		t.Fatalf("unexpected msg: %q", msg)
	}
	if len(calls) != 4 || calls[3][1] != "load" {
		t.Fatalf("expected 4 calls ending in load fallback, got %#v", calls)
	}
}

func TestInstallLaunchAgentFailureSurfacesActionableError(t *testing.T) {
	home := setTestHome(t)

	bootErr := errors.New("exit status 5")
	loadErr := errors.New("exit status 1")
	mockServiceRunner(t, func(name string, args ...string) ([]byte, error) {
		if name == "launchctl" && len(args) > 0 {
			switch args[0] {
			case "print":
				return []byte("Could not find specified service"), errors.New("exit status 113")
			case "bootstrap":
				return []byte("Bootstrap failed: 5: Input/output error\n"), bootErr
			case "load":
				return []byte("Load failed: 125: Domain does not support specified action\n"), loadErr
			}
		}
		return nil, nil
	})

	msg, err := installLaunchAgent("/usr/local/bin/agy-dc-ai")
	if err == nil {
		t.Fatalf("expected error when both bootstrap and load fail, got msg=%q", msg)
	}
	if !errors.Is(err, loadErr) || !errors.Is(err, bootErr) {
		t.Fatalf("expected wrapped load fallback error, got %v", err)
	}
	plistPath := filepath.Join(home, "Library", "LaunchAgents", "io.agy.dcai.plist")
	if _, statErr := os.Stat(plistPath); statErr != nil {
		t.Fatalf("plist should still be written before failure: %v", statErr)
	}
	errText := err.Error()
	for _, want := range []string{
		plistPath,
		"Bootstrap failed: 5: Input/output error",
		"Load failed: 125: Domain does not support specified action",
		"launchctl bootstrap",
		"agy-dc-ai serve",
	} {
		if !strings.Contains(errText, want) {
			t.Fatalf("error %q missing expected detail %q", errText, want)
		}
	}
}

func writeServiceFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestUninstallSystemdUser(t *testing.T) {
	for _, fail := range []string{"", "stop", "disable", "daemon-reload", "show", "active", "enabled"} {
		t.Run("failure="+fail, func(t *testing.T) {
			home := setTestHome(t)
			path := filepath.Join(home, ".config", "systemd", "user", systemdUnit)
			writeServiceFixture(t, path, "old")
			failure := errors.New("bus failure")
			var actions []string
			mockServiceRunner(t, func(name string, args ...string) ([]byte, error) {
				if name != "systemctl" || args[0] != "--user" {
					t.Fatalf("unexpected command %s %v", name, args)
				}
				actions = append(actions, args[1])
				if args[1] == fail {
					return []byte("Failed to connect to bus: No such file or directory"), failure
				}
				if args[1] == "show" {
					state := "LoadState=not-found\nActiveState=inactive\n"
					if fail == "active" {
						state = "LoadState=not-found\nActiveState=active"
					} else if fail == "enabled" {
						state += "UnitFileState=enabled"
					}
					return []byte(state), nil
				}
				if len(actions) > 4 {
					switch args[1] {
					case "stop":
						return []byte("Failed to stop agy-dc-ai.service: Unit agy-dc-ai.service not loaded."), failure
					case "disable":
						return []byte("Failed to disable unit: Unit file agy-dc-ai.service does not exist."), failure
					}
				}
				return nil, nil
			})
			msg, err := uninstallSystemdUser(home)
			if fail != "" {
				if err == nil || msg != "" || !strings.Contains(err.Error(), path) {
					t.Fatalf("unexpected result: %q %v", msg, err)
				}
				if fail != "active" && fail != "enabled" && !errors.Is(err, failure) {
					t.Fatalf("lost failure: %v", err)
				}
				if fail == "stop" || fail == "disable" {
					if _, err := os.Stat(path); err != nil {
						t.Fatal(err)
					}
				}
				return
			}
			if err != nil || strings.Join(actions, " ") != "stop disable daemon-reload show" {
				t.Fatalf("actions=%v err=%v", actions, err)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unit not removed: %v", err)
			}
			if _, err := uninstallSystemdUser(home); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLaunchAgentDelayedBootout(t *testing.T) {
	probes := 0
	mockServiceRunner(t, func(name string, args ...string) ([]byte, error) {
		if args[0] == "print" {
			probes++
			if probes == 2 {
				return []byte("Could not find specified service"), errors.New("exit status 113")
			}
		}
		return nil, nil
	})
	if err := stopLaunchAgent("test.plist"); err != nil || probes != 2 {
		t.Fatalf("probes=%d err=%v", probes, err)
	}
}

func TestLaunchAgentLifecycle(t *testing.T) {
	for _, mode := range []string{"fallback", "loaded", "probe error", "repair failure"} {
		t.Run(mode, func(t *testing.T) {
			home := setTestHome(t)
			path := filepath.Join(home, "Library", "LaunchAgents", "io.agy.dcai.plist")
			writeServiceFixture(t, path, "old")
			failure := errors.New("permission denied")
			missing := errors.New("exit status 113")
			var actions []string
			mockServiceRunner(t, func(name string, args ...string) ([]byte, error) {
				actions = append(actions, args[0])
				if name != "launchctl" || (args[0] != "unload" && args[1] != launchDomain()+"/io.agy.dcai") {
					t.Fatalf("unexpected %s %v", name, args)
				}
				switch args[0] {
				case "bootout":
					if len(actions) > 3 {
						return []byte("Could not find specified service"), missing
					}
					return []byte("Boot-out failed"), failure
				case "unload":
					if mode == "repair failure" {
						return []byte("Unload failed"), failure
					}
				case "print":
					if mode == "probe error" {
						return []byte("Could not find domain"), failure
					}
					if mode == "fallback" {
						return []byte("Could not find specified service"), missing
					}
				}
				return nil, nil
			})
			var err error
			if mode == "repair failure" {
				_, err = installLaunchAgent("/new/agy-dc-ai")
			} else {
				_, err = uninstallLaunchAgent(home)
			}
			if mode == "fallback" {
				if err != nil || strings.Join(actions, " ") != "bootout unload print" {
					t.Fatalf("actions=%v err=%v", actions, err)
				}
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("plist not removed: %v", err)
				}
				if _, err := uninstallLaunchAgent(home); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || (mode != "loaded" && !errors.Is(err, failure)) {
				t.Fatalf("unexpected error: %v", err)
			}
			if raw, err := os.ReadFile(path); err != nil || string(raw) != "old" {
				t.Fatalf("old plist lost: %s %v", raw, err)
			}
		})
	}
}

func TestWindowsStartupLifecycle(t *testing.T) {
	home := setTestHome(t)
	bin := filepath.Join(home, "App's Dir", "agy-dc-ai.exe")
	path, err := windowsStartupPath()
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	var failure error
	mockServiceRunner(t, func(name string, args ...string) ([]byte, error) {
		cmd := args[len(args)-1]
		if name != "powershell.exe" || strings.Contains(cmd, bin) || !strings.Contains(cmd, base64.StdEncoding.EncodeToString([]byte(bin))) {
			t.Fatalf("unexpected command: %s %v", name, args)
		}
		if strings.Contains(cmd, "Start-Process") {
			actions = append(actions, "start")
		} else {
			actions = append(actions, "stop")
			for _, guard := range []string{"ExecutablePath -ne $bin", "CommandLine -cne $expected", "GetOwnerSid", "Sid -ne $sid", "CreationDate", "WaitForExit"} {
				if !strings.Contains(cmd, guard) {
					t.Errorf("missing %s", guard)
				}
			}
		}
		return []byte("diagnostic"), failure
	})
	failure = errors.New("cannot start")
	if _, err := installWindowsStartup(bin); !errors.Is(err, failure) {
		t.Fatalf("lost start failure: %v", err)
	}
	failure = nil
	if _, err := installWindowsStartup(bin); err != nil {
		t.Fatal(err)
	}
	failure = errors.New("cannot stop")
	if _, err := uninstallWindowsStartup(); !errors.Is(err, failure) {
		t.Fatalf("lost stop failure: %v", err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != buildWindowsStartupVBS(bin) {
		t.Fatalf("launcher lost: %s %v", raw, err)
	}
	failure = nil
	for range 2 {
		if _, err := uninstallWindowsStartup(); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(actions, " "); got != "start stop start stop stop" {
		t.Fatalf("actions: %s", got)
	}
}

func TestWindowsLegacyRepairPreservesAmbiguousGateway(t *testing.T) {
	home := setTestHome(t)
	path, err := windowsStartupPath()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, "agy-dc-ai.exe")
	legacy := windowsLauncher(bin, "serve")
	writeServiceFixture(t, path, legacy)
	failure := errors.New("ambiguous gateway")
	mockServiceRunner(t, func(name string, args ...string) ([]byte, error) {
		cmd := args[len(args)-1]
		guard := strings.Index(cmd, "if ($serve -eq 'serve') { throw")
		if name != "powershell.exe" || !strings.Contains(cmd, "$serve='serve';") || guard < 0 || guard > strings.Index(cmd, "$p.Kill()") {
			t.Fatalf("unsafe legacy repair: %s %v", name, args)
		}
		return nil, failure
	})
	if _, err := installWindowsStartup(bin); !errors.Is(err, failure) {
		t.Fatalf("lost stop error: %v", err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != legacy {
		t.Fatalf("legacy launcher changed: %s %v", raw, err)
	}
}

func TestUnsafeServicePaths(t *testing.T) {
	home := setTestHome(t)
	mockServiceRunner(t, func(string, ...string) ([]byte, error) {
		t.Fatal("unexpected command")
		return nil, nil
	})
	path, err := windowsStartupPath()
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{buildWindowsStartupVBS(filepath.Join(home, "other.exe")), buildWindowsStartupVBS(filepath.Join(home, "agy-dc-ai.exe")) + "extra"} {
		writeServiceFixture(t, path, raw)
		if _, err := uninstallWindowsStartup(); err == nil {
			t.Fatal("accepted unknown launcher")
		}
	}
	for _, value := range []string{"", "relative"} {
		t.Setenv("APPDATA", value)
		if _, err := uninstallWindowsStartup(); err == nil {
			t.Fatal("accepted invalid APPDATA")
		}
	}
	if err := removeServiceFile(t.TempDir()); err == nil {
		t.Fatal("accepted directory as service file")
	}
}
