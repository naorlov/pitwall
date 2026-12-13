// The branch scope's range for one repo, picked as the pane's /base and /source menus pick it, and
// kept in the session's ranges file, which the pane reads too.
import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { toast } from "sonner";
import { cn, formatHomePathForDisplay } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import type { Project } from "../contract";
import { affectsRevisions } from "../lib/folder-changes";
import { matchingRevisions, rangeArgs, WORKING_COPY, type BranchRange, type Revision } from "../lib/pitwall";
import { invalidate, runPitwall, usePitwallJSON, usePitwallRpc } from "./store";
import { SegmentedControl } from "./shared";

type RangeChange = Parameters<typeof rangeArgs>[2];

export function RangeBar({ project, sessionId, root, range }: { project: Project; sessionId: string; root: string; range: BranchRange }) {
  const rpc = usePitwallRpc();
  const [busy, setBusy] = useState(false);
  const change = async (next: RangeChange) => {
    setBusy(true);
    try {
      await runPitwall(rpc, project, rangeArgs(sessionId, root, next));
      invalidate(project.hostId);
    } catch (cause) {
      toast.error(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setBusy(false);
    }
  };
  const missing = range.missingRevision;
  const sourceMissing = missing !== undefined && missing === range.source;
  return (
    <div className="flex flex-wrap items-center gap-1.5 text-xs">
      <span className="mr-1 font-mono text-muted-foreground" title={root}>
        {formatHomePathForDisplay(root)}
      </span>
      <RevisionPicker
        project={project}
        root={root}
        side="base"
        current={range.baseRef || "no base"}
        missing={missing !== undefined && !sourceMissing}
        disabled={busy}
        onPick={(base) => void change({ base })}
      />
      <span className="text-muted-foreground">..</span>
      <RevisionPicker
        project={project}
        root={root}
        side="source"
        current={range.source ?? WORKING_COPY}
        missing={sourceMissing}
        disabled={busy}
        onPick={(source) => void change({ source })}
      />
      <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" disabled={busy} aria-label="Swap the base and the source" onClick={() => void change("swap")}>
        Swap
      </Button>
      <SegmentedControl
        value={range.exact ? "exact" : "fork"}
        onChange={(next) => void change({ exact: next === "exact" })}
        options={[
          { value: "fork", label: "From merge base" },
          { value: "exact", label: "Base to source" },
        ]}
      />
      {range.chosen ? (
        <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" disabled={busy} aria-label="Go back to the default base and source" onClick={() => void change("default")}>
          Reset
        </Button>
      ) : null}
      {missing !== undefined ? <span className="text-destructive">No {missing} in this repo</span> : null}
    </div>
  );
}

function RevisionPicker({
  project,
  root,
  side,
  current,
  missing,
  disabled,
  onPick,
}: {
  project: Project;
  root: string;
  side: "base" | "source";
  current: string;
  missing: boolean;
  disabled: boolean;
  onPick: (revision: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const [choice, setChoice] = useState(0);
  const offered = usePitwallJSON<Revision[]>(project, open ? ["revisions", "--json", "--side", side, root] : null, () => affectsRevisions(root));
  const entries = matchingRevisions(offered.data ?? [], typed);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (event: MouseEvent) => {
      if (box.current !== null && !event.composedPath().includes(box.current)) setOpen(false);
    };
    document.addEventListener("mousedown", close);
    return () => document.removeEventListener("mousedown", close);
  }, [open]);
  const pick = (revision: string) => {
    setOpen(false);
    if (revision !== "" && revision !== current) onPick(revision);
  };
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      const step = event.key === "ArrowDown" ? 1 : -1;
      setChoice((choice) => Math.min(Math.max(choice + step, 0), Math.max(entries.length - 1, 0)));
    } else if (event.key === "Enter" && !event.nativeEvent.isComposing) {
      event.preventDefault();
      pick(entries[choice]?.name ?? typed.trim());
    } else if (event.key === "Escape") {
      event.preventDefault();
      setOpen(false);
    }
  };
  return (
    <div ref={box} className="relative">
      <button
        type="button"
        disabled={disabled}
        title={side === "base" ? "The base the diff compares with" : "What the diff compares with the base"}
        onClick={() => {
          setTyped("");
          setChoice(0);
          setOpen(!open);
        }}
        className={cn(
          "rounded border border-border px-1.5 py-0.5 font-mono hover:bg-state-hover disabled:opacity-50",
          missing && "border-destructive text-destructive",
        )}
      >
        {current}
      </button>
      {open ? (
        <div className="absolute left-0 top-full z-20 mt-1 w-80 rounded-md border border-border bg-popover p-1 shadow-md">
          <input
            autoFocus
            value={typed}
            onChange={(event) => {
              setTyped(event.target.value);
              setChoice(0);
            }}
            onKeyDown={onKeyDown}
            placeholder={`${side === "base" ? "Base" : "Source"}: filter, or type a revision`}
            className="mb-1 w-full rounded border border-input bg-transparent px-2 py-1 font-mono text-xs focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
          />
          <div className="max-h-72 overflow-y-auto">
            {offered.error !== undefined ? <p className="px-2 py-1 text-destructive">{offered.error}</p> : null}
            {offered.data === undefined && offered.error === undefined ? <p className="px-2 py-1 text-muted-foreground">Loading…</p> : null}
            {entries.map((entry, index) => (
              <button
                key={`${entry.name}\n${entry.label}`}
                type="button"
                onMouseEnter={() => setChoice(index)}
                onClick={() => pick(entry.name)}
                className={cn("flex w-full items-baseline gap-2 rounded px-2 py-0.5 text-left", index === choice && "bg-state-hover")}
              >
                <span className="shrink-0 font-mono">{entry.name}</span>
                <span className="min-w-0 truncate text-muted-foreground">{entry.label}</span>
              </button>
            ))}
          </div>
        </div>
      ) : null}
    </div>
  );
}
