//go:build windows || darwin

package selfupdate

import (
	"bufio"
	"errors"
	"os/exec"
	"strings"
	"time"
)

const restartAcknowledgement = "APPSYNC_RESTART_BOUND"

// The old process remains alive until the detached helper is ready to wait on it.
func startRestartHelper(cmd *exec.Cmd) error {
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	ready := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(output).ReadString('\n')
		ready <- strings.TrimSpace(line)
	}()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	select {
	case line := <-ready:
		if line == restartAcknowledgement {
			go cmd.Wait()
			return nil
		}
	case <-timer.C:
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return errors.New("重启助手未能确认正在退出的进程")
}
