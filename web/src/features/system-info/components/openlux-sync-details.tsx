/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

type OpenLuxChanges = {
  added: number
  removed: number
  updated: number
  names?: string[]
}

type OpenLuxSyncResult = {
  baseline: boolean
  changed: boolean
  models: OpenLuxChanges
  groups: OpenLuxChanges
  vendors: OpenLuxChanges
}

type OpenLuxMissingKeyGroup = {
  group: string
  source_group_ratio: number
  models?: string[]
}

type OpenLuxNoticeSummary = {
  publish_date: string
  type?: string
  content: string
}

type OpenLuxAutoSalesResult = {
  baseline: boolean
  changed: boolean
  multiplier: number
  group_factor: number
  published_groups_count: number
  published_groups?: string[]
  added_models_count: number
  added_models?: string[]
  updated_models_count: number
  updated_models?: string[]
  removed_models_count: number
  removed_models?: string[]
  disabled_groups_count: number
  disabled_groups?: string[]
  hidden_models_count: number
  hidden_models?: string[]
  missing_key_count: number
  missing_key_groups?: OpenLuxMissingKeyGroup[]
  new_notices_count: number
  new_notices?: OpenLuxNoticeSummary[]
}

function OpenLuxAutoSalesDialog(props: { result: OpenLuxAutoSalesResult }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const res = props.result

  let status = t('No changes')
  if (res.baseline) status = t('Source baseline established')
  else if (res.changed) status = t('OpenLux changes processed')

  const listSections = [
    {
      label: t('Published groups'),
      count: res.published_groups_count,
      names: res.published_groups,
    },
    {
      label: t('Added models'),
      count: res.added_models_count,
      names: res.added_models,
    },
    {
      label: t('Updated models'),
      count: res.updated_models_count,
      names: res.updated_models,
    },
    {
      label: t('Taken-down models'),
      count: res.removed_models_count,
      names: res.removed_models,
    },
    {
      label: t('Disabled groups'),
      count: res.disabled_groups_count,
      names: res.disabled_groups,
    },
    {
      label: t('Hidden models'),
      count: res.hidden_models_count,
      names: res.hidden_models,
    },
  ].filter((item) => item.count > 0)

  return (
    <Dialog
      title={t('OpenLux notice & sales sync')}
      description={t(
        'Synchronizes OpenLux system notices, publishes configured groups, and retires offline models.'
      )}
      trigger={
        <Button variant='link' size='sm'>
          {t('View details')}
        </Button>
      }
    >
      <div className='max-h-[65vh] space-y-4 overflow-y-auto pr-1'>
        <div className='space-y-1'>
          <p className='font-medium'>{status}</p>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Selling price multiplier: {{multiplier}}x, original group multiplier × {{factor}}',
              {
                multiplier: formatNumber(res.multiplier, locale),
                factor: formatNumber(res.group_factor, locale),
              }
            )}
          </p>
        </div>
        {res.missing_key_count > 0 && (
          <section
            className='space-y-1.5 rounded-md border border-amber-500/40 bg-amber-50/50 p-3 dark:bg-amber-500/10'
            aria-label={t('Groups missing an API key')}
          >
            <h4 className='text-sm font-medium'>
              {t('Groups missing an API key')} (
              {formatNumber(res.missing_key_count, locale)})
            </h4>
            <ul className='space-y-1 text-xs break-words'>
              {(res.missing_key_groups ?? []).map((entry) => (
                <li key={entry.group}>
                  <span className='font-medium'>{entry.group}</span> (×
                  {new Intl.NumberFormat(locale, {
                    maximumFractionDigits: 6,
                  }).format(entry.source_group_ratio)}
                  )
                  {Boolean(entry.models?.length) &&
                    `: ${entry.models?.join(', ')}`}
                </li>
              ))}
            </ul>
          </section>
        )}
        {listSections.map((section) => (
          <section
            key={section.label}
            className='space-y-1'
            aria-label={section.label}
          >
            <h4 className='text-sm font-medium'>
              {section.label} ({formatNumber(section.count, locale)})
            </h4>
            {Boolean(section.names?.length) && (
              <p className='text-muted-foreground text-sm break-words'>
                {section.names?.join(', ')}
              </p>
            )}
          </section>
        ))}
        {res.new_notices_count > 0 && (
          <section className='space-y-1.5' aria-label={t('New system notices')}>
            <h4 className='text-sm font-medium'>
              {t('New system notices')} (
              {formatNumber(res.new_notices_count, locale)})
            </h4>
            <div className='space-y-2'>
              {(res.new_notices ?? []).map((notice) => (
                <div
                  key={`${notice.publish_date}-${notice.content.slice(0, 32)}`}
                  className='bg-muted/40 rounded-md p-2.5 text-xs break-words whitespace-pre-wrap'
                >
                  {notice.publish_date && (
                    <div className='text-muted-foreground mb-1 font-mono text-[11px]'>
                      {notice.publish_date}
                    </div>
                  )}
                  <div>{notice.content}</div>
                </div>
              ))}
            </div>
          </section>
        )}
      </div>
    </Dialog>
  )
}

export function OpenLuxSyncDetails(props: { type?: string; result: unknown }) {
  const { t, i18n } = useTranslation()
  if (props.type === 'openlux_auto_sales') {
    const autoResult = props.result as OpenLuxAutoSalesResult | null
    if (!autoResult || typeof autoResult.multiplier !== 'number') return null
    return <OpenLuxAutoSalesDialog result={autoResult} />
  }
  const result = props.result as OpenLuxSyncResult | null
  if (!result?.models || !result.groups || !result.vendors) return null
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  let status = t('No changes')
  if (result.baseline) status = t('Source baseline established')
  else if (result.changed) status = t('Source changes detected')
  const sections = [
    { label: t('Models'), changes: result.models },
    { label: t('Groups'), changes: result.groups },
    { label: t('Vendors'), changes: result.vendors },
  ]
  return (
    <Dialog
      title={t('OpenLux source check')}
      description={t(
        'Source changes require manual review before updating models or selling prices.'
      )}
      trigger={
        <Button variant='link' size='sm'>
          {t('View details')}
        </Button>
      }
    >
      <div className='space-y-4'>
        <p className='font-medium'>{status}</p>
        {sections.map((section) => (
          <section
            key={section.label}
            className='space-y-1'
            aria-label={section.label}
          >
            <h4 className='font-medium'>{section.label}</h4>
            <p className='text-muted-foreground text-sm'>
              {t(
                'Added: {{added}}, removed: {{removed}}, updated: {{updated}}',
                {
                  added: formatNumber(section.changes.added, locale),
                  removed: formatNumber(section.changes.removed, locale),
                  updated: formatNumber(section.changes.updated, locale),
                }
              )}
            </p>
            {Boolean(section.changes.names?.length) && (
              <p className='text-sm break-words'>
                {section.changes.names?.join(', ')}
              </p>
            )}
          </section>
        ))}
        <p className='text-muted-foreground text-xs'>
          {t('Showing up to 20 changed names per category.')}
        </p>
      </div>
    </Dialog>
  )
}
