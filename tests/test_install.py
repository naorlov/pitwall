import json
import os
import subprocess
from pathlib import Path

from pitwall_binary import REPO, pitwall_binary

STATUS_LINE_INPUT = '{"session_id":"zz-test-session","rate_limits":{"five_hour":{"used_percentage":34,"resets_at":1796993400}}}'


def run_claude_settings_step(home: Path) -> dict:
    """Runs the part of install.sh that edits ~/.claude/settings.json, against home."""
    script = (REPO / "install.sh").read_text()
    block = script.split("python3 - <<'EOF'\n", 1)[1].split("\nEOF\n", 1)[0]
    subprocess.run(["python3", "-c", block], env={**os.environ, "HOME": str(home)}, check=True)
    return json.loads((home / ".claude" / "settings.json").read_text())


def run_status_line(home: Path, command: str) -> str:
    (home / ".claude" / "bin").mkdir(parents=True, exist_ok=True)
    (home / ".claude" / "bin" / "pitwall").unlink(missing_ok=True)
    (home / ".claude" / "bin" / "pitwall").symlink_to(pitwall_binary())
    env = {**os.environ, "HOME": str(home), "XDG_STATE_HOME": str(home / "state")}
    return subprocess.run(["sh", "-c", command], input=STATUS_LINE_INPUT, env=env, capture_output=True, text=True, check=True).stdout


def test_install_sets_pitwalls_status_line_when_none_is_set(tmp_path):
    (tmp_path / ".claude").mkdir()
    (tmp_path / ".claude" / "settings.json").write_text('{"model": "opus"}')
    settings = run_claude_settings_step(tmp_path)
    assert settings["statusLine"] == {"type": "command", "command": "~/.claude/bin/pitwall statusline"}
    assert settings["model"] == "opus"
    assert run_status_line(tmp_path, settings["statusLine"]["command"]) == ""


def test_install_wraps_a_status_line_already_set_and_it_still_prints(tmp_path):
    (tmp_path / ".claude").mkdir()
    mine = "printf '%s' \"$(wc -c | tr -d ' ') bytes\" | sed 's/bytes/bytes in/'"
    (tmp_path / ".claude" / "settings.json").write_text(json.dumps({"statusLine": {"type": "command", "command": mine, "padding": 1}}))
    settings = run_claude_settings_step(tmp_path)
    assert settings["statusLine"]["command"].startswith("~/.claude/bin/pitwall statusline -- ")
    assert settings["statusLine"]["padding"] == 1
    assert run_status_line(tmp_path, settings["statusLine"]["command"]) == f"{len(STATUS_LINE_INPUT)} bytes in"
    # Installing again doesn't wrap it twice.
    assert run_claude_settings_step(tmp_path)["statusLine"] == settings["statusLine"]


def test_install_adds_the_gate_as_a_post_tool_use_hook_for_writes_and_edits_once(tmp_path):
    (tmp_path / ".claude").mkdir()
    (tmp_path / ".claude" / "settings.json").write_text("{}")
    run_claude_settings_step(tmp_path)
    groups = run_claude_settings_step(tmp_path)["hooks"]["PostToolUse"]
    assert groups == [{"matcher": "Write|Edit", "hooks": [{"type": "command", "command": "~/.claude/bin/pitwall gate"}]}]
