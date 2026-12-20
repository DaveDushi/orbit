import { useEffect } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { toast } from 'sonner'
import { type CloudControl, needsYouText, questionView } from '@orbit/api/cloudBrowser'

/** The window event of the live socket's `cloud_browser` topic (features/chat/api/httpClient.ts). */
export const CLOUD_BROWSER_EVENT = 'orbit-cloud-browser'

/**
 * While an agent works in the person's cloud browser and asks them something (a site, the run) or needs them (a
 * captcha, a one-time code), a toast with Open says so on every page but the cloud browser's own (which shows it).
 */
export function CloudBrowserNotice() {
  const navigate = useNavigate()
  const { pathname } = useLocation()
  useEffect(() => {
    const show = (event: Event) => {
      const control = (event as CustomEvent<CloudControl>).detail
      if (!control || control.type !== 'control') return
      if (!control.question && !control.needs_you) {
        toast.dismiss('cloud-browser')
        return
      }
      if (window.location.pathname === '/cloud-browser') return
      const text = control.question ? questionView(control.question).text : needsYouText(control.needs_you)
      toast(text, { id: 'cloud-browser', duration: 100_000, action: { label: 'Open', onClick: () => void navigate('/cloud-browser') } })
    }
    window.addEventListener(CLOUD_BROWSER_EVENT, show)
    return () => window.removeEventListener(CLOUD_BROWSER_EVENT, show)
  }, [navigate])
  useEffect(() => {
    if (pathname === '/cloud-browser') toast.dismiss('cloud-browser')
  }, [pathname])
  return null
}
