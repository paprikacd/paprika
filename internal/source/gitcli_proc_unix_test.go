//go:build unix

package source

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"
)

// A fetch that outlives its timeout is killed with every process git started
// (git-remote-http, index-pack): nothing is left fetching.
func TestCLIResolve_FetchTimeoutKillsGitAndItsChildren(t *testing.T) {
	srv, _, _ := chartFixture(t)
	srv.hold = make(chan struct{})
	t.Cleanup(func() { close(srv.hold) })
	withGitSettings(t, func(s *gitSettings) { s.fetchTimeout = 2 * time.Second })
	var mu sync.Mutex
	var fetchPIDs []int
	gitProcessStarted = func(args []string, pid int) {
		if gitOp(args) == "fetch" {
			mu.Lock()
			fetchPIDs = append(fetchPIDs, pid)
			mu.Unlock()
		}
	}
	t.Cleanup(func() { gitProcessStarted = nil })

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, err := cliSource(srv.repoURL("origin.git"), "main", "deploy/chart", t.TempDir()).Resolve(ctx)

	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("resolve = %v, want the fetch's deadline", err)
	}
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Fatalf("resolve took %s to give up on a 2s fetch timeout", elapsed)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(fetchPIDs) != 1 {
		t.Fatalf("started %d fetches, want 1", len(fetchPIDs))
	}
	assertProcessGroupGone(t, fetchPIDs[0])
}

// assertProcessGroupGone waits briefly for the group pgid leads to be reaped.
func assertProcessGroupGone(t *testing.T, pgid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := syscall.Kill(-pgid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("process group %d still has processes: %v", pgid, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A reader that refuses git's output while git is still running gets its own
// error back. Killing git for it must not turn the refusal into "signal:
// killed", which Resolve would also take for an unreadable mirror and answer
// by rebuilding it.
func TestExecGit_ReaderErrorSurvivesKillingARunningGit(t *testing.T) {
	_, work, _ := chartFixture(t)
	// Nothing is ever written to stdin, so cat-file --batch waits for input
	// and is still running when the reader gives up.
	stdin, hold, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = hold.Close()
		_ = stdin.Close()
	})
	refused := errors.New("refused by the reader")
	_, err = execGit(context.Background(), gitRun{
		dir:    work,
		args:   []string{"cat-file", "--batch"},
		stdin:  stdin,
		stdout: func(io.Reader) error { return refused },
	})
	if !errors.Is(err, refused) {
		t.Fatalf("err = %v, want the reader's error", err)
	}
	var cmdErr *gitCommandError
	if errors.As(err, &cmdErr) {
		t.Fatalf("err = %v, reported as a failed git command", err)
	}
}
