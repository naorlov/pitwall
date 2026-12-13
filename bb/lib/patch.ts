// A commit's diff holds every file it changed; bb's diff viewer takes one file at a time.

export interface FilePatch {
  path: string;
  patch: string;
}

/** The diff's files in order, each with its path: the new one, or the old one for a deleted file. */
export function splitPatch(diff: string): FilePatch[] {
  const files: FilePatch[] = [];
  const starts = [...diff.matchAll(/^diff --git /gm)].map((match) => match.index ?? 0);
  for (const [i, start] of starts.entries()) {
    const patch = diff.slice(start, starts[i + 1] ?? diff.length);
    files.push({ path: patchPath(patch), patch });
  }
  return files;
}

export function patchPath(patch: string): string {
  const newPath = /^\+\+\+ b\/(.+)$/m.exec(patch)?.[1];
  if (newPath !== undefined) return newPath.trimEnd();
  const oldPath = /^--- a\/(.+)$/m.exec(patch)?.[1];
  if (oldPath !== undefined) return oldPath.trimEnd();
  return /^diff --git a\/.+ b\/(.+)$/m.exec(patch)?.[1]?.trimEnd() ?? "";
}

/** The text of a line of the diff's old or new side, for a comment's --line-text. */
export function patchLineText(patch: string, line: number, old: boolean): string | null {
  let oldLine = 0;
  let newLine = 0;
  for (const row of patch.split("\n")) {
    const hunk = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(row);
    if (hunk) {
      oldLine = Number(hunk[1]);
      newLine = Number(hunk[2]);
      continue;
    }
    if (oldLine === 0 && newLine === 0) continue;
    const mark = row[0];
    const text = row.slice(1);
    if (mark === " ") {
      if ((old ? oldLine : newLine) === line) return text;
      oldLine++;
      newLine++;
    } else if (mark === "-") {
      if (old && oldLine === line) return text;
      oldLine++;
    } else if (mark === "+") {
      if (!old && newLine === line) return text;
      newLine++;
    }
  }
  return null;
}
