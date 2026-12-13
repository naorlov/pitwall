// Where the page is, kept in the panel's subPath so the sidebar and the page agree and back and
// forward walk it: <project id>/<session id or ->/<tab>/<item>, the item a plan's or an artifact's
// name, or a file's path from the project's folder.

export const tabs = ["status", "replies", "plans", "artifacts", "later", "changes", "files"] as const;
export type Tab = (typeof tabs)[number];

export interface Route {
  projectId: string | null;
  sessionId: string | null;
  tab: Tab;
  item: string | null;
}

export function parseRoute(subPath: string): Route {
  const segments = subPath
    .split("/")
    .filter((segment) => segment !== "")
    .map((segment) => {
      try {
        return decodeURIComponent(segment);
      } catch {
        return segment;
      }
    });
  const [projectId, sessionId, tab, ...item] = segments;
  return {
    projectId: projectId ?? null,
    sessionId: sessionId === undefined || sessionId === "-" ? null : sessionId,
    tab: tabs.includes(tab as Tab) ? (tab as Tab) : "status",
    item: item.length > 0 ? item.join("/") : null,
  };
}

/** The route as toPluginPanel's subPath: unencoded segments, which it encodes. */
export function routeSubPath(route: Route): string {
  if (route.projectId === null) return "";
  const segments = [route.projectId, route.sessionId ?? "-", route.tab];
  if (route.item !== null) segments.push(...route.item.split("/"));
  return segments.join("/");
}

/** The line to show, from the page's search: ?line=12. */
export function lineFromSearch(search: string | undefined): number | null {
  const line = Number(new URLSearchParams(search ?? "").get("line"));
  return Number.isInteger(line) && line > 0 ? line : null;
}
