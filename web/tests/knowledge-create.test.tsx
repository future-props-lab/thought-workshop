// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AccountAccessProvider } from "@platform/auth/AccountAccess";
import { ThoughtWorkshopPage } from "../src/features/thought-workshop/ThoughtWorkshopPage";
import { thoughtKeys } from "../src/features/thought-workshop/queryKeys";
import { ApiError } from "@fpl/http-errors";

const api = vi.hoisted(() => ({
  POST: vi.fn(),
  GET: vi.fn(),
  DELETE: vi.fn(),
}));
vi.mock("@platform/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@platform/api/client")>()),
  api,
  requestApi: () => {
    throw new Error("unexpected request");
  },
  fetchApiBlob: () => {
    throw new Error("unexpected blob");
  },
  unwrap: (result: unknown) => result,
}));
vi.mock("../src/features/thought-workshop/KnowledgeSidebar", () => ({
  KnowledgeSidebar: () => null,
}));
vi.mock("@platform/AmadeusButton", () => ({ AmadeusButton: () => null }));
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const navigate = vi.fn();
let host: HTMLDivElement, root: Root, client: QueryClient;
const endpoint = "/v1/thought-workshop/knowledge-bases";
beforeEach(() => {
  vi.resetAllMocks();
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  api.GET.mockResolvedValue([]);
});
afterEach(() => {
  act(() => root.unmount());
  client.clear();
  host.remove();
});
async function render(owner = "a", writable = true) {
  await act(async () =>
    root.render(
      <QueryClientProvider client={client}>
        <AccountAccessProvider
          userId={owner}
          permissions={writable ? ["content.write"] : []}
        >
          <ThoughtWorkshopPage
            page="thought-workshop-notes"
            utilityBar={<span />}
            onNavigate={navigate}
            onBack={vi.fn()}
            onOpenOfficial={vi.fn()}
            registerNavigationGuard={vi.fn()}
          />
        </AccountAccessProvider>
      </QueryClientProvider>,
    ),
  );
}
const button = (label: string) =>
  Array.from(host.querySelectorAll("button")).find(
    (b) => b.textContent?.trim() === label,
  );
function fill(field: HTMLInputElement, value: string) {
  Object.getOwnPropertyDescriptor(
    HTMLInputElement.prototype,
    "value",
  )!.set!.call(field, value);
  field.dispatchEvent(new Event("input", { bubbles: true }));
}
async function submit() {
  await act(async () => button("创建知识库")!.click());
  const form = document.querySelector<HTMLFormElement>("form[role=dialog]")!;
  await act(async () => fill(form.querySelector("input")!, "  合成知识库  "));
  await act(async () => {
    for (let i = 0; i < 2; i++)
      form.dispatchEvent(
        new Event("submit", { bubbles: true, cancelable: true }),
      );
  });
}

it("reuses a frozen creation across searches and only rereads after the retry receipt", async () => {
  api.POST.mockRejectedValueOnce(new Error("lost")).mockResolvedValue({
    id: "k",
  });
  const detail = vi
    .fn()
    .mockRejectedValueOnce(new Error("lost"))
    .mockResolvedValue({ id: "k" });
  api.GET.mockImplementation((url: string, options) =>
    url === endpoint ? [] : detail(url, options),
  );
  await render();
  const refresh = vi.spyOn(client, "invalidateQueries");
  await submit();
  expect(api.POST).toHaveBeenCalledTimes(1);
  expect(button("创建知识库")?.disabled).toBe(true);
  expect(refresh).toHaveBeenCalledWith({
    queryKey: thoughtKeys.projectLists(),
  });
  await act(async () =>
    fill(host.querySelector('input[aria-label="搜索知识库"]')!, "筛选"),
  );
  expect(api.GET.mock.calls.at(-1)?.[1].params.query.query).toBe("筛选");
  await act(async () => button("重试上次创建")!.click());
  expect(api.POST).toHaveBeenCalledTimes(2);
  expect(api.POST.mock.calls[0]).toEqual(api.POST.mock.calls[1]);
  expect(api.POST.mock.calls[0]).toEqual([
    endpoint,
    {
      headers: { "X-FPL-Operation-ID": expect.stringMatching(/.+/) },
      body: { title: "合成知识库", description: "" },
    },
  ]);
  expect(navigate).not.toHaveBeenCalled();
  await act(async () => button("重新读取项目")!.click());
  expect(api.POST).toHaveBeenCalledTimes(2);
  expect(detail).toHaveBeenCalledTimes(2);
  expect(navigate).toHaveBeenCalledExactlyOnceWith("k");
});

