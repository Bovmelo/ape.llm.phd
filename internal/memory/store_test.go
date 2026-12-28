package memory

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func TestJSONStore_PutGetUpdateAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "memory.json")

	store, err := OpenJSONStore(path)
	if err != nil {
		t.Fatalf("open fresh store: %v", err)
	}

	if _, err := store.Put("   ", "bad"); !errors.Is(err, ErrEmptyKey) {
		t.Fatalf("expected ErrEmptyKey, got %v", err)
	}

	first, err := store.Put("favorite_color", "blue")
	if err != nil {
		t.Fatalf("put first: %v", err)
	}
	updated, err := store.Put("favorite_color", "green")
	if err != nil {
		t.Fatalf("put update: %v", err)
	}
	if updated.Seq <= first.Seq {
		t.Fatalf("expected seq to increase: first=%d updated=%d", first.Seq, updated.Seq)
	}

	// Simulate process restart by opening a fresh JSONStore on the same file.
	reopened, err := OpenJSONStore(path)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	got, ok := reopened.Get("favorite_color")
	if !ok || got.Value != "green" || got.Seq != updated.Seq {
		t.Fatalf("unexpected reopened entry: got=%+v ok=%v", got, ok)
	}
}

func TestJSONStore_Search(t *testing.T) {
	path := filepath.Join(t.TempDir(), "memory.json")
	store, err := OpenJSONStore(path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	seed := [][2]string{
		{"project_code", "alpha-42"},
		{"code", "exact-hit"},
		{"项目代号", "星辰计划"},
		{"unrelated", "nothing here"},
	}
	for _, kv := range seed {
		if _, err := store.Put(kv[0], kv[1]); err != nil {
			t.Fatalf("seed %q: %v", kv[0], err)
		}
	}

	tests := []struct {
		name      string
		query     string
		limit     int
		wantKeys  []string
	}{
		{
			name:     "exact key match comes first",
			query:    "code",
			limit:    5,
			wantKeys: []string{"code", "project_code"},
		},
		{
			name:     "case insensitive value match",
			query:    "ALPHA",
			limit:    5,
			wantKeys: []string{"project_code"},
		},
		{
			name:     "chinese substring match",
			query:    "星辰",
			limit:    5,
			wantKeys: []string{"项目代号"},
		},
		{
			name:     "limit caps results",
			query:    "",
			limit:    2,
			wantKeys: []string{"unrelated", "项目代号"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := store.Search(tc.query, tc.limit)
			if len(got) != len(tc.wantKeys) {
				t.Fatalf("len=%d, want %d (got=%+v)", len(got), len(tc.wantKeys), got)
			}
			for i, wantKey := range tc.wantKeys {
				if got[i].Key != wantKey {
					t.Errorf("result[%d].Key = %q, want %q", i, got[i].Key, wantKey)
				}
			}
		})
	}
}

func TestJSONStore_ClearAndConcurrentAccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "memory.json")
	store, err := OpenJSONStore(path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			key := fmt.Sprintf("k-%d", id)
			if _, err := store.Put(key, fmt.Sprintf("v-%d", id)); err != nil {
				t.Errorf("concurrent put %s: %v", key, err)
			}
			_, _ = store.Get(key)
			_ = store.Search("k-", 5)
		}(i)
	}
	wg.Wait()

	if keys := store.ListKeys(); len(keys) != 8 {
		t.Fatalf("expected 8 keys, got %d", len(keys))
	}

	if err := store.Clear(); err != nil {
		t.Fatalf("clear: %v", err)
	}

	reopened, err := OpenJSONStore(path)
	if err != nil {
		t.Fatalf("reopen after clear: %v", err)
	}
	if keys := reopened.ListKeys(); len(keys) != 0 {
		t.Fatalf("expected empty store after clear, got %v", keys)
	}
}
