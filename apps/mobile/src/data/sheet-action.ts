/**
 * The action of a tapped sheet row, kept until the sheet has gone (`BottomSheet`'s `onClosed`). On iOS a photo, file
 * or share picker opened while the sheet's Modal is still on screen is presented on that Modal, and the Modal's
 * dismiss 180 ms later dismisses the picker with it (build 23: attachments in chat could not be picked).
 */
export function sheetAction() {
  let pending: (() => void) | null = null
  return {
    /** Keeps the action; the last tap wins. */
    hold(action: () => void) {
      pending = action
    },
    /** The sheet has gone: runs the kept action once. */
    closed() {
      const action = pending
      pending = null
      action?.()
    },
  }
}
