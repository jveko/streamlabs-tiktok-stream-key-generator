package cli

import (
	"os"
	"os/exec"
)

// defaultStartDetached re-executes the current binary as a detached helper
// for the given pending login and config directory.
func defaultStartDetached(loginID, configDir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "__auth-helper", loginID, "--config-dir", configDir)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = detachSysProcAttr()
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}
