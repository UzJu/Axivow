//go:build darwin

package app

import (
	"os/exec"
	"syscall"
)

// reRegisterService schedules a detached launchd re-registration after the
// executable was replaced. launchd binds a job to the code signature it
// validated at bootstrap: the replaced binary is terminated and never started
// again until the job is bootstrapped anew, so a plain restart loop would leave
// the Agent offline. The work runs in a detached shell because bootout
// terminates this process.
func reRegisterService() (bool, error) {
	const plist = "/Library/LaunchDaemons/com.axivow.agent.plist"
	const script = `i=0
while [ "$i" -lt 10 ]; do
  launchctl bootout system/com.axivow.agent 2>/dev/null
  sleep 1
  if launchctl bootstrap system ` + plist + ` 2>/dev/null; then
    exit 0
  fi
  i=$((i+1))
  sleep 1
done
exit 1`
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return true, cmd.Start()
}
