import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { pitwallRefusalReason } from "../lib/commands";
import { sortByCloseness, definitionPatterns, parseRgMatches } from "../lib/definitions";
import { patchLineText, splitPatch } from "../lib/patch";
import {
  branchRangeName,
  commitRangeName,
  decidePlanArgs,
  defaultSession,
  lineCommentArgs,
  pitwallProjectFolderIn,
  requestArgs,
  runPitwallInput,
  type SessionInfo,
} from "../lib/pitwall";
import { fileReferences } from "../lib/references";
import { lineFromSearch, parseRoute, routeSubPath } from "../lib/route";
import { fileTree, foldersAbove } from "../lib/tree";

describe("the pitwall commands the page may run", () => {
  it("allows the JSON reads and the pane's actions", () => {
    for (const args of [
      ["status", "--json", "--session", "s"],
      ["sessions", "--json"],
      ["changes", "--json", "--scope", "branch"],
      ["queue", "--session", "s"],
      ["plan", "approve", "--session", "s", "name"],
      ["replies", "dismiss", "--session", "s", "q"],
      ["later", "add"],
      ["paths", "s"],
    ]) {
      expect(pitwallRefusalReason(args), args.join(" ")).toBeNull();
    }
  });

  it("refuses the hooks, updates, sync and reads without --json", () => {
    for (const args of [[], ["gate"], ["update"], ["sync"], ["migrate", "--force"], ["status"], ["plan", "delete"], ["later"]]) {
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

  it("queues a request with the folds the page has open", () => {
    expect(requestArgs("s", ["First step", "Other"])).toEqual(["queue", "--session", "s", "--open", "First step", "--open", "Other"]);
  });

  it("leaves stdin out of a pitwall call that has none, since bb's RPC refuses undefined", () => {
    const project = { hostId: "h", path: "/r" };
    expect(runPitwallInput(project, ["status", "--json"])).toStrictEqual({ hostId: "h", cwd: "/r", args: ["status", "--json"] });
    expect(runPitwallInput(project, ["queue"], "do it")).toStrictEqual({ hostId: "h", cwd: "/r", args: ["queue"], stdin: "do it" });
  });

  it("decides a plan with a note only when one is written", () => {
    expect(decidePlanArgs("s", "approve", "p", "  ")).toEqual(["plan", "approve", "--session", "s", "p"]);
    expect(decidePlanArgs("s", "reject", "p", " not now ")).toEqual(["plan", "reject", "--session", "s", "--note", "not now", "p"]);
  });

  it("names the branch scope's range as the pane does, and a commit's from its parent", () => {
    expect(branchRangeName(undefined)).toBeUndefined();
    expect(branchRangeName({ baseRef: "main" })).toBe("main..working-copy");
    expect(branchRangeName({ baseRef: "main", source: "feature", exact: true })).toBe("main..feature exact");
    expect(commitRangeName("abc123")).toBe("abc123^..abc123");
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

  it("opens the Status tab with nothing chosen", () => {
    expect(parseRoute("")).toEqual({ projectId: null, sessionId: null, tab: "status", item: null });
    expect(parseRoute("p/-/nonsense")).toEqual({ projectId: "p", sessionId: null, tab: "status", item: null });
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

describe("file references", () => {
  const files = ["cmd/pitwall/main.go", "internal/ui/frame.go", "README.md", "internal/ui/main.go"];

  it("finds the project's paths, with their lines, each once", () => {
    const text = "See `cmd/pitwall/main.go:43` and /repo/internal/ui/frame.go, then cmd/pitwall/main.go:43 again, and README.md.";
    expect(fileReferences(text, "/repo", files)).toEqual([
      { path: "cmd/pitwall/main.go", line: 43 },
      { path: "internal/ui/frame.go", line: null },
      { path: "README.md", line: null },
    ]);
  });

  it("skips paths outside the project, and bare file names that two files share", () => {
    expect(fileReferences("other/x.go:1 and main.go:3 and frame.go:2", "/repo", files)).toEqual([
      { path: "internal/ui/frame.go", line: 2 },
    ]);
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

  it("puts definitions near the clicked file first", () => {
    const matches = [{ path: "x/y/z.go" }, { path: "a/b.go" }, { path: "a/c/d.go" }];
    expect(sortByCloseness(matches, "a/c/e.go").map((match) => match.path)).toEqual(["a/c/d.go", "a/b.go", "x/y/z.go"]);
  });
});
