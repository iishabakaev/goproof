package solver

import (
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestBundleLifetime(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	var buf strings.Builder
	writer := gzip.NewWriter(&buf)
	if _, err := writer.Write([]byte("test executable")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	payload := buf.String()
	var b bundle
	// A damaged trailer must fail closed, remove partial files and allow retry.
	if _, err := b.acquire(payload[:len(payload)-1]); err == nil {
		t.Fatal("accepted truncated Z3 payload")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("failed extraction left files: %v, %v", entries, err)
	}

	path, err := b.acquire(payload)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			got, err := b.acquire(payload)
			if err != nil {
				t.Error(err)
				return
			}
			defer b.release()
			if got != path || !filepath.IsAbs(got) {
				t.Errorf("overlapping check got %q, want %q", got, path)
			}
		})
	}
	wg.Wait()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "test executable" {
		t.Errorf("executable before final release: %q, %v", data, err)
	}
	b.release()
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary directory after final release: %v", err)
	}
}
