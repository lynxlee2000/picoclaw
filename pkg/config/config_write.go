package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sipeed/picoclaw/pkg/fileutil"
)

var ErrConfigChanged = errors.New("configuration has changed")

// ConfigSnapshot is internal to trusted callers. Never return this pair on a wire.
type ConfigSnapshot struct{ Data, Security []byte }

func readOptional(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}
func readPair(path string) (ConfigSnapshot, error) {
	data, err := readOptional(path)
	if err != nil {
		return ConfigSnapshot{}, err
	}
	keys, err := readOptional(securityPath(path))
	return ConfigSnapshot{data, keys}, err
}

func configLocked(path string, fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	// All configurations in the same directory share one security file.
	f, err := os.OpenFile(securityPath(path)+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = lockConfigFile(f); err != nil {
		return err
	}
	if err = resumeConfigWrite(path); err != nil {
		return err
	}
	return fn()
}

func noLockOrPending(path string) bool {
	sec := securityPath(path)
	if _, err := os.Stat(sec + ".lock"); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	if _, err := os.Stat(sec + ".pending"); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	return true
}

func openConfigLockForRead(lockPath string) (*os.File, error) {
	f, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		f, err = os.OpenFile(lockPath, os.O_RDONLY, 0)
	}
	return f, err
}

func configReadLocked(path string, fn func() error) error {
	sec := securityPath(path)
	if _, err := os.Stat(sec + ".pending"); !errors.Is(err, os.ErrNotExist) {
		return configLocked(path, fn)
	}
	f, err := openConfigLockForRead(sec + ".lock")
	if errors.Is(err, os.ErrNotExist) {
		return configLocked(path, fn)
	}
	if err != nil {
		return err
	}
	if err = lockConfigFileShared(f); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := os.Stat(sec + ".pending"); !errors.Is(err, os.ErrNotExist) {
		_ = f.Close()
		return configLocked(path, fn)
	}
	defer f.Close()
	return fn()
}

func ReadConfigSnapshot(path string) (pair ConfigSnapshot, err error) {
	if noLockOrPending(path) {
		pair, err = readPair(path)
		if noLockOrPending(path) {
			return pair, err
		}
	}
	err = configReadLocked(path, func() error { var e error; pair, e = readPair(path); return e })
	return
}

func readConfigData(path string) (data []byte, err error) {
	if noLockOrPending(path) {
		data, err = readOptional(path)
		if noLockOrPending(path) {
			return data, err
		}
	}
	err = configReadLocked(path, func() error { var e error; data, e = readOptional(path); return e })
	return
}

func SnapshotVersion(data []byte) uint64 {
	var v struct {
		Revision uint64 `json:"config_revision"`
	}
	_ = json.Unmarshal(data, &v)
	return v.Revision
}

type previousConfig struct {
	Name     string
	Previous ConfigSnapshot
}

func restorePart(path string, data []byte) error {
	if data == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return fileutil.WriteFileAtomic(path, data, 0600)
}

// A journal's presence means the pair was never committed. Rollback is
// idempotent even when an interruption occurs during recovery itself.
func resumeConfigWrite(path string) error {
	journal := securityPath(path) + ".pending"
	raw, err := readOptional(journal)
	if err != nil || raw == nil {
		return err
	}
	var record previousConfig
	if json.Unmarshal(raw, &record) != nil || !filepath.IsLocal(record.Name) || filepath.Base(record.Name) != record.Name || record.Name == "." {
		return errors.New("invalid configuration recovery record")
	}
	if err = restorePart(securityPath(path), record.Previous.Security); err != nil {
		return err
	}
	if err = restorePart(filepath.Join(filepath.Dir(path), record.Name), record.Previous.Data); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = syncDir(dir); err != nil {
		return err
	}
	if err = os.Remove(journal); err != nil {
		return err
	}
	return syncDir(dir)
}

func commitPair(path string, prev, next ConfigSnapshot) error {
	journal := securityPath(path) + ".pending"
	raw, err := json.Marshal(previousConfig{filepath.Base(path), prev})
	if err != nil {
		return err
	}
	if err = fileutil.WriteFileAtomic(journal, raw, 0600); err != nil {
		return err
	}
	if err = restorePart(securityPath(path), next.Security); err == nil {
		err = restorePart(path, next.Data)
	}
	dir := filepath.Dir(path)
	if err == nil {
		err = syncDir(dir)
	}
	if err == nil {
		err = os.Remove(journal)
	}
	if err == nil {
		err = syncDir(dir)
	}
	if err != nil {
		return errors.Join(err, resumeConfigWrite(path))
	}
	return nil
}

// CommitConfig performs a compare-and-swap of both files, including key-only changes.
func CommitConfig(path string, cfg *Config, expected *ConfigSnapshot) (ConfigSnapshot, error) {
	var next ConfigSnapshot
	if cfg == nil {
		return next, errors.New("missing configuration")
	}
	err := configLocked(path, func() error {
		prev, err := readPair(path)
		if err != nil {
			return err
		}
		rev := SnapshotVersion(prev.Data)
		if expected != nil && (!bytes.Equal(prev.Data, expected.Data) || !bytes.Equal(prev.Security, expected.Security)) {
			return ErrConfigChanged
		}
		if expected == nil && cfg.Revision != 0 && cfg.Revision != rev {
			return ErrConfigChanged
		}
		copy := *cfg
		copy.Version = max(copy.Version, CurrentVersion)
		copy.Revision = rev + 1
		if copy.ModelRegistry == nil {
			copy.ModelRegistry = NewModelRegistry()
		}
		if err = copy.ModelRegistry.Validate(); err != nil {
			return err
		}
		copy.ProviderSecrets = map[string]ProviderSecret{}
		for id, s := range cfg.ProviderSecrets {
			if copy.ModelRegistry.Provider(id) == nil {
				continue
			}
			copy.ProviderSecrets[id] = s
		}
		if next.Data, err = json.MarshalIndent(&copy, "", "  "); err != nil {
			return err
		}
		if next.Security, err = securityBytes(&copy); err != nil {
			return err
		}
		return commitPair(path, prev, next)
	})
	return next, err
}

// RestoreConfig advances the version even when restoring old content. A late
// reload cannot roll back an intervening commit.
func RestoreConfig(path string, target, previous ConfigSnapshot) error {
	return configLocked(path, func() error {
		current, err := readPair(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(current.Data, target.Data) || !bytes.Equal(current.Security, target.Security) {
			return ErrConfigChanged
		}
		// A first edit may have created the file. Keep an empty current
		// configuration at a fresh revision so late callbacks stay stale.
		if previous.Data == nil {
			previous.Data, err = json.Marshal(DefaultConfig())
			if err != nil {
				return err
			}
		}
		var raw map[string]json.RawMessage
		if err = json.Unmarshal(previous.Data, &raw); err != nil || raw == nil {
			return fmt.Errorf("invalid previous configuration")
		}
		if err = preserveRestrictions(target, &previous, raw); err != nil {
			return err
		}
		raw["config_revision"] = json.RawMessage(fmt.Sprint(SnapshotVersion(target.Data) + 1))
		previous.Data, err = json.MarshalIndent(raw, "", "  ")
		if err != nil {
			return err
		}
		return commitPair(path, current, previous)
	})
}
