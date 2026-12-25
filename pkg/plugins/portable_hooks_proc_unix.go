//go:build unix

package plugins

import (
	"os/exec"
	"syscall"
)

func configurePortableHookProcess(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Kill the entire process group so grandchildren holding stdout/stderr
		// pipes cannot keep cmd.Wait() blocked after timeout/cancellation.
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
