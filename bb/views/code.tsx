// A file's text and a file's diff, highlighted as bb highlights code, with comments on their lines:
// the "+" in the gutter opens a box under the line, and a selection of line numbers opens one under
// its last line. bb's own source and diff viewers offer no hook for this outside a thread, so these
// use the renderer bb shares with plugins, Pierre, with bb's code theme.
import { useEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent } from "react";
import { File as PierreFile, PatchDiff, type SelectedLineRange } from "@pierre/diffs/react";
import { experimental_useCodeTheme } from "@get-bb/plugin-sdk/app";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";

const codeStyle = {
  "--diffs-font-size": "12px",
  "--diffs-line-height": "18px",
  "--diffs-gap-block": "16px",
} as CSSProperties;

/** Lines a comment is on, on the new side of a diff unless old. */
export interface CommentLines {
  first: number;
  last: number;
  old: boolean;
}

/** Sends a comment on lines; rejects with what went wrong. */
export type SendComment = (lines: CommentLines, comment: string) => Promise<void>;

function linesOf(range: SelectedLineRange): CommentLines {
  return {
    first: Math.min(range.start, range.end),
    last: Math.max(range.start, range.end),
    old: (range.endSide ?? range.side) === "deletions",
  };
}

function useThemeOptions() {
  const theme = experimental_useCodeTheme();
  return { theme: theme.name, themeType: theme.mode } as const;
}

export function CommentBox({
  lines,
  onSend,
  onClose,
  draftKey,
}: {
  lines: CommentLines;
  onSend: SendComment;
  onClose: () => void;
  draftKey: string;
}) {
  const [text, setText] = useState(() => drafts.get(draftKey) ?? "");
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const label = `${lines.last > lines.first ? `lines ${lines.first}–${lines.last}` : `line ${lines.first}`}${lines.old ? " (old)" : ""}`;
  const send = async () => {
    if (text.trim() === "" || sending) return;
    setSending(true);
    setError(null);
    try {
      await onSend(lines, text.trim());
      drafts.delete(draftKey);
      toast.success(`Comment on ${label} queued`);
      onClose();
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
    } else if (event.key === "Escape") {
      event.preventDefault();
      onClose();
    }
  };
  return (
    <div className="m-2 rounded-md border border-border bg-card p-2 font-sans text-sm">
      <div className="mb-1 text-xs text-muted-foreground">Comment on {label}</div>
      <textarea
        autoFocus
        value={text}
        onChange={(event) => {
          setText(event.target.value);
          drafts.set(draftKey, event.target.value);
        }}
        onKeyDown={onKeyDown}
        rows={3}
        placeholder="Enter sends, Shift+Enter starts a new line, Esc closes"
        className="w-full resize-y rounded border border-input bg-transparent p-2 text-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
      />
      {error === null ? null : <p className="mt-1 text-xs text-destructive">{error}</p>}
      <div className="mt-1 flex justify-end gap-2">
        <Button variant="ghost" size="sm" onClick={onClose}>
          Cancel
        </Button>
        <Button size="sm" disabled={sending || text.trim() === ""} onClick={() => void send()}>
          Send
        </Button>
      </div>
    </div>
  );
}

/** What was typed in a comment box closed without sending, by what it was on. */
const drafts = new Map<string, string>();

/** The element of a rendered line, inside Pierre's shadow roots. */
function lineElement(container: HTMLElement, line: number): HTMLElement | null {
  const roots: ParentNode[] = [container];
  for (const element of container.querySelectorAll("*")) {
    if (element.shadowRoot) roots.push(element.shadowRoot);
  }
  for (const root of roots) {
    const found = root.querySelector(`[data-line="${line}"]`);
    if (found instanceof HTMLElement) return found;
  }
  return null;
}

function SelectionBar({ selection, onComment, onClear }: { selection: CommentLines; onComment: () => void; onClear: () => void }) {
  return (
    <div className="sticky top-0 z-10 flex items-center gap-2 border-b border-border bg-card px-3 py-1 text-xs">
      <span className="text-muted-foreground">
        {selection.last > selection.first ? `Lines ${selection.first}–${selection.last}` : `Line ${selection.first}`}
        {selection.old ? " (old)" : ""} selected
      </span>
      <Button size="sm" variant="outline" className="h-6 px-2 text-xs" onClick={onComment}>
        Comment (c)
      </Button>
      <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={onClear}>
        Clear
      </Button>
    </div>
  );
}

function useCommenting(canComment: boolean) {
  const [selection, setSelection] = useState<CommentLines | null>(null);
  const [commenting, setCommenting] = useState<CommentLines | null>(null);
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (!canComment || selection === null || commenting !== null) return;
    if (event.key === "c" && !event.metaKey && !event.ctrlKey && !event.altKey) {
      event.preventDefault();
      setCommenting(selection);
    }
  };
  return { selection, setSelection, commenting, setCommenting, onKeyDown };
}

