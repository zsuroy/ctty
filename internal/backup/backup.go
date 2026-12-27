package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/pbkdf2"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/credential"
	"github.com/zsuroy/ctty/internal/ftpconfig"
	"github.com/zsuroy/ctty/internal/s3config"
	"github.com/zsuroy/ctty/internal/serialconfig"
	"github.com/zsuroy/ctty/internal/telnetconfig"
	"github.com/zsuroy/ctty/internal/transferpath"
	"github.com/zsuroy/ctty/internal/webdavconfig"
)

const (
	encMagic        = "CTTYENC1"
	pbkdf2IterCount = 100000
	pbkdf2KeyLen    = 32
	saltLen         = 16
	nonceLen        = 12
)

// AppVersion can be set by callers (e.g. cmd package).
var AppVersion = "dev"

// BackupManifest stores metadata about a backup archive.
type BackupManifest struct {
	Version        string    `json:"version"`
	CreatedAt      time.Time `json:"created_at"`
	CttyVersion    string    `json:"ctty_version,omitempty"`
	Hostname       string    `json:"hostname,omitempty"`
	Files          []string  `json:"files"`
	Encrypted      bool      `json:"encrypted"`
	HasCredentials bool      `json:"has_credentials"`
	HasSSH         bool      `json:"has_ssh"`
}

// BackupOptions configures a backup operation.
type BackupOptions struct {
	OutputDir          string
	OutputFile         string
	ConfigDir          string
	SSHConfigFile      string
	IncludeSSH         bool
	IncludeCredentials bool
	Passphrase         string
}

// BackupResult describes the generated backup.
type BackupResult struct {
	FilePath    string   `json:"file_path"`
	SizeBytes   int64    `json:"size_bytes"`
	FilesBacked []string `json:"files_backed"`
	Encrypted   bool     `json:"encrypted"`
	// Warnings holds non-fatal problems (e.g. a config file that could not
	// be read). Callers must display these so a partial backup is not
	// mistaken for a complete one.
	Warnings []string `json:"warnings,omitempty"`
}

// RestoreOptions configures a restore operation.
type RestoreOptions struct {
	BackupFile string
	TargetDir  string
	TargetSSH  string
	RestoreSSH bool
	Passphrase string
	Overwrite  bool
	DryRun     bool
}

// RestoreResult describes the results of a restore.
type RestoreResult struct {
	RestoredFiles []string       `json:"restored_files"`
	SkippedFiles  []string       `json:"skipped_files"`
	Manifest      BackupManifest `json:"manifest"`
	Warnings      []string       `json:"warnings,omitempty"`
}

// standardConfigFiles lists candidate files inside ctty config directory to back up.
// Names must match the files actually written by the owning packages:
// config.json (appconfig), ctty_history.json (history), credentials.json
// (credential), snippets.json (ui/snippet_form) and one file per protocol
// store. Missing files are skipped, so listing all candidates is safe.
var standardConfigFiles = []string{
	"config.json",
	"ctty_history.json",
	"credentials.json",
	"snippets.json",
	"serial.json",
	"serial-prefs.json",
	"serial-quick.json",
	"telnet.json",
	"telnet-prefs.json",
	"telnet-quick.json",
	"ftp.json",
	"s3.json",
	"webdav.json",
}

