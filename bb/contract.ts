// The calls between the page, the server entry and the host entry. The page asks the server, which
// passes each call on to the host entry of the machine whose files it is about, where pitwall runs.
import { defineRpcContract, type ExperimentalHostSignals } from "@get-bb/plugin-sdk";
import { z } from "zod";

const commandResult = z.object({
  exitCode: z.number(),
  stdout: z.string(),
  stderr: z.string(),
});

const pitwallInput = z.object({
  cwd: z.string(),
  args: z.array(z.string()),
  stdin: z.string().optional(),
});

const fileList = z.object({ paths: z.array(z.string()), truncated: z.boolean() });

const fileContent = z.object({
  content: z.string().nullable(),
  /** Why there is no content. */
  reason: z.enum(["missing", "binary", "too-large"]).optional(),
});

const definitionMatch = z.object({ path: z.string(), line: z.number(), text: z.string() });

export type CommandResult = z.infer<typeof commandResult>;
export type DefinitionMatch = z.infer<typeof definitionMatch>;

export const hostContract = defineRpcContract({
  runPitwall: { input: pitwallInput, output: commandResult },
  listFiles: { input: z.object({ root: z.string() }), output: fileList, experimental_retryable: true },
  readFile: { input: z.object({ path: z.string() }), output: fileContent, experimental_retryable: true },
  findDefinitions: {
    input: z.object({ root: z.string(), symbol: z.string() }),
    output: z.object({ matches: z.array(definitionMatch) }),
    experimental_retryable: true,
  },
  watch: { input: z.object({ roots: z.array(z.string()) }), output: z.object({ watching: z.array(z.string()) }) },
});

const folderChange = z.object({ path: z.string(), type: z.enum(["create", "delete", "update"]) });

export const hostSignals = {
  /** changes is null when anything in the roots may have changed. */
  "folder-changed": { payload: z.object({ roots: z.array(z.string()), changes: z.array(folderChange).nullable() }) },
} satisfies ExperimentalHostSignals;

const onHost = z.object({ hostId: z.string() });

export const projectSchema = z.object({ id: z.string(), name: z.string(), hostId: z.string(), path: z.string() });
export type Project = z.infer<typeof projectSchema>;

export const pageContract = defineRpcContract({
  projects: { input: z.null(), output: z.object({ projects: z.array(projectSchema) }) },
  runPitwall: { input: onHost.extend(pitwallInput.shape), output: commandResult },
  listFiles: { input: onHost.extend({ root: z.string() }), output: fileList },
  readFile: { input: onHost.extend({ path: z.string() }), output: fileContent },
  findDefinitions: {
    input: onHost.extend({ root: z.string(), symbol: z.string() }),
    output: z.object({ matches: z.array(definitionMatch) }),
  },
  watch: { input: onHost.extend({ roots: z.array(z.string()) }), output: z.object({ watching: z.array(z.string()) }) },
});

export { FOLDER_CHANGED_CHANNEL } from "./lib/channels.js";
