import { createFakePluginHost, type ExperimentalFakeHostRpcCall } from "@get-bb/plugin-sdk/testing";
import { describe, expect, it } from "vitest";
import plugin from "../server";

function fakeHost() {
  const calls: ExperimentalFakeHostRpcCall[] = [];
  const fake = createFakePluginHost({
    pluginId: "pitwall",
    sdk: {
      projects: {
        list: async () => [
          {
            id: "proj_1",
            name: "status-pane",
            sources: [
              { type: "local_path", hostId: "host_1", path: "/Users/me/status-pane" },
              { type: "git_remote", hostId: null, path: "" },
            ],
          },
        ],
      },
    } as never,
    experimental_callHostRpc: async (call) => {
      calls.push(call);
      if (call.method === "runPitwall") return { exitCode: 0, stdout: "[]", stderr: "" };
      return { watching: [] };
    },
  });
  return { ...fake, calls };
}

describe("the server entry", () => {
  it("lists bb's projects that have a folder on a machine", async () => {
    const { bb, harness } = fakeHost();
    await plugin(bb);
    expect(await harness.behavior.callRpc("projects", null)).toEqual({
      projects: [{ id: "proj_1", name: "status-pane", hostId: "host_1", path: "/Users/me/status-pane" }],
    });
    await harness.lifecycle.dispose();
  });

  it("runs pitwall on the project's machine", async () => {
    const { bb, harness, calls } = fakeHost();
    await plugin(bb);
    const result = await harness.behavior.callRpc("runPitwall", {
      hostId: "host_1",
      cwd: "/Users/me/status-pane",
      args: ["sessions", "--json"],
    });
    expect(result).toEqual({ exitCode: 0, stdout: "[]", stderr: "" });
    expect(calls).toMatchObject([
      { method: "runPitwall", hostId: "host_1", input: { cwd: "/Users/me/status-pane", args: ["sessions", "--json"] } },
    ]);
    await harness.lifecycle.dispose();
  });

  it("tells open pages when a watched folder changes", async () => {
    const { bb, harness } = fakeHost();
    await plugin(bb);
    await harness.behavior.experimental_emitHostSignal("host_1", "folder-changed", { roots: ["/Users/me/status-pane"], changes: [{ path: "/Users/me/status-pane/a.go", type: "update" }] });
    expect(harness.inspection.realtimeSignals).toEqual([
      { channel: "folder-changed", payload: { hostId: "host_1", roots: ["/Users/me/status-pane"], changes: [{ path: "/Users/me/status-pane/a.go", type: "update" }] } },
    ]);
    await harness.lifecycle.dispose();
  });
});
