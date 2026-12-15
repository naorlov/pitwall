"""
Runs the viewer inside tmux, sends it keys and the mouse reports a terminal sends, and reads
the screen back, for what only a real terminal shows; the rest of the viewer is tested in Go, in
internal/ui. Needs tmux. Run: uv run --no-project --with pytest --with pytest-xdist pytest tests -n auto
"""

from __future__ import annotations

import fcntl
import json
import os
import pty
import re
import shlex
import select
import shutil
import signal
import struct
import subprocess
import termios
import time
import uuid
from pathlib import Path

import pytest

from pitwall_binary import REPO, pitwall_binary

SESSION = "test"
WIDTH, HEIGHT = 60, 17

WHEEL_UP, WHEEL_DOWN = "\x1b[<64;10;5M", "\x1b[<65;10;5M"
CLICK = "\x1b[<0;10;5M\x1b[<0;10;5m"
# On the rule under the tabs, where a click selects nothing.
CLICK_ON_DIVIDER = "\x1b[<0;10;2M\x1b[<0;10;2m"
DRAG = "\x1b[<32;11;5M\x1b[<32;12;6M"


class Pane:
    def __init__(self, home: Path, session: str = SESSION, extra_env: str = "REX_BLOCK=", viewer: Path | None = None) -> None:
        self.socket = f"pitwall-test-{uuid.uuid4().hex[:8]}"
        # Commands in the test's $HOME/bin, such as a fake osascript, come before the real ones.
        # PITWALL_NOTIFY=off keeps the tests' questions and plans from reaching the real notification centre.
        program = shlex.quote(str(viewer or pitwall_binary()))
        command = f"env -u XDG_STATE_HOME HOME={shlex.quote(str(home))} XDG_RUNTIME_DIR={shlex.quote(str(home / 'run'))} PATH={shlex.quote(str(home / 'bin'))}:\"$PATH\" TERM=xterm-256color PITWALL_NOTIFY=off {extra_env} {program} {session}"
        self.tmux("new-session", "-d", "-x", str(WIDTH), "-y", str(HEIGHT), command)
        self.wait_for(lambda text: re.search(r"\d+[smhd] ago", text) is not None)

    def tmux(self, *args: str) -> str:
        return subprocess.run(
            ["tmux", "-L", self.socket, "-f", "/dev/null", *args], capture_output=True, text=True, check=True
        ).stdout

    def rows(self) -> list[str]:
        # curses sometimes moves the cursor with a tab, which the capture keeps as one.
        # The changes view glues counts together with no-break spaces, which read as spaces here.
        return self.tmux("capture-pane", "-p").expandtabs().replace("\u00a0", " ").rstrip("\n").split("\n")

    def text(self) -> str:
        return "\n".join(self.rows())

    def wait_for(self, condition, seconds: float = 5) -> str:
        deadline = time.time() + seconds
        while time.time() < deadline:
            if condition(self.text()):
                return self.text()
            time.sleep(0.1)
        raise AssertionError(f"screen never matched:\n{self.text()}")

    def type(self, text: str) -> None:
        before = self.text()
        self.tmux("send-keys", "-l", text)
        self.settle(before)

    def press(self, *keys: str) -> None:
        before = self.text()
        self.tmux("send-keys", *keys)
        self.settle(before)

    def settle(self, before: str) -> None:
        """Waits for keys just sent to show: until the screen differs from before and holds still for one
        capture, or 0.4 s for keys that change nothing on it."""
        deadline = time.time() + 0.4
        last = before
        while time.time() < deadline:
            time.sleep(0.03)
            now = self.text()
            if now != before and now == last:
                return
            last = now

    def input_line(self) -> str:
        """The first row of the draft in the input box, its sides left out; the glyph alone while the
        box shows its placeholder."""
        row = next(row for row in reversed([row.strip().strip("│").strip() for row in self.rows()]) if row.startswith("❯"))
        return "❯" if row == "❯ request · / command · @N a line" else row

    def cursor_shown(self) -> bool:
        return self.tmux("display-message", "-p", "#{cursor_flag}").strip() == "1"

    def cursor(self) -> tuple[int, int]:
        x, y = self.tmux("display-message", "-p", "#{cursor_x} #{cursor_y}").split()
        return int(x), int(y)

    def text_with_styles(self) -> str:
        return self.tmux("capture-pane", "-p", "-e")

    def title(self) -> str:
        return self.tmux("display-message", "-p", "#{pane_title}").strip()

    def close(self) -> None:
        subprocess.run(["tmux", "-L", self.socket, "kill-server"], capture_output=True)


