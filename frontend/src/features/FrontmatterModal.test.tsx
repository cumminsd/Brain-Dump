import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { FrontmatterModal, applyFrontmatter, parseFrontmatter } from "./FrontmatterModal";

describe("FrontmatterModal", () => {
  it("parses and serializes YAML frontmatter without disturbing body content", () => {
    const md = "---\ntitle: Architecture\ntags: [design, core]\n---\n\n# Architecture\n\nBody text\n";
    const parsed = parseFrontmatter(md);
    expect(parsed.entries).toEqual([
      { key: "title", value: "Architecture" },
      { key: "tags", value: "[design, core]" },
    ]);
    expect(parsed.body).toBe("\n\n# Architecture\n\nBody text\n");

    const updated = applyFrontmatter(md, [
      { key: "title", value: "Architecture v2" },
      { key: "status", value: "active" },
    ]);
    expect(updated).toBe(
      "---\ntitle: Architecture v2\nstatus: active\n---\n\n# Architecture\n\nBody text\n",
    );

    const cleared = applyFrontmatter(md, []);
    expect(cleared).toBe("# Architecture\n\nBody text\n");
  });

  it("allows adding, editing, removing properties and saving via the modal", () => {
    const onSave = vi.fn();
    const onClose = vi.fn();
    render(
      <FrontmatterModal
        isOpen={true}
        title="notes/Architecture.md"
        markdown={"---\ntitle: Arch\n---\n\nBody"}
        onSave={onSave}
        onClose={onClose}
      />,
    );

    expect(screen.getByRole("dialog", { name: /Properties/i })).toBeInTheDocument();
    const valInput = screen.getByDisplayValue("Arch");
    fireEvent.change(valInput, { target: { value: "Arch Updated" } });

    fireEvent.click(screen.getByRole("button", { name: /Add property/i }));
    const keyInputs = screen.getAllByLabelText(/Property name/i);
    const valInputs = screen.getAllByLabelText(/Property value/i);
    fireEvent.change(keyInputs[1], { target: { value: "owner" } });
    fireEvent.change(valInputs[1], { target: { value: "Darin" } });

    fireEvent.click(screen.getByRole("button", { name: /^Save$/i }));
    expect(onSave).toHaveBeenCalledWith("---\ntitle: Arch Updated\nowner: Darin\n---\n\nBody");
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("toggles exclude_todos: true via the Exclude checkboxes from Todo list checkbox", () => {
    const onSave = vi.fn();
    render(
      <FrontmatterModal
        isOpen={true}
        title="notes/Example.md"
        markdown={"# Example\n- [ ] Sample checkbox\n"}
        onSave={onSave}
        onClose={vi.fn()}
      />,
    );

    const toggle = screen.getByLabelText(/Exclude checkboxes from Todo list/i) as HTMLInputElement;
    expect(toggle.checked).toBe(false);
    fireEvent.click(toggle);
    expect(toggle.checked).toBe(true);

    fireEvent.click(screen.getByRole("button", { name: /^Save$/i }));
    expect(onSave).toHaveBeenCalledWith("---\nexclude_todos: true\n---\n# Example\n- [ ] Sample checkbox\n");
  });

  it("serializes multiple comma-separated aliases as a YAML flow list", () => {
    const md = "---\ntitle: Person\n---\n\nBody\n";
    const updated = applyFrontmatter(md, [
      { key: "title", value: "Person" },
      { key: "aliases", value: "Alice, Al, A. Smith" },
    ]);
    expect(updated).toBe("---\ntitle: Person\naliases: [Alice, Al, A. Smith]\n---\n\nBody\n");

    const single = applyFrontmatter(md, [{ key: "aliases", value: "Alice" }]);
    expect(single).toBe("---\naliases: Alice\n---\n\nBody\n");
  });

  it("toggles Show YAML to display and edit the actual YAML frontmatter", () => {
    const onSave = vi.fn();
    const onClose = vi.fn();
    render(
      <FrontmatterModal
        isOpen={true}
        title="notes/Person.md"
        markdown={"---\ntitle: Person\naliases:\n  - Alice\n  - Al\n---\n\nBody"}
        onSave={onSave}
        onClose={onClose}
      />,
    );

    const toggle = screen.getByLabelText(/Show YAML/i) as HTMLInputElement;
    expect(toggle.checked).toBe(false);
    fireEvent.click(toggle);
    expect(toggle.checked).toBe(true);

    const yamlTextarea = screen.getByLabelText(/Raw YAML frontmatter/i) as HTMLTextAreaElement;
    expect(yamlTextarea.value).toContain("title: Person");
    expect(yamlTextarea.value).toContain("aliases:");

    fireEvent.change(yamlTextarea, {
      target: { value: "---\ntitle: Person\naliases: [Alice, Al, Ally]\n---" },
    });
    fireEvent.click(screen.getByRole("button", { name: /^Save$/i }));

    expect(onSave).toHaveBeenCalledWith(
      "---\ntitle: Person\naliases: [Alice, Al, Ally]\n---\n\nBody",
    );
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
