#!/usr/bin/env python3
"""Run versioned AI client compatibility tests inside a dedicated VM."""

import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time
from urllib.parse import quote, urlparse
from urllib.request import Request, urlopen


ROOT = Path(__file__).resolve().parents[1]
REGISTRY = "https://registry.npmjs.org"
NPM_PACKAGES = {
    "claude-code": "@anthropic-ai/claude-code", "codex": "@openai/codex", "openclaw": "openclaw",
    "kilocode": "@kilocode/cli", "deepseek-harness": "@deepseek-ai/dsh",
    "qoder": "@qoder-ai/qodercli", "qoder-cn": "@qodercn-ai/qoderclicn",
    "workbuddy": "@tencent-ai/codebuddy-code", "cline": "cline",
}
NPM_BIN_NAMES = {
    "claude-code": ("claude",), "kilocode": ("kilo", "kilocode"), "deepseek-harness": ("dsh",),
    "qoder": ("qoder", "qodercli"), "qoder-cn": ("qodercn", "qoderclicn"),
    "cline": ("cline",),
    "workbuddy": ("codebuddy", "cbc"),
}
PRODUCTS = (*NPM_PACKAGES, "hermes")
HERMES_RELEASES = "https://api.github.com/repos/NousResearch/hermes-agent/releases"
VERSION = re.compile(r"\d+\.\d+\.\d+(?:-[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?\Z")
CODEX_NPM_VARIANT = re.compile(r"-(?:linux|darwin|win32)-(?:x64|arm64)\Z")
CLAUDE_CASES = ("TestClaudeCodeObserveRoundTrip", "TestClaudeCodeBlockPreToolUse")
CLIENT_CASES = ("TestClientObserveRoundTrip", "TestClientBlockPreToolUse")
INSTALL_CASES = ("TestClientIntegrationInstall",)


def npm_metadata(package, version=None):
    suffix = "/" + quote(version) if version else ""
    request = Request(f"{REGISTRY}/{quote(package, safe='@')}{suffix}")
    if not version:
        request.add_header("Accept", "application/vnd.npm.install-v1+json")
    with urlopen(request, timeout=30) as response:
        return json.load(response)


def hermes_versions(all_versions):
    if not all_versions:
        with urlopen(HERMES_RELEASES + "/latest", timeout=30) as response:
            return [json.load(response)["tag_name"].removeprefix("v")]
    versions = []
    page = 1
    while True:
        with urlopen(f"{HERMES_RELEASES}?per_page=100&page={page}", timeout=30) as response:
            releases = json.load(response)
        versions.extend(release["tag_name"].removeprefix("v") for release in releases if not release["draft"])
        if len(releases) < 100:
            return versions
        page += 1


def version_key(version):
    core, _, prerelease = version.partition("-")
    parts = tuple((0, int(part)) if part.isdigit() else (1, part)
                  for part in prerelease.split("."))
    return tuple(map(int, core.split("."))), not prerelease, parts


def exact_version(value):
    if not VERSION.fullmatch(value):
        raise argparse.ArgumentTypeError(f"需要精确版本号，实际为 {value!r}")
    return value


def selected_versions(args):
    if args.versions_file:
        data = args.versions_file.read_bytes()
        encoding = "utf-16" if data.startswith((b"\xff\xfe", b"\xfe\xff")) else "utf-8-sig"
        versions = {exact_version(line.strip()) for line in data.decode(encoding).splitlines() if line.strip()}
        return sorted(versions, key=version_key)
    if args.version:
        return sorted(set(args.version), key=version_key)
    discover_all = args.all or args.start or args.end
    if args.product == "hermes":
        released = hermes_versions(discover_all)
    elif not discover_all:
        return [exact_version(npm_metadata(NPM_PACKAGES[args.product], "latest")["version"])]
    else:
        packages = npm_metadata(NPM_PACKAGES[args.product])["versions"]
        # Codex publishes platform-specific npm aliases in the main registry namespace.
        # An alias is a dependency of its release launcher, not an independent release.
        released = (version for version, metadata in packages.items() if args.product != "codex" or not (
            metadata.get("os") or metadata.get("cpu") or CODEX_NPM_VARIANT.search(version)
        ))
    return sorted((version for version in released if VERSION.fullmatch(version)
                   and (args.include_prerelease or "-" not in version)
                   and (not args.start or version_key(version) >= version_key(args.start))
                   and (not args.end or version_key(version) <= version_key(args.end))), key=version_key)