@pytest.fixture(scope="session", autouse=True)
def pitwall_binary_built() -> None:
    """Built before any test writes a status, so the build's time doesn't age it: "0s ago" stays so."""
    pitwall_binary()


@pytest.fixture
def home(tmp_path: Path) -> Path:
    (tmp_path / ".local" / "state" / "pitwall").mkdir(parents=True)
    (tmp_path / ".claude").mkdir()
    return tmp_path


def status_file(home: Path) -> Path:
    return home / ".local" / "state" / "pitwall" / f"{SESSION}.md"


def write_steps(home: Path, count: int, waiting: str = "") -> None:
    waiting_section = f"# Waiting on you\n- {waiting}\n\n" if waiting else ""
    steps = "\n".join(f"- [ ] Step {n}" for n in range(1, count + 1))
    status_file(home).write_text(f"# Goal\nTest\n\n{waiting_section}# Steps\n- [>] Step 0\n{steps}\n")


@pytest.fixture
def pane(home: Path):
    write_steps(home, 30)
    opened = Pane(home)
    yield opened
    opened.close()


def last_step(pane: Pane) -> int:
    """The highest step on screen: rows pinned at the top don't move it."""
    return max(int(row.split("Step ")[1].split()[0]) for row in pane.rows() if "Step " in row)


def test_wheel_down_and_up_scroll_three_rows(pane: Pane) -> None:
    top = last_step(pane)
    pane.type(WHEEL_DOWN)
    assert "Status" in pane.rows()[0] and pane.rows()[2].startswith("↑")
    bottom = last_step(pane)
    pane.type(WHEEL_DOWN)
    assert last_step(pane) == bottom + 3
    pane.type(WHEEL_UP)
    assert last_step(pane) == bottom
    pane.type(WHEEL_UP)
    assert last_step(pane) == top
    assert not pane.rows()[0].startswith("↑")


def without_ticking_times(text: str) -> str:
    """The screen less the status's age by the tabs and the current step's time in the margin, which tick on while a test acts."""
    return re.sub(r" \d+s$", "", re.sub(r"\d+[smhd] ago", "ago", text), flags=re.MULTILINE)


def test_clicks_and_drags_neither_scroll_nor_type(pane: Pane) -> None:
    before = pane.text()
    pane.type(CLICK_ON_DIVIDER + DRAG)
    assert without_ticking_times(pane.text()) == without_ticking_times(before)
    assert pane.input_line() == "❯"


def test_the_pane_takes_the_sessions_title_and_a_rename_overrides_it(pane: Pane, home: Path) -> None:
    transcript = home / ".claude" / "projects" / "-some-project" / f"{SESSION}.jsonl"
    transcript.parent.mkdir(parents=True)
    transcript.write_text('{"type":"ai-title","aiTitle":"Generated title","sessionId":"test"}\n')
    pane.wait_for(lambda _: pane.title() == "Generated title")
    with transcript.open("a") as file:
        file.write('{"type":"custom-title","customTitle":"Renamed","sessionId":"test"}\n')
        file.write('{"type":"ai-title","aiTitle":"Newer generated title","sessionId":"test"}\n')
    pane.wait_for(lambda _: pane.title() == "Renamed")


def test_the_cursor_moves_back_onto_an_earlier_row_of_a_wrapped_line(pane: Pane) -> None:
    pane.type("a" * (WIDTH + 10))
    first_row = next(y for y, row in enumerate(pane.rows()) if row.startswith("│ ❯"))
    pane.press(*["Left"] * 25)
    assert pane.cursor() == (len("│ ❯ ") + WIDTH + 10 - 25, first_row)


