package main

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestCompareFilesOffline(t *testing.T) {
	data, err := os.ReadFile("../../internal/report/testdata/proven.json")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Chdir(t.TempDir())
	base := string(data)
	for _, tc := range []struct {
		name, old, now string
		code           int
		want           string
	}{
		{"same", "", "", 0, "scope unchanged\n"},
		{"scope", "r == x", "(r == x)", 1, "sample.F ensures"},
		{"config", "5.4.1", "5.4.2", 2, "solver.version"},
		{"bad schema", `"schema": 1`, `"schema": 2`, 3, "HEAD: unsupported schema"},
		{"truncated", "{", "", 3, "HEAD:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			head := strings.Replace(base, tc.old, tc.now, 1)
			files := map[string]string{"base file": base, "head file": head}
			for name, src := range files {
				if err := os.WriteFile(name, []byte(src), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var out, errs strings.Builder
			code := run([]string{"-compare", "base file", "head file"}, &out, &errs)
			if code != tc.code || (code == 3) != (errs.Len() > 0) || (code == 3) != (out.Len() == 0) || !strings.Contains(out.String()+errs.String(), tc.want) {
				t.Fatalf("exit %d stdout %q stderr %q", code, out.String(), errs.String())
			}
			for name, want := range files {
				if got, err := os.ReadFile(name); err != nil || string(got) != want {
					t.Fatalf("%s changed: %v", name, err)
				}
			}
		})
	}
	if err := os.WriteFile("base file", data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-compare"},
		{"-compare", "missing", "base file"},
		{"-compare", "base file", "missing"},
		{"-compare", "-json", "head file"},
		{"-compare", "base file", "head file", "-json"},
		{"-json", "-compare", "base file", "head file"},
	} {
		var out, errs strings.Builder
		if code := run(args, &out, &errs); code != 3 || out.Len() != 0 || errs.Len() == 0 {
			t.Fatalf("%v exit %d: %s %s", args, code, &out, &errs)
		}
	}
	var errs strings.Builder
	r, w := io.Pipe()
	r.CloseWithError(errors.New("write failed"))
	if code := run([]string{"-compare", "base file", "base file"}, w, &errs); code != 3 || !strings.Contains(errs.String(), "write failed") {
		t.Fatalf("exit %d: %s", code, &errs)
	}
}