def target_platform():
    system = {"Darwin": "darwin", "Linux": "linux", "Windows": "win32"}.get(platform.system())
    arch = {"amd64": "x64", "x86_64": "x64", "arm64": "arm64", "aarch64": "arm64"}.get(
        platform.machine().lower())
    if not system or not arch:
        raise RuntimeError(f"未适配的平台: {platform.system()} {platform.machine()}")
    target = f"{system}-{arch}"
    if system == "linux" and (platform.libc_ver()[0] == "musl" or list(Path("/lib").glob("ld-musl-*.so.1"))):
        target += "-musl"
    return target


def download_native(metadata, folder, binary_name):
    dist = metadata["dist"]
    url = dist["tarball"]
    integrity = next((value[7:] for value in dist.get("integrity", "").split()
                      if value.startswith("sha512-")), None)
    location = urlparse(url)
    if location.scheme != "https" or location.netloc != "registry.npmjs.org" or not integrity:
        raise RuntimeError("官方平台包缺少可信下载地址或 SHA-512 摘要")
    digest = hashlib.sha512()
    archive = folder / "claude.tgz"
    with urlopen(url, timeout=45) as response, archive.open("wb") as output:
        while chunk := response.read(1024 * 1024):
            digest.update(chunk)
            output.write(chunk)
    if base64.b64encode(digest.digest()).decode("ascii") != integrity:
        raise RuntimeError("官方平台包 SHA-512 校验失败")
    binary = folder / binary_name
    with tarfile.open(archive, "r:gz") as package:
        matches = [item for item in package if item.isfile() and Path(item.name).name == binary_name]
        if len(matches) != 1:
            raise RuntimeError(f"官方平台包应包含一个 {binary_name}，找到 {len(matches)} 个")
        with package.extractfile(matches[0]) as source, binary.open("wb") as output:
            shutil.copyfileobj(source, output)
    binary.chmod(0o755)
    archive.unlink()
    return binary, {"source": url, "integrity": "sha512-" + integrity}


def install_npm(package_name, executable_names, version, folder, log, extra_packages=()):
    npm = shutil.which("npm.cmd" if os.name == "nt" else "npm")
    if not npm or not shutil.which("node"):
        raise RuntimeError("安装此官方 npm 包需要 Node.js 和 npm")
    # 通过 cwd 隔离安装目录，并使用独立的空 npmrc 和用完即删的包缓存。
    (folder / "user.npmrc").touch()
    (folder / "global.npmrc").touch()
    (folder / "package.json").write_text('{"private":true}\n', encoding="utf-8")
    command = [npm, "install", "--no-save", "--package-lock=false", "--no-fund", "--no-audit",
               "--userconfig=user.npmrc", "--globalconfig=global.npmrc", "--cache=.npm-cache",
               "--fetch-retries=1", "--prefer-offline", f"--registry={REGISTRY}", f"{package_name}@{version}", *extra_packages]
    with log.open("w", encoding="utf-8") as output:
        process = subprocess.run(command, cwd=folder, stdout=output, stderr=subprocess.STDOUT, timeout=1200)
    if process.returncode != 0:
        raise RuntimeError(f"npm 安装退出码 {process.returncode}，详情见 {log.name}")
    package = folder / "node_modules" / package_name
    metadata = json.loads((package / "package.json").read_text(encoding="utf-8"))
    executable = metadata["bin"]
    if isinstance(executable, dict):
        executable = next((executable[name] for name in executable_names if name in executable), None)
    if not executable:
        raise RuntimeError(f"{package_name} 没有预期的 CLI 入口 {executable_names}")
    entry = (package / executable).resolve()
    if metadata["version"] != version or not entry.is_relative_to(package.resolve()) or not entry.is_file():
        raise RuntimeError(f"npm 没有安装请求版本的 {package_name} 入口")
    return entry, {"source": f"npm:{package_name}@{version}"}, folder / "node_modules" / ".bin"


def install_claude(version, target, folder, log):
    package_name = NPM_PACKAGES["claude-code"]
    metadata = npm_metadata(package_name, version)
    package = f"{package_name}-{target}"
    if package in metadata.get("optionalDependencies", {}):
        dependency = metadata["optionalDependencies"][package]
        if dependency != version:
            raise RuntimeError(f"Claude Code 平台包版本不匹配: {dependency}")
        binary_name = "claude.exe" if os.name == "nt" else "claude"
        binary, release = download_native(npm_metadata(package, dependency), folder, binary_name)
        return binary, release, folder
    return install_npm(package_name, NPM_BIN_NAMES["claude-code"], version, folder, log)


