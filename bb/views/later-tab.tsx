// The project's Later list, and a box to add an idea to it.
import { useState } from "react";
import { Markdown } from "@get-bb/plugin-sdk/app";
import { Button } from "@/components/ui/button";
import type { Project } from "../contract";
import type { LaterItem } from "../lib/pitwall";
import { invalidate, runPitwall, usePitwallJSON, usePitwallRpc } from "./store";
import { Chip, EmptyState, ErrorText, LoadedContent } from "./shared";

export function LaterTab({ project }: { project: Project }) {
  const later = usePitwallJSON<LaterItem[]>(project, ["later", "--json"]);
  const rpc = usePitwallRpc();
  const [idea, setIdea] = useState("");
  const [error, setError] = useState<string | undefined>();
  const [opened, setOpened] = useState<string | null>(null);
  const add = async () => {
    if (idea.trim() === "") return;
    try {
      await runPitwall(rpc, project, ["later", "add"], idea.trim());
      setIdea("");
      setError(undefined);
      invalidate(project.hostId);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    }
  };
  const items = [...(later.data ?? [])].reverse();
  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
      <div className="mb-3 rounded-md border border-border p-2">
        <textarea
          value={idea}
          onChange={(event) => setIdea(event.target.value)}
          rows={2}
          placeholder="An idea for later: its first line is its title"
          className="w-full resize-y rounded border border-input bg-transparent p-2 text-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
        />
        <ErrorText error={error} />
        <div className="flex justify-end">
          <Button size="sm" disabled={idea.trim() === ""} onClick={() => void add()}>
            Add to Later
          </Button>
        </div>
      </div>
      <LoadedContent
        loading={later.loading && later.data === undefined}
        error={later.error}
        empty={later.data !== undefined && items.length === 0 ? <EmptyState>Nothing put off for later.</EmptyState> : undefined}
      >
        <ul className="flex flex-col gap-1">
          {items.map((item) => (
            <li key={item.file} className="rounded border border-border">
              <button
                type="button"
                className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm hover:bg-state-hover"
                onClick={() => setOpened((current) => (current === item.file ? null : item.file))}
              >
                <span className="min-w-0 flex-1 truncate">{item.title}</span>
                {item.stashedPlan ? <Chip>stashed plan</Chip> : null}
              </button>
              {opened === item.file ? (
                <div className="border-t border-border px-3 py-2">
                  <Markdown content={item.text} />
                </div>
              ) : null}
            </li>
          ))}
        </ul>
      </LoadedContent>
    </div>
  );
}
