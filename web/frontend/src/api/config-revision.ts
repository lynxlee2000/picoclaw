export interface RevisionStore {
  revision: string
  generation: number
}

export const sharedConfigRevision: RevisionStore = {
  revision: "",
  generation: 0,
}

export function getSharedConfigRevision(): string {
  return sharedConfigRevision.revision
}

export function recordConfigRevision(etag?: string | null): void {
  if (etag) {
    sharedConfigRevision.generation += 1
    sharedConfigRevision.revision = etag
  }
}

export function clearSharedConfigRevision(): void {
  sharedConfigRevision.generation += 1
  sharedConfigRevision.revision = ""
}
