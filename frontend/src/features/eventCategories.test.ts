import { describe, expect, it } from "vitest";
import {
  DEFAULT_EVENT_CATEGORY,
  EVENT_CATEGORIES,
  EVENT_CATEGORY_GROUPS,
  getEventCategoryMeta,
  normalizeEventCategory,
} from "./eventCategories";

describe("eventCategories", () => {
  it("defines all 15 approved categories across 3 groups", () => {
    expect(EVENT_CATEGORIES).toHaveLength(15);
    expect(EVENT_CATEGORY_GROUPS).toHaveLength(3);
    const totalInGroups = EVENT_CATEGORY_GROUPS.reduce(
      (sum, group) => sum + group.items.length,
      0,
    );
    expect(totalInGroups).toBe(15);
  });

  it("normalizes unknown or empty category values to other", () => {
    expect(normalizeEventCategory(undefined)).toBe(DEFAULT_EVENT_CATEGORY);
    expect(normalizeEventCategory("")).toBe(DEFAULT_EVENT_CATEGORY);
    expect(normalizeEventCategory("unknown-slug")).toBe(DEFAULT_EVENT_CATEGORY);
    expect(normalizeEventCategory("DOCTOR-MEDICAL")).toBe("doctor-medical");
  });

  it("returns metadata with label and icon for known and fallback categories", () => {
    const phone = getEventCategoryMeta("phone-call");
    expect(phone.label).toBe("Phone Call");
    expect(phone.icon).toBe("catPhoneCall");

    const fallback = getEventCategoryMeta("non-existent");
    expect(fallback.id).toBe("other");
    expect(fallback.icon).toBe("catOther");
  });
});
