// @vitest-environment jsdom
import { act, useRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Editor } from "@tiptap/react";
import { useGutterMarquee } from "@features/thought-workshop/useGutterMarquee";

vi.mock("@tiptap/extension-node-range", () => ({
  isNodeRangeSelection: (selection: { type: string }) => selection.type === "range",
  NodeRangeSelection: { create: () => ({ type: "range" }) },
}));
vi.mock("@features/thought-workshop/blockSelection", () => ({ findMarqueeTargets: () => [{}], isGutterPointer: () => true }));
vi.mock("@features/thought-workshop/blockCommands", () => ({ clearBlockSelection: (editor: Editor) => { (editor.state as unknown as { selection: { type: string } }).selection = { type: "text" }; } }));
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
let root: Root, host: HTMLDivElement, editor: Editor, dispatch: ReturnType<typeof vi.fn>;
function Harness() {
  const ref = useRef<HTMLDivElement>(null); const rect = useGutterMarquee(editor, ref, false);
  return <div ref={ref} data-canvas><div className="thought-prose"><p>First</p><p>Second</p></div>{rect && <div data-selection-rect />}</div>;
}
const pointer = (target: EventTarget, type: string, pointerId = 7, x = 10, y = 10) => {
  const event = new MouseEvent(type, { bubbles: true, cancelable: true, button: 0, clientX: x, clientY: y });
  Object.defineProperty(event, "pointerId", { value: pointerId }); act(() => target.dispatchEvent(event));
};
beforeEach(() => {
  vi.stubGlobal("matchMedia", () => ({ matches: true }));
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  const state = { selection: { type: "text" }, doc: { content: { size: 100 }, nodeAt: () => ({ nodeSize: 10 }) }, tr: { setSelection: (selection: unknown) => ({ selection }) } };
  dispatch = vi.fn((tr) => { state.selection = tr.selection; });
  editor = { state, view: { posAtDOM: () => 1, dispatch } } as unknown as Editor;
  act(() => root.render(<Harness />));
});
afterEach(() => { act(() => root.unmount()); host.remove(); vi.unstubAllGlobals(); });
const selection = () => (editor.state.selection as unknown as { type: string }).type;
const begin = () => { pointer(host.querySelector("[data-canvas]")!, "pointerdown"); pointer(window, "pointermove", 7, 50, 80); expect(selection()).toBe("range"); };
it.each(["Escape", "pointercancel", "lostpointercapture", "blur"])("ends the marquee and clears its range after %s", (exit) => {
  begin();
  if (exit === "Escape") act(() => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  else if (exit === "blur") act(() => window.dispatchEvent(new Event("blur")));
  else pointer(window, exit);
  expect(selection()).toBe("text"); expect(host.querySelector("[data-selection-rect]")).toBeNull();
  const count = dispatch.mock.calls.length; pointer(window, "pointermove", 7, 80, 100);
  expect(dispatch).toHaveBeenCalledTimes(count); expect(selection()).toBe("text");
});
it("ignores other pointers and retains a completed selection", () => {
  pointer(host.querySelector("[data-canvas]")!, "pointerdown"); pointer(window, "pointermove", 8, 50, 80);
  expect(dispatch).not.toHaveBeenCalled(); pointer(window, "pointerup", 8); pointer(window, "pointermove", 7, 50, 80);
  expect(selection()).toBe("range"); pointer(window, "pointerup", 7); const count = dispatch.mock.calls.length;
  pointer(window, "pointermove", 7, 90, 100); expect(dispatch).toHaveBeenCalledTimes(count);
  expect(selection()).toBe("range"); expect(host.querySelector("[data-selection-rect]")).toBeNull();
});
it("cleans up a running marquee on unmount", () => {
  begin(); act(() => root.unmount()); root = createRoot(host); const count = dispatch.mock.calls.length;
  pointer(window, "pointermove", 7, 100, 100); expect(dispatch).toHaveBeenCalledTimes(count);
});
