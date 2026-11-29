import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import {
  CodeBlockRegistry,
  FencedCodeBlock,
  createDefaultCodeBlockRegistry,
  type CodeBlockRendererProps,
} from "./index";

afterEach(() => {
  cleanup();
});

describe("CodeBlockRegistry — Extensible Fenced Block Renderer Registry", () => {
  it("resolves built-in renderers for mermaid, json/jsonc, markdown/md, and falls back to SourceCodeBlock", () => {
    const registry = createDefaultCodeBlockRegistry();

    expect(registry.hasRenderer("mermaid")).toBe(true);
    expect(registry.hasRenderer("json")).toBe(true);
    expect(registry.hasRenderer("jsonc")).toBe(true);
    expect(registry.hasRenderer("markdown")).toBe(true);
    expect(registry.hasRenderer("md")).toBe(true);
    expect(registry.hasRenderer("go")).toBe(false);

    // Fallback renderer handles arbitrary programming languages
    const goRenderer = registry.resolveRenderer("go");
    const pyRenderer = registry.resolveRenderer("python");
    expect(goRenderer).toBeDefined();
    expect(goRenderer).toBe(pyRenderer);
  });

  it("normalizes fenced language info strings (case, whitespace, metadata attributes)", () => {
    const registry = createDefaultCodeBlockRegistry();

    expect(registry.resolveRenderer("  JSON  ")).toBe(registry.resolveRenderer("json"));
    expect(registry.resolveRenderer("Mermaid")).toBe(registry.resolveRenderer("mermaid"));
    expect(registry.resolveRenderer('json title="mind.json"')).toBe(
      registry.resolveRenderer("json"),
    );
    expect(registry.resolveRenderer("```markdown")).toBe(
      registry.resolveRenderer("markdown"),
    );
  });

  it("allows Phase 7 plugins to register and unregister custom fenced block renderers without modifying core code", () => {
    const FallbackStub = ({ code, language }: CodeBlockRendererProps) => (
      <div data-testid="fallback-renderer">
        {language}:{code}
      </div>
    );
    const registry = new CodeBlockRegistry(FallbackStub);

    const CustomGraphqlPlugin = ({ code }: CodeBlockRendererProps) => (
      <div data-testid="plugin-graphql-renderer">GraphQL Query: {code}</div>
    );

    const unregister = registry.registerCodeBlockRenderer("graphql", CustomGraphqlPlugin);
    expect(registry.hasRenderer("graphql")).toBe(true);
    expect(registry.getRegisteredLanguages()).toContain("graphql");

    const { rerender } = render(
      <FencedCodeBlock
        registry={registry}
        language="GraphQL"
        code="{ mind { id title } }"
      />,
    );

    expect(screen.getByTestId("plugin-graphql-renderer")).toHaveTextContent(
      "GraphQL Query: { mind { id title } }",
    );

    unregister();
    expect(registry.hasRenderer("graphql")).toBe(false);

    rerender(
      <FencedCodeBlock
        registry={registry}
        language="GraphQL"
        code="{ mind { id title } }"
      />,
    );
    expect(screen.getByTestId("fallback-renderer")).toHaveTextContent(
      "graphql:{ mind { id title } }",
    );
  });

  it("rejects empty language names when registering custom renderers (fail-fast)", () => {
    const registry = createDefaultCodeBlockRegistry();
    expect(() =>
      registry.registerCodeBlockRenderer("   ", () => null),
    ).toThrow(/language/i);
  });
});
