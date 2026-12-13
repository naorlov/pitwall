// The page's sidebar: the project, its pitwall sessions and its files.
import { useEffect, useMemo, useState } from "react";
import type { PluginNavPanelProps } from "@get-bb/plugin-sdk/app";
import { cn } from "@/lib/utils";
import { Icon } from "@/components/ui/icon";
import { fileTree, foldersAbove, type TreeFolder } from "../lib/tree";
import { usePageState } from "./page-state";
import { useProjectFiles } from "./store";
import { ErrorText } from "./shared";

const openedFolders = new Set<string>();

export function PitwallSidebar({ subPath }: PluginNavPanelProps) {
  const state = usePageState(subPath);
  const { project, projects, sessions, session, route } = state;
  const files = useProjectFiles(project);
  const tree = useMemo(() => fileTree(files.data?.paths ?? []), [files.data]);
  const [, rerender] = useState(0);
  const currentFile = route.tab === "files" ? route.item : null;
  useEffect(() => {
    if (currentFile === null) return;
    for (const folder of foldersAbove(currentFile)) openedFolders.add(`${project?.path}:${folder}`);
    rerender((n) => n + 1);
  }, [currentFile, project?.path]);
  const toggle = (folder: string) => {
    const key = `${project?.path}:${folder}`;
    if (openedFolders.has(key)) openedFolders.delete(key);
    else openedFolders.add(key);
    rerender((n) => n + 1);
  };
  return (
    <div className="flex h-full min-h-0 flex-col text-sm">
      <div className="border-b border-border p-2">
        <select
          aria-label="Project"
          value={project?.id ?? ""}
          onChange={(event) => state.navigate({ projectId: event.target.value, sessionId: null, item: null })}
          className="w-full rounded-md border border-input bg-transparent px-2 py-1 text-sm"
        >
          {(projects.data ?? []).map((candidate) => (
            <option key={`${candidate.id}:${candidate.hostId}`} value={candidate.id}>
              {candidate.name}
            </option>
          ))}
        </select>
        <ErrorText error={projects.error} />
      </div>
      <div className="max-h-[40%] shrink-0 overflow-y-auto border-b border-border py-1">
        <div className="px-3 py-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Sessions</div>
        <ErrorText error={sessions.error} />
        {(sessions.data ?? []).map((candidate) => (
          <button
            key={candidate.id}
            type="button"
            onClick={() => state.navigate({ sessionId: candidate.id, tab: route.tab === "files" ? "status" : route.tab })}
            className={cn("block w-full px-3 py-1 text-left hover:bg-state-hover", candidate.id === session?.id && "bg-state-hover")}
            title={candidate.goal}
          >
            <div className="flex items-center gap-1.5">
              <span className={cn("size-2 shrink-0 rounded-full", candidate.live ? "bg-emerald-500" : "bg-border")} />
              <span className="min-w-0 flex-1 truncate">{candidate.title || candidate.goal || candidate.id}</span>
              {candidate.questionCount > 0 ? <span className="text-xs text-amber-600">?{candidate.questionCount}</span> : null}
            </div>
            <div className="pl-3.5 text-xs text-muted-foreground">
              {candidate.agent} · {candidate.stepsDone}/{candidate.stepCount}
            </div>
          </button>
        ))}
        {sessions.data?.length === 0 ? <p className="px-3 text-xs text-muted-foreground">No sessions in this folder.</p> : null}
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto py-1">
        <div className="px-3 py-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Files</div>
        <ErrorText error={files.error} />
        <Folder
          folder={tree}
          depth={0}
          isOpen={(path) => path === "" || openedFolders.has(`${project?.path}:${path}`)}
          onToggle={toggle}
          currentFile={currentFile}
          onOpen={(path) => state.openFile(path)}
        />
        {files.data?.truncated ? <p className="px-3 text-xs text-muted-foreground">Only the first 50,000 files are listed.</p> : null}
      </div>
    </div>
  );
}

function Folder({
  folder,
  depth,
  isOpen,
  onToggle,
  currentFile,
  onOpen,
}: {
  folder: TreeFolder;
  depth: number;
  isOpen: (path: string) => boolean;
  onToggle: (path: string) => void;
  currentFile: string | null;
  onOpen: (path: string) => void;
}) {
  const indent = { paddingLeft: `${8 + depth * 12}px` };
  return (
    <>
      {folder.folders.map((child) => {
        const open = isOpen(child.path);
        return (
          <div key={child.path}>
            <button type="button" style={indent} className="flex w-full items-center gap-1 py-0.5 pr-2 text-left hover:bg-state-hover" onClick={() => onToggle(child.path)}>
              <Icon name={open ? "FolderOpen" : "Folder"} className="size-3.5 shrink-0 text-muted-foreground" />
              <span className="truncate">{child.name}</span>
            </button>
            {open ? <Folder folder={child} depth={depth + 1} isOpen={isOpen} onToggle={onToggle} currentFile={currentFile} onOpen={onOpen} /> : null}
          </div>
        );
      })}
      {folder.files.map((path) => (
        <button
          key={path}
          type="button"
          style={indent}
          className={cn("flex w-full items-center gap-1 py-0.5 pr-2 text-left hover:bg-state-hover", path === currentFile && "bg-state-hover")}
          onClick={() => onOpen(path)}
        >
          <Icon name="FileText" className="size-3.5 shrink-0 text-muted-foreground" />
          <span className="truncate">{path.slice(path.lastIndexOf("/") + 1)}</span>
        </button>
      ))}
    </>
  );
}
