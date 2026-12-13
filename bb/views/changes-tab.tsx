// The session's changes as the pane's Changes tab scopes them, each file's diff with comments on
// its lines: on the new side, or the old with (old), and the revisions it compares where the pane
// names them. In the branch scope each repo's base and source are picked above the list.
import { useState } from "react";
import { cn, formatHomePathForDisplay } from "@/lib/utils";
import { Icon } from "@/components/ui/icon";
import type { Project } from "../contract";
import { affectsChangesTab } from "../lib/folder-changes";
import { patchLineText, splitPatch } from "../lib/patch";
import {
  branchRangeName,
  commitRangeName,
  lineCommentArgs,
  type ChangesJSON,
  type ChangesScope,
  type SessionInfo,
} from "../lib/pitwall";
import { DiffView, type SendComment } from "./code";
import { RangeBar } from "./range-bar";
import { invalidate, runPitwall, usePitwallJSON, usePitwallRpc, useWatchFolders } from "./store";
import { Chip, EmptyState, LoadedContent, SegmentedControl } from "./shared";

const scopes: readonly { value: ChangesScope; label: string }[] = [
  { value: "since_review", label: "Since review" },
  { value: "uncommitted", label: "Uncommitted" },
  { value: "commits", label: "Commits" },
  { value: "branch", label: "Branch" },
];

/** A diff of one file, and what a comment on its lines names. */
interface ShownDiff {
  key: string;
  root: string;
  path: string;
  patch: string;
  rangeName?: string;
  heading: string;
}

const chosenScopes = new Map<string, ChangesScope>();

