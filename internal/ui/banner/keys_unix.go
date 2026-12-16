//go:build darwin || linux

package banner

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

type ttyKeys struct {
	file     *os.File
	original *unix.Termios
}

func watchKeys() keys {
	file, err := os.OpenFile("/dev/tty", os.O_RDONLY, 0)
	if err != nil {
		return sleepKeys{}
	}
	original, err := unix.IoctlGetTermios(int(file.Fd()), getTermios)
	if err != nil {
		_ = file.Close()

		return sleepKeys{}
	}
	raw := *original
	raw.Lflag &^= unix.ICANON | unix.ECHO
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(int(file.Fd()), setTermios, &raw); err != nil {
		_ = file.Close()

		return sleepKeys{}
	}

	return &ttyKeys{file: file, original: original}
}

func (k *ttyKeys) pressed(wait time.Duration) bool {
	if !k.readable(wait) {
		return false
	}
	k.drain()

	return true
}

func (k *ttyKeys) readable(wait time.Duration) bool {
	fd := int(k.file.Fd())
	var set unix.FdSet
	set.Set(fd)
	timeout := unix.NsecToTimeval(int64(wait))
	n, err := unix.Select(fd+1, &set, nil, nil, &timeout)

	return err == nil && n > 0
}

func (k *ttyKeys) drain() {
	buf := make([]byte, 64)
	for k.readable(0) {
		if n, err := k.file.Read(buf); err != nil || n == 0 {
			return
		}
	}
}

func (k *ttyKeys) close() {
	k.drain()
	_ = unix.IoctlSetTermios(int(k.file.Fd()), setTermios, k.original)
	_ = k.file.Close()
}