// CreateBackup generates a backup archive (.tar.gz or encrypted .ctty).
func CreateBackup(opts BackupOptions) (*BackupResult, error) {
	configDir := opts.ConfigDir
	if configDir == "" {
		var err error
		configDir, err = config.GetcttyConfigDir()
		if err != nil {
			return nil, fmt.Errorf("resolve ctty config dir: %w", err)
		}
	}

	var tarBuf bytes.Buffer
	gzWriter := gzip.NewWriter(&tarBuf)
	tarWriter := tar.NewWriter(gzWriter)

	var backedFiles []string
	var warnings []string

	// 1. Pack standard config files
	for _, relName := range standardConfigFiles {
		// Credentials are NEVER packed verbatim. credentials.json holds
		// ciphertext bound to THIS machine's derived key: it is unreadable on
		// any other machine, and it must not leak into a backup made with
		// --include-credentials=false. The portable, re-encryptable vault.json
		// written in step 2 is the only credential representation a backup
		// carries. (The restore-side guard for legacy archives that still
		// contain a raw credentials.json remains in RestoreBackup.)
		if relName == "credentials.json" {
			continue
		}
		filePath := filepath.Join(configDir, relName)
		content, err := os.ReadFile(filePath)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("skipped %s: %v", relName, err))
			continue
		}
		if err := writeTarEntry(tarWriter, relName, content); err != nil {
			return nil, fmt.Errorf("write %s to archive: %w", relName, err)
		}
		backedFiles = append(backedFiles, relName)
	}

	// 2. Export credentials if requested
	hasCreds := false
	if opts.IncludeCredentials {
		creds, undecryptable, err := credential.ExportAllWithFailures()
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("credentials could not be exported: %v", err))
		} else {
			// A ciphertext that cannot be opened with the local key (e.g. a
			// vault copied from another machine) is silently skipped by the
			// export. Since this vault is the only credential representation
			// a backup carries, say so instead of producing a bundle that
			// looks complete but permanently lost those passwords.
			if len(undecryptable) > 0 {
				warnings = append(warnings, fmt.Sprintf(
					"credentials for %d host(s) could not be decrypted and were omitted from this backup: %s",
					len(undecryptable), strings.Join(undecryptable, ", ")))
			}
			if len(creds) > 0 {
				vaultBytes, err := json.MarshalIndent(creds, "", "  ")
				if err != nil {
					warnings = append(warnings, fmt.Sprintf("credentials could not be encoded: %v", err))
				} else if err := writeTarEntry(tarWriter, "vault.json", vaultBytes); err != nil {
					return nil, fmt.Errorf("write vault to archive: %w", err)
				} else {
					backedFiles = append(backedFiles, "vault.json")
					hasCreds = true
				}
			}
		}
	}

	// 3. Include SSH config if requested
	hasSSH := false
	if opts.IncludeSSH {
		sshPath := opts.SSHConfigFile
		if sshPath == "" {
			sshPath, _ = config.GetDefaultSSHConfigPath()
		}
		if sshPath != "" {
			sshContent, err := os.ReadFile(sshPath)
			if err != nil {
				// An explicit --include-ssh that cannot read the file must
				// not produce a silent, complete-looking backup. Report it
				// the same way step 1 reports unreadable standard configs so
				// cmd/backup.go can show the user a partial backup.
				warnings = append(warnings, fmt.Sprintf("skipped SSH config %s: %v", sshPath, err))
			} else if len(sshContent) > 0 {
				if err := writeTarEntry(tarWriter, "ssh_config", sshContent); err != nil {
					return nil, fmt.Errorf("write ssh config to archive: %w", err)
				}
				backedFiles = append(backedFiles, "ssh_config")
				hasSSH = true
			}
		}
	}

	// 4. Write manifest
	hostName, _ := os.Hostname()
	manifest := BackupManifest{
		Version:        "1.0",
		CreatedAt:      time.Now().UTC(),
		CttyVersion:    AppVersion,
		Hostname:       hostName,
		Files:          backedFiles,
		Encrypted:      opts.Passphrase != "",
		HasCredentials: hasCreds,
		HasSSH:         hasSSH,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal manifest: %w", err)
	}
	if err := writeTarEntry(tarWriter, "manifest.json", manifestBytes); err != nil {
		return nil, fmt.Errorf("write manifest to archive: %w", err)
	}

	if err := tarWriter.Close(); err != nil {
		return nil, fmt.Errorf("close tar writer: %w", err)
	}
	if err := gzWriter.Close(); err != nil {
		return nil, fmt.Errorf("close gzip writer: %w", err)
	}

	finalPayload := tarBuf.Bytes()

	// 5. Encrypt if passphrase given
	if opts.Passphrase != "" {
		encrypted, err := encryptPayload(finalPayload, opts.Passphrase)
		if err != nil {
			return nil, fmt.Errorf("encrypt backup: %w", err)
		}
		finalPayload = encrypted
	}

	// 6. Determine output file path
	outPath := opts.OutputFile
	if outPath == "" {
		dir := opts.OutputDir
		if dir == "" {
			dir = "."
		}
		timestamp := time.Now().Format("20060102-150405")
		ext := ".tar.gz"
		if opts.Passphrase != "" {
			ext = ".ctty"
		}
		outPath = filepath.Join(dir, fmt.Sprintf("ctty-backup-%s%s", timestamp, ext))
	}

	// Publish atomically: a failed or interrupted write (disk full, killed
	// process) must never truncate a good backup that already lives at this
	// path -- a common setup for cron jobs that always write the same file
	// name. AtomicWriteFile stages in a unique temp file in the same directory
	// and renames it into place only after the full payload is written+synced.
	if err := config.AtomicWriteFile(outPath, finalPayload, 0600); err != nil {
		return nil, fmt.Errorf("write backup file: %w", err)
	}

	return &BackupResult{
		FilePath:    outPath,
		SizeBytes:   int64(len(finalPayload)),
		FilesBacked: backedFiles,
		Encrypted:   opts.Passphrase != "",
		Warnings:    warnings,
	}, nil
}

