import { readdirSync } from "node:fs";

const modules = ["engine", "store", "auth", "api", "web", "deploy", "ci", "docs", "config", "app", "deps", "tools", "test", "release"];
const formats = readdirSync(new URL("./test/e2e/formats/", import.meta.url), { withFileTypes: true })
  .filter((d) => d.isDirectory())
  .map((d) => d.name);

export default {
  extends: ["@commitlint/config-conventional"],
  rules: {
    "type-enum": [2, "always", ["feat", "fix", "perf", "refactor", "test", "docs", "build", "ci", "chore", "revert"]],
    "scope-enum": [2, "always", [...modules, ...formats]],
    "subject-case": [0],
    "header-max-length": [2, "always", 100],
  },
};