it.each(["k", "other"])(
  "checks a successful move to trash during a filtered creation retry (%s)",
  async (id) => {
    const project = { id, title: "合成知识库", revision: 2, document_count: 1 };
    let finish!: () => void;
    api.POST.mockRejectedValueOnce(new Error("lost")).mockResolvedValue({
      id: "k",
    });
    api.GET.mockImplementation((url, options) => {
      if (url === endpoint)
        return options.params.query.query && !api.DELETE.mock.calls.length
          ? [project]
          : [];
      return new Promise((resolve) => {
        finish = () => resolve({ ...project, id: "k" });
      });
    });
    await render();
    await submit();
    await act(async () =>
      fill(host.querySelector('input[aria-label="搜索知识库"]')!, "合成"),
    );
    await act(async () => button("重试上次创建")!.click());
    expect(finish).toBeTypeOf("function");
    await act(async () =>
      host
        .querySelector<HTMLButtonElement>('button[title="移入回收站"]')!
        .click(),
    );
    const confirm = Array.from(
      document.querySelectorAll<HTMLButtonElement>(
        '[role="alertdialog"] button',
      ),
    ).find((element) => element.textContent === "确认");
    await act(async () => confirm!.click());
    expect(api.DELETE).toHaveBeenCalledTimes(1);
    await act(async () => finish());
    expect(api.POST).toHaveBeenCalledTimes(2);
    if (id === "k") {
      expect(navigate).not.toHaveBeenCalled();
      expect(host.textContent).toContain("已删除");
    } else expect(navigate).toHaveBeenCalledExactlyOnceWith("k");
  },
);

it.each(["account", "permission", "unmount", "cache"])(
  "ignores late creation after %s replacement",
  async (reason) => {
    let finish!: () => void;
    api.POST.mockImplementation(
      () =>
        new Promise((resolve) => {
          finish = () => resolve({ id: "expired" });
        }),
    );
    await render();
    const refresh = vi.spyOn(client, "invalidateQueries");
    await submit();
    if (reason === "account") await render("b");
    if (reason === "permission") {
      await render("a", false);
      expect(button("创建知识库")?.disabled).toBe(true);
      expect(document.querySelector("form[role=dialog]")).toBeNull();
    }
    if (reason === "unmount") await act(async () => root.render(null));
    if (reason === "cache") {
      await act(async () => {
        client.removeQueries({ queryKey: thoughtKeys.projects(), exact: true });
        client.setQueryData(thoughtKeys.projects(), []);
      });
    }
    await render();
    expect(document.querySelector("form[role=dialog]")).toBeNull();
    await act(async () => finish());
    expect(navigate).not.toHaveBeenCalled();
    expect(refresh).not.toHaveBeenCalled();
    expect(button("重试上次创建")).toBeUndefined();
  },
);

it("drops an unresolved attempt when write permission is revoked", async () => {
  api.POST.mockRejectedValueOnce(new Error("lost")).mockResolvedValue({
    id: "new",
  });
  await render();
  await submit();
  expect(button("重试上次创建")).toBeDefined();
  await render("a", false);
  expect(button("重试上次创建")).toBeUndefined();
  await render();
  expect(button("重试上次创建")).toBeUndefined();
  await submit();
  expect(api.POST.mock.calls[1][1].headers).not.toEqual(
    api.POST.mock.calls[0][1].headers,
  );
  expect(navigate).toHaveBeenCalledExactlyOnceWith("new");
});

it("keeps the title editable for a rejected input and never offers a replay", async () => {
  api.POST.mockRejectedValue(new ApiError("请修改名称", {}, 422));
  await render();
  await submit();
  expect(document.querySelector("form [role=alert]")?.textContent).toBe(
    "请修改名称",
  );
  expect(
    document.querySelector<HTMLInputElement>("form input")?.value.trim(),
  ).toBe("合成知识库");
  expect(button("重试上次创建")).toBeUndefined();
  expect(navigate).not.toHaveBeenCalled();
});

it("cancels a stale list read and refreshes only knowledge collections", async () => {
  api.GET.mockImplementationOnce(() => new Promise(() => {}));
  api.POST.mockResolvedValue({ id: "fresh" });
  await render();
  expect(api.GET).toHaveBeenCalledTimes(1);
  const signal = api.GET.mock.calls[0][1].signal;
  const refresh = vi.spyOn(client, "invalidateQueries");
  expect(signal.aborted).toBe(false);
  await submit();
  expect(signal.aborted).toBe(true);
  expect(api.GET).toHaveBeenCalledTimes(2);
  expect(refresh).toHaveBeenCalledExactlyOnceWith({
    queryKey: thoughtKeys.projectLists(),
  });
  expect(navigate).toHaveBeenCalledExactlyOnceWith("fresh");
});

it("clears a deleted receipt without reopening the dialog or navigating", async () => {
  api.POST.mockRejectedValueOnce(new Error("lost")).mockRejectedValueOnce(
    new ApiError("deleted", {}, 410),
  );
  await render();
  await submit();
  await act(async () => button("重试上次创建")!.click());
  expect(navigate).not.toHaveBeenCalled();
  expect(host.textContent).toContain("回执已失效");
  expect(button("重试上次创建")).toBeUndefined();
  expect(document.querySelector("form[role=dialog]")).toBeNull();
  expect(button("创建知识库")?.disabled).toBe(false);
});

it("does not follow a confirmed retry to a different account", async () => {
  let finish!: () => void;
  api.POST.mockRejectedValueOnce(new Error("lost")).mockResolvedValue({
    id: "old",
  });
  api.GET.mockImplementation((url: string) =>
    url === endpoint
      ? []
      : new Promise((resolve) => {
          finish = () => resolve({ id: "old" });
        }),
  );
  await render();
  await submit();
  await act(async () => button("重试上次创建")!.click());
  await render("b");
  await act(async () => finish());
  expect(navigate).not.toHaveBeenCalled();
  expect(button("重新读取项目")).toBeUndefined();
  expect(button("创建知识库")?.disabled).toBe(false);
});
