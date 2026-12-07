package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// CheckItem is one line of a connection check.
type CheckItem struct {
	Label  string `json:"label"`
	Status string `json:"status"` // ok, warn or fail
	Detail string `json:"detail"`
}

// Check is the result of pressing Check connection for a site.
type Check struct {
	At      time.Time   `json:"at"`
	Overall string      `json:"overall"`
	Items   []CheckItem `json:"items"`
}

// Site is one WordPress site managed by this server.
type Site struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	User      string    `json:"user"`
	PassEnc   string    `json:"pass_enc"` // Application Password, encrypted
	Added     time.Time `json:"added"`
	LastCheck *Check    `json:"last_check,omitempty"`
}

// LogEntry is one line in the activity log.
type LogEntry struct {
	At    time.Time `json:"at"`
	Level string    `json:"level"`
	Msg   string    `json:"msg"`
}

// Provider holds the sign-in settings for GitHub or Google.
type Provider struct {
	ClientID  string `json:"client_id"`
	SecretEnc string `json:"secret_enc"`
	Allowed   string `json:"allowed"` // the one GitHub username or Google address allowed to connect Claude
}

// Settings are the options edited on the Settings, Tools and Authentication pages.
type Settings struct {
	PublicURL    string            `json:"public_url"`
	SessionHours int               `json:"session_hours"`
	Perms        map[string]string `json:"perms"` // reads, writes, dangerous -> allow, ask or block
	GitHub       Provider          `json:"github"`
	Google       Provider          `json:"google"`
}

// State is everything saved to disk.
type State struct {
	AdminSalt  string     `json:"admin_salt"`
	AdminHash  string     `json:"admin_hash"`
	SessionKey string     `json:"session_key"`
	Sites      []Site     `json:"sites"`
	Settings   Settings   `json:"settings"`
	Logs       []LogEntry `json:"logs"`
}

// Store keeps State in one JSON file and encrypts secrets with a key file.
type Store struct {
	mu   sync.RWMutex
	dir  string
	path string
	key  []byte
	st   State
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func openStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, path: filepath.Join(dir, "state.json")}

	keyPath := filepath.Join(dir, "secret.key")
	key, err := os.ReadFile(keyPath)
	if err != nil || len(key) != 32 {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if err := os.WriteFile(keyPath, key, 0o600); err != nil {
			return nil, err
		}
	}
	s.key = key

	data, err := os.ReadFile(s.path)
	if err == nil {
		if err := json.Unmarshal(data, &s.st); err != nil {
			return nil, fmt.Errorf("state.json is damaged: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	if s.st.SessionKey == "" {
		k := make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return nil, err
		}
		s.st.SessionKey = base64.RawURLEncoding.EncodeToString(k)
	}
	if s.st.Settings.SessionHours == 0 {
		s.st.Settings.SessionHours = 12
	}
	if s.st.Settings.Perms == nil {
		s.st.Settings.Perms = map[string]string{"reads": "allow", "writes": "allow", "dangerous": "ask"}
	}
	if err := s.save(); err != nil {
		return nil, err
	}
	return s, nil
}

// save writes the state to disk. The caller must hold the write lock or be single-threaded.
func (s *Store) save() error {
	data, err := json.MarshalIndent(s.st, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// update changes the state under the write lock and saves it.
func (s *Store) update(fn func(*State)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.st)
	return s.save()
}

// snapshot returns a copy of the state for reading. Treat the slices and maps as read-only.
func (s *Store) snapshot() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.st
}

func (s *Store) logf(level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	_ = s.update(func(st *State) {
		st.Logs = append(st.Logs, LogEntry{At: time.Now(), Level: level, Msg: msg})
		if len(st.Logs) > 500 {
			st.Logs = st.Logs[len(st.Logs)-500:]
		}
	})
}

func (s *Store) gcm() (cipher.AEAD, error) {
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (s *Store) encrypt(plain string) (string, error) {
	g, err := s.gcm()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := g.Seal(nonce, nonce, []byte(plain), nil)
	return base64.RawURLEncoding.EncodeToString(out), nil
}

func (s *Store) decrypt(enc string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	g, err := s.gcm()
	if err != nil {
		return "", err
	}
	if len(raw) < g.NonceSize() {
		return "", errors.New("the stored value is too short")
	}
	plain, err := g.Open(nil, raw[:g.NonceSize()], raw[g.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
