export interface MemberAbilities {
  changeRole: boolean
  remove: boolean
  transferOwnership: boolean
  /** Suspend the member, or resume them when this workspace suspended them. */
  suspend: boolean
}

/** For members built outside the members list (mocks, fixtures): no ability. */
export const NO_MEMBER_ABILITIES: MemberAbilities = { changeRole: false, remove: false, transferOwnership: false, suspend: false }

/** A workspace member. Shared by every feature that shows people. */
export interface User {
  id: string
  membershipId: string
  name: string
  handle: string
  email: string
  role: 'Owner' | 'Admin' | 'Member' | 'Guest'
  color: string
  /** Profile picture URL; initials on `color` show while it is absent or loading. */
  avatarUrl?: string | null
  title: string
  roleIds: string[]
  version: number
  /** What the current user may do to this member. Decided by the server. */
  can: MemberAbilities
  /** The account is suspended: it cannot sign in, be mentioned or be notified. */
  suspended?: boolean
  /** The custom role an ordinary member holds on top of the member role. */
  customRole?: { id: string; name: string } | null
  /** An active ordinary member, not an agent: may hold a custom role and project access. */
  canHoldCustomRole?: boolean
  /** An agent's bot user (its address is a placeholder). */
  agent?: boolean
  /** An agent whose card lists only selected people, not the current user: kept for names, offered in no list or picker. */
  unavailable?: boolean
}

/** Whether a member may be offered in a list or picker (mentions, assignees, new DM): not suspended, and not an agent the
 * current user may not use. */
export const isPickable = (member: Pick<User, 'suspended' | 'unavailable'>) => !member.suspended && !member.unavailable
