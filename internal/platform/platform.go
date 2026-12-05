// Package platform is for what differs between Linux and macOS.
package platform

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// DataDir is the folder for the database.
func DataDir() (string, error) { return dataDir(runtime.GOOS, os.Getenv) }

func dataDir(system string, env func(string) string) (string, error) {
	home := env("HOME")
	if home == "" {
		return "", errors.New("HOME is not set")
	}
	if system == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Fakturozaur"), nil
	}
	data := env("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(data, "faktury"), nil
}

// Prepare makes GTK find its files inside of Fakturozaur.app. It has to run before GTK starts.
// Outside of an app there is nothing to do.
func Prepare() error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	env, err := bundle(exe, filepath.Join(cache, "Fakturozaur"))
	for k, v := range env {
		err = errors.Join(err, os.Setenv(k, v))
	}
	return err
}

// bundle is the environment for a program in an app: .../Fakturozaur.app/Contents/MacOS/faktury.
func bundle(exe, cache string) (map[string]string, error) {
	contents := filepath.Dir(filepath.Dir(exe))
	resources := filepath.Join(contents, "Resources")
	if filepath.Base(contents) != "Contents" {
		return nil, nil
	}
	if _, err := os.Stat(filepath.Join(resources, "share")); err != nil {
		return nil, nil
	}
	env := map[string]string{
		"XDG_DATA_DIRS":        filepath.Join(resources, "share"),
		"GSETTINGS_SCHEMA_DIR": filepath.Join(resources, "share", "glib-2.0", "schemas"),
		"GTK_DATA_PREFIX":      resources,
		"GTK_EXE_PREFIX":       resources,
		"GIO_MODULE_DIR":       filepath.Join(resources, "lib", "gio", "modules"), // none from Homebrew, which has its own GLib
	}
	// The list of image loaders has full paths, and the app can be anywhere.
	list, err := os.ReadFile(filepath.Join(resources, "loaders.cache.in"))
	if errors.Is(err, os.ErrNotExist) {
		return env, nil
	}
	if err != nil {
		return env, err
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return env, err
	}
	file := filepath.Join(cache, "loaders.cache")
	if err := os.WriteFile(file, []byte(strings.ReplaceAll(string(list), "@RESOURCES@", resources)), 0o600); err != nil {
		return env, err
	}
	env["GDK_PIXBUF_MODULE_FILE"] = file
	return env, nil
}
