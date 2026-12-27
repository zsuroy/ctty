// Package selfupdate implements in-place binary self-update from GitHub
// releases. It downloads the goreleaser release archive for the current
// platform (e.g. ctty_Darwin_arm64.tar.gz), verifies its sha256 against the
// release checksums.txt, extracts the binary in memory, and atomically swaps
// the running executable via minio/selfupdate's rename dance.
package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/minio/selfupdate"
)

const (
	githubRepo = "zsuroy/ctty"
	binaryName = "ctty"
)

// goreleaserArch maps runtime GOARCH to the naming used in release archive
// names: amd64 becomes x86_64 and 386 becomes i386, everything else passes
// through. 32-bit ARM is special: goreleaser builds separate v6/v7 archives
// (see .goreleaser.yaml goarm + name_template), so the GOARM variant must be
// appended or the download URL 404s. armVersion is the running binary's GOARM
// value ("" when unknown, e.g. in tests), which defaults to v7 — the variant
// published for Android and the common one for Linux.
func goreleaserArch(goarch, armVersion string) string {
	switch goarch {
	case "amd64":
		return "x86_64"
	case "386":
		return "i386"
	case "arm":
		v := strings.TrimPrefix(armVersion, "v")
		if v == "" {
			v = "7"
		}
		return "armv" + v
	}
	return goarch
}

// buildARMVersion returns the GOARM value recorded by the Go linker in the
// running binary's build info (e.g. "6" or "7"), or "" when unavailable.
// Without it a 32-bit ARM binary cannot tell which goreleaser archive is its
// own, so self-update would request a non-existent "arm" asset.
func buildARMVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, s := range info.Settings {
		if s.Key == "GOARM" {
			return strings.TrimPrefix(s.Value, "v")
		}
	}
	return ""
}

// archiveAssetName returns the goreleaser archive asset for a platform,
// e.g. ctty_Darwin_arm64.tar.gz or ctty_Windows_x86_64.zip — exactly the
// assets published since v0.5.0, so no releaser changes are required.
func archiveAssetName(goos, goarch string) string {
	return archiveAssetNameFor(goos, goarch, buildARMVersion())
}

// archiveAssetNameFor is archiveAssetName with an explicit GOARM value, so the
// naming can be tested for every published ARM variant regardless of the
// architecture the tests happen to run on.
func archiveAssetNameFor(goos, goarch, armVersion string) string {
	osName := strings.ToUpper(goos[:1]) + goos[1:] // darwin -> Darwin
	base := fmt.Sprintf("%s_%s_%s", binaryName, osName, goreleaserArch(goarch, armVersion))
	if goos == "windows" {
		return base + ".zip"
	}
	return base + ".tar.gz"
}

// binaryEntryName is the file name of the executable inside the archive:
// ctty on unix, ctty.exe on windows.
func binaryEntryName(goos string) string {
	if goos == "windows" {
		return binaryName + ".exe"
	}
	return binaryName
}

// assetName returns the archive asset for the current platform.
func assetName() string { return archiveAssetName(runtime.GOOS, runtime.GOARCH) }

// AssetURL returns the download URL of the latest release's platform archive.
func AssetURL() string {
	return fmt.Sprintf("https://github.com/%s/releases/latest/download/%s",
		githubRepo, assetName())
}

// ChecksumsURL returns the URL of the release checksums.txt.
func ChecksumsURL() string {
	return fmt.Sprintf("https://github.com/%s/releases/latest/download/checksums.txt", githubRepo)
}

// Progress receives human-readable phase updates during Apply.
type Progress func(phase, message string)

// fetch downloads url into memory. Release archives are a few MB.
func fetch(ctx context.Context, url string) ([]byte, error) {
	return fetchProgress(ctx, url, nil)
}

// fetchProgress downloads url into memory, invoking onBytes with the count of
// bytes received so far (throttled by the caller). onTotal may be nil when the
// server omits Content-Length.
func fetchProgress(ctx context.Context, url string, onBytes func(received int64, total int64)) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("User-Agent", binaryName+"-selfupdate")

	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server returned %s for %s", resp.Status, filepath.Base(url))
	}

	if onBytes == nil {
		return io.ReadAll(resp.Body)
	}
	total := resp.ContentLength // -1 when unknown
	var buf bytes.Buffer
	received := int64(0)
	if _, err = io.Copy(&buf, io.TeeReader(resp.Body, writerFunc(func(p []byte) {
		received += int64(len(p))
		onBytes(received, total)
	}))); err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	return buf.Bytes(), nil
}

// writerFunc adapts a func([]byte) to io.Writer.
type writerFunc func([]byte)

func (f writerFunc) Write(p []byte) (int, error) { f(p); return len(p), nil }

