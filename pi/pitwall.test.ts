import assert from "node:assert/strict";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, test } from "node:test";
import extension from "./pitwall.ts";

let dir: string;

// The stub pitwall logs each call and answers as the hook named in its input would.
function stubPitwall(answers: Record<string, string>) {
	const stub = join(dir, "pitwall-stub");
	const cases = Object.entries(answers).map(([event, answer]) => `*'"${event}"'*) printf '%s' '${answer}' ;;`).join("\n");
	writeFileSync(stub, `#!/bin/sh
input=$(cat)
printf '%s %s\\n' "$*" "$input" >> "${dir}/calls"
case "$1" in inbox-wait) exit 1 ;; start) echo "This session has a live status file" ; exit 0 ;; esac
case "$input" in
${cases}
esac
`);
	chmodSync(stub, 0o755);
	process.env.PITWALL_BIN = stub;
}

function load() {
	const handlers: Record<string, Function> = {};
	const sent: any[] = [];
	extension({
		on: (event: string, handler: Function) => (handlers[event] = handler),
		sendMessage: (message: any, options: any) => sent.push({ message, options }),
	} as any);
	const ctx = {
		cwd: "/work/app",
		model: { provider: "kimi-coding" },
		isIdle: () => true,
		sessionManager: {
			getSessionId: () => "zz-test-pi",
			getSessionFile: () => "/sessions/zz-test-pi.jsonl",
			getCwd: () => "/work/app",
			getSessionName: () => "fix the build",
			getEntries: () => [],
		},
	};
	return { handlers, sent, ctx };
}

const calls = () => readFileSync(join(dir, "calls"), "utf8").trim().split("\n");
const record = () => JSON.parse(readFileSync(join(dir, "pitwall", "pi", `${process.pid}.json`), "utf8"));

beforeEach(() => {
	dir = mkdtempSync(join(tmpdir(), "pitwall-pi-"));
	process.env.XDG_RUNTIME_DIR = dir;
	process.env.PITWALL_PANE_PASTES_REQUESTS = "1";
});

afterEach(() => {
	delete process.env.PITWALL_BIN;
});

test("a new session runs the start hook, and its text goes to pi with the first prompt", async () => {
	stubPitwall({});
	const { handlers, sent, ctx } = load();
	await handlers.session_start({ reason: "startup" }, ctx);
	assert.match(calls()[0], /^start --agent pi \{"session_id":"zz-test-pi","source":"startup","cwd":"\/work\/app"\}$/);
	assert.equal(sent[0].message.content, "This session has a live status file");
	assert.equal(sent[0].options.deliverAs, "nextTurn");
	assert.deepEqual(record(), {
		sessionId: "zz-test-pi", sessionFile: "/sessions/zz-test-pi.jsonl", cwd: "/work/app",
		name: "fix the build", provider: "kimi-coding", state: "idle",
	});
	await handlers.agent_start({}, ctx);
	assert.equal(record().state, "busy");
	await handlers.session_shutdown({ reason: "quit" }, ctx);
	assert.equal(existsSync(join(dir, "pitwall", "pi", `${process.pid}.json`)), false);
});

test("a denied tool call is blocked with the gate's reason", async () => {
	stubPitwall({ PreToolUse: '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Rewrite the status first"}}' });
	const { handlers, ctx } = load();
	const answer = await handlers.tool_call({ toolName: "bash", input: { command: "make" } }, ctx);
	assert.deepEqual(answer, { block: true, reason: "Rewrite the status first" });
	const input = JSON.parse(calls()[0].replace(/^gate --agent pi /, ""));
	assert.equal(input.transcript_path, "/sessions/zz-test-pi.jsonl");
	assert.deepEqual(input.tool_input, { command: "make" });
});

test("what the gate adds after a write ends up in the tool's result", async () => {
	stubPitwall({ PostToolUse: '{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"The steps contradict themselves"}}' });
	const { handlers, ctx } = load();
	const answer = await handlers.tool_result({ toolName: "write", input: { path: "status.md" }, content: [{ type: "text", text: "Wrote it" }] }, ctx);
	assert.deepEqual(answer.content.map((block: any) => block.text), ["Wrote it", "The steps contradict themselves"]);
});

