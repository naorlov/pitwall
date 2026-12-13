// What the page and its sidebar read through the server, kept once for both and read again when a
// change in a watched folder of the machine it came from affects it.
import { useCallback, useEffect, useRef, useSyncExternalStore } from "react";
import { useRealtime, useRpc } from "@get-bb/plugin-sdk/app";
import type { Project, pageContract } from "../contract";
import { FOLDER_CHANGED_CHANNEL } from "../lib/channels";
import { affectsFile, affectsFileList, type FolderChange } from "../lib/folder-changes";
import { runPitwallInput } from "../lib/pitwall";

interface Entry {
  value?: unknown;
  error?: string;
  loading: boolean;
  /** Bumped to read the entry again. */
  stale: boolean;
  hostId: string | null;
}

/** Given what a read last gave, whether a change in a watched folder makes it stale. */
export type StaleTest<T> = (current: T | undefined) => (change: FolderChange) => boolean;

const entries = new Map<string, Entry>();
// A read with no entry here is never read again for a change.
const affectedBy = new Map<string, StaleTest<unknown>>();
const listeners = new Set<() => void>();
let generation = 0;

function notifyListeners() {
  generation++;
  for (const listener of listeners) listener();
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/**
 * Marks stale the reads from the host that the changes affect, or, when changes is null, every read
 * a change can affect.
 */
function invalidateAffected(hostId: string, changes: readonly FolderChange[] | null) {
  let marked = false;
  for (const [key, entry] of entries) {
    const affects = affectedBy.get(key);
    if (entry.hostId !== hostId || affects === undefined || entry.stale) continue;
    if (changes === null || changes.some(affects(entry.value))) {
      entry.stale = true;
      marked = true;
    }
  }
  if (marked) notifyListeners();
}

/** Marks what came from the host stale, so whatever shows it reads it again. */
export function invalidate(hostId: string | null) {
  for (const entry of entries.values()) {
    if (hostId === null || entry.hostId === hostId) entry.stale = true;
  }
  notifyListeners();
}

export interface LoadState<T> {
  data: T | undefined;
  error: string | undefined;
  loading: boolean;
}

/**
 * The value load gives for key, loaded once for every component that asks; null key loads nothing.
 * It is loaded again when a change in a watched folder affects it, as affects says.
 */
export function useCachedLoad<T>(
  key: string | null,
  hostId: string | null,
  load: () => Promise<T>,
  affects?: StaleTest<T>,
): LoadState<T> {
  useSyncExternalStore(subscribe, () => generation);
  if (key !== null) {
    if (affects === undefined) affectedBy.delete(key);
    else affectedBy.set(key, affects as StaleTest<unknown>);
  }
  const loadRef = useRef(load);
  loadRef.current = load;
  const entry = key === null ? undefined : entries.get(key);
  useEffect(() => {
    if (key === null) return;
    const current = entries.get(key);
    if (current !== undefined && (current.loading || !current.stale)) return;
    const next: Entry = { ...(current ?? { hostId }), loading: true, stale: false, hostId };
    entries.set(key, next);
    notifyListeners();
    loadRef.current().then(
      (value) => {
        entries.set(key, { value, loading: false, stale: entries.get(key)?.stale ?? false, hostId });
        notifyListeners();
      },
      (cause: unknown) => {
        const previous = entries.get(key);
        entries.set(key, {
          value: previous?.value,
          error: cause instanceof Error ? cause.message : String(cause),
          loading: false,
          stale: previous?.stale ?? false,
          hostId,
        });
        notifyListeners();
      },
    );
  }, [key, hostId, entry?.stale, entry === undefined]);
  return { data: entry?.value as T | undefined, error: entry?.error, loading: entry === undefined || entry.loading };
}

export type Rpc = ReturnType<typeof useRpc<typeof pageContract>>;

export function usePitwallRpc(): Rpc {
  return useRpc<typeof pageContract>();
}

/** Runs pitwall on the project's machine in its folder; rejects with what pitwall said when it fails. */
export async function runPitwall(rpc: Rpc, project: Project, args: string[], stdin?: string): Promise<string> {
  const result = await rpc.call("runPitwall", runPitwallInput(project, args, stdin));
  if (result.exitCode !== 0) {
    throw new Error(result.stderr.trim().replace(/^pitwall [a-z]+: /, "") || `pitwall ${args[0]} failed`);
  }
  return result.stdout;
}

export function useProjects(): LoadState<Project[]> {
  const rpc = usePitwallRpc();
  return useCachedLoad("projects", null, async () => (await rpc.call("projects", null)).projects);
}

/** A pitwall read printed as JSON, for the project's folder, read again when a change affects it, as affects says. */
export function usePitwallJSON<T>(
  project: Project | undefined,
  args: string[] | null,
  affects?: StaleTest<T>,
): LoadState<T> {
  const rpc = usePitwallRpc();
  const key = project === undefined || args === null ? null : `pitwall:${project.hostId}:${project.path}:${JSON.stringify(args)}`;
  return useCachedLoad<T>(key, project?.hostId ?? null, async () => JSON.parse(await runPitwall(rpc, project!, args!)) as T, affects);
}

export function useProjectFiles(project: Project | undefined): LoadState<{ paths: string[]; truncated: boolean }> {
  const rpc = usePitwallRpc();
  const key = project === undefined ? null : `files:${project.hostId}:${project.path}`;
  return useCachedLoad(
    key,
    project?.hostId ?? null,
    () => rpc.call("listFiles", { hostId: project!.hostId, root: project!.path }),
    project === undefined ? undefined : (listed) => affectsFileList(project.path, listed),
  );
}

export function useFileContent(project: Project | undefined, path: string | null) {
  const rpc = usePitwallRpc();
  const key = project === undefined || path === null ? null : `file:${project.hostId}:${path}`;
  return useCachedLoad(
    key,
    project?.hostId ?? null,
    () => rpc.call("readFile", { hostId: project!.hostId, path: path! }),
    path === null ? undefined : () => affectsFile(path),
  );
}

/** Keeps the host watching these folders while the component is mounted; a change in any reloads what it affects (useReloadOnFolderChange). */
export function useWatchFolders(project: Project | undefined, folders: readonly (string | null | undefined)[]) {
  const rpc = usePitwallRpc();
  const roots = [...new Set(folders.filter((root): root is string => typeof root === "string" && root !== ""))].sort();
  const rootsKey = roots.join("\n");
  useEffect(() => {
    if (project === undefined || roots.length === 0) return;
    const watch = () => void rpc.call("watch", { hostId: project.hostId, roots }).catch(() => {});
    watch();
    // The host drops a watch nobody renews.
    const timer = setInterval(watch, 60_000);
    return () => clearInterval(timer);
  }, [project?.hostId, rootsKey]);
}

/** Reads again what the page shows that a change in a watched folder of the project's machine affects. */
export function useReloadOnFolderChange(project: Project | undefined) {
  const lastRead = useRef(0);
  const pending = useRef<ReturnType<typeof setTimeout> | null>(null);
  // Gathered until the next read; null once the host has said anything may have changed.
  const changesSinceRead = useRef<FolderChange[] | null>([]);
  const onChanged = useCallback(
    (payload: unknown) => {
      const { hostId, changes } = payload as { hostId?: string; changes?: FolderChange[] | null };
      if (project === undefined || hostId !== project.hostId) return;
      if (changes == null) changesSinceRead.current = null;
      else changesSinceRead.current?.push(...changes);
      // At most once a second: an agent at work changes files in bursts.
      const wait = Math.max(0, lastRead.current + 1000 - Date.now());
      if (pending.current !== null) return;
      pending.current = setTimeout(() => {
        pending.current = null;
        lastRead.current = Date.now();
        const changed = changesSinceRead.current;
        changesSinceRead.current = [];
        invalidateAffected(project.hostId, changed);
      }, wait);
    },
    [project?.hostId],
  );
  useRealtime(FOLDER_CHANGED_CHANNEL, onChanged);
  useEffect(() => () => {
    if (pending.current !== null) clearTimeout(pending.current);
  }, []);
}
