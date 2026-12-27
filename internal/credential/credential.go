package credential

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/zsuroy/ctty/internal/config"
)

// Credential represents a stored password for a host.
type Credential struct {
	HostName  string    `json:"host_name"`
	Password  string    `json:"password"` // Encrypted with machine-derived AES-GCM key
	UpdatedAt time.Time `json:"updated_at"`
}

// CredentialStore manages stored credentials in ~/.config/ctty/credentials.json
type CredentialStore struct {
	mu          sync.RWMutex
	credentials map[string]Credential
	filePath    string
	masterKey   []byte
}

var (
	defaultStore *CredentialStore
	storeMu      sync.Mutex
)

// getStore returns the singleton credential store. Initialization failures are
// not cached so a repaired config directory or credential file can be retried.
func getStore() (*CredentialStore, error) {
	storeMu.Lock()
	defer storeMu.Unlock()

	if defaultStore != nil {
		return defaultStore, nil
	}

	configDir, err := config.GetcttyConfigDir()
	if err != nil {
		return nil, fmt.Errorf("get credential directory: %w", err)
	}

	filePath := filepath.Join(configDir, "credentials.json")
	store := &CredentialStore{
		credentials: make(map[string]Credential),
		filePath:    filePath,
		masterKey:   deriveMachineKey(),
	}

	if err := store.load(); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("load credential store %s: %w", filePath, err)
	}

	defaultStore = store
	return defaultStore, nil
}

// deriveMachineKey derives a stable AES-256 key from machine and user identity.
func deriveMachineKey() []byte {
	user := os.Getenv("USER")
	if user == "" {
		user = os.Getenv("USERNAME")
	}
	hostname, _ := os.Hostname()
	goos := normalizeVaultGOOS(runtime.GOOS)

	seed := "ctty-secret-key-" + user + "@" + hostname + "-" + goos
	hash := sha256.Sum256([]byte(seed))
	return hash[:]
}

// normalizeVaultGOOS maps platform names for vault key derivation.
// Android shares the Linux vault so Termux users can switch between
// the linux and android builds on one device without re-entering
// saved passwords. All other platforms keep their own key.
func normalizeVaultGOOS(goos string) string {
	if goos == "android" {
		return "linux"
	}
	return goos
}

// encrypt encrypts plaintext using AES-256-GCM.
func encrypt(plaintext string, key []byte) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// decrypt decrypts base64-encoded ciphertext using AES-256-GCM.
func decrypt(ciphertextBase64 string, key []byte) (string, error) {
	if ciphertextBase64 == "" {
		return "", nil
	}
	data, err := base64.StdEncoding.DecodeString(ciphertextBase64)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errors.New("malformed ciphertext")
	}
	nonce := data[:gcm.NonceSize()]
	ciphertext := data[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

// load reads the credentials file from disk.
func (s *CredentialStore) load() error {
	data, err := os.ReadFile(s.filePath)
	if err != nil {
		return err
	}

	var list []Credential
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}

	s.credentials = make(map[string]Credential, len(list))
	for _, c := range list {
		s.credentials[c.HostName] = c
	}
	return nil
}

// persist writes the given credential set to disk atomically (tmp + rename in
// the same directory) with 0600 permissions, so an interrupted process can
// never leave a truncated vault behind. It deliberately does NOT touch
// s.credentials: callers stage a change in a copy, call persist, and install
// the copy as live state only once the write has actually succeeded. That
// keeps memory and disk in agreement — a failed write must not make a password
// appear saved (or deleted) for the rest of the process when it was never
// persisted.
func (s *CredentialStore) persist(creds map[string]Credential) error {
	list := make([]Credential, 0, len(creds))
	for _, c := range creds {
		list = append(list, c)
	}

	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}

	return config.AtomicWriteFile(s.filePath, data, 0600)
}

// cloneCredentials returns a shallow copy of the map. Credential values are
// plain structs (strings and time.Time), so a shallow copy fully detaches the
// staged map from the live one.
func cloneCredentials(src map[string]Credential) map[string]Credential {
	out := make(map[string]Credential, len(src))
	for name, cred := range src {
		out[name] = cred
	}
	return out
}

// ResetStoreForTest drops the cached singleton so tests can re-point the
// store at an isolated directory via XDG_CONFIG_HOME. Tests only.
func ResetStoreForTest() {
	storeMu.Lock()
	defer storeMu.Unlock()
	defaultStore = nil
}

// GetPassword retrieves the decrypted password for a host.
func GetPassword(hostName string) (string, bool) {
	store, err := getStore()
	if err != nil {
		return "", false
	}

	store.mu.RLock()
	cred, exists := store.credentials[hostName]
	store.mu.RUnlock()

	if !exists || cred.Password == "" {
		return "", false
	}

	plain, err := decrypt(cred.Password, store.masterKey)
	if err != nil {
		return "", false
	}
	return plain, true
}

