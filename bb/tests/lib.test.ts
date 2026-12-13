import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { pitwallRefusalReason } from "../lib/commands";
import { affectsChangesTab, affectsFileList, affectsRevisions, affectsSessionList, kindOfPath } from "../lib/folder-changes";
import { sortByCloseness, definitionPatterns, nameAt, parseRgMatches } from "../lib/definitions";
import { patchLineText, splitPatch } from "../lib/patch";
import {
  branchRangeName,
  commitRangeName,
  defaultSession,
  lineCommentArgs,
  matchingRevisions,
  pitwallProjectFolderIn,
  rangeArgs,
  requestArgs,
  runPitwallInput,
  type SessionInfo,
} from "../lib/pitwall";
import { lineFromSearch, parseRoute, routeSubPath } from "../lib/route";
import { fileTree, foldersAbove } from "../lib/tree";

describe("the pitwall commands the page may run", () => {
  it("allows its JSON reads, queueing and the branch scope's range", () => {
    for (const args of [
      ["sessions", "--json"],
      ["changes", "--json", "--scope", "branch"],
      ["revisions", "--json", "--side", "source", "/r"],
      ["queue", "--session", "s"],
      ["range", "--session", "s", "--base", "main", "/r"],
      ["paths", "s"],
    ]) {
      expect(pitwallRefusalReason(args), args.join(" ")).toBeNull();
    }
  });

  it("refuses the hooks, updates, sync, the pane's other actions and reads without --json", () => {
    for (const args of [[], ["gate"], ["update"], ["sync"], ["migrate", "--force"], ["status", "--json"], ["plan", "approve", "p"], ["replies", "dismiss", "q"], ["later", "add"], ["changes"]]) {
      expect(pitwallRefusalReason(args), args.join(" ")).not.toBeNull();
    }
  });
});

describe("pitwall queue's arguments", () => {
  it("names a file's lines as the JetBrains plugin does", () => {
    expect(lineCommentArgs({ file: "/r/a.go", first: 3, last: 3, firstLineText: "x := 1" }, "s")).toEqual([
      "queue", "--session", "s", "--line-text", "x := 1", "/r/a.go:3",
    ]);
    expect(
      lineCommentArgs({ file: "/r/a.go", first: 3, last: 5, firstLineText: "", old: true, rangeName: "main..working-copy" }, "s"),
    ).toEqual(["queue", "--session", "s", "--old", "--range", "main..working-copy", "--line-text", "", "/r/a.go:3-5"]);
  });

  it("queues a request for the session", () => {
    expect(requestArgs("s")).toEqual(["queue", "--session", "s"]);
  });

  it("leaves stdin out of a pitwall call that has none, since bb's RPC refuses undefined", () => {
    const project = { hostId: "h", path: "/r" };
    expect(runPitwallInput(project, ["changes", "--json"])).toStrictEqual({ hostId: "h", cwd: "/r", args: ["changes", "--json"] });
    expect(runPitwallInput(project, ["queue"], "do it")).toStrictEqual({ hostId: "h", cwd: "/r", args: ["queue"], stdin: "do it" });
  });

  it("names the branch scope's range as the pane does, and a commit's from its parent", () => {
    expect(branchRangeName(undefined)).toBeUndefined();
    expect(branchRangeName({ baseRef: "main" })).toBe("main..working-copy");
    expect(branchRangeName({ baseRef: "main", source: "feature", exact: true })).toBe("main..feature exact");
    expect(commitRangeName("abc123")).toBe("abc123^..abc123");
  });
});

describe("the branch scope's range", () => {
  const offered = [
    { name: "working-copy", label: "the files as they are on disk" },
    { name: "main", label: "" },
    { name: "feature-main", label: "" },
    { name: "abc123", label: "Fix the parser" },
  ];

  it("lists the revisions whose name holds what is typed, then what is typed as a revision", () => {
    expect(matchingRevisions(offered, "").map((revision) => revision.name)).toEqual(["working-copy", "main", "feature-main", "abc123"]);
    expect(matchingRevisions(offered, " MAIN").map((revision) => revision.name)).toEqual(["main", "feature-main", "MAIN"]);
    expect(matchingRevisions(offered, "main").map((revision) => revision.name)).toEqual(["main", "feature-main"]);
    expect(matchingRevisions(offered, "trunk()")).toEqual([{ name: "trunk()", label: "as typed" }]);
  });

  it("changes one end, the comparison, or swaps or resets them, for one repo", () => {
    expect(rangeArgs("s", "/r", { base: "trunk()" })).toEqual(["range", "--session", "s", "--base", "trunk()", "/r"]);
    expect(rangeArgs("s", "/r", { source: "@-" })).toEqual(["range", "--session", "s", "--source", "@-", "/r"]);
    expect(rangeArgs("s", "/r", { exact: true })).toEqual(["range", "--session", "s", "--exact", "/r"]);
    expect(rangeArgs("s", "/r", { exact: false })).toEqual(["range", "--session", "s", "--fork", "/r"]);
    expect(rangeArgs("s", "/r", "swap")).toEqual(["range", "--session", "s", "--swap", "/r"]);
    expect(rangeArgs("s", "/r", "default")).toEqual(["range", "--session", "s", "--default", "/r"]);
  });
});

