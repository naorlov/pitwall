// The session's status as the pane shows it, @N on each item, and a box to type requests in.
import { useState, type KeyboardEvent } from "react";
import { toast } from "sonner";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import type { Project } from "../contract";
import { requestArgs, type SessionInfo, type StatusJSON, type StatusLine } from "../lib/pitwall";
import { runPitwall, usePitwallJSON, usePitwallRpc, invalidate } from "./store";
import { Chip, EmptyState, LoadedContent } from "./shared";

/** Each session's opened folds, kept while the page is open. */
const openedFolds = new Map<string, string[]>();

export function StatusTab({ project, session }: { project: Project; session: SessionInfo | undefined }) {
  const [, rerender] = useState(0);
  const opened = session === undefined ? [] : (openedFolds.get(session.id) ?? []);
  const args = session === undefined ? null : ["status", "--json", "--session", session.id, ...opened.flatMap((key) => ["--open", key])];
  const status = usePitwallJSON<StatusJSON>(project, args);
  const [draft, setDraft] = useState("");
  if (session === undefined) return <EmptyState>No pitwall session has run in {project.name} yet.</EmptyState>;
  const toggleFold = (key: string) => {
    const next = opened.includes(key) ? opened.filter((candidate) => candidate !== key) : [...opened, key];
    openedFolds.set(session.id, next);
    rerender((n) => n + 1);
  };
  const mention = (number: number) => setDraft((text) => `${text}${text === "" || text.endsWith(" ") ? "" : " "}@${number} `);
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
        <LoadedContent loading={status.loading && status.data === undefined} error={status.error}>
          {status.data === undefined ? null : (
            <StatusLines status={status.data} openedFolds={opened} onToggleFold={toggleFold} onMention={mention} project={project} session={session} />
          )}
        </LoadedContent>
      </div>
      <RequestBox project={project} session={session} openedFolds={opened} draft={draft} setDraft={setDraft} />
    </div>
  );
}

function StatusLines({
  status,
  openedFolds,
  onToggleFold,
  onMention,
  project,
  session,
}: {
  status: StatusJSON;
  openedFolds: string[];
  onToggleFold: (key: string) => void;
  onMention: (number: number) => void;
  project: Project;
  session: SessionInfo;
}) {
  const rpc = usePitwallRpc();
  const pick = async (number: number) => {
    try {
      await runPitwall(rpc, project, requestArgs(session.id, openedFolds), `@${number}`);
      toast.success(`Answered with @${number}`);
      invalidate(project.hostId);
    } catch (cause) {
      toast.error(cause instanceof Error ? cause.message : String(cause));
    }
  };
  return (
    <div className="font-mono text-[13px] leading-6">
      {status.contradictions.length > 0 ? (
        <div className="mb-2 rounded border border-destructive/50 px-2 py-1 font-sans text-xs text-destructive">
          {status.contradictions.join(" · ")}
        </div>
      ) : null}
      {status.lines.map((line, index) => (
        <StatusRow
          key={index}
          line={line}
          opened={line.foldKey !== undefined && openedFolds.includes(line.foldKey)}
          onToggleFold={onToggleFold}
          onMention={onMention}
          onPick={pick}
        />
      ))}
      {status.queued.length > 0 ? (
        <div className="mt-4 font-sans text-xs text-muted-foreground">
          <div className="mb-1 uppercase tracking-wide">Not given to the agent yet</div>
          {status.queued.map((request, index) => (
            <div key={index} className="whitespace-pre-wrap text-sky-600 dark:text-sky-400">
              {request}
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
}

function StatusRow({
  line,
  opened,
  onToggleFold,
  onMention,
  onPick,
}: {
  line: StatusLine;
  opened: boolean;
  onToggleFold: (key: string) => void;
  onMention: (number: number) => void;
  onPick: (number: number) => void;
}) {
  if (line.kind === "blank") return <div className="h-3" />;
  if (line.kind === "waitingHeading") {
    return <div className="mt-1 font-sans text-xs font-semibold uppercase tracking-wide text-amber-600 dark:text-amber-400">Waiting on you</div>;
  }
  const number = line.number;
  return (
    <div
      className={cn(
        "group flex items-start gap-2 rounded px-1 hover:bg-state-hover",
        line.kind === "goal" && "font-sans text-sm font-semibold",
        line.kind === "question" && "font-sans text-sm text-amber-700 dark:text-amber-300",
        line.kind === "fold" && "cursor-pointer text-muted-foreground",
        line.kind === "subagent" && "text-muted-foreground",
        line.state === ">" && "text-foreground",
        line.state === "x" && "text-muted-foreground",
      )}
      onClick={line.kind === "fold" && line.foldKey !== undefined ? () => onToggleFold(line.foldKey!) : undefined}
    >
      <span className="w-9 shrink-0 text-right">
        {number === undefined ? null : (
          <Chip
            className="opacity-60 group-hover:opacity-100"
            title="Name this item in the request"
            onClick={() => onMention(number)}
          >
            @{number}
          </Chip>
        )}
      </span>
      <span className={cn("min-w-0 flex-1 whitespace-pre-wrap break-words", line.kind === "fold" && !opened && "truncate whitespace-pre")}>
        {line.contradicted ? <span className="mr-1 text-destructive">!</span> : null}
        {line.text}
      </span>
      {line.kind === "option" && number !== undefined ? (
        <Button size="sm" variant="outline" className="h-6 shrink-0 px-2 font-sans text-xs" onClick={() => onPick(number)}>
          Pick
        </Button>
      ) : null}
      {line.marginNote ? <span className="shrink-0 text-xs text-muted-foreground">{opened && line.kind === "fold" ? "▼" : line.marginNote}</span> : null}
    </div>
  );
}

function RequestBox({
  project,
  session,
  openedFolds,
  draft,
  setDraft,
}: {
  project: Project;
  session: SessionInfo;
  openedFolds: string[];
  draft: string;
  setDraft: (text: string) => void;
}) {
  const rpc = usePitwallRpc();
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const send = async () => {
    if (draft.trim() === "" || sending) return;
    setSending(true);
    setError(null);
    try {
      await runPitwall(rpc, project, requestArgs(session.id, openedFolds), draft.trim());
      setDraft("");
      invalidate(project.hostId);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setSending(false);
    }
  };
  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
      event.preventDefault();
      void send();
    }
  };
  return (
    <div className="border-t border-border px-4 py-2">
      <textarea
        value={draft}
        onChange={(event) => setDraft(event.target.value)}
        onKeyDown={onKeyDown}
        rows={2}
        placeholder={`Request for ${session.title || "the agent"}: @N names an item; Enter sends, Shift+Enter starts a new line`}
        className="w-full resize-y rounded-md border border-input bg-transparent p-2 text-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
      />
      {error === null ? null : <p className="text-xs text-destructive">{error}</p>}
      {session.live ? null : (
        <p className="text-xs text-muted-foreground">The session isn't running: a request waits in its inbox until it resumes.</p>
      )}
    </div>
  );
}
