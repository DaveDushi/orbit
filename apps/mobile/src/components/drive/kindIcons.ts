import type { driveFileKind } from '@orbit/api/drive'

import type { IconName } from '../../ui'

/** The icon of each kind of Drive item (also in a task's Drive list). */
export const KIND_ICONS: Record<ReturnType<typeof driveFileKind>, IconName> = {
  folder: 'folder',
  image: 'documentDownload',
  video: 'play',
  audio: 'play',
  pdf: 'docs',
  archive: 'archiveBox',
  document: 'docs',
  other: 'documentDownload',
}
