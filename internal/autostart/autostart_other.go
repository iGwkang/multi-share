//go:build !windows && !linux && !darwin

package autostart

func enablePlatform(spec Spec) (Status, error) {
	return Status{}, ErrUnsupportedPlatform
}

func disablePlatform(spec Spec) (Status, error) {
	return Status{}, ErrUnsupportedPlatform
}

func queryPlatform(spec Spec) (Status, error) {
	return Status{}, ErrUnsupportedPlatform
}
