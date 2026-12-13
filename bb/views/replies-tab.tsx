// The agent's replies, newest first, each with the files it names.
import { useState } from "react";
import { Markdown } from "@get-bb/plugin-sdk/app";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import type { Project } from "../contract";
import type { Reply, SessionInfo } from "../lib/pitwall";
import { fileReferences } from "../lib/references";
import { invalidate, runPitwall, usePitwallJSON, usePitwallRpc, useProjectFiles } from "./store";
import { EmptyState, FileReferenceLinks, LoadedContent } from "./shared";

export function RepliesTab({
  project,
  session,
  onOpenFile,
}: {
  project: Project;
  session: SessionInfo | undefined;
  onOpenFile: (path: string, line: number | null) => void;
}) {
  const replies = usePitwallJSON<Reply[]>(project, session === undefined ? null : ["replies", "--json", "--session", session.id]);
  const files = useProjectFiles(project);
  const [showDismissed, setShowDismissed] = useState(false);
  const rpc = usePitwallRpc();
  if (session === undefined) return <EmptyState>No session chosen.</EmptyState>;
  const all = [...(replies.data ?? [])].reverse();
  const open = all.filter((reply) => !reply.dismissed);
  const dismissed = all.filter((reply) => reply.dismissed);
  const dismiss = async (reply: Reply) => {
    try {
      await runPitwall(rpc, project, ["replies", "dismiss", "--session", session.id, reply.question]);
      invalidate(project.hostId);
    } catch (cause) {
      toast.error(cause instanceof Error ? cause.message : String(cause));
    }
  };
  const card = (reply: Reply, index: number) => (
    <article key={`${reply.question}:${index}`} className="rounded-lg border border-border bg-card px-4 py-3">
      <div className="mb-2 flex items-start gap-2">
        <h3 className="min-w-0 flex-1 text-sm font-semibold">{reply.question}</h3>
        {reply.dismissed ? null : (
          <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={() => void dismiss(reply)}>
            Dismiss
          </Button>
        )}
      </div>
      <Markdown content={reply.text} />
      <FileReferenceLinks references={fileReferences(reply.text, project.path, files.data?.paths ?? [])} onOpen={onOpenFile} />
    </article>
  );
  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
      <LoadedContent
        loading={replies.loading && replies.data === undefined}
        error={replies.error}
        empty={replies.data !== undefined && all.length === 0 ? <EmptyState>No replies yet.</EmptyState> : undefined}
      >
        <div className="flex flex-col gap-3">{open.map(card)}</div>
        {dismissed.length === 0 ? null : (
          <div className="mt-4">
            <button type="button" className="text-xs text-muted-foreground hover:text-foreground" onClick={() => setShowDismissed((shown) => !shown)}>
              {showDismissed ? "Hide" : "Show"} {dismissed.length} dismissed
            </button>
            {showDismissed ? <div className="mt-2 flex flex-col gap-3 opacity-80">{dismissed.map(card)}</div> : null}
          </div>
        )}
      </LoadedContent>
    </div>
  );
}
