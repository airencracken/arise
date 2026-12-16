package phaseproto

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

// ConfigConsole bypasses the worker's control and log streams only during
// the installed pkg_config function. The caller retains all three files.
type ConfigConsole struct {
	Input, Output, Error *os.File
}

func (c *ConfigConsole) validate(r Request, isolation IsolationMode) error {
	if c == nil {
		return nil
	}
	if r.Command != "run_phase" || r.Phase != "pkg_config" || len(r.Phases) != 0 || isolation != IsolationPortage {
		return fmt.Errorf("phase console requires a standalone pkg_config")
	}
	if c.Input == nil || c.Output == nil || c.Error == nil {
		return fmt.Errorf("pkg_config requires three open console streams")
	}
	return nil
}

// A worker runs in its own process group for cancellation. Give it the
// controlling terminal while it reads, or the kernel will stop it on SIGTTIN.
// Pipes and redirected files need no job control.
func (c *ConfigConsole) attach(cmd *exec.Cmd) (func() error, error) {
	cmd.ExtraFiles = []*os.File{c.Input, c.Output, c.Error}
	fd := int(c.Input.Fd())
	group, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	if errors.Is(err, unix.ENOTTY) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pkg_config terminal group: %w", err)
	}
	if group != syscall.Getpgrp() {
		return nil, fmt.Errorf("pkg_config requires a foreground terminal")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Foreground: true, Ctty: fd}
	return func() error {
		// tcsetpgrp from the background would stop Arise. Block SIGTTOU
		// just for this thread and restore its prior mask immediately.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		var mask, prev unix.Sigset_t
		mask.Val[0] = 1 << (unix.SIGTTOU - 1)
		if err := unix.PthreadSigmask(unix.SIG_BLOCK, &mask, &prev); err != nil {
			return err
		}
		err := unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, group)
		return errors.Join(err, unix.PthreadSigmask(unix.SIG_SETMASK, &prev, nil))
	}, nil
}
