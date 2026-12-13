// Which pitwall commands the page may run: the reads it shows as JSON, a comment or a request
// queued for a session, and the branch scope's range. The hooks, updates, sync, migrations and the
// pane's other actions stay out of reach.

const jsonReads = new Set(["sessions", "changes", "revisions"]);

/** Why pitwall may not be run with these arguments, or null when it may. */
export function pitwallRefusalReason(args: readonly string[]): string | null {
  const [command] = args;
  if (command === undefined) return "no pitwall command given";
  if (jsonReads.has(command) && args.includes("--json")) return null;
  if (command === "queue" || command === "paths" || command === "range") return null;
  return `pitwall ${command} isn't one the page runs`;
}
