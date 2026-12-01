package transferpath

import (
	"path/filepath"
	"testing"
)

func TestSafeJoinAllowsPlainNames(t *testing.T) {
	base := filepath.Join(t.TempDir(), "download")
	for _, name := range []string{"report.txt", "sub dir", "a.b-c_d.data", "..hidden"} {
		got, err := SafeJoin(base, name)
		if err != nil {
			t.Errorf("SafeJoin(%q) unexpected error: %v", name, err)
			continue
		}
		want := filepath.Join(base, name)
		if got != want {
			t.Errorf("SafeJoin(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestSafeJoinRejectsTraversal(t *testing.T) {
	base := filepath.Join(t.TempDir(), "download")
	bad := []string{
		"",
		".",
		"..",
		"../evil",
		"..\\evil",
		"sub/../../evil",
		"sub\\..\\..\\evil",
		"/etc/passwd",
		`C:\Windows\evil.exe`,
		"dir/file.txt",
		"dir\\file.txt",
	}
	for _, name := range bad {
		if _, err := SafeJoin(base, name); err == nil {
			t.Errorf("SafeJoin(%q) should have been rejected", name)
		}
	}
}

func TestSafeJoinResultStaysInsideBase(t *testing.T) {
	base := filepath.Join(t.TempDir(), "download")
	got, err := SafeJoin(base, "ok.txt")
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(base, got)
	if err != nil || rel != "ok.txt" {
		t.Fatalf("result %q is not directly inside %q (rel=%q, err=%v)", got, base, rel, err)
	}
}
