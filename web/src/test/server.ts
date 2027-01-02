import { http, HttpResponse } from "msw";
import { setupServer } from "msw/node";

import type { Schemas } from "@/api/client";

type Db = {
  session: Schemas["SessionInfo"] | null;
  repositories: Schemas["Repository"][];
  tokens: Schemas["Token"][];
  users: Schemas["User"][];
  grants: Schemas["Grant"][];
  audit: Schemas["AuditEntry"][];
  components: Schemas["ComponentSummary"][];
  component: Schemas["ComponentDetail"];
  versions: Schemas["ComponentVersionSummary"][];
  versionDetails: Record<string, Schemas["VersionDetails"]>;
  browse: Record<string, Schemas["BrowseEntry"][]>;
  namespaces: Schemas["Namespace"][];
  webhooks: Schemas["Webhook"][];
  deliveries: Schemas["WebhookDelivery"][];
  nexus: Schemas["NexusRepository"][];
  migrations: Schemas["MigrationJob"][];
  migrationItems: Schemas["MigrationItem"][];
  requests: { method: string; path: string; body?: unknown; headers: Headers }[];
  systemInfo: Schemas["SystemInfo"];
  systemOverview: Schemas["SystemOverview"];
  authSettings: Schemas["AuthSettings"];
  jobs: Schemas["Job"][];
  orphanReport: Schemas["OrphanReport"] | null;
  cleanupPolicies: Schemas["CleanupPolicy"][];
  recycleBin: Schemas["RecycleBinEntry"][];
  previewRequested: Set<number>;
};

const now = "2026-12-31T10:00:00Z";

const counters = (c: Partial<Schemas["MigrationCounters"]> = {}): Schemas["MigrationCounters"] => ({
  listed: 0,
  imported: 0,
  skipped: 0,
  failed: 0,
  derived: 0,
  out_of_window: 0,
  bytes: 0,
  ...c,
});

const migrationItem = (
  id: number,
  status: Schemas["MigrationItemStatus"],
  extra: Partial<Schemas["MigrationItem"]> = {},
): Schemas["MigrationItem"] => ({
  id,
  repository: "releases",
  target: "maven-releases",
  path: `com/company/lib/1.${id}/lib-1.${id}.jar`,
  status,
  size: 4096,
  sha1: "b".repeat(40),
  checksum: status === "imported" ? "match" : "not_checked",
  created_at: now,
  ...extra,
});

export const adminSession: Schemas["SessionInfo"] = {
  user_id: 1,
  username: "admin",
  display_name: "Administrator",
  groups: ["pkg-admins", "team-a"],
  admin: true,
  must_change_password: false,
  source: "local",
  personal_token_max_days: 365,
};

const details = (version: string): Schemas["VersionDetails"] => ({
  description: "Demo library",
  license: "Apache-2.0",
  homepage: "https://demo.example.com",
  repository_url: "https://git.example.com/demo/lib",
  readme_html: `<h1 id="readme-demo">Demo ${version}</h1><p>See <a href="https://git.example.com/demo/lib/blob/HEAD/docs.md" rel="nofollow noreferrer noopener" target="_blank">docs</a></p>`,
  readme_truncated: version === "1.0.0",
  deprecated: "",
  dependencies: [
    { name: "org.slf4j:slf4j-api", version: "2.0.9" },
    { name: "junit:junit", version: "4.13.2", scope: "test" },
  ],
  keywords: ["logging", "demo"],
  authors: ["Ann Lee <ann@example.com>"],
});

export const asset = (path: string, id = 1): Schemas["Asset"] => ({
  id,
  repository: "maven-releases",
  path,
  download_url: `/repository/maven-releases/${path}`,
  size: 2048,
  sha256: "a".repeat(64),
  sha1: "b".repeat(40),
  md5: "c".repeat(32),
  uploaded_by: "admin",
  download_count: 3,
  created_at: now,
});

