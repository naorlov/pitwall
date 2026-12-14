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


def run_pi_step(home: Path) -> None:
    """Runs the part of install.sh that sets pi up, against home."""
    script = (REPO / "install.sh").read_text()
    block = script.split("<<'PI'\n", 1)[1].split("\nPI\n", 1)[0]
    env = {**os.environ, "HOME": str(home), "PITWALL_CLONE_DIR": str(REPO), "PI_VERSION": "1.10.0"}
    for name in ("PI_CODING_AGENT_DIR", "KIMI_CODE_HOME"):
        env.pop(name, None)
    subprocess.run(["python3", "-c", block], env=env, check=True, capture_output=True)


KIMI_AI_CONFIG = """[providers."managed:kimi-code"]
type = "kimi"
base_url = "https://api.kimi.ai/coding/v1"

[providers."managed:kimi-code".oauth]
storage = "file"
oauth_host = "https://auth.kimi.ai"
"""


def test_install_points_pis_kimi_provider_at_kimi_codes_region(tmp_path):
    (tmp_path / ".kimi-code").mkdir()
    (tmp_path / ".kimi-code" / "config.toml").write_text(KIMI_AI_CONFIG)
    run_pi_step(tmp_path)
    pi_dir = tmp_path / ".pi" / "agent"
    assert json.loads((pi_dir / "models.json").read_text()) == {"providers": {"kimi-coding": {"baseUrl": "https://api.kimi.ai/coding/v1"}}}
    assert json.loads((pi_dir / "settings.json").read_text())["defaultProvider"] == "kimi-coding"


def test_install_leaves_a_kimi_base_url_pi_already_has_and_the_rest_of_models_json(tmp_path):
    (tmp_path / ".kimi-code").mkdir()
    (tmp_path / ".kimi-code" / "config.toml").write_text(KIMI_AI_CONFIG)
    pi_dir = tmp_path / ".pi" / "agent"
    pi_dir.mkdir(parents=True)
    models = {"providers": {"kimi-coding": {"baseUrl": "https://example.test/v1"}, "fake": {"api": "openai-completions"}}}
    (pi_dir / "models.json").write_text(json.dumps(models))
    (pi_dir / "settings.json").write_text(json.dumps({"defaultProvider": "anthropic", "theme": "dark"}))
    run_pi_step(tmp_path)
    assert json.loads((pi_dir / "models.json").read_text()) == models
    assert json.loads((pi_dir / "settings.json").read_text()) == {"defaultProvider": "anthropic", "theme": "dark"}
    # A models.json with other providers but no kimi-coding base URL gets only that key.
    del models["providers"]["kimi-coding"]
    (pi_dir / "models.json").write_text(json.dumps(models))
    run_pi_step(tmp_path)
    assert json.loads((pi_dir / "models.json").read_text())["providers"] == {
        "fake": {"api": "openai-completions"}, "kimi-coding": {"baseUrl": "https://api.kimi.ai/coding/v1"}}


def test_install_leaves_pis_kimi_defaults_without_kimi_codes_config(tmp_path):
    run_pi_step(tmp_path)
    assert not (tmp_path / ".pi" / "agent" / "models.json").exists()
