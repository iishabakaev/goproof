package solver

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestSessionIsolation(t *testing.T) {
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const base = "(declare-const enabled Bool)\n(assert enabled)"
	err := WithSession(ctx, base, func(s *Session) {
		v := []Variable{{"x", 64}}
		var version string
		for i, tc := range []struct {
			body   string
			status Status
			value  string
		}{
			{"(assert (= x (- 9223372036854775808)))", Sat, "-9223372036854775808"},
			{"(assert (not enabled))", Unsat, ""},
			{"(assert (= x 9223372036854775807))", Sat, "9223372036854775807"},
			{"(assert (not enabled))", Unsat, ""},
		} {
			got, err := s.Query("(declare-const x Int)\n"+tc.body, v)
			if i == 0 {
				version = got.Version
			}
			if err != nil || got.Status != tc.status || version == "" || got.Version != version || strings.Join(got.Parameters, " ") != "-in -smt2" {
				t.Errorf("query %d: %+v, %v", i, got, err)
				return
			}
			if got.Status == Sat && got.Values["x"].Int.String() != tc.value || got.Status == Unsat && got.Values != nil {
				t.Errorf("query %d: %+v", i, got)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSessionModel(t *testing.T) {
	widths := map[string]int{"x": 64, "p": 0}
	valid := "((x (- 41))\n (p true))"
	got, err := parseValues(t.Context(), valid, widths, true)
	if err != nil || !got["p"].Bool || got["x"].Int.Int64() != -41 {
		t.Fatal(got, err)
	}
	for _, bad := range []string{
		"((x -1) (p true))", "((x #xff) (p true))",
		"((x (- 1 2)) (p true))", "((x 0) (p 1))",
		"((x true) (p false))", "((x 1) (x 1))", "((x 0))", valid + "junk",
	} {
		if _, err := parseValues(t.Context(), bad, widths, true); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestSessionFraming(t *testing.T) {
	const marker = "goproof-end\n"
	model := strings.Repeat("x", maxLine) + "goproof-end\n"
	out := bufio.NewReaderSize(strings.NewReader(model+marker+"next\n"), maxLine)
	got, err := endQuery(io.Discard, out)
	if got != model || err != nil {
		t.Fatalf("got %d bytes, %v", len(got), err)
	}
	if line, err := out.ReadString('\n'); line != "next\n" || err != nil {
		t.Fatal(line, err)
	}
	for _, bad := range []string{"unsat\n", "goproof-end", strings.Repeat("x", maxTail+1) + "\n" + marker} {
		if _, err := endQuery(io.Discard, bufio.NewReader(strings.NewReader(bad))); err == nil {
			t.Errorf("accepted malformed frame of %d bytes", len(bad))
		}
	}
}