def fake_command(home: Path, name: str, script: str) -> None:
    command = home / "bin" / name
    command.parent.mkdir(exist_ok=True)
    command.write_text(f"#!/bin/sh\n{script}\n")
    command.chmod(0o755)


# What a pane needs to read the fake clipboard on Linux, where wl-paste reads it only under Wayland.
CLIPBOARD_ENV = "REX_BLOCK= WAYLAND_DISPLAY=wayland-0"


def fake_clipboard(home: Path, image: bytes | None) -> None:
    """A clipboard holding the PNG ``image``, or none: osascript printing it as AppleScript prints PNG data, or
    failing; and wl-paste offering it, or only text."""
    fake_command(home, "osascript", f"echo '«data PNGf{image.hex().upper()}»'" if image else "exit 1")
    octal = "".join(f"\\{byte:03o}" for byte in image or b"")
    fake_command(home, "wl-paste", f'if [ "$1" = --list-types ]; then echo {"image/png" if image else "text/plain"}; else printf \'{octal}\'; fi')


def test_ctrl_v_pastes_the_clipboard_image_and_sends_its_path(home: Path) -> None:
    write_steps(home, 2)
    fake_clipboard(home, b"\x89PNG fake")
    pane = Pane(home, extra_env=CLIPBOARD_ENV)
    try:
        pane.type("look at ")
        pane.press("C-v")
        pane.wait_for(lambda text: "❯ look at [Image #1]" in text)
        pane.press("C-v")
        pane.press("Enter")
        images = status_file(home).with_suffix(".images")
        assert (images / "2.png").read_bytes() == b"\x89PNG fake"
        inbox = status_file(home).with_suffix(".inbox")
        assert inbox.read_text() == f"look at [Image #1] ({images / '1.png'})[Image #2] ({images / '2.png'})\n"
        pane.wait_for(lambda text: "▶ look at [Image #1][Image #2]" in text)
    finally:
        pane.close()


def test_ctrl_v_without_an_image_on_the_clipboard_types_nothing(home: Path) -> None:
    write_steps(home, 2)
    fake_clipboard(home, None)
    pane = Pane(home)
    try:
        pane.press("C-v")
        assert pane.input_line() == "❯"
    finally:
        pane.close()


FAKE_REX = """#!/bin/sh
case "$*" in
  "whoami --json") echo '{"block_id": "block:pane", "window_id": "window:1", "session_id": "session:1"}' ;;
  "block ls --window window:1 --json --short=false") echo '{"blocks": [{"block_id": "block:pane"}, {"block_id": "block:shell"}, {"block_id": "block:claude"}]}' ;;
  "block call --block block:shell process") echo '{"foreground": {"pid": 1, "argv0": "-zsh"}}' ;;
  "block call --block block:claude process") echo '{"foreground": {"pid": 4242, "argv0": "claude"}}' ;;
  *) exit 1 ;;
esac
"""


def test_without_a_session_id_inside_rex_it_follows_the_claude_in_its_tab(home: Path) -> None:
    (home / "bin").mkdir()
    (home / "bin" / "rex").write_text(FAKE_REX)
    (home / "bin" / "rex").chmod(0o755)
    (home / ".claude" / "sessions").mkdir()
    (home / ".claude" / "sessions" / "4242.json").write_text('{"sessionId": "same-tab", "pid": 4242}')
    (home / ".local" / "state" / "pitwall" / "same-tab.md").write_text("# Goal\nThe session in the same tab\n\n# Steps\n- [>] S\n")
    time.sleep(0.05)
    (home / ".local" / "state" / "pitwall" / "elsewhere.md").write_text("# Goal\nA newer session elsewhere\n\n# Steps\n- [>] S\n")
    pane = Pane(home, session="", extra_env="REX_BLOCK=block:pane")
    try:
        assert "elsewhere" not in pane.wait_for(lambda text: "The session in the same tab" in text)
    finally:
        pane.close()


PLAN = """# Plan

## Decision
Keep the plan apart from the status.

## Open questions
- [ ] Keep every approved plan?
- [x] Name of the file
"""