// RestoreBackup restores configurations from a backup archive.
func RestoreBackup(opts RestoreOptions) (*RestoreResult, error) {
	rawBytes, err := os.ReadFile(opts.BackupFile)
	if err != nil {
		return nil, fmt.Errorf("read backup file: %w", err)
	}

	payload := rawBytes
	if strings.HasPrefix(string(rawBytes[:min(len(rawBytes), len(encMagic))]), encMagic) {
		if opts.Passphrase == "" {
			return nil, errors.New("backup is encrypted; please provide --passphrase")
		}
		decrypted, err := decryptPayload(rawBytes, opts.Passphrase)
		if err != nil {
			return nil, err
		}
		payload = decrypted
	}

	gzReader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("decompress backup: %w", err)
	}
	defer gzReader.Close()

	tarReader := tar.NewReader(gzReader)

	targetDir := opts.TargetDir
	if targetDir == "" {
		targetDir, err = config.GetcttyConfigDir()
		if err != nil {
			return nil, fmt.Errorf("resolve ctty config dir: %w", err)
		}
	}

	res := &RestoreResult{}
	fileContents := make(map[string][]byte)

	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar archive: %w", err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		// A backup archive is untrusted input: it may come from another
		// machine or be supplied by a user. Only flat file names are valid
		// ctty backup entries, so reject anything that could escape the
		// restore directory (a "../" traversal, a path separator, an
		// absolute path or a volume name) before it ever reaches a write.
		if !safeBackupEntryName(header.Name) {
			res.Warnings = append(res.Warnings, fmt.Sprintf("skipped unsafe archive entry %q", header.Name))
			continue
		}
		data, err := io.ReadAll(tarReader)
		if err != nil {
			return nil, fmt.Errorf("read archive entry %s: %w", header.Name, err)
		}
		fileContents[header.Name] = data
	}

	if manifestBytes, ok := fileContents["manifest.json"]; ok {
		if err := json.Unmarshal(manifestBytes, &res.Manifest); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("manifest could not be parsed: %v", err))
		}
	}

	// A backup made with credentials carries two representations of the same
	// secrets: vault.json (plaintext, re-encrypted for THIS machine on import)
	// and credentials.json copied verbatim from the source machine (ciphertext
	// bound to that machine's derived key). Both target the same destination
	// file. Writing the machine-bound copy after the portable import made a
	// restore non-deterministic (map iteration order decided which won) and
	// could leave every saved password undecryptable on the new machine. When
	// a portable vault is present and parseable it is authoritative: import it
	// below and ignore the raw copy so the result no longer depends on
	// iteration order.
	//
	// A corrupt vault must never be silently swallowed: the manifest can still
	// claim HasCredentials while not a single password survives the restore.
	// Parse it up front — even for --dry-run, so the preview stays honest —
	// and surface any failure as a warning, consistent with the manifest and
	// unsafe-entry handling above. Legacy backups also carry the raw,
	// machine-bound credentials.json; when the portable vault is unusable,
	// fall back to that file (decryptable on the machine that made the backup)
	// instead of dropping every password. Deciding this before the loop keeps
	// the outcome independent of map iteration order.
	hasPortableVault := false
	var vaultCreds map[string]string
	if rawVault, ok := fileContents["vault.json"]; ok {
		hasPortableVault = true
		if err := json.Unmarshal(rawVault, &vaultCreds); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("credentials vault (vault.json) could not be parsed and was not restored: %v", err))
			hasPortableVault = false
		}
	}

	// Iterate in sorted order so RestoredFiles/SkippedFiles (shown by
	// "ctty restore" and emitted as JSON) and the order of any overwrite
	// backups are deterministic instead of depending on Go's map iteration.
	names := make([]string, 0, len(fileContents))
	for name := range fileContents {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		content := fileContents[name]
		if name == "manifest.json" {
			continue
		}
		if name == "credentials.json" && hasPortableVault {
			continue
		}

		if name == "vault.json" {
			if !hasPortableVault {
				continue
			}
			if opts.DryRun {
				res.RestoredFiles = append(res.RestoredFiles, "credentials (vault)")
				continue
			}
			if err := credential.ImportAll(vaultCreds, opts.Overwrite); err != nil {
				return nil, fmt.Errorf("import credentials: %w", err)
			}
			res.RestoredFiles = append(res.RestoredFiles, "credentials (vault)")
			continue
		}

		if name == "ssh_config" {
			if !opts.RestoreSSH {
				res.SkippedFiles = append(res.SkippedFiles, "ssh_config (use --restore-ssh to restore)")
				continue
			}
			targetSSH := opts.TargetSSH
			if targetSSH == "" {
				targetSSH, _ = config.GetDefaultSSHConfigPath()
			}
			if targetSSH == "" {
				res.SkippedFiles = append(res.SkippedFiles, "ssh_config (no destination)")
				continue
			}
			if _, err := os.Stat(targetSSH); err == nil && !opts.Overwrite {
				res.SkippedFiles = append(res.SkippedFiles, targetSSH)
				continue
			}
			if opts.DryRun {
				res.RestoredFiles = append(res.RestoredFiles, targetSSH)
				continue
			}
			if err := os.MkdirAll(filepath.Dir(targetSSH), 0700); err != nil {
				return nil, err
			}
			if opts.Overwrite {
				if _, err := os.Stat(targetSSH); err == nil {
					if err := backupBeforeOverwrite(targetSSH); err != nil {
						return nil, err
					}
				}
			}
			// Publish through a unique temp file + rename: truncating
			// ~/.ssh/config in place would destroy the working config on a
			// failed or interrupted restore, leaving only the fresh .bak.
			if err := config.AtomicWriteFile(targetSSH, content, 0600); err != nil {
				return nil, err
			}
			res.RestoredFiles = append(res.RestoredFiles, targetSSH)
			continue
		}

		// Standard config file
		destPath := filepath.Join(targetDir, name)
		if _, err := os.Stat(destPath); err == nil && !opts.Overwrite {
			res.SkippedFiles = append(res.SkippedFiles, name)
			continue
		}
		if opts.DryRun {
			res.RestoredFiles = append(res.RestoredFiles, name)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(destPath), 0700); err != nil {
			return nil, err
		}
		if opts.Overwrite {
			if _, err := os.Stat(destPath); err == nil {
				if err := backupBeforeOverwrite(destPath); err != nil {
					return nil, err
				}
			}
		}
		if err := config.AtomicWriteFile(destPath, content, 0600); err != nil {
			return nil, err
		}
		res.RestoredFiles = append(res.RestoredFiles, name)
	}

	return res, nil
}

