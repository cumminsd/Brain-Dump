import { CompletionContext } from "@codemirror/autocomplete";
import { EditorSelection, EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { describe, expect, it } from "vitest";
import {
  EMOJI_SHORTCODES,
  emojiCompletionExtension,
  emojiCompletionSource,
} from "./emojiCompletion";

describe("emojiCompletion — :shortcode: Emoji Autocomplete", () => {
  it("includes required shortcodes (:rocket:, :check:, :warning:, :brain:) and matches prefixes", () => {
    expect(EMOJI_SHORTCODES.rocket).toBe("🚀");
    expect(EMOJI_SHORTCODES.check).toBe("✅");
    expect(EMOJI_SHORTCODES.warning).toBe("⚠️");
    expect(EMOJI_SHORTCODES.brain).toBe("🧠");

    const doc = "Ship it :rock";
    const state = EditorState.create({ doc });
    const ctx = new CompletionContext(state, doc.length, false);
    const result = emojiCompletionSource(ctx);

    expect(result).not.toBeNull();
    expect(result?.from).toBe(doc.indexOf(":rock"));
    const rocketOption = result?.options.find((o) => o.label === ":rocket:");
    expect(rocketOption).toBeDefined();
    expect(rocketOption?.apply).toBe("🚀");
  });

  it("does not trigger on URLs (https://, localhost:8080) or inline todo properties ([category::)", () => {
    for (const sample of [
      "Visit https://gocloud",
      "Server http://localhost:8080",
      "- [ ] Task [category::Sec",
    ]) {
      const state = EditorState.create({ doc: sample });
      const ctx = new CompletionContext(state, sample.length, false);
      expect(emojiCompletionSource(ctx)).toBeNull();
    }
  });

  it("auto-replaces completed :shortcode: when closing colon is typed", () => {
    const parent = document.createElement("div");
    const view = new EditorView({
      state: EditorState.create({
        doc: "Status :brain",
        selection: EditorSelection.cursor("Status :brain".length),
        extensions: [emojiCompletionExtension()],
      }),
      parent,
    });

    // Simulate user typing closing ":"
    const pos = view.state.selection.main.head;
    view.dispatch(
      view.state.update({
        changes: { from: pos, to: pos, insert: ":" },
        selection: EditorSelection.cursor(pos + 1),
        userEvent: "input.type",
      }),
    );

    expect(view.state.doc.toString()).toBe("Status 🧠");
    view.destroy();
  });
});
