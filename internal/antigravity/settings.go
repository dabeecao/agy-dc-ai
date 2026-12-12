package antigravity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"agy-dc-ai/internal/config"
)

// CustomModelEntry is the value of an entry keyed by CLI model ID.
type CustomModelEntry struct {
	ModelName string `json:"modelName"`
	Label     string `json:"label"`
}

type SyncStatus struct {
	SettingsPath    string                      `json:"settingsPath"`
	SettingsExists  bool                        `json:"settingsExists"`
	BackupExists    bool                        `json:"backupExists"`
	SyncedKeys      []string                    `json:"syncedKeys"`
	PendingKeys     []string                    `json:"pendingKeys"`
	InSync          bool                        `json:"inSync"`
	SettingsChanged bool                        `json:"settingsChanged,omitempty"`
	DesktopHook     DesktopHookStatus           `json:"desktopHook"`
	IDE             IDESyncStatus               `json:"ide"`
	Snippet         map[string]CustomModelEntry `json:"snippet"`
	EndpointBase    string                      `json:"endpointBase"`
}

func DefaultSettingsPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
}

func ResolveSettingsPath(cfg config.Config) string {
	if strings.TrimSpace(cfg.Antigravity.SettingsPath) != "" {
		return cfg.Antigravity.SettingsPath
	}
	return DefaultSettingsPath()
}