function initial(): Db {
  return {
    session: adminSession,
    repositories: [
      {
        name: "maven-releases",
        format: "maven",
        stats: { packages: 3, files: 12, bytes: 2048, computed_at: now },
        type: "hosted",
        url: "http://localhost/repository/maven-releases/",
        visibility: "public",
        write_policy: "deny_redeploy",
        settings: { maven: { version_policy: "release" } },
        bucket: "pkg-maven-hosted",
        can_write: true,
        can_delete: true,
        can_admin: true,
        member_of: ["maven-public"],
        migration_state: "local",
        created_at: now,
      },
      {
        name: "maven-snapshots",
        format: "maven",
        type: "hosted",
        url: "http://localhost/repository/maven-snapshots/",
        visibility: "public",
        write_policy: "allow_redeploy",
        settings: { maven: { version_policy: "snapshot" } },
        can_write: true,
        can_admin: true,
        migration_state: "local",
        created_at: now,
      },
      {
        name: "maven-central",
        format: "maven",
        type: "proxy",
        url: "http://localhost/repository/maven-central/",
        visibility: "public",
        proxy: { upstream_url: "https://repo1.maven.org/maven2/", mode: "online", auth_type: "" },
        can_write: false,
        can_admin: true,
        migration_state: "local",
        created_at: now,
      },
      {
        name: "maven-public",
        format: "maven",
        type: "group",
        url: "http://localhost/repository/maven-public/",
        visibility: "public",
        members: ["maven-releases", "maven-central"],
        write_member: "maven-releases",
        can_write: true,
        can_admin: true,
        migration_state: "local",
        created_at: now,
      },
      {
        name: "go-hosted",
        format: "go",
        type: "hosted",
        url: "http://localhost:8080/repository/go-hosted/",
        visibility: "private",
        write_policy: "deny_redeploy",
        allowed_names: ["git.example.com/team/*", "git.example.com/infra/..."],
        can_write: true,
        can_admin: true,
        migration_state: "local",
        created_at: now,
      },
      {
        name: "go-proxy",
        format: "go",
        type: "proxy",
        url: "http://localhost:8080/repository/go-proxy/",
        visibility: "public",
        proxy: {
          upstream_url: "https://proxy.golang.org",
          mode: "online",
          auth_type: "",
        },
        settings: { go: { sumdb_name: "sum.golang.org", sumdb_url: "https://sum.golang.org" } },
        can_write: false,
        can_admin: true,
        migration_state: "local",
        created_at: now,
      },
      {
        name: "go-group",
        format: "go",
        type: "group",
        url: "http://localhost:8080/repository/go-group/",
        visibility: "public",
        members: ["go-hosted", "go-proxy"],
        write_member: "go-hosted",
        can_write: true,
        can_admin: true,
        migration_state: "local",
        created_at: now,
      },
    ],
    tokens: [
      {
        id: 7,
        name: "ci",
        display_prefix: "pkg_abcd",
        scopes: ["read", "write"],
        repositories: [],
        expires_at: now,
        created_at: now,
        created_by: "admin",
      },
    ],
    users: [
      {
        id: 2,
        username: "alice",
        source: "local",
        status: "active",
        groups: ["team-a"],
        must_change_password: false,
        created_at: now,
        display_name: "Alice",
      },
      {
        id: 4,
        username: "sso-bob",
        source: "oidc",
        status: "active",
        groups: ["team-b"],
        must_change_password: false,
        created_at: now,
        email: "bob@example.com",
      },
    ],
    grants: [
      {
        id: 3,
        subject_type: "group",
        subject: "team-a",
        action: "write",
        repository: "maven-releases",
        created_at: now,
      },
    ],
    audit: [
      {
        occurred_at: now,
        actor: "admin",
        action: "upload",
        repository: "maven-releases",
        path: "a/b.jar",
        result: "success",
      },
    ],
    components: [
      {
        id: 11,
        repository: "maven-releases",
        format: "maven",
        name: "com.company.demo:demo-lib",
        namespace: "com.company.demo",
        latest_version: "1.0.0",
        description: "Demo library",
        version_count: 1,
        download_count: 7,
        updated_at: now,
      },
    ],
    component: {
      id: 11,
      repository: "maven-releases",
      format: "maven",
      name: "com.company.demo:demo-lib",
      namespace: "com.company.demo",
      latest_version: "1.0.0",
      description: "Demo library",
      version_count: 2,
      download_count: 7,
      last_downloaded_at: now,
      updated_at: now,
      can_delete: true,
      can_deprecate: false,
      tags: { latest: "1.0.0", next: "1.1.0-rc.1" },
      details: details("1.0.0"),
    },
    versions: [
      {
        version: "1.0.0",
        status: "normal",
        published_by: "admin",
        published_at: now,
        prerelease: false,
        tags: ["latest"],
        file_count: 1,
        size: 1024,
        download_count: 5,
      },
      {
        version: "0.9.0",
        status: "deprecated",
        published_by: "alice",
        published_at: now,
        prerelease: false,
        tags: [],
        notice: { kind: "deprecated", message: "use 1.x" },
        file_count: 1,
        size: 512,
        download_count: 2,
      },
    ],
    versionDetails: { "1.0.0": details("1.0.0"), "0.9.0": { ...details("0.9.0"), readme_html: "" } },
    browse: {
      "": [{ name: "com", path: "com", is_dir: true }],
      com: [{ name: "demo.jar", path: "com/demo.jar", is_dir: false, asset: asset("com/demo.jar", 5) }],
    },
    namespaces: [
      {
        id: 1,
        format: "maven",
        prefix: "com.company",
        owner_group: "pkg-admins",
        status: "approved",
        requested_by: "admin",
        reviewed_by: "admin",
        created_at: now,
        updated_at: now,
      },
      {
        id: 2,
        format: "go",
        prefix: "git.example.com/team-a/",
        owner_group: "team-a",
        status: "pending",
        requested_by: "alice",
        created_at: now,
        updated_at: now,
      },
    ],
    webhooks: [
      {
        id: 1,
        name: "chat",
        url: "https://hooks.example/chat",
        events: ["asset.published", "version.purged"],
        repository: "maven-releases",
        package_pattern: "com.company.*",
        enabled: true,
        created_by: "admin",
        created_at: now,
        updated_at: now,
      },
    ],
    deliveries: [
      {
        id: 5,
        event_id: "e5",
        event_type: "asset.published",
        status: "pending",
        attempts: 2,
        last_status_code: 502,
        last_error: "endpoint returned HTTP 502",
        next_attempt_at: now,
        created_at: now,
      },
      {
        id: 4,
        event_id: "e4",
        event_type: "version.purged",
        status: "succeeded",
        attempts: 1,
        last_status_code: 200,
        created_at: now,
      },
    ],
    nexus: [
      {
        name: "releases",
        format: "maven2",
        type: "hosted",
        supported: true,
        packhouse_format: "maven",
        packhouse_exists: false,
      },
      {
        name: "central",
        format: "maven2",
        type: "proxy",
        supported: true,
        packhouse_format: "maven",
        remote_url: "https://repo1.maven.org/maven2/",
        packhouse_exists: true,
        packhouse_type: "proxy",
      },
      {
        name: "public",
        format: "maven2",
        type: "group",
        supported: true,
        packhouse_format: "maven",
        members: ["releases", "central"],
        packhouse_exists: false,
      },
      { name: "pypi-hosted", format: "pypi", type: "hosted", supported: false, packhouse_exists: false },
    ],
    migrations: [
      {
        id: 2,
        name: "nightly",
        mode: "import",
        status: "running",
        nexus_url: "https://nexus.example.com",
        username: "reader",
        conflict: "skip",
        rate_limit_bytes_per_second: 2 * 1024 * 1024,
        rate_limit_files_per_second: 20,
        since: "2026-12-01T00:00:00Z",
        repositories: [
          {
            source: "releases",
            source_type: "hosted",
            source_format: "maven2",
            target: "maven-releases",
            action: "import",
            done: false,
            counters: counters({
              listed: 120,
              imported: 80,
              skipped: 5,
              failed: 2,
              derived: 30,
              bytes: 3 * 1024 * 1024,
            }),
          },
          {
            source: "central",
            source_type: "proxy",
            source_format: "maven2",
            target: "maven-central",
            action: "configure",
            message: "proxy configured; cache not copied",
            done: true,
            counters: counters(),
          },
        ],
        totals: counters({
          listed: 120,
          imported: 80,
          skipped: 5,
          failed: 2,
          derived: 30,
          bytes: 3 * 1024 * 1024,
        }),
        current_repository: "releases",
        created_by: "admin",
        created_at: now,
        started_at: now,
        updated_at: now,
      },
      {
        id: 1,
        name: "",
        mode: "assess",
        status: "failed",
        nexus_url: "https://old-nexus.example.com",
        conflict: "overwrite",
        repositories: [],
        totals: counters({ listed: 10, imported: 9, failed: 1 }),
        error: "nexus returned HTTP 503",
        created_by: "admin",
        created_at: now,
        started_at: now,
        finished_at: now,
        updated_at: now,
      },
    ],
    migrationItems: [
      migrationItem(1, "imported", { sha256: "a".repeat(64) }),
      migrationItem(2, "skipped", { reason: "already exists" }),
      migrationItem(3, "failed", { reason: "download failed: HTTP 500", checksum: "unavailable" }),
      migrationItem(4, "imported", { checksum: "mismatch", path: "com/company/lib/broken.jar" }),
    ],
    requests: [],
    systemOverview: { version: "0.1.0", commit: "abc", replica: "node-a" },
    systemInfo: {
      version: "0.1.0",
      commit: "abc",
      base_url: "http://localhost",
      formats: ["maven", "go"],
      downloads: [
        { name: "packhouse-darwin-arm64", os: "darwin", arch: "arm64", size: 41943040 },
        { name: "packhouse-linux-amd64", os: "linux", arch: "amd64", size: 44040192 },
      ],
      password_min_length: 12,
      login_methods: { local: true, oidc: false },
    },
    authSettings: {
      login_methods: { local: true, oidc: true },
      oidc_configured: true,
      emergency_admin: "rescue",
    },
    jobs: [
      {
        name: "recycle",
        schedule: "every 1h0m0s",
        timing: { kind: "every", every_seconds: 3600 },
        running: false,
        next_run_at: now,
        last_started_at: now,
        last_finished_at: now,
        last_result: "succeeded",
        last_items: 12,
        last_duration_ms: 1500,
        last_summary: { deleted: 12, bytes: 4096 },
      },
      {
        name: "metadata_export",
        schedule: "daily at 03:00 Local",
        timing: { kind: "daily", at: "03:00", time_zone: "Local" },
        running: true,
        owner: "node-a",
        lease_until: now,
        last_started_at: now,
        last_result: "failed",
        last_error: "storage unavailable",
        last_report: "pkg-meta/metadata/x.json.gz",
        last_items: 0,
        last_duration_ms: 20,
        last_summary: {},
      },
      {
        name: "orphan_scan",
        schedule: "weekly on Sunday at 03:00 Local",
        timing: { kind: "weekly", at: "03:00", weekday: 0, time_zone: "Asia/Shanghai" },
        running: false,
        requested_at: now,
        next_run_at: now,
        last_items: 0,
        last_duration_ms: 0,
        last_summary: {},
      },
      {
        name: "reindex",
        schedule: "on demand",
        timing: { kind: "on_demand" },
        running: false,
        last_items: 0,
        last_duration_ms: 0,
        last_summary: {},
      },
    ],
    orphanReport: {
      key: "reports/orphans/orphans-20261231T030000Z.json",
      generated_at: now,
      buckets: ["pkgt-maven-hosted"],
      scanned: 120,
      orphans: 2,
      orphan_bytes: 3072,
      truncated: false,
      items: [
        {
          bucket: "pkgt-maven-hosted",
          key: "maven-releases/com/x/orphan.jar",
          size: 1024,
          last_modified: now,
          reason: "not_indexed",
        },
        {
          bucket: "pkgt-maven-hosted",
          key: "retired/y.jar",
          size: 2048,
          last_modified: now,
          reason: "unknown_repository",
        },
      ],
    },
    cleanupPolicies: [
      {
        id: 1,
        repository: "maven-releases",
        name: "keep five",
        enabled: false,
        rules: { keep_latest: 5, exclude_versions: ["1.*"] },
        created_by: "admin",
        last_run_deleted: 0,
        last_run_bytes: 0,
        created_at: now,
        updated_at: now,
      },
      {
        id: 2,
        repository: "maven-releases",
        name: "old snapshots",
        enabled: true,
        rules: { older_than_days: 30, release_type: "snapshot", min_keep: 2 },
        created_by: "admin",
        previewed_at: now,
        last_run_at: now,
        last_run_deleted: 3,
        last_run_bytes: 2048,
        created_at: now,
        updated_at: now,
      },
    ],
    previewRequested: new Set(),
    recycleBin: [
      recycled(1, "com/company/demo/demo-lib/0.8.0/demo-lib-0.8.0.jar", { version: "0.8.0" }),
      recycled(2, "com/company/demo/demo-lib/0.8.0/demo-lib-0.8.0.pom", { version: "0.8.0" }),
      recycled(3, "notes/readme.txt", { component_id: undefined, package: undefined, can_purge: false }),
    ],
  };
}

