package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/hostimport"
)

func TestFlattenImportJSONItems(t *testing.T) {
	cases := []struct {
		name      string
		content   string
		wantCount int
	}{
		{"array", `[{"name":"web1","host":"10.0.0.1"},{"name":"web2","host":"10.0.0.2"}]`, 2},
		{"finalshell connections", `{"connections":[{"name":"web1","host":"10.0.0.1"}]}`, 1},
		{"finalshell conn", `{"conn":[{"name":"web1","host":"10.0.0.1"},{"name":"db1","host":"10.0.0.2"}]}`, 2},
		{"termius items", `{"items":[{"label":"web1","address":"10.0.0.1"}]}`, 1},
		{"termius hosts", `{"hosts":[{"label":"web1","address":"10.0.0.1"}]}`, 1},
		{"generic servers", `{"servers":[{"name":"web1","host":"10.0.0.1"}]}`, 1},
		{"generic nodes", `{"nodes":[{"name":"web1","host":"10.0.0.1"}]}`, 1},
		{"single host object", `{"name":"web1","host":"10.0.0.1"}`, 1},
		{"empty", "   \n", 0},
		{"empty wrapper", `{"connections":[]}`, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items, err := flattenImportJSONItems([]byte(tc.content))
			if err != nil {
				t.Fatalf("flattenImportJSONItems: %v", err)
			}
			if len(items) != tc.wantCount {
				t.Fatalf("got %d items, want %d: %s", len(items), tc.wantCount, items)
			}
			for _, item := range items {
				var obj map[string]any
				if err := json.Unmarshal(item, &obj); err != nil {
					t.Fatalf("item is not a JSON object: %s: %v", item, err)
				}
			}
		})
	}

	if _, err := flattenImportJSONItems([]byte(`{not json`)); err == nil {
		t.Fatal("expected error for malformed JSON")
	}
}

func TestReadImportDirDataFlattensWrappedFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "conn")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"a.json":    `{"connections":[{"name":"web1","host":"10.0.0.1"}]}`,
		"b.JSON":    `{"items":[{"label":"db1","address":"10.0.0.2"}]}`,
		"c.json":    `[{"name":"cache1","host":"10.0.0.3"}]`,
		"d.json":    `{"name":"edge1","host":"10.0.0.4"}`,
		"notes.txt": `ignored`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	data, err := readImportDirData(dir)
	if err != nil {
		t.Fatalf("readImportDirData: %v", err)
	}
	hosts, err := hostimport.GenericJSON{}.Parse(data)
	if err != nil {
		t.Fatalf("GenericJSON.Parse: %v", err)
	}
	if len(hosts) != 4 {
		t.Fatalf("got %d hosts, want 4; data = %s", len(hosts), data)
	}
	got := map[string]bool{}
	for _, h := range hosts {
		got[h.Hostname] = true
	}
	for _, want := range []string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4"} {
		if !got[want] {
			t.Errorf("missing host %s in %v", want, got)
		}
	}

	// Cross-file alias deduplication still works because the source parser
	// receives a single flat array.
	dupDir := filepath.Join(t.TempDir(), "conn")
	if err := os.MkdirAll(dupDir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"a.json": `{"connections":[{"name":"web","host":"10.0.0.1"}]}`,
		"b.json": `{"connections":[{"name":"web","host":"10.0.0.2"}]}`,
	} {
		if err := os.WriteFile(filepath.Join(dupDir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	data, err = readImportDirData(dupDir)
	if err != nil {
		t.Fatal(err)
	}
	hosts, err = hostimport.FinalShell{}.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 || hosts[0].Name == hosts[1].Name {
		t.Fatalf("expected two uniquely named hosts, got %+v", hosts)
	}
}

func TestReadImportDirDataReportsBadFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "conn")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte(`{not json`), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := readImportDirData(dir)
	if err == nil || !strings.Contains(err.Error(), "bad.json") {
		t.Fatalf("expected error naming bad.json, got %v", err)
	}

	if err := os.Remove(filepath.Join(dir, "bad.json")); err != nil {
		t.Fatal(err)
	}
	data, err := readImportDirData(dir)
	if err != nil || string(data) != "[]" {
		t.Fatalf("empty dir: got %q, %v", data, err)
	}
}

// TestImportDirectoryWrappedExportsDryRun exercises the real CLI path for
// directory-based imports (FinalShell's default path is a directory of JSON
// conn files). Wrapped exports such as {"connections":[...]} or {"items":[...]}
// must not be hidden by cmd/import.go combining the files into an array of
// wrapper objects that the source parsers cannot unwrap.
func TestImportDirectoryWrappedExportsDryRun(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("APPDATA", tmp)
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("CTTY_LANG", "en_US")

	srcDir := filepath.Join(tmp, "conn")
	if err := os.MkdirAll(srcDir, 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"a.json": `{"connections":[{"name":"web1","host":"10.0.0.1","port":22,"user_name":"alice"}]}`,
		"b.json": `{"conn":[{"name":"db1","host":"10.0.0.2","port":2222,"user_name":"bob"}]}`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(srcDir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mainCfg := filepath.Join(tmp, "config")
	if err := os.WriteFile(mainCfg, nil, 0600); err != nil {
		t.Fatal(err)
	}

	defer func() {
		RootCmd.SetArgs(nil)
		_ = importCmd.Flags().Set("dry-run", "false")
		_ = importCmd.Flags().Set("from", "")
		_ = importCmd.Flags().Set("file", "")
	}()
	RootCmd.SetArgs([]string{"--config", mainCfg, "import", "--from", "finalshell", "-f", srcDir, "--dry-run"})
	out := captureStdout(t, func() error {
		return RootCmd.Execute()
	})
	if !strings.Contains(out, "Dry run: 2 host(s) would be added") {
		t.Fatalf("wrapped FinalShell directory import did not find both hosts:\n%s", out)
	}
	for _, want := range []string{"Host web1", "Host db1", "HostName 10.0.0.1", "HostName 10.0.0.2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("preview missing %q:\n%s", want, out)
		}
	}

	// Termius wrapped exports in a directory take the same path.
	termDir := filepath.Join(tmp, "termius")
	if err := os.MkdirAll(termDir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"a.json": `{"items":[{"label":"app1","address":"10.1.0.1","port":22}]}`,
		"b.json": `{"hosts":[{"label":"app2","address":"10.1.0.2","port":2222}]}`,
	} {
		if err := os.WriteFile(filepath.Join(termDir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	RootCmd.SetArgs([]string{"--config", mainCfg, "import", "--from", "termius", "-f", termDir, "--dry-run"})
	out = captureStdout(t, func() error {
		return RootCmd.Execute()
	})
	if !strings.Contains(out, "Dry run: 2 host(s) would be added") {
		t.Fatalf("wrapped Termius directory import did not find both hosts:\n%s", out)
	}
	for _, want := range []string{"Host app1", "Host app2", "HostName 10.1.0.1", "HostName 10.1.0.2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("preview missing %q:\n%s", want, out)
		}
	}
}
