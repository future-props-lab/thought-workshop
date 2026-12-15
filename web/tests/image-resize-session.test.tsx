// @vitest-environment jsdom
import { act, type ComponentProps } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ManagedImageView } from "@features/thought-workshop/ManagedImageView";

vi.mock("@features/thought-workshop/DocumentAccess", () => ({ useDocumentAccess: () => ({ assetUrl: () => "/asset" }) }));
vi.mock("@platform/api/useImagePreviewUrl", () => ({ useImagePreviewUrl: () => ({ url: "blob:fixture", ref: { current: null } }) }));
vi.mock("@platform/api/useApiBlobUrl", () => ({ useApiBlobUrl: () => ({}) }));
vi.mock("@features/thought-workshop/ImageToolbar", () => ({ ImageToolbar: () => null }));
vi.mock("@features/thought-workshop/ImageCropDialog", () => ({ ImageCropDialog: () => null }));
vi.mock("@shared/ui/ResponsiveImage", () => ({ ResponsiveImage: (props: ComponentProps<"img">) => <img {...props} /> }));
vi.mock("@tiptap/react", () => ({ NodeViewWrapper: (props: ComponentProps<"div">) => <div {...props} /> }));
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
let root: Root, host: HTMLDivElement;
let update: ReturnType<typeof vi.fn>;
const pointer = (target: EventTarget, type: string, pointerId = 7, clientX = 0) => {
  const event = new MouseEvent(type, { bubbles: true, cancelable: true, clientX, button: 0 });
  Object.defineProperty(event, "pointerId", { value: pointerId });
  act(() => target.dispatchEvent(event));
};
beforeEach(() => {
  host = document.createElement("div"); document.body.append(host); root = createRoot(host); update = vi.fn();
  const props = {
    node: { attrs: { assetId: "image", width: 480 }, nodeSize: 1 }, selected: true,
    updateAttributes: update, getPos: () => 1,
    editor: { isEditable: true, state: { selection: {} }, view: { focus: vi.fn() } },
  } as unknown as ComponentProps<typeof ManagedImageView>;
  act(() => root.render(<ManagedImageView {...props} />));
});
afterEach(() => { act(() => root.unmount()); host.remove(); });
const handle = () => host.querySelector('[aria-label="从右下角拖动调整图片宽度"]')!;

it.each(["pointercancel", "lostpointercapture", "blur", "Escape"])("stops image writes after %s", (exit) => {
  pointer(handle(), "pointerdown"); pointer(window, "pointermove", 7, 50);
  expect(update).toHaveBeenLastCalledWith({ width: 530 });
  if (exit === "Escape") act(() => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  else if (exit === "blur") act(() => window.dispatchEvent(new Event("blur")));
  else pointer(window, exit);
  const count = update.mock.calls.length; pointer(window, "pointermove", 7, 100);
  expect(update).toHaveBeenCalledTimes(count);
});
it("lets only the starting pointer move or finish the resize", () => {
  pointer(handle(), "pointerdown"); pointer(window, "pointermove", 8, 20); pointer(window, "pointerup", 8);
  expect(update).not.toHaveBeenCalled(); pointer(window, "pointermove", 7, 30);
  expect(update).toHaveBeenLastCalledWith({ width: 510 }); pointer(window, "pointerup", 7);
  pointer(window, "pointermove", 7, 60); expect(update).toHaveBeenCalledTimes(1);
});
it("preserves left-handle direction and width bounds", () => {
  const left = host.querySelector('[aria-label="从左下角拖动调整图片宽度"]')!;
  pointer(left, "pointerdown"); pointer(window, "pointermove", 7, 5000);
  expect(update).toHaveBeenLastCalledWith({ width: 40 }); pointer(window, "pointermove", 7, -5000);
  expect(update).toHaveBeenLastCalledWith({ width: 2000 });
});
it("removes an active session on unmount", () => {
  pointer(handle(), "pointerdown"); act(() => root.unmount()); root = createRoot(host);
  pointer(window, "pointermove", 7, 40); expect(update).not.toHaveBeenCalled();
});
