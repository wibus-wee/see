package reviewstate

import (
	"os"
	"reflect"
	"testing"
)

func TestReviewPersistence(t *testing.T) {
	dir := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(k, dir)
	}
	const repo = "owner/repo"
	s, e := Load(repo, "42")
	if e != nil {
		t.Fatal(e)
	}
	s.Viewed["a"] = Fingerprint("all", "patch")
	s.Drafts = []Draft{{"d", "abc", "RIGHT", "a", "hello", 2}}
	if e = Save(repo, "42", s); e != nil {
		t.Fatal(e)
	}
	invalid := s
	invalid.Drafts = append([]Draft{s.Drafts[0]}, s.Drafts[0])
	if Save(repo, "42", invalid) == nil {
		t.Fatal("duplicate accepted")
	}
	got, e := Load(repo, "42")
	if e != nil || !reflect.DeepEqual(got, s) {
		t.Fatal(got, e)
	}
	other, e := Load(repo, "43")
	if e != nil || len(other.Viewed)+len(other.Drafts) != 0 {
		t.Fatal(other, e)
	}
	p, _ := location(repo, "42")
	if e = os.WriteFile(p, []byte("{"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = Load(repo, "42"); e == nil {
		t.Fatal("corrupt state ignored")
	}
}
