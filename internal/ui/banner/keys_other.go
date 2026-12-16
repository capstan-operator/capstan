//go:build !darwin && !linux

package banner

func watchKeys() keys { return sleepKeys{} }
