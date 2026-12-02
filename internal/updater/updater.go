// Package updater checks GitHub Releases, downloads platform binaries with
// SHA-256 verification, and replaces the installed executable safely.
package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultRepo is the upstream GitHub repository slug.
	DefaultRepo = "dabeecao/agy-dc-ai"
	// DefaultAPIBase is the GitHub REST API base URL.
	DefaultAPIBase = "https://api.github.com"

	checksumsAssetName = "SHA256SUMS.txt"
	maxChecksumsBytes  = 1 << 20   // 1 MiB
	maxBinaryBytes     = 100 << 20 // 100 MiB
	maxAPIBytes        = 2 << 20   // 2 MiB
	requestTimeout     = 2 * time.Minute
)

// Options configures release lookup and downloads.
type Options struct {
	Repo                     string
	APIBase                  string
	CurrentVersion           string
	TargetVersion            string
	GOOS                     string
	GOARCH                   string
	HTTPClient               *http.Client
	AllowInsecureHTTPForTest bool
}

// ReleaseInfo describes the resolved GitHub release and target platform asset.
type ReleaseInfo struct {
	TagName      string `json:"tagName"`
	HTMLURL      string `json:"htmlUrl"`
	PublishedAt  string `json:"publishedAt,omitempty"`
	AssetName    string `json:"assetName"`
	AssetURL     string `json:"assetUrl"`
	AssetSize    int64  `json:"assetSize"`
	ChecksumsURL string `json:"checksumsUrl"`
}

