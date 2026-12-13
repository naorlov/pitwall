import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    include: ["tests/**/*.test.ts"],
    globalSetup: ["@get-bb/plugin-sdk/testing/vitest-global-setup"],
  },
});
