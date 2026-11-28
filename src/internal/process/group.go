package process

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// SignalProcessGroup signals only the group owned by command; a vanished group is success.
func SignalProcessGroup(command *exec.Cmd, signal syscall.Signal) error {
	err := syscall.Kill(-command.Process.Pid, signal)
	// An exiting group can briefly report EPERM before it disappears. Retry
	// only when its leader is already gone; retain real permission failures.
	for attempt := 0; attempt < 10 && errors.Is(err, syscall.EPERM); attempt++ {
		if _, lookup := syscall.Getpgid(command.Process.Pid); !errors.Is(lookup, syscall.ESRCH) {
			break
		}
		time.Sleep(10 * time.Millisecond)
		err = syscall.Kill(-command.Process.Pid, signal)
	}
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
