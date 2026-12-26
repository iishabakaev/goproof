package solver

import (
	"compress/gzip"
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

//go:embed Z3-LICENSE.txt
var Z3License string

func Description() string {
	if BundledVersion != "" {
		return "bundled Z3 " + BundledVersion
	}
	return "z3 from PATH"
}

// Overlapping analysis passes share only the file, never a solver process.
// The final release removes it. No path survives between separate runs.
type bundle struct {
	mu    sync.Mutex
	path  string
	users int
}

var embedded bundle

// Prepare scopes the solver to this check. Release it after all workers stop.
func Prepare(ctx context.Context) (context.Context, func(), error) {
	if BundledVersion == "" {
		return ctx, func() {}, nil
	}
	path, err := embedded.acquire(compressedZ3)
	if err != nil {
		return nil, nil, fmt.Errorf("prepare bundled Z3: %w", err)
	}
	return WithExecutable(ctx, path), embedded.release, nil
}

func (b *bundle) acquire(data string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.users == 0 {
		path, err := extractZ3(data)
		if err != nil {
			return "", err
		}
		b.path = path
	}
	b.users++
	return b.path, nil
}

func (b *bundle) release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.users--
	if b.users == 0 {
		_ = os.RemoveAll(filepath.Dir(b.path))
		b.path = ""
	}
}

func extractZ3(data string) (string, error) {
	dir, err := os.MkdirTemp("", "goproof-z3-")
	if err != nil {
		return "", err
	}
	name := "z3"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path, err := filepath.Abs(filepath.Join(dir, name))
	if err == nil {
		// Retain the license in applications and linters as well as the CLI.
		err = os.WriteFile(filepath.Join(dir, "Z3-LICENSE.txt"), []byte(Z3License), 0600)
	}
	if err == nil {
		err = unpackZ3(path, data)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return path, nil
}

func unpackZ3(path, data string) error {
	z, err := gzip.NewReader(strings.NewReader(data))
	if err != nil {
		return fmt.Errorf("open Z3 payload: %w", err)
	}
	defer z.Close()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		return err
	}
	// Reading to EOF checks the gzip checksum before the executable is used.
	_, err = io.Copy(f, z)
	closeErr := f.Close()
	if err != nil {
		return fmt.Errorf("unpack Z3: %w", err)
	}
	return closeErr
}
