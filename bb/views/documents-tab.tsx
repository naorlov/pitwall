// Plans and artifacts: the list, and one of them with comments on its lines, its comment rounds,
// what changed since the last review and, for a plan under review, its decision.
import { useState } from "react";
import { Markdown } from "@get-bb/plugin-sdk/app";
import { toast } from "sonner";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import type { Project } from "../contract";
import {
  decidePlanArgs,
  lineCommentArgs,
  type ArtifactJSON,
  type DocumentJSON,
  type PlanJSON,
  type SessionInfo,
} from "../lib/pitwall";
import { fileReferences } from "../lib/references";
import { CodeView, type SendComment } from "./code";
import { invalidate, runPitwall, usePitwallJSON, usePitwallRpc, useProjectFiles } from "./store";
import { Chip, EmptyState, FileReferenceLinks, LoadedContent, SegmentedControl } from "./shared";

type Kind = "plans" | "artifacts";

function isPlan(document: DocumentJSON): document is PlanJSON {
  return "state" in document;
}

function stateLabel(document: DocumentJSON): string {
  if (isPlan(document)) {
    if (document.state === "under-review") return "under review";
    return `${document.state}${document.decidedNumber === undefined ? "" : ` as ${document.decidedNumber}`}`;
  }
  return (document as ArtifactJSON).archived ? "archived" : "";
}

export function DocumentsTab({
  kind,
  project,
  session,
  selected,
  onSelect,
  onOpenFile,
}: {
  kind: Kind;
  project: Project;
  session: SessionInfo | undefined;
  selected: string | null;
  onSelect: (name: string | null) => void;
  onOpenFile: (path: string, line: number | null) => void;
}) {
  const documents = usePitwallJSON<DocumentJSON[]>(project, session === undefined ? null : [kind, "--json", "--session", session.id]);
  if (session === undefined) return <EmptyState>No session chosen.</EmptyState>;
  const list = documents.data ?? [];
  const document = list.find((candidate) => candidate.name === selected);
  return (
    <div className="flex min-h-0 flex-1">
      <nav className="w-64 shrink-0 overflow-y-auto border-r border-border py-2">
        <LoadedContent
          loading={documents.loading && documents.data === undefined}
          error={documents.error}
          empty={documents.data !== undefined && list.length === 0 ? <p className="px-3 text-sm text-muted-foreground">None yet.</p> : undefined}
        >
          {list.map((candidate) => {
            const waiting = candidate.rounds.filter((round) => round.state !== "answered").length;
            return (
              <button
                key={candidate.file}
                type="button"
                onClick={() => onSelect(candidate.name)}
                className={cn(
                  "block w-full px-3 py-1.5 text-left text-sm hover:bg-state-hover",
                  candidate.name === selected && "bg-state-hover",
                )}
              >
                <div className="truncate">{candidate.title || candidate.name}</div>
                <div className="flex gap-2 text-xs text-muted-foreground">
                  <span>{stateLabel(candidate)}</span>
                  {isPlan(candidate) && candidate.openQuestions > 0 ? <span>{candidate.openQuestions} open questions</span> : null}
                  {waiting > 0 ? <span>{waiting} comments pending</span> : null}
                </div>
              </button>
            );
          })}
        </LoadedContent>
      </nav>
      <div className="min-h-0 min-w-0 flex-1 overflow-y-auto">
        {document === undefined ? (
          <div className="p-4">
            <EmptyState>Choose a {kind === "plans" ? "plan" : "artifact"}.</EmptyState>
          </div>
        ) : (
          <DocumentView key={document.file} document={document} project={project} session={session} onOpenFile={onOpenFile} />
        )}
      </div>
    </div>
  );
}

