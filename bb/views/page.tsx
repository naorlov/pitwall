// The page: the session's changes and the project's files, with comments on their lines, and a box
// to queue a request. The session's status, replies, plans and Later list stay in the terminal pane.
import type { PluginNavPanelProps } from "@get-bb/plugin-sdk/app";
import { cn } from "@/lib/utils";
import { pitwallProjectFolderIn } from "../lib/pitwall";
import { lineFromSearch, tabs, type Tab } from "../lib/route";
import { ChangesTab } from "./changes-tab";
import { FilesTab } from "./files-tab";
import { usePageState } from "./page-state";
import { RequestBox } from "./request-box";
import { runPitwall, useCachedLoad, usePitwallRpc, useReloadOnFolderChange, useWatchFolders } from "./store";
import { EmptyState, ErrorText } from "./shared";

const tabLabels: Record<Tab, string> = {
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
  // Pitwall's folder for the project holds the session's reviews and ranges, which the pane changes too.
  useWatchFolders(project, [project?.path, paths.data === undefined ? null : pitwallProjectFolderIn(paths.data)]);
  useReloadOnFolderChange(project);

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
  const body =
    route.tab === "changes" ? (
      <ChangesTab project={project} session={session} onOpenFile={onOpenFile} />
    ) : (
      <FilesTab project={project} session={session} path={route.item} line={lineFromSearch(experimental_search)} onOpenFile={onOpenFile} />
    );

  return (
    <div className="flex h-full min-h-0 flex-1 flex-col">
      <header className="border-b border-border px-4 pt-3">
        <div className="flex items-baseline gap-2">
          <h1 className="min-w-0 truncate text-base font-semibold">{session?.title || session?.goal || project.name}</h1>
          {session ? (
            <span className={cn("text-xs", session.live ? "text-emerald-600" : "text-muted-foreground")}>{session.live ? "running" : "not running"}</span>
          ) : null}
        </div>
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
            </button>
          ))}
        </nav>
      </header>
      <div className="flex min-h-0 flex-1 flex-col">{body}</div>
      {session === undefined ? null : <RequestBox key={session.id} project={project} session={session} />}
    </div>
  );
}
