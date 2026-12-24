import { useState } from 'react'

import { copyText } from '../../data/copy'
import { SelectableText } from '../../ui/scaled'
import { FormSheet } from './Sheet'

/** "Select text" of a message: its plain text, to select and copy any part of it with iOS's own handles. */
export function SelectTextSheet({ text, onClose }: { text: string | null; onClose: () => void }) {
  // the last text stays while the sheet slides away
  const [shown, setShown] = useState(text ?? '')
  if (text !== null && text !== shown) setShown(text)
  return (
    <FormSheet
      visible={text !== null}
      title="Select text"
      submitLabel="Copy all"
      onSubmit={() => {
        void copyText(shown, 'Text copied')
        onClose()
      }}
      onClose={onClose}
    >
      <SelectableText
        value={shown}
        accessibilityLabel="Message text"
        className="font-noto text-[16px] leading-[24px] text-foreground"
      />
    </FormSheet>
  )
}
