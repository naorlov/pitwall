// A box to queue a request for the session, as one typed in the pane.
import { useState, type KeyboardEvent } from "react";
import type { Project } from "../contract";
import { requestArgs, type SessionInfo } from "../lib/pitwall";
import { invalidate, runPitwall, usePitwallRpc } from "./store";

/** What was typed and not sent, by session, kept while the page is open. */
const drafts = new Map<string, string>();

export function RequestBox({ project, session }: { project: Project; session: SessionInfo }) {
  const rpc = usePitwallRpc();
  const [draft, setDraftState] = useState(() => drafts.get(session.id) ?? "");
  const setDraft = (text: string) => {
    drafts.set(session.id, text);
    setDraftState(text);
  };
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const send = async () => {
    if (draft.trim() === "" || sending) return;
    setSending(true);
    setError(null);
    try {
      await runPitwall(rpc, project, requestArgs(session.id), draft.trim());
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
        placeholder={`Request for ${session.title || "the agent"}: Enter sends, Shift+Enter starts a new line`}
        className="w-full resize-y rounded-md border border-input bg-transparent p-2 text-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
      />
      {error === null ? null : <p className="text-xs text-destructive">{error}</p>}
      {session.live ? null : (
        <p className="text-xs text-muted-foreground">The session isn't running: a request waits in its inbox until it resumes.</p>
      )}
    </div>
  );
}
