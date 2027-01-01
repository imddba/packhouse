import { formats } from ".";

const sources = import.meta.glob<string>(
  [
    "/src/**/*.{ts,tsx}",
    "!/src/formats/**",
    "!/src/**/*.test.{ts,tsx}",
    "!/src/test/**",
    "!/src/api/schema.d.ts",
  ],
  {
    eager: true,
    query: "?raw",
    import: "default",
  },
);

const names = Object.keys(formats).join("|");
const literal = new RegExp(`["'\`](?:${names})["'\`]`);

describe("format branches", () => {
  it("reads the portal sources", () => {
    expect(Object.keys(sources)).toContain("/src/pages/repository.tsx");
    expect(Object.keys(sources)).toContain("/src/components/upload-done.tsx");
  });

  it("keeps format names out of code outside src/formats", () => {
    const offending = Object.entries(sources).flatMap(([path, source]) =>
      source
        .split("\n")
        .map((line, i) => ({ path, line: i + 1, text: line.trim() }))
        .filter(
          ({ text }) =>
            literal.test(text) || /format\s*[!=]==\s*["'`]|["'`]\s*[!=]==\s*[\w.]*format\b/i.test(text),
        ),
    );
    expect(offending).toEqual([]);
  });
});
