/** One pointer owns a gesture; every exit removes the same listeners. */
export function trackPointerSession({
  pointerId,
  capture,
  move,
  finish,
  cancel,
}: {
  pointerId: number;
  capture?: HTMLElement;
  move: (event: PointerEvent) => void;
  finish: () => void;
  cancel: () => void;
}) {
  let active = true;
  const stop = (cancelled: boolean) => {
    if (!active) return;
    active = false;
    window.removeEventListener("pointermove", onMove);
    window.removeEventListener("pointerup", onUp);
    window.removeEventListener("pointercancel", onCancel);
    window.removeEventListener("lostpointercapture", onCancel);
    window.removeEventListener("blur", onBlur);
    document.removeEventListener("keydown", onKey, true);
    if (capture?.hasPointerCapture?.(pointerId))
      capture.releasePointerCapture(pointerId);
    (cancelled ? cancel : finish)();
  };
  const onMove = (event: PointerEvent) => {
    if (event.pointerId === pointerId) move(event);
  };
  const onUp = (event: PointerEvent) => {
    if (event.pointerId === pointerId) stop(false);
  };
  const onCancel = (event: PointerEvent) => {
    if (event.pointerId === pointerId) stop(true);
  };
  const onBlur = () => stop(true);
  const onKey = (event: KeyboardEvent) => {
    if (event.key !== "Escape") return;
    event.preventDefault();
    stop(true);
  };
  window.addEventListener("pointermove", onMove);
  window.addEventListener("pointerup", onUp);
  window.addEventListener("pointercancel", onCancel);
  window.addEventListener("lostpointercapture", onCancel);
  window.addEventListener("blur", onBlur);
  document.addEventListener("keydown", onKey, true);
  try {
    capture?.setPointerCapture?.(pointerId);
  } catch {
    // Synthetic events and a pointer already cancelled can lack native capture.
  }
  return () => stop(true);
}
