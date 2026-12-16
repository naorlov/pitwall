"""pi with pitwall's extension, end to end: the real pi, the real binary, and a fake model served
here, so it needs no sign-in."""

import json
import os
import shutil
import subprocess
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import pytest
from pitwall_binary import REPO, pitwall_binary


def pi_version() -> tuple[int, ...] | None:
    if shutil.which("pi") is None:
        return None
    output = subprocess.run(["pi", "--version"], stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=60).stdout
    return tuple(int(part) for part in output.strip().split("."))


# pitwall's setup asks for pi 0.87.0 or newer, the first with agent_before_settle, the hook the gate
# uses to keep a turn from ending.
PI_OLDEST_VERSION = (0, 87, 0)
PI_VERSION = pi_version()
pytestmark = [pytest.mark.skipif(PI_VERSION is None, reason="pi isn't installed"),
              pytest.mark.skipif((PI_VERSION or PI_OLDEST_VERSION) < PI_OLDEST_VERSION, reason="pi is older than 0.87.0, which pitwall needs")]


class FakeModel(BaseHTTPRequestHandler):
    """An OpenAI-compatible endpoint that answers in turn with each of `replies`, the last one
    again once they run out, and keeps the messages of each request."""

    replies: list[dict] = []
    requests: list[list] = []

    def do_POST(self) -> None:
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        FakeModel.requests.append(body["messages"])
        delta = FakeModel.replies[min(len(FakeModel.requests), len(FakeModel.replies)) - 1]
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        finish = "tool_calls" if "tool_calls" in delta else "stop"
        for chunk, reason in (({"role": "assistant", **delta}, None), ({}, finish)):
            payload = {"id": "x", "object": "chat.completion.chunk", "created": 0, "model": "m",
                       "choices": [{"index": 0, "delta": chunk, "finish_reason": reason}]}
            self.wfile.write(f"data: {json.dumps(payload)}\n\n".encode())
        self.wfile.write(b"data: [DONE]\n\n")

    def log_message(self, *args) -> None:
        pass


@pytest.fixture
def fake_model():
    FakeModel.requests = []
    server = ThreadingHTTPServer(("127.0.0.1", 0), FakeModel)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    yield server.server_address[1]
    server.shutdown()


def run_pi(tmp_path: Path, port: int, prompt: str, extra_env: dict[str, str] | None = None) -> Path:
    home, work = tmp_path / "home", tmp_path / "work"
    (home / ".pi" / "agent").mkdir(parents=True)
    work.mkdir()
    (home / ".pi" / "agent" / "models.json").write_text(json.dumps({"providers": {"fake": {
        "baseUrl": f"http://127.0.0.1:{port}/v1", "api": "openai-completions", "apiKey": "x",
        "models": [{"id": "m", "cost": {"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0}}],
    }}}))
    env = {"PATH": "/usr/bin:/bin:" + str(Path(shutil.which("pi")).parent), "HOME": str(home),
           "XDG_RUNTIME_DIR": str(tmp_path / "run"), "XDG_STATE_HOME": str(tmp_path / "state"),
           "PITWALL_BIN": str(pitwall_binary()), **(extra_env or {})}
    subprocess.run(["pi", "-e", str(REPO / "pi" / "pitwall.ts"), "--model", "fake/m", "-p", prompt],
                   cwd=work, env=env, check=True, timeout=60, capture_output=True)
    return tmp_path / "state" / "pitwall"


def test_a_pi_session_gets_a_status_file_and_its_turn_continues_until_the_status_file_is_rewritten(tmp_path: Path, fake_model: int) -> None:
    FakeModel.replies = [
        {"tool_calls": [{"index": 0, "id": "call_1", "type": "function",
                         "function": {"name": "bash", "arguments": json.dumps({"command": "echo hi"})}}]},
        {"content": "done"},
    ]
    state = run_pi(tmp_path, fake_model, "go")
    [agent_file] = state.glob("*/*/agent")
    assert agent_file.read_text() == "pi\n"
    assert (agent_file.parent / "status.md").exists()
    first_prompt = json.dumps(FakeModel.requests[0])
    assert "This session has a live status file" in first_prompt and "~/.pi/agent/AGENTS.md" in first_prompt
    # The bash call was work the status file wasn't rewritten after, so the turn went on with why.
    assert len(FakeModel.requests) == 3
    assert "is behind this turn's work" in json.dumps(FakeModel.requests[2][-1])


def test_a_pi_subagent_is_held_to_its_steps_file_and_gets_no_session(tmp_path: Path, fake_model: int) -> None:
    steps = tmp_path / "agents" / "poc.md"
    steps.parent.mkdir()
    steps.write_text("# Steps\n- [>] Build it\n")
    FakeModel.replies = [
        {"tool_calls": [{"index": 0, "id": "call_1", "type": "function",
                         "function": {"name": "bash", "arguments": json.dumps({"command": "echo hi"})}}]},
        {"content": "done"},
    ]
    state = run_pi(tmp_path, fake_model, "go", {"PITWALL_SUBAGENT_FILE": str(steps)})
    assert not state.exists()
    assert "live status file" not in json.dumps(FakeModel.requests[0])
    assert len(FakeModel.requests) == 3
    held = json.dumps(FakeModel.requests[2][-1])
    assert "is behind your work" in held and "`Build it` is still [>]" in held


def kimi_signed_in() -> bool:
    if shutil.which("pi") is None:
        return False
    check = subprocess.run(["pi", "auth", "check", "--provider", "kimi-coding", "--no-refresh"],
                           stdin=subprocess.DEVNULL, capture_output=True, timeout=60)
    return check.returncode == 0


@pytest.mark.skipif(not kimi_signed_in(), reason="pi isn't signed in to Kimi Code")
def test_live_a_pi_signed_in_to_kimi_code_answers_with_a_status_file(tmp_path: Path) -> None:
    """One short prompt to the real model on the real sign-in: the extension loads with -e, and the
    session goes in a directory of the test's, so pi's own settings and sessions stay as they are."""
    work = tmp_path / "work"
    work.mkdir()
    env = {**os.environ, "XDG_RUNTIME_DIR": str(tmp_path / "run"), "XDG_STATE_HOME": str(tmp_path / "state"),
           "PITWALL_BIN": str(pitwall_binary())}
    env.pop("PITWALL_PANE_PASTES_REQUESTS", None)
    answer = subprocess.run(["pi", "-e", str(REPO / "pi" / "pitwall.ts"), "--model", "kimi-coding/k3.1-pro",
                             "--session-dir", str(tmp_path / "sessions"), "-p", "Reply with the word ok and nothing else."],
                            cwd=work, env=env, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=180)
    assert answer.returncode == 0, answer.stderr
    assert "ok" in answer.stdout.lower()
    [agent_file] = (tmp_path / "state" / "pitwall").glob("*/*/agent")
    assert agent_file.read_text() == "pi\n"