function DocumentView({
  document,
  project,
  session,
  onOpenFile,
}: {
  document: DocumentJSON;
  project: Project;
  session: SessionInfo;
  onOpenFile: (path: string, line: number | null) => void;
}) {
  const rpc = usePitwallRpc();
  const files = useProjectFiles(project);
  const [view, setView] = useState<"lines" | "rendered">("lines");
  const [line, setLine] = useState<number | null>(null);
  const plan = isPlan(document) ? document : null;
  const takesComments = plan ? plan.state === "under-review" : !(document as ArtifactJSON).archived;
  const lines = document.text.split("\n");
  const onComment: SendComment = async (range, comment) => {
    await runPitwall(
      rpc,
      project,
      lineCommentArgs({ file: document.file, first: range.first, last: range.last, firstLineText: lines[range.first - 1] ?? "" }, session.id),
      comment,
    );
    invalidate(project.hostId);
  };
  return (
    <div className="px-4 py-3">
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <h2 className="min-w-0 flex-1 truncate text-base font-semibold">{document.title || document.name}</h2>
        <Chip>{stateLabel(document) || "current"}</Chip>
        <SegmentedControl
          value={view}
          onChange={setView}
          options={[
            { value: "lines", label: "Lines" },
            { value: "rendered", label: "Rendered" },
          ]}
        />
      </div>
      {plan?.state === "under-review" ? <PlanDecisionBar project={project} session={session} plan={plan} /> : null}
      {document.changesSinceReviewed.length > 0 ? (
        <div className="mb-2 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
          <span>Changed since you reviewed it:</span>
          {document.changesSinceReviewed.map((change, index) => (
            <Chip
              key={index}
              onClick={() => {
                setView("lines");
                setLine(Math.max(1, change.lineNumber));
              }}
              title={change.kind === "removed" ? `Removed: ${change.old ?? ""}` : (change.new ?? "")}
              className={cn(change.kind === "added" && "text-emerald-600", change.kind === "removed" && "text-destructive")}
            >
              {change.kind === "removed" ? "−" : change.kind === "added" ? "+" : "~"}
              {change.lineNumber}
            </Chip>
          ))}
        </div>
      ) : null}
      {takesComments ? null : <p className="mb-2 text-xs text-muted-foreground">Comments are taken only while it's under review.</p>}
      {view === "lines" ? (
        <div className="overflow-hidden rounded-md border border-border">
          <CodeView path={`${document.name}.md`} content={document.text} line={line} onComment={takesComments ? onComment : undefined} />
        </div>
      ) : (
        <div className="rounded-md border border-border px-4 py-3">
          <Markdown content={document.text} />
        </div>
      )}
      <FileReferenceLinks references={fileReferences(document.text, project.path, files.data?.paths ?? [])} onOpen={onOpenFile} />
      {document.rounds.length > 0 ? (
        <section className="mt-4">
          <h3 className="mb-1 text-sm font-semibold">Comments</h3>
          <ul className="flex flex-col gap-1 text-sm">
            {document.rounds.map((round) => (
              <li key={round.number} className="rounded border border-border px-2 py-1">
                <div className="flex gap-2 text-xs text-muted-foreground">
                  <span>{round.number}</span>
                  <span className={cn(round.state === "answering" && "text-amber-600", round.state === "waiting" && "text-sky-600")}>{round.state}</span>
                </div>
                <div className="whitespace-pre-wrap break-words">{round.comment}</div>
              </li>
            ))}
          </ul>
        </section>
      ) : null}
    </div>
  );
}

function PlanDecisionBar({ project, session, plan }: { project: Project; session: SessionInfo; plan: PlanJSON }) {
  const rpc = usePitwallRpc();
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const decide = async (decision: "approve" | "reject" | "stash") => {
    setBusy(true);
    try {
      await runPitwall(rpc, project, decidePlanArgs(session.id, decision, plan.name, note));
      toast.success(`${plan.name}: ${decision === "approve" ? "approved" : decision === "reject" ? "rejected" : "stashed"}`);
      setNote("");
      invalidate(project.hostId);
    } catch (cause) {
      toast.error(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="mb-3 flex flex-wrap items-center gap-2 rounded-md border border-border bg-card px-3 py-2">
      <Input value={note} onChange={(event) => setNote(event.target.value)} placeholder="A note for the agent (optional)" className="h-7 min-w-48 flex-1 text-sm" />
      <Button size="sm" disabled={busy} onClick={() => void decide("approve")}>
        Approve
      </Button>
      <Button size="sm" variant="outline" disabled={busy} onClick={() => void decide("reject")}>
        Reject
      </Button>
      <Button size="sm" variant="ghost" disabled={busy} onClick={() => void decide("stash")}>
        Stash for later
      </Button>
    </div>
  );
}
