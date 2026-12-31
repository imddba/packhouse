import "@testing-library/jest-dom/vitest";
import "@/i18n";
import { cleanup, configure } from "@testing-library/react";
import { afterAll, afterEach, beforeAll } from "vitest";

import { setLanguage } from "@/i18n";

import { resetDb, server } from "./server";

configure({ asyncUtilTimeout: 4000 });

beforeAll(() => {
  setLanguage("en");
  server.listen({ onUnhandledFrame: "error" });
});

afterEach(() => {
  cleanup();
  server.resetHandlers();
  resetDb();
  localStorage.clear();
});

afterAll(() => server.close());
