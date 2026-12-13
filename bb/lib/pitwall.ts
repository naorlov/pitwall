// What pitwall's --json commands print (README.md, "Files"), and the arguments of the commands
// that act as a request typed in the pane does.

export interface SessionInfo {
  id: string;
  agent: string;
  title?: string;
  goal?: string;
  lastActive?: string;
  live: boolean;
  resumable: boolean;
  stepsDone: number;
  stepCount: number;
  questionCount: number;
}

export interface ChangedFile {
  path: string;
  counts: string;
  base?: string;
  source?: string;
  reviewed: boolean;
  diff?: string;
}

export interface CommitChanges {
  hash: string;
  subject: string;
  files: ChangedFile[];
  diff?: string;
}

export interface BranchRange {
  baseRef?: string;
  baseCommit?: string;
  missingRevision?: string;
  source?: string;
  sourceCommit?: string;
  exact?: boolean;
  /** Whether the range differs from the defaults. */
  chosen?: boolean;
}

export interface RepoChanges {
  root: string;
  startCommit?: string;
  branchRange?: BranchRange;
  files: ChangedFile[];
  commits: CommitChanges[];
}

export type ChangesScope = "since_review" | "uncommitted" | "commits" | "branch";

export interface ChangesJSON {
  scope: ChangesScope;
  sessionWorkingDirectory?: string;
  hiddenRepos: string[];
  repos: RepoChanges[];
}

/** The lines of a file a comment is on, as `pitwall queue` names them; lines count from 1. */
export interface CommentTarget {
  /** The file's absolute path. */
  file: string;
  first: number;
  last: number;
  firstLineText: string;
  /** Whether the lines are on a diff's old side. */
  old?: boolean;
  /** The revisions the diff compares, base..source. */
  rangeName?: string;
}

/** pitwall queue's arguments for a comment on target, as the JetBrains plugin passes them. */
export function lineCommentArgs(target: CommentTarget, sessionId: string): string[] {
  const args = ["queue", "--session", sessionId];
  if (target.old) args.push("--old");
  if (target.rangeName) args.push("--range", target.rangeName);
  args.push("--line-text", target.firstLineText);
  args.push(`${target.file}:${target.last > target.first ? `${target.first}-${target.last}` : target.first}`);
  return args;
}

/** The runPitwall call's input. bb's RPC refuses an undefined value, so stdin is left out when there is none. */
export function runPitwallInput(project: { hostId: string; path: string }, args: string[], stdin?: string) {
  return { hostId: project.hostId, cwd: project.path, args, ...(stdin === undefined ? {} : { stdin }) };
}

/** pitwall queue's arguments for a request typed in the page. */
export function requestArgs(sessionId: string): string[] {
  return ["queue", "--session", sessionId];
}

/** The revisions a diff of a file in the branch scope compares, as the pane names them; none in the others. */
export function branchRangeName(range: BranchRange | undefined): string | undefined {
  if (range?.baseRef === undefined) return undefined;
  return `${range.baseRef}..${range.source ?? "working-copy"}${range.exact ? " exact" : ""}`;
}

export function commitRangeName(hash: string): string {
  return `${hash}^..${hash}`;
}

/** The project folder in `pitwall paths <session>`'s output, which holds its plans, artifacts and Later list. */
export function pitwallProjectFolderIn(pathsOutput: string): string | null {
  for (const line of pathsOutput.split("\n")) {
    const match = /^project folder\s+(.+)$/.exec(line.trimEnd());
    if (match) return match[1];
  }
  return null;
}

/** A revision /base or /source offers: a branch, a jj bookmark, a tag or a recent commit, whose label is then its subject. */
export interface Revision {
  name: string;
  label: string;
}

/** The files on disk, as the source of a range names them. */
export const WORKING_COPY = "working-copy";

/**
 * What a revision menu lists for typed: as the pane's, the revisions whose name holds it, ignoring
 * case; then, unless one is named exactly that, what is typed, taken as a revision (a jj revset in a
 * jj repo) when picked.
 */
export function matchingRevisions(offered: readonly Revision[], typed: string): Revision[] {
  const wanted = typed.trim();
  const found = offered.filter((revision) => revision.name.toLowerCase().includes(wanted.toLowerCase()));
  if (wanted !== "" && !offered.some((revision) => revision.name === wanted)) found.push({ name: wanted, label: "as typed" });
  return found;
}

/** pitwall range's arguments for a change to the branch scope's range of the repo at root. */
export function rangeArgs(
  sessionId: string,
  root: string,
  change: { base: string } | { source: string } | { exact: boolean } | "swap" | "default",
): string[] {
  const args = ["range", "--session", sessionId];
  if (change === "swap") args.push("--swap");
  else if (change === "default") args.push("--default");
  else if ("base" in change) args.push("--base", change.base);
  else if ("source" in change) args.push("--source", change.source);
  else args.push(change.exact ? "--exact" : "--fork");
  args.push(root);
  return args;
}

/** The session the page opens with: the live one most recently active, else the newest. */
export function defaultSession(sessions: readonly SessionInfo[]): SessionInfo | undefined {
  return sessions.find((session) => session.live) ?? sessions[0];
}
