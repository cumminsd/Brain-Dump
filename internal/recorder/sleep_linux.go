//go:build linux

package recorder

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"sync"
)

type linuxSleepObserver struct{}

// NewOSSleepObserver returns a SleepObserver that watches systemd-logind's
// PrepareForSleep D-Bus signal via gdbus when available.
func NewOSSleepObserver() SleepObserver {
	return linuxSleepObserver{}
}

func (linuxSleepObserver) SubscribeSleep(handler func()) func() {
	if handler == nil {
		return func() {}
	}
	gdbusPath, err := exec.LookPath("gdbus")
	if err != nil || gdbusPath == "" {
		return func() {}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(
		ctx,
		gdbusPath,
		"monitor",
		"--system",
		"--dest", "org.freedesktop.login1",
		"--object-path", "/org/freedesktop/login1",
	)
	stdout, pipeErr := cmd.StdoutPipe()
	if pipeErr != nil {
		cancel()
		return func() {}
	}
	if startErr := cmd.Start(); startErr != nil {
		cancel()
		return func() {}
	}

	var once sync.Once
	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.Contains(line, "PrepareForSleep") && strings.Contains(line, "(true,)") {
				handler()
			}
		}
		_ = cmd.Wait()
	}()

	return func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
}
