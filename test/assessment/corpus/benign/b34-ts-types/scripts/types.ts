export interface Item {
  name: string;
  count: number;
}

export function total(items: Item[]): number {
  return items.reduce((sum, item) => sum + item.count, 0);
}
