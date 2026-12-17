import { editedName, editedType, imageTypeOfName } from '@orbit/editor/imageEdit'
import { Directory, File, Paths } from 'expo-file-system'
import { useEffect, useMemo, useState } from 'react'
import { View } from 'react-native'
import { Modal } from '../../ui/Modal'

import { showError } from '../../hooks/chat'
import { useTheme } from '../../theme'
import { LoadingView, SafeAreaView } from '../../ui'
import { useNestedModal } from '../../ui/NestedModal'
import ImageEditorDom from './ImageEditor.dom'

/** A saved edit: a new file in the cache, to upload in place of the original. */
export interface EditedImage {
  uri: string
  name: string
}

/**
 * The image editor over the whole screen for a picked or pasted image of the composer (the web's editor in a web
 * view). Save writes the edited image to a new file; Cancel keeps the original.
 */
export function ImageEditSheet({ image, onSave, onClose }: { image: { uri: string; name: string } | null; onSave: (edited: EditedImage) => void; onClose: () => void }) {
  const { colors } = useTheme()
  const onDismiss = useNestedModal(image !== null)
  const [source, setSource] = useState<string | null>(null)
  const sourceType = image ? imageTypeOfName(image.name) : 'image/jpeg'
  const type = editedType(sourceType)

  useEffect(() => {
    setSource(null)
    if (!image) return
    let live = true
    new File(image.uri).base64().then(
      (data) => live && setSource(`data:${sourceType};base64,${data}`),
      (error) => {
        showError('The image could not be opened', error)
        onClose()
      },
    )
    return () => {
      live = false
    }
    // the image to edit, not the callbacks
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [image?.uri])

  const editorColors = useMemo(
    () => ({ background: colors.background, foreground: colors.foreground, muted: colors.muted, mutedForeground: colors.mutedForeground, border: colors.border, primary: colors.primary, primaryForeground: colors.primaryForeground }),
    [colors],
  )
  const dom = useMemo(() => ({ style: { flex: 1 }, scrollEnabled: false, bounces: false }), [])

  const save = async (dataUrl: string) => {
    if (!image) return
    try {
      const folder = new Directory(Paths.cache, 'edited', String(Date.now()))
      folder.create({ intermediates: true, idempotent: true })
      const name = editedName(image.name, type)
      const file = new File(folder, name)
      await file.write(dataUrl.slice(dataUrl.indexOf(',') + 1), { encoding: 'base64' })
      onSave({ uri: file.uri, name })
      onClose()
    } catch (error) {
      showError('The image was not saved', error)
    }
  }

  return (
    <Modal visible={image !== null} animationType="slide" presentationStyle="fullScreen" onRequestClose={onClose} onDismiss={onDismiss}>
      <SafeAreaView edges={['top', 'bottom', 'left', 'right']} className="flex-1 bg-background">
        {source ? (
          <ImageEditorDom dom={dom} source={source} type={type} colors={editorColors} onSave={save} onCancel={async () => onClose()} />
        ) : (
          <View className="flex-1">
            <LoadingView />
          </View>
        )}
      </SafeAreaView>
    </Modal>
  )
}
