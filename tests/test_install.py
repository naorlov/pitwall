import hashlib
import io
import os
import platform
import subprocess
import tarfile
from pathlib import Path

import pytest

from pitwall_binary import REPO

# Stands in for the binary: it notes each run's arguments, so a test sees what install.sh asked of it.
FAKE_PITWALL = """#!/bin/sh
printf '%s\\n' "$*" >> "$HOME/pitwall-calls"
"""

TARGETS = [("linux", "amd64"), ("linux", "arm64"), ("darwin", "amd64"), ("darwin", "arm64")]


def this_platform() -> tuple[str, str]:
    arch = {"x86_64": "amd64", "aarch64": "arm64", "arm64": "arm64"}[platform.machine()]
    return platform.system().lower(), arch


def tarball(files: dict[str, str]) -> bytes:
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode="w:gz") as archive:
        for name, text in files.items():
            data = text.encode()
            info = tarfile.TarInfo(name)
            info.size, info.mode = len(data), 0o755 if name.startswith(("build/", "bin/")) else 0o644
            archive.addfile(info, io.BytesIO(data))
    return out.getvalue()


def publish(releases: Path, version: str, latest: bool = True, files: dict[str, str] | None = None) -> None:
    """Lays out a release under releases as GitHub serves them: download/v<version>/<asset>, and the
    latest's checksums.txt also at latest/download/."""
    files = files or {"build/pitwall": FAKE_PITWALL, "build/garage": "#!/bin/sh\n", "bin/pitwall-inbox-wait": "#!/bin/sh\n", "instructions.md": f"v{version}\n"}
    folder = releases / "download" / f"v{version}"
    folder.mkdir(parents=True)
    sums = []
    for os_name, arch in TARGETS:
        name = f"pitwall_{version}_{os_name}_{arch}.tar.gz"
        data = tarball(files)
        (folder / name).write_bytes(data)
        sums.append(f"{hashlib.sha256(data).hexdigest()}  {name}")
    (folder / "checksums.txt").write_text("\n".join(sums) + "\n")
    if latest:
        (releases / "latest" / "download").mkdir(parents=True, exist_ok=True)
        (releases / "latest" / "download" / "checksums.txt").write_text((folder / "checksums.txt").read_text())


def run_install(home: Path, releases: Path, *args: str, **env: str) -> subprocess.CompletedProcess:
    environment = {
        "HOME": str(home), "PATH": f"{home / 'bin'}:/usr/bin:/bin", "PITWALL_RELEASES_URL": f"file://{releases}", **env,
    }
    (home / "bin").mkdir(parents=True, exist_ok=True)
    return subprocess.run(["sh", str(REPO / "install.sh"), *args], env=environment, capture_output=True, text=True)


def calls(home: Path) -> list[str]:
    path = home / "pitwall-calls"
    return path.read_text().splitlines() if path.exists() else []


def test_install_unpacks_the_latest_release_links_it_and_runs_setup(tmp_path):
    releases, home = tmp_path / "releases", tmp_path / "home"
    publish(releases, "0.4.27", latest=False)
    publish(releases, "0.4.28")
    installed = run_install(home, releases)
    assert installed.returncode == 0, installed.stderr
    os_name, arch = this_platform()
    assert f"Downloading pitwall 0.4.28 for {os_name}/{arch}." in installed.stdout
    install = home / ".local" / "share" / "pitwall"
    assert (install / "instructions.md").read_text() == "v0.4.28\n"
    assert (home / ".claude" / "bin" / "pitwall").resolve() == (install / "build" / "pitwall").resolve()
    assert (home / "bin" / "pitwall").resolve() == (install / "build" / "pitwall").resolve()
    assert (home / "bin" / "garage").resolve() == (install / "build" / "garage").resolve()
    assert calls(home) == ["setup"]


def test_install_replaces_a_release_install_with_the_new_release(tmp_path):
    releases, home = tmp_path / "releases", tmp_path / "home"
    publish(releases, "0.4.27", latest=False, files={"build/pitwall": FAKE_PITWALL, "bin/pitwall-inbox-wait": "", "instructions.md": "old\n", "pi/gone.ts": ""})
    assert run_install(home, releases, PITWALL_VERSION="0.4.27").returncode == 0
    publish(releases, "0.4.28")
    updated = run_install(home, releases)
    assert updated.returncode == 0, updated.stderr
    install = home / ".local" / "share" / "pitwall"
    assert (install / "instructions.md").read_text() == "v0.4.28\n"
    assert not (install / "pi").exists()
    assert sorted(path.name for path in install.parent.iterdir()) == ["pitwall"]
    assert calls(home) == ["setup", "setup"]


def test_install_takes_a_version(tmp_path):
    releases, home = tmp_path / "releases", tmp_path / "home"
    publish(releases, "0.4.27", latest=False)
    publish(releases, "0.4.28")
    assert run_install(home, releases, PITWALL_VERSION="v0.4.27").returncode == 0
    assert (home / ".local" / "share" / "pitwall" / "instructions.md").read_text() == "v0.4.27\n"


