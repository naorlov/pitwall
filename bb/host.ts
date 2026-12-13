// The host entry: runs on the machine whose files the page shows. It runs pitwall, lists and reads
// the project's files, searches them for definitions, and watches folders for the page to refresh.
import { spawn } from "node:child_process";
import { existsSync } from "node:fs";
import { readFile, realpath, stat } from "node:fs/promises";
import { homedir } from "node:os";
import { isAbsolute, join, relative } from "node:path";
import type { ExperimentalHostWatchChange } from "@get-bb/plugin-sdk/host";
import { experimental_defineHostEntry } from "@get-bb/plugin-sdk/host";
import { hostContract, hostSignals, type CommandResult } from "./contract.js";
import { pitwallRefusalReason } from "./lib/commands.js";
import { definitionPatterns, parseRgMatches, symbolPattern } from "./lib/definitions.js";
import { kindOfPath, type FolderChange } from "./lib/folder-changes.js";

// Host RPC output is capped at 8 MiB; the rest of the reply needs some room.
const MAX_STDOUT = 7 * 1024 * 1024;
const MAX_STDERR = 64 * 1024;
const MAX_FILE = 2 * 1024 * 1024;
const MAX_LISTED_FILES = 50_000;
// A watch nobody has asked for again in this long is dropped, so a closed page lets the worker stop.
const WATCH_TTL_MS = 3 * 60_000;
// More changes than this in one delivery are signalled as a change to everything.
const MAX_SIGNALLED_CHANGES = 200;

const ignoredWhileWatching = [
  ".git/objects",
  ".git/lfs",
  ".jj/repo/store",
  ".jj/repo/op_store",
  "node_modules",
  "build",
  "dist",
  "target",
  ".venv",
  "__pycache__",
];

export function pitwallBinary(): string {
  const configured = process.env.PITWALL_BIN;
  if (configured) return configured;
  const installed = join(homedir(), ".claude", "bin", "pitwall");
  return existsSync(installed) ? installed : "pitwall";
}

/** The environment pitwall runs in: without the variables that would make it act for another session. */
export function pitwallEnvironment(env: NodeJS.ProcessEnv = process.env): NodeJS.ProcessEnv {
  const cleaned = { ...env };
  delete cleaned.CLAUDE_CODE_SESSION_ID;
  delete cleaned.KIMI_CODE_SESSION_ID;
  delete cleaned.PITWALL_PANE_PASTES_REQUESTS;
  return cleaned;
}

export function runCommand(
  command: string,
  args: readonly string[],
  options: { cwd: string; stdin?: string; timeoutMs: number; signal?: AbortSignal; env?: NodeJS.ProcessEnv },
): Promise<CommandResult> {
  return new Promise((resolve) => {
    const child = spawn(command, args, { cwd: options.cwd, env: options.env ?? process.env, signal: options.signal });
    const stdout: Buffer[] = [];
    const stderr: Buffer[] = [];
    let stdoutBytes = 0;
    let stderrBytes = 0;
    let tooLong = false;
    const timer = setTimeout(() => child.kill("SIGTERM"), options.timeoutMs);
    child.stdout.on("data", (chunk: Buffer) => {
      stdoutBytes += chunk.length;
      if (stdoutBytes > MAX_STDOUT) {
        tooLong = true;
        child.kill("SIGTERM");
        return;
      }
      stdout.push(chunk);
    });
    child.stderr.on("data", (chunk: Buffer) => {
      if (stderrBytes < MAX_STDERR) stderr.push(chunk);
      stderrBytes += chunk.length;
    });
    const finish = (exitCode: number, extra = "") => {
      clearTimeout(timer);
      resolve({
        exitCode,
        stdout: tooLong ? "" : Buffer.concat(stdout).toString("utf8"),
        stderr: Buffer.concat(stderr).toString("utf8") + extra,
      });
    };
    child.on("error", (error) => finish(127, `${command}: ${error.message}`));
    child.on("close", (code) => finish(code ?? 1, tooLong ? `${command}: its output passed ${MAX_STDOUT} bytes` : ""));
    child.stdin.on("error", () => {});
    child.stdin.end(options.stdin ?? "");
  });
}

async function listFiles(root: string, signal: AbortSignal) {
  let result = await runCommand("git", ["-C", root, "ls-files", "-co", "--exclude-standard", "-z"], {
    cwd: root,
    timeoutMs: 20_000,
    signal,
  });
  let separator = "\0";
  if (result.exitCode !== 0) {
    result = await runCommand("rg", ["--files", "--hidden", "-g", "!.git", "-g", "!.jj"], { cwd: root, timeoutMs: 20_000, signal });
    separator = "\n";
  }
  if (result.exitCode !== 0) throw new Error(result.stderr.trim() || `can't list the files of ${root}`);
  const paths = result.stdout.split(separator).filter((path) => path !== "");
  paths.sort();
  return { paths: paths.slice(0, MAX_LISTED_FILES), truncated: paths.length > MAX_LISTED_FILES };
}

async function readTextFile(path: string) {
  if (!isAbsolute(path)) throw new Error(`not an absolute path: ${path}`);
  const info = await stat(path).catch(() => null);
  if (info === null || !info.isFile()) return { content: null, reason: "missing" as const };
  if (info.size > MAX_FILE) return { content: null, reason: "too-large" as const };
  const bytes = await readFile(path);
  if (bytes.subarray(0, 8000).includes(0)) return { content: null, reason: "binary" as const };
  return { content: bytes.toString("utf8") };
}

