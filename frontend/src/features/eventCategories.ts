import type { AppIconName } from "../theme/icons";

export type EventCategoryId =
  | "phone-call"
  | "in-person-meeting"
  | "online-meeting"
  | "combined-meeting"
  | "one-on-one"
  | "workshop"
  | "interview"
  | "presentation"
  | "incident"
  | "research"
  | "journal-entry"
  | "idea"
  | "personal"
  | "doctor-medical"
  | "other";

export type EventCategoryGroupId = "meetings" | "work" | "capture";

export interface EventCategoryMeta {
  id: EventCategoryId;
  label: string;
  group: EventCategoryGroupId;
  icon: AppIconName;
}

export interface EventCategoryGroup {
  id: EventCategoryGroupId;
  label: string;
  items: EventCategoryMeta[];
}

export const DEFAULT_EVENT_CATEGORY: EventCategoryId = "other";

export const EVENT_CATEGORIES: EventCategoryMeta[] = [
  // Meetings
  { id: "phone-call", label: "Phone Call", group: "meetings", icon: "catPhoneCall" },
  { id: "in-person-meeting", label: "In-Person Meeting", group: "meetings", icon: "catInPersonMeeting" },
  { id: "online-meeting", label: "Online Meeting", group: "meetings", icon: "catOnlineMeeting" },
  { id: "combined-meeting", label: "Combined Meeting", group: "meetings", icon: "catCombinedMeeting" },
  { id: "one-on-one", label: "1:1", group: "meetings", icon: "catOneOnOne" },
  // Work & Technical
  { id: "workshop", label: "Workshop / Brainstorm", group: "work", icon: "catWorkshop" },
  { id: "interview", label: "Interview", group: "work", icon: "catInterview" },
  { id: "presentation", label: "Presentation / Demo", group: "work", icon: "catPresentation" },
  { id: "incident", label: "Incident", group: "work", icon: "catIncident" },
  { id: "research", label: "Research", group: "work", icon: "catResearch" },
  // Capture & Personal
  { id: "journal-entry", label: "Journal Entry", group: "capture", icon: "catJournalEntry" },
  { id: "idea", label: "Idea", group: "capture", icon: "catIdea" },
  { id: "personal", label: "Personal", group: "capture", icon: "catPersonal" },
  { id: "doctor-medical", label: "Doctor / Medical", group: "capture", icon: "catDoctorMedical" },
  { id: "other", label: "Other", group: "capture", icon: "catOther" },
];

const CATEGORY_MAP = new Map<string, EventCategoryMeta>(
  EVENT_CATEGORIES.map((cat) => [cat.id, cat]),
);

export const EVENT_CATEGORY_GROUPS: EventCategoryGroup[] = [
  {
    id: "meetings",
    label: "Meetings",
    items: EVENT_CATEGORIES.filter((c) => c.group === "meetings"),
  },
  {
    id: "work",
    label: "Work & Technical",
    items: EVENT_CATEGORIES.filter((c) => c.group === "work"),
  },
  {
    id: "capture",
    label: "Capture & Personal",
    items: EVENT_CATEGORIES.filter((c) => c.group === "capture"),
  },
];

export function normalizeEventCategory(raw?: string | null): EventCategoryId {
  const cleaned = raw?.trim().toLowerCase() ?? "";
  return (CATEGORY_MAP.get(cleaned)?.id ?? DEFAULT_EVENT_CATEGORY) as EventCategoryId;
}

export function getEventCategoryMeta(raw?: string | null): EventCategoryMeta {
  const id = normalizeEventCategory(raw);
  return CATEGORY_MAP.get(id)!;
}