describe("pitwall's other output", () => {
  it("finds the project folder in pitwall paths", () => {
    const output = "status file     /s/p/x/status.md\nsession folder  /s/p/x\nproject folder  /s/p\nplans           /s/p/plans\n";
    expect(pitwallProjectFolderIn(output)).toBe("/s/p");
    expect(pitwallProjectFolderIn("")).toBeNull();
  });

  it("opens the live session, else the newest", () => {
    const session = (id: string, live: boolean): SessionInfo => ({
      id, agent: "claude", live, resumable: true, stepsDone: 0, stepCount: 0, questionCount: 0,
    });
    expect(defaultSession([session("a", false), session("b", true)])?.id).toBe("b");
    expect(defaultSession([session("a", false), session("b", false)])?.id).toBe("a");
    expect(defaultSession([])).toBeUndefined();
  });
});

describe("the page's route", () => {
  it("round-trips a file's path", () => {
    const route = { projectId: "proj_1", sessionId: "s 1", tab: "files" as const, item: "cmd/pitwall/main.go" };
    const subPath = routeSubPath(route)
      .split("/")
      .map((segment) => encodeURIComponent(segment))
      .join("/");
    expect(parseRoute(subPath)).toEqual(route);
  });

  it("opens the Changes tab with nothing chosen", () => {
    expect(parseRoute("")).toEqual({ projectId: null, sessionId: null, tab: "changes", item: null });
    expect(parseRoute("p/-/status")).toEqual({ projectId: "p", sessionId: null, tab: "changes", item: null });
  });

  it("reads the line from the search", () => {
    expect(lineFromSearch("?line=12")).toBe(12);
    expect(lineFromSearch("?line=x")).toBeNull();
    expect(lineFromSearch(undefined)).toBeNull();
  });
});

const twoFiles = `diff --git a/a.txt b/a.txt
index 1..2 100644
--- a/a.txt
+++ b/a.txt
@@ -1,3 +1,3 @@
 one
-two
+deux
 three
diff --git a/gone.txt b/gone.txt
deleted file mode 100644
--- a/gone.txt
+++ /dev/null
@@ -1 +0,0 @@
-bye
`;

describe("patches", () => {
  it("splits a commit's diff into its files, a deleted one by its old path", () => {
    expect(splitPatch(twoFiles).map((file) => file.path)).toEqual(["a.txt", "gone.txt"]);
    expect(splitPatch(twoFiles)[1].patch.startsWith("diff --git a/gone.txt")).toBe(true);
    expect(splitPatch("")).toEqual([]);
  });

  it("finds a line's text on either side", () => {
    const [file] = splitPatch(twoFiles);
    expect(patchLineText(file.patch, 2, true)).toBe("two");
    expect(patchLineText(file.patch, 2, false)).toBe("deux");
    expect(patchLineText(file.patch, 3, false)).toBe("three");
    expect(patchLineText(file.patch, 9, false)).toBeNull();
  });
});

describe("the file tree", () => {
  it("nests folders and sorts them", () => {
    const tree = fileTree(["b.txt", "src/z.ts", "src/lib/a.ts", "a.txt"]);
    expect(tree.files).toEqual(["a.txt", "b.txt"]);
    expect(tree.folders.map((folder) => folder.path)).toEqual(["src"]);
    expect(tree.folders[0].files).toEqual(["src/z.ts"]);
    expect(tree.folders[0].folders[0]).toMatchObject({ name: "lib", path: "src/lib", files: ["src/lib/a.ts"] });
    expect(foldersAbove("src/lib/a.ts")).toEqual(["src", "src/lib"]);
  });
});

