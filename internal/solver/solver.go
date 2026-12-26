// Package solver runs trusted SMT-LIB queries in a local Z3 process.
package solver

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math/big"
	"os/exec"
	"regexp"
	"strings"
)

type Status string

const (
	Sat     Status = "sat"
	Unsat   Status = "unsat"
	Unknown Status = "unknown"
	Error   Status = "error"
)

// Variable names are generated simple SMT symbols. Width zero denotes Bool.
type Variable struct {
	Name  string
	Width int
}

// Value holds a Bool when Int is nil, otherwise a signed two's complement integer.
type Value struct {
	Bool bool
	Int  *big.Int
}

type Result struct {
	Status     Status
	Version    string
	Parameters []string
	Reason     string
	Values     map[string]Value
}

type executableKey struct{}

// WithExecutable scopes a bundled solver's absolute path to one invocation.
// It must stay available until all queries have finished.
func WithExecutable(ctx context.Context, path string) context.Context {
	return context.WithValue(ctx, executableKey{}, path)
}

// Executable is also used to identify the solver for proof cache entries.
func Executable(ctx context.Context) string {
	if path, ok := ctx.Value(executableKey{}).(string); ok {
		return path
	}
	return "z3"
}

func command(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, Executable(ctx), "-in", "-smt2")
}

// Query expects declarations and assertions only. The caller owns the deadline.
// Protocol and process failures return Error and a non-nil error. Context
// expiration returns Unknown with reason timeout, cancellation gives canceled.
func Query(ctx context.Context, formula string, vars []Variable) (Result, error) {
	return run(ctx, command(ctx), formula, vars)
}

var symbol = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9.!$-]*$`)

func run(ctx context.Context, cmd *exec.Cmd, formula string, vars []Variable) (Result, error) {
	r := Result{Parameters: cmd.Args[1:]}
	names, widths, err := variableNames(ctx, vars)
	if err == nil {
		err = execute(ctx, cmd, func(ctx context.Context, in io.WriteCloser, out *bufio.Reader) error {
			return r.exchange(ctx, in, out, formula, names, widths, false)
		})
	}
	if ctx.Err() != nil {
		r.Status, r.Values, r.Reason = Unknown, nil, "canceled"
		if ctx.Err() == context.DeadlineExceeded {
			r.Reason = "timeout"
		}
		return r, nil
	}
	if err != nil {
		r.Status, r.Values, r.Reason = Error, nil, ""
		return r, fmt.Errorf("z3: %w", err)
	}
	return r, nil
}

func variableNames(ctx context.Context, vars []Variable) ([]string, map[string]int, error) {
	names := make([]string, len(vars))
	widths := make(map[string]int, len(vars))
	for i, v := range vars {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if _, dup := widths[v.Name]; dup || !symbol.MatchString(v.Name) || v.Width < 0 {
			return nil, nil, fmt.Errorf("invalid or duplicate variable %q", v.Name)
		}
		names[i], widths[v.Name] = v.Name, v.Width
	}
	return names, widths, nil
}

func execute(ctx context.Context, cmd *exec.Cmd, exchange func(context.Context, io.WriteCloser, *bufio.Reader) error) error {
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer out.Close()
	diag, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	defer diag.Close()
	if err = cmd.Start(); err != nil {
		return err
	}

	// A descendant may keep any pipe open after Z3 dies. Interrupt both
	// directions and preserve the first failure over subsequent close errors.
	ctx, abort := context.WithCancelCause(ctx)
	defer abort(nil)
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		_ = cmd.Process.Kill()
		out.Close()
		diag.Close()
		in.Close()
	})
	diagnostics := make(chan string)
	go func() {
		data, err := readBounded(diag, "stderr", maxStderr)
		if err != nil {
			abort(err)
		}
		diagnostics <- data
	}()
	if err := exchange(ctx, in, bufio.NewReaderSize(out, maxLine)); err != nil {
		abort(err)
	}
	stderr := <-diagnostics
	// Wait closes the pipes, so both readers must finish first.
	waitErr := cmd.Wait()
	if !stop() {
		<-stopped
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if waitErr != nil {
		return fmt.Errorf("%w: %s", waitErr, stderr)
	}
	if stderr != "" {
		return fmt.Errorf("unexpected stderr: %s", stderr)
	}
	return nil
}

const (
	// Version (including build metadata) and status are normally under
	// 100 bytes. Allow one 4 KiB line including the newline.
	maxLine = 4 << 10
	// Enough for 65536 entries at 128 bytes each, including a binary
	// 64-bit literal, generated symbol, whitespace and delimiters.
	maxTail = 8 << 20
	// Keep room for multiline diagnostics without buffering an endless log.
	maxStderr = 64 << 10
)

func readBounded(r io.Reader, field string, limit int) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if len(data) > limit {
		return "", fmt.Errorf("%s exceeds %d bytes", field, limit)
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", field, err)
	}
	return string(data), nil
}

func readLine(out *bufio.Reader, field string) (string, error) {
	line, err := out.ReadSlice('\n')
	if err == bufio.ErrBufferFull {
		return "", fmt.Errorf("%s exceeds %d bytes including newline", field, out.Size())
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", field, err)
	}
	return string(line), nil
}

var (
	versionLine = regexp.MustCompile(`^\(:version "([0-9]+\.[0-9]+\.[0-9]+[^"\r\n]*)"\)$`)
	reasonLine  = regexp.MustCompile(`^\(:reason-unknown "([^"\r\n]+)"\)$`)
)

