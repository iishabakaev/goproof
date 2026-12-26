package solver

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
)

// Session runs serial QF_LIA queries in one process. It is valid only
// during WithSession's callback. A failed query ends the session.
type Session struct {
	ctx context.Context
	in  io.WriteCloser
	out *bufio.Reader
	err error
}

// WithSession owns the process for one function, including shutdown. The
// declarations and assertions in base apply to all queries. The caller must
// check the final error even if every query returned a result.
func WithSession(ctx context.Context, base string, check func(*Session)) error {
	return execute(ctx, command(ctx), func(ctx context.Context, in io.WriteCloser, out *bufio.Reader) error {
		if _, err := io.WriteString(in, "(set-logic QF_LIA)\n"+base+"\n"); err != nil {
			return err
		}
		s := &Session{ctx: ctx, in: in, out: out}
		check(s)
		if s.err != nil {
			return s.err
		}
		if err := in.Close(); err != nil {
			return err
		}
		tail, err := readBounded(out, "response tail", maxTail)
		if err == nil && strings.TrimSpace(tail) != "" {
			return fmt.Errorf("unexpected output: %q", tail)
		}
		return err
	})
}

func (s *Session) Query(formula string, vars []Variable) (Result, error) {
	r := Result{Parameters: []string{"-in", "-smt2"}}
	if s.err == nil {
		names, widths, err := variableNames(s.ctx, vars)
		if err == nil {
			err = r.exchange(s.ctx, s.in, s.out, formula, names, widths, true)
		}
		s.err = err
	}
	if s.err != nil {
		r.Status, r.Values = Error, nil
		return r, fmt.Errorf("z3: %w", s.err)
	}
	return r, nil
}

// Pop after requesting any model, then require a complete response before
// reusing the process. A solver error or stray output must not become the
// next query's answer. The delimiter cannot occur in a literal model.
func endQuery(in io.Writer, out *bufio.Reader) (string, error) {
	if _, err := io.WriteString(in, "(pop 1)\n(echo \"goproof-end\")\n"); err != nil {
		return "", err
	}
	var b strings.Builder
	lineStart := true
	for {
		part, err := out.ReadSlice('\n')
		if err != nil && err != bufio.ErrBufferFull {
			return "", fmt.Errorf("response tail: %w", err)
		}
		if lineStart && (string(part) == "goproof-end\n" || string(part) == "goproof-end\r\n") {
			return b.String(), nil
		}
		if b.Len()+len(part) > maxTail {
			return "", fmt.Errorf("response tail exceeds %d bytes", maxTail)
		}
		b.Write(part)
		lineStart = err == nil
	}
}
