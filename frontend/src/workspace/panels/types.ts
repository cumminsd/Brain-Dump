export interface ExplorerItem {
  path: string;
  name: string;
  isDir?: boolean;
  isProtectedEvents?: boolean;
  title?: string;
  category?: string;
  eventDate?: string;
  eventTime?: string;
  aliases?: string[];
}

export interface ItemContextMenuTarget {
  path: string;
  title: string;
  openTitle: string;
  isDir?: boolean;
  x: number;
  y: number;
}
