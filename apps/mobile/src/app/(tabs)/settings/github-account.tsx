import { GithubAccountCard } from '../../../components/github/GithubAccountCard'
import { ACCOUNT_NAV, SettingsShell } from '../../../components/settings/Shell'
import { useGithubConnection } from '../../../hooks/github'

/** The web's Account settings → GitHub: the member's own GitHub account, to review pull requests as themselves. */
export default function GithubAccountScreen() {
  const query = useGithubConnection()
  return (
    <SettingsShell title="Account settings" nav={ACCOUNT_NAV} onRefresh={() => query.refetch()}>
      <GithubAccountCard title="GitHub" />
    </SettingsShell>
  )
}