def test_install_refuses_a_download_that_doesnt_match_its_checksum(tmp_path):
    releases, home = tmp_path / "releases", tmp_path / "home"
    publish(releases, "0.4.28")
    os_name, arch = this_platform()
    (releases / "download" / "v0.4.28" / f"pitwall_0.4.28_{os_name}_{arch}.tar.gz").write_bytes(tarball({"build/pitwall": "evil"}))
    installed = run_install(home, releases)
    assert installed.returncode != 0
    assert "doesn't match the release's checksums.txt" in installed.stderr
    assert not (home / ".local" / "share" / "pitwall").exists()
    assert calls(home) == []


@pytest.mark.parametrize("layout", ["foreign", "source tree"])
def test_install_leaves_a_folder_that_isnt_a_release(tmp_path, layout):
    releases, home = tmp_path / "releases", tmp_path / "home"
    publish(releases, "0.4.28")
    install = home / ".local" / "share" / "pitwall"
    install.mkdir(parents=True)
    (install / ("notes.txt" if layout == "foreign" else "go.mod")).write_text("mine\n")
    if layout == "source tree":
        (install / "build").mkdir()
        (install / "build" / "pitwall").write_text(FAKE_PITWALL)
        (install / "build" / "pitwall").chmod(0o755)
    installed = run_install(home, releases)
    assert installed.returncode != 0
    assert "aren't a pitwall release's" in installed.stderr
    assert sorted(path.name for path in install.iterdir()) == (["notes.txt"] if layout == "foreign" else ["build", "go.mod"])


def fake_tool(home: Path, name: str, script: str) -> None:
    (home / "bin").mkdir(parents=True, exist_ok=True)
    tool = home / "bin" / name
    tool.write_text(f"#!/bin/sh\nprintf '%s\\n' \"{name} $*\" >> \"$HOME/tool-calls\"\n{script}")
    tool.chmod(0o755)


@pytest.mark.parametrize("git_dir", ["folder", "file"])
def test_install_updates_a_clone_from_source(tmp_path, git_dir):
    releases, home = tmp_path / "releases", tmp_path / "home"
    clone = tmp_path / "clone"
    clone.mkdir()
    # A worktree's .git is a file.
    (clone / ".git").mkdir() if git_dir == "folder" else (clone / ".git").write_text("gitdir: elsewhere\n")
    (clone / "bin").mkdir()
    (clone / "bin" / "pitwall-inbox-wait").write_text("#!/bin/sh\n")
    fake_tool(home, "git", "")
    fake_tool(home, "go", f"mkdir -p build && cat > build/pitwall <<'EOF'\n{FAKE_PITWALL}EOF\nchmod +x build/pitwall\n")
    installed = run_install(home, releases, PITWALL_CLONE_DIR=str(clone))
    assert installed.returncode == 0, installed.stderr
    assert (home / "tool-calls").read_text().splitlines() == [f"git -C {clone} pull -q --ff-only", "go build -o build/pitwall ./cmd/pitwall", "go build -o build/garage ./cmd/garage"]
    assert (home / ".claude" / "bin" / "pitwall").resolve() == (clone / "build" / "pitwall").resolve()
    assert calls(home) == ["setup"]


def test_install_from_source_clones_the_repo_when_asked(tmp_path):
    home = tmp_path / "home"
    fake_tool(home, "git", 'mkdir -p "$4/bin" && : > "$4/bin/pitwall-inbox-wait"\n')
    fake_tool(home, "go", f"mkdir -p build && cat > build/pitwall <<'EOF'\n{FAKE_PITWALL}EOF\nchmod +x build/pitwall\n")
    installed = run_install(home, tmp_path / "releases", "--source")
    assert installed.returncode == 0, installed.stderr
    install = home / ".local" / "share" / "pitwall"
    assert (home / "tool-calls").read_text().splitlines()[0] == f"git clone -q https://github.com/naorlov/pitwall {install}"
    assert calls(home) == ["setup"]


def test_uninstall_runs_the_installed_pitwalls_uninstall_with_the_flags_given(tmp_path):
    releases, home = tmp_path / "releases", tmp_path / "home"
    publish(releases, "0.4.28")
    assert run_install(home, releases).returncode == 0
    uninstalled = run_install(home, releases, "--uninstall", "--dry-run")
    assert uninstalled.returncode == 0, uninstalled.stderr
    assert calls(home) == ["setup", "uninstall --dry-run"]


def test_uninstall_without_pitwall_runs_the_latest_releases(tmp_path):
    releases, home = tmp_path / "releases", tmp_path / "home"
    publish(releases, "0.4.28")
    uninstalled = run_install(home, releases, "--uninstall")
    assert uninstalled.returncode == 0, uninstalled.stderr
    assert calls(home) == ["uninstall"]
    assert not (home / ".local" / "share" / "pitwall").exists()
