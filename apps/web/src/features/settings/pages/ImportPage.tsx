import { Link } from 'react-router'
import { Import } from 'reicon-react'
import { SettingsCard } from '@/components/common/SettingsCard'
import { InfoTip } from '@/components/common/InfoTip'
import { buttonVariants } from '@/components/ui/button'
import { RowIcon, SettingsRow } from '@/features/settings/components/SettingsParts'

const SOURCES = [
  { name: 'Notion', description: 'Import pages and databases into Docs.', to: '/docs/import' },
  { name: 'CSV', description: 'Create a Docs database from a .csv file.', to: '/docs/import/csv' },
]

/** Where to bring data into the workspace from other tools. */
export function ImportPage() {
  return (
    <SettingsCard title="Import" flush>
      {SOURCES.map((source) => (
        <SettingsRow key={source.name} className="flex-nowrap">
          <RowIcon>
            <Import />
          </RowIcon>
          <span className="flex min-w-0 flex-1 items-center gap-1.5 text-[0.8125rem] font-medium text-foreground">{source.name} <InfoTip text={source.description} /></span>
          <Link to={source.to} className={buttonVariants({ variant: 'outline', size: 'sm' })}>
            Import from {source.name}
          </Link>
        </SettingsRow>
      ))}
    </SettingsCard>
  )
}
