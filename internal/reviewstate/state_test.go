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
	s.Drafts = []Draft{{ID: "d", HeadSHA: "abc", Side: "RIGHT", Path: "a", Body: "hello", Line: 2}}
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

func TestLocalNotesAndMultilineDraftValidation(t *testing.T) {
	dir := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(k, dir)
	}
	const repo, scope = "/tmp/repo", "branch:main"
	s := State{
		Viewed: map[string]string{"a.go": Fingerprint("branch:main", "p1")},
		Drafts: []Draft{{ID: "d1", HeadSHA: "abc", Side: "RIGHT", Path: "a.go", Body: "range comment", StartLine: 10, Line: 14}},
		Notes: []LocalNote{
			{ID: "n1", Path: "a.go", Side: "RIGHT", StartLine: 5, EndLine: 8, CodeQuote: "foo()", Body: "extract helper"},
		},
	}
	if err := Save(repo, scope, s); err != nil {
		t.Fatalf("save valid state: %v", err)
	}
	got, err := Load(repo, scope)
	if err != nil || !reflect.DeepEqual(got, s) {
		t.Fatalf("round-trip mismatch: got=%+v err=%v", got, err)
	}

	badDraft := s
	badDraft.Drafts = []Draft{{ID: "d2", HeadSHA: "abc", Side: "RIGHT", Path: "a.go", Body: "bad range", StartLine: 20, Line: 10}}
	if Save(repo, scope, badDraft) == nil {
		t.Fatal("accepted draft with StartLine > Line")
	}
	badNote := s
	badNote.Notes = []LocalNote{{ID: "n1", Path: "a.go", Side: "RIGHT", StartLine: 9, EndLine: 5, Body: "bad"}}
	if Save(repo, scope, badNote) == nil {
		t.Fatal("accepted note with EndLine < StartLine")
	}
}
