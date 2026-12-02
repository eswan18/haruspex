import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { MarkdownRenderer } from "./markdown";

afterEach(() => {
  // React 19 hoists <meta> and <link> into <head>, outside the render root,
  // so cleanup of the root alone would not show a leak between tests.
  document.head.querySelectorAll("meta, link").forEach((el) => el.remove());
});

describe("MarkdownRenderer", () => {
  it("renders the markdown the forms promise: links, bold and italic", () => {
    render(
      <MarkdownRenderer>
        {"See [the source](https://example.com/a) for **bold** and *italic*."}
      </MarkdownRenderer>,
    );

    const link = screen.getByRole("link", { name: "the source" });
    expect(link).toHaveAttribute("href", "https://example.com/a");
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noopener noreferrer");
    expect(link).toHaveClass("riso-md-link");
    expect(screen.getByText("bold").tagName).toBe("STRONG");
    expect(screen.getByText("italic").tagName).toBe("EM");
  });

  it("still links a bare autolink", () => {
    render(
      <MarkdownRenderer>
        {"Read <https://example.com/b> first."}
      </MarkdownRenderer>,
    );

    expect(
      screen.getByRole("link", { name: "https://example.com/b" }),
    ).toHaveAttribute("href", "https://example.com/b");
  });

  // Prop and suggestion text is written by readers. Raw HTML in it must stay
  // text: a <meta http-equiv="refresh"> would be hoisted into <head> and
  // navigate the page, which the content security policy cannot stop.
  it("shows raw HTML as text instead of creating elements", () => {
    const text =
      'Will it rain? <meta http-equiv="refresh" content="0;url=https://evil.example/">';
    const { container } = render(<MarkdownRenderer>{text}</MarkdownRenderer>);

    expect(document.querySelector("meta[http-equiv]")).toBeNull();
    expect(container.textContent).toBe(text);
  });

  it("does not turn a raw anchor into a styled link", () => {
    render(
      <MarkdownRenderer>
        {
          'Claim <a href="https://evil.example/" style="position:fixed;inset:0">sign in</a>'
        }
      </MarkdownRenderer>,
    );

    // The tag shows as text. The URL inside it is still auto-linked, as any
    // bare URL is, but as a plain link that draws nothing over the page.
    expect(screen.queryByRole("link", { name: "sign in" })).toBeNull();
    expect(screen.getByText(/<a href=/)).toBeInTheDocument();
    expect(document.querySelector("[style]")).toBeNull();
  });
});
