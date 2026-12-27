package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

// makeZip builds an in-memory zip archive from explicit entries. A directory
// entry is one whose name ends in "/".
func makeZip(t *testing.T, entries []struct {
	name string
	data []byte
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name}
		if strings.HasSuffix(e.name, "/") {
			hdr.SetMode(0755 | 040000)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("create zip entry %q: %v", e.name, err)
		}
		if !strings.HasSuffix(e.name, "/") {
			if _, err := w.Write(e.data); err != nil {
				t.Fatalf("write zip entry %q: %v", e.name, err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

// makeTarGz builds an in-memory tar.gz archive from explicit regular entries.
func makeTarGz(t *testing.T, entries []struct {
	name string
	data []byte
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{
			Name: e.name,
			Mode: 0755,
			Size: int64(len(e.data)),
		}); err != nil {
			t.Fatalf("write tar header %q: %v", e.name, err)
		}
		if _, err := tw.Write(e.data); err != nil {
			t.Fatalf("write tar entry %q: %v", e.name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

// A zip directory named "ctty/" used to match binaryEntryName("windows")
// ("ctty.exe" here, so use the unix entry in a windows-archive-shaped test)
// and make extractBinary return zero bytes instead of the real executable.
// Construct with the Windows entry name so the directory collision is exact.
func TestExtractBinaryZipSkipsDirectoryEntry(t *testing.T) {
	dirName := binaryEntryName("windows") + "/"
	fileName := binaryEntryName("windows")
	payload := []byte("MZ-fake-windows-binary")
	archive := makeZip(t, []struct {
		name string
		data []byte
	}{
		{name: dirName},
		{name: fileName, data: payload},
	})

	got, err := extractBinary("windows", archive)
	if err != nil {
		t.Fatalf("extractBinary: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("extracted binary = %q, want %q (zip directory entry shadowed the executable)", got, payload)
	}
}

func TestExtractBinaryZipRejectsEmptyExecutable(t *testing.T) {
	entry := binaryEntryName("windows")
	archive := makeZip(t, []struct {
		name string
		data []byte
	}{
		{name: entry},
	})
	if _, err := extractBinary("windows", archive); err == nil {
		t.Fatal("extractBinary accepted an empty executable in zip")
	}
}

func TestExtractBinaryTarRejectsEmptyExecutable(t *testing.T) {
	entry := binaryEntryName("linux")
	archive := makeTarGz(t, []struct {
		name string
		data []byte
	}{
		{name: entry},
	})
	if _, err := extractBinary("linux", archive); err == nil {
		t.Fatal("extractBinary accepted an empty executable in tar.gz")
	}
}

func TestExpectedChecksumRejectsMalformedDigest(t *testing.T) {
	asset := "ctty_Linux_x86_64.tar.gz"
	for _, bad := range []string{"not-a-hex-digest", "deadbeef", strings.Repeat("g", 64)} {
		checksums := []byte(bad + "  " + asset + "\n")
		if got, err := expectedChecksum(checksums, asset); err == nil {
			t.Errorf("expectedChecksum(%q) = %q, want error", bad, got)
		}
	}
}
