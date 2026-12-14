package update

import "errors"

// Install: the Windows version is not updated in place yet.
func (u *Updater) Install(target string, start func() error) error {
	return errors.New("updates are not installed on Windows yet")
}
