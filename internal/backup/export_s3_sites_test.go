package backup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsuroy/ctty/internal/s3config"
)

// isolateExportConfigDir points both XDG_CONFIG_HOME and APPDATA at a temp
// dir so the per-protocol Load() calls inside ExportData read our fixtures.
func isolateExportConfigDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	return dir
}

// TestExportDataJSONIncludesS3Sites guards the JSON export against silently
// dropping S3/object-storage sites. Every other connection type (SSH, FTP,
// WebDAV, Serial, Telnet) is exported; S3 must be too, otherwise a user who
// exports their profiles loses all of their S3 sites on migration.
func TestExportDataJSONIncludesS3Sites(t *testing.T) {
	dir := isolateExportConfigDir(t)

	// Keep the export hermetic: an empty SSH config so only our S3 fixture
	// contributes to the bundle, independent of the host's ~/.ssh/config.
	sshCfg := filepath.Join(dir, "ssh_config")
	if err := os.WriteFile(sshCfg, []byte(""), 0600); err != nil {
		t.Fatalf("write empty ssh config: %v", err)
	}

	site := s3config.S3Site{
		Name:      "aws-prod",
		Endpoint:  "s3.amazonaws.com",
		Region:    "us-west-2",
		Bucket:    "my-data-bucket",
		AccessKey: "AKIAIOSFODNN7EXAMPLE",
		UseSSL:    true,
		Tags:      []string{"prod", "aws"},
	}
	if err := s3config.Add(site); err != nil {
		t.Fatalf("add S3 site: %v", err)
	}

	data, err := ExportData(ExportOptions{Format: "json", SSHConfigFile: sshCfg})
	if err != nil {
		t.Fatalf("ExportData JSON: %v", err)
	}

	var raw struct {
		S3Sites json.RawMessage `json:"s3_sites"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal export: %v", err)
	}
	if len(raw.S3Sites) == 0 {
		t.Fatalf("JSON export dropped S3 sites: s3_sites key missing/empty in %s", data)
	}

	var sites []s3config.S3Site
	if err := json.Unmarshal(raw.S3Sites, &sites); err != nil {
		t.Fatalf("unmarshal s3_sites: %v", err)
	}
	if len(sites) != 1 {
		t.Fatalf("expected 1 exported S3 site, got %d: %s", len(sites), raw.S3Sites)
	}
	if sites[0].Name != site.Name || sites[0].Endpoint != site.Endpoint || sites[0].Bucket != site.Bucket {
		t.Fatalf("exported S3 site mismatch: got %+v, want %+v", sites[0], site)
	}
}
