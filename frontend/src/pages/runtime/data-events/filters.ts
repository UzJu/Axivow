import type { Dayjs } from 'dayjs';
import type {
  SensitiveEventListPage,
  SensitiveEventSummary,
} from '@/services/axivow/sensitive-events';

export type TabKey = 'events' | 'endpoints';

export type AppliedFilters = {
  q: string;
  category: string;
  event: string;
  agentProduct: string;
  endpointId: string;
  range: [Dayjs, Dayjs] | null;
};

export const emptyFilters: AppliedFilters = {
  q: '',
  category: '',
  event: '',
  agentProduct: '',
  endpointId: '',
  range: null,
};

export const emptySummary: SensitiveEventSummary = {
  total: 0,
  categories: [],
  endpoint_count: 0,
  unassigned_count: 0,
  endpoint_limit: 50,
  endpoint_offset: 0,
  endpoints: [],
};

export const emptyPage: SensitiveEventListPage = {
  items: [],
  total: 0,
  limit: 20,
  offset: 0,
  facets: { categories: [], actions: [], events: [] },
};

export function errorText(error: unknown, fallback: string) {
  return error instanceof Error ? error.message : fallback;
}

export function rangeLabel(range: [Dayjs, Dayjs]) {
  return `${range[0].format('YYYY-MM-DD HH:mm')} ~ ${range[1].format(
    'YYYY-MM-DD HH:mm',
  )}`;
}
