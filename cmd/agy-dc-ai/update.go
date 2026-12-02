package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"agy-dc-ai/internal/updater"
)

func cmdUpdate(args []string) error {
	fset := flag.NewFlagSet("update", flag.ExitOnError)
	checkOnly := fset.Bool("check", false, "Only check whether a newer release is available")
	targetVer := fset.String("version", "", "Install a specific release tag (e.g. v0.2.0)")
	force := fset.Bool("force", false, "Reinstall even if already on the target version")
	noRestart := fset.Bool("no-restart", false, "Do not restart the background service or re-extract the plugin")
	jsonOut := fset.Bool("json", false, "Emit machine-readable JSON output")
	repo := fset.String("repo", updater.DefaultRepo, "GitHub repository (owner/name)")
	_ = fset.Parse(args)

	targetBin, err := resolveUpdateTargetBinary()
	if err != nil {
		return err
	}
	updater.CleanupOldBinary(targetBin)

	opts := updater.Options{
		Repo:           *repo,
		CurrentVersion: version,
		TargetVersion:  strings.TrimSpace(*targetVer),
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	res, rel, err := updater.Check(ctx, opts)
	if err != nil {
		return err
	}

	if *checkOnly {
		if *jsonOut {
			return printUpdateJSON(map[string]any{
				"ok":              true,
				"checkOnly":       true,
				"binaryPath":      targetBin,
				"currentVersion":  res.CurrentVersion,
				"latestVersion":   res.LatestVersion,
				"updateAvailable": res.UpdateAvailable,
				"assetName":       res.AssetName,
				"releaseUrl":      res.ReleaseURL,
				"publishedAt":     res.PublishedAt,
			})
		}
		if res.UpdateAvailable {
			fmt.Printf("Update available: %s -> %s (%s)\n", res.CurrentVersion, res.LatestVersion, res.ReleaseURL)
			fmt.Println("Run `agy-dc-ai update` to install.")
		} else {
			fmt.Printf("agy-dc-ai %s is up to date (latest: %s).\n", res.CurrentVersion, res.LatestVersion)
		}
		return nil
	}

	shouldInstall := *force || *targetVer != "" || res.UpdateAvailable
	if !shouldInstall {
		if *jsonOut {
			return printUpdateJSON(map[string]any{
				"ok":             true,
				"updated":        false,
				"binaryPath":     targetBin,
				"currentVersion": res.CurrentVersion,
				"latestVersion":  res.LatestVersion,
			})
		}
		fmt.Printf("agy-dc-ai %s is already up to date.\n", res.CurrentVersion)
		return nil
	}

	if !*jsonOut {
		fmt.Printf("==> Downloading %s (%s)...\n", rel.TagName, rel.AssetName)
	}
	tmpPath, err := updater.DownloadAndVerify(ctx, rel, filepath.Dir(targetBin), opts)
	if err != nil {
		return err
	}

	if !*jsonOut {
		fmt.Printf("==> Verified SHA-256 checksum. Replacing %s...\n", targetBin)
	}
	if err := updater.ReplaceBinary(tmpPath, targetBin); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	restarted := false
	pluginUpdated := false
	if !*noRestart {
		if runtime.GOOS == "windows" {
			stopOtherWindowsGatewayProcesses()
		}
		if err := runSelfPostUpdate(targetBin, *jsonOut, "install", "--sync"); err != nil {
			return fmt.Errorf("updated binary to %s, but restarting service failed: %w", rel.TagName, err)
		}
		restarted = true
		if err := runSelfPostUpdate(targetBin, *jsonOut, "install-plugin"); err != nil {
			return fmt.Errorf("updated binary to %s, but refreshing Antigravity plugin failed: %w", rel.TagName, err)
		}
		pluginUpdated = true
	}

	if *jsonOut {
		return printUpdateJSON(map[string]any{
			"ok":             true,
			"updated":        true,
			"binaryPath":     targetBin,
			"currentVersion": res.CurrentVersion,
			"newVersion":     rel.TagName,
			"releaseUrl":     rel.HTMLURL,
			"restarted":      restarted,
			"pluginUpdated":  pluginUpdated,
		})
	}
	fmt.Printf("✓ Updated agy-dc-ai: %s -> %s\n", res.CurrentVersion, rel.TagName)
	return nil
}

func resolveUpdateTargetBinary() (string, error) {
	if exe, err := os.Executable(); err == nil && exe != "" {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
			return resolved, nil
		}
		return exe, nil
	}
	if home, err := os.UserHomeDir(); err == nil {
		if p := resolveInstalledBinaryPath(home); p != "" {
			return p, nil
		}
	}
	return "", fmt.Errorf("could not locate installed agy-dc-ai executable")
}

func runSelfPostUpdate(binPath string, quiet bool, args ...string) error {
	cmd := exec.Command(binPath, args...)
	if quiet {
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
	} else {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}
	return cmd.Run()
}

func stopOtherWindowsGatewayProcesses() {
	filter := fmt.Sprintf("PID ne %d", os.Getpid())
	_ = exec.Command("taskkill", "/F", "/IM", "agy-dc-ai.exe", "/FI", filter).Run()
	time.Sleep(300 * time.Millisecond)
}

func printUpdateJSON(v map[string]any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}
