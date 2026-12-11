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

export type StatusLineKind = "goal" | "blank" | "waitingHeading" | "question" | "option" | "step" | "fold" | "subagent";

export interface StatusLine {
  kind: StatusLineKind;
  text: string;
  number?: number;
  state?: string;
  contradicted?: boolean;
  foldKey?: string;
  marginNote?: string;
  subagent?: string;
  subagentFileWritten?: string;
}

export interface StatusJSON {
  sessionId: string;
  statusFile: string;
  progress: string;
  contradictions: string[];
  questions: { text: string; options: string[] }[];
  lines: StatusLine[];
  queued: string[];
}

export interface Reply {
  question: string;
  text: string;
  dismissed: boolean;
}

export interface Round {
  number: number;
  comment: string;
  line: string;
  state: "waiting" | "answering" | "answered";
  written: string;
  handedOver?: string;
  answered?: string;
}

export interface CommentableLine {
  lineNumber: number;
  lastLineNumber: number;
  text: string;
  number: number;
}

export interface ChangeSinceReview {
  kind: "added" | "removed" | "changed";
  old?: string;
  new?: string;
  lineNumber: number;
}

export interface DocumentJSON {
  name: string;
  file: string;
  title: string;
  text: string;
  owner?: string;
  commentableLines: CommentableLine[];
  rounds: Round[];
  reviewedText?: string;
  changesSinceReviewed: ChangeSinceReview[];
}

export interface PlanJSON extends DocumentJSON {
  state: "under-review" | "approved" | "rejected";
  decidedNumber?: number;
  openQuestions: number;
  thoughts?: string;
}

export interface ArtifactJSON extends DocumentJSON {
  archived?: boolean;
  versions?: { time: string; text?: string }[];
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

export interface LaterItem {
  file: string;
  title: string;
  text: string;
  stashedPlan?: string;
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

/** pitwall queue's arguments for a request typed in the page, its @N numbered with these folds open. */
export function requestArgs(sessionId: string, openFolds: readonly string[]): string[] {
  return ["queue", "--session", sessionId, ...openFolds.flatMap((key) => ["--open", key])];
}

export function decidePlanArgs(sessionId: string, decision: "approve" | "reject" | "stash", name: string, note: string): string[] {
  const args = ["plan", decision, "--session", sessionId];
  if (note.trim() !== "") args.push("--note", note.trim());
  args.push(name);
  return args;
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

/** The session the page opens with: the live one most recently active, else the newest. */
export function defaultSession(sessions: readonly SessionInfo[]): SessionInfo | undefined {
  return sessions.find((session) => session.live) ?? sessions[0];
}
