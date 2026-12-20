//go:build unix

package operatortest

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const removeWhenOwnerIsGone = `while kill -0 "$OWNER" 2>/dev/null; do sleep 1; done
kill -9 $PIDS 2>/dev/null
printf '%s\n' "$DIRS" | while read -r dir; do [ -n "$dir" ] && rm -rf "$dir"; done`

func stopWithTheTestBinary(dirs ...string) {
	owner := strconv.Itoa(os.Getpid())
	pids, err := childPIDs(owner, "/proc")
	if err != nil {
		fmt.Fprintf(os.Stderr, "operatortest: etcd, kube-apiserver and %d temp dirs will outlive this test binary: %v\n", len(dirs), err)

		return
	}

	watcher := exec.Command("/bin/sh", "-c", removeWhenOwnerIsGone)
	watcher.Env = append(os.Environ(), "OWNER="+owner, "PIDS="+strings.Join(pids, " "), "DIRS="+strings.Join(dirs, "\n"))
	watcher.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if watcher.Start() == nil {
		go func() { _ = watcher.Wait() }()
	}
}

func childPIDs(owner, procDir string) ([]string, error) {
	if out, err := exec.Command("pgrep", "-P", owner).Output(); err == nil {
		return strings.Fields(string(out)), nil
	}

	return childrenInProc(owner, procDir)
}

func childrenInProc(owner, procDir string) ([]string, error) {
	stats, err := filepath.Glob(filepath.Join(procDir, "[0-9]*", "stat"))
	if err != nil || len(stats) == 0 {
		return nil, errors.New("pgrep failed and there is no /proc to read the child processes from")
	}
	var pids []string
	for _, stat := range stats {
		raw, err := os.ReadFile(stat)
		if err != nil {
			continue
		}
		afterName := raw[strings.LastIndexByte(string(raw), ')')+1:]
		fields := strings.Fields(string(afterName))
		if len(fields) > 1 && fields[1] == owner {
			pids = append(pids, filepath.Base(filepath.Dir(stat)))
		}
	}

	return pids, nil
}
