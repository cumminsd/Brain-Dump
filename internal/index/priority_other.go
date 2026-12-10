//go:build !windows

package index

func withLowPriorityThread(fn func()) {
	fn()
}
