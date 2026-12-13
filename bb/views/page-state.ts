// Which project, session, tab and item the page shows, from its subPath, and how to go elsewhere.
import { useBbNavigate } from "@get-bb/plugin-sdk/app";
import type { Project } from "../contract";
import { affectsSessionList } from "../lib/folder-changes";
import { defaultSession, type SessionInfo } from "../lib/pitwall";
import { parseRoute, routeSubPath, type Route } from "../lib/route";
import { usePitwallJSON, useProjects, type LoadState } from "./store";

export const PANEL_PATH = "pitwall";

export interface PageState {
  route: Route;
  projects: LoadState<Project[]>;
  project: Project | undefined;
  sessions: LoadState<SessionInfo[]>;
  session: SessionInfo | undefined;
  /** Goes to the route with these parts changed, and to a line of a file with line. */
  navigate(change: Partial<Route>, line?: number | null): void;
  /** Opens a file of the project at a line. */
  openFile(path: string, line?: number | null): void;
}

export function usePageState(subPath: string): PageState {
  const route = parseRoute(subPath);
  const bbNavigate = useBbNavigate();
  const projects = useProjects();
  const project = projects.data?.find((candidate) => candidate.id === route.projectId) ?? projects.data?.[0];
  const sessions = usePitwallJSON<SessionInfo[]>(project, ["sessions", "--json"], () => affectsSessionList);
  const session =
    sessions.data?.find((candidate) => candidate.id === route.sessionId) ?? defaultSession(sessions.data ?? []);
  const navigate = (change: Partial<Route>, line?: number | null) => {
    const next: Route = {
      ...route,
      projectId: project?.id ?? route.projectId,
      sessionId: session?.id ?? route.sessionId,
      ...change,
    };
    if (change.tab !== undefined && change.item === undefined && change.tab !== route.tab) next.item = null;
    bbNavigate.toPluginPanel(PANEL_PATH, {
      subPath: routeSubPath(next),
      experimental_search: line ? `line=${line}` : undefined,
    });
  };
  return {
    route,
    projects,
    project,
    sessions,
    session,
    navigate,
    openFile: (path, line) => navigate({ tab: "files", item: path }, line),
  };
}
