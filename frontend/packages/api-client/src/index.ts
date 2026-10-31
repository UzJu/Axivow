export interface ApiClientOptions {
  baseUrl?: string;
  fetcher?: typeof fetch;
}

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
    this.name = 'ApiError';
  }
}

export function createApiClient(options: ApiClientOptions = {}) {
  const baseUrl = options.baseUrl ?? '/api/v1';
  const fetcher = options.fetcher ?? fetch;

  return {
    async get<T>(path: string, signal?: AbortSignal): Promise<T> {
      const response = await fetcher(`${baseUrl}${path}`, {
        method: 'GET',
        credentials: 'include',
        headers: { Accept: 'application/json' },
        signal,
      });
      if (!response.ok) {
        throw new ApiError(`API 请求失败：${response.status}`, response.status);
      }
      return (await response.json()) as T;
    },
  };
}
