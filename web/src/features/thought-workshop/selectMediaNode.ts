import type { MouseEvent } from "react";
import type { NodeViewProps } from "@tiptap/react";
import { NodeSelection } from "@tiptap/pm/state";

// A node can look selected while the browser caret is in the next paragraph.
// Keep both selections on the clicked node before the next keyboard command.
export function selectMediaNode(
  editor: NodeViewProps["editor"],
  getPos: NodeViewProps["getPos"],
) {
  return (event: MouseEvent) => {
    if (
      !editor.isEditable ||
      !(event.target instanceof Element) ||
      event.target.closest("button, [data-drag-handle]")
    )
      return;
    const position = getPos();
    if (typeof position !== "number") return;
    event.stopPropagation();
    editor.view.dispatch(
      editor.state.tr.setSelection(
        NodeSelection.create(editor.state.doc, position),
      ),
    );
    editor.view.focus();
  };
}