function recycled(
  id: number,
  path: string,
  extra: Partial<Schemas["RecycleBinEntry"]> = {},
): Schemas["RecycleBinEntry"] {
  return {
    id,
    repository: "maven-releases",
    path,
    size: 1024,
    component_id: 11,
    package: "com.company.demo:demo-lib",
    deleted_by: "alice",
    deleted_at: now,
    expires_at: "2027-01-07T10:00:00Z",
    can_purge: true,
    ...extra,
  };
}

function page<T>(items: T[], request: Request, fallback = 50) {
  const url = new URL(request.url);
  const start = Number(url.searchParams.get("cursor") ?? 0);
  const limit = Number(url.searchParams.get("limit") ?? fallback);
  const end = start + limit;
  return { items: items.slice(start, end), next_cursor: end < items.length ? String(end) : undefined };
}

export let db: Db = initial();

export function resetDb() {
  db = initial();
}

const err = (status: number, code: Schemas["ErrorCode"], message: string) =>
  HttpResponse.json({ code, message, request_id: "r1" }, { status });

async function record(request: Request) {
  const url = new URL(request.url);
  let body: unknown;
  if (request.method !== "GET" && request.method !== "DELETE") {
    const type = request.headers.get("content-type") ?? "";
    body = type.includes("json") ? await request.clone().json() : undefined;
  }
  db.requests.push({
    method: request.method,
    path: url.pathname + url.search,
    body,
    headers: request.headers,
  });
}

