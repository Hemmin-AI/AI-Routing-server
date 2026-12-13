import { useTranslation } from 'react-i18next';
import type { EffectiveLoggingPolicy, LoggingSummary } from '@/lib/api';
import { Badge } from '@/components/ui/badge';

export function LegalSummaryBanner({
  summary,
  effective,
}: {
  summary?: LoggingSummary;
  effective?: EffectiveLoggingPolicy;
}) {
  const { t } = useTranslation();
  const force = effective ? effective.force_logging : Boolean(summary?.force_logging);
  const optIn = effective ? effective.user_choice_allowed : Boolean(summary?.user_choice_allowed);
  const retention = effective ? effective.retention_days : summary?.retention_days ?? 0;
  const masking = effective ? effective.masking_enabled : Boolean(summary?.masking_enabled);

  return (
    <div className="rounded-md border bg-muted/50 p-3 space-y-2 text-xs">
      <div className="font-semibold text-foreground">{t('legal.liveSummaryTitle')}</div>
      <div className="flex flex-wrap gap-2">
        <Badge variant={force ? 'warning' : 'secondary'}>
          {force
            ? t('legal.summaryForced')
            : optIn
              ? t('legal.summaryUserChoice')
              : t('legal.summaryDisabled')}
        </Badge>
        <Badge variant="outline">
          {t('legal.summaryRetention')}: {retention > 0 ? t('logging.daysCount', { days: retention }) : t('common.unlimited')}
        </Badge>
        <Badge variant={masking ? 'success' : 'secondary'}>
          {t('legal.summaryMasking')}: {masking ? t('common.enabled') : t('common.disabled')}
        </Badge>
      </div>
      <p className="text-muted-foreground">{t('legal.summarySoftDelete')}</p>
    </div>
  );
}
