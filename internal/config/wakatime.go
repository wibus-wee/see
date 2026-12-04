package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// WakaTimeKey reads only See's private credential, never WakaTime's shared config.
func (c *Config) WakaTimeKey() string {
	if c.path == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(c.path), "wakatime.key"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (c *Config) SetWakaTimeKey(key string) error {
	key = strings.TrimSpace(key)
	if c.path == "" {
		if key == "" {
			return nil
		}
		return errors.New("no user configuration path")
	}
	dir := filepath.Dir(c.path)
	path := filepath.Join(dir, "wakatime.key")
	if key == "" {
		err := os.Remove(path)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// A fresh private inode avoids inheriting the permissions of an existing file.
	f, err := os.CreateTemp(dir, ".wakatime-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(key)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