describe("go-to-definition", () => {
  const root = mkdtempSync(join(tmpdir(), "definitions-"));
  mkdirSync(join(root, "pkg"));
  writeFileSync(join(root, "pkg", "a.go"), "package pkg\n\nfunc (m *Model) Render() string {\n\treturn Render2()\n}\n\ntype Model struct{}\n");
  writeFileSync(join(root, "b.ts"), "export function render() {}\nconst Model = 1;\nrender();\n");
  writeFileSync(join(root, "c.py"), "def render():\n    pass\n\nMODEL = 3\nx = MODEL\n");

  const definitions = (symbol: string) => {
    const args = ["--json", "-n"];
    for (const pattern of definitionPatterns(symbol)) args.push("-e", pattern);
    const result = spawnSync("rg", [...args, root], { encoding: "utf8" });
    return parseRgMatches(result.stdout, root, 50)
      .map((match) => `${match.path}:${match.line}`)
      .sort();
  };

  it("finds Go methods and types, TS functions and constants, Python defs and module constants", () => {
    expect(definitions("Render")).toEqual(["pkg/a.go:3"]);
    expect(definitions("Model")).toEqual(["b.ts:2", "pkg/a.go:7"]);
    expect(definitions("render")).toEqual(["b.ts:1", "c.py:1"]);
    expect(definitions("MODEL")).toEqual(["c.py:4"]);
  });

  it("finds the name at the offset, or just before it", () => {
    expect(nameAt("\tdefer selfupdate.RecordPane(ui.CloneDir())()", 35)).toBe("CloneDir");
    expect(nameAt("ui.CloneDir()", 11)).toBe("CloneDir");
    expect(nameAt("ui.CloneDir()", 12)).toBeNull();
    expect(nameAt("x := 42", 5)).toBeNull();
    expect(nameAt("", 0)).toBeNull();
  });

  it("puts definitions near the clicked file first", () => {
    const matches = [{ path: "x/y/z.go" }, { path: "a/b.go" }, { path: "a/c/d.go" }];
    expect(sortByCloseness(matches, "a/c/e.go").map((match) => match.path)).toEqual(["a/c/d.go", "a/b.go", "x/y/z.go"]);
  });
});

describe("which changes in a watched folder the page's reads depend on", () => {
  it("counts a moved ref or a new jj operation inside .git and .jj, and nothing else there", () => {
    expect(kindOfPath(".git/refs/heads/main")).toBe("history");
    expect(kindOfPath(".git/HEAD")).toBe("history");
    expect(kindOfPath(".git/packed-refs")).toBe("history");
    expect(kindOfPath(".jj/repo/op_heads/heads/0a1b")).toBe("history");
    expect(kindOfPath(".git/refs/heads/main.lock")).toBe("internal");
    expect(kindOfPath(".git/index")).toBe("internal");
    expect(kindOfPath(".git/fsmonitor--daemon/cookies/1-2")).toBe("internal");
    expect(kindOfPath(".jj/working_copy/tree_state")).toBe("internal");
    expect(kindOfPath("/r/.git")).toBe("internal");
    expect(kindOfPath("cmd/pitwall/main.go")).toBe("file");
  });

  it("reloads the file list on a file added to it or removed from it, whatever the change's type says", () => {
    const affects = affectsFileList("/r", { paths: ["a.go", "sub/b.go"], truncated: false });
    expect(affects({ path: "/r/new.go", type: "create" })).toBe(true);
    expect(affects({ path: "/r/new.go", type: "update" })).toBe(true);
    expect(affects({ path: "/r/a.go", type: "delete" })).toBe(true);
    expect(affects({ path: "/r/sub", type: "delete" })).toBe(true);
    expect(affects({ path: "/r/a.go", type: "update" })).toBe(false);
    expect(affects({ path: "/r/a.go", type: "create" })).toBe(false);
    expect(affects({ path: "/r/a.go.tmp", type: "delete" })).toBe(false);
    expect(affects({ path: "/r/.git/refs/heads/x", type: "create" })).toBe(false);
    expect(affects({ path: "/rb/new.go", type: "create" })).toBe(false);
    expect(affectsFileList("/r", undefined)({ path: "/r/a.go", type: "update" })).toBe(false);
    expect(affectsFileList("/r", undefined)({ path: "/r/a.go", type: "create" })).toBe(true);
  });

  it("reloads the Changes tab on its repos and the session's reviews and ranges, not on pitwall's other files", () => {
    const affects = affectsChangesTab("s1", ["/r", "/home/.claude"]);
    expect(affects({ path: "/r/a.go", type: "update" })).toBe(true);
    expect(affects({ path: "/home/.claude/settings.json", type: "update" })).toBe(true);
    expect(affects({ path: "/state/p/s1/ranges", type: "update" })).toBe(true);
    expect(affects({ path: "/state/p/s1/reviewed/r/a.go", type: "create" })).toBe(true);
    expect(affects({ path: "/state/p/s1/status.md", type: "update" })).toBe(true);
    expect(affects({ path: "/state/p/s1/profile", type: "update" })).toBe(false);
    expect(affects({ path: "/state/p/s1/ratelimits.json", type: "update" })).toBe(false);
    expect(affects({ path: "/state/p/s2/ranges", type: "update" })).toBe(false);
  });

  it("reloads the session list on a status file, and a repo's revisions on its refs", () => {
    expect(affectsSessionList({ path: "/state/p/s1/status.md", type: "update" })).toBe(true);
    expect(affectsSessionList({ path: "/state/p/s1/inbox", type: "update" })).toBe(false);
    expect(affectsRevisions("/r")({ path: "/r/.git/refs/heads/x", type: "create" })).toBe(true);
    expect(affectsRevisions("/r")({ path: "/r/a.go", type: "update" })).toBe(false);
  });
});
