package store

import (
	"path/filepath"
	"testing"
)

func TestUnsaved(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SaveSetting("theme", "dark")
	if err := s.KeepUnsaved("draft:3", `{"a":1}`); err != nil {
		t.Fatal(err)
	}
	s.KeepUnsaved("client:new", `{"b":2}`)
	s.KeepUnsaved("client:new", "")
	all, err := s.Unsaved()
	if err != nil || len(all) != 1 || all["draft:3"] != `{"a":1}` {
		t.Errorf("%v %v", all, err)
	}
}