// CheckResult summarizes version comparison between the running binary and release.
type CheckResult struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion"`
	UpdateAvailable bool   `json:"updateAvailable"`
	AssetName       string `json:"assetName"`
	ReleaseURL      string `json:"releaseUrl"`
	PublishedAt     string `json:"publishedAt,omitempty"`
}

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	HTMLURL     string        `json:"html_url"`
	PublishedAt string        `json:"published_at"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

var supportedTargets = map[string]string{
	"linux/amd64":   "agy-dc-ai-linux-amd64",
	"linux/arm64":   "agy-dc-ai-linux-arm64",
	"darwin/amd64":  "agy-dc-ai-darwin-amd64",
	"darwin/arm64":  "agy-dc-ai-darwin-arm64",
	"windows/amd64": "agy-dc-ai-windows-amd64.exe",
	"windows/arm64": "agy-dc-ai-windows-arm64.exe",
}

// AssetName returns the expected release asset filename for goos/goarch.
func AssetName(goos, goarch string) (string, error) {
	key := strings.ToLower(strings.TrimSpace(goos)) + "/" + strings.ToLower(strings.TrimSpace(goarch))
	if name, ok := supportedTargets[key]; ok {
		return name, nil
	}
	return "", fmt.Errorf("unsupported platform %s", key)
}

// CompareVersions compares two semantic version strings (with optional leading 'v').
// It returns 1 if a > b, -1 if a < b, and 0 if equal.
func CompareVersions(a, b string) int {
	pa, okA := parseSemver(a)
	pb, okB := parseSemver(b)
	if !okA || !okB {
		na := strings.TrimPrefix(strings.TrimSpace(a), "v")
		nb := strings.TrimPrefix(strings.TrimSpace(b), "v")
		return strings.Compare(na, nb)
	}
	for i := range 3 {
		if pa.nums[i] != pb.nums[i] {
			if pa.nums[i] > pb.nums[i] {
				return 1
			}
			return -1
		}
	}
	if pa.pre == pb.pre {
		return 0
	}
	if pa.pre == "" {
		return 1
	}
	if pb.pre == "" {
		return -1
	}
	return comparePrerelease(pa.pre, pb.pre)
}

type semver struct {
	nums [3]int
	pre  string
}

func parseSemver(raw string) (semver, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return semver{}, false
	}
	var out semver
	out.pre = pre
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return semver{}, false
		}
		out.nums[i] = n
	}
	return out, true
}

func comparePrerelease(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	limit := min(len(pa), len(pb))
	for i := range limit {
		if pa[i] == pb[i] {
			continue
		}
		na, errA := strconv.Atoi(pa[i])
		nb, errB := strconv.Atoi(pb[i])
		switch {
		case errA == nil && errB == nil:
			if na > nb {
				return 1
			}
			return -1
		case errA == nil:
			return -1
		case errB == nil:
			return 1
		default:
			if pa[i] > pb[i] {
				return 1
			}
			return -1
		}
	}
	if len(pa) > len(pb) {
		return 1
	}
	if len(pa) < len(pb) {
		return -1
	}
	return 0
}

// ParseSHA256Sums parses sha256sum / shasum -a 256 output into filename -> lowercase hex map.
func ParseSHA256Sums(content string) map[string]string {
	out := make(map[string]string)
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(strings.TrimSpace(fields[0]))
		name := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
		if len(sum) == 64 && isHexString(sum) && name != "" {
			out[name] = sum
		}
	}
	return out
}

// VerifySHA256 validates that the file at path hashes to expectedHex.
func VerifySHA256(path, expectedHex string) error {
	expected := strings.ToLower(strings.TrimSpace(expectedHex))
	if len(expected) != 64 || !isHexString(expected) {
		return fmt.Errorf("invalid SHA-256 digest %q", expectedHex)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != expected {
		return fmt.Errorf("SHA-256 mismatch: got %s, want %s", actual, expected)
	}
	return nil
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// Check queries GitHub Releases and compares the resolved release with opts.CurrentVersion.
func Check(ctx context.Context, opts Options) (CheckResult, ReleaseInfo, error) {
	opts = normalizeOptions(opts)
	if err := validateRepo(opts.Repo); err != nil {
		return CheckResult{}, ReleaseInfo{}, err
	}
	if err := validateURLScheme(opts.APIBase, opts.AllowInsecureHTTPForTest); err != nil {
		return CheckResult{}, ReleaseInfo{}, fmt.Errorf("invalid API base URL: %w", err)
	}
	assetName, err := AssetName(opts.GOOS, opts.GOARCH)
	if err != nil {
		return CheckResult{}, ReleaseInfo{}, err
	}

	endpoint := strings.TrimRight(opts.APIBase, "/") + "/repos/" + opts.Repo + "/releases/latest"
	if target := strings.TrimSpace(opts.TargetVersion); target != "" {
		if !strings.HasPrefix(target, "v") {
			target = "v" + target
		}
		endpoint = strings.TrimRight(opts.APIBase, "/") + "/repos/" + opts.Repo + "/releases/tags/" + url.PathEscape(target)
	}

	client := buildHTTPClient(opts)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return CheckResult{}, ReleaseInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "agy-dc-ai-updater")

	resp, err := client.Do(req)
	if err != nil {
		return CheckResult{}, ReleaseInfo{}, fmt.Errorf("query GitHub releases: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		if strings.TrimSpace(opts.TargetVersion) != "" {
			return CheckResult{}, ReleaseInfo{}, fmt.Errorf("release %q not found in %s", opts.TargetVersion, opts.Repo)
		}
		return CheckResult{}, ReleaseInfo{}, fmt.Errorf("no published releases found yet for %s", opts.Repo)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return CheckResult{}, ReleaseInfo{}, fmt.Errorf("GitHub API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAPIBytes)).Decode(&rel); err != nil {
		return CheckResult{}, ReleaseInfo{}, fmt.Errorf("decode GitHub release: %w", err)
	}
	if strings.TrimSpace(rel.TagName) == "" {
		return CheckResult{}, ReleaseInfo{}, errors.New("GitHub release response is missing tag_name")
	}

	var assetURL, checksumsURL string
	var assetSize int64
	for _, a := range rel.Assets {
		switch a.Name {
		case assetName:
			assetURL = a.BrowserDownloadURL
			assetSize = a.Size
		case checksumsAssetName:
			checksumsURL = a.BrowserDownloadURL
		}
	}
	if assetURL == "" {
		return CheckResult{}, ReleaseInfo{}, fmt.Errorf("release %s does not contain asset %s", rel.TagName, assetName)
	}
	if checksumsURL == "" {
		return CheckResult{}, ReleaseInfo{}, fmt.Errorf("release %s does not contain %s", rel.TagName, checksumsAssetName)
	}

	info := ReleaseInfo{
		TagName:      rel.TagName,
		HTMLURL:      rel.HTMLURL,
		PublishedAt:  rel.PublishedAt,
		AssetName:    assetName,
		AssetURL:     assetURL,
		AssetSize:    assetSize,
		ChecksumsURL: checksumsURL,
	}
	res := CheckResult{
		CurrentVersion:  normalizeVersionLabel(opts.CurrentVersion),
		LatestVersion:   normalizeVersionLabel(rel.TagName),
		UpdateAvailable: CompareVersions(rel.TagName, opts.CurrentVersion) > 0,
		AssetName:       assetName,
		ReleaseURL:      rel.HTMLURL,
		PublishedAt:     rel.PublishedAt,
	}
	return res, info, nil
}

// DownloadAndVerify downloads SHA256SUMS.txt and the platform binary into destDir,
// verifies the SHA-256 digest strictly, marks the temp binary executable on Unix,
// and returns the temp file path.
func DownloadAndVerify(ctx context.Context, info ReleaseInfo, destDir string, opts Options) (string, error) {
	opts = normalizeOptions(opts)
	if err := validateURLScheme(info.ChecksumsURL, opts.AllowInsecureHTTPForTest); err != nil {
		return "", fmt.Errorf("invalid checksums URL: %w", err)
	}
	if err := validateURLScheme(info.AssetURL, opts.AllowInsecureHTTPForTest); err != nil {
		return "", fmt.Errorf("invalid asset URL: %w", err)
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}

	client := buildHTTPClient(opts)
	sumsRaw, err := fetchLimitedText(ctx, client, info.ChecksumsURL, maxChecksumsBytes)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", checksumsAssetName, err)
	}
	sums := ParseSHA256Sums(sumsRaw)
	expectedHex, ok := sums[info.AssetName]
	if !ok {
		return "", fmt.Errorf("%s does not list checksum for %s", checksumsAssetName, info.AssetName)
	}

	tmp, err := os.CreateTemp(destDir, ".agy-dc-ai-update-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	keepFile := false
	defer func() {
		_ = tmp.Close()
		if !keepFile {
			_ = os.Remove(tmpPath)
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.AssetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "agy-dc-ai-updater")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", info.AssetName, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s returned HTTP %d", info.AssetName, resp.StatusCode)
	}

	n, err := io.Copy(tmp, io.LimitReader(resp.Body, maxBinaryBytes+1))
	if err != nil {
		return "", fmt.Errorf("write %s: %w", info.AssetName, err)
	}
	if n > maxBinaryBytes {
		return "", fmt.Errorf("asset %s exceeds max allowed size (%d bytes)", info.AssetName, maxBinaryBytes)
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	if err := VerifySHA256(tmpPath, expectedHex); err != nil {
		return "", err
	}
	if opts.GOOS != "windows" {
		if err := os.Chmod(tmpPath, 0o755); err != nil {
			return "", err
		}
	}

	keepFile = true
	return tmpPath, nil
}

// ReplaceBinary atomically replaces targetPath with the verified binary at tmpPath.
func ReplaceBinary(tmpPath, targetPath string) error {
	return replaceBinaryForOS(tmpPath, targetPath, runtime.GOOS)
}

func replaceBinaryForOS(tmpPath, targetPath, goos string) error {
	if goos != "windows" {
		return os.Rename(tmpPath, targetPath)
	}
	oldPath := targetPath + ".old"
	_ = os.Remove(oldPath)

	hadOriginal := false
	if _, err := os.Stat(targetPath); err == nil {
		if err := os.Rename(targetPath, oldPath); err != nil {
			return fmt.Errorf("move current Windows binary out of the way: %w", err)
		}
		hadOriginal = true
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		if hadOriginal {
			_ = os.Rename(oldPath, targetPath)
		}
		return fmt.Errorf("install new Windows binary: %w", err)
	}
	return nil
}

// CleanupOldBinary removes any leftover .old executable created during a Windows update.
func CleanupOldBinary(targetPath string) {
	if strings.TrimSpace(targetPath) == "" {
		return
	}
	_ = os.Remove(targetPath + ".old")
}

func normalizeOptions(opts Options) Options {
	if strings.TrimSpace(opts.Repo) == "" {
		opts.Repo = DefaultRepo
	}
	if strings.TrimSpace(opts.APIBase) == "" {
		opts.APIBase = DefaultAPIBase
	}
	if strings.TrimSpace(opts.GOOS) == "" {
		opts.GOOS = runtime.GOOS
	}
	if strings.TrimSpace(opts.GOARCH) == "" {
		opts.GOARCH = runtime.GOARCH
	}
	return opts
}

func normalizeVersionLabel(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "v") || strings.HasPrefix(v, "V") {
		return "v" + v[1:]
	}
	return "v" + v
}

func validateRepo(repo string) error {
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return fmt.Errorf("invalid GitHub repo %q (expected owner/name)", repo)
	}
	if strings.Contains(repo, "..") || strings.ContainsAny(repo, " \t\r\n") {
		return fmt.Errorf("invalid GitHub repo %q", repo)
	}
	return nil
}

func validateURLScheme(rawURL string, allowHTTP bool) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return err
	}
	if u.Host == "" {
		return errors.New("missing URL host")
	}
	if u.User != nil {
		return errors.New("embedded URL credentials are not allowed")
	}
	if u.Scheme == "https" {
		return nil
	}
	if allowHTTP && u.Scheme == "http" {
		return nil
	}
	return fmt.Errorf("URL scheme %q is not permitted (https required)", u.Scheme)
}

func buildHTTPClient(opts Options) *http.Client {
	base := opts.HTTPClient
	if base == nil {
		base = &http.Client{Timeout: requestTimeout}
	}
	copyClient := *base
	prevRedirect := copyClient.CheckRedirect
	copyClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := validateURLScheme(req.URL.String(), opts.AllowInsecureHTTPForTest); err != nil {
			return fmt.Errorf("redirect blocked: %w", err)
		}
		if prevRedirect != nil {
			return prevRedirect(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &copyClient
}

func fetchLimitedText(ctx context.Context, client *http.Client, rawURL string, limit int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "agy-dc-ai-updater")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return "", err
	}
	if int64(len(b)) > limit {
		return "", fmt.Errorf("response exceeds %d bytes", limit)
	}
	return string(b), nil
}
