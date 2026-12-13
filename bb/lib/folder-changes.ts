// Which changes in a watched folder each of the page's reads depends on. Git and jj rewrite their
// own files whenever they run, the page's own reads among them, so inside .git and .jj only a moved
// ref or a new jj operation counts.

export type FolderChangeType = "create" | "delete" | "update";

export interface FolderChange {
  path: string;
  type: FolderChangeType;
}

/**
 * What a changed path is: inside .git or .jj, a ref that moved or a new jj operation ("history"), or the
 * tool's own bookkeeping, such as git's index, its locks and fsmonitor's cookies ("internal"); anywhere else,
 * a file ("file").
 */
export function kindOfPath(path: string): "history" | "internal" | "file" {
  const parts = path.split("/");
  const at = parts.findIndex((part) => part === ".git" || part === ".jj");
  if (at < 0) return "file";
  const inner = parts.slice(at + 1);
  if (inner.length === 0 || inner[inner.length - 1].endsWith(".lock")) return "internal";
  if (parts[at] === ".git") return inner.join("/") === "HEAD" || inner.join("/") === "packed-refs" || inner[0] === "refs" ? "history" : "internal";
  return inner[0] === "repo" && inner[1] === "op_heads" && inner.length > 2 ? "history" : "internal";
}

export function within(path: string, folder: string): boolean {
  return path === folder || path.startsWith(folder.endsWith("/") ? folder : `${folder}/`);
}

/**
 * The project's file list, as listed: a file added to it or removed from it. The watcher keeps only
 * the last change to a path in a delivery, so a file created and then written comes as an update,
 * and an editor's save that replaces the file as a create; whether the path is listed tells which.
 */
export function affectsFileList(root: string, listed: { paths: readonly string[]; truncated: boolean } | undefined) {
  let known: Set<string> | null = null;
  return (change: FolderChange) => {
    if (!within(change.path, root) || kindOfPath(change.path) !== "file") return false;
    if (listed === undefined || listed.truncated) return change.type !== "update";
    known ??= pathsAndTheirFolders(listed.paths);
    const isKnown = known.has(change.path.slice(root.length).replace(/^\//, ""));
    return change.type === "delete" ? isKnown : !isKnown;
  };
}

function pathsAndTheirFolders(paths: readonly string[]): Set<string> {
  const known = new Set<string>([""]);
  for (const path of paths) {
    for (let end = path.indexOf("/"); end >= 0; end = path.indexOf("/", end + 1)) known.add(path.slice(0, end));
    known.add(path);
  }
  return known;
}

/** A file shown: that file. */
export function affectsFile(path: string) {
  return (change: FolderChange) => change.path === path;
}

/** The session list: a session's status file, which gives its goal and progress. */
export function affectsSessionList(change: FolderChange): boolean {
  return change.path.endsWith("/status.md");
}

// The session's status file stands for its transcript, which git ignores: the session writes it as
// it goes, and so a repo it starts changing shows within a step.
const changesTabSessionFiles = ["reviewed", "ranges", "range-reviewed", "repos", "hidden-repos", "status.md"];

/**
 * The session's Changes: a file or a ref in one of its repos, or what pitwall keeps for the session
 * about them, its reviews, ranges and repos.
 */
export function affectsChangesTab(sessionId: string, repoRoots: readonly string[]) {
  return (change: FolderChange) => {
    if (repoRoots.some((root) => within(change.path, root))) return true;
    const marker = `/${sessionId}/`;
    const at = change.path.lastIndexOf(marker);
    return at >= 0 && changesTabSessionFiles.includes(change.path.slice(at + marker.length).split("/")[0]);
  };
}

/** The revisions a repo offers as base or source: its refs. */
export function affectsRevisions(root: string) {
  return (change: FolderChange) => within(change.path, root) && kindOfPath(change.path) === "history";
}
