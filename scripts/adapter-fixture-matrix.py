#!/usr/bin/env python3
"""Replay all shipped adapter fixtures against a real Axivow binary in a test VM."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile


ROOT = Path(__file__).resolve().parents[1]
FIXTURES = ROOT / "test" / "vm" / "envelopes"


def put_json(path, content):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(content, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def seed_state(product, home, state):
    if product == "cursor":
        put_json(home / ".axivow" / "cursor-integration.json", {
            "product": product, "adapter_version": "0.1.0", "product_version": "3.2.16",
            "enabled": True, "scope": "user", "installed_at": "2026-11-05T00:00:00Z",
        })
        return {"cursor": {"enabled": True}}
    if product != "deepseek-harness":
        return {}
    harness = home / ".dsh"
    profile = "web"
    profile_dir = harness / "profiles" / profile
    bundle_name = "@axivow/dsh-security"
    bundle = profile_dir / "node_modules" / bundle_name
    put_json(profile_dir / "package.json", {"name": profile, "dsh": {"profile": {"bundles": [bundle_name]}}})
    put_json(bundle / "package.json", {"name": bundle_name, "version": "0.2.0"})
    put_json(bundle / "bridge.json", {"bundleName": bundle_name, "profile": profile})
    for file in ("index.js", "session.js", "inventory.js", "control.js"):
        (bundle / file).write_text("export {};\n", encoding="utf-8")
    key = hashlib.sha256(f"{product}\0{harness}\0{profile}".encode()).hexdigest()[:12]
    put_json(state / f"{product}-{key}.json", {
        "product": product, "adapter_version": "0.1.0", "bundle_name": bundle_name, "bundle_version": "0.2.0",
        "bundle_dir": str(bundle), "harness_home": str(harness), "profile": profile,
        "profile_dir": str(profile_dir), "mode": "bundle", "installed_at": "2026-11-05T00:00:00Z",
    })
    return {"deepseek_harness": {"enabled": True, "home": str(harness), "profile": profile}}


def replay(case, agent, fixtures, folder):
    product = case["product"]
    home, state = folder / "home", folder / "state"
    home.mkdir(parents=True)
    state.mkdir()
    config, spool = folder / "agent.yaml", state / "events.jsonl"
    put_json(config, {
        "backend": {"offline": True},
        "state": {"identity_dir": str(state / "identity"), "policy_cache_file": str(state / "policy.json"),
                  "event_spool_file": str(spool)},
        "integrations": seed_state(product, home, state),
    })
    env = {name: value for name, value in os.environ.items() if name.upper() in
           {"PATH", "SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "TEMP", "TMP", "TMPDIR"}}
    env.update(HOME=str(home), USERPROFILE=str(home), APPDATA=str(home / "AppData"),
               LOCALAPPDATA=str(home / "LocalAppData"))
    run = subprocess.run([agent, "hook", "--agent", product, "--event", case["event"], "--config", config,
                          "--no-helper"], cwd=home, env=env, input=(fixtures / case["file"]).read_bytes(),
                         capture_output=True, timeout=20)
    records = []
    if spool.is_file():
        records = [json.loads(line) for line in spool.read_text(encoding="utf-8").splitlines() if line.strip()]
    matches = [event for event in records if event.get("agent_product") == product
               and event.get("native_event_name") == case["event"] and event.get("session_id") == case["session"]]
    stdout = run.stdout.decode("utf-8", errors="replace").strip()
    decision = json.loads(stdout) if stdout else {}
    no_deny = not decision or decision.get("decision") == "allow" or decision.get("action") == "allow"
    passed = run.returncode == 0 and bool(matches) and no_deny
    return dict(case, scope="adapter_fixture", status="passed" if passed else "failed", exit_code=run.returncode,
                matched_events=len(matches), stdout=stdout, stderr=run.stderr.decode("utf-8", errors="replace"))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--agent-bin", type=Path, help="use a prebuilt Agent from this VM")
    parser.add_argument("--fixtures", type=Path, default=FIXTURES)
    parser.add_argument("--output", type=Path, default=ROOT / "out" / "adapter-fixtures.json")
    args = parser.parse_args()
    fixtures = args.fixtures.resolve()
    cases = json.loads((fixtures / "matrix.json").read_text(encoding="utf-8"))
    results = []
    with tempfile.TemporaryDirectory(prefix="axivow-fixtures-") as directory:
        temp = Path(directory)
        agent = args.agent_bin.resolve(strict=True) if args.agent_bin else temp / ("axivow-agent.exe" if os.name == "nt" else "axivow-agent")
        if not args.agent_bin:
            subprocess.run(["go", "build", "-trimpath", "-o", agent, "./agent/cmd/axivow-agent"],
                           cwd=ROOT, env=dict(os.environ, CGO_ENABLED="0"), check=True)
        for case in cases:
            try:
                result = replay(case, agent, fixtures, temp / case["product"])
            except (OSError, ValueError, subprocess.SubprocessError) as error:
                result = dict(case, scope="adapter_fixture", status="failed", error=str(error))
            results.append(result)
            print(f"{case['product']}: {result['status']}", flush=True)
    passed = sum(result["status"] == "passed" for result in results)
    put_json(args.output, {"scope": "adapter_fixture", "passed": passed, "total": len(results), "results": results})
    return 0 if passed == len(results) else 1


if __name__ == "__main__":
    raise SystemExit(main())
