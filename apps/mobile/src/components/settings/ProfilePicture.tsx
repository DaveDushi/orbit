import { Avatar } from '../../ui'

/** The person's picture when they have one, else the initials: `Avatar` with the picture the caller already has. */
export function ProfilePicture({ id, name, url, size }: { id: string; name: string; url?: string | null; size: number }) {
  return <Avatar id={id} name={name} url={url ?? null} size={size} />
}
