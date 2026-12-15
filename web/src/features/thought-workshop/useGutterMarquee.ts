import { useEffect, useState, type RefObject } from "react";
import { isNodeRangeSelection, NodeRangeSelection } from "@tiptap/extension-node-range";
import type { Node as ProseMirrorNode } from "@tiptap/pm/model";
import type { Editor } from "@tiptap/react";
import { findMarqueeTargets, isGutterPointer } from "./blockSelection";
import { clearBlockSelection } from "./blockCommands";
import { trackPointerSession } from "./pointerSession";

function findScrollParent(element: HTMLElement) {
  let current = element.parentElement;
  while (current) {
    const style = getComputedStyle(current);
    if (
      /(auto|scroll)/.test(style.overflowY) &&
      current.scrollHeight > current.clientHeight
    )
      return current;
    current = current.parentElement;
  }
  return document.scrollingElement as HTMLElement | null;
}

export function useGutterMarquee(
  editor: Editor,
  canvas: RefObject<HTMLDivElement | null>,
  disabled: boolean,
) {
  const [rect, setRect] = useState<{
    left: number;
    top: number;
    width: number;
    height: number;
  } | null>(null);
  useEffect(() => {
    const surface = canvas.current;
    if (!surface || disabled) return;
    let start: { x: number; y: number } | null = null;
    let last: { x: number; y: number } | null = null;
    const updateSelection = () => {
      if (!start || !last) return;
      const prose = surface.querySelector<HTMLElement>(".thought-prose");
      if (!prose) return;
      const box = {
        left: Math.min(start.x, last.x),
        top: Math.min(start.y, last.y),
        right: Math.max(start.x, last.x),
        bottom: Math.max(start.y, last.y),
      };
      const hits = findMarqueeTargets(prose, start.y, last.y, box);
      if (!hits.length) return;
      const positions = hits
        .map((node) => {
          try {
            const pos = editor.view.posAtDOM(node, 0);
            return { pos, node: editor.state.doc.nodeAt(pos) };
          } catch {
            return null;
          }
        })
        .filter(
          (item): item is { pos: number; node: ProseMirrorNode } =>
            !!item?.node,
        )
        .sort((a, b) => a.pos - b.pos);
      if (!positions.length) return;
      const from = positions[0].pos;
      const lastNode = positions[positions.length - 1];
      const to = Math.min(
        editor.state.doc.content.size,
        lastNode.pos + lastNode.node.nodeSize,
      );
      const selection = NodeRangeSelection.create(editor.state.doc, from, to);
      editor.view.dispatch(editor.state.tr.setSelection(selection));
    };
    const move = (event: PointerEvent) => {
      if (!start) return;
      last = { x: event.clientX, y: event.clientY };
      const bounds = surface.getBoundingClientRect();
      setRect({
        left: Math.min(start.x, last.x) - bounds.left,
        top: Math.min(start.y, last.y) - bounds.top + surface.scrollTop,
        width: Math.abs(start.x - last.x),
        height: Math.abs(start.y - last.y),
      });
      const scroller = findScrollParent(surface);
      if (scroller) {
        const scrollRect = scroller.getBoundingClientRect();
        if (event.clientY < scrollRect.top + 48) scroller.scrollTop -= 16;
        else if (event.clientY > scrollRect.bottom - 48)
          scroller.scrollTop += 16;
      }
      updateSelection();
    };
    let session: (() => void) | null = null;
    const reset = () => {
      start = null;
      last = null;
      session = null;
      setRect(null);
    };
    const up = () => {
      if (!start || !last) return;
      if (
        Math.hypot(last.x - start.x, last.y - start.y) < 4 &&
        isNodeRangeSelection(editor.state.selection)
      )
        clearBlockSelection(editor);
      reset();
    };
    const down = (event: PointerEvent) => {
      if (
        session || event.button !== 0 ||
        (event.target instanceof Element &&
          event.target.closest(
            "button, input, [role='dialog'], .thought-insert-menu",
          )) ||
        window.innerWidth <= 700 ||
        !matchMedia("(pointer: fine)").matches
      )
        return;
      const prose = surface.querySelector<HTMLElement>(".thought-prose");
      if (!prose) return;
      const proseRect = prose.getBoundingClientRect();
      if (!isGutterPointer(proseRect, event.clientX)) return;
      event.preventDefault();
      start = { x: event.clientX, y: event.clientY };
      last = start;
      session = trackPointerSession({
        pointerId: event.pointerId,
        capture: surface,
        move,
        finish: up,
        cancel: () => {
          if (isNodeRangeSelection(editor.state.selection)) clearBlockSelection(editor);
          reset();
        },
      });
    };
    const key = (event: KeyboardEvent) => {
      if (
        !session && event.key === "Escape" &&
        isNodeRangeSelection(editor.state.selection)
      )
        clearBlockSelection(editor);
    };
    surface.addEventListener("pointerdown", down);
    document.addEventListener("keydown", key);
    return () => {
      surface.removeEventListener("pointerdown", down);
      document.removeEventListener("keydown", key);
      session?.();
    };
  }, [canvas, disabled, editor]);
  return rect;
}
