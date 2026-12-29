//go:build !linux

package recorder

type noopSleepObserver struct{}

// NewOSSleepObserver returns a no-op SleepObserver on platforms without a
// D-Bus logind monitor.
func NewOSSleepObserver() SleepObserver {
	return noopSleepObserver{}
}

func (noopSleepObserver) SubscribeSleep(func()) func() {
	return func() {}
}
