// The server entry: lists bb's projects with a folder on a machine, and passes the page's calls on
// to the host entry of that machine. A folder changing there reaches every open page as a signal.
import type { BbPluginApi } from "@get-bb/plugin-sdk";
import { FOLDER_CHANGED_CHANNEL, hostContract, hostSignals, pageContract, type Project } from "./contract.js";

export default async function plugin(bb: BbPluginApi) {
  const host = bb.hosts.experimental_client({ contract: hostContract, experimental_signals: hostSignals });

  const unsubscribe = host.experimental_onSignal("folder-changed", ({ hostId, payload }) => {
    bb.realtime.publish(FOLDER_CHANGED_CHANNEL, { hostId, roots: payload.roots, changes: payload.changes });
  });
  bb.onDispose(unsubscribe);

  bb.rpc.register(pageContract, {
    projects: async () => {
      const projects: Project[] = [];
      for (const project of await bb.sdk.projects.list()) {
        for (const source of project.sources) {
          if (source.type === "local_path" && source.hostId) {
            projects.push({ id: project.id, name: project.name, hostId: source.hostId, path: source.path });
          }
        }
      }
      return { projects };
    },
    runPitwall: ({ hostId, ...input }) => host.call("runPitwall", input, { hostId }),
    listFiles: ({ hostId, root }) => host.call("listFiles", { root }, { hostId }),
    readFile: ({ hostId, path }) => host.call("readFile", { path }, { hostId }),
    findDefinitions: ({ hostId, root, symbol }) => host.call("findDefinitions", { root, symbol }, { hostId }),
    watch: ({ hostId, roots }) => host.call("watch", { roots }, { hostId }),
  });
}
