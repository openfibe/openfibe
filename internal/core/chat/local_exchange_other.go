//go:build !linux && !darwin

package chat

import "errors"

func exchangeLocal(left, right string) error {
	return errors.New("atomic local exchange is unavailable on this platform")
}

func localMount(path string) (uint64, error) {
	return 0, errors.New("cannot identify local mount on this platform")
}

func probeSwap(int) error                { return errors.New("unsupported atomic exchange") }
func localWritable(string, string) error { return errors.New("unsupported atomic exchange") }
