import { describe, expect, it } from "vitest";
import { isEditableTarget, keyboardShrunk } from "./useKeyboardViewport";

function element(html: string): HTMLElement {
  const host = document.createElement("div");
  host.innerHTML = html;
  return host.firstElementChild as HTMLElement;
}

describe("isEditableTarget", () => {
  it("accepts the composer textarea", () => {
    expect(isEditableTarget(element(`<textarea></textarea>`))).toBe(true);
  });

  it("accepts text inputs", () => {
    expect(isEditableTarget(element(`<input type="text" />`))).toBe(true);
    expect(isEditableTarget(element(`<input />`))).toBe(true);
  });

  it("rejects non-text inputs", () => {
    expect(isEditableTarget(element(`<input type="checkbox" />`))).toBe(false);
    expect(isEditableTarget(element(`<input type="file" />`))).toBe(false);
  });

  it("accepts contenteditable hosts", () => {
    const host = element(`<div contenteditable="true"></div>`);
    expect(isEditableTarget(host)).toBe(true);
  });

  it("rejects plain elements, the body, and null", () => {
    expect(isEditableTarget(element(`<button></button>`))).toBe(false);
    expect(isEditableTarget(document.body)).toBe(false);
    expect(isEditableTarget(null)).toBe(false);
  });
});

describe("keyboardShrunk", () => {
  it("detects a keyboard over the layout viewport", () => {
    expect(keyboardShrunk(500, 844, 844)).toBe(true);
  });

  it("detects a keyboard when the layout viewport also resized", () => {
    expect(keyboardShrunk(500, 500, 844)).toBe(true);
  });

  it("ignores small address-bar shifts", () => {
    expect(keyboardShrunk(780, 844, 844)).toBe(false);
  });

  it("stays closed with no viewport or after the keyboard closes", () => {
    expect(keyboardShrunk(0, 844, 844)).toBe(false);
    expect(keyboardShrunk(844, 844, 844)).toBe(false);
  });
});