func EndpointBase(cfg config.Config) string {
	host := cfg.Server.Host
	if host == "" {
		host = config.DefaultListenHost
	}
	port := cfg.Server.Port
	if port == 0 {
		port = config.DefaultListenPort
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func CLIModelKey(model config.ModelConfig) string {
	alias := model.Alias
	if alias == "" {
		alias = strings.ToLower(model.ID)
	}
	return config.DefaultModelPrefix + alias
}

// BuildSessionCustomModels uses bare model references because the CLI's Gemini
// provider already gets the base URL from GOOGLE_GEMINI_BASE_URL.
func BuildSessionCustomModels(cfg config.Config) map[string]CustomModelEntry {
	return buildCLICustomModels(cfg, "")
}

func gatewayModelURLPrefix(cfg config.Config) string {
	return "gemini-api://" + EndpointBase(cfg) + "/models/"
}

func buildCLICustomModels(cfg config.Config, modelURLPrefix string) map[string]CustomModelEntry {
	prefix := strings.TrimSpace(cfg.Antigravity.ModelPrefix)
	out := make(map[string]CustomModelEntry)

	for _, p := range cfg.Providers {
		if !p.Enabled {
			continue
		}
		for _, m := range p.Models {
			if !m.Enabled {
				continue
			}
			label := m.Name
			if label == "" {
				label = m.ID
			}
			if prefix != "" {
				label = prefix + label
			}
			out[CLIModelKey(m)] = CustomModelEntry{
				ModelName: modelURLPrefix + p.ID + "/" + m.ID,
				Label:     label,
			}
		}
	}
	return out
}

func GetSyncStatus(cfg config.Config) SyncStatus {
	path := ResolveSettingsPath(cfg)
	desired := buildCLICustomModels(cfg, gatewayModelURLPrefix(cfg))
	base := EndpointBase(cfg)
	desktop := GetDesktopHookStatus()

	st := SyncStatus{
		SettingsPath: path,
		DesktopHook:  desktop,
		IDE:          GetIDESyncStatus(cfg),
		Snippet:      desired,
		EndpointBase: base,
	}

	if _, err := os.Stat(path + ".agy-dc-ai.bak"); err == nil {
		st.BackupExists = true
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		for _, entry := range desired {
			st.PendingKeys = append(st.PendingKeys, entry.Label)
		}
		sort.Strings(st.PendingKeys)
		return st
	}
	st.SettingsExists = true

	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return st
	}

	for key, want := range desired {
		if syncedCLIModel(doc, key, want) {
			st.SyncedKeys = append(st.SyncedKeys, want.Label)
		} else {
			st.PendingKeys = append(st.PendingKeys, want.Label)
		}
	}
	sort.Strings(st.SyncedKeys)
	sort.Strings(st.PendingKeys)
	st.InSync = len(desired) > 0 && len(st.PendingKeys) == 0 && (runtime.GOOS == "windows" || desktop.Installed)
	return st
}

// ApplySync enables ALL THREE surfaces:
//  1. Antigravity Desktop App 2.0 native model dropdown integration (via fail-safe env.sh hook)
//  2. Antigravity CLI settings.json customModelsConfig.customModels map (with backup, OAuth untouched)
//  3. Antigravity IDE user settings.json (jetski.cloudCodeUrl + language server env), when the IDE is installed
//
// SyncStatus.SettingsChanged is set to true iff at least one of those three
// surfaces actually changed bytes on disk.
func ApplySync(cfg config.Config) (SyncStatus, error) {
	// Serialize in-process callers (HTTP + CLI in the same gateway process)...
	syncMu.Lock()
	defer syncMu.Unlock()
	// ...and other agy-dc-ai processes across the whole multi-surface
	// read-modify-write cycle. Antigravity itself does not take this lock, but
	// each surface re-reads the file under the lock right before writing, so
	// the read→rename window stays as small as possible.
	unlock, err := lockSyncSettings()
	if err != nil {
		return SyncStatus{}, err
	}
	defer unlock()

	hookBefore := snapshotPaths(desktopHookApplyPaths())
	if _, err := InstallDesktopHook(cfg); err != nil {
		return SyncStatus{}, fmt.Errorf("install desktop env hook: %w", err)
	}
	desktopChanged := pathsChanged(hookBefore, desktopHookApplyPaths())

	cliChanged, err := applyCLISettingsWithChange(cfg)
	if err != nil {
		return SyncStatus{}, err
	}

	idePath := ResolveIDESettingsPath(cfg)
	var ideBefore fileSnapshot
	if idePath != "" {
		ideBefore = snapshotFile(idePath)
	}
	if _, err := applyIDESettings(cfg); err != nil {
		return SyncStatus{}, fmt.Errorf("apply IDE settings: %w", err)
	}
	ideChanged := idePath != "" && fileSnapshotChanged(ideBefore, snapshotFile(idePath))

	st := GetSyncStatus(cfg)
	st.SettingsChanged = desktopChanged || cliChanged || ideChanged
	return st, nil
}

func applyCLISettings(cfg config.Config) error {
	_, err := applyCLISettingsWithChange(cfg)
	return err
}

func applyCLISettingsWithChange(cfg config.Config) (bool, error) {
	path := ResolveSettingsPath(cfg)
	if path == "" {
		return false, errors.New("could not determine Antigravity settings.json path")
	}

	basePrefix := gatewayModelURLPrefix(cfg)
	desired := buildCLICustomModels(cfg, basePrefix)

	// Antigravity (or the user) may rewrite settings.json between our read and
	// rename without taking our advisory lock. Each attempt re-reads the
	// freshest document, preserves non-agy-dc-ai entries, re-applies our owned
	// keys, writes atomically when bytes changed, and verifies the result.
	// Bounded retries keep the read→rename window vanishingly small without
	// livelocking.
	const maxAttempts = 5
	changed := false
	for attempt := 0; ; attempt++ {
		doc := map[string]any{}
		var origRaw []byte
		fileExisted := false
		if raw, rerr := readFileWithRetry(path); rerr == nil {
			origRaw = raw
			fileExisted = true
			parsed, err := decodeSettings(raw)
			if err != nil {
				return changed, fmt.Errorf("parse existing %s: %w", path, err)
			}
			doc = parsed
			if attempt == 0 {
				bakPath := path + ".agy-dc-ai.bak"
				if _, berr := os.Stat(bakPath); errors.Is(berr, os.ErrNotExist) {
					if werr := os.WriteFile(bakPath, raw, 0o600); werr != nil {
						return changed, fmt.Errorf("write backup %s: %w", bakPath, werr)
					}
				}
			}
		} else if !errors.Is(rerr, os.ErrNotExist) {
			return changed, rerr
		}

		updated, err := updateCLIModels(doc, basePrefix, desired)
		if err != nil {
			return changed, fmt.Errorf("update %s: %w", path, err)
		}
		if !updated {
			return changed, nil
		}

		b, err := marshalIndentedJSON(doc)
		if err != nil {
			return changed, err
		}
		if fileExisted && bytes.Equal(origRaw, b) {
			return changed, nil
		}
		if err := writeBytesAtomic(path, b); err != nil {
			return changed, err
		}
		changed = true
		if len(desired) == 0 {
			return changed, nil
		}
		raw, rerr := readFileWithRetry(path)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) && attempt < maxAttempts-1 {
				continue
			}
			return changed, rerr
		}
		var check map[string]any
		if json.Unmarshal(raw, &check) != nil {
			if attempt < maxAttempts-1 {
				continue
			}
			return changed, fmt.Errorf("parse written %s: file corrupted by concurrent writer", path)
		}
		verified := true
		for key, entry := range desired {
			if !syncedCLIModel(check, key, entry) {
				verified = false
				break
			}
		}
		if verified {
			return changed, nil
		}
		if attempt >= maxAttempts-1 {
			return changed, fmt.Errorf("settings.json kept being rewritten by another process; gateway models not applied")
		}
	}
}

