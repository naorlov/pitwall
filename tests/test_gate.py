import json
import os
import subprocess
import time
from pathlib import Path

import pytest
from pitwall_binary import pitwall_binary

SESSION = "11111111-2222-3333-4444-555555555555"
# Recorded from a real Kimi Code session, with its directories as {state}, {work} and {home}.
KIMI_FIXTURES = Path(__file__).resolve().parent / "fixtures" / "kimi-code-2.9.1"
KIMI_SESSION = "session_c092e50a-bff7-4cda-a354-68b0439cf84d"
FINISHED_STATUS = "# Goal\nShip it\n\n# Waiting on you\n\n# Steps\n- [x] Write the parser\n"


@pytest.fixture
def home(tmp_path: Path) -> Path:
    (tmp_path / ".local" / "state" / "pitwall").mkdir(parents=True)
    return tmp_path


def status_file(home: Path) -> Path:
    return home / ".local" / "state" / "pitwall" / f"{SESSION}.md"


def mark_waiter_running(home: Path) -> None:
    status_file(home).with_suffix(".waiter.pid").write_text(str(os.getpid()))


def claude_transcript(home: Path, *calls: tuple[str, dict]) -> Path:
    """A Claude transcript of one turn: the user's prompt, then a tool call per assistant message."""
    entries = [{"type": "user", "message": {"content": "Write the parser"}}]
    entries += [{"type": "assistant", "message": {"content": [{"type": "tool_use", "name": name, "input": tool_input}]}} for name, tool_input in calls]
    transcript = home / "transcript.jsonl"
    transcript.write_text("".join(json.dumps(entry) + "\n" for entry in entries))
    return transcript


def run_gate(home: Path, hook_input: dict, *args: str, extra_env: dict[str, str] | None = None) -> subprocess.CompletedProcess:
    env = {key: value for key, value in os.environ.items() if key != "XDG_STATE_HOME"} | {"HOME": str(home)} | (extra_env or {})
    return subprocess.run([pitwall_binary(), "gate", *args], input=json.dumps({"session_id": SESSION, **hook_input}), capture_output=True, text=True, env=env)


def claude_block_reason(result: subprocess.CompletedProcess) -> str:
    assert result.returncode == 0, result.stderr
    return json.loads(result.stdout)["reason"] if result.stdout.strip() else ""


def test_a_session_without_a_status_file_is_not_gated(home: Path) -> None:
    transcript = claude_transcript(home, ("Edit", {"file_path": str(home / "parser.py")}))
    assert claude_block_reason(run_gate(home, {"transcript_path": str(transcript)})) == ""


