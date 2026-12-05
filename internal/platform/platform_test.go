package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDataDir(t *testing.T) {
	for _, c := range []struct{ system, xdg, want string }{
		{"linux", "", "/h/.local/share/faktury"}, {"linux", "/x", "/x/faktury"},
		{"darwin", "/x", "/h/Library/Application Support/Fakturozaur"},
	} {
		got, err := dataDir(c.system, func(k string) string { return map[string]string{"HOME": "/h", "XDG_DATA_HOME": c.xdg}[k] })
		if got != c.want || err != nil {
			t.Error(got, err)
		}
	}
}

func TestBundle(t *testing.T) {
	dir := t.TempDir()
	if env, err := bundle(filepath.Join(dir, "faktury"), dir); len(env) != 0 || err != nil {
		t.Error("not an app:", env, err)
	}
	contents, cache := filepath.Join(dir, "My Apps", "Fakturozaur.app", "Contents"), filepath.Join(dir, "cache")
	if err := os.MkdirAll(filepath.Join(contents, "Resources", "share"), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(contents, "Resources", "loaders.cache.in"), []byte(`"@RESOURCES@/lib/svg.so"`), 0o600)
	env, err := bundle(filepath.Join(contents, "MacOS", "faktury"), cache)
	if err != nil || env["XDG_DATA_DIRS"] != filepath.Join(contents, "Resources", "share") {
		t.Error(env, err)
	}
	if b, _ := os.ReadFile(env["GDK_PIXBUF_MODULE_FILE"]); string(b) != `"`+contents+`/Resources/lib/svg.so"` {
		t.Error(string(b))
	}
}