def ideas_dir_of_session_in(home: Path, directory: Path) -> Path:
    """A Claude session whose working directory is ``directory``; the Later list it keeps ideas in."""
    directory.mkdir(parents=True, exist_ok=True)
    transcript = home / ".claude" / "projects" / "p" / f"{SESSION}.jsonl"
    transcript.parent.mkdir(parents=True, exist_ok=True)
    transcript.write_text(json.dumps({"cwd": str(directory), "timestamp": "2026-12-07T10:00:00Z"}) + "\n")
    project = "-".join(("home", *directory.relative_to(home).parts))
    return home / ".local" / "state" / "pitwall" / project / "later"


def test_the_viewer_exits_when_its_terminal_closes_even_with_hangups_ignored(home: Path) -> None:
    write_steps(home, 2)
    previous = signal.signal(signal.SIGHUP, signal.SIG_IGN)
    try:
        pid, terminal = pty.fork()
        if pid == 0:
            os.environ.update(HOME=str(home), TERM="xterm-256color", REX_BLOCK="", PITWALL_NOTIFY="off")
            os.environ.pop("XDG_STATE_HOME", None)
            os.execv(pitwall_binary(), [str(pitwall_binary()), status_file(home).stem])
    finally:
        signal.signal(signal.SIGHUP, previous)
    time.sleep(1.5)
    os.read(terminal, 65536)
    os.close(terminal)
    for _ in range(30):
        done, status = os.waitpid(pid, os.WNOHANG)
        if done:
            assert os.waitstatus_to_exitcode(status) == 0
            return
        time.sleep(0.1)
    os.kill(pid, signal.SIGKILL)
    raise AssertionError("the viewer kept running after its terminal closed")


def test_a_new_question_or_plan_is_notified_and_slash_notify_turns_it_off(home: Path) -> None:
    write_steps(home, 2)
    notified = home / "notified"
    fake_command(home, "osascript", f'echo "$2" >> {shlex.quote(str(notified))}')
    pane = Pane(home, extra_env="REX_BLOCK= PITWALL_NOTIFY=questions")
    try:
        assert not notified.exists()
        write_steps(home, 2, "Which colour?")
        pane.wait_for(lambda text: "Which colour?" in text)
        pane.wait_for(lambda text: notified.exists() and "Claude asks: Which colour?" in notified.read_text())
        status_file(home).with_suffix(".plan").write_text(PLAN)
        pane.wait_for(lambda text: notified.exists() and "Claude wrote a plan for review" in notified.read_text())
        status_file(home).with_suffix(".replies.md").write_text("## Why are the tests slow?\n\nThe disk.\n")
        pane.wait_for(lambda text: "Claude replied to: Why are the tests slow?" in notified.read_text())
        pane.type("/notify")
        pane.press("Enter")
        pane.type("/notify")
        pane.press("Enter")
        write_steps(home, 2, "Which size?")
        time.sleep(1.5)
        assert "Which size?" not in notified.read_text()
    finally:
        pane.close()


def go_environment() -> dict[str, str]:
    """Go on PATH and the user's caches, so a build under a test's $HOME needs no network."""
    go = Path(shutil.which("go"))
    caches = subprocess.run([go, "env", "GOMODCACHE", "GOCACHE", "GOPATH"], capture_output=True, text=True, check=True).stdout.split()
    return {"PATH": f"/usr/bin:/bin:{go.parent}", **dict(zip(("GOMODCACHE", "GOCACHE", "GOPATH"), caches))}


def copy_go_module_into(clone: Path) -> Path:
    for name in ("cmd", "internal"):
        shutil.copytree(REPO / name, clone / name)
    for name in ("go.mod", "go.sum"):
        shutil.copy(REPO / name, clone / name)
    return clone


