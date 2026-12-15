//go:build unix

package operatortest

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

const removeWhenOwnerIsGone = `while kill -0 "$OWNER" 2>/dev/null; do sleep 1; done
kill -9 $PIDS 2>/dev/null
printf '%s\n' "$DIRS" | while read -r dir; do [ -n "$dir" ] && rm -rf "$dir"; done`

func stopWithTheTestBinary(dirs ...string) {
	owner := strconv.Itoa(os.Getpid())
	out, err := exec.Command("pgrep", "-P", owner).Output()
	if err != nil {
		return
	}

	watcher := exec.Command("/bin/sh", "-c", removeWhenOwnerIsGone)
	watcher.Env = append(os.Environ(), "OWNER="+owner, "PIDS="+strings.Join(strings.Fields(string(out)), " "), "DIRS="+strings.Join(dirs, "\n"))
	watcher.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if watcher.Start() == nil {
		go func() { _ = watcher.Wait() }()
	}
}