def install_hermes(version, folder, log):
    uv, git = shutil.which("uv"), shutil.which("git")
    if not uv or not git:
        raise RuntimeError("从 Hermes 官方 GitHub release 安装需要 Git 和 uv")
    tag = "v" + version
    with urlopen(HERMES_RELEASES + "/tags/" + quote(tag), timeout=30) as response:
        release = json.load(response)
    if release["draft"] or release["tag_name"] != tag:
        raise RuntimeError(f"没有找到公开的 Hermes 发行版 {tag}")
    repository = "https://github.com/NousResearch/hermes-agent.git"
    source = folder / "source"
    venv = folder / "venv"
    bin_dir = venv / ("Scripts" if os.name == "nt" else "bin")
    python = bin_dir / ("python.exe" if os.name == "nt" else "python")
    env = dict(os.environ, UV_NO_CONFIG="1", UV_NO_PROGRESS="1", GIT_TERMINAL_PROMPT="0",
               UV_PROJECT_ENVIRONMENT=str(venv))
    with log.open("w", encoding="utf-8") as output:
        clone = [git, "clone", "--quiet", "--depth", "1", "--branch", tag, repository, source]
        process = subprocess.run(clone, cwd=folder, env=env, stdout=output, stderr=subprocess.STDOUT, timeout=600)
        if process.returncode != 0:
            raise RuntimeError(f"Hermes 官方标签下载退出码 {process.returncode}，详情见 {log.name}")
        if (source / "uv.lock").is_file():
            commands = ([uv, "sync", "--frozen", "--no-default-groups", "--python", "3.14"],)
        else:
            commands = ([uv, "venv", "--python", "3.14", venv],
                        [uv, "pip", "install", "--python", python, "--editable", source])
        for command in commands:
            process = subprocess.run(command, cwd=source, env=env, stdout=output, stderr=subprocess.STDOUT, timeout=600)
            if process.returncode != 0:
                raise RuntimeError(f"Hermes 安装退出码 {process.returncode}，详情见 {log.name}")
    entry = bin_dir / ("hermes.exe" if os.name == "nt" else "hermes")
    if not entry.is_file():
        raise RuntimeError("发行版没有安装 Hermes CLI 入口")
    commit = subprocess.check_output([git, "rev-parse", "HEAD"], cwd=source, encoding="utf-8").strip()
    return entry, {"source": repository, "tag": tag, "commit": commit}, bin_dir


def install(product, version, target, folder, log):
    if product == "claude-code":
        return install_claude(version, target, folder, log)
    if product == "hermes":
        return install_hermes(version, folder, log)
    extras = ("pnpm@11.28.5",) if product == "deepseek-harness" else ()
    return install_npm(NPM_PACKAGES[product], NPM_BIN_NAMES.get(product, (product,)), version, folder, log, extras)


def git_bash_path(override):
    if os.name != "nt":
        return None
    system_git = Path(os.environ.get("ProgramFiles", "C:/Program Files")) / "Git"
    user_git = Path(os.environ.get("LOCALAPPDATA", "C:/")) / "Programs" / "Git"
    candidates = [override] if override else [root / "bin" / "bash.exe" for root in (system_git, user_git)]
    for candidate in candidates:
        if candidate.is_file():
            return candidate.resolve()
    raise RuntimeError("Windows 需要 Git for Windows；自定义位置可传 --git-bash PATH")


def build_binaries(args, folder):
    if args.agent_bin:
        return args.agent_bin.resolve(strict=True), args.test_bin.resolve(strict=True)
    suffix = ".exe" if os.name == "nt" else ""
    agent = folder / ("axivow-agent" + suffix)
    tests = folder / ("client-e2e" + suffix)
    test_package = "./test/e2e/claudecode" if args.product == "claude-code" else "./test/e2e/agentclients"
    env = dict(os.environ, CGO_ENABLED="0")
    subprocess.run(["go", "build", "-trimpath", "-o", agent, "./agent/cmd/axivow-agent"],
                   cwd=ROOT, env=env, check=True)
    subprocess.run(["go", "test", "-trimpath", "-c", "-o", tests, test_package],
                   cwd=ROOT, env=env, check=True)
    return agent, tests


def file_sha256(path):
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        while chunk := handle.read(1024 * 1024):
            digest.update(chunk)
    return digest.hexdigest()


