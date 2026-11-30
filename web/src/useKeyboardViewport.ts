import { useEffect } from "react";

/** A visual viewport shorter than both the layout viewport and the resting height by this much means the keyboard is up. */
export const KEYBOARD_SLACK = 100;
/** Blur runs before a new focus lands; wait this long before dropping the keyboard layout. */
export const CLOSE_DELAY = 80;

const NON_TEXT_INPUTS: Record<string, true> = {
  button: true,
  checkbox: true,
  color: true,
  file: true,
  hidden: true,
  image: true,
  radio: true,
  range: true,
  reset: true,
  submit: true,
};

export function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  if (target.isContentEditable || target.closest('[contenteditable]:not([contenteditable="false"])')) return true;
  if (target.tagName === "TEXTAREA") return true;
  if (target.tagName === "INPUT") return !NON_TEXT_INPUTS[(target as HTMLInputElement).type];
  return false;
}

export function keyboardShrunk(viewHeight: number, layoutHeight: number, restHeight: number): boolean {
  return viewHeight > 0 && (viewHeight < layoutHeight - KEYBOARD_SLACK || viewHeight < restHeight - KEYBOARD_SLACK);
}

/**
 * Pins the app to the visual viewport while an on-screen keyboard covers the layout viewport.
 * Sets `keyboard-open` on <html> plus `--vvh` / `--vv-top`, which the layout CSS consumes.
 */
export function useKeyboardViewport(): void {
  useEffect(() => {
    const viewport = window.visualViewport;
    const root = document.documentElement;
    if (!viewport) return;

    // The tallest viewport seen with the keyboard down: layout-resizing keyboards also shrink
    // window.innerHeight, so the resting height is what still tells a keyboard apart from chrome.
    let restHeight = Math.max(viewport.height, window.innerHeight);
    let closeTimer = 0;

    const drop = () => {
      closeTimer = 0;
      root.classList.remove("keyboard-open");
      root.style.removeProperty("--vvh");
      root.style.removeProperty("--vv-top");
    };

    const clear = () => {
      closeTimer = 0;
      if (isEditableTarget(document.activeElement)) return;
      drop();
    };

    const update = () => {
      if (closeTimer) {
        window.clearTimeout(closeTimer);
        closeTimer = 0;
      }
      if (!isEditableTarget(document.activeElement)) {
        closeTimer = window.setTimeout(clear, CLOSE_DELAY);
        return;
      }
      if (keyboardShrunk(viewport.height, window.innerHeight, restHeight)) {
        root.classList.add("keyboard-open");
        root.style.setProperty("--vvh", `${viewport.height}px`);
        root.style.setProperty("--vv-top", `${viewport.offsetTop}px`);
      } else if (root.classList.contains("keyboard-open")) {
        drop();
      }
      if (!root.classList.contains("keyboard-open")) restHeight = Math.max(restHeight, viewport.height);
    };

    const onOrientation = () => {
      if (root.classList.contains("keyboard-open")) return;
      restHeight = Math.max(viewport.height, window.innerHeight);
      update();
    };

    viewport.addEventListener("resize", update);
    viewport.addEventListener("scroll", update);
    window.addEventListener("focusin", update);
    window.addEventListener("focusout", update);
    window.addEventListener("resize", update);
    window.addEventListener("orientationchange", onOrientation);
    return () => {
      viewport.removeEventListener("resize", update);
      viewport.removeEventListener("scroll", update);
      window.removeEventListener("focusin", update);
      window.removeEventListener("focusout", update);
      window.removeEventListener("resize", update);
      window.removeEventListener("orientationchange", onOrientation);
      if (closeTimer) window.clearTimeout(closeTimer);
      drop();
    };
  }, []);
}