def test_update_builds_the_viewer_again_and_restarts_it_keeping_what_it_showed(tmp_path: Path, home: Path) -> None:
    clone = copy_go_module_into(tmp_path / "clone")
    go = go_environment()
    subprocess.run(["go", "build", "-o", "build/pitwall", "./cmd/pitwall"], cwd=clone, env={**os.environ, **go}, check=True)
    labels = clone / "internal" / "plans" / "files.go"
    code = labels.read_text()
    write_steps(home, 2)
    pane = Pane(home, viewer=clone / "build" / "pitwall", extra_env="REX_BLOCK= " + " ".join(f"{name}={shlex.quote(value)}" for name, value in go.items() if name != "PATH"))
    status_file(home).with_suffix(".plan").write_text(PLAN)
    try:
        pane.wait_for(lambda text: "Under review · Plan" in text)
        pane.press("Down", "Down")
        labels.write_text(code.replace('"Under review"', '"In review"'))
        time.sleep(1)
        assert "Under review · Plan" in pane.text()
        labels.write_text(code + "\nundefined_name\n")
        pane.type("/update")
        pane.press("Enter")
        pane.wait_for(lambda text: "fails to build" in text and "syntax error" in text, seconds=60)
        pane.press("Escape")
        labels.write_text(code.replace('"Under review"', '"In review"'))
        pane.type("/update")
        pane.press("Enter")
        pane.wait_for(lambda text: "In review · Plan" in text, seconds=60)
        pane.type("x")
        rows = pane.rows()
        comment = next(i for i, row in enumerate(rows) if "@ x" in row)
        assert "Keep the plan apart from the status." in rows[comment - 2]
    finally:
        pane.close()


def test_sigusr1_builds_the_viewer_again_and_restarts_it_as_update_does(tmp_path: Path, home: Path) -> None:
    clone = copy_go_module_into(tmp_path / "clone")
    go = go_environment()
    subprocess.run(["go", "build", "-o", "build/pitwall", "./cmd/pitwall"], cwd=clone, env={**os.environ, **go}, check=True)
    labels = clone / "internal" / "plans" / "files.go"
    write_steps(home, 2)
    pane = Pane(home, viewer=clone / "build" / "pitwall", extra_env="REX_BLOCK= " + " ".join(f"{name}={shlex.quote(value)}" for name, value in go.items() if name != "PATH"))
    status_file(home).with_suffix(".plan").write_text(PLAN)
    try:
        pane.wait_for(lambda text: "Under review · Plan" in text)
        labels.write_text(labels.read_text().replace('"Under review"', '"In review"'))
        os.kill(int(pane.tmux("display-message", "-p", "#{pane_pid}")), signal.SIGUSR1)
        pane.wait_for(lambda text: "In review · Plan" in text, seconds=60)
    finally:
        pane.close()


def test_update_restarts_the_other_panes_running_from_the_same_clone(tmp_path: Path, home: Path) -> None:
    clone = copy_go_module_into(tmp_path / "clone")
    go = go_environment()
    subprocess.run(["go", "build", "-o", "build/pitwall", "./cmd/pitwall"], cwd=clone, env={**os.environ, **go}, check=True)
    labels = clone / "internal" / "plans" / "files.go"
    write_steps(home, 2)
    extra_env = "REX_BLOCK= " + " ".join(f"{name}={shlex.quote(value)}" for name, value in go.items() if name != "PATH")
    first = Pane(home, viewer=clone / "build" / "pitwall", extra_env=extra_env)
    try:
        second = Pane(home, viewer=clone / "build" / "pitwall", extra_env=extra_env)
        status_file(home).with_suffix(".plan").write_text(PLAN)
        try:
            first.wait_for(lambda text: "Under review · Plan" in text)
            second.wait_for(lambda text: "Under review · Plan" in text)
            labels.write_text(labels.read_text().replace('"Under review"', '"In review"'))
            first.type("/update")
            first.press("Enter")
            second.wait_for(lambda text: "In review · Plan" in text, seconds=60)
            first.wait_for(lambda text: "In review · Plan" in text, seconds=60)
        finally:
            second.close()
    finally:
        first.close()


