// A file of the project, read-only, with comments on its lines and Cmd/Ctrl-click to a definition.
import { useState } from "react";
import { cn } from "@/lib/utils";
import type { DefinitionMatch, Project } from "../contract";
import { sortByCloseness } from "../lib/definitions";
import { lineCommentArgs, type SessionInfo } from "../lib/pitwall";
import { CodeView, type SendComment } from "./code";
import { runPitwall, useFileContent, usePitwallRpc } from "./store";
import { EmptyState, ErrorText, LoadedContent } from "./shared";

interface Definitions {
  name: string;
  matches: DefinitionMatch[];
}

export function FilesTab({
  project,
  session,
  path,
  line,
  onOpenFile,
}: {
  project: Project;
  session: SessionInfo | undefined;
  path: string | null;
  line: number | null;
  onOpenFile: (path: string, line: number | null) => void;
}) {
  const rpc = usePitwallRpc();
  const absolute = path === null ? null : `${project.path}/${path}`;
  const file = useFileContent(project, absolute);
  const [definitions, setDefinitions] = useState<Definitions | null>(null);
  const [searchError, setSearchError] = useState<string | undefined>();
  if (path === null || absolute === null) {
    return (
      <div className="p-4">
        <EmptyState>Choose a file in the sidebar.</EmptyState>
      </div>
    );
  }
  const content = file.data?.content ?? null;
  const lines = content?.split("\n") ?? [];
  const onComment: SendComment | undefined =
    session === undefined
      ? undefined
      : async (range, comment) => {
          await runPitwall(
            rpc,
            project,
            lineCommentArgs({ file: absolute, first: range.first, last: range.last, firstLineText: lines[range.first - 1] ?? "" }, session.id),
            comment,
          );
        };
  const goToDefinition = async (name: string) => {
    setSearchError(undefined);
    try {
      const { matches } = await rpc.call("findDefinitions", { hostId: project.hostId, root: project.path, symbol: name });
      const sorted = sortByCloseness(matches, path);
      if (sorted.length === 1) {
        setDefinitions(null);
        onOpenFile(sorted[0].path, sorted[0].line);
      } else {
        setDefinitions({ name, matches: sorted });
      }
    } catch (cause) {
      setSearchError(cause instanceof Error ? cause.message : String(cause));
    }
  };
  const reason = file.data?.reason;
  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
      <div className="mb-2 flex items-center gap-2">
        <h2 className="min-w-0 flex-1 truncate font-mono text-sm">{path}</h2>
        <span className="text-xs text-muted-foreground">
          {session === undefined ? "No session to comment for" : "＋ in the gutter comments · ⌘-click a name for its definition"}
        </span>
      </div>
      <ErrorText error={searchError} />
      {definitions === null ? null : (
        <div className="mb-2 rounded-md border border-border bg-card px-3 py-2 text-sm">
          <div className="mb-1 flex items-center">
            <span className="flex-1 text-xs text-muted-foreground">
              {definitions.matches.length === 0 ? `No definition of ${definitions.name} found` : `Definitions of ${definitions.name}`}
            </span>
            <button type="button" className="text-xs text-muted-foreground hover:text-foreground" onClick={() => setDefinitions(null)}>
              Close
            </button>
          </div>
          {definitions.matches.map((match) => (
            <button
              key={`${match.path}:${match.line}`}
              type="button"
              onClick={() => {
                setDefinitions(null);
                onOpenFile(match.path, match.line);
              }}
              className={cn("block w-full truncate rounded px-1 text-left font-mono text-xs hover:bg-state-hover")}
            >
              <span className="text-muted-foreground">
                {match.path}:{match.line}
              </span>{" "}
              {match.text.trim()}
            </button>
          ))}
        </div>
      )}
      <LoadedContent loading={file.loading && file.data === undefined} error={file.error}>
        {content === null ? (
          <EmptyState>
            {reason === "binary" ? "A binary file." : reason === "too-large" ? "Too large to show." : "No such file."}
          </EmptyState>
        ) : (
          <div className="overflow-hidden rounded-md border border-border">
            <CodeView
              path={path}
              content={content}
              line={line}
              onComment={onComment}
              onDefinition={(name) => void goToDefinition(name)}
              cacheKey={`${absolute}:${content.length}`}
            />
          </div>
        )}
      </LoadedContent>
    </div>
  );
}
