// Go-to-definition without a language server: ripgrep for the lines that define a name in the
// languages this machine's projects use (Go, TypeScript and JavaScript, Python, Kotlin, Rust, Lua).

export const symbolPattern = /^[A-Za-z_$][\w$]*$/;

/** The name text has at offset, or just before it, or null when there is none there. */
export function nameAt(text: string, offset: number): string | null {
  const isNameChar = (char: string | undefined) => char !== undefined && /[\w$]/.test(char);
  let start = Math.min(Math.max(offset, 0), text.length);
  if (!isNameChar(text[start]) && isNameChar(text[start - 1])) start--;
  if (!isNameChar(text[start])) return null;
  let end = start;
  while (isNameChar(text[start - 1])) start--;
  while (isNameChar(text[end])) end++;
  const name = text.slice(start, end);
  return symbolPattern.test(name) ? name : null;
}

/** The patterns, for rg -e, of lines that define symbol. */
export function definitionPatterns(symbol: string): string[] {
  const name = symbol.replace(/\$/g, "\\$");
  return [
    // Go functions and methods, Rust and Kotlin functions, TS/JS functions, Python defs, Lua functions.
    `\\b(func|fn|fun|function\\*?|def|local function)\\s+(\\([^)]*\\)\\s*)?${name}\\b`,
    `\\b(type|class|interface|enum|struct|trait|object|mod)\\s+${name}\\b`,
    `\\b(const|let|var|val|static)\\s+${name}\\b`,
    // A module-level assignment, as Python, Lua and Go const blocks write them.
    `^\\s*${name}\\s*(:[^=]*)?=[^=]`,
  ];
}

interface RgMatchMessage {
  type: "match";
  data: { path: { text?: string }; lines: { text?: string }; line_number: number };
}

/** The matches in rg --json output, at most limit of them, with paths relative to root. */
export function parseRgMatches(output: string, root: string, limit: number) {
  const matches: { path: string; line: number; text: string }[] = [];
  for (const line of output.split("\n")) {
    if (matches.length >= limit) break;
    if (!line.startsWith('{"type":"match"')) continue;
    const message = JSON.parse(line) as RgMatchMessage;
    const path = message.data.path.text;
    if (path === undefined) continue;
    const relative = path.startsWith(root + "/") ? path.slice(root.length + 1) : path;
    matches.push({ path: relative, line: message.data.line_number, text: (message.data.lines.text ?? "").trimEnd() });
  }
  return matches;
}

/** Definitions first by how close their file is to the file the name was clicked in. */
export function sortByCloseness<T extends { path: string }>(matches: T[], fromPath: string): T[] {
  const fromParts = fromPath.split("/").slice(0, -1);
  // The folders to go up and then down from one file's folder to the other's.
  const distance = (path: string) => {
    const parts = path.split("/").slice(0, -1);
    let shared = 0;
    while (shared < parts.length && shared < fromParts.length && parts[shared] === fromParts[shared]) shared++;
    return fromParts.length - shared + (parts.length - shared);
  };
  return [...matches].sort((a, b) => distance(a.path) - distance(b.path));
}
