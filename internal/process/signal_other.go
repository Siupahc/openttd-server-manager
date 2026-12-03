//go:build !unix

package process

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
)

func prepare(*exec.Cmd) {}

// terminate asks the process to exit. Windows cannot deliver os.Interrupt to
// another process, in which case it is killed right away.
func terminate(p *os.Process) error {
	if err := p.Signal(os.Interrupt); err == nil {
		return nil
	}
	return kill(p)
}

// kill ends the process immediately.
func kill(p *os.Process) error {
	if err := p.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("kill process: %w", err)
	}
	return nil
}
