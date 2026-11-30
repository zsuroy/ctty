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

// save writes the credentials file to disk atomically (tmp + rename in the
// same directory) with 0600 permissions, so an interrupted process can never
// leave a truncated vault behind.
func (s *CredentialStore) save() error {
	list := make([]Credential, 0, len(s.credentials))
	for _, c := range s.credentials {
		list = append(list, c)
	}

	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}

	return config.AtomicWriteFile(s.filePath, data, 0600)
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

	if password == "" {
		delete(store.credentials, hostName)
		return store.save()
	}

	encrypted, err := encrypt(password, store.masterKey)
	if err != nil {
		return err
	}

	store.credentials[hostName] = Credential{
		HostName:  hostName,
		Password:  encrypted,
		UpdatedAt: time.Now(),
	}
	return store.save()
}

// DeletePassword removes a stored password for a host.
func DeletePassword(hostName string) error {
	store, err := getStore()
	if err != nil {
		return err
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	if _, exists := store.credentials[hostName]; exists {
		delete(store.credentials, hostName)
		return store.save()
	}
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

	if cred, exists := store.credentials[oldName]; exists {
		cred.HostName = newName
		cred.UpdatedAt = time.Now()
		store.credentials[newName] = cred
		delete(store.credentials, oldName)
		return store.save()
	}
	return nil
}

// ExportAll returns a map of all decrypted credentials (hostName -> password).
func ExportAll() (map[string]string, error) {
	store, err := getStore()
	if err != nil {
		return nil, err
	}
	store.mu.RLock()
	defer store.mu.RUnlock()

	result := make(map[string]string, len(store.credentials))
	for name, cred := range store.credentials {
		if cred.Password == "" {
			continue
		}
		plain, err := decrypt(cred.Password, store.masterKey)
		if err == nil && plain != "" {
			result[name] = plain
		}
	}
	return result, nil
}

// ImportAll imports a map of hostName -> plaintext passwords, encrypting them with the local masterKey.
func ImportAll(creds map[string]string, overwrite bool) error {
	store, err := getStore()
	if err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()

	for name, pass := range creds {
		if name == "" || pass == "" {
			continue
		}
		if _, exists := store.credentials[name]; exists && !overwrite {
			continue
		}
		encrypted, err := encrypt(pass, store.masterKey)
		if err != nil {
			return err
		}
		store.credentials[name] = Credential{
			HostName:  name,
			Password:  encrypted,
			UpdatedAt: time.Now(),
		}
	}
	return store.save()
}