// RemoveSync cleanly removes the Desktop App env hook, agy-dc-ai entries from
// Antigravity CLI settings.json, and the gateway keys from IDE settings.json.
func RemoveSync(cfg config.Config) (SyncStatus, error) {
	syncMu.Lock()
	defer syncMu.Unlock()
	unlock, err := lockSyncSettings()
	if err != nil {
		return SyncStatus{}, err
	}
	defer unlock()

	hookPaths := desktopHookRemoveCandidatePaths()
	hookBefore := snapshotPaths(hookPaths)
	var failures []error
	if _, err := RemoveDesktopHook(); err != nil {
		failures = append(failures, fmt.Errorf("remove desktop env hook: %w", err))
	}
	desktopChanged := pathsChanged(hookBefore, hookPaths)

	idePath := ResolveIDESettingsPath(cfg)
	var ideBefore fileSnapshot
	if idePath != "" {
		ideBefore = snapshotFile(idePath)
	}
	if err := removeIDESettings(cfg); err != nil {
		failures = append(failures, fmt.Errorf("remove IDE settings %s: %w", idePath, err))
	}
	ideChanged := idePath != "" && fileSnapshotChanged(ideBefore, snapshotFile(idePath))

	path := ResolveSettingsPath(cfg)
	cliChanged, err := removeCLISettings(path, gatewayModelURLPrefix(cfg))
	if err != nil {
		failures = append(failures, fmt.Errorf("remove CLI settings %s: %w", path, err))
	}
	st := GetSyncStatus(cfg)
	st.SettingsChanged = desktopChanged || cliChanged || ideChanged
	return st, errors.Join(failures...)
}

func removeCLISettings(path, prefix string) (bool, error) {
	if path == "" {
		return false, errors.New("could not determine Antigravity settings.json path")
	}
	raw, err := readFileWithRetry(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	doc, err := decodeSettings(raw)
	if err != nil {
		return false, err
	}
	updated, err := updateCLIModels(doc, prefix, nil)
	if err != nil || !updated {
		return false, err
	}
	return writeJSONAtomicIfChanged(path, doc)
}

func decodeSettings(raw []byte) (map[string]any, error) {
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // Preserve unrelated integers larger than 2^53.
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if doc == nil || len(bytes.TrimSpace(raw[dec.InputOffset():])) != 0 {
		return nil, errors.New("expected a single JSON object")
	}
	return doc, nil
}

type fileSnapshot struct {
	exists bool
	known  bool
	data   []byte
}

func snapshotFile(path string) fileSnapshot {
	if path == "" {
		return fileSnapshot{known: true}
	}
	raw, err := readFileWithRetry(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fileSnapshot{exists: false, known: true}
		}
		return fileSnapshot{known: false}
	}
	return fileSnapshot{exists: true, known: true, data: raw}
}