// backupBeforeOverwrite keeps a .bak copy of an existing file so an
// interrupted restore can be rolled back by the user.
func backupBeforeOverwrite(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s for backup: %w", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat %s for backup: %w", path, err)
	}
	// Write atomically too: a failed or interrupted update of an existing
	// .bak must not destroy the previous rollback copy.
	if err := config.AtomicWriteFile(path+".bak", data, info.Mode().Perm()); err != nil {
		return fmt.Errorf("backup %s before overwrite: %w", path, err)
	}
	return nil
}

// ExportOptions specifies options for exporting configuration.
type ExportOptions struct {
	Format        string
	Tags          []string
	SSHConfigFile string
}

// ExportBundle holds aggregated exported configuration data.
type ExportBundle struct {
	Schema        string                      `json:"schema"`
	ExportedAt    time.Time                   `json:"exported_at"`
	CttyVersion   string                      `json:"ctty_version"`
	Hosts         []config.SSHHost            `json:"hosts,omitempty"`
	FTPSites      []ftpconfig.FTPSite         `json:"ftp_sites,omitempty"`
	S3Sites       []s3config.S3Site           `json:"s3_sites,omitempty"`
	WebDAVSites   []webdavconfig.WebDAVSite   `json:"webdav_sites,omitempty"`
	SerialDevices []serialconfig.SerialDevice `json:"serial_devices,omitempty"`
	TelnetHosts   []telnetconfig.TelnetHost   `json:"telnet_hosts,omitempty"`
}

