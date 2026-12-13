// Which pitwall commands the page may run: the reads that print a tab as JSON and the actions a
// request typed in the pane can take. The hooks, updates, sync and migrations stay out of reach.

const jsonReads = new Set(["sessions", "status", "replies", "plans", "artifacts", "changes", "later"]);

/** Why pitwall may not be run with these arguments, or null when it may. */
export function pitwallRefusalReason(args: readonly string[]): string | null {
  const [command, subcommand] = args;
  if (command === undefined) return "no pitwall command given";
  if (jsonReads.has(command) && args.includes("--json")) return null;
  if (command === "queue" || command === "paths") return null;
  if (command === "plan" && ["approve", "reject", "stash"].includes(subcommand ?? "")) return null;
  if (command === "replies" && subcommand === "dismiss") return null;
  if (command === "later" && subcommand === "add") return null;
  return `pitwall ${command} isn't one the page runs`;
}
