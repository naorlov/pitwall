// Paths in a reply, a plan or a step, such as `cmd/pitwall/main.go:43`, that name a file of the
// project, so the page can open it at the line.

export interface FileReference {
  path: string;
  line: number | null;
}

const referencePattern = /(?:^|[\s`'"(\[])((?:~|\/)?[\w.@-]+(?:\/[\w.@-]+)*\.[\w]+)(?::(\d+))?/g;

/**
 * The project's files text names, by path from the project's folder, each once and in order. A
 * name that isn't a path, such as `main.go`, counts when one file of the project has it.
 */
export function fileReferences(text: string, projectPath: string, files: readonly string[]): FileReference[] {
  const known = new Set(files);
  const byName = new Map<string, string[]>();
  for (const file of files) {
    const name = file.slice(file.lastIndexOf("/") + 1);
    byName.set(name, [...(byName.get(name) ?? []), file]);
  }
  const found: FileReference[] = [];
  const seen = new Set<string>();
  for (const match of text.matchAll(referencePattern)) {
    let path = match[1];
    if (path.startsWith(projectPath + "/")) path = path.slice(projectPath.length + 1);
    if (!known.has(path)) {
      const sameName = path.includes("/") ? undefined : byName.get(path);
      if (sameName?.length !== 1) continue;
      path = sameName[0];
    }
    const line = match[2] === undefined ? null : Number(match[2]);
    const key = `${path}:${line ?? ""}`;
    if (seen.has(key)) continue;
    seen.add(key);
    found.push({ path, line });
  }
  return found;
}