func fileSnapshotChanged(before, after fileSnapshot) bool {
	if !before.known || !after.known {
		return false
	}
	if before.exists != after.exists {
		return true
	}
	return !bytes.Equal(before.data, after.data)
}

func snapshotPaths(paths []string) map[string]fileSnapshot {
	out := make(map[string]fileSnapshot, len(paths))
	for _, p := range paths {
		out[p] = snapshotFile(p)
	}
	return out
}

func pathsChanged(before map[string]fileSnapshot, afterPaths []string) bool {
	seen := make(map[string]bool, len(before)+len(afterPaths))
	for _, p := range afterPaths {
		seen[p] = true
		prev, ok := before[p]
		if !ok {
			prev = fileSnapshot{exists: false, known: true}
		}
		if fileSnapshotChanged(prev, snapshotFile(p)) {
			return true
		}
	}
	for p, prev := range before {
		if seen[p] {
			continue
		}
		if fileSnapshotChanged(prev, snapshotFile(p)) {
			return true
		}
	}
	return false
}

func desktopHookApplyPaths() []string {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	if envPath, err := envScriptPath(); err == nil {
		add(envPath)
	}
	if runtime.GOOS != "windows" {
		for _, rc := range detectShellRCFiles() {
			add(rc)
		}
	}
	return paths
}

// SyncBackupPaths lists only files created by the CLI, IDE and shell writers.
func SyncBackupPaths(cfg config.Config) []string {
	paths := []string{ResolveSettingsPath(cfg), ResolveIDESettingsPath(cfg)}
	env, _ := envScriptPath()
	for _, path := range desktopHookRemoveCandidatePaths() {
		if path != env && !strings.HasSuffix(path, ".fish") {
			paths = append(paths, path)
		}
	}
	var backups []string
	for _, path := range paths {
		if path != "" {
			backups = append(backups, path+".agy-dc-ai.bak")
		}
	}
	return backups
}

func desktopHookRemoveCandidatePaths() []string {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	for _, p := range desktopHookApplyPaths() {
		add(p)
	}
	if runtime.GOOS != "windows" {
		if home, err := os.UserHomeDir(); err == nil {
			for _, rc := range []string{
				filepath.Join(home, ".profile"),
				filepath.Join(home, ".bash_profile"),
				filepath.Join(home, ".bash_login"),
				filepath.Join(home, ".bashrc"),
				filepath.Join(home, ".zlogin"),
				filepath.Join(home, ".zshrc"),
				filepath.Join(home, ".config", "fish", "conf.d", "agy-dc-ai.fish"),
			} {
				add(rc)
			}
		}
	}
	return paths
}

func syncedCLIModel(doc map[string]any, key string, want CustomModelEntry) bool {
	cmc, _ := doc["customModelsConfig"].(map[string]any)
	models, _ := cmc["customModels"].(map[string]any)
	entry, _ := models[key].(map[string]any)
	return entry["modelName"] == want.ModelName && entry["label"] == want.Label
}

