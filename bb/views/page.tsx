// The page: the session's progress, the pane's tabs and the Files tab.
import type { PluginNavPanelProps } from "@get-bb/plugin-sdk/app";
import { cn } from "@/lib/utils";
import { pitwallProjectFolderIn, type StatusJSON } from "../lib/pitwall";
import { lineFromSearch, tabs, type Tab } from "../lib/route";
import { ChangesTab } from "./changes-tab";
import { DocumentsTab } from "./documents-tab";
import { FilesTab } from "./files-tab";
import { LaterTab } from "./later-tab";
import { usePageState } from "./page-state";
import { RepliesTab } from "./replies-tab";
import { StatusTab } from "./status-tab";
import { runPitwall, useCachedLoad, usePitwallJSON, usePitwallRpc, useReloadOnFolderChange } from "./store";
import { EmptyState, ErrorText } from "./shared";

const tabLabels: Record<Tab, string> = {
  status: "Status",
  replies: "Replies",
  plans: "Plans",
  artifacts: "Artifacts",
  later: "Later",
  changes: "Changes",
  files: "Files",
};

export function PitwallPage({ subPath, experimental_search }: PluginNavPanelProps) {
  const state = usePageState(subPath);
  const { project, projects, session, route } = state;
  const rpc = usePitwallRpc();
  const paths = useCachedLoad(
    project === undefined || session === undefined ? null : `paths:${project.hostId}:${session.id}`,
    project?.hostId ?? null,
    () => runPitwall(rpc, project!, ["paths", session!.id]),
  );
  useReloadOnFolderChange(project, paths.data === undefined ? null : pitwallProjectFolderIn(paths.data));
  const status = usePitwallJSON<StatusJSON>(project, session === undefined ? null : ["status", "--json", "--session", session.id]);

  if (projects.error !== undefined) return <div className="p-4"><ErrorText error={projects.error} /></div>;
  if (projects.data !== undefined && project === undefined) {
    return (
      <div className="p-4">
        <EmptyState>No bb project has a folder on a machine yet. Add one in bb, and its pitwall sessions show here.</EmptyState>
      </div>
    );
  }
  if (project === undefined) return <div className="p-4"><EmptyState>Loading…</EmptyState></div>;

  const onOpenFile = (path: string, line: number | null) => state.openFile(path, line);
  const body = (() => {
    switch (route.tab) {
      case "status":
        return <StatusTab project={project} session={session} />;
      case "replies":
        return <RepliesTab project={project} session={session} onOpenFile={onOpenFile} />;
      case "plans":
      case "artifacts":
        return (
          <DocumentsTab
            key={route.tab}
            kind={route.tab}
            project={project}
            session={session}
            selected={route.item}
            onSelect={(name) => state.navigate({ item: name })}
            onOpenFile={onOpenFile}
          />
        );
      case "later":
        return <LaterTab project={project} />;
      case "changes":
        return <ChangesTab project={project} session={session} onOpenFile={onOpenFile} />;
      case "files":
        return <FilesTab project={project} session={session} path={route.item} line={lineFromSearch(experimental_search)} onOpenFile={onOpenFile} />;
    }
  })();

  return (
    <div className="flex h-full min-h-0 flex-1 flex-col">
      <header className="border-b border-border px-4 pt-3">
        <div className="flex items-baseline gap-2">
          <h1 className="min-w-0 truncate text-base font-semibold">{session?.title || session?.goal || project.name}</h1>
          {session ? (
            <span className={cn("text-xs", session.live ? "text-emerald-600" : "text-muted-foreground")}>{session.live ? "running" : "not running"}</span>
          ) : null}
        </div>
        {status.data?.progress ? <p className="truncate text-xs text-muted-foreground">{status.data.progress}</p> : null}
        <nav className="mt-2 flex gap-1">
          {tabs.map((tab) => (
            <button
              key={tab}
              type="button"
              onClick={() => state.navigate({ tab })}
              className={cn(
                "border-b-2 px-2 pb-1.5 text-sm",
                tab === route.tab ? "border-foreground text-foreground" : "border-transparent text-muted-foreground hover:text-foreground",
              )}
            >
              {tabLabels[tab]}
              {tab === "status" && status.data && status.data.questions.length > 0 ? (
                <span className="ml-1 text-xs text-amber-600">?{status.data.questions.length}</span>
              ) : null}
            </button>
          ))}
        </nav>
      </header>
      <div className="flex min-h-0 flex-1 flex-col">{body}</div>
    </div>
  );
}
