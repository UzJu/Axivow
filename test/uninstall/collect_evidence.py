#!/usr/bin/env python3
"""Read-only postcheck from a trusted OS administrator on the target machine."""

import argparse
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import platform
import subprocess
import sys


def run(*args):
    return subprocess.run(args, capture_output=True, text=True, errors="replace",
                          timeout=30, env={**os.environ, "LC_ALL": "C"})


def checked(*args):
    result = run(*args)
    if result.returncode or result.stderr:
        raise RuntimeError(f"cannot inspect {args[0]}")
    return result.stdout


def absent(path):
    try:
        path.lstat()
    except FileNotFoundError:
        return True
    return False


def unix_checks(system):
    if os.geteuid() != 0:
        raise RuntimeError("OS administrator privileges required")
    if system == "linux":
        unit = "axivow-agent.service"
        result = run("systemctl", "show", "-p", "LoadState", "-p", "ActiveState", "-p", "MainPID", unit)
        values = dict(line.split("=", 1) for line in result.stdout.splitlines() if "=" in line)
        service_absent = values == {"LoadState": "not-found", "ActiveState": "inactive", "MainPID": "0"}
        files = [Path(p) for p in ("/etc/systemd/system/" + unit, "/etc/axivow", "/opt/axivow", "/var/lib/axivow")]
        helpers = Path(".config/systemd/user/axivow-agent-helper.service")
    else:
        checked("launchctl", "print", "system")
        result = run("launchctl", "print", "system/com.axivow.agent")
        service_absent = result.returncode != 0 and "Could not find service" in result.stderr
        files = [Path(p) for p in ("/Library/LaunchDaemons/com.axivow.agent.plist", "/etc/axivow", "/opt/axivow", "/Library/Application Support/Axivow")]
        helpers = Path("Library/LaunchAgents/com.axivow.agent.helper.plist")
    import pwd
    files.extend(Path(u.pw_dir) / helpers for u in pwd.getpwall() if u.pw_dir.startswith("/"))
    # Linux comm includes deleted executables and can truncate the helper name.
    # Use a prefix so neither case can be mistaken for absence.
    processes = checked("ps", "-axo", "comm=").splitlines()
    return service_absent, not any(Path(p.strip()).name.startswith(("axivow-agent", "axivow-launch")) for p in processes), files


def windows_checks():
    import ctypes
    if not ctypes.windll.shell32.IsUserAnAdmin():
        raise RuntimeError("OS administrator privileges required")
    checks = json.loads(checked("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", """
$ErrorActionPreference = 'Stop'
$service = @(Get-CimInstance Win32_Service -Filter "Name = 'AxivowAgent'")
$processes = @(Get-CimInstance Win32_Process | Where-Object { ($_.Name -like 'axivow-agent*') -or ($_.Name -like 'axivow-launch*') })
$tasks = @(Get-ScheduledTask | Where-Object { $_.TaskName -like 'AxivowAgent*' })
@{service=($service.Count -eq 0 -and $tasks.Count -eq 0); processes=($processes.Count -eq 0)} | ConvertTo-Json -Compress
"""))
    return checks["service"], checks["processes"], [Path(r"C:\Program Files\Axivow"), Path(r"C:\ProgramData\Axivow")]


def evidence(target, observed_at, service_absent, processes_absent, paths):
    if not service_absent or not processes_absent or not all(absent(p) for p in paths):
        raise RuntimeError("service, process, or file absence not established (files may await reboot)")
    return {**target, "observed_at": observed_at, "service": "absent", "processes": "absent",
            "files": "absent", "source": "operator_os_postcheck"}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", type=Path, help="JSON returned by GET uninstall-jobs/{action}/verification")
    parser.add_argument("--extra-path", action="append", type=Path, default=[], help="additional path from the installation manifest")
    args = parser.parse_args()
    target = json.loads(args.target.read_text(encoding="utf-8-sig"))
    system = platform.system().lower()
    if target["os"] != system or system not in {"linux", "darwin", "windows"}:
        raise RuntimeError("target OS differs from the collector host")
    if any(not p.is_absolute() for p in args.extra_path):
        raise RuntimeError("extra paths must be absolute")
    service, processes, paths = windows_checks() if system == "windows" else unix_checks(system)
    print(json.dumps(evidence(target, datetime.now(timezone.utc).isoformat(), service, processes, paths + args.extra_path)))


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, ValueError, KeyError, subprocess.SubprocessError) as exc:
        print(f"verification unavailable: {exc}", file=sys.stderr)
        sys.exit(1)
