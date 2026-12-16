package banner

import "time"

type sleepKeys struct{}

func (sleepKeys) pressed(wait time.Duration) bool {
	time.Sleep(wait)

	return false
}

func (sleepKeys) close() {}
