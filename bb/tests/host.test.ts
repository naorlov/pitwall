// The host entry against the pitwall built from this tree, in a state dir of its own.
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, realpathSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import type { ExperimentalHostWatchListener } from "@get-bb/plugin-sdk";
import { experimental_createHostEntryHarness } from "@get-bb/plugin-sdk/testing/host";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import entry, { pitwallBinary, pitwallEnvironment } from "../host";
import type { ChangesJSON, Revision } from "../lib/pitwall";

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

const git = (...args: string[]) =>
  spawnSync("git", ["-C", repo, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", ...args], { encoding: "utf8" });

beforeAll(() => {
  const built = join(stateHome, "pitwall-bin");
  const build = spawnSync("go", ["build", "-o", built, "./cmd/pitwall"], { cwd: join(import.meta.dirname, "..", ".."), encoding: "utf8" });
  if (build.status !== 0) throw new Error(build.stderr);
  process.env.PITWALL_BIN = built;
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
  git("add", "a.go");
  git("commit", "-q", "-m", "First");
  git("branch", "feature");
}, 120_000);

afterAll(() => harness.experimental_dispose());

describe("running pitwall", () => {
  it("finds the binary and drops the variables that would pick another session", () => {
    expect(pitwallBinary()).toMatch(/pitwall-bin$/);
    const env = pitwallEnvironment({ PATH: "/bin", CLAUDE_CODE_SESSION_ID: "x", PITWALL_PANE_PASTES_REQUESTS: "1" });
    expect(env).toEqual({ PATH: "/bin" });
  });

  it("queues a request typed in the page", async () => {
    const result = await harness.experimental_call("runPitwall", {
      cwd: repo,
      args: ["queue", "--session", sessionId],
      stdin: "look at the parser",
    });
    expect(result.exitCode, result.stderr).toBe(0);
    expect(readFileSync(join(sessionFolder, "inbox"), "utf8")).toContain("look at the parser");
  });

  it("lists the revisions a range can take, and changes the session's range as the pane does", async () => {
    const offered = await harness.experimental_call("runPitwall", { cwd: repo, args: ["revisions", "--json", "--side", "source", repo] });
    expect(offered.exitCode, offered.stderr).toBe(0);
    const names = (JSON.parse(offered.stdout) as Revision[]).map((revision) => revision.name);
    expect(names[0]).toBe("working-copy");
    expect(names).toContain("feature");

    const chosen = await harness.experimental_call("runPitwall", { cwd: repo, args: ["range", "--session", sessionId, "--base", "feature", "--exact", repo] });
    expect(chosen.exitCode, chosen.stderr).toBe(0);
    expect(readFileSync(join(sessionFolder, "ranges"), "utf8")).toContain("feature");

    const reset = await harness.experimental_call("runPitwall", { cwd: repo, args: ["range", "--session", sessionId, "--default", repo] });
    expect(reset.exitCode, reset.stderr).toBe(0);
    expect(readFileSync(join(sessionFolder, "ranges"), "utf8")).not.toContain("feature");
  });

  it("reads the session's changes as JSON", async () => {
    const result = await harness.experimental_call("runPitwall", { cwd: repo, args: ["changes", "--json", "--scope", "branch", "--session", sessionId] });
    expect(result.exitCode, result.stderr).toBe(0);
    expect((JSON.parse(result.stdout) as ChangesJSON).scope).toBe("branch");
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
    for (const args of [["gate"], ["status", "--json", "--session", sessionId]]) {
      const result = await harness.experimental_call("runPitwall", { cwd: repo, args });
      expect(result.exitCode).toBe(2);
      expect(result.stderr).toContain("isn't one the page runs");
    }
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

  it("watches a folder and signals the changes the page may show, and only those", async () => {
    writeFileSync(join(repo, ".gitignore"), "*.log\n");
    expect(await harness.experimental_call("watch", { roots: [repo, join(repo, "missing")] })).toEqual({ watching: [repo] });
    const signalsAfter = async (changes: { path: string; type: "create" | "delete" | "update" }[]) => {
      const before = harness.experimental_getSignals().length;
      await listener?.({ kind: "changed", changes });
      return harness.experimental_getSignals().slice(before);
    };
    expect(await signalsAfter([{ path: join(repo, "a.go"), type: "update" }])).toEqual([
      { signal: "folder-changed", payload: { roots: [repo], changes: [{ path: join(repo, "a.go"), type: "update" }] } },
    ]);
    // What git does on its own whenever it runs, and a file it ignores, change nothing the page shows.
    expect(
      await signalsAfter([
        { path: join(repo, ".git/fsmonitor--daemon/cookies/1234-5"), type: "create" },
        { path: join(repo, ".git/index"), type: "update" },
        { path: join(repo, ".git/refs/heads/main.lock"), type: "create" },
        { path: join(repo, "run.log"), type: "update" },
      ]),
    ).toEqual([]);
    expect(await signalsAfter([{ path: join(repo, ".git/refs/heads/main"), type: "update" }])).toEqual([
      { signal: "folder-changed", payload: { roots: [repo], changes: [{ path: join(repo, ".git/refs/heads/main"), type: "update" }] } },
    ]);
    // macOS's temporary folder is behind a symlink, which the watcher resolves.
    expect(await signalsAfter([{ path: join(realpathSync(repo), "sub", "c.go"), type: "create" }])).toEqual([
      { signal: "folder-changed", payload: { roots: [repo], changes: [{ path: join(repo, "sub", "c.go"), type: "create" }] } },
    ]);
    const before = harness.experimental_getSignals().length;
    await listener?.({ kind: "rescan-required" });
    expect(harness.experimental_getSignals().slice(before)).toEqual([{ signal: "folder-changed", payload: { roots: [repo], changes: null } }]);
  });
});
