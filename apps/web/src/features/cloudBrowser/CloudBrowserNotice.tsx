import { useEffect } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { toast } from 'sonner'
import { type CloudControl, needsYouText } from '@orbit/api/cloudBrowser'

/** The window event of the live socket's `cloud_browser` topic (features/chat/api/httpClient.ts). */
export const CLOUD_BROWSER_EVENT = 'orbit-cloud-browser'

/**
 * While an agent works in the person's cloud browser and needs them (a captcha, a one-time code), a toast with Open
 * says so on every page but the cloud browser's own (which shows it). Its questions are approval cards in the chat.
 */
export function CloudBrowserNotice() {
  const navigate = useNavigate()
  const { pathname } = useLocation()
  useEffect(() => {
    const show = (event: Event) => {
      const control = (event as CustomEvent<CloudControl>).detail
      if (!control || control.type !== 'control') return
      if (!control.needs_you) {
        toast.dismiss('cloud-browser')
        return
      }
      if (window.location.pathname === '/cloud-browser') return
      toast(needsYouText(control.needs_you), { id: 'cloud-browser', duration: 90_000, action: { label: 'Open', onClick: () => void navigate('/cloud-browser') } })
    }
    window.addEventListener(CLOUD_BROWSER_EVENT, show)
    return () => window.removeEventListener(CLOUD_BROWSER_EVENT, show)
  }, [navigate])
  useEffect(() => {
    if (pathname === '/cloud-browser') toast.dismiss('cloud-browser')
  }, [pathname])
  return null
}