// validSHA256Hex reports whether s is a 64-character sha256 hex digest.
func validSHA256Hex(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// expectedChecksum parses a goreleaser checksums.txt and returns the lowercase
// sha256 hex digest for the given asset name. Lines look like:
//
//	<64-hex>  <asset-name>
//
// A malformed digest for the requested asset is rejected rather than returned
// as a bogus "expected" value: it can only ever produce a misleading checksum
// mismatch error (or, worse, mask a damaged checksums.txt).
func expectedChecksum(checksums []byte, asset string) (string, error) {
	for _, line := range strings.Split(string(checksums), "\n") {
		line = strings.TrimSpace(line)
		parts := strings.Fields(line)
		if len(parts) == 2 && parts[1] == asset {
			digest := strings.ToLower(parts[0])
			if !validSHA256Hex(digest) {
				return "", fmt.Errorf("invalid sha256 checksum for %s in checksums.txt: %q", asset, parts[0])
			}
			return digest, nil
		}
	}
	return "", fmt.Errorf("checksum for %s not found in checksums.txt", asset)
}

// extractBinary pulls the ctty[.exe] entry out of an in-memory release
// archive: tar.gz everywhere except windows (.zip).
func extractBinary(goos string, archive []byte) ([]byte, error) {
	entry := binaryEntryName(goos)

	if goos == "windows" {
		zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, fmt.Errorf("open zip: %w", err)
		}
		for _, f := range zr.File {
			// Directory entries such as "ctty/" have the same filepath.Base
			// as the executable; opening one yields zero bytes, which would
			// replace the installed binary with an empty file. Only regular
			// files are candidates (mirroring the tar branch's TypeReg guard).
			if f.FileInfo().IsDir() || filepath.Base(f.Name) != entry {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return nil, fmt.Errorf("open %s: %w", f.Name, err)
			}
			bin, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", f.Name, err)
			}
			if len(bin) == 0 {
				return nil, fmt.Errorf("%s in archive is empty", entry)
			}
			return bin, nil
		}
		return nil, fmt.Errorf("%s not found in archive", entry)
	}

	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("open gzip: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar: %w", err)
		}
		if hdr.Typeflag == tar.TypeReg && filepath.Base(hdr.Name) == entry {
			bin, err := io.ReadAll(tr)
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", hdr.Name, err)
			}
			if len(bin) == 0 {
				return nil, fmt.Errorf("%s in archive is empty", entry)
			}
			return bin, nil
		}
	}
	return nil, fmt.Errorf("%s not found in archive", entry)
}

// humanBytes renders a byte count as a compact human-readable string.
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// currentExecutablePath resolves the running binary without minio's
// internal osext lookup, which errors with "ExecPath not implemented
// for android". Falls back to PATH lookup when os.Executable fails.
func currentExecutablePath() (string, error) {
	if exe, err := os.Executable(); err == nil && exe != "" {
		return exe, nil
	}
	if len(os.Args) > 0 {
		if abs, err := exec.LookPath(os.Args[0]); err == nil {
			return abs, nil
		}
	}
	return "", fmt.Errorf("cannot locate running binary (os.Executable failed)")
}

// replaceExecutable swaps the running binary with the verified payload. It is
// a variable so tests can exercise the full apply pipeline without replacing
// the test binary.
var replaceExecutable = defaultReplaceExecutable

func defaultReplaceExecutable(bin []byte) error {
	target, err := currentExecutablePath()
	if err != nil {
		return fmt.Errorf("apply update: %s", err)
	}
	if err := selfupdate.Apply(bytes.NewReader(bin), selfupdate.Options{TargetPath: target}); err != nil {
		msg := err.Error()
		if strings.Contains(msg, "permission denied") || strings.Contains(msg, "access is denied") {
			msg += " (hint: insufficient permissions to replace the binary)"
		}
		return fmt.Errorf("apply update: %s", msg)
	}
	return nil
}

// Apply downloads the latest release archive, verifies its sha256 against the
// published checksums.txt, extracts the binary, and atomically replaces the
// running executable. The process must be restarted afterwards to run the new
// version.
func Apply(ctx context.Context, cb Progress) error {
	return applyFrom(ctx, cb, AssetURL(), ChecksumsURL())
}

// applyFrom is Apply with injectable source URLs, so the download order can be
// tested without network access. checksums.txt is fetched and validated FIRST:
// when the manifest is missing, unreachable, or lacks a valid digest for this
// platform's asset, the update fails immediately instead of wasting bandwidth
// downloading a multi-megabyte archive that can never be verified.
func applyFrom(ctx context.Context, cb Progress, assetURL, checksumsURL string) error {
	if cb == nil {
		cb = func(string, string) {}
	}

	cb("verifying", "Fetching release checksums ...")
	checksums, err := fetch(ctx, checksumsURL)
	if err != nil {
		return fmt.Errorf("fetch checksums: %w", err)
	}
	wantHex, err := expectedChecksum(checksums, assetName())
	if err != nil {
		return err
	}

	cb("downloading", fmt.Sprintf("Downloading %s ...", assetName()))
	// Throttle progress callbacks: report every 256 KB or 400 ms, whichever
	// comes first, so the UI shows steady motion without flooding the channel.
	var (
		lastReport time.Time
		lastBytes  int64
	)
	archive, err := fetchProgress(ctx, assetURL, func(received, total int64) {
		now := time.Now()
		if received-lastBytes < 256*1024 && now.Sub(lastReport) < 400*time.Millisecond {
			return
		}
		lastBytes, lastReport = received, now
		if total > 0 {
			cb("downloading", fmt.Sprintf("Downloading %s ... %s / %s (%d%%)",
				assetName(), humanBytes(received), humanBytes(total), received*100/total))
		} else {
			cb("downloading", fmt.Sprintf("Downloading %s ... %s", assetName(), humanBytes(received)))
		}
	})
	if err != nil {
		return err
	}

	got := sha256.Sum256(archive)
	if gotHex := hex.EncodeToString(got[:]); gotHex != wantHex {
		return fmt.Errorf("checksum mismatch: got %s want %s", gotHex, wantHex)
	}
	cb("verified", "Checksum OK")

	cb("extracting", "Extracting binary ...")
	bin, err := extractBinary(runtime.GOOS, archive)
	if err != nil {
		return err
	}
	if len(bin) == 0 {
		return fmt.Errorf("extracted binary is empty; refusing to replace the running executable")
	}

	cb("applying", "Replacing binary ...")
	if err := replaceExecutable(bin); err != nil {
		return err
	}

	cb("success", "Update applied — restart ctty to use the new version.")
	return nil
}