async function findDefinitions(root: string, symbol: string, signal: AbortSignal) {
  if (!symbolPattern.test(symbol)) return { matches: [] };
  const args = ["--json", "-n", "--max-count", "20", "-g", "!node_modules", "-g", "!vendor", "-g", "!dist"];
  for (const pattern of definitionPatterns(symbol)) args.push("-e", pattern);
  args.push(root);
  const result = await runCommand("rg", args, { cwd: root, timeoutMs: 15_000, signal });
  // rg exits 1 when nothing matched.
  if (result.exitCode > 1) throw new Error(result.stderr.trim() || "rg failed");
  return { matches: parseRgMatches(result.stdout, root, 50) };
}

/**
 * The changes in root that the page may show: a ref that moved, or a file git doesn't ignore. The
 * rest is git's and jj's own bookkeeping, which the page's reads cause themselves, and ignored files such
 * as Claude's transcripts.
 */
async function changesThePageMayShow(
  root: string,
  realRoot: string,
  changes: readonly ExperimentalHostWatchChange[],
): Promise<FolderChange[]> {
  const history: FolderChange[] = [];
  const files: FolderChange[] = [];
  for (const change of changes) {
    // The watcher may give the path with the root's symlinks resolved; the page knows it by the root.
    const path = change.path.startsWith(`${realRoot}/`) ? root + change.path.slice(realRoot.length) : change.path;
    const kind = kindOfPath(relative(root, path));
    if (kind === "history") history.push({ path, type: change.type });
    if (kind === "file") files.push({ path, type: change.type });
  }
  if (files.length === 0 || !existsSync(join(root, ".git"))) return [...history, ...files];
  const ignored = await gitIgnored(root, files.map((file) => relative(root, file.path)));
  return [...history, ...files.filter((file) => !ignored.has(relative(root, file.path)))];
}

async function gitIgnored(root: string, paths: readonly string[]): Promise<Set<string>> {
  const result = await runCommand("git", ["-C", root, "check-ignore", "--stdin", "-z"], {
    cwd: root,
    stdin: paths.map((path) => `${path}\0`).join(""),
    timeoutMs: 10_000,
  });
  // 1 when none is ignored; anything else but 0 is git failing, and then every path counts.
  if (result.exitCode !== 0) return new Set();
  return new Set(result.stdout.split("\0").filter((path) => path !== ""));
}

interface Watch {
  dispose(): Promise<void>;
  renewedAt: number;
}

const watches = new Map<string, Watch>();
let sweeper: ReturnType<typeof setInterval> | null = null;

async function sweepWatches(now = Date.now()) {
  for (const [root, watch] of watches) {
    if (now - watch.renewedAt > WATCH_TTL_MS) {
      watches.delete(root);
      await watch.dispose().catch(() => {});
    }
  }
  if (watches.size === 0 && sweeper !== null) {
    clearInterval(sweeper);
    sweeper = null;
  }
}

export default experimental_defineHostEntry({
  contract: hostContract,
  experimental_signals: hostSignals,
  handlers: {
    runPitwall: async ({ cwd, args, stdin }, context) => {
      const refused = pitwallRefusalReason(args);
      if (refused !== null) return { exitCode: 2, stdout: "", stderr: refused };
      return runCommand(pitwallBinary(), args, {
        cwd,
        stdin,
        timeoutMs: 25_000,
        signal: context.signal,
        env: pitwallEnvironment(),
      });
    },
    listFiles: ({ root }, context) => listFiles(root, context.signal),
    readFile: ({ path }) => readTextFile(path),
    findDefinitions: ({ root, symbol }, context) => findDefinitions(root, symbol, context.signal),
    watch: async ({ roots }, context) => {
      const now = Date.now();
      for (const root of roots) {
        const existing = watches.get(root);
        if (existing !== undefined) {
          existing.renewedAt = now;
          continue;
        }
        const info = await stat(root).catch(() => null);
        if (info === null || !info.isDirectory()) continue;
        const realRoot = await realpath(root).catch(() => root);
        const subscription = await context.experimental_watch(
          { rootPath: root, ignoredPaths: ignoredWhileWatching, debounceMs: 300, maxWaitMs: 2000 },
          async (event) => {
            if (event.kind === "watch-error") return;
            // null: the watcher lost track, so anything may have changed.
            const changes = event.kind === "rescan-required" ? null : await changesThePageMayShow(root, realRoot, event.changes);
            if (changes !== null && changes.length === 0) return;
            const signalled = changes === null || changes.length > MAX_SIGNALLED_CHANGES ? null : changes;
            await context.experimental_emitSignal("folder-changed", { roots: [root], changes: signalled }).catch(() => {});
          },
        );
        watches.set(root, { dispose: () => subscription.dispose(), renewedAt: now });
      }
      if (sweeper === null) sweeper = setInterval(() => void sweepWatches(), 60_000);
      return { watching: [...watches.keys()] };
    },
  },
  dispose: async () => {
    if (sweeper !== null) clearInterval(sweeper);
    sweeper = null;
    await Promise.all([...watches.values()].map((watch) => watch.dispose().catch(() => {})));
    watches.clear();
  },
});
