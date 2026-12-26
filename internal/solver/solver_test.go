package solver

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExecutableScope(t *testing.T) {
	parent := t.Context()
	missing := filepath.Join(t.TempDir(), "missing-z3")
	ctx, cancel := context.WithTimeout(WithExecutable(parent, missing), time.Minute)
	defer cancel()
	if Executable(parent) != "z3" || Executable(ctx) != missing {
		t.Fatal("solver override escaped its invocation or was lost at the deadline")
	}
	if result, err := Query(ctx, "", nil); err == nil || result.Status != Error || !strings.Contains(err.Error(), missing) {
		t.Fatalf("standalone query: %+v, %v", result, err)
	}
	err := WithSession(ctx, "", func(*Session) { t.Fatal("unexpected fallback solver") })
	if err == nil || !strings.Contains(err.Error(), missing) {
		t.Fatalf("session: %v", err)
	}
}

func TestZ3(t *testing.T) {
	if _, err := exec.LookPath("z3"); err != nil {
		if !errors.Is(err, exec.ErrNotFound) {
			t.Fatal(err)
		}
		t.Skipf("requires real Z3: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var f strings.Builder
	vars := []Variable{{"yes", 0}, {"no", 0}}
	f.WriteString("(declare-const yes Bool) (declare-const no Bool) (assert yes) (assert (not no))\n")
	want := map[string]Value{"yes": {Bool: true}, "no": {}}
	for _, w := range []int{32, 64, 65} {
		limit := new(big.Int).Lsh(big.NewInt(1), uint(w-1))
		for i, x := range []*big.Int{big.NewInt(0), big.NewInt(-7), new(big.Int).Neg(limit), new(big.Int).Sub(limit, big.NewInt(1))} {
			name := fmt.Sprintf("v%d_%d", w, i)
			vars = append(vars, Variable{name, w})
			want[name] = Value{Int: x}
			bits := new(big.Int).Mod(x, new(big.Int).Lsh(big.NewInt(1), uint(w)))
			fmt.Fprintf(&f, "(declare-const %s (_ BitVec %d)) (assert (= %s (_ bv%s %d)))\n", name, w, name, bits, w)
		}
	}
	r, err := Query(ctx, f.String(), vars)
	if err != nil || r.Status != Sat || r.Version == "" || strings.Join(r.Parameters, " ") != "-in -smt2" || !maps.EqualFunc(r.Values, want, func(a, b Value) bool {
		if a.Int == nil || b.Int == nil {
			return a == b
		}
		return a.Int.Cmp(b.Int) == 0
	}) {
		t.Fatalf("%+v values=%v err=%v", r, r.Values, err)
	}
	t.Log(r.Version, r.Parameters, r.Values)
	r, err = Query(ctx, "(assert false)", vars)
	if err != nil || r.Status != Unsat || r.Values != nil {
		t.Fatal(r, err)
	}
	r, err = Query(ctx, "(assert true)", nil)
	if err != nil || r.Status != Sat || r.Values != nil {
		t.Fatal(r, err)
	}
	r, err = Query(ctx, "(assert undeclared)", nil)
	if err == nil || r.Status != Error {
		t.Fatal(r, err)
	}
}

const version = "(:version \"5.4.1\")\n"

// The helper verifies the second command and EOF before sending the payload.
func TestProcess(t *testing.T) {
	if os.Getenv("GOPROOF_SOLVER_HELPER") != "1" {
		return
	}
	in := bufio.NewScanner(os.Stdin)
	for _, line := range []string{"(get-info :version)", "(set-logic QF_BV)", "(assert true)", "(check-sat)"} {
		if !in.Scan() || in.Text() != line {
			os.Exit(2)
		}
	}
	if field := os.Getenv("LIMIT_FIELD"); field != "" {
		writeResponse(field)
		os.Exit(0)
	}
	fmt.Print(os.Getenv("HEADER"))
	if !strings.HasSuffix(os.Getenv("HEADER"), "\n") {
		os.Exit(0)
	}
	if next := os.Getenv("NEXT"); next != "" {
		if !in.Scan() || in.Text() != next {
			os.Exit(3)
		}
	}
	if in.Scan() {
		os.Exit(4)
	}
	fmt.Print(os.Getenv("TAIL"))
	switch os.Getenv("MODE") {
	case "fail":
		os.Exit(5)
	case "stderr":
		fmt.Fprint(os.Stderr, "warning")
	case "hang":
		time.Sleep(time.Minute)
	}
	os.Exit(0)
}

func fake(ctx context.Context, header, next, tail, mode string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProcess$")
	cmd.Env = append(os.Environ(), "GOPROOF_SOLVER_HELPER=1", "LIMIT_FIELD=", "HEADER="+header, "NEXT="+next, "TAIL="+tail, "MODE="+mode, "GORACE=atexit_sleep_ms=0")
	return cmd
}

func TestProtocol(t *testing.T) {
	vars := []Variable{{"a", 0}, {"b", 4}}
	const get = "(get-value (a b))"
	const reason = "(get-info :reason-unknown)"
	const model = "((b #b1001) (a false))"
	for _, tc := range []struct {
		name, header, next, tail, mode string
		want                           Status
	}{
		{"model", version + "sat\n", get, model, "", Sat},
		{"unknown", version + "unknown\n", reason, `(:reason-unknown "incomplete")`, "", Unknown},
		{"missing reason", version + "unknown\n", reason, "", "", Error},
		{"bad reason", version + "unknown\n", reason, `(:reason-unknown "")`, "", Error},
		{"bad version", "bad\nunsat\n", "", "", "", Error},
		{"empty", "", "", "", "", Error},
		{"cut", version + "unsa", "", "", "", Error},
		{"bad status", version + "unsat sat\n", "", "", "", Error},
		{"extra", version + "unsat\n", "", "sat", "", Error},
		{"exit", version + "unsat\n", "", "", "fail", Error},
		{"stderr", version + "unsat\n", "", "", "stderr", Error},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			r, err := run(ctx, fake(ctx, tc.header, tc.next, tc.tail, tc.mode), "(assert true)", vars)
			if r.Status != tc.want || (err != nil) != (tc.want == Error) || r.Status == Unknown && r.Reason != "incomplete" || r.Status == Sat && r.Values["b"].Int.String() != "-7" {
				t.Fatal(r, err)
			}
		})
	}
	for _, tail := range []string{"", "((a true))", "((a true)(a false))", "((a false)(c #xf))", "((a false)(b #xf)", "((a true)(b #xf)(c true))", model + "junk", "((a #b1)(b #xf))", "((a true)(b true))", "((a true)(b #xff))", "((a true)(b #xg))", "((a true)(b #b0002))", "((a true)(b #xf extra))"} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		r, err := run(ctx, fake(ctx, version+"sat\n", get, tail, ""), "(assert true)", vars)
		cancel()
		if r.Status != Error || err == nil || r.Values != nil {
			t.Errorf("%q: %v %v", tail, r, err)
		}
	}
}