// ExportData exports configuration in JSON or OpenSSH config format.
func ExportData(opts ExportOptions) ([]byte, error) {
	var hosts []config.SSHHost
	var err error
	if opts.SSHConfigFile != "" {
		hosts, err = config.ParseSSHConfigFile(opts.SSHConfigFile)
	} else {
		hosts, err = config.ParseSSHConfig()
	}
	if err != nil {
		// An unreadable or corrupt SSH config is not an empty host list — it is
		// a failed export. Silently continuing here produced a backup that
		// looked successful but had dropped every SSH host, which is only
		// discovered when the backup is restored. Surface the error so the CLI
		// aborts instead of writing a misleading empty bundle.
		return nil, fmt.Errorf("load ssh config for export: %w", err)
	}

	// Filter visible hosts
	hosts = config.FilterVisibleHosts(hosts)
	if len(opts.Tags) > 0 {
		var filtered []config.SSHHost
		for _, h := range hosts {
			if config.HostHasAnyTag(h.Tags, opts.Tags) {
				filtered = append(filtered, h)
			}
		}
		hosts = filtered
	}

	if strings.ToLower(opts.Format) == "ssh" {
		var sb strings.Builder
		for i, h := range hosts {
			if i > 0 {
				sb.WriteString("\n")
			}
			// The SSH config reader attaches a tag comment to the NEXT Host
			// block it opens (tags are "pending" until a Host line). Emit the
			// comment before the Host line — the same layout every ctty
			// writer uses — so an exported config round-trips tags onto the
			// host they belong to. Writing it after the fields (inside the
			// block) shifted each host's tags onto the following host and
			// dropped the last host's tags entirely.
			if len(h.Tags) > 0 {
				sb.WriteString(fmt.Sprintf("# tags: %s\n", strings.Join(h.Tags, ", ")))
			}
			sb.WriteString(fmt.Sprintf("Host %s\n", h.Name))
			if h.Hostname != "" {
				sb.WriteString(fmt.Sprintf("    HostName %s\n", h.Hostname))
			}
			if h.User != "" {
				sb.WriteString(fmt.Sprintf("    User %s\n", h.User))
			}
			if h.Port != "" && h.Port != "22" {
				sb.WriteString(fmt.Sprintf("    Port %s\n", h.Port))
			}
			if h.Identity != "" {
				sb.WriteString(fmt.Sprintf("    IdentityFile %s\n", h.Identity))
			}
			if h.ProxyJump != "" {
				sb.WriteString(fmt.Sprintf("    ProxyJump %s\n", h.ProxyJump))
			}
			if h.ProxyCommand != "" {
				sb.WriteString(fmt.Sprintf("    ProxyCommand %s\n", h.ProxyCommand))
			}
			if h.RemoteCommand != "" {
				sb.WriteString(fmt.Sprintf("    RemoteCommand %s\n", h.RemoteCommand))
			}
			if h.RequestTTY != "" {
				sb.WriteString(fmt.Sprintf("    RequestTTY %s\n", h.RequestTTY))
			}
			// Preserve free-form SSH options (ServerAliveInterval, Compression,
			// SetEnv, ...) so an exported config round-trips through ctty or
			// OpenSSH without silently dropping per-host settings. Skip blank
			// lines and structural directives in BOTH "Keyword value" and
			// OpenSSH's "Keyword=value" form (e.g. Match=all), matching the
			// write-layer guard so an exported config cannot restructure hosts.
			for _, option := range strings.Split(h.Options, "\n") {
				option = strings.TrimSpace(option)
				if option == "" {
					continue
				}
				switch config.ConfigDirectiveKeyword(option) {
				case "host", "match", "include":
					continue
				}
				sb.WriteString(fmt.Sprintf("    %s\n", option))
			}
		}
		return []byte(sb.String()), nil
	}

	// Default JSON format: gather all connection types. Each Load() treats a
	// missing file as an empty list, so any error here is a genuine read/parse
	// failure. Silently discarding it would emit a backup missing every site
	// of that protocol — the same silent data loss the config writers already
	// guard against. Abort so the caller reports the failed export.
	ftpSites, err := ftpconfig.Load()
	if err != nil {
		return nil, fmt.Errorf("load ftp sites for export: %w", err)
	}
	s3Sites, err := s3config.Load()
	if err != nil {
		return nil, fmt.Errorf("load s3 sites for export: %w", err)
	}
	webdavSites, err := webdavconfig.Load()
	if err != nil {
		return nil, fmt.Errorf("load webdav sites for export: %w", err)
	}
	serialDevs, err := serialconfig.Load()
	if err != nil {
		return nil, fmt.Errorf("load serial devices for export: %w", err)
	}
	telnetHosts, err := telnetconfig.Load()
	if err != nil {
		return nil, fmt.Errorf("load telnet hosts for export: %w", err)
	}

	bundle := ExportBundle{
		Schema:        "ctty.export.v1",
		ExportedAt:    time.Now().UTC(),
		CttyVersion:   AppVersion,
		Hosts:         hosts,
		FTPSites:      ftpSites,
		S3Sites:       s3Sites,
		WebDAVSites:   webdavSites,
		SerialDevices: serialDevs,
		TelnetHosts:   telnetHosts,
	}

	return json.MarshalIndent(bundle, "", "  ")
}

