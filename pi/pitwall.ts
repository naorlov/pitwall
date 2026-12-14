// pitwall's extension for pi: it asks the pitwall binary's hooks, as Claude Code's hooks do, and
// wakes an idle pi with the requests the user queues in the pane.
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import { spawn, spawnSync, type ChildProcess } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const requestsMessageType = "pitwall-requests";

function pitwallBinary(): string {
	if (process.env.PITWALL_BIN) return process.env.PITWALL_BIN;
	const built = join(dirname(fileURLToPath(import.meta.url)), "..", "build", "pitwall");
	return existsSync(built) ? built : "pitwall";
}

function processRecordsDir(): string {
	const runtime = process.env.XDG_RUNTIME_DIR;
	return join(runtime ? join(runtime, "pitwall") : join(tmpdir(), `pitwall-${process.getuid?.() ?? 0}`), "pi");
}

// kimiCodeSetting is key's value in the table of Kimi Code's config.toml, "" without one.
function kimiCodeSetting(table: string, key: string): string {
	let text = "";
	try {
		text = readFileSync(join(process.env.KIMI_CODE_HOME || join(homedir(), ".kimi-code"), "config.toml"), "utf8");
	} catch {
		return "";
	}
	let current = "";
	for (const line of text.split("\n").map((line) => line.trim())) {
		if (line.startsWith("[")) current = line;
		const found = current === table && line.match(/^(\w+)\s*=\s*"([^"]*)"/);
		if (found && found[1] === key) return found[2];
	}
	return "";
}

function runPitwall(args: string[], input: object): any {
	const result = spawnSync(pitwallBinary(), args, { input: JSON.stringify(input), encoding: "utf8" });
	const output = (result.stdout ?? "").trim();
	if (!output) return {};
	try {
		return JSON.parse(output);
	} catch {
		return { text: output };
	}
}

function resultText(content: any[]): string {
	return content.filter((block) => block.type === "text").map((block) => block.text).join("\n");
}

export default function (pi: ExtensionAPI) {
	// pi signs in to Kimi Code at kimi.com unless told otherwise; Kimi Code's own config knows the
	// account's region. pi reads the variable each time it signs in or refreshes.
	if (!process.env.KIMI_CODE_OAUTH_HOST) {
		const host = kimiCodeSetting('[providers."managed:kimi-code".oauth]', "oauth_host");
		if (host) process.env.KIMI_CODE_OAUTH_HOST = host;
	}
	// A pi started as a pitwall subagent keeps a steps file of its parent's session and has no session,
	// waiter or record of its own; the gate, given the variable, holds it to that file.
	const isSubagent = Boolean(process.env.PITWALL_SUBAGENT_FILE);
	let record = { sessionId: "", sessionFile: "", cwd: "", name: "", provider: "", state: "idle" };
	let waiter: ChildProcess | undefined;
	let waiterWanted = false;
	let stopHookActive = false;

	const recordFile = () => join(processRecordsDir(), `${process.pid}.json`);
	const updateRecord = (change: Partial<typeof record>) => {
		if (isSubagent) return;
		record = { ...record, ...change };
		mkdirSync(processRecordsDir(), { recursive: true });
		writeFileSync(recordFile() + ".writing", JSON.stringify(record));
		renameSync(recordFile() + ".writing", recordFile());
	};

	const hookInput = (ctx: ExtensionContext, event: string, extra: object = {}) => ({
		session_id: ctx.sessionManager.getSessionId(),
		hook_event_name: event,
		transcript_path: ctx.sessionManager.getSessionFile() ?? "",
		cwd: ctx.cwd,
		...extra,
	});

	// pitwall inbox-wait returns once the user queues something, and hands over plan comments
	// meanwhile; a pane that types requests into the pi it started needs none.
	const startWaiter = (sessionId: string) => {
		if (process.env.PITWALL_PANE_PASTES_REQUESTS || !waiterWanted) return;
		let output = "";
		waiter = spawn(pitwallBinary(), ["inbox-wait", sessionId], { stdio: ["ignore", "pipe", "ignore"] });
		waiter.stdout?.on("data", (chunk) => (output += chunk));
		waiter.on("exit", (code) => {
			waiter = undefined;
			if (code === 0 && output.trim()) {
				pi.sendMessage({ customType: requestsMessageType, content: output.trim(), display: true }, { triggerTurn: true, deliverAs: "steer" });
			}
			setTimeout(() => startWaiter(sessionId), code === 0 ? 0 : 1000);
		});
	};
	const stopWaiter = () => {
		waiterWanted = false;
		waiter?.kill();
		waiter = undefined;
	};

	pi.on("session_start", async (event, ctx) => {
		if (isSubagent) return;
		const sessionId = ctx.sessionManager.getSessionId();
		updateRecord({
			sessionId,
			sessionFile: ctx.sessionManager.getSessionFile() ?? "",
			cwd: ctx.sessionManager.getCwd(),
			name: ctx.sessionManager.getSessionName() ?? "",
			provider: ctx.model?.provider ?? "",
			state: "idle",
		});
		if (event.reason !== "reload") {
			const resumed = event.reason === "resume" || ctx.sessionManager.getEntries().some((entry: any) => entry.type === "message");
			const answer = runPitwall(["start", "--agent", "pi"], { session_id: sessionId, source: resumed ? "resume" : event.reason, cwd: ctx.cwd });
			if (answer.text) pi.sendMessage({ customType: "pitwall-start", content: answer.text, display: false }, { deliverAs: "nextTurn" });
		}
		waiterWanted = true;
		startWaiter(sessionId);
		// A pi that ends without session_shutdown mustn't leave its waiter taking the next requests.
		process.once("exit", stopWaiter);
	});

	pi.on("session_shutdown", async () => {
		stopWaiter();
		process.off("exit", stopWaiter);
		rmSync(recordFile(), { force: true });
	});

	pi.on("session_info_changed", async (event) => updateRecord({ name: event.name ?? "" }));
	pi.on("model_select", async (event) => updateRecord({ provider: event.model.provider }));
	pi.on("agent_start", async () => updateRecord({ state: "busy" }));
	pi.on("ui_prompt_start", async () => updateRecord({ state: "waiting" }));
	pi.on("ui_prompt_end", async (_event, ctx) => updateRecord({ state: ctx.isIdle() ? "idle" : "busy" }));
	pi.on("agent_settled", async () => {
		stopHookActive = false;
		updateRecord({ state: "idle" });
	});

	pi.on("tool_call", async (event, ctx) => {
		const answer = runPitwall(["gate", "--agent", "pi"], hookInput(ctx, "PreToolUse", { tool_name: event.toolName, tool_input: event.input }));
		const decision = answer.hookSpecificOutput;
		if (decision?.permissionDecision === "deny") return { block: true, reason: decision.permissionDecisionReason };
	});

	pi.on("tool_result", async (event, ctx) => {
		const answer = runPitwall(["gate", "--agent", "pi"], hookInput(ctx, "PostToolUse", {
			tool_name: event.toolName, tool_input: event.input, tool_output: resultText(event.content),
		}));
		const context = answer.hookSpecificOutput?.additionalContext;
		if (context) return { content: [...event.content, { type: "text", text: context }] };
	});

	pi.on("agent_before_settle", async (event, ctx) => {
		const answer = runPitwall(["gate", "--agent", "pi"], hookInput(ctx, "Stop", { stop_hook_active: stopHookActive }));
		if (answer.decision !== "block") return;
		stopHookActive = true;
		return {
			entries: [...event.entries, { type: "custom_message", customType: "pitwall-gate", content: answer.reason, display: false }],
			continue: true,
		};
	});
}