def version_test_cases(product, version, target):
    core = version_key(version)[0]
    if product in {"qoder", "qoder-cn"}:
        return INSTALL_CASES, "integration_install"
    if product == "claude-code":
        cases = CLAUDE_CASES
        if core >= (2, 1, 287):
            cases += ("TestClaudeCodeManagedHooks",)
        if core >= (2, 1, 309) and not target.startswith("win32-"):
            cases += ("TestClaudeCodeWorktreeCompatibility", "TestClaudeCodeLifecycleHooks")
        if core >= (2, 1, 332) and not target.startswith("win32-"):
            cases += ("TestClaudeCodeSkillShellHook", "TestClaudeCodeGapEvents")
        if core >= (2, 1, 337) and not target.startswith("win32-"):
            # TeammateIdle 只在交互式 agent teams 中派发，用例需要 tmux。
            cases += ("TestClaudeCodeTeammateIdle",)
        return cases, "real_client"
    if product == "hermes" and core >= (0, 22, 5):
        return CLIENT_CASES + ("TestHermesShellRegistry",), "real_client"
    if product == "codex" and core >= (0, 174, 0):
        return CLIENT_CASES + ("TestCodexLifecycleHooks",), "real_client"
    if product == "openclaw" and core >= (2026, 12, 5) and not target.startswith("win32-"):
        return CLIENT_CASES + ("TestOpenClawLifecycleHooks", "TestOpenClawGatewayLifecycle"), "real_client"
    if product == "kilocode" and core >= (7, 8, 40):
        return CLIENT_CASES + ("TestKiloLifecycleHooks",), "real_client"
    if product == "cline" and core >= (3, 0, 76):
        return CLIENT_CASES + ("TestClineCLIHooks",), "real_client"
    return CLIENT_CASES, "real_client"


def test_version(product, version, target, output, agent, tests, git_bash):
    cases, scope = version_test_cases(product, version, target)
    result = {"product": product, "version": version, "platform": target, "status": "install_failed",
              "scope": scope, "cases": {name: "not_run" for name in cases}}
    started = time.monotonic()
    with tempfile.TemporaryDirectory(prefix=f"{product}-matrix-") as directory:
        folder = Path(directory)
        try:
            log_suffix = "install" if product == "hermes" else "npm"
            binary, release, bin_dir = install(product, version, target, folder, output / f"{version}.{log_suffix}.log")
            result.update(release, binary_sha256=file_sha256(binary), status="test_failed")
            env = dict(os.environ, AXIVOW_TEST_AGENT_BIN=str(agent), AXIVOW_TEST_HOOK_EVIDENCE="1")
            if "TestClaudeCodeSkillShellHook" in cases:
                env["AXIVOW_TEST_CLAUDE_SKILL_AUDIT"] = "1"
            if product == "kilocode":
                env["AXIVOW_TEST_KILO_HELPER"] = "1"
            env["PATH"] = os.pathsep.join((str(bin_dir), os.environ.get("PATH", "")))
            if product == "claude-code":
                env.update(AXIVOW_TEST_CLAUDE_BIN=str(binary), AXIVOW_TEST_CLAUDE_VERSION=version)
            else:
                env.update(AXIVOW_TEST_PRODUCT=product, AXIVOW_TEST_CLIENT_BIN=str(binary),
                           AXIVOW_TEST_CLIENT_VERSION=version)
            if git_bash:
                env["AXIVOW_TEST_GIT_BASH"] = str(git_bash)
            log = output / f"{version}.test.log"
            with log.open("w", encoding="utf-8") as handle:
                run = subprocess.run([tests, "-test.v", "-test.timeout=8m", "-test.run=^(" + "|".join(cases) + ")$"], cwd=folder, env=env,
                                     stdout=handle, stderr=subprocess.STDOUT, timeout=495)
            test_output = log.read_text(encoding="utf-8", errors="replace")
            result["hook_evidence"] = [
                json.loads(record) for record in re.findall(r"AXIVOW_HOOK_EVIDENCE (\{[^\n]*\})", test_output)
            ]
            for status, case in re.findall(r"^--- (PASS|FAIL|SKIP): (\w+) \(", test_output, re.M):
                if case in result["cases"]:
                    result["cases"][case] = status.lower()
            if run.returncode == 0 and all(status == "pass" for status in result["cases"].values()):
                result["status"] = "passed"
            else:
                result["error"] = f"测试退出码 {run.returncode}，详情见 {log.name}"
        except (OSError, ValueError, KeyError, RuntimeError, subprocess.SubprocessError, tarfile.TarError) as error:
            result["error"] = str(error)
    result["seconds"] = round(time.monotonic() - started, 2)
    return result


