package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.2.1", "0.2.0", 1},
		{"0.2.0", "v0.2.0", 0},
		{"v0.2.0", "v0.3.0", -1},
		{"v1.0.0", "v1.0.0-rc.1", 1},
		{"v1.0.0-rc.1", "v1.0.0-rc.2", -1},
		{"v1.0.0-rc.10", "v1.0.0-rc.2", 1},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestAssetName(t *testing.T) {
	if got, err := AssetName("darwin", "arm64"); err != nil || got != "agy-dc-ai-darwin-arm64" {
		t.Fatalf("darwin/arm64 = (%q, %v)", got, err)
	}
	if got, err := AssetName("windows", "arm64"); err != nil || got != "agy-dc-ai-windows-arm64.exe" {
		t.Fatalf("windows/arm64 = (%q, %v)", got, err)
	}
	if _, err := AssetName("plan9", "amd64"); err == nil {
		t.Fatal("expected error for unsupported OS")
	}
}

func TestParseSHA256Sums(t *testing.T) {
	raw := `
# comment
aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa  agy-dc-ai-linux-amd64
BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB *agy-dc-ai-windows-amd64.exe
invalid-short  ignored
`
	m := ParseSHA256Sums(raw)
	if len(m) != 2 {
		t.Fatalf("got %d entries, want 2: %#v", len(m), m)
	}
	if m["agy-dc-ai-windows-amd64.exe"] != strings.Repeat("b", 64) {
		t.Fatalf("unexpected hash for windows asset: %q", m["agy-dc-ai-windows-amd64.exe"])
	}
}

func TestCheckDownloadAndVerify(t *testing.T) {
	payload := []byte("#!/bin/sh\necho agy-dc-ai v0.3.0\n")
	sumBytes := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sumBytes[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/dabeecao/agy-dc-ai/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":     "v0.3.0",
				"html_url":     "https://github.com/dabeecao/agy-dc-ai/releases/tag/v0.3.0",
				"published_at": "2026-12-03T00:00:00Z",
				"assets": []map[string]any{
					{"name": "agy-dc-ai-linux-amd64", "browser_download_url": srv.URL + "/dl/agy-dc-ai-linux-amd64", "size": len(payload)},
					{"name": "SHA256SUMS.txt", "browser_download_url": srv.URL + "/dl/SHA256SUMS.txt", "size": 128},
				},
			})
		case "/dl/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumHex + "  agy-dc-ai-linux-amd64\n"))
		case "/dl/agy-dc-ai-linux-amd64":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	opts := Options{
		APIBase:                  srv.URL,
		CurrentVersion:           "0.2.0",
		GOOS:                     "linux",
		GOARCH:                   "amd64",
		AllowInsecureHTTPForTest: true,
	}
	res, info, err := Check(context.Background(), opts)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !res.UpdateAvailable || res.LatestVersion != "v0.3.0" {
		t.Fatalf("unexpected CheckResult: %+v", res)
	}

	destDir := t.TempDir()
	tmpPath, err := DownloadAndVerify(context.Background(), info, destDir, opts)
	if err != nil {
		t.Fatalf("DownloadAndVerify failed: %v", err)
	}
	got, err := os.ReadFile(tmpPath)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("downloaded payload mismatch: err=%v len=%d", err, len(got))
	}

	// Verify replaceBinaryForOS on Unix and Windows swap semantics.
	target := filepath.Join(destDir, "agy-dc-ai")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := replaceBinaryForOS(tmpPath, target, "linux"); err != nil {
		t.Fatalf("replace unix: %v", err)
	}
	replaced, _ := os.ReadFile(target)
	if string(replaced) != string(payload) {
		t.Fatalf("replaced content = %q", string(replaced))
	}
}

func TestDownloadAndVerifyChecksumMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS.txt":
			_, _ = w.Write([]byte(strings.Repeat("0", 64) + "  agy-dc-ai-linux-amd64\n"))
		case "/bin":
			_, _ = w.Write([]byte("tampered"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	destDir := t.TempDir()
	info := ReleaseInfo{
		TagName:      "v0.3.0",
		AssetName:    "agy-dc-ai-linux-amd64",
		AssetURL:     srv.URL + "/bin",
		ChecksumsURL: srv.URL + "/SHA256SUMS.txt",
	}
	_, err := DownloadAndVerify(context.Background(), info, destDir, Options{
		GOOS:                     "linux",
		GOARCH:                   "amd64",
		AllowInsecureHTTPForTest: true,
	})
	if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
	entries, _ := os.ReadDir(destDir)
	if len(entries) != 0 {
		t.Fatalf("expected temp file cleanup on mismatch, found %d entries", len(entries))
	}
}

func TestReplaceBinaryForOSWindowsSwap(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "agy-dc-ai.exe")
	tmp := filepath.Join(dir, ".tmp-new.exe")
	if err := os.WriteFile(target, []byte("old-exe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, []byte("new-exe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := replaceBinaryForOS(tmp, target, "windows"); err != nil {
		t.Fatalf("windows swap failed: %v", err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "new-exe" {
		t.Fatalf("target content = %q", string(got))
	}
	if _, err := os.Stat(target + ".old"); err != nil {
		t.Fatalf("expected .old backup before cleanup: %v", err)
	}
	CleanupOldBinary(target)
	if _, err := os.Stat(target + ".old"); !os.IsNotExist(err) {
		t.Fatalf("expected .old backup removed, got %v", err)
	}
}

func TestCheckEnforcesHTTPS(t *testing.T) {
	_, _, err := Check(context.Background(), Options{
		APIBase: "http://api.github.com",
	})
	if err == nil || !strings.Contains(err.Error(), "https required") {
		t.Fatalf("expected https required error, got %v", err)
	}
}
