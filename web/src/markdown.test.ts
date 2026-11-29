import { describe, expect, it } from "vitest";
import { renderMarkdown } from "./markdown";

describe("renderMarkdown", () => {
  it("strips scripts and inline event handlers", () => {
    const html = renderMarkdown('<script>alert("x")</script>\n\n<img src="/a.png" onerror="alert(1)">');
    expect(html).not.toContain("<script");
    expect(html).not.toContain("onerror");
    expect(html).toContain("<img");
  });

  it("drops javascript: links but keeps safe ones, opened in a new tab", () => {
    const html = renderMarkdown("[bad](javascript:alert(1)) and [good](https://example.com)");
    expect(html).toContain('href="https://example.com"');
    expect(html).toContain('target="_blank"');
    expect(html).toContain('rel="noopener noreferrer"');
    expect(html).not.toContain("javascript:");
  });

  it("renders fenced code as a plain pre block", () => {
    const html = renderMarkdown("```\nconst a = 1 < 2;\n```");
    expect(html).toContain("<pre>");
    expect(html).toContain("const a = 1 &lt; 2;");
  });

  it("escapes raw html that is not allowed", () => {
    const html = renderMarkdown("<b>bold</b> <form><input value=x></form>");
    expect(html).toContain("<b>bold</b>");
    expect(html).not.toContain("<form");
  });
});