def write_json(path, content):
    temporary = path.with_suffix(".tmp")
    temporary.write_text(json.dumps(content, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    temporary.replace(path)


def run_matrix(args, versions, target):
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    bash = git_bash_path(args.git_bash) if args.product == "claude-code" else None
    with tempfile.TemporaryDirectory(prefix="axivow-client-build-") as directory:
        agent, tests = build_binaries(args, Path(directory))
        build = {"agent_sha256": file_sha256(agent), "test_sha256": file_sha256(tests)}
        pending = []
        for version in versions:
            path = output / f"{version}.json"
            result = json.loads(path.read_text(encoding="utf-8")) if args.resume and path.is_file() else {}
            stored_product = result.get("product", "claude-code")
            cases, _ = version_test_cases(args.product, version, target)
            if (result.get("status") != "passed" or stored_product != args.product
                    or result.get("platform") != target or result.get("build") != build
                    or set(result.get("cases", {})) != set(cases)):
                pending.append(version)
                write_json(path, {"product": args.product, "version": version, "platform": target,
                                  "build": build, "status": "pending"})
        for version in pending:
            print(f"[{target}] {version} 开始", flush=True)
            result = test_version(args.product, version, target, output, agent, tests, bash)
            result["build"] = build
            write_json(output / f"{version}.json", result)
            print(f"[{target}] {version} {result['status']} {result.get('error', '')}", flush=True)

    results = [json.loads((output / f"{version}.json").read_text(encoding="utf-8")) for version in versions]
    passed = sum(result["status"] == "passed" for result in results)
    write_json(output / "summary.json", {"product": args.product, "platform": target, "passed": passed,
                                         "total": len(results), "results": results})
    print(f"[{target}] {passed}/{len(results)} 通过，报告 {output / 'summary.json'}")
    return 0 if passed == len(results) else 1


def run_product(args):
    try:
        versions = selected_versions(args)
        if not versions:
            raise RuntimeError(f"没有符合条件的 {args.product} 版本")
        if args.list:
            print("\n".join(versions))
            return 0
        target = target_platform()
        if not args.output:
            args.output = ROOT / "out" / f"{args.product}-matrix" / target
        return run_matrix(args, versions, target)
    except (OSError, ValueError, KeyError, RuntimeError, argparse.ArgumentTypeError,
            subprocess.SubprocessError) as error:
        print(f"{args.product} 版本矩阵无法启动：{error}", file=sys.stderr)
        return 2


def main(fixed_product=None):
    global REGISTRY
    parser = argparse.ArgumentParser(description=__doc__)
    if not fixed_product:
        parser.add_argument("--product", required=True, choices=(*PRODUCTS, "all"))
    selection = parser.add_mutually_exclusive_group()
    selection.add_argument("--version", action="append", type=exact_version, help="可重复指定精确版本；默认跑 latest")
    selection.add_argument("--versions-file", type=Path, help="读取 --list 保存的精确版本清单")
    selection.add_argument("--all", action="store_true", help="遍历官方来源仍列出的所有正式版本")
    parser.add_argument("--from", dest="start", type=exact_version, help="起始版本（含）")
    parser.add_argument("--to", dest="end", type=exact_version, help="结束版本（含）")
    parser.add_argument("--include-prerelease", action="store_true", help="遍历时也包含预发布版本")
    parser.add_argument("--list", action="store_true", help="只列出版本，不安装或运行")
    parser.add_argument("--resume", action="store_true", help="跳过同一平台、同一构建已通过的版本")
    parser.add_argument("--output", type=Path, help="报告目录；默认 out/<产品>-matrix/<平台>")
    parser.add_argument("--agent-bin", type=Path, help="VM 中预构建的 axivow-agent")
    parser.add_argument("--test-bin", type=Path, help="VM 中预构建的产品 e2e 测试二进制")
    parser.add_argument("--git-bash", type=Path, help="Windows 上自定义 Git Bash 路径")
    parser.add_argument("--registry", default=REGISTRY,
                        help="npm 注册源（默认官方源；网络受限时可改用镜像源）")
    args = parser.parse_args()
    if fixed_product:
        args.product = fixed_product
    REGISTRY = args.registry.rstrip("/")
    if (args.version or args.versions_file) and (args.start or args.end):
        parser.error("精确版本清单不能与 --from 或 --to 一起使用")
    if bool(args.agent_bin) != bool(args.test_bin):
        parser.error("--agent-bin 和 --test-bin 必须同时提供")
    if args.product != "all":
        return run_product(args)
    if args.version or args.versions_file or args.start or args.end or args.list or args.test_bin:
        parser.error("--product all 按各产品最新或全部版本运行。精确版本、列表和预构建用例请按单产品使用。")
    result = 0
    for product in PRODUCTS:
        base_args = vars(args) | {"product": product}
        if args.output:
            base_args["output"] = args.output / product
        result = max(result, run_product(argparse.Namespace(**base_args)))
    return result


if __name__ == "__main__":
    sys.exit(main())
