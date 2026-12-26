//go:build unix

package solver

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestInheritedPipes(t *testing.T) {
	for _, tc := range []struct {
		name, setup, reason string
	}{
		{"write", "", "canceled"},
		{"version", "read line", "timeout"},
		{"status", "printf '%s' '" + version + "'", "canceled"},
		{"model", "printf '%s' '" + version + "sat\n((a true))'; cat >/dev/null", "canceled"},
		{"stderr", "printf '%s' '" + version + "unsat\n'; cat >/dev/null; exec 1>&-", "canceled"},
		{"wait", "printf '%s' '" + version + "unsat\n'; cat >/dev/null; exec 1>&- 2>&-", "canceled"},
		{"protocol", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			ready, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer ready.Close()
			defer writer.Close()
			// Keep the shell alive as the direct child. Its foreground child
			// reports both PIDs through fd 3 after inheriting the selected pipes.
			script := tc.setup + `
/bin/sh -c 'echo "$PPID $$" >&3; if [ "$0" = protocol ]; then echo bad; fi; exec sleep 30' "$0"
exit 1`
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", script, tc.name)
			cmd.ExtraFiles = []*os.File{writer}
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			formula := "(assert true)"
			if tc.name == "write" {
				formula = strings.Repeat(" ", 4<<20)
			}
			done := make(chan struct{})
			var r Result
			var runErr error
			go func() {
				defer close(done)
				r, runErr = run(ctx, cmd, formula, []Variable{{"a", 0}})
			}()
			var parent, child int
			defer func() {
				cancel()
				if parent > 1 {
					_ = syscall.Kill(-parent, syscall.SIGKILL)
				}
				<-done
				if parent == 0 && cmd.Process != nil {
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				}
			}()
			if err := ready.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := fmt.Fscan(ready, &parent, &child); err != nil {
				t.Fatal(err)
			}
			if tc.reason == "canceled" {
				cancel()
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("blocked on inherited pipe")
			}
			if cmd.Process.Pid != parent || cmd.ProcessState == nil || cmd.ProcessState.Success() || syscall.Kill(parent, 0) != syscall.ESRCH || syscall.Kill(child, 0) != nil {
				t.Fatalf("expected reaped parent %d and live descendant %d: %v", parent, child, cmd.ProcessState)
			}
			if tc.reason == "" {
				if r.Status != Error || runErr == nil || !strings.Contains(runErr.Error(), "invalid version") {
					t.Fatal(r, runErr)
				}
			} else if runErr != nil || r.Status != Unknown || r.Reason != tc.reason || r.Values != nil {
				t.Fatal(r, runErr)
			}
		})
	}
}