func (r *Result) exchange(ctx context.Context, in io.WriteCloser, out *bufio.Reader, formula string, names []string, widths map[string]int, incremental bool) error {
	start := "(set-logic QF_BV)"
	if incremental {
		start = "(push 1)"
	}
	if _, err := fmt.Fprintf(in, "(get-info :version)\n%s\n%s\n(check-sat)\n", start, formula); err != nil {
		return err
	}
	line, err := readLine(out, "version")
	if err != nil {
		return err
	}
	m := versionLine.FindStringSubmatch(strings.Trim(line, " \t\r\n"))
	if m == nil {
		return fmt.Errorf("invalid version: %q", line)
	}
	r.Version = m[1]
	line, err = readLine(out, "status")
	if err != nil {
		return err
	}
	r.Status = Status(strings.Trim(line, " \t\r\n"))
	switch r.Status {
	case Sat:
		if len(names) > 0 {
			_, err = fmt.Fprintf(in, "(get-value (%s))\n", strings.Join(names, " "))
		}
	case Unknown:
		_, err = io.WriteString(in, "(get-info :reason-unknown)\n")
	case Unsat:
	default:
		return fmt.Errorf("invalid status: %q", line)
	}
	if err != nil {
		return err
	}
	var data string
	if incremental {
		data, err = endQuery(in, out)
	} else if err = in.Close(); err == nil {
		data, err = readBounded(out, "response tail", maxTail)
	}
	if err != nil {
		return err
	}
	tail := strings.Trim(data, " \t\r\n")
	if r.Status == Unknown {
		m := reasonLine.FindStringSubmatch(tail)
		if m == nil || strings.TrimSpace(m[1]) == "" {
			return fmt.Errorf("invalid unknown reason: %q", tail)
		}
		r.Reason = m[1]
		return nil
	}
	if r.Status == Sat && len(names) > 0 {
		r.Values, err = parseValues(ctx, tail, widths, incremental)
		return err
	}
	if tail != "" {
		return fmt.Errorf("unexpected output: %q", tail)
	}
	return nil
}

// Accept only literals from the selected theory. Z3 prints negative integers as (- n).
var pair = regexp.MustCompile(`^[ \t\r\n]*\([ \t\r\n]*([^() \t\r\n]+)[ \t\r\n]+(true|false|#x[0-9a-fA-F]+|#b[01]+)[ \t\r\n]*\)`)

var intPair = regexp.MustCompile(`^\s*\(\s*([^()\s]+)\s+(true|false|[0-9]+|\(-\s+[0-9]+\))\s*\)`)

func parseValues(ctx context.Context, s string, widths map[string]int, linear bool) (map[string]Value, error) {
	if len(s) < 2 || s[0] != '(' || s[len(s)-1] != ')' {
		return nil, fmt.Errorf("invalid get-value response")
	}
	s = s[1 : len(s)-1]
	values := make(map[string]Value, len(widths))
	pattern := pair
	if linear {
		pattern = intPair
	}
	for len(values) < len(widths) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m := pattern.FindStringSubmatch(s)
		if m == nil {
			return nil, fmt.Errorf("missing or malformed value")
		}
		s = s[len(m[0]):]
		name, lit := m[1], m[2]
		w, ok := widths[name]
		if _, dup := values[name]; !ok || dup {
			return nil, fmt.Errorf("unexpected or repeated name %q", name)
		}
		if w == 0 {
			if lit != "true" && lit != "false" {
				return nil, fmt.Errorf("wrong type for %s", name)
			}
			values[name] = Value{Bool: lit == "true"}
			continue
		}
		if linear {
			if strings.HasPrefix(lit, "(-") {
				lit = "-" + strings.TrimSpace(lit[2:len(lit)-1])
			}
			n, ok := new(big.Int).SetString(lit, 10)
			if !ok {
				return nil, fmt.Errorf("wrong type for %s", name)
			}
			values[name] = Value{Int: n}
			continue
		}
		base, bits := 2, len(lit)-2
		if lit[1] == 'x' {
			base, bits = 16, bits*4
		}
		if lit[0] != '#' || bits != w {
			return nil, fmt.Errorf("wrong type or width for %s", name)
		}
		n, _ := new(big.Int).SetString(lit[2:], base)
		if n.Bit(w-1) != 0 {
			n.Sub(n, new(big.Int).Lsh(big.NewInt(1), uint(w)))
		}
		values[name] = Value{Int: n}
	}
	if strings.Trim(s, " \r\n\t") != "" {
		return nil, fmt.Errorf("extra model output")
	}
	return values, nil
}