def test_work_after_the_last_status_write_blocks_the_turn(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    mark_waiter_running(home)
    transcript = claude_transcript(home, ("Write", {"file_path": str(status_file(home))}), ("Edit", {"file_path": str(home / "parser.py")}))
    assert "is behind this turn's work" in claude_block_reason(run_gate(home, {"transcript_path": str(transcript)}))


def test_a_status_write_after_the_work_lets_the_turn_end(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    mark_waiter_running(home)
    transcript = claude_transcript(home, ("Edit", {"file_path": str(home / "parser.py")}), ("Read", {"file_path": str(home / "parser.py")}), ("Write", {"file_path": str(status_file(home))}))
    assert claude_block_reason(run_gate(home, {"transcript_path": str(transcript)})) == ""


def test_a_turn_that_continues_after_a_block_is_not_blocked_again(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    transcript = claude_transcript(home, ("Edit", {"file_path": str(home / "parser.py")}))
    assert claude_block_reason(run_gate(home, {"transcript_path": str(transcript), "stop_hook_active": True})) == ""


def test_steps_that_contradict_themselves_block_the_turn(home: Path) -> None:
    status_file(home).write_text("# Goal\nShip it\n\n# Waiting on you\n- Which parser?\n\n# Steps\n- [>] Write the parser\n- [>] Write the tests\n")
    mark_waiter_running(home)
    transcript = claude_transcript(home, ("Write", {"file_path": str(status_file(home))}))
    assert "contradict themselves" in claude_block_reason(run_gate(home, {"transcript_path": str(transcript)}))


def test_a_substep_that_contradicts_its_own_substeps_blocks_the_turn(home: Path) -> None:
    status_file(home).write_text("# Goal\nShip it\n\n# Waiting on you\n- Which parser?\n\n# Steps\n- [>] Write the parser\n  - [~] Its tests\n    - [x] the clock\n")
    mark_waiter_running(home)
    transcript = claude_transcript(home, ("Write", {"file_path": str(status_file(home))}))
    assert "`Its tests` is not [x] although all its substeps are [x]" in claude_block_reason(run_gate(home, {"transcript_path": str(transcript)}))


def test_a_current_step_with_nothing_under_waiting_on_you_blocks_the_turn(home: Path) -> None:
    status_file(home).write_text("# Goal\nShip it\n\n# Waiting on you\n\n# Steps\n- [>] Write the parser\n")
    mark_waiter_running(home)
    transcript = claude_transcript(home, ("Write", {"file_path": str(status_file(home))}))
    assert "has a current step" in claude_block_reason(run_gate(home, {"transcript_path": str(transcript)}))


def test_a_paused_step_whose_substep_says_what_it_waits_on_ends_the_turn(home: Path) -> None:
    status_file(home).write_text("# Goal\nShip it\n\n# Waiting on you\n\n# Steps\n- [~] Write the parser\n  - [x] The lexer\n  - [~] Waiting on background work: the benchmark\n")
    mark_waiter_running(home)
    transcript = claude_transcript(home, ("Write", {"file_path": str(status_file(home))}))
    assert claude_block_reason(run_gate(home, {"transcript_path": str(transcript)})) == ""


def test_steps_handed_over_to_subagents_do_not_block_the_turn(home: Path) -> None:
    status_file(home).write_text("# Goal\nShip it\n\n# Waiting on you\n\n# Steps\n- [x] Plan it\n- [>] Write the parser → parser\n- [~] Write the tests → tests\n")
    mark_waiter_running(home)
    transcript = claude_transcript(home, ("Write", {"file_path": str(status_file(home))}))
    assert claude_block_reason(run_gate(home, {"transcript_path": str(transcript)})) == ""


def test_a_nothing_waits_item_under_waiting_on_you_is_named_in_the_block_reason(home: Path) -> None:
    status_file(home).write_text("# Goal\nShip it\n\n# Waiting on you\n- Nothing at the moment\n\n# Steps\n- [>] Write the parser\n")
    mark_waiter_running(home)
    transcript = claude_transcript(home, ("Write", {"file_path": str(status_file(home))}))
    reason = claude_block_reason(run_gate(home, {"transcript_path": str(transcript)}))
    assert "has a current step" in reason and "says under Waiting on you that nothing waits (`Nothing at the moment`)" in reason


def test_a_plan_saved_as_plan_n_blocks_the_turn_asking_to_rename_it_to_dot_plan(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    mark_waiter_running(home)
    misnamed = status_file(home).with_suffix(".plan.2")
    misnamed.write_text("# Plan\n")
    status_file(home).with_suffix(".plan.1.approved").write_text("# Plan\n")
    status_file(home).with_suffix(".plan.draft.3").write_text("thoughts\n")
    transcript = claude_transcript(home, ("Write", {"file_path": str(status_file(home))}))
    reason = claude_block_reason(run_gate(home, {"transcript_path": str(transcript)}))
    assert f"The plan {misnamed} has a name the pane doesn't show" in reason and f"goes in {status_file(home).with_suffix('.plans')}/<name>.md" in reason
    assert "approved" not in reason and "draft" not in reason


def test_queued_requests_are_handed_over_and_the_inbox_emptied(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    mark_waiter_running(home)
    status_file(home).with_suffix(".inbox").write_text("also parse dates\n")
    transcript = claude_transcript(home, ("Write", {"file_path": str(status_file(home))}))
    reason = claude_block_reason(run_gate(home, {"transcript_path": str(transcript)}))
    assert reason.endswith("The user queued these requests in the pitwall pane:\nalso parse dates")
    assert not status_file(home).with_suffix(".inbox").exists()
    assert status_file(home).with_suffix(".delivered").read_text() == "also parse dates\n"


def plan_with_a_comment_answered_and_one_waiting(status: Path) -> Path:
    plan = status.with_suffix(".plans") / "parser.md"
    plan.parent.mkdir()
    plan.write_text("# Parser\n")
    answering = {"number": 1, "comment": "why?", "line": "Parser", "written": "2026-12-13T10:00:00Z", "planBefore": "# Parser\n", "handedOver": "2026-12-13T10:00:01Z"}
    waiting = {"number": 2, "comment": "drop it", "line": "Parser", "written": "2026-12-13T10:00:02Z"}
    plan.with_suffix(".rounds.json").write_text(json.dumps({"rounds": [answering, waiting]}))
    plan.with_suffix(".answered").write_text("1\n")
    return plan


def test_the_next_comment_on_a_plan_is_handed_over_at_the_turns_end_once_the_last_is_marked_answered(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    mark_waiter_running(home)
    plan = plan_with_a_comment_answered_and_one_waiting(status_file(home))
    transcript = claude_transcript(home, ("Write", {"file_path": str(status_file(home))}))
    reason = claude_block_reason(run_gate(home, {"transcript_path": str(transcript)}))
    assert reason.endswith("The user queued these requests in the pitwall pane:\n@plan-comment parser 2: drop it")
    rounds = json.loads(plan.with_suffix(".rounds.json").read_text())["rounds"]
    assert rounds[0]["planAfter"] == "# Parser\n" and rounds[1]["planBefore"] == "# Parser\n"
    assert claude_block_reason(run_gate(home, {"transcript_path": str(transcript)})) == ""


def test_a_turn_that_continues_after_a_block_queues_the_next_comment_for_the_plugin_or_the_waiter(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    plan_with_a_comment_answered_and_one_waiting(status_file(home))
    transcript = claude_transcript(home, ("Edit", {"file_path": str(home / "parser.py")}))
    assert claude_block_reason(run_gate(home, {"transcript_path": str(transcript), "stop_hook_active": True})) == ""
    assert status_file(home).with_suffix(".inbox").read_text() == "@plan-comment parser 2: drop it\n"


def test_without_a_waiter_or_the_plugin_the_turn_is_asked_to_start_the_waiter(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    transcript = claude_transcript(home, ("Write", {"file_path": str(status_file(home))}))
    assert f"pitwall inbox-wait {SESSION}" in claude_block_reason(run_gate(home, {"transcript_path": str(transcript)}))


def test_in_a_claude_the_pane_types_requests_into_the_gate_leaves_the_inbox_and_asks_for_no_waiter(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    status_file(home).with_suffix(".inbox").write_text("also parse dates\n")
    transcript = claude_transcript(home, ("Write", {"file_path": str(status_file(home))}))
    reason = claude_block_reason(run_gate(home, {"transcript_path": str(transcript)}, extra_env={"PITWALL_PANE_PASTES_REQUESTS": "1"}))
    assert reason == ""
    assert status_file(home).with_suffix(".inbox").read_text() == "also parse dates\n"


def test_a_turn_the_user_paused_from_the_pane_is_not_gated(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    status_file(home).with_suffix(".pause").touch()
    transcript = claude_transcript(home, ("Edit", {"file_path": str(home / "parser.py")}))
    assert claude_block_reason(run_gate(home, {"transcript_path": str(transcript)})) == ""


def kimi_fixture(home: Path, name: str) -> str:
    state = home / ".local" / "state" / "pitwall"
    return (KIMI_FIXTURES / name).read_text().replace("{state}", str(state)).replace("{work}", str(home / "work")).replace("{home}", str(home))


def kimi_status_file(home: Path) -> Path:
    return home / ".local" / "state" / "pitwall" / f"{KIMI_SESSION}.md"


def is_tool_call_at(turn: str, step: int):
    return lambda record: record.get("type") == "context.append_loop_event" and record["event"].get("type") == "tool.call" and (record["event"]["turnId"], record["event"]["step"]) == (turn, step)


def run_kimi_stop_hook(home: Path, ends_at, payload: str = "Stop.json") -> subprocess.CompletedProcess:
    """The gate run as Kimi Code's Stop hook, on the fixture session's wire.jsonl as it stood at the record ``ends_at`` accepts."""
    lines = kimi_fixture(home, "wire.jsonl").splitlines(keepends=True)
    end = next(i for i, line in enumerate(lines) if ends_at(json.loads(line))) + 1
    hook_input = json.loads(kimi_fixture(home, f"hooks/{payload}"))
    # Where the payload names it, as main's or a subagent's, so the records are read if the gate reads them.
    transcript = home / "sessions" / "wd" / KIMI_SESSION / Path(hook_input["transcript_path"]).relative_to(Path(hook_input["transcript_path"]).parents[2])
    transcript.parent.mkdir(parents=True)
    transcript.write_text("".join(lines[:end]))
    return run_kimi_hook(home, hook_input | {"transcript_path": str(transcript)})


def run_kimi_hook(home: Path, hook_input: dict) -> subprocess.CompletedProcess:
    env = {key: value for key, value in os.environ.items() if key != "XDG_STATE_HOME"} | {"HOME": str(home)}
    return subprocess.run([pitwall_binary(), "gate", "--agent", "kimi"], input=json.dumps(hook_input), capture_output=True, text=True, env=env)


def test_kimi_work_after_the_last_status_write_blocks_with_the_reasons_on_stderr(home: Path) -> None:
    kimi_status_file(home).write_text(FINISHED_STATUS)
    # Turn 0 writes the status file at step 3, then marked.txt and a Bash call.
    result = run_kimi_stop_hook(home, is_tool_call_at("0", 5))
    assert result.returncode == 2
    assert "is behind this turn's work" in result.stderr
    assert result.stdout == ""


def test_kimi_a_status_write_after_the_work_lets_the_turn_end_and_no_waiter_is_asked_for(home: Path) -> None:
    kimi_status_file(home).write_text(FINISHED_STATUS)
    # Turn 4 reads the status file, then edits it.
    result = run_kimi_stop_hook(home, is_tool_call_at("4", 2))
    assert (result.returncode, result.stderr) == (0, "")


def test_kimi_a_subagents_stop_is_not_gated_and_leaves_the_inbox(home: Path) -> None:
    kimi_status_file(home).write_text(FINISHED_STATUS)
    kimi_status_file(home).with_suffix(".inbox").write_text("also parse dates\n")
    result = run_kimi_stop_hook(home, is_tool_call_at("0", 5), "Stop-subagent.json")
    assert (result.returncode, result.stderr) == (0, "")
    assert kimi_status_file(home).with_suffix(".inbox").exists()


def deliver_after_the_status_write(status: Path) -> None:
    status.with_suffix(".delivered").write_text("also parse dates\n")
    written = status.stat().st_mtime
    os.utime(status.with_suffix(".delivered"), (written + 1, written + 1))


def permission_decision(result: subprocess.CompletedProcess) -> str:
    return json.loads(result.stdout)["hookSpecificOutput"]["permissionDecision"] if result.stdout.strip() else ""


def test_edit_is_denied_until_status_is_rewritten_after_delivered_requests(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    deliver_after_the_status_write(status_file(home))
    edit = {"hook_event_name": "PreToolUse", "tool_name": "Edit", "tool_input": {"file_path": str(home / "parser.py")}}
    result = run_gate(home, edit)
    assert permission_decision(result) == "deny"
    assert "Rewrite it first" in json.loads(result.stdout)["hookSpecificOutput"]["permissionDecisionReason"]
    for allowed in ({"tool_name": "Read", "tool_input": {"file_path": str(home / "parser.py")}},
                    {"tool_name": "Write", "tool_input": {"file_path": str(status_file(home))}},
                    {"tool_name": "Edit", "tool_input": {"file_path": str(home / "parser.py")}, "agent_id": "subagent-1"}):
        assert permission_decision(run_gate(home, {"hook_event_name": "PreToolUse", **allowed})) == ""
    later = status_file(home).with_suffix(".delivered").stat().st_mtime + 1
    os.utime(status_file(home), (later, later))
    assert permission_decision(run_gate(home, edit)) == ""


def test_work_is_not_denied_when_nothing_was_delivered(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    edit = {"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": {"command": "make"}}
    assert permission_decision(run_gate(home, edit)) == ""


def test_kimi_a_status_write_delivers_the_inbox_with_its_result(home: Path) -> None:
    kimi_status_file(home).write_text(FINISHED_STATUS)
    kimi_status_file(home).with_suffix(".inbox").write_text("also parse dates\n")
    other_write = json.loads(kimi_fixture(home, "hooks/PostToolUse-other-file.json"))
    assert run_kimi_hook(home, other_write).stdout == ""
    status_write = other_write | {"tool_input": {"path": str(kimi_status_file(home)), "content": FINISHED_STATUS}, "tool_output": f"Wrote 60 bytes to {kimi_status_file(home)}"}
    output = json.loads(run_kimi_hook(home, status_write).stdout)["hookSpecificOutput"]["updatedToolOutput"]
    assert output == f"Wrote 60 bytes to {kimi_status_file(home)}\n\nThe user queued these requests in the pitwall pane:\nalso parse dates"
    assert not kimi_status_file(home).with_suffix(".inbox").exists()


SELF_CONTRADICTING_STATUS = "# Goal\nShip it\n\n# Waiting on you\n\n# Steps\n- [ ] Write the parser\n  - [x] Its tests\n"


def additional_context(result: subprocess.CompletedProcess) -> str:
    assert result.returncode == 0, result.stderr
    if not result.stdout.strip():
        return ""
    output = json.loads(result.stdout)["hookSpecificOutput"]
    assert output["hookEventName"] == "PostToolUse"
    return output["additionalContext"]


def test_a_status_write_that_contradicts_itself_is_pointed_out_at_once(home: Path) -> None:
    status_file(home).write_text(SELF_CONTRADICTING_STATUS)
    write = {"hook_event_name": "PostToolUse", "tool_name": "Write", "tool_input": {"file_path": str(status_file(home))}}
    context = additional_context(run_gate(home, write))
    assert "`Write the parser` is started but not marked current" in context and "Fix it in your next write" in context
    status_file(home).write_text(FINISHED_STATUS)
    assert additional_context(run_gate(home, write)) == ""
    other = {"hook_event_name": "PostToolUse", "tool_name": "Edit", "tool_input": {"file_path": str(home / "parser.py")}}
    status_file(home).write_text(SELF_CONTRADICTING_STATUS)
    assert additional_context(run_gate(home, other)) == ""


def test_a_subagents_write_of_its_own_file_that_contradicts_itself_is_pointed_out_at_once(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    subagent_file = status_file(home).with_suffix(".agents") / "parser.md"
    subagent_file.parent.mkdir()
    subagent_file.write_text("# Steps\n- [>] Write the parser\n- [~] Write the tests\n")
    write = {"hook_event_name": "PostToolUse", "tool_name": "Write", "agent_id": "parser", "tool_input": {"file_path": str(subagent_file)}}
    assert "2 top-level steps are [>] or [~]" in additional_context(run_gate(home, write))


def test_kimi_a_status_write_that_contradicts_itself_is_pointed_out_with_its_result(home: Path) -> None:
    kimi_status_file(home).write_text(SELF_CONTRADICTING_STATUS)
    other_write = json.loads(kimi_fixture(home, "hooks/PostToolUse-other-file.json"))
    status_write = other_write | {"tool_input": {"path": str(kimi_status_file(home)), "content": SELF_CONTRADICTING_STATUS}, "tool_output": f"Wrote 60 bytes to {kimi_status_file(home)}"}
    output = json.loads(run_kimi_hook(home, status_write).stdout)["hookSpecificOutput"]["updatedToolOutput"]
    assert output.startswith(f"Wrote 60 bytes to {kimi_status_file(home)}\n\nThe steps in ") and "Fix it in your next write." in output


def test_kimi_a_tool_call_hands_over_the_next_comment_and_a_status_write_delivers_it(home: Path) -> None:
    kimi_status_file(home).write_text(FINISHED_STATUS)
    plan_with_a_comment_answered_and_one_waiting(kimi_status_file(home))
    other_write = json.loads(kimi_fixture(home, "hooks/PostToolUse-other-file.json"))
    assert run_kimi_hook(home, other_write).stdout == ""
    assert kimi_status_file(home).with_suffix(".inbox").read_text() == "@plan-comment parser 2: drop it\n"
    status_write = other_write | {"tool_input": {"path": str(kimi_status_file(home)), "content": FINISHED_STATUS}, "tool_output": f"Wrote 60 bytes to {kimi_status_file(home)}"}
    output = json.loads(run_kimi_hook(home, status_write).stdout)["hookSpecificOutput"]["updatedToolOutput"]
    assert output == f"Wrote 60 bytes to {kimi_status_file(home)}\n\nThe user queued these requests in the pitwall pane:\n@plan-comment parser 2: drop it"


def test_kimi_a_pause_from_the_pane_denies_every_tool_call(home: Path) -> None:
    kimi_status_file(home).write_text(FINISHED_STATUS)
    read = json.loads(kimi_fixture(home, "hooks/PreToolUse.json"))
    assert run_kimi_hook(home, read).stdout == ""
    kimi_status_file(home).with_suffix(".pause").touch()
    assert json.loads(run_kimi_hook(home, read).stdout)["hookSpecificOutput"]["permissionDecision"] == "deny"


def test_kimi_requests_delivered_after_the_last_status_write_deny_an_edit_but_not_a_status_write(home: Path) -> None:
    kimi_status_file(home).write_text(FINISHED_STATUS)
    deliver_after_the_status_write(kimi_status_file(home))
    call = json.loads(kimi_fixture(home, "hooks/PreToolUse.json"))
    assert run_kimi_hook(home, call).stdout == ""
    edit = call | {"tool_name": "Edit", "tool_input": {"path": "notes.txt"}}
    assert permission_decision(run_kimi_hook(home, edit)) == "deny"
    status_write = call | {"tool_name": "Write", "tool_input": {"path": str(kimi_status_file(home))}}
    assert run_kimi_hook(home, status_write).stdout == ""


@pytest.mark.parametrize("tool_name", ["CreateGoal", "TodoList"])
def test_kimi_create_goal_and_todo_list_are_denied(home: Path, tool_name: str) -> None:
    kimi_status_file(home).write_text(FINISHED_STATUS)
    call = json.loads(kimi_fixture(home, "hooks/PreToolUse.json")) | {"tool_name": tool_name, "tool_input": {}}
    output = json.loads(run_kimi_hook(home, call).stdout)["hookSpecificOutput"]
    assert output["permissionDecision"] == "deny"
    assert str(kimi_status_file(home).with_suffix(".plans")) + "/<name>.md" in output["permissionDecisionReason"]


def run_start_hook(home: Path, hook_input: str, *args: str, **env: str) -> subprocess.CompletedProcess:
    env = {key: value for key, value in os.environ.items() if key not in ("XDG_STATE_HOME", "CLAUDE_CODE_ENTRYPOINT")} | {"HOME": str(home)} | env
    return subprocess.run([pitwall_binary(), "start", *args], input=hook_input, capture_output=True, text=True, env=env)


def test_a_new_claude_session_gets_a_folder_in_its_project_with_a_starter_status_file_and_is_told_of_it(home: Path) -> None:
    result = run_start_hook(home, json.dumps({"session_id": SESSION, "source": "startup", "cwd": str(home)}), CLAUDE_CODE_ENTRYPOINT="cli")
    project = home / ".local" / "state" / "pitwall" / "home"
    status = project / SESSION / "status.md"
    assert status.read_text().startswith("# Goal\n")
    assert f"live status file, {status}" in result.stdout
    assert f"session folder, {status.parent}, and its plans, artifacts and Later list in its project's, {project};" in result.stdout


def test_a_new_kimi_session_gets_a_starter_status_file_and_is_told_of_it_as_json(home: Path) -> None:
    result = run_start_hook(home, kimi_fixture(home, "hooks/SessionStart.json"), "--agent", "kimi")
    status = home / ".local" / "state" / "pitwall" / "home-work" / KIMI_SESSION / "status.md"
    assert status.read_text().startswith("# Goal\n")
    context = json.loads(result.stdout)["hookSpecificOutput"]["additionalContext"]
    assert f"live status file, {status}" in context and "~/.kimi-code/AGENTS.md" in context


def test_a_kimi_the_pane_started_is_told_the_pane_is_there_and_types_its_requests(home: Path) -> None:
    started = run_start_hook(home, kimi_fixture(home, "hooks/SessionStart.json"), "--agent", "kimi", PITWALL_PANE_PASTES_REQUESTS="1")
    context = json.loads(started.stdout)["hookSpecificOutput"]["additionalContext"]
    assert "pitwall pane that started it; do not open another" in context and "types the user's requests into this session's input" in context
    (home / ".local" / "state" / "pitwall" / "home-work" / KIMI_SESSION / "status.md").unlink()
    beside = run_start_hook(home, kimi_fixture(home, "hooks/SessionStart.json"), "--agent", "kimi")
    assert "do not open another" not in json.loads(beside.stdout)["hookSpecificOutput"]["additionalContext"]


def test_a_status_write_by_a_kimi_the_pane_started_leaves_the_inbox(home: Path) -> None:
    kimi_status_file(home).write_text(FINISHED_STATUS)
    kimi_status_file(home).with_suffix(".inbox").write_text("also parse dates\n")
    other_write = json.loads(kimi_fixture(home, "hooks/PostToolUse-other-file.json"))
    status_write = other_write | {"tool_input": {"path": str(kimi_status_file(home)), "content": FINISHED_STATUS}, "tool_output": f"Wrote 60 bytes to {kimi_status_file(home)}"}
    env = {key: value for key, value in os.environ.items() if key != "XDG_STATE_HOME"} | {"HOME": str(home), "PITWALL_PANE_PASTES_REQUESTS": "1"}
    result = subprocess.run([pitwall_binary(), "gate", "--agent", "kimi"], input=json.dumps(status_write), capture_output=True, text=True, env=env)
    assert result.stdout == ""
    assert kimi_status_file(home).with_suffix(".inbox").read_text() == "also parse dates\n"


def test_the_inbox_waiter_prints_the_requests_once_some_are_queued_and_empties_the_inbox(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    env = {key: value for key, value in os.environ.items() if key != "XDG_STATE_HOME"} | {"HOME": str(home)}
    waiter = subprocess.Popen([pitwall_binary(), "inbox-wait", SESSION], stdout=subprocess.PIPE, text=True, env=env)
    pid_file = status_file(home).with_suffix(".waiter.pid")
    deadline = time.monotonic() + 10
    while not pid_file.exists() and time.monotonic() < deadline:
        time.sleep(0.05)
    assert pid_file.read_text().strip() == str(waiter.pid)
    status_file(home).with_suffix(".inbox").write_text("also parse dates\n")
    output, _ = waiter.communicate(timeout=10)
    assert output == "The user queued these requests in the pitwall pane:\nalso parse dates\n"
    assert status_file(home).with_suffix(".delivered").read_text() == "also parse dates\n"
    assert not status_file(home).with_suffix(".inbox").exists() and not pid_file.exists()


def test_the_inbox_waiter_hands_over_the_next_comment_once_the_last_is_marked_answered(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    plan_with_a_comment_answered_and_one_waiting(status_file(home))
    env = {key: value for key, value in os.environ.items() if key != "XDG_STATE_HOME"} | {"HOME": str(home)}
    output = subprocess.run([pitwall_binary(), "inbox-wait", SESSION], capture_output=True, text=True, env=env, timeout=10).stdout
    assert output == "The user queued these requests in the pitwall pane:\n@plan-comment parser 2: drop it\n"


def test_in_a_claude_the_pane_types_requests_into_the_inbox_waiter_ends_at_once_and_leaves_the_inbox(home: Path) -> None:
    status_file(home).write_text(FINISHED_STATUS)
    status_file(home).with_suffix(".inbox").write_text("also parse dates\n")
    env = {key: value for key, value in os.environ.items() if key != "XDG_STATE_HOME"} | {"HOME": str(home), "PITWALL_PANE_PASTES_REQUESTS": "1"}
    waited = subprocess.run([pitwall_binary(), "inbox-wait", SESSION], capture_output=True, text=True, env=env, timeout=10)
    assert waited.returncode == 0 and "types" in waited.stdout
    assert status_file(home).with_suffix(".inbox").read_text() == "also parse dates\n"