// Accept only bare gateway origins, never credentials, paths or query strings.
func localGatewayOrigin(base string) bool {
	authority, ok := strings.CutPrefix(base, "http://")
	sep := strings.LastIndexByte(authority, ':')
	if !ok || sep <= 0 {
		return false
	}
	host, port := authority[:sep], authority[sep+1:]
	// EndpointBase historically wrote IPv6 literals without brackets.
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if host != strings.TrimSpace(host) || config.ValidateListenHost(host) != nil {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == port
}

func gatewayModelName(name, prefix string) bool {
	if strings.HasPrefix(name, prefix) && len(name) > len(prefix) {
		return true
	}
	url, ok := strings.CutPrefix(name, "gemini-api://")
	base, model, found := strings.Cut(url, "/models/")
	return ok && found && localGatewayOrigin(base) && model != "" && !strings.ContainsAny(model, "?#")
}

func updateCLIModels(doc map[string]any, basePrefix string, desired map[string]CustomModelEntry) (bool, error) {
	cmc, _ := doc["customModelsConfig"].(map[string]any)
	if cmc == nil {
		if doc["customModelsConfig"] != nil {
			return false, errors.New("customModelsConfig must be a JSON object")
		}
		cmc = make(map[string]any)
	}
	kept := make(map[string]any)
	updated := len(desired) > 0
	switch models := cmc["customModels"].(type) {
	case nil:
	case map[string]any:
		for key, item := range models {
			entry, _ := item.(map[string]any)
			name, _ := entry["modelName"].(string)
			if strings.HasPrefix(key, config.DefaultModelPrefix) && gatewayModelName(name, basePrefix) {
				updated = true
				continue
			}
			kept[key] = item
		}
	case []any:
		// Legacy arrays have no owned key. Only the exact endpoint is evidence;
		// removal must not migrate or validate unrelated entries.
		if desired == nil {
			var remaining []any
			for _, item := range models {
				entry, _ := item.(map[string]any)
				name, _ := entry["modelName"].(string)
				if !strings.HasPrefix(name, basePrefix) {
					remaining = append(remaining, item)
				}
			}
			if len(remaining) == len(models) {
				return false, nil
			}
			if len(remaining) > 0 {
				cmc["customModels"] = remaining
				return true, nil
			}
			models = nil
		}
		// Migrate the array written by older gateway versions without losing user models.
		updated = true
		for i, item := range models {
			entry, _ := item.(map[string]any)
			name, _ := entry["modelName"].(string)
			if strings.TrimSpace(name) == "" {
				return false, fmt.Errorf("customModels[%d]: modelName is required for migration", i)
			}
			if strings.HasPrefix(name, basePrefix) {
				continue
			}
			if _, exists := kept[name]; exists {
				return false, fmt.Errorf("customModels: duplicate modelName %q in legacy array", name)
			}
			kept[name] = item
		}
	default:
		return false, errors.New("customModels must be a JSON object or a legacy array")
	}
	if !updated {
		return false, nil
	}
	for key, entry := range desired {
		if _, exists := kept[key]; exists {
			return false, fmt.Errorf("customModels: key %q is already used by a different model", key)
		}
		kept[key] = entry
	}
	if len(kept) == 0 {
		delete(cmc, "customModels")
	} else {
		cmc["customModels"] = kept
	}
	if len(cmc) == 0 {
		delete(doc, "customModelsConfig")
	} else {
		doc["customModelsConfig"] = cmc
	}
	return true, nil
}

func marshalIndentedJSON(doc any) ([]byte, error) {
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func writeJSONAtomic(path string, doc any) error {
	_, err := writeJSONAtomicIfChanged(path, doc)
	return err
}

func writeJSONAtomicIfChanged(path string, doc any) (bool, error) {
	b, err := marshalIndentedJSON(doc)
	if err != nil {
		return false, err
	}
	if existing, rerr := readFileWithRetry(path); rerr == nil && bytes.Equal(existing, b) {
		return false, nil
	}
	if err := writeBytesAtomic(path, b); err != nil {
		return false, err
	}
	return true, nil
}

func isTransientWindowsFileErr(err error) bool {
	if runtime.GOOS != "windows" || err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "being used by another process") ||
		strings.Contains(msg, "access is denied")
}

func readFileWithRetry(path string) ([]byte, error) {
	const attempts = 15
	for i := 0; ; i++ {
		raw, err := os.ReadFile(path)
		if err == nil || !isTransientWindowsFileErr(err) || i >= attempts-1 {
			return raw, err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func renameWithRetry(oldPath, newPath string) error {
	const attempts = 15
	for i := 0; ; i++ {
		err := os.Rename(oldPath, newPath)
		if err == nil || !isTransientWindowsFileErr(err) || i >= attempts-1 {
			return err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func writeBytesAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".settings-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if runtime.GOOS != "windows" {
		_ = tmp.Chmod(0o600)
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := renameWithRetry(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
