// API client for public reading lists.
//
// All requests are same-origin (the webapp is served by Shiori) and use the
// raw JSON response format (X-Shiori-Response-Format: new) so the legacy
// { ok, message } envelope is not applied.

const BASE = import.meta.env.BASE_URL || '/'

export interface BookmarkRef {
  id: number
  url: string
  title: string
  excerpt?: string
  public: number
  imageURL?: string
  hasArchive?: boolean
  hasEbook?: boolean
  tags?: Array<{ id: number; name: string }>
}

export interface ReadingListItem {
  position: number
  bookmark: BookmarkRef
}

export interface ReadingListDetail {
  id: number
  slug: string
  title: string
  description: string
  version: number
  createdAt: string
  updatedAt: string
  items: ReadingListItem[]
}

export interface ReadingListSummary {
  id: number
  slug: string
  title: string
  description: string
  version: number
  createdAt: string
  updatedAt: string
  itemCount: number
  publicItemCount: number
}

export interface PublicReadingListItem {
  position: number
  id: number
  url: string
  title: string
  excerpt?: string
  imageURL?: string
  hasThumbnail: boolean
  hasArchive: boolean
  hasEbook: boolean
}

export interface PublicReadingList {
  id: number
  slug: string
  title: string
  description: string
  version: number
  updatedAt: string
  items: PublicReadingListItem[]
}

export interface PublicReadingListSummary {
  id: number
  slug: string
  title: string
  description: string
  version: number
  updatedAt: string
  publicItemCount: number
}

export class ReadingListConflictError extends Error {
  currentVersion: number
  expectedVersion: number
  constructor(message: string, currentVersion: number, expectedVersion: number) {
    super(message)
    this.name = 'ReadingListConflictError'
    this.currentVersion = currentVersion
    this.expectedVersion = expectedVersion
  }
}

interface RequestOptions {
  method?: string
  body?: unknown
}

async function send<T>(url: string, options: RequestOptions = {}): Promise<T> {
  const token = localStorage.getItem('token')
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    'X-Shiori-Response-Format': 'new',
  }
  if (token) {
    headers.Authorization = `Bearer ${token}`
  }

  const res = await fetch(url, {
    method: options.method ?? 'GET',
    headers,
    body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
  })

  if (res.status === 204) {
    return undefined as T
  }

  const data = (await res.json().catch(() => null)) as any

  if (!res.ok) {
    if (res.status === 409 && data && typeof data.currentVersion === 'number') {
      throw new ReadingListConflictError(
        data.error ?? 'This reading list was edited by someone else',
        data.currentVersion,
        data.expectedVersion ?? -1,
      )
    }
    throw new Error(data?.error ?? `Request failed with status ${res.status}`)
  }

  return data as T
}

function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  return send<T>(`${BASE}api/v1${path}`, options)
}

function requestLegacy<T>(path: string, options: RequestOptions = {}): Promise<T> {
  return send<T>(`${BASE}api${path}`, options)
}

export function listReadingLists(): Promise<{ lists: ReadingListSummary[] }> {
  return request('/reading-lists')
}

export function createReadingList(input: {
  title: string
  description?: string
  slug?: string
  bookmark_ids?: number[]
}): Promise<ReadingListDetail> {
  return request('/reading-lists', { method: 'POST', body: input })
}

export function getReadingList(id: number): Promise<ReadingListDetail> {
  return request(`/reading-lists/${id}`)
}

export function updateReadingList(
  id: number,
  payload: { version: number; title: string; description: string; slug: string },
): Promise<ReadingListDetail> {
  return request(`/reading-lists/${id}`, { method: 'PATCH', body: payload })
}

export function reorderReadingListItems(
  id: number,
  version: number,
  bookmarkIds: number[],
): Promise<ReadingListDetail> {
  return request(`/reading-lists/${id}/items`, {
    method: 'PUT',
    body: { version, bookmark_ids: bookmarkIds },
  })
}

export function deleteReadingList(id: number): Promise<void> {
  return request(`/reading-lists/${id}`, { method: 'DELETE' })
}

export function listPublicReadingLists(): Promise<{ lists: PublicReadingListSummary[] }> {
  return request('/public/reading-lists')
}

export function getPublicReadingList(slug: string): Promise<PublicReadingList> {
  return request(`/public/reading-lists/${encodeURIComponent(slug)}`)
}

// searchBookmarks uses the legacy authenticated bookmark listing, which
// supports keyword search and returns the paged { bookmarks } envelope in the
// raw format because we send the new-format header.
export async function searchBookmarks(keyword: string): Promise<BookmarkRef[]> {
  const params = new URLSearchParams({ keyword, page: '1' })
  const data = await requestLegacy<{ bookmarks: BookmarkRef[] }>(`/bookmarks?${params.toString()}`)
  return data.bookmarks ?? []
}