const handlers = [
  http.all("*/api/v1/*", async ({ request }) => {
    await record(request);
    return undefined;
  }),
  http.post("*/api/internal/purge", async ({ request }) => {
    await record(request);
    const body = (await request.json()) as {
      repository: string;
      path?: string;
      target: string;
      deny?: boolean;
    };
    if (body.path === "conflict.jar") return err(503, "unavailable", "storage delete failed");
    const files =
      body.target === "version"
        ? [
            { path: "com/company/demo/demo-lib/1.0.0/demo-lib-1.0.0.jar", sha256: "a".repeat(64) },
            { path: "com/company/demo/demo-lib/1.0.0/demo-lib-1.0.0.pom", sha256: "d".repeat(64) },
          ]
        : [{ path: body.path ?? "", sha256: "a".repeat(64) }];
    return HttpResponse.json({
      repository: body.repository,
      files,
      version_purged: body.target === "version",
      denied: !!body.deny,
    });
  }),
  http.get("*/api/v1/system/info", () => HttpResponse.json(db.systemInfo)),
  http.get("*/api/v1/system/overview", () => HttpResponse.json(db.systemOverview)),
  http.get("*/api/v1/settings/auth", () => HttpResponse.json(db.authSettings)),
  http.put("*/api/v1/settings/auth", async ({ request }) => {
    const body = (await request.json()) as Schemas["LoginMethods"];
    if (!body.local && !body.oidc) {
      return err(400, "invalid_argument", "at least one login method must stay switched on");
    }
    db.authSettings = { ...db.authSettings, login_methods: body };
    db.systemInfo = { ...db.systemInfo, login_methods: body };
    return HttpResponse.json(db.authSettings);
  }),
  http.get("*/api/v1/session", () =>
    db.session ? HttpResponse.json(db.session) : err(401, "unauthenticated", "no session"),
  ),
  http.post("*/api/v1/session", async ({ request }) => {
    const body = (await request.json()) as { username: string; password: string };
    if (body.password !== "secret") return err(401, "unauthenticated", "bad credentials");
    db.session = {
      ...adminSession,
      username: body.username,
      must_change_password: body.username === "fresh",
    };
    return HttpResponse.json(db.session);
  }),
  http.delete("*/api/v1/session", () => {
    db.session = null;
    return new HttpResponse(null, { status: 204 });
  }),
  http.put("*/api/v1/session/password", async ({ request }) => {
    const body = (await request.json()) as { current_password: string };
    if (body.current_password !== "secret") return err(401, "unauthenticated", "wrong password");
    if (db.session) db.session = { ...db.session, must_change_password: false };
    return new HttpResponse(null, { status: 204 });
  }),
  http.get("*/api/v1/repositories", () => HttpResponse.json({ items: db.repositories })),
  http.post("*/api/v1/repositories", async ({ request }) => {
    const body = (await request.json()) as Schemas["RepositoryInput"];
    if (db.repositories.some((r) => r.name === body.name)) return err(409, "conflict", "repository exists");
    const { groups, ...rest } = body;
    const repo = {
      ...rest,
      url: `http://localhost/repository/${body.name}/`,
      visibility: body.visibility ?? "public",
      migration_state: "local",
      created_at: now,
      member_of: body.type === "group" ? undefined : (groups ?? []),
    };
    for (const g of db.repositories)
      if (groups?.includes(g.name)) g.members = [...(g.members ?? []), body.name];
    db.repositories.push(repo as Schemas["Repository"]);
    return HttpResponse.json(repo, { status: 201 });
  }),
  http.get("*/api/v1/repositories/:name", ({ params }) => {
    const repo = db.repositories.find((r) => r.name === params.name);
    return repo ? HttpResponse.json(repo) : err(404, "not_found", "repository not found");
  }),
  http.put("*/api/v1/repositories/:name", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["RepositoryUpdate"];
    const repo = db.repositories.find((r) => r.name === params.name);
    if (!repo) return err(404, "not_found", "repository not found");
    Object.assign(repo, body);
    return HttpResponse.json(repo);
  }),
  http.delete("*/api/v1/repositories/:name", ({ params }) => {
    db.repositories = db.repositories.filter((r) => r.name !== params.name);
    return new HttpResponse(null, { status: 204 });
  }),
  http.put("*/api/v1/repositories/:name/migration", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["RepositoryMigrationInput"];
    const repo = db.repositories.find((r) => r.name === params.name);
    if (!repo) return err(404, "not_found", "repository not found");
    if (body.state === "dual_read" && repo.type !== "hosted")
      return err(400, "invalid_argument", "dual_read requires a hosted repository");
    repo.migration_state = body.state;
    if (body.nexus) {
      const { password, ...nexus } = body.nexus;
      repo.nexus = { ...nexus, has_password: !!password || !!repo.nexus?.has_password };
    }
    return HttpResponse.json(repo);
  }),
  http.post("*/api/v1/migrations/connect", async ({ request }) => {
    const body = (await request.json()) as Schemas["NexusConnection"];
    if (body.password !== "nexus-secret")
      return err(400, "invalid_argument", "nexus rejected the credentials");
    return HttpResponse.json({ items: db.nexus });
  }),
  http.get("*/api/v1/migrations", ({ request }) => HttpResponse.json(page(db.migrations, request))),
  http.post("*/api/v1/migrations", async ({ request }) => {
    const body = (await request.json()) as Schemas["MigrationJobInput"];
    const job: Schemas["MigrationJob"] = {
      id: 10 + db.migrations.length,
      name: body.name ?? "",
      mode: body.mode ?? "import",
      status: "queued",
      nexus_url: body.connection.url,
      username: body.connection.username,
      conflict: body.conflict ?? "skip",
      repositories: (body.repositories ?? []).map((m) => {
        const source = db.nexus.find((n) => n.name === m.source);
        return {
          source: m.source,
          source_type: source?.type ?? "hosted",
          source_format: source?.format ?? "maven2",
          target: m.target ?? m.source,
          action: source?.type === "hosted" ? ("import" as const) : ("configure" as const),
          done: false,
          counters: counters(),
        };
      }),
      totals: counters(),
      created_by: "admin",
      created_at: now,
      updated_at: now,
    };
    db.migrations.unshift(job);
    return HttpResponse.json(job, { status: 201 });
  }),
  http.get("*/api/v1/migrations/:id", ({ params }) => {
    const job = db.migrations.find((j) => j.id === Number(params.id));
    return job ? HttpResponse.json(job) : err(404, "not_found", "migration not found");
  }),
  http.post("*/api/v1/migrations/:id/cancel", ({ params }) => {
    const job = db.migrations.find((j) => j.id === Number(params.id));
    if (!job) return err(404, "not_found", "migration not found");
    if (job.status !== "queued" && job.status !== "running")
      return err(409, "conflict", "job is not running");
    Object.assign(job, { status: "cancelled", finished_at: now });
    return HttpResponse.json(job);
  }),
  http.post("*/api/v1/migrations/:id/resume", ({ params }) => {
    const job = db.migrations.find((j) => j.id === Number(params.id));
    if (!job) return err(404, "not_found", "migration not found");
    if (job.status !== "cancelled" && job.status !== "failed")
      return err(409, "conflict", "job cannot be resumed");
    Object.assign(job, { status: "queued", error: undefined, finished_at: undefined });
    return HttpResponse.json(job);
  }),
  http.get("*/api/v1/migrations/:id/items", ({ request }) => {
    const status = new URL(request.url).searchParams.get("status");
    const items = db.migrationItems.filter((i) => !status || i.status === status);
    return HttpResponse.json(page(items, request));
  }),
  http.get("*/api/v1/repositories/:name/browse", ({ request, params }) => {
    if (params.name === "maven-central") return HttpResponse.json({ items: [] });
    const path = new URL(request.url).searchParams.get("path") ?? "";
    return HttpResponse.json({ items: db.browse[path] ?? [] });
  }),
  http.post("*/api/v1/repositories/:name/upload", ({ params }) =>
    HttpResponse.json(
      {
        repository: params.name === "go-group" ? "go-hosted" : String(params.name),
        assets: [
          { ...asset("git.example.com/team/lib/@v/v1.2.3.mod", 31), repository: "go-hosted" },
          { ...asset("git.example.com/team/lib/@v/v1.2.3.zip", 32), repository: "go-hosted" },
        ],
      },
      { status: 201 },
    ),
  ),
  http.delete("*/api/v1/repositories/:name/assets/:id", () => new HttpResponse(null, { status: 204 })),
  http.get("*/api/v1/components", ({ request }) => {
    const url = new URL(request.url);
    const q = url.searchParams.get("q") ?? "";
    const checksum = url.searchParams.get("checksum");
    const cursor = url.searchParams.get("cursor");
    if (checksum) return HttpResponse.json({ items: checksum === "a".repeat(64) ? db.components : [] });
    const items = db.components.filter((c) => c.name.includes(q));
    if (q === "many" && !cursor) {
      return HttpResponse.json({
        items: [{ ...db.components[0]!, id: 90, name: "many:first" }],
        next_cursor: "c2",
      });
    }
    if (q === "many")
      return HttpResponse.json({ items: [{ ...db.components[0]!, id: 91, name: "many:second" }] });
    return HttpResponse.json({ items });
  }),
  http.get("*/api/v1/components/:id/versions", ({ params, request }) => {
    if (Number(params.id) !== db.component.id) return err(404, "not_found", "component not found");
    const cursor = new URL(request.url).searchParams.get("cursor");
    if (!cursor) return HttpResponse.json({ items: db.versions.slice(0, 1), next_cursor: "v2" });
    return HttpResponse.json({ items: db.versions.slice(1) });
  }),
  http.get("*/api/v1/components/:id/versions/:version", ({ params }) => {
    const v = db.versions.find((x) => x.version === params.version);
    if (Number(params.id) !== db.component.id || !v) return err(404, "not_found", "version not found");
    return HttpResponse.json({
      ...v,
      details: db.versionDetails[v.version]!,
      assets: [asset(`com/company/demo/demo-lib/${v.version}/demo-lib-${v.version}.jar`, 21)],
      more_assets: v.version === "0.9.0",
      can_delete: true,
      can_deprecate: false,
    });
  }),
  http.delete("*/api/v1/components/:id/versions/:version", ({ params }) => {
    const v = db.versions.find((x) => x.version === params.version);
    if (!v) return err(404, "not_found", "version not found");
    db.versions = db.versions.filter((x) => x !== v);
    db.recycleBin.unshift(
      recycled(50, `com/company/demo/demo-lib/${v.version}/demo-lib-${v.version}.jar`, {
        version: v.version,
      }),
    );
    return new HttpResponse(null, { status: 204 });
  }),
  http.post("*/api/v1/components/:id/versions/:version/restore", ({ params }) => {
    const before = db.recycleBin.length;
    db.recycleBin = db.recycleBin.filter((e) => e.version !== params.version);
    if (db.recycleBin.length === before) return err(404, "not_found", "nothing to restore");
    return new HttpResponse(null, { status: 204 });
  }),
  http.put("*/api/v1/components/:id/versions/:version/deprecation", ({ params }) => {
    db.versions = db.versions.map((x) => (x.version === params.version ? { ...x, status: "deprecated" } : x));
    return new HttpResponse(null, { status: 204 });
  }),
  http.delete("*/api/v1/components/:id/versions/:version/deprecation", ({ params }) => {
    db.versions = db.versions.map((x) => (x.version === params.version ? { ...x, status: "normal" } : x));
    return new HttpResponse(null, { status: 204 });
  }),
  http.post("*/api/v1/repositories/:name/assets/:id/restore", ({ params }) => {
    db.recycleBin = db.recycleBin.filter((e) => e.id !== Number(params.id));
    return new HttpResponse(null, { status: 204 });
  }),
  http.get("*/api/v1/recycle-bin", ({ request }) => {
    const url = new URL(request.url);
    const repository = url.searchParams.get("repository");
    const pkg = url.searchParams.get("package");
    const component = url.searchParams.get("component");
    const items = db.recycleBin.filter(
      (e) =>
        (!repository || e.repository === repository) &&
        (!pkg || e.package === pkg) &&
        (!component || e.component_id === Number(component)),
    );
    return HttpResponse.json({ items });
  }),
  http.get("*/api/v1/components/:id", ({ params }) =>
    Number(params.id) === db.component.id
      ? HttpResponse.json(db.component)
      : err(404, "not_found", "component not found"),
  ),
  http.get("*/api/v1/tokens", () => HttpResponse.json({ items: db.tokens })),
  http.post("*/api/v1/tokens", async ({ request }) => {
    const body = (await request.json()) as Schemas["TokenInput"];
    const token = {
      id: 8,
      name: body.name,
      display_prefix: "pkg_new1",
      scopes: body.scopes,
      repositories: body.repositories ?? [],
      owner_group: body.owner_group,
      expires_at: now,
      created_at: now,
      created_by: "admin",
    };
    db.tokens.push(token);
    return HttpResponse.json({ token, secret: "pkg_secretvalue" }, { status: 201 });
  }),
  http.delete("*/api/v1/tokens/:id", ({ params }) => {
    db.tokens = db.tokens.filter((t) => t.id !== Number(params.id));
    return new HttpResponse(null, { status: 204 });
  }),
  http.get("*/api/v1/users", () => HttpResponse.json({ items: db.users })),
  http.post("*/api/v1/users", async ({ request }) => {
    const body = (await request.json()) as Schemas["UserInput"];
    if (body.password.length < 12) return err(400, "invalid_argument", "password too short");
    const user = {
      id: 9,
      username: body.username,
      source: "local",
      status: "active" as const,
      groups: body.groups ?? [],
      must_change_password: true,
      created_at: now,
    };
    db.users.push(user);
    return HttpResponse.json(user, { status: 201 });
  }),
  http.patch("*/api/v1/users/:id", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["UserUpdate"];
    const user = db.users.find((u) => u.id === Number(params.id));
    if (!user) return err(404, "not_found", "user not found");
    if (body.groups) user.groups = body.groups;
    if (body.disabled !== undefined) user.status = body.disabled ? "disabled" : "active";
    return HttpResponse.json(user);
  }),
  http.put("*/api/v1/users/:id/password", () => new HttpResponse(null, { status: 204 })),
  http.get("*/api/v1/groups", () => {
    const names = [...new Set(["pkg-admins", "team-a", ...db.users.flatMap((u) => u.groups)])].sort();
    return HttpResponse.json({
      items: names,
      summaries: names.map((name) => ({
        name,
        members: db.users.filter((u) => u.groups.includes(name)).length,
        admin: name === "pkg-admins",
      })),
    });
  }),
  http.get("*/api/v1/groups/:group", ({ params }) => {
    const name = String(params.group);
    return HttpResponse.json({
      name,
      admin: name === "pkg-admins",
      members: db.users
        .filter((u) => u.groups.includes(name))
        .map(({ id, username, display_name, source, status }) => ({
          id,
          username,
          display_name,
          source,
          status,
        })),
      members_truncated: false,
      grants: db.grants.filter((g) => g.subject_type === "group" && g.subject === name),
      namespaces: db.namespaces.filter((n) => n.owner_group === name),
    });
  }),
  http.put("*/api/v1/groups/:group/members/:id", ({ params }) => {
    const user = db.users.find((u) => u.id === Number(params.id));
    if (!user) return err(404, "not_found", "user not found");
    if (user.source !== "local") {
      return err(400, "invalid_argument", "groups of single sign-on users come from the identity provider");
    }
    if (!user.groups.includes(String(params.group))) user.groups = [...user.groups, String(params.group)];
    return new HttpResponse(null, { status: 204 });
  }),
  http.delete("*/api/v1/groups/:group/members/:id", ({ params }) => {
    const user = db.users.find((u) => u.id === Number(params.id));
    if (!user) return err(404, "not_found", "user not found");
    user.groups = user.groups.filter((g) => g !== params.group);
    return new HttpResponse(null, { status: 204 });
  }),
  http.get("*/api/v1/grants", () => HttpResponse.json({ items: db.grants })),
  http.post("*/api/v1/grants", async ({ request }) => {
    const body = (await request.json()) as Schemas["GrantInput"];
    const grant = { ...body, id: 4, created_at: now };
    db.grants.push(grant);
    return HttpResponse.json(grant, { status: 201 });
  }),
  http.delete("*/api/v1/grants/:id", ({ params }) => {
    db.grants = db.grants.filter((g) => g.id !== Number(params.id));
    return new HttpResponse(null, { status: 204 });
  }),
  http.get("*/api/v1/audit", ({ request }) => {
    const q = new URL(request.url).searchParams;
    const items = db.audit.filter(
      (e) =>
        (["actor", "action", "repository", "result"] as const).every((k) => !q.get(k) || e[k] === q.get(k)) &&
        (!q.get("since") || e.occurred_at >= (q.get("since") ?? "")) &&
        (!q.get("until") || e.occurred_at < (q.get("until") ?? "")),
    );
    return HttpResponse.json({ items });
  }),
  http.get("*/api/v1/namespaces", ({ request }) => {
    const status = new URL(request.url).searchParams.get("status");
    return HttpResponse.json({ items: db.namespaces.filter((n) => !status || n.status === status) });
  }),
  http.post("*/api/v1/namespaces", async ({ request }) => {
    const body = (await request.json()) as Schemas["NamespaceInput"];
    if (db.namespaces.some((n) => n.format === body.format && n.prefix === body.prefix))
      return err(409, "conflict", "namespace overlaps an existing registration");
    const admin = !!db.session?.admin;
    const ns: Schemas["Namespace"] = {
      ...body,
      id: 10 + db.namespaces.length,
      status: admin ? "approved" : "pending",
      requested_by: db.session?.username ?? "",
      reviewed_by: admin ? db.session?.username : undefined,
      created_at: now,
      updated_at: now,
    };
    db.namespaces.push(ns);
    return HttpResponse.json(ns, { status: 201 });
  }),
  http.post("*/api/v1/namespaces/:id/approve", ({ params }) => {
    const ns = db.namespaces.find((n) => n.id === Number(params.id));
    if (!ns) return err(404, "not_found", "namespace not found");
    Object.assign(ns, { status: "approved", reviewed_by: db.session?.username });
    return HttpResponse.json(ns);
  }),
  http.post("*/api/v1/namespaces/:id/reject", ({ params }) => {
    db.namespaces = db.namespaces.filter((n) => n.id !== Number(params.id));
    return new HttpResponse(null, { status: 204 });
  }),
  http.delete("*/api/v1/namespaces/:id", ({ params }) => {
    db.namespaces = db.namespaces.filter((n) => n.id !== Number(params.id));
    return new HttpResponse(null, { status: 204 });
  }),
  http.get("*/api/v1/webhooks", () => HttpResponse.json({ items: db.webhooks })),
  http.post("*/api/v1/webhooks", async ({ request }) => {
    const body = (await request.json()) as Schemas["WebhookInput"];
    if (!body.url.startsWith("http"))
      return err(400, "invalid_argument", "url must be an absolute http or https URL");
    const hook: Schemas["Webhook"] = {
      ...body,
      id: 10 + db.webhooks.length,
      enabled: body.enabled ?? true,
      created_by: "admin",
      created_at: now,
      updated_at: now,
    };
    delete (hook as { secret?: string }).secret;
    db.webhooks.push(hook);
    return HttpResponse.json(
      { webhook: hook, secret: body.secret || "generated-secret-value" },
      { status: 201 },
    );
  }),
  http.put("*/api/v1/webhooks/:id", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["WebhookInput"];
    const hook = db.webhooks.find((w) => w.id === Number(params.id));
    if (!hook) return err(404, "not_found", "webhook not found");
    Object.assign(hook, body);
    return HttpResponse.json(hook);
  }),
  http.delete("*/api/v1/webhooks/:id", ({ params }) => {
    db.webhooks = db.webhooks.filter((w) => w.id !== Number(params.id));
    return new HttpResponse(null, { status: 204 });
  }),
  http.post("*/api/v1/webhooks/:id/test", ({ params }) => {
    const ok = Number(params.id) === 1;
    return HttpResponse.json({
      id: 9,
      event_id: "ping",
      event_type: "ping",
      status: ok ? "succeeded" : "failed",
      attempts: 1,
      last_status_code: ok ? 204 : undefined,
      last_error: ok ? undefined : "connection refused",
      created_at: now,
    });
  }),
  http.get("*/api/v1/webhooks/:id/deliveries", ({ request }) => {
    const cursor = new URL(request.url).searchParams.get("cursor");
    if (cursor) return HttpResponse.json({ items: db.deliveries.slice(1) });
    return HttpResponse.json({ items: db.deliveries.slice(0, 1), next_cursor: "d2" });
  }),
  http.get("*/api/v1/jobs", () => HttpResponse.json({ items: db.jobs })),
  http.post("*/api/v1/jobs/:job/run", ({ params }) => {
    const job = db.jobs.find((j) => j.name === params.job);
    if (!job) return err(404, "not_found", "job not found");
    if (job.running) return err(409, "conflict", "job is running");
    job.requested_at = now;
    return HttpResponse.json(job, { status: 202 });
  }),
  http.post("*/api/v1/reindex", async ({ request }) => {
    const body = (await request.json()) as Schemas["ReindexInput"];
    if (body.repositories?.includes("maven-public"))
      return err(400, "invalid_argument", "only hosted and proxy repositories can be reindexed");
    const job = db.jobs.find((j) => j.name === "reindex")!;
    job.requested_at = now;
    return HttpResponse.json(job, { status: 202 });
  }),
  http.get("*/api/v1/orphans", () =>
    db.orphanReport ? HttpResponse.json(db.orphanReport) : err(404, "not_found", "no orphan report"),
  ),
  http.post("*/api/v1/orphans/delete", () => {
    const report = db.orphanReport!;
    const bytes = report.items.reduce((n, o) => n + o.size, 0);
    const deleted = report.items.length;
    db.orphanReport = { ...report, items: [], orphans: 0, orphan_bytes: 0 };
    return HttpResponse.json({ report: report.key, deleted, bytes, kept: 0 });
  }),
  http.get("*/api/v1/repositories/:name/cleanup-policies", ({ params }) => {
    const items = db.cleanupPolicies.filter((p) => p.repository === params.name);
    const repo = db.repositories.find((r) => r.name === params.name);
    const defaults = repo?.type === "proxy" && items.length === 0 ? { not_downloaded_days: 180 } : undefined;
    return HttpResponse.json({ items, default_rules: defaults });
  }),
  http.post("*/api/v1/repositories/:name/cleanup-policies", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["CleanupPolicyInput"];
    if (Object.keys(body.rules).length === 0)
      return err(400, "invalid_argument", "a hosted repository policy needs at least one rule");
    const policy: Schemas["CleanupPolicy"] = {
      id: 10 + db.cleanupPolicies.length,
      repository: String(params.name),
      name: body.name,
      enabled: false,
      rules: body.rules,
      created_by: "admin",
      last_run_deleted: 0,
      last_run_bytes: 0,
      created_at: now,
      updated_at: now,
    };
    db.cleanupPolicies.push(policy);
    return HttpResponse.json(policy, { status: 201 });
  }),
  http.put("*/api/v1/cleanup-policies/:id", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["CleanupPolicyInput"];
    const policy = db.cleanupPolicies.find((p) => p.id === Number(params.id))!;
    Object.assign(policy, { name: body.name, rules: body.rules, enabled: false, previewed_at: undefined });
    return HttpResponse.json(policy);
  }),
  http.delete("*/api/v1/cleanup-policies/:id", ({ params }) => {
    db.cleanupPolicies = db.cleanupPolicies.filter((p) => p.id !== Number(params.id));
    return new HttpResponse(null, { status: 204 });
  }),
  http.post("*/api/v1/cleanup-policies/:id/preview-run", ({ params }) => {
    const policy = db.cleanupPolicies.find((p) => p.id === Number(params.id))!;
    db.previewRequested.add(policy.id);
    return HttpResponse.json(
      {
        status: "queued",
        current: false,
        requested_by: "admin",
        requested_at: now,
        found: 0,
        found_bytes: 0,
      },
      { status: 202 },
    );
  }),
  http.get("*/api/v1/cleanup-policies/:id/preview-run", ({ params }) => {
    const policy = db.cleanupPolicies.find((p) => p.id === Number(params.id))!;
    if (!db.previewRequested.has(policy.id)) return err(404, "not_found", "the policy has no preview yet");
    policy.previewed_at = now;
    const proxy = db.repositories.find((r) => r.name === policy.repository)?.type === "proxy";
    const items: Schemas["CleanupCandidate"][] = proxy
      ? [{ path: "org/ext/a/1.0/a-1.0.jar", files: 1, size: 100, since: now }]
      : [
          {
            package: "com.company:lib",
            version: "2.0.0",
            files: 2,
            size: 2048,
            since: now,
            last_downloaded_at: now,
          },
          { package: "com.company:lib", version: "2.1.0", files: 2, size: 1024, since: now },
        ];
    return HttpResponse.json({
      status: "succeeded",
      current: true,
      requested_by: "admin",
      requested_at: now,
      started_at: now,
      finished_at: now,
      found: items.length + 1,
      found_bytes: 4096,
      result: { items, total: items.length + 1, total_bytes: 4096, truncated: true },
    });
  }),
  http.post("*/api/v1/cleanup-policies/:id/enable", ({ params }) => {
    const policy = db.cleanupPolicies.find((p) => p.id === Number(params.id))!;
    if (!policy.previewed_at)
      return err(409, "conflict", "preview the files this policy deletes before enabling it");
    policy.enabled = true;
    return HttpResponse.json(policy);
  }),
  http.post("*/api/v1/cleanup-policies/:id/disable", ({ params }) => {
    const policy = db.cleanupPolicies.find((p) => p.id === Number(params.id))!;
    policy.enabled = false;
    return HttpResponse.json(policy);
  }),
];

export const server = setupServer(...handlers);
export { err, http, HttpResponse };
