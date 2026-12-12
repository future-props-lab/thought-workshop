// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AccountAccessProvider } from "@platform/auth/AccountAccess";
import { thoughtKeys } from "../src/features/thought-workshop/queryKeys";
import {
  useTableDocument,
  type TableController,
} from "../src/features/thought-workshop/multitable/useTableDocument";
import type {
  Scope,
  Operation,
} from "../src/features/thought-workshop/multitable/api";

const io = vi.hoisted(() => ({
  read: vi.fn(),
  write: vi.fn(),
  drafts: vi.fn(),
}));
vi.mock("../src/features/thought-workshop/multitable/api", () => ({
  tableStructure: io.read,
  tableOperations: io.write,
}));
vi.mock("../src/features/thought-workshop/multitable/drafts", () => ({
  drafts: io.drafts,
  putDraft: vi.fn(),
  dropDraft: vi.fn(),
}));

class Channel {
  static open = new Set<Channel>();
  static messages: unknown[] = [];
  onmessage?: (event: { data: unknown }) => void;
  constructor(readonly name: string) {
    Channel.open.add(this);
  }
  postMessage(data: unknown) {
    Channel.messages.push(data);
    for (const other of Channel.open) {
      if (this !== other && this.name === other.name)
        other.onmessage?.({ data });
    }
  }
  close() {
    Channel.open.delete(this);
  }
}

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const parent = { publication: "pub", parent: "article" };
const values = new Map<string, TableController>();
type Pane = { key: string; owner?: string; scope?: Scope; note?: string };
function View({
  name,
  scope = {},
  note = "n",
}: { name: string } & Omit<Pane, "key">) {
  values.set(name, useTableDocument(note, scope));
  return null;
}
let root: Root;
let cache: QueryClient;
let revision: number;
const operation: Operation = {
  op: "records.put",
  table_id: "table",
  records: [],
};
const table = (key = "editor") => values.get(key)!;
const tick = () =>
  act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 10));
  });
async function render(...panes: Pane[]) {
  await act(async () =>
    root.render(
      <QueryClientProvider client={cache}>
        {panes.map(({ key, owner = "owner", ...props }) => (
          <AccountAccessProvider key={key} userId={owner} permissions={[]}>
            <View name={key} {...props} />
          </AccountAccessProvider>
        ))}
      </QueryClientProvider>,
    ),
  );
  await tick();
}
beforeEach(() => {
  root = createRoot(document.createElement("div"));
  cache = new QueryClient({
    defaultOptions: { queries: { staleTime: 10000, retry: false } },
  });
  vi.stubGlobal("BroadcastChannel", Channel);
  revision = 3;
  io.read
    .mockReset()
    .mockImplementation(async () => ({ revision, can_edit: false }));
  io.write
    .mockReset()
    .mockImplementation(async () => ({ structure: { revision: ++revision } }));
  io.drafts.mockReset().mockResolvedValue([]);
});
afterEach(async () => {
  await act(async () => root.unmount());
  cache.clear();
  values.clear();
  Channel.open.clear();
  Channel.messages.length = 0;
  vi.unstubAllGlobals();
});

it("refreshes the reader's own private and community scopes after a save without cross-account reads", async () => {
  await render(
    { key: "editor" },
    { key: "reader", scope: parent },
    { key: "direct", scope: { publication: "pub" } },
    { key: "other", owner: "other", scope: parent },
    { key: "unrelated", note: "different" },
  );
  expect(table("reader").context).not.toBe(table("other").context);
  const records = thoughtKeys.multitableRecords(
    table("reader").context,
    "n",
    "table",
    "view",
  );
  cache.setQueryData(records, {});
  io.read.mockClear();
  act(() => table().enqueue(operation));
  await act(async () => table().flush());
  await tick();
  expect(io.write).toHaveBeenCalledTimes(1);
  expect(io.read.mock.calls.map(([id, scope]) => [id, scope])).toEqual(
    expect.arrayContaining([
      ["n", parent],
      ["n", { publication: "pub" }],
    ]),
  );
  expect(io.read).toHaveBeenCalledTimes(2);
  expect(cache.getQueryState(records)?.isInvalidated).toBe(true);
  expect(table("reader").structure.data?.revision).toBe(4);
  expect(table("other").structure.data?.revision).toBe(3);
  expect(Channel.messages).toEqual([{ revision: 4 }]);
});

it("rejects stale, malformed and late messages, and never refreshes a draft over pending edits", async () => {
  await render({ key: "editor" });
  const remote = new Channel([...Channel.open][0].name);
  io.read.mockClear();
  act(() => {
    for (const revision of [0, 3, 2, 4.1, Infinity, "5", NaN])
      remote.postMessage({ revision });
    remote.postMessage({ revision: 5, content: "untrusted" });
  });
  await tick();
  expect(io.read).not.toHaveBeenCalled();
  act(() => table().enqueue(operation));
  act(() => {
    remote.postMessage({ revision: 5 });
    remote.postMessage({ revision: 2 });
  });
  await tick();
  expect(io.read).not.toHaveBeenCalled();
  expect(io.write).not.toHaveBeenCalled();
  expect(table().pending).toEqual([operation]);
  await act(async () => table().flush());
  expect(io.write).toHaveBeenCalledWith("n", 3, [operation], {});
  expect(table().state).toBe("saved");
  expect(io.read).toHaveBeenCalledTimes(1);
});

it("ignores hints during recovery, including a listener retained after failed cleanup", async () => {
  io.drafts.mockResolvedValueOnce([{ key: "recovery" }]);
  await render({ key: "editor" });
  const old = [...Channel.open][0];
  const notify = old.onmessage!;
  old.close = () => {
    throw new Error("blocked");
  };
  io.read.mockClear();
  act(() => notify({ data: { revision: 5 } }));
  await tick();
  expect(io.read).not.toHaveBeenCalled();
  await render({ key: "editor", owner: "other" });
  io.read.mockClear();
  act(() => notify({ data: { revision: 6 } }));
  await tick();
  expect(io.read).not.toHaveBeenCalled();
});

it.each(["constructor", "postMessage", "close"])(
  "does not turn a successful table write into an error when %s throws",
  async (failure) => {
    vi.stubGlobal(
      "BroadcastChannel",
      class extends Channel {
        constructor(name: string) {
          if (failure === "constructor") throw new Error("blocked");
          super(name);
        }
        postMessage() {
          if (failure === "postMessage") throw new Error("blocked");
        }
        close() {
          if (failure === "close") throw new Error("blocked");
          super.close();
        }
      },
    );
    await render({ key: "editor" });
    act(() => table().enqueue(operation));
    await act(async () => table().flush());
    expect(io.write).toHaveBeenCalledTimes(1);
    expect(table().pending).toEqual([]);
    expect(table().state).toBe("saved");
  },
);

it("keeps the local receipt when an earlier broadcast read completes late", async () => {
  await render({ key: "editor" });
  const remote = new Channel([...Channel.open][0].name);
  let resolve!: (result: { revision: number }) => void;
  io.read.mockClear().mockImplementationOnce(
    () =>
      new Promise((r) => {
        resolve = r;
      }),
  );
  act(() => remote.postMessage({ revision: 9 }));
  expect(io.read).toHaveBeenCalledTimes(1);
  const signal: AbortSignal = io.read.mock.calls[0][2];
  act(() => table().enqueue(operation));
  expect(signal.aborted).toBe(true);
  await act(async () => table().flush());
  resolve({ revision: 3 });
  await tick();
  expect(table().structure.data?.revision).toBe(4);
  expect(io.write).toHaveBeenCalledWith("n", 3, [operation], {});
});