test("a blocked turn's end continues once with the reason, and not again until pi settles", async () => {
	stubPitwall({ Stop: '{"decision":"block","reason":"The live status file is behind"}' });
	const { handlers, ctx } = load();
	const answer = await handlers.agent_before_settle({ entries: [] }, ctx);
	assert.equal(answer.continue, true);
	assert.equal(answer.entries[0].content, "The live status file is behind");
	await handlers.agent_before_settle({ entries: [] }, ctx);
	assert.match(calls()[1], /"stop_hook_active":true/);
	await handlers.agent_settled({}, ctx);
	await handlers.agent_before_settle({ entries: [] }, ctx);
	assert.match(calls()[2], /"stop_hook_active":false/);
});

test("the requests the waiter brings wake pi", async () => {
	delete process.env.PITWALL_PANE_PASTES_REQUESTS;
	const stub = join(dir, "pitwall-stub");
	writeFileSync(stub, `#!/bin/sh
case "$1" in
inbox-wait) [ -e "${dir}/delivered" ] && exec sleep 60; touch "${dir}/delivered"; printf 'The user queued these requests in the pitwall pane:\\nship it\\n' ;;
esac
`);
	chmodSync(stub, 0o755);
	process.env.PITWALL_BIN = stub;
	const { handlers, sent, ctx } = load();
	await handlers.session_start({ reason: "reload" }, ctx);
	for (let i = 0; i < 50 && sent.length === 0; i++) await new Promise((resolve) => setTimeout(resolve, 20));
	await handlers.session_shutdown({ reason: "quit" }, ctx);
	assert.equal(sent[0].message.customType, "pitwall-requests");
	assert.match(sent[0].message.content, /ship it$/);
	assert.deepEqual(sent[0].options, { triggerTurn: true, deliverAs: "steer" });
});

test("pi signs in to Kimi Code in the region Kimi Code's own config names", () => {
	const kimi = join(dir, "kimi-code");
	mkdirSync(kimi);
	writeFileSync(join(kimi, "config.toml"), `[providers."managed:kimi-code"]
base_url = "https://api.kimi.ai/coding/v1"

[providers."managed:kimi-code".oauth]
storage = "file"
oauth_host = "https://auth.kimi.ai"
`);
	process.env.KIMI_CODE_HOME = kimi;
	delete process.env.KIMI_CODE_OAUTH_HOST;
	try {
		load();
		assert.equal(process.env.KIMI_CODE_OAUTH_HOST, "https://auth.kimi.ai");
		process.env.KIMI_CODE_OAUTH_HOST = "https://auth.example";
		load();
		assert.equal(process.env.KIMI_CODE_OAUTH_HOST, "https://auth.example");
		delete process.env.KIMI_CODE_OAUTH_HOST;
		process.env.KIMI_CODE_HOME = join(dir, "no-kimi-code");
		load();
		assert.equal(process.env.KIMI_CODE_OAUTH_HOST, undefined);
	} finally {
		delete process.env.KIMI_CODE_HOME;
		delete process.env.KIMI_CODE_OAUTH_HOST;
	}
});

test("a pi started as a subagent has no session of its own, and its calls still go to the gate", async () => {
	delete process.env.PITWALL_PANE_PASTES_REQUESTS;
	process.env.PITWALL_SUBAGENT_FILE = "/state/session/agents/poc.md";
	try {
		stubPitwall({});
		const { handlers, sent, ctx } = load();
		await handlers.session_start({ reason: "startup" }, ctx);
		await handlers.agent_start({}, ctx);
		await handlers.tool_call({ toolName: "bash", input: { command: "make" } }, ctx);
		await new Promise((resolve) => setTimeout(resolve, 100));
		assert.deepEqual(calls().map((call) => call.split(" ").slice(0, 3).join(" ")), ["gate --agent pi"]);
		assert.equal(sent.length, 0);
		assert.equal(existsSync(join(dir, "pitwall", "pi", `${process.pid}.json`)), false);
	} finally {
		delete process.env.PITWALL_SUBAGENT_FILE;
	}
});