func TestBudget(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	cmd := fake(ctx, version+"unsat\n", "", "", "hang")
	r, err := run(ctx, cmd, "(assert true)", nil)
	if err != nil || r.Status != Unknown || r.Reason != "timeout" || cmd.ProcessState == nil || cmd.ProcessState.Success() {
		t.Fatal(r, err, cmd.ProcessState)
	}
	ctx, cancel2 := context.WithCancel(t.Context())
	cancel2()
	r, err = Query(ctx, "", nil)
	if err != nil || r.Status != Unknown || r.Reason != "canceled" {
		t.Fatal(r, err)
	}
}

func TestMissingSolver(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	r, err := Query(t.Context(), "", nil)
	if r.Status != Error || err == nil {
		t.Fatal(r, err)
	}
	for _, vars := range [][]Variable{{{"a", -1}}, {{"a", 1}, {"a", 0}}, {{"a) (exit", 0}}, {{"", 1}}} {
		r, err = Query(t.Context(), "", vars)
		if r.Status != Error || err == nil || !strings.Contains(err.Error(), "variable") {
			t.Fatal(r, err)
		}
	}
}

// Generate large responses in the child to avoid OS argument size limits.
func writeResponse(field string) {
	var n int
	fmt.Sscan(os.Getenv("LIMIT_SIZE"), &n)
	switch field {
	case "version":
		fmt.Print(strings.Repeat(" ", n-len(version)), version, "unsat\n")
	case "status":
		fmt.Print(version, strings.Repeat(" ", n-len("unsat\n")), "unsat\n")
	case "response tail":
		fmt.Print(version, "sat\n")
		buf := bufio.NewWriter(os.Stdout)
		buf.WriteString("(")
		used := 2
		for i := range modelSize {
			count, _ := fmt.Fprintf(buf, "(v%d true)\n", i)
			used += count
		}
		buf.WriteString(")")
		buf.WriteString(strings.Repeat(" ", n-used))
		buf.Flush()
	case "stderr":
		fmt.Fprint(os.Stderr, strings.Repeat("x", n))
		if n > maxStderr {
			time.Sleep(time.Minute)
		}
		fmt.Print(version, "unsat\n")
	}
}

const modelSize = 8192

func TestResponseLimits(t *testing.T) {
	for _, tc := range []struct {
		field string
		limit int
	}{{"version", maxLine}, {"status", maxLine}, {"response tail", maxTail}, {"stderr", maxStderr}} {
		for _, size := range []int{tc.limit - 1, tc.limit, tc.limit + 1} {
			t.Run(fmt.Sprintf("%s/%d", tc.field, size), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				cmd := fake(ctx, "", "", "", "")
				cmd.Env = append(cmd.Env, "LIMIT_FIELD="+tc.field, fmt.Sprintf("LIMIT_SIZE=%d", size))
				var vars []Variable
				if tc.field == "response tail" {
					for i := range modelSize {
						vars = append(vars, Variable{fmt.Sprintf("v%d", i), 0})
					}
				}
				r, err := run(ctx, cmd, "(assert true)", vars)
				switch {
				case size > tc.limit:
					if r.Status != Error || r.Values != nil || err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%s exceeds %d bytes", tc.field, tc.limit)) {
						t.Fatalf("%s %.120v", r.Status, err)
					}
				case tc.field == "stderr":
					if r.Status != Error || err == nil || err.Error() != "z3: unexpected stderr: "+strings.Repeat("x", size) {
						t.Fatalf("%s %.120v", r.Status, err)
					}
				case tc.field == "response tail":
					if r.Status != Sat || err != nil || len(r.Values) != modelSize || !r.Values["v8191"].Bool {
						t.Fatalf("%s %.120v", r.Status, err)
					}
				default:
					if r.Status != Unsat || err != nil {
						t.Fatal(r, err)
					}
				}
			})
		}
	}
}