def test_update_pulls_the_clone_the_binary_was_built_in_and_installs_it(tmp_path: Path) -> None:
    def git(repo: Path, *args: str) -> str:
        return subprocess.run(["git", "-C", str(repo), "-c", "user.name=t", "-c", "user.email=t@t", *args], capture_output=True, text=True, check=True).stdout

    upstream, clone = copy_go_module_into(tmp_path / "upstream"), tmp_path / "clone"
    for name in ("bin/pitwall-inbox-wait", "install.sh", "instructions.md"):
        (upstream / name).parent.mkdir(exist_ok=True)
        shutil.copy(REPO / name, upstream / name)
    git(upstream, "init", "-q")
    # -f, as a user-wide gitignore may leave out bin/.
    git(upstream, "add", "-f", ".")
    git(upstream, "commit", "-q", "-m", "First")
    subprocess.run(["git", "clone", "-q", str(upstream), str(clone)], check=True)
    (upstream / "NEWS").write_text("new\n")
    git(upstream, "add", "NEWS")
    git(upstream, "commit", "-q", "-m", "Second")
    env = {"HOME": str(tmp_path), **go_environment()}
    subprocess.run(["go", "build", "-o", "build/pitwall", "./cmd/pitwall"], cwd=clone, env=env, check=True)
    # The hook commands an earlier install added.
    settings = tmp_path / ".claude" / "settings.json"
    settings.parent.mkdir()
    settings.write_text(json.dumps({"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "~/.claude/hooks/pitwall-gate.py"}]}]}}))
    updated = subprocess.run([clone / "build" / "pitwall", "update"], env=env, capture_output=True, text=True)
    assert updated.returncode == 0, updated.stderr
    assert (clone / "NEWS").exists()
    assert (tmp_path / ".claude" / "bin" / "pitwall").resolve() == (clone / "build" / "pitwall").resolve()
    hooks = json.loads(settings.read_text())["hooks"]
    assert [[hook["command"] for hook in group["hooks"]] for group in hooks["Stop"]] == [["~/.claude/bin/pitwall gate"]]
    assert [[hook["command"] for hook in group["hooks"]] for group in hooks["SessionStart"]] == [["~/.claude/bin/pitwall start"]]


def open_later_tab(pane: Pane) -> None:
    pane.press("C-t", "C-t", "C-t")
    pane.wait_for(lambda text: "Ctrl+A to a plan draft" in text)


def write_ideas(later: Path, *ideas: str) -> list[Path]:
    """The ideas written as files of their own, a day apart, so they list in this order."""
    later.mkdir(parents=True, exist_ok=True)
    files = [later / f"2026-12-0{n}-100000.md" for n in range(1, len(ideas) + 1)]
    for file, idea in zip(files, ideas):
        file.write_text(idea)
    return files


def test_help_prints_how_to_run_it_and_an_unknown_option_is_refused_rather_than_taken_for_a_session_id() -> None:
    shown = subprocess.run([pitwall_binary(), "--help"], capture_output=True, text=True)
    assert shown.returncode == 0 and shown.stdout.startswith("usage: pitwall [<session id> | --resume [<session id>]]")
    refused = subprocess.run([pitwall_binary(), "--kimi"], capture_output=True, text=True)
    assert refused.returncode == 2 and refused.stderr.startswith("pitwall: unknown option --kimi")


LONG_URL = "https://example.com/pulls/new/fix/a-branch-whose-name-is-far-too-long-for-one-row"
SHORT_URL = "https://example.org/x"


def write_status_with_urls(home: Path) -> None:
    status_file(home).write_text(f"# Goal\nTest\n\n# Waiting on you\n- Merge it: {LONG_URL}\n\n# Steps\n- [>] Step 0, see {SHORT_URL}.\n")


def fake_openers(home: Path) -> Path:
    """open and xdg-open, first on the pane's PATH, each writing the URL it was given to a file."""
    opened = home / "opened"
    (home / "bin").mkdir(exist_ok=True)
    for name in ("open", "xdg-open"):
        script = home / "bin" / name
        script.write_text(f"#!/bin/sh\nprintf '%s\\n' \"$1\" >> {shlex.quote(str(opened))}\n")
        script.chmod(0o755)
    return opened


def click_at(row: int, column: int) -> str:
    return f"\x1b[<0;{column + 1};{row + 1}M\x1b[<0;{column + 1};{row + 1}m"


def test_a_click_on_either_row_of_a_wrapped_url_opens_the_whole_url_and_a_click_beside_it_opens_nothing(home: Path) -> None:
    write_status_with_urls(home)
    opened = fake_openers(home)
    pane = Pane(home, extra_env="REX_BLOCK= SSH_CONNECTION= DISPLAY=:0")
    try:
        rows = pane.wait_for(lambda text: "https://" in text).splitlines()
        first = next(y for y, row in enumerate(rows) if LONG_URL[:20] in row)
        assert LONG_URL not in rows[first], "the URL should wrap"
        pane.type(click_at(first + 1, rows[first + 1].index(rows[first + 1].strip()[:4]) + 1))
        pane.wait_for(lambda text: opened.exists() and opened.read_text() == LONG_URL + "\n")
        pane.type(click_at(first, rows[first].index("https://") + 3))
        pane.wait_for(lambda text: opened.read_text() == (LONG_URL + "\n") * 2)
        merge = next(y for y, row in enumerate(rows) if "Merge it:" in row)
        pane.type(click_at(merge, rows[merge].index("Merge")))
        step = next(y for y, row in enumerate(rows) if SHORT_URL in row)
        pane.type(click_at(step, rows[step].index(SHORT_URL) + len(SHORT_URL) - 1))
        pane.wait_for(lambda text: opened.read_text().splitlines() == [LONG_URL, LONG_URL, SHORT_URL])
    finally:
        pane.close()


def test_over_ssh_or_in_the_later_tab_a_click_on_a_url_opens_nothing(home: Path) -> None:
    write_status_with_urls(home)
    opened = fake_openers(home)
    pane = Pane(home, extra_env="REX_BLOCK= SSH_CONNECTION=1 DISPLAY=:0")
    try:
        rows = pane.wait_for(lambda text: SHORT_URL in text).splitlines()
        step = next(y for y, row in enumerate(rows) if SHORT_URL in row)
        pane.type(click_at(step, rows[step].index(SHORT_URL) + 2))
        time.sleep(1)
    finally:
        pane.close()
    later = ideas_dir_of_session_in(home, home / "work")
    write_ideas(later, f"Read {SHORT_URL}\n")
    pane = Pane(home, extra_env="REX_BLOCK= SSH_CONNECTION= DISPLAY=:0")
    try:
        open_later_tab(pane)
        rows = pane.wait_for(lambda text: f"• Read {SHORT_URL}" in text).splitlines()
        idea = next(y for y, row in enumerate(rows) if SHORT_URL in row)
        pane.type(click_at(idea, rows[idea].index(SHORT_URL) + 2))
        pane.type("Z")
        pane.wait_for(lambda text: f"• Read htZ{SHORT_URL[2:]}" in text)
    finally:
        pane.close()
    assert not opened.exists()


def test_each_row_of_a_wrapped_url_is_written_as_a_hyperlink_to_the_whole_url(home: Path) -> None:
    write_status_with_urls(home)
    pid, terminal = pty.fork()
    if pid == 0:
        fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", 17, 60, 0, 0))
        os.environ.update(HOME=str(home), TERM="xterm-256color", REX_BLOCK="", PITWALL_NOTIFY="off")
        os.environ.pop("XDG_STATE_HOME", None)
        os.execv(pitwall_binary(), [str(pitwall_binary()), status_file(home).stem])
    output = b""
    deadline = time.time() + 3
    try:
        while time.time() < deadline:
            if select.select([terminal], [], [], 0.1)[0]:
                output += os.read(terminal, 65536)
    finally:
        os.kill(pid, signal.SIGKILL)
        os.close(terminal)
        os.waitpid(pid, 0)
    # An OSC ends with ST or BEL; terminals take either.
    pieces = re.findall(r"\x1b\]8;id=pitwall-\d+;([^\x1b\x07]+)(?:\x1b\\|\x07)(.*?)\x1b\]8;;(?:\x1b\\|\x07)", output.decode("utf-8", "replace"))
    texts = {re.sub(r"\x1b\[[0-9;]*m", "", text) for url, text in pieces if url == LONG_URL}
    assert len(texts) >= 2 and all(text in LONG_URL for text in texts)
    assert {re.sub(r"\x1b\[[0-9;]*m", "", text) for url, text in pieces if url == SHORT_URL} == {SHORT_URL}