export function CodeView({
  path,
  content,
  line,
  onComment,
  onDefinition,
  cacheKey,
}: {
  /** Names the language. */
  path: string;
  content: string;
  /** The line to show and mark. */
  line?: number | null;
  /** Comments are taken when given. */
  onComment?: SendComment;
  /** Cmd/Ctrl-click on a name asks for its definition. */
  onDefinition?: (name: string, line: number) => void;
  cacheKey?: string;
}) {
  const container = useRef<HTMLDivElement>(null);
  const theme = useThemeOptions();
  const { selection, setSelection, commenting, setCommenting, onKeyDown } = useCommenting(onComment !== undefined);
  const [marked, setMarked] = useState<SelectedLineRange | null>(line ? { start: line, end: line } : null);
  useEffect(() => setMarked(line ? { start: line, end: line } : null), [line, path]);
  useEffect(() => {
    if (!line || container.current === null) return;
    // The renderer draws after highlighting, so the line may not be there yet.
    let tries = 0;
    const timer = setInterval(() => {
      const element = container.current === null ? null : lineElement(container.current, line);
      if (element !== null || ++tries > 20) {
        element?.scrollIntoView({ block: "center" });
        clearInterval(timer);
      }
    }, 100);
    return () => clearInterval(timer);
  }, [line, path, content]);
  const onDefinitionRef = useRef(onDefinition);
  onDefinitionRef.current = onDefinition;
  const options = useMemo(
    () => ({
      ...theme,
      overflow: "scroll" as const,
      disableFileHeader: true,
      enableGutterUtility: onComment !== undefined,
      enableLineSelection: true,
      lineHoverHighlight: "number" as const,
      onGutterUtilityClick: (range: SelectedLineRange) => setCommenting(linesOf(range)),
      onLineSelected: (range: SelectedLineRange | null) => {
        setMarked(range);
        setSelection(range === null ? null : linesOf(range));
      },
      onTokenClick: (token: { tokenText: string; lineNumber: number }, event: MouseEvent) => {
        if ((event.metaKey || event.ctrlKey) && onDefinitionRef.current) {
          const name = token.tokenText.trim();
          if (/^[A-Za-z_$][\w$]*$/.test(name)) onDefinitionRef.current(name, token.lineNumber);
        }
      },
    }),
    [theme.theme, theme.themeType, onComment !== undefined],
  );
  const annotations = commenting === null ? [] : [{ lineNumber: commenting.last }];
  return (
    <div ref={container} tabIndex={-1} onKeyDown={onKeyDown} className="relative min-h-0 outline-none" style={codeStyle}>
      {selection !== null && onComment !== undefined && commenting === null ? (
        <SelectionBar
          selection={selection}
          onComment={() => setCommenting(selection)}
          onClear={() => {
            setSelection(null);
            setMarked(null);
          }}
        />
      ) : null}
      <PierreFile
        file={{ name: path, contents: content, cacheKey: cacheKey ?? `pitwall:${path}:${content.length}` }}
        options={options}
        selectedLines={marked}
        lineAnnotations={annotations}
        renderAnnotation={() =>
          commenting === null || onComment === undefined ? null : (
            <CommentBox
              lines={commenting}
              onSend={onComment}
              onClose={() => setCommenting(null)}
              draftKey={`${path}:${commenting.first}-${commenting.last}`}
            />
          )
        }
      />
    </div>
  );
}

export function DiffView({ patch, path, onComment }: { patch: string; path: string; onComment?: SendComment }) {
  const theme = useThemeOptions();
  const { selection, setSelection, commenting, setCommenting, onKeyDown } = useCommenting(onComment !== undefined);
  const [marked, setMarked] = useState<SelectedLineRange | null>(null);
  const options = useMemo(
    () => ({
      ...theme,
      overflow: "scroll" as const,
      diffStyle: "unified" as const,
      disableFileHeader: true,
      enableGutterUtility: onComment !== undefined,
      enableLineSelection: true,
      lineHoverHighlight: "number" as const,
      onGutterUtilityClick: (range: SelectedLineRange) => setCommenting(linesOf(range)),
      onLineSelected: (range: SelectedLineRange | null) => {
        setMarked(range);
        setSelection(range === null ? null : linesOf(range));
      },
    }),
    [theme.theme, theme.themeType, onComment !== undefined],
  );
  const annotations =
    commenting === null ? [] : [{ side: commenting.old ? ("deletions" as const) : ("additions" as const), lineNumber: commenting.last }];
  return (
    <div tabIndex={-1} onKeyDown={onKeyDown} className="relative outline-none" style={codeStyle}>
      {selection !== null && onComment !== undefined && commenting === null ? (
        <SelectionBar
          selection={selection}
          onComment={() => setCommenting(selection)}
          onClear={() => {
            setSelection(null);
            setMarked(null);
          }}
        />
      ) : null}
      <PatchDiff
        patch={patch}
        options={options}
        selectedLines={marked}
        lineAnnotations={annotations}
        renderAnnotation={() =>
          commenting === null || onComment === undefined ? null : (
            <CommentBox
              lines={commenting}
              onSend={onComment}
              onClose={() => setCommenting(null)}
              draftKey={`${path}:${commenting.old ? "old" : "new"}:${commenting.first}-${commenting.last}`}
            />
          )
        }
      />
    </div>
  );
}