// safeBackupEntryName reports whether name is a flat file name that is safe to
// restore. ctty backups only ever contain flat entries (config.json,
// vault.json, ssh_config, manifest.json, ...). Rejecting separators, traversal
// components, absolute paths and drive volumes prevents a crafted archive from
// writing outside the restore directory on either Unix or Windows.
func safeBackupEntryName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	// Reject both separator styles on every platform: an archive crafted on
	// Windows can carry "\", one crafted on Unix can carry "/".
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	if filepath.IsAbs(name) || filepath.VolumeName(name) != "" {
		return false
	}
	// Backup archives travel across platforms, so Win32 hazards must be
	// rejected on every host OS: a tar packed on macOS/Linux containing
	// CON, report. or report.txt:stream would corrupt files or hang the
	// console when unpacked on Windows (and "C:evil" is a drive name).
	if transferpath.UnsafeWindowsName(name) {
		return false
	}
	return true
}

func writeTarEntry(tw *tar.Writer, name string, content []byte) error {
	header := &tar.Header{
		Name:     name,
		Size:     int64(len(content)),
		Mode:     0600,
		ModTime:  time.Now(),
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(header); err != nil {
		return err
	}
	_, err := tw.Write(content)
	return err
}

func encryptPayload(plain []byte, passphrase string) ([]byte, error) {
	salt := make([]byte, saltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}

	key := pbkdf2.Key([]byte(passphrase), salt, pbkdf2IterCount, pbkdf2KeyLen, sha256.New)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	nonce := make([]byte, nonceLen)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}

	ciphertext := gcm.Seal(nil, nonce, plain, nil)

	var out bytes.Buffer
	out.WriteString(encMagic)
	out.Write(salt)
	out.Write(nonce)
	out.Write(ciphertext)
	return out.Bytes(), nil
}

func decryptPayload(enc []byte, passphrase string) ([]byte, error) {
	minHeaderLen := len(encMagic) + saltLen + nonceLen
	if len(enc) < minHeaderLen {
		return nil, errors.New("invalid or truncated encrypted backup file")
	}

	magic := string(enc[:len(encMagic)])
	if magic != encMagic {
		return nil, errors.New("not a valid encrypted ctty backup archive")
	}

	offset := len(encMagic)
	salt := enc[offset : offset+saltLen]
	offset += saltLen
	nonce := enc[offset : offset+nonceLen]
	offset += nonceLen
	ciphertext := enc[offset:]

	key := pbkdf2.Key([]byte(passphrase), salt, pbkdf2IterCount, pbkdf2KeyLen, sha256.New)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, errors.New("decryption failed: incorrect passphrase or corrupted backup")
	}
	return plain, nil
}
