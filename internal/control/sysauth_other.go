//go:build !darwin

package control

type authOutcome int

const (
	authUnknown authOutcome = iota
	authAccepted
	authDenied
	authCancelled
)

func startAuthWatch(string, string, int) (finish func(strict bool) authOutcome, ok bool, closeFn func()) {
	return func(bool) authOutcome { return authUnknown }, false, func() {}
}
