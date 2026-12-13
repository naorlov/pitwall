// The project's files as a tree of folders, for the sidebar.

export interface TreeFolder {
  name: string;
  /** From the project's folder, "" for the project's own. */
  path: string;
  folders: TreeFolder[];
  files: string[];
}

export function fileTree(paths: readonly string[]): TreeFolder {
  const root: TreeFolder = { name: "", path: "", folders: [], files: [] };
  const folders = new Map<string, TreeFolder>([["", root]]);
  const folderAt = (path: string): TreeFolder => {
    const existing = folders.get(path);
    if (existing !== undefined) return existing;
    const cut = path.lastIndexOf("/");
    const parent = folderAt(cut < 0 ? "" : path.slice(0, cut));
    const folder: TreeFolder = { name: path.slice(cut + 1), path, folders: [], files: [] };
    parent.folders.push(folder);
    folders.set(path, folder);
    return folder;
  };
  for (const path of paths) {
    const cut = path.lastIndexOf("/");
    folderAt(cut < 0 ? "" : path.slice(0, cut)).files.push(path);
  }
  const sort = (folder: TreeFolder) => {
    folder.folders.sort((a, b) => a.name.localeCompare(b.name));
    folder.files.sort((a, b) => a.localeCompare(b));
    folder.folders.forEach(sort);
  };
  sort(root);
  return root;
}

/** The folders on the way to path, which the sidebar opens to show it. */
export function foldersAbove(path: string): string[] {
  const parts = path.split("/").slice(0, -1);
  return parts.map((_, i) => parts.slice(0, i + 1).join("/"));
}