// SetPassword saves an encrypted password for a host.
func SetPassword(hostName, password string) error {
	if hostName == "" {
		return errors.New("host name cannot be empty")
	}

	store, err := getStore()
	if err != nil {
		return err
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	// Stage the change in a copy and only make it live after the write
	// succeeds, so a failed save cannot desync memory from disk.
	next := cloneCredentials(store.credentials)
	if password == "" {
		delete(next, hostName)
	} else {
		encrypted, err := encrypt(password, store.masterKey)
		if err != nil {
			return err
		}
		next[hostName] = Credential{
			HostName:  hostName,
			Password:  encrypted,
			UpdatedAt: time.Now(),
		}
	}
	if err := store.persist(next); err != nil {
		return err
	}
	store.credentials = next
	return nil
}

// DeletePassword removes a stored password for a host.
func DeletePassword(hostName string) error {
	store, err := getStore()
	if err != nil {
		return err
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	if _, exists := store.credentials[hostName]; !exists {
		return nil
	}
	next := cloneCredentials(store.credentials)
	delete(next, hostName)
	if err := store.persist(next); err != nil {
		return err
	}
	store.credentials = next
	return nil
}

// RenameHost updates the stored credential when a host is renamed.
func RenameHost(oldName, newName string) error {
	if oldName == newName || oldName == "" || newName == "" {
		return nil
	}

	store, err := getStore()
	if err != nil {
		return err
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	cred, exists := store.credentials[oldName]
	if !exists {
		return nil
	}

	// Never silently destroy a credential already stored under the target
	// name. A rename onto an occupied name is ambiguous (which password should
	// survive?), so fail closed and leave both entries untouched rather than
	// clobbering the target's saved password. Callers report the error; nothing
	// on disk changes.
	if _, occupied := store.credentials[newName]; occupied {
		return fmt.Errorf("cannot rename credential for %q to %q: a credential for %q already exists", oldName, newName, newName)
	}

	// Stage the rename in a copy; only swap it in once it is on disk so a
	// failed write leaves both entries exactly where they were.
	next := cloneCredentials(store.credentials)
	cred.HostName = newName
	cred.UpdatedAt = time.Now()
	next[newName] = cred
	delete(next, oldName)
	if err := store.persist(next); err != nil {
		return err
	}
	store.credentials = next
	return nil
}

// ExportAll returns a map of all decrypted credentials (hostName -> password).
func ExportAll() (map[string]string, error) {
	creds, _, err := ExportAllWithFailures()
	return creds, err
}

// ExportAllWithFailures is ExportAll and additionally returns the host names
// whose stored ciphertext could not be decrypted with the local key. Callers
// that write portable backups must report those names: silently dropping an
// undecryptable entry makes a backup look complete while permanently losing
// that host's password (the raw, machine-bound vault is never packed).
// Empty or absent passwords are not failures.
func ExportAllWithFailures() (map[string]string, []string, error) {
	store, err := getStore()
	if err != nil {
		return nil, nil, err
	}
	store.mu.RLock()
	defer store.mu.RUnlock()

	result := make(map[string]string, len(store.credentials))
	var failed []string
	for name, cred := range store.credentials {
		if cred.Password == "" {
			continue
		}
		plain, err := decrypt(cred.Password, store.masterKey)
		if err != nil {
			failed = append(failed, name)
			continue
		}
		if plain == "" {
			continue
		}
		result[name] = plain
	}
	sort.Strings(failed) // stable warning order for callers
	return result, failed, nil
}

// ImportAll imports a map of hostName -> plaintext passwords, encrypting them with the local masterKey.
func ImportAll(creds map[string]string, overwrite bool) error {
	store, err := getStore()
	if err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()

	// Stage all imports in a copy so a single failed write cannot leave the
	// in-memory vault holding passwords that are not actually on disk.
	next := cloneCredentials(store.credentials)
	changed := false
	for name, pass := range creds {
		if name == "" || pass == "" {
			continue
		}
		if _, exists := next[name]; exists && !overwrite {
			continue
		}
		encrypted, err := encrypt(pass, store.masterKey)
		if err != nil {
			return err
		}
		next[name] = Credential{
			HostName:  name,
			Password:  encrypted,
			UpdatedAt: time.Now(),
		}
		changed = true
	}
	// A no-op import (e.g. restoring credentials that are already saved with
	// overwrite=false) must not rewrite credentials.json: an unnecessary write
	// churns the vault's ciphertext and mtime, creates an empty vault file when
	// there is nothing to import, and can fail outright on a read-only vault
	// even though no credential actually needs to change.
	if !changed {
		return nil
	}
	if err := store.persist(next); err != nil {
		return err
	}
	store.credentials = next
	return nil
}
