// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ColorRuleEditor } from "@features/thought-workshop/multitable/ColorRuleEditor";
import { ViewSettings } from "@features/thought-workshop/multitable/ViewSettings";
import { thoughtKeys } from "@features/thought-workshop/queryKeys";
import type {
  Config,
  Field,
  Table,
  View,
} from "@features/thought-workshop/multitable/api";
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
let root: Root;
let cache: QueryClient;
let generation = 0;
const changed = vi.fn();
const saved = vi.fn(async (_view: View) => {});
const fields: Field["type"][] = [
  "text",
  "url",
  "single",
  "multi",
  "attachment",
  "note",
  "person",
  "number",
  "date",
  "checkbox",
];
const base = [
  ["eq", "等于"],
  ["ne", "不等于"],
  ["empty", "为空"],
  ["not_empty", "不为空"],
];
const comparison = [
  ["gt", "大于"],
  ["gte", "大于等于"],
  ["lt", "小于"],
  ["lte", "小于等于"],
];
function fixture(type: Field["type"]): Table {
  return {
    id: "table",
    name: "条件测试",
    position: 0,
    views: [],
    fields: [
      {
        id: "field",
        name: "测试字段",
        type,
        position: 0,
        config: { allow_multiple: true },
        options: [
          { id: "a", label: "甲", color: "#123456" },
          { id: "b", label: "乙", color: "#654321" },
        ],
      },
      { id: "other", name: "另一字段", type: "text", position: 1 },
    ],
  };
}
const rule = (operator: string, value: unknown) =>
  ({
    id: "rule",
    field_id: "field",
    operator,
    value,
    color: "#E59B3D",
  }) as NonNullable<Config["color_rules"]>[number];
async function render(
  kind: "color" | "filter",
  type: Field["type"],
  operator = "eq",
  value: unknown = "retained",
) {
  const table = fixture(type);
  const view: View = {
    id: "view",
    name: "视图",
    type: "grid",
    position: 0,
    config: {
      filter_mode: "all",
      filters: [
        { field_id: "field", operator, value } as NonNullable<
          Config["filters"]
        >[number],
      ],
    },
  };
  await act(async () =>
    root.render(
      <QueryClientProvider client={cache} key={++generation}>
        {kind === "color" ? (
          <ColorRuleEditor
            table={table}
            rules={[rule(operator, value)]}
            onChange={changed}
          />
        ) : (
          <ViewSettings
            table={table}
            view={view}
            save={saved}
            close={() => {}}
            initialSection="filters"
          />
        )}
      </QueryClientProvider>,
    ),
  );
}
const prefix = (kind: "color" | "filter") =>
  kind === "color" ? "填色" : "筛选";
const control = (label: string) =>
  document.querySelector<HTMLButtonElement>(
    `[role=combobox][aria-label="${label}"]`,
  )!;
function open(label: string) {
  act(() => control(label).click());
  return [
    ...document.querySelectorAll<HTMLButtonElement>(
      `[role=listbox][aria-label="${label}"] [role=option]`,
    ),
  ];
}
function choose(label: string, text: string) {
  const option = open(label).find((node) => node.textContent === text);
  expect(option).toBeTruthy();
  act(() => option!.click());
}
async function config(kind: "color" | "filter") {
  if (kind === "color") return changed.mock.calls.at(-1)![0][0];
  await act(async () =>
    [...document.querySelectorAll<HTMLButtonElement>("button")]
      .find((node) => node.textContent === "保存视图")!
      .click(),
  );
  return saved.mock.calls.at(-1)![0].config!.filters![0];
}
beforeEach(() => {
  root = createRoot(document.body.appendChild(document.createElement("div")));
  cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  cache.setQueryData(thoughtKeys.accountDirectory(), {
    items: [
      { user_id: "alice", username: "alice", display_name: "甲成员" },
      { user_id: "bob", username: "bob", display_name: "乙成员" },
    ],
  });
});
afterEach(() => {
  act(() => root.unmount());
  cache.clear();
  document.body.replaceChildren();
  vi.clearAllMocks();
});
it.each(fields)(
  "both real condition editors retain %s operator order, labels and saved values",
  async (type) => {
    const expected = [
      ...base,
      ...(["number", "date"].includes(type)
        ? comparison
        : type === "checkbox"
          ? []
          : [["contains", "包含"]]),
    ];
    for (const kind of ["color", "filter"] as const) {
      await render(kind, type);
      const label = `${prefix(kind)} 1 条件`;
      const options = open(label);
      expect(options.map((node) => node.textContent)).toEqual(
        expected.map(([, text]) => text),
      );
      act(() => control(label).click());
      for (const [value, text] of expected) {
        choose(label, text);
        expect(await config(kind)).toMatchObject({
          field_id: "field",
          operator: value,
          value: "retained",
        });
      }
    }
  },
);
it.each(["color", "filter"] as const)(
  "%s field changes reset the operator and value without changing other properties",
  async (kind) => {
    await render(kind, "text", "contains", "before");
    choose(`${prefix(kind)} 1 字段`, "另一字段");
    expect(await config(kind)).toMatchObject({
      field_id: "other",
      operator: "empty",
      value: null,
    });
  },
);
it("keeps multi equality as a color text value and a filter checkbox collection", async () => {
  await render("color", "multi", "eq", ["a"]);
  expect(document.querySelector('input[aria-label="填色 1 值"]')).toBeTruthy();
  expect(document.querySelector('fieldset[aria-label="填色 1 值"]')).toBeNull();
  await render("filter", "multi", "eq", ["a"]);
  const checkboxes = [
    ...document.querySelectorAll<HTMLInputElement>(
      'fieldset[aria-label="筛选 1 值"] input',
    ),
  ];
  expect(checkboxes.map((node) => node.checked)).toEqual([true, false]);
  act(() => checkboxes[1].click());
  expect((await config("filter")).value).toEqual(["a", "b"]);
});
it.each(["color", "filter"] as const)(
  "%s multi contains selects one option while empty hides the value editor",
  async (kind) => {
    await render(kind, "multi", "contains", "a");
    choose(`${prefix(kind)} 1 值`, "乙");
    expect((await config(kind)).value).toBe("b");
    await render(kind, "multi", "empty", null);
    expect(
      document.querySelector(`[aria-label="${prefix(kind)} 1 值"]`),
    ).toBeNull();
  },
);
it.each(["color", "filter"] as const)(
  "%s person equality allows several people and contains chooses only one",
  async (kind) => {
    await render(kind, "person", "eq", ["alice"]);
    const group = document.querySelector(
      `[role=group][aria-label="${prefix(kind)} 1 值"]`,
    )!;
    expect(
      [...group.querySelectorAll<HTMLInputElement>("input")].map(
        (node) => node.checked,
      ),
    ).toEqual([true, false]);
    act(() => group.querySelectorAll<HTMLInputElement>("input")[1].click());
    expect((await config(kind)).value).toEqual(["alice", "bob"]);
    await render(kind, "person", "contains", "alice");
    choose(`${prefix(kind)} 1 值`, "乙成员");
    expect((await config(kind)).value).toBe("bob");
  },
);
