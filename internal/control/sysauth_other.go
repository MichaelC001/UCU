//go:build !darwin

package control

type authOutcome int

const (
	authUnknown authOutcome = iota
	authAccepted
	authDenied
	authCancelled
)

func startAuthWatch(string, string) (finish func() authOutcome, closeFn func()) {
	return func() authOutcome { return authUnknown }, func() {}
}