export function ChangesTab({
  project,
  session,
  onOpenFile,
}: {
  project: Project;
  session: SessionInfo | undefined;
  onOpenFile: (path: string, line: number | null) => void;
}) {
  const [scope, setScopeState] = useState<ChangesScope>(() => (session && chosenScopes.get(session.id)) || "uncommitted");
  const setScope = (next: ChangesScope) => {
    if (session) chosenScopes.set(session.id, next);
    setScopeState(next);
  };
  const changes = usePitwallJSON<ChangesJSON>(
    project,
    session === undefined ? null : ["changes", "--json", "--scope", scope, "--session", session.id],
    session === undefined ? undefined : (shown) => affectsChangesTab(session.id, [project.path, ...(shown?.repos.map((repo) => repo.root) ?? [])]),
  );
  const [selected, setSelected] = useState<string | null>(null);
  const rpc = usePitwallRpc();
  // The session may change repos other than the project, such as ~/.claude.
  useWatchFolders(project, changes.data?.repos.map((repo) => repo.root) ?? []);
  if (session === undefined) return <EmptyState>No session chosen.</EmptyState>;

  const diffs: ShownDiff[] = [];
  const list: { heading: string; entries: { key: string; label: string; counts?: string; reviewed?: boolean }[] }[] = [];
  for (const repo of changes.data?.repos ?? []) {
    const where = formatHomePathForDisplay(repo.root);
    if (scope === "commits") {
      for (const commit of repo.commits) {
        const entries = splitPatch(commit.diff ?? "").map((file) => {
          const key = `${repo.root}@${commit.hash}:${file.path}`;
          diffs.push({ key, root: repo.root, path: file.path, patch: file.patch, rangeName: commitRangeName(commit.hash), heading: `${commit.hash} ${commit.subject}` });
          const counts = commit.files.find((changed) => changed.path === file.path)?.counts;
          return { key, label: file.path, counts };
        });
        list.push({ heading: `${where} · ${commit.hash} ${commit.subject}`, entries });
      }
    } else if (repo.files.length > 0) {
      const rangeName = scope === "branch" ? branchRangeName(repo.branchRange) : undefined;
      list.push({
        heading: where,
        entries: repo.files.map((file) => {
          const key = `${repo.root}:${file.path}`;
          diffs.push({ key, root: repo.root, path: file.path, patch: file.diff ?? "", rangeName, heading: where });
          return { key, label: file.path, counts: file.counts, reviewed: file.reviewed };
        }),
      });
    }
  }
  const shown = diffs.find((diff) => diff.key === selected) ?? diffs[0];

  const onComment = (diff: ShownDiff): SendComment => async (lines, comment) => {
    const file = `${diff.root}/${diff.path}`;
    const firstLineText = patchLineText(diff.patch, lines.first, lines.old) ?? "";
    await runPitwall(
      rpc,
      project,
      lineCommentArgs({ file, first: lines.first, last: lines.last, firstLineText, old: lines.old, rangeName: diff.rangeName }, session.id),
      comment,
    );
    invalidate(project.hostId);
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex items-center gap-3 border-b border-border px-4 py-2">
        <SegmentedControl value={scope} onChange={(next) => { setScope(next); setSelected(null); }} options={scopes} />
        {changes.data?.hiddenRepos.length ? (
          <span className="text-xs text-muted-foreground">{changes.data.hiddenRepos.length} repos hidden in the pane</span>
        ) : null}
      </div>
      {scope === "branch" && changes.data !== undefined ? (
        <div className="flex flex-col gap-1 border-b border-border px-4 py-2">
          {changes.data.repos.map((repo) =>
            repo.branchRange === undefined ? null : (
              <RangeBar key={repo.root} project={project} sessionId={session.id} root={repo.root} range={repo.branchRange} />
            ),
          )}
        </div>
      ) : null}
      <div className="flex min-h-0 flex-1">
        <nav className="w-72 shrink-0 overflow-y-auto border-r border-border py-2 text-sm">
          <LoadedContent
            loading={changes.loading && changes.data === undefined}
            error={changes.error}
            empty={changes.data !== undefined && diffs.length === 0 ? <p className="px-3 text-muted-foreground">No changes in this scope.</p> : undefined}
          >
            {list.map((group) => (
              <div key={group.heading} className="mb-2">
                <div className="truncate px-3 py-1 text-xs font-semibold text-muted-foreground" title={group.heading}>
                  {group.heading}
                </div>
                {group.entries.map((entry) => (
                  <button
                    key={entry.key}
                    type="button"
                    onClick={() => setSelected(entry.key)}
                    className={cn(
                      "flex w-full items-center gap-2 px-3 py-0.5 text-left font-mono text-xs hover:bg-state-hover",
                      shown?.key === entry.key && "bg-state-hover",
                    )}
                  >
                    <span className={cn("min-w-0 flex-1 truncate", entry.reviewed && "text-muted-foreground")} title={entry.label}>
                      {entry.label}
                    </span>
                    {entry.counts ? <span className="shrink-0 text-muted-foreground">{entry.counts}</span> : null}
                  </button>
                ))}
              </div>
            ))}
          </LoadedContent>
        </nav>
        <div className="min-h-0 min-w-0 flex-1 overflow-y-auto">
          {shown === undefined ? null : (
            <div className="px-4 py-3">
              <div className="mb-2 flex items-center gap-2">
                <button
                  type="button"
                  className="min-w-0 truncate font-mono text-sm hover:underline"
                  title="Open the file"
                  onClick={() => {
                    const firstNewLine = /^@@ -\d+(?:,\d+)? \+(\d+)/m.exec(shown.patch)?.[1];
                    if (shown.root === project.path) onOpenFile(shown.path, firstNewLine ? Number(firstNewLine) : null);
                  }}
                >
                  <Icon name="FileText" className="mr-1 inline size-3.5" />
                  {shown.path}
                </button>
                {shown.rangeName ? <Chip>{shown.rangeName}</Chip> : null}
              </div>
              {shown.patch.trim() === "" ? (
                <EmptyState>No diff to show.</EmptyState>
              ) : (
                <div className="overflow-hidden rounded-md border border-border">
                  <DiffView key={shown.key} patch={shown.patch} path={shown.path} onComment={onComment(shown)} />
                </div>
              )}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
