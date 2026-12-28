import { Navigate, useLocation } from 'react-router'
import { SectionTabs } from '../../components/SectionTabs'
import { MAIL_TABS } from '../../settingsNav'

/** Settings → Mail: the workspace's mail setup, one tab per section. The page's own address opens the first tab. */
export function MailTabs() {
  const { pathname, search, hash } = useLocation()
  const path = pathname.replace(/\/+$/, '')
  const current = MAIL_TABS.find((tab) => path === tab.to || path.startsWith(`${tab.to}/`))
  if (!current) return <Navigate to={{ pathname: MAIL_TABS[0].to, search, hash }} replace />
  return <SectionTabs tabs={MAIL_TABS} current={current} />
}
