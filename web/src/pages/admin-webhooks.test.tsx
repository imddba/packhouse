import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db } from "@/test/server";

function requestsTo(method: string, path: string) {
  return db.requests.filter((r) => r.method === method && r.path === path);
}

describe("webhook administration", () => {
  it("lists subscriptions with their filters", async () => {
    renderAt("/admin/webhooks");
    const row = (await screen.findByText("chat")).closest("tr")!;
    expect(within(row).getByText("https://hooks.example/chat")).toBeInTheDocument();
    expect(within(row).getByText("version.purged")).toBeInTheDocument();
    expect(within(row).getByText("com.company.*")).toBeInTheDocument();
    expect(within(row).getByText("Enabled")).toBeInTheDocument();
  });

  it("creates a subscription and shows the generated secret once", async () => {
    renderAt("/admin/webhooks");
    const user = userEvent.setup();
    await screen.findByText("chat");
    await user.type(screen.getByLabelText("Name"), "ci");
    await user.type(screen.getByLabelText("Endpoint URL"), "https://ci.example/hook");
    await user.selectOptions(screen.getByLabelText("Repository"), "maven-releases");
    await user.type(screen.getByLabelText("Package name pattern"), "com.*");
    await user.click(screen.getByLabelText("Version purged"));
    await user.click(screen.getByRole("button", { name: "Create subscription" }));
    expect(await screen.findByText("generated-secret-value")).toBeInTheDocument();
    expect(screen.getByText("Copy the signing secret now; it will not be shown again.")).toBeInTheDocument();
    expect(requestsTo("POST", "/api/v1/webhooks")[0]?.body).toEqual({
      name: "ci",
      url: "https://ci.example/hook",
      events: ["asset.published", "version.purged"],
      repository: "maven-releases",
      package_pattern: "com.*",
      enabled: true,
    });
    expect(await screen.findByText("https://ci.example/hook")).toBeInTheDocument();
  });

  it("sends a chosen secret and reports server validation errors", async () => {
    renderAt("/admin/webhooks");
    const user = userEvent.setup();
    await screen.findByText("chat");
    await user.type(screen.getByLabelText("Name"), "bad");
    await user.type(screen.getByLabelText("Endpoint URL"), "ftp://x");
    await user.type(screen.getByLabelText("Secret"), "test-webhook-secret-value");
    await user.click(screen.getByRole("button", { name: "Create subscription" }));
    expect(await screen.findByText(/url must be an absolute http or https URL/)).toBeInTheDocument();
    expect(requestsTo("POST", "/api/v1/webhooks")[0]?.body).toMatchObject({
      secret: "test-webhook-secret-value",
    });
  });

  it("requires at least one event", async () => {
    renderAt("/admin/webhooks");
    const user = userEvent.setup();
    await screen.findByText("chat");
    await user.type(screen.getByLabelText("Name"), "none");
    await user.type(screen.getByLabelText("Endpoint URL"), "https://x.example");
    await user.click(screen.getByLabelText("File published"));
    await user.click(screen.getByRole("button", { name: "Create subscription" }));
    expect(await screen.findByText("Select at least one event.")).toBeInTheDocument();
    expect(requestsTo("POST", "/api/v1/webhooks")).toHaveLength(0);
  });

  it("disables a subscription", async () => {
    renderAt("/admin/webhooks");
    const user = userEvent.setup();
    const row = (await screen.findByText("chat")).closest("tr")!;
    await user.click(within(row).getByRole("button", { name: "Disable" }));
    await waitFor(() => expect(requestsTo("PUT", "/api/v1/webhooks/1")).toHaveLength(1));
    expect(requestsTo("PUT", "/api/v1/webhooks/1")[0]?.body).toMatchObject({
      name: "chat",
      enabled: false,
      events: ["asset.published", "version.purged"],
    });
    expect(await within(row).findByRole("button", { name: "Enable" })).toBeInTheDocument();
  });

  it("sends test events and reports the outcome", async () => {
    db.webhooks.push({ ...db.webhooks[0]!, id: 2, name: "broken", url: "https://broken.example" });
    renderAt("/admin/webhooks");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Send a test event to chat" }));
    expect(await screen.findByText("Test event delivered (HTTP 204).")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Send a test event to broken" }));
    expect(await screen.findByText("Test event failed: connection refused")).toBeInTheDocument();
  });

  it("shows recent deliveries with paging", async () => {
    renderAt("/admin/webhooks");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Recent deliveries of chat" }));
    expect(await screen.findByText("Recent deliveries: chat")).toBeInTheDocument();
    expect(await screen.findByText("Pending")).toBeInTheDocument();
    expect(screen.getByText(/endpoint returned HTTP 502/)).toBeInTheDocument();
    expect(screen.getByText(/Next attempt/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByText("Delivered")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Load more" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.queryByText("Recent deliveries: chat")).not.toBeInTheDocument();
  });

  it("deletes a subscription after confirmation", async () => {
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
    renderAt("/admin/webhooks");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Recent deliveries of chat" }));
    await screen.findByText("Recent deliveries: chat");
    const row = screen.getByText("https://hooks.example/chat").closest("tr")!;
    await user.click(within(row).getByRole("button", { name: "Delete" }));
    expect(confirm).toHaveBeenCalledWith("Delete the webhook chat and its delivery history?");
    expect(await screen.findByText("No webhook subscriptions yet")).toBeInTheDocument();
    expect(screen.queryByText("Recent deliveries: chat")).not.toBeInTheDocument();
    expect(requestsTo("DELETE", "/api/v1/webhooks/1")).toHaveLength(1);
  });

  it("is reachable from the admin navigation", async () => {
    renderAt("/admin/users");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Webhooks" }));
    expect(await screen.findByText("Create subscription")).toBeInTheDocument();
  });
});
