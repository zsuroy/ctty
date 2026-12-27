package config

import (
	"os"
	"path/filepath"
	"testing"
)

// hasNonSSHContent lowercases the bytes it reads before matching indicators,
// so every indicator must be lowercase too. The four SQL keywords used to be
// written in upper case and could therefore never match, which let SQL dumps
// picked up by an `Include config.d/*` glob be parsed as SSH config (and yield
// bogus hosts / options). These cases pin that behaviour down.
func TestHasNonSSHContentSQLKeywords(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    bool
	}{
		{"uppercase INSERT INTO", "INSERT INTO `hosts` VALUES (1, 'web', '10.0.0.1');", true},
		{"lowercase select", "select * from servers where name = 'web';", true},
		{"mixed-case UPDATE", "Update hosts SET port = 22 WHERE id = 1;", true},
		{"uppercase DELETE FROM", "DELETE FROM hosts WHERE id = 3;", true},
		{"legit ssh config", "Host web\n    HostName 10.0.0.1\n    User deploy", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "candidate")
			if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
				t.Fatalf("write fixture: %v", err)
			}
			if got := hasNonSSHContent(path); got != tc.want {
				t.Errorf("hasNonSSHContent(%q) = %v, want %v", tc.content, got, tc.want)
			}
		})
	}
}

// The content-based check is only consulted for files whose name did not
// already exclude them (SQL is not one of the excluded extensions), so verify
// the public entry point end to end as well.
func TestIsNonSSHConfigFileSQLDump(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dump")
	content := "-- MySQL dump 10.13\nINSERT INTO `hosts` VALUES (1,'web','10.0.0.1');\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	if !isNonSSHConfigFile(path) {
		t.Error("a SQL dump with INSERT INTO should be excluded from SSH config parsing")
	}
}
