// The host entry against the pitwall installed on this machine, in a state dir of its own.
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import type { ExperimentalHostWatchListener } from "@get-bb/plugin-sdk";
import { experimental_createHostEntryHarness } from "@get-bb/plugin-sdk/testing/host";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import entry, { pitwallBinary, pitwallEnvironment } from "../host";
import type { StatusJSON } from "../lib/pitwall";

const sessionId = "zz-test-bb-page";
const stateHome = mkdtempSync(join(tmpdir(), "pitwall-state-"));
const sessionFolder = join(stateHome, "pitwall", "github.com-zz-test-bb-page", sessionId);
const repo = mkdtempSync(join(tmpdir(), "repo-"));
let listener: ExperimentalHostWatchListener | null = null;
const harness = experimental_createHostEntryHarness(entry, {
  experimental_watch: (_options, onChange) => {
    listener = onChange;
    return { dispose: async () => {} };
  },
});

beforeAll(() => {
  process.env.XDG_STATE_HOME = stateHome;
  mkdirSync(sessionFolder, { recursive: true });
  writeFileSync(
    join(sessionFolder, "status.md"),
    "# Goal\nTry the page\n\n# Waiting on you\n- Which one?\n  - This\n  - That\n\n# Steps\n- [x] First\n- [>] Second\n",
  );
  spawnSync("git", ["init", "-q", repo]);
  writeFileSync(join(repo, "a.go"), "package a\n\nfunc Thing() {}\n");
  mkdirSync(join(repo, "sub"));
  writeFileSync(join(repo, "sub", "b.txt"), "hello\n");
  writeFileSync(join(repo, "blob.bin"), Buffer.from([0, 1, 2, 3]));
});

afterAll(() => harness.experimental_dispose());

describe("running pitwall", () => {
  it("finds the installed binary and drops the variables that would pick another session", () => {
    expect(pitwallBinary()).toMatch(/pitwall$/);
    const env = pitwallEnvironment({ PATH: "/bin", CLAUDE_CODE_SESSION_ID: "x", PITWALL_PANE_PASTES_REQUESTS: "1" });
    expect(env).toEqual({ PATH: "/bin" });
  });

  it("prints the session's status as JSON", async () => {
    const result = await harness.experimental_call("runPitwall", { cwd: repo, args: ["status", "--json", "--session", sessionId] });
    expect(result.exitCode, result.stderr).toBe(0);
    const status = JSON.parse(result.stdout) as StatusJSON;
    expect(status.sessionId).toBe(sessionId);
    expect(status.questions).toEqual([{ text: "Which one?", options: ["This", "That"] }]);
    expect(status.lines.find((line) => line.kind === "step" && line.state === ">")?.text).toContain("Second");
  });

  it("queues a request typed in the page, its @N followed by the item", async () => {
    const result = await harness.experimental_call("runPitwall", {
      cwd: repo,
      args: ["queue", "--session", sessionId],
      stdin: "@3 please",
    });
    expect(result.exitCode, result.stderr).toBe(0);
    const inbox = readFileSync(join(sessionFolder, "inbox"), "utf8");
    expect(inbox).toContain("@3");
    expect(inbox).toContain("This");
  });

  it("queues a comment on lines of a file", async () => {
    const result = await harness.experimental_call("runPitwall", {
      cwd: repo,
      args: ["queue", "--session", sessionId, "--line-text", "func Thing() {}", `${join(repo, "a.go")}:3`],
      stdin: "rename it",
    });
    expect(result.exitCode, result.stderr).toBe(0);
    expect(readFileSync(join(sessionFolder, "inbox"), "utf8")).toContain("a.go:3");
  });

  it("refuses a command the page doesn't run", async () => {
    const result = await harness.experimental_call("runPitwall", { cwd: repo, args: ["gate"] });
    expect(result.exitCode).toBe(2);
    expect(result.stderr).toContain("isn't one the page runs");
  });
});

describe("the project's files", () => {
  it("lists them, untracked ones too", async () => {
    const result = await harness.experimental_call("listFiles", { root: repo });
    expect(result).toEqual({ paths: ["a.go", "blob.bin", "sub/b.txt"], truncated: false });
  });

  it("reads a text file and says why it won't show another", async () => {
    expect(await harness.experimental_call("readFile", { path: join(repo, "sub", "b.txt") })).toEqual({ content: "hello\n" });
    expect(await harness.experimental_call("readFile", { path: join(repo, "blob.bin") })).toEqual({ content: null, reason: "binary" });
    expect(await harness.experimental_call("readFile", { path: join(repo, "none") })).toEqual({ content: null, reason: "missing" });
  });

  it("finds a definition and ignores what isn't a name", async () => {
    expect(await harness.experimental_call("findDefinitions", { root: repo, symbol: "Thing" })).toEqual({
      matches: [{ path: "a.go", line: 3, text: "func Thing() {}" }],
    });
    expect(await harness.experimental_call("findDefinitions", { root: repo, symbol: "a; rm -rf" })).toEqual({ matches: [] });
  });

  it("watches a folder and signals when it changes", async () => {
    expect(await harness.experimental_call("watch", { roots: [repo, join(repo, "missing")] })).toEqual({ watching: [repo] });
    await listener?.({ kind: "changed", changes: [{ path: join(repo, "a.go"), type: "update" }] });
    expect(harness.experimental_getSignals()).toEqual([{ signal: "folder-changed", payload: { roots: [repo] } }]);
  });
});
