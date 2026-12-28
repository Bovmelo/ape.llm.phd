// Package memory provides cross-session key-value memory storage.
package memory

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// ErrEmptyKey is returned when attempting to store an entry with a blank key.
var ErrEmptyKey = errors.New("memory key must not be empty")

// Entry represents a single remembered fact.
type Entry struct {
	Key       string    `json:"key"`
	Value     string    `json:"value"`
	Seq       uint64    `json:"seq"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Store is the minimal persistence contract for cross-session memory.
type Store interface {
	Put(key, value string) (Entry, error)
	Get(key string) (Entry, bool)
	Search(query string, limit int) []Entry
	ListKeys() []string
	Clear() error
}

// Compile-time check that *JSONStore implements Store.
var _ Store = (*JSONStore)(nil)

type diskFile struct {
	NextSeq uint64  `json:"next_seq"`
	Entries []Entry `json:"entries"`
}

// JSONStore persists memory entries in a single human-readable JSON file
// using atomic temp-file writes. All methods are safe for concurrent use.
type JSONStore struct {
	mu      sync.Mutex
	path    string
	nextSeq uint64
	entries map[string]Entry
}

// OpenJSONStore loads an existing JSON store from path, or initializes an
// empty store if the file does not exist yet.
func OpenJSONStore(path string) (*JSONStore, error) {
	s := &JSONStore{
		path:    path,
		entries: make(map[string]Entry),
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, fmt.Errorf("read memory store %q: %w", path, err)
	}

	var df diskFile
	if err := json.Unmarshal(raw, &df); err != nil {
		return nil, fmt.Errorf("decode memory store %q: %w", path, err)
	}

	s.nextSeq = df.NextSeq
	for _, e := range df.Entries {
		s.entries[e.Key] = e
		if e.Seq > s.nextSeq {
			s.nextSeq = e.Seq
		}
	}
	return s, nil
}

// Put inserts or updates an entry by key and persists the store atomically.
func (s *JSONStore) Put(key, value string) (Entry, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return Entry{}, ErrEmptyKey
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	prev, hadPrev := s.entries[key]
	prevSeq := s.nextSeq

	s.nextSeq++
	entry := Entry{
		Key:       key,
		Value:     value,
		Seq:       s.nextSeq,
		UpdatedAt: time.Now().UTC(),
	}
	s.entries[key] = entry

	if err := s.saveLocked(); err != nil {
		// Roll back in-memory state if disk persistence failed.
		s.nextSeq = prevSeq
		if hadPrev {
			s.entries[key] = prev
		} else {
			delete(s.entries, key)
		}
		return Entry{}, err
	}
	return entry, nil
}

// Get returns the entry for an exact key match.
func (s *JSONStore) Get(key string) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	e, ok := s.entries[strings.TrimSpace(key)]
	return e, ok
}

// Search returns up to limit entries matching query. An exact key match is
// placed first, followed by case-insensitive substring matches ordered from
// newest to oldest. An empty query returns the most recent entries.
func (s *JSONStore) Search(query string, limit int) []Entry {
	if limit <= 0 {
		limit = 10
	}

	q := strings.TrimSpace(query)
	qLower := strings.ToLower(q)

	s.mu.Lock()
	defer s.mu.Unlock()

	var exact *Entry
	matches := make([]Entry, 0, len(s.entries))

	for _, e := range s.entries {
		if q == "" {
			matches = append(matches, e)
			continue
		}
		if e.Key == q {
			cp := e
			exact = &cp
			continue
		}
		if strings.Contains(strings.ToLower(e.Key), qLower) ||
			strings.Contains(strings.ToLower(e.Value), qLower) {
			matches = append(matches, e)
		}
	}

	// Newest updates first.
	slices.SortFunc(matches, func(a, b Entry) int {
		return cmp.Compare(b.Seq, a.Seq)
	})

	result := make([]Entry, 0, min(limit, len(matches)+1))
	if exact != nil {
		result = append(result, *exact)
	}
	for _, e := range matches {
		if len(result) >= limit {
			break
		}
		result = append(result, e)
	}
	return result
}

// ListKeys returns all stored keys ordered by their update sequence.
func (s *JSONStore) ListKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	all := make([]Entry, 0, len(s.entries))
	for _, e := range s.entries {
		all = append(all, e)
	}
	slices.SortFunc(all, func(a, b Entry) int {
		return cmp.Compare(a.Seq, b.Seq)
	})

	keys := make([]string, len(all))
	for i, e := range all {
		keys[i] = e.Key
	}
	return keys
}

// Clear removes all entries and persists the empty store.
func (s *JSONStore) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	prevEntries := s.entries
	prevSeq := s.nextSeq

	s.entries = make(map[string]Entry)
	s.nextSeq = 0

	if err := s.saveLocked(); err != nil {
		s.entries = prevEntries
		s.nextSeq = prevSeq
		return err
	}
	return nil
}

func (s *JSONStore) saveLocked() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create memory dir %q: %w", dir, err)
	}

	entries := make([]Entry, 0, len(s.entries))
	for _, e := range s.entries {
		entries = append(entries, e)
	}
	slices.SortFunc(entries, func(a, b Entry) int {
		return cmp.Compare(a.Seq, b.Seq)
	})

	data, err := json.MarshalIndent(diskFile{
		NextSeq: s.nextSeq,
		Entries: entries,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode memory store: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".memory-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp memory file: %w", err)
	}
	tmpName := tmp.Name()
	keepTmp := false
	defer func() {
		if !keepTmp {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp memory file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp memory file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp memory file: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("replace memory file: %w", err)
	}
	keepTmp = true
	return nil
}
